#include "bbs.h"
#include "bof_svc.h"

// What the user may do. The rules are in bof.svc (site/policy): nothing here
// decides, and without an answer everything is denied.
//
// An action asks when it is done. What screens ask over and over is kept: what
// the user may do on the whole site, for menus, and what the user is to every
// board, for lists of boards. What is kept is asked again once something that
// it depends on changes.

// How long not to ask again after a failure, as lists ask for every board.
#define ACCESS_RETRY_SECS       (2)
// What bof.svc could not tell completely, and what it could.
#define ACCESS_PARTIAL_SECS     (5)
#define ACCESS_EXPIRE_SECS      (60 * 60)

static time_t down_since;       // 0: bof.svc answered the last time

static bool
answered(int r)
{
    down_since = r == 0 ? 0 : time(NULL);
    return r == 0;
}

static bool
may_ask(void)
{
    time_t t = time(NULL);

    return !down_since || t < down_since || t - down_since >= ACCESS_RETRY_SECS;
}

bool
access_is_down(void)
{
    return down_since != 0;
}

bof_error_t
user_can(bof_ability_t ability, int bid, const fileheader_t *fhdr,
         bof_denial_t *why)
{
    const bof_community_t c = { .bbs_board_id = bid };
    const bof_target_t target = {
        .community = bid > 0 ? &c : NULL,
        .post = fhdr ? BOF_POST(fhdr) : NULL,
    };
    bof_denial_t reason;
    bof_error_t err;

    answered(bofsvc_check_abilities(cuser.userid, &ability, 1, &target, &err,
                                    &reason));
    if (why)
        *why = reason;
    return err;
}

bool
user_can_now(bof_ability_t ability, int bid, const fileheader_t *fhdr)
{
    bof_error_t err = user_can(ability, bid, fhdr, NULL);

    if (err == BOF_ERR_BBS_BOF_UNAVAILABLE)
        vmsg(MSG_ACCESS_DOWN);
    return err == BOF_OK;
}

bool
user_may(bof_ability_t ability)
{
    static uint32_t level;
    static uint64_t may;
    static bool known;
    bof_ability_t all[BOF_NUM_ABILITIES - 1];
    bof_error_t errs[BOF_NUM_ABILITIES - 1];

    _Static_assert(BOF_NUM_ABILITIES <= 64, "may");
    if (!known || level != cuser.userlevel) {
        known = false;
        if (!may_ask())
            return false;
        level = cuser.userlevel;
        for (int i = 0; i < (int)ARRAY_SIZE(all); i++)
            all[i] = i + 1;
        if (!answered(bofsvc_check_abilities(cuser.userid, all, ARRAY_SIZE(all),
                                             NULL, errs, NULL)))
            return false;
        may = 0;
        for (int i = 0; i < (int)ARRAY_SIZE(all); i++)
            may |= (uint64_t)(errs[i] == BOF_OK) << all[i];
        known = true;
    }
    return may >> ability & 1;
}

// ---------------------------------------------------------------------------
// Every board

static struct {
    int n;                      // boards; 0: not known
    uint8_t *access;
    uint16_t *seen;             // board_print() of each, before asking
    uint32_t level;
    uint8_t over_18;
    int friends;                // get_hbfl_generation()
    time_t expires;
} boards;

// Changes with what the rules look at of a board in its header.
static uint16_t
board_print(const boardheader_t *bh)
{
    uint32_t h = bh->brdattr * 31 + bh->level;

    h = h * 31 + (uint32_t)bh->gid * 2 + (bh->brdname[0] != 0);
    for (int i = 0; i < MAX_BMs; i++)
        h = h * 31 + (uint32_t)bh->moderators[i].unum;
    return (uint16_t)(h ^ h >> 16);
}

static bool
boards_are_known(int bid)
{
    return bid <= boards.n && boards.level == cuser.userlevel &&
        boards.over_18 == cuser.over_18 &&
        boards.friends == get_hbfl_generation() &&
        time(NULL) < boards.expires &&
        boards.seen[bid - 1] == board_print(getbcache(bid));
}

static bool
ask_boards(void)
{
    const int n = num_boards();
    int complete;

    if (n < 1)
        return false;
    if (n != boards.n) {
        uint8_t *access = realloc(boards.access, n * sizeof(*access));
        if (access)
            boards.access = access;
        uint16_t *seen = realloc(boards.seen, n * sizeof(*seen));
        if (seen)
            boards.seen = seen;
        if (!access || !seen) {
            boards.n = 0;
            return false;
        }
    }
    // All of it from before asking: what changes meanwhile is asked again.
    boards.n = 0;
    boards.level = cuser.userlevel;
    boards.over_18 = cuser.over_18;
    boards.friends = get_hbfl_generation();
    for (int i = 0; i < n; i++)
        boards.seen[i] = board_print(getbcache(i + 1));
    if (!answered(bofsvc_get_community_access(cuser.userid, boards.access, n,
                                              &complete)))
        return false;
    boards.expires = time(NULL) +
        (complete ? ACCESS_EXPIRE_SECS : ACCESS_PARTIAL_SECS);
    boards.n = n;
    return true;
}

bool
board_access_ready(void)
{
    board_access(1);
    return boards.n > 0;
}

int
board_access(int bid)
{
    if (bid < 1 || bid > num_boards())
        return 0;
    if (!boards_are_known(bid)) {
        if (!may_ask() || !ask_boards())
            return 0;
    }
    return boards.access[bid - 1];
}
