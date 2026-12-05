#include "bbs.h"

// The brc_*() calls (proto.h) on the read marks of BoF (bof/readmarks.c)
// with CONFIG_READMARK, else brc.c has them; these give BoF the user and
// the board. With CONFIG_READMARK, a session uses the read marks if
// usernum % 100 is below GV1 readmark_percent (shmctl setglobal) at its
// first call, else the read records of brc.c (brc3_*()): a site moves
// people over a part at a time. With CONFIG_READMARK_TEST, sessions on brc
// also ask readmark.svc what they would (and drop the answers) and merge
// the boards they entered into it, to see how it takes the load.

#if !IS_ENABLED(CONFIG_READMARK) && !IS_ENABLED(CONFIG_READMARK_TEST)

int
brc_uses_readmark(void)
{
    return 0;
}

#else

static int rdmk_mode = -1;  // decided once a session: 1 read marks, 0 brc

int
brc_uses_readmark(void)
{
    if (!IS_ENABLED(CONFIG_READMARK))
        return 0;
    if (rdmk_mode < 0 && usernum > 0)
        rdmk_mode = usernum % 100 < SHM->GV1.e.readmark_percent;
    return rdmk_mode > 0;
}

// CONFIG_READMARK_TEST: the boards entered this session, merged at the end.
// More than these: none is sent, the next login merges the whole .brc3.
#define RDMK_SHADOW_MAX 64
static int rdmk_probed, rdmk_entered[RDMK_SHADOW_MAX], rdmk_nentered;
static int rdmk_overflow;

static int
rdmk_shadow(void)
{
    return IS_ENABLED(CONFIG_READMARK_TEST) && !brc_uses_readmark() &&
           cuser.userlevel;
}

static void
rdmk_shadow_enter(int bid)
{
    int i;

    for (i = 0; i < rdmk_nentered; i++)
        if (rdmk_entered[i] == bid)
            return;
    if (rdmk_nentered < RDMK_SHADOW_MAX)
        rdmk_entered[rdmk_nentered++] = bid;
    else
        rdmk_overflow = 1;
    bof_bbs_read_marks_probe(cuser.userid, cuser.firstlogin, bid);
}

// The records of the boards entered (call before brc3_finalize()).
static char *
rdmk_shadow_records(size_t *len)
{
    char *out = NULL;
    int i;

    *len = 0;
    brc3_update();
    for (i = 0; i < rdmk_nentered; i++) {
        const char *p;
        int n = brc3_board_record(rdmk_entered[i], &p);
        char *np;
        if (n <= 0 || !(np = realloc(out, *len + n)))
            continue;
        out = np;
        memcpy(out + *len, p, n);
        *len += n;
    }
    return out;
}

static int rdmk_waiting;  // the person was told to wait for readmark.svc

// readmark.svc slow: bof asks again, for longer.
static void
rdmk_tell_wait(void)
{
    rdmk_waiting = 1;
    outmsg("正在連線已讀資訊，需時較久請稍候...");
    refresh();
}

// readmark.svc failed: told once, as bof then counts every post read.
static void
rdmk_tell_down(void)
{
    static int told;

    if (rdmk_waiting) {
        rdmk_waiting = 0;
        outmsg("");
    }
    if (!told && bof_bbs_read_marks_unavailable()) {
        told = 1;
        vmsg("文章已讀資料服務無法連線，本次登入期間將暫時視同全部文章已讀");
    }
}

static void
brc_person(void)
{
    bof_bbs_read_marks_on_slow(rdmk_tell_wait);
    bof_bbs_read_marks_set_person(cuser.userid, cuser.userlevel != 0,
                                  login_start_time, cuser.firstlogin);
}

int
brc_initialize(void)
{
    if (!brc_uses_readmark()) {
        int r = brc3_initialize();
        if (rdmk_shadow() && !rdmk_probed) {
            rdmk_probed = 1;
            bof_bbs_read_marks_probe(cuser.userid, cuser.firstlogin, 0);
        }
        return r;
    }
    brc_person();
    int r = bof_bbs_read_marks_initialize();
    rdmk_tell_down();
    return r;
}

void
brc_finalize(void)
{
    if (!brc_uses_readmark()) {
        size_t len = 0;
        char *recs = rdmk_shadow() && !rdmk_overflow ? rdmk_shadow_records(&len)
                                                 : NULL;
        brc3_finalize();
        // After the file is written: readmark.svc takes it as merged.
        if (recs)
            bof_bbs_read_marks_import_brc3(cuser.userid, cuser.firstlogin,
                                           recs, len);
        free(recs);
        rdmk_probed = rdmk_nentered = rdmk_overflow = 0;
        return;
    }
    brc_person();
    bof_bbs_read_marks_finalize();
}

void
brc_update(void)
{
    if (!brc_uses_readmark()) {
        brc3_update();
        return;
    }
    brc_person();
    bof_bbs_read_marks_update();
}

/**
 * @return number of records in \a boardname
 */
int
brc_initial_board(const char *boardname)
{
    if (!brc_uses_readmark()) {
        int r = brc3_initial_board(boardname);
        if (rdmk_shadow())
            rdmk_shadow_enter(currbid);
        return r;
    }
    brc_person();
    if (strcmp(currboard, boardname) != 0) {
        currbid = getbnum(boardname);
        if (currbid == 0)
            currbid = getbnum(DEFAULT_BOARD);
        assert(0 <= currbid - 1 && currbid - 1 < MAX_BOARD);
        currboard = bcache[currbid - 1].brdname;
        currbrdattr = bcache[currbid - 1].brdattr;
    }
    int n = bof_bbs_read_marks_enter(currbid);
    rdmk_tell_down();
    return n;
}

void
brc_toggle_all_read(int bid, int is_all_read)
{
    if (!brc_uses_readmark()) {
        brc3_toggle_all_read(bid, is_all_read);
        return;
    }
    brc_person();
    bof_bbs_mark_community_read(bid, is_all_read);
}

void
brc_toggle_read(int bid, time4_t newtime)
{
    if (!brc_uses_readmark()) {
        brc3_toggle_read(bid, newtime);
        return;
    }
    brc_person();
    bof_bbs_mark_community_read_until(bid, newtime);
}

void
brc_addlist(const char *fname, time4_t modified)
{
    if (!brc_uses_readmark()) {
        brc3_addlist(fname, modified);
        return;
    }
    brc_person();
    bof_mark_post_as_read(&(bof_mark_post_as_read_t){
        .bbs_board_id = currbid, .bbs_post_file = fname,
        .bbs_modified = modified, .read = 1 });
}

int
brc_unread_time(int bid, time4_t ftime, time4_t modified)
{
    if (!brc_uses_readmark())
        return brc3_unread_time(bid, ftime, modified);
    brc_person();
    return bof_bbs_post_unread_time(bid, ftime, modified);
}

int
brc_unread(int bid, const char *fname, time4_t modified)
{
    if (!brc_uses_readmark())
        return brc3_unread(bid, fname, modified);
    brc_person();
    return bof_bbs_post_is_unread(bid, fname, modified);
}

int
brc_search_read(int bid, time4_t ftime, int forward, time4_t *result)
{
    if (!brc_uses_readmark())
        return brc3_search_read(bid, ftime, forward, result);
    brc_person();
    return bof_bbs_search_read(bid, ftime, forward, result);
}

#endif // CONFIG_READMARK or CONFIG_READMARK_TEST
