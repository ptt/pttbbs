#include <assert.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ctype.h>
#include <limits.h>
#include <signal.h>
#include <sys/types.h>
#include <sys/stat.h>
#include <sys/ipc.h>
#include <sys/shm.h>
#include <unistd.h>
#include <errno.h>
#include <fcntl.h>
#include <sys/mman.h>
#include "cmsys.h"
#include "cmbbs.h"
#include "common.h"
#include "var.h"

#include "modes.h" // for DEBUGSLEEPING

//////////////////////////////////////////////////////////////////////////
// This is shared by utility library and core BBS,
// so do not put code using currutmp/cuser here.
//////////////////////////////////////////////////////////////////////////

// these cannot be used!
#define currutmp  YOU_FAILED
#define usernum	  YOU_FAILED
#undef  cuser
#undef  cuser_ref
#define cuser     YOU_FAILED
#define cuser_ref YOU_FAILED
#define abort_bbs YOU_FAILED
#define log_usies YOU_FAILED

/*
 * section - user cache
 */

int
searchuser(const char *userid, char *rightid)
{
    if (!userid || !userid[0])
	return 0;
    return (int)person_find(userid, rightid);
}

// Callers may hold a few userids at once (e.g. two in one printf).
#define GETUSERID_RING 8

char           *
getuserid(int id)
{
    static __thread char ring[GETUSERID_RING][IDLEN + 1];
    static __thread unsigned int next;
    char *buf;

    if (id <= 0)
	return NULL;
    buf = ring[next++ % GETUSERID_RING];
    if (person_userid((uint32_t)id, buf, IDLEN + 1) != 0)
	return NULL;
    return buf;
}

/* utmp sessions by person (Lock-Free Harris CAS): user_head[] is a hash of
 * person IDs; a list may hold sessions of other persons,
 * which session_user[] tells apart. */

static int
utmp_bucket(uint32_t person)
{
    return (int)(person % UTMP_HEADS);
}

static void
clean_marked_nodes(int b)
{
    for (int attempts = 0; attempts < USHM_SIZE; attempts++) {
        int head = __atomic_load_n(&UTMP->utmp_user.user_head[b], __ATOMIC_ACQUIRE);
        if (!VALID_USHM_ENTRY(head))
            return;

        int head_next = __atomic_load_n(&UTMP->utmp_user.next_session[head], __ATOMIC_ACQUIRE);
        if (UTMP_IS_DELETED(head_next)) {
            int next = UTMP_DECODE_SLOT(head_next);
            if (next == head || !VALID_USHM_ENTRY(next)) {
                __atomic_compare_exchange_n(&UTMP->utmp_user.user_head[b], &head, -1,
                                            false, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE);
                return;
            }
            __atomic_compare_exchange_n(&UTMP->utmp_user.user_head[b], &head, next,
                                        false, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE);
            continue;
        }

        int prev = head;
        int restart = 0;
        for (int count = 0; count < USHM_SIZE && VALID_USHM_ENTRY(prev); count++) {
            int prev_next = __atomic_load_n(&UTMP->utmp_user.next_session[prev], __ATOMIC_ACQUIRE);
            if (UTMP_IS_DELETED(prev_next)) {
                restart = 1;
                break;
            }
            int curr = UTMP_DECODE_SLOT(prev_next);
            if (!VALID_USHM_ENTRY(curr) || curr == prev)
                break;

            int curr_next = __atomic_load_n(&UTMP->utmp_user.next_session[curr], __ATOMIC_ACQUIRE);
            if (UTMP_IS_DELETED(curr_next)) {
                int succ = UTMP_DECODE_SLOT(curr_next);
                if (succ == curr || succ == prev)
                    succ = -1;
                int expected = UTMP_ENCODE_NEXT(curr);
                if (!__atomic_compare_exchange_n(&UTMP->utmp_user.next_session[prev], &expected,
                                                 UTMP_ENCODE_NEXT(succ),
                                                 false, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE)) {
                    restart = 1;
                    break;
                }
                continue;
            }
            prev = curr;
        }
        if (!restart)
            break;
    }
}

void
init_utmp_user(void)
{
    if (!utmp_shm_ready())
        return;
    memset(UTMP->utmp_user.user_head, 0xff, sizeof(UTMP->utmp_user.user_head));
    memset(UTMP->utmp_user.next_session, 0, sizeof(UTMP->utmp_user.next_session));
    memset(UTMP->utmp_user.session_user, 0, sizeof(UTMP->utmp_user.session_user));
    for (int i = 0; i < USHM_SIZE; i++) {
        uint32_t person = UTMP->uinfo[i].person_id;
        if (UTMP->uinfo[i].pid > 0 && person) {
            int b = utmp_bucket(person);
            int old_head = UTMP->utmp_user.user_head[b];
            UTMP->utmp_user.next_session[i] = UTMP_ENCODE_NEXT(old_head);
            UTMP->utmp_user.user_head[b] = i;
            UTMP->utmp_user.session_user[i] = (int)person;
        }
    }
}

void
remove_from_utmp_user(int uslot, uint32_t person)
{
    if (!utmp_shm_ready() || !VALID_USHM_ENTRY(uslot) || !person)
        return;

    __atomic_store_n(&UTMP->utmp_user.session_user[uslot], 0, __ATOMIC_RELEASE);

    int next_val;
    do {
        next_val = __atomic_load_n(&UTMP->utmp_user.next_session[uslot], __ATOMIC_ACQUIRE);
        if (UTMP_IS_DELETED(next_val))
            break;
    } while (!__atomic_compare_exchange_n(&UTMP->utmp_user.next_session[uslot],
                                          &next_val,
                                          UTMP_MARK_DELETED(next_val),
                                          false,
                                          __ATOMIC_RELEASE,
                                          __ATOMIC_ACQUIRE));

    clean_marked_nodes(utmp_bucket(person));
}

void
add_to_utmp_user(int uslot, uint32_t person)
{
    if (!utmp_shm_ready() || !VALID_USHM_ENTRY(uslot) || !person)
        return;

    uint32_t old = (uint32_t)__atomic_load_n(&UTMP->utmp_user.session_user[uslot], __ATOMIC_ACQUIRE);
    if (old)
        remove_from_utmp_user(uslot, old);

    int b = utmp_bucket(person);
    __atomic_store_n(&UTMP->utmp_user.session_user[uslot], (int)person, __ATOMIC_RELEASE);
    clean_marked_nodes(b);

    int old_head;
    do {
        old_head = __atomic_load_n(&UTMP->utmp_user.user_head[b], __ATOMIC_ACQUIRE);
        if (old_head == uslot) {
            return;
        }
        __atomic_store_n(&UTMP->utmp_user.next_session[uslot], UTMP_ENCODE_NEXT(old_head), __ATOMIC_RELEASE);
    } while (!__atomic_compare_exchange_n(&UTMP->utmp_user.user_head[b],
                                          &old_head,
                                          uslot,
                                          false,
                                          __ATOMIC_RELEASE,
                                          __ATOMIC_ACQUIRE));
}

int
utmp_apply_person(uint32_t person, int (*callback)(userinfo_t *uentp, void *arg), void *arg)
{
    if (!utmp_shm_ready() || !person)
        return 0;
    int uslot = __atomic_load_n(&UTMP->utmp_user.user_head[utmp_bucket(person)], __ATOMIC_ACQUIRE);
    for (int count = 0; count < USHM_SIZE && VALID_USHM_ENTRY(uslot); count++) {
        int next_val = __atomic_load_n(&UTMP->utmp_user.next_session[uslot], __ATOMIC_ACQUIRE);
        int next_slot = UTMP_DECODE_SLOT(next_val);
        if (!UTMP_IS_DELETED(next_val)) {
            // Others of the same bucket are skipped.
            userinfo_t *uentp = &UTMP->uinfo[uslot];
            if (uentp->person_id == person && uentp->pid > 0) {
                int ret = callback(uentp, arg);
                if (ret != 0)
                    return ret;
            }
        }
        if (next_slot == uslot)
            break;
        uslot = next_slot;
    }
    return 0;
}
static int
_find_nth_cb(userinfo_t *uentp, void *arg)
{
    struct {
        int n;
        userinfo_t *res;
    } *ctx = arg;
    if (uentp->mode == DEBUGSLEEPING)
        return 0;
    if (--ctx->n == 0) {
        ctx->res = uentp;
        return 1;
    }
    return 0;
}

userinfo_t *
utmp_person(uint32_t person, int n)
{
    if (n <= 0)
        return NULL;
    struct {
        int n;
        userinfo_t *res;
    } ctx = { n, NULL };
    utmp_apply_person(person, _find_nth_cb, &ctx);
    return ctx.res;
}

userinfo_t *
search_ulist_userid(const char *userid)
{
    if (!userid || !*userid)
        return NULL;
    uint32_t person = person_find(userid, NULL);
    return person ? utmp_person(person, 1) : NULL;
}

static int
_find_pid_cb(userinfo_t *uentp, void *arg)
{
    struct {
        pid_t pid;
        userinfo_t *res;
    } *ctx = arg;
    if (uentp->mode == DEBUGSLEEPING)
        return 0;
    if (ctx->pid <= 0 || uentp->pid == ctx->pid) {
        ctx->res = uentp;
        return 1;
    }
    return 0;
}

userinfo_t *
search_ulist_userid_pid(const char *userid, pid_t pid)
{
    if (!userid || !*userid)
        return NULL;
    uint32_t person = person_find(userid, NULL);
    if (!person)
        return NULL;
    struct {
        pid_t pid;
        userinfo_t *res;
    } ctx = { pid, NULL };
    utmp_apply_person(person, _find_pid_cb, &ctx);
    return ctx.res;
}

/*
 * section - utmp snapshot
 */
static int
cmputmp_snapshot_userid(const void *i, const void *j)
{
    int uslot_a = *(const int *)i;
    int uslot_b = *(const int *)j;
    return strcasecmp(UTMP->uinfo[uslot_a].userid, UTMP->uinfo[uslot_b].userid);
}

static int
cmputmp_snapshot_from(const void *i, const void *j)
{
    int uslot_a = *(const int *)i;
    int uslot_b = *(const int *)j;
    return memcmp(&(UTMP->uinfo[uslot_a].from_ip), &(UTMP->uinfo[uslot_b].from_ip),
                  sizeof(UTMP->uinfo[0].from_ip));
}

int
refresh_utmp_snapshot(int *slots)
{
    if (!slots || !utmp_shm_ready())
        return 0;
    int count = 0;
    for (int i = 0; i < USHM_SIZE; i++) {
        if (UTMP->uinfo[i].pid > 0 && UTMP->uinfo[i].userid[0])
            slots[count++] = i;
    }
    return count;
}

int *
get_utmp_snapshot(int *out_count)
{
    int *slots = (int *)mmap(NULL, sizeof(int) * USHM_SIZE,
                             PROT_READ | PROT_WRITE,
                             MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    if (slots == MAP_FAILED) {
        if (out_count)
            *out_count = 0;
        return NULL;
    }
    int count = refresh_utmp_snapshot(slots);
    if (out_count)
        *out_count = count;
    return slots;
}

void
sort_utmp_snapshot(int *slots, int count, int sort_type)
{
    if (!slots || count <= 1 || !SHM)
        return;
    if (sort_type == UTMP_SORT_USERID)
        qsort(slots, count, sizeof(int), cmputmp_snapshot_userid);
    else if (sort_type == UTMP_SORT_FROM)
        qsort(slots, count, sizeof(int), cmputmp_snapshot_from);
}

void
free_utmp_snapshot(int *slots)
{
    if (slots)
        munmap(slots, sizeof(int) * USHM_SIZE);
}

/*
 * section - money cache
 */
static int
clamp_int(int64_t v)
{
    return v > INT_MAX ? INT_MAX : v < INT_MIN ? INT_MIN : (int)v;
}

// The balance is asked of person.svc (0 if it does not answer).
int
moneyof(int id)
{
    int64_t balance = 0;
    if (id <= 0)
        return 0;
    return person_svc_money((uint32_t)id, &balance) == 0 ?
           clamp_int(balance) : 0;
}

int
setumoney(int id, int money)
{
    if (id <= 0)
        return -1;
    return person_svc_set_money((uint32_t)id, money, "bbs: setumoney") < 0 ? -1 : money;
}

int
deumoney_why(int id, int money, int clamp, const char *reason, int *before)
{
    int64_t b = 0, a = 0;
    int r = id <= 0 ? -1 :
        person_svc_add_money((uint32_t)id, money, clamp, reason ? reason : "",
                             &b, &a);
    if (before)
        *before = clamp_int(b);
    return r < 0 ? -1 : clamp_int(a);
}

int
deumoney(int id, int money)
{
    return deumoney_why(id, money, 1, NULL, NULL);
}

// Like deumoney(), but when a debit (money < 0) is larger than the balance
// it makes no change and returns -1, instead of clamping the balance to 0
// and reporting success. Callers that must not hand out value on a short
// balance (money transfers, ticket and item purchases) debit through this
// and abort when it fails; that also closes the double-spend race that two
// deumoney() debits allow after a separate, non-atomic balance check.
int
deumoney_if_enough(int id, int money)
{
    return deumoney_why(id, money, 0, NULL, NULL);
}

/*
 * section - board cache
 */
static void build_board_children(void);

static void
set_btotal(int bid, int n)
{
    getbrt(bid)->total = n;
}

void
board_set_lastposttime(int bid, time_t t)
{
    if (bid < 1 || bid > MAX_BOARD)
        return;
    getbrt(bid)->lastposttime = t;
}

static void
set_bottomtotal(int bid, int n)
{
    getbrt(bid)->n_bottom = n;
}

void touchbtotal(int bid) {
    assert(0<=bid-1 && bid-1<MAX_BOARD);
    set_btotal(bid, 0);
    board_set_lastposttime(bid, 0);
}

#define BRT_READY 0x31545242	/* "BRT1" */
#define BRT_BUSY  0x30545242	/* "BRT0" */

// Clears SHM->brt once per SHM.
void
board_rt_init(void)
{
    uint32_t state;
    int i;

    for (i = 0; i < 50; i++) {
        state = __atomic_load_n(&SHM->brt_state, __ATOMIC_ACQUIRE);
        if (state == BRT_READY)
            return;
        if (state != BRT_BUSY &&
            __atomic_compare_exchange_n(&SHM->brt_state, &state, BRT_BUSY,
                                        false, __ATOMIC_ACQ_REL,
                                        __ATOMIC_ACQUIRE))
            break;
        usleep(100000);
    }
    // Taken over after 5s from a process that died setting it up.
    if (__atomic_load_n(&SHM->brt_state, __ATOMIC_ACQUIRE) == BRT_READY)
        return;
    memset(SHM->brt, 0, sizeof(SHM->brt));
    __atomic_store_n(&SHM->brt_state, BRT_READY, __ATOMIC_RELEASE);
}

/**
 * qsort comparison function - 照板名排序
 */
static int
cmpboardname(const void * i, const void * j)
{
    return strcasecmp(bcache[*(int*)i].brdname, bcache[*(int*)j].brdname);
}

/**
 * qsort comparison function - 先照群組排序、同一個群組內依板名排
 */
static int
cmpboardclass(const void * i, const void * j)
{
    boardheader_t *brd1 = &bcache[*(int*)i], *brd2 = &bcache[*(int*)j];
    int cmp;

	cmp = strcmp(brd1->bclass, brd2->bclass);
    if(cmp!=0) return cmp;
    return strcasecmp(brd1->brdname, brd2->brdname);
}


void
sort_bcache(void)
{
    int             i;
    /* critical section 時常被呼叫  */
    /* 僅新增 或刪除看板 需要呼叫 */
    if (!__sync_bool_compare_and_swap(&SHM->Bbusystate, 0, 1)) {
	sleep(1);
	return;
    }
    for (i = 0; i < SHM->Bnumber; i++) {
	SHM->bsorted[BRD_GROUP_LL_TYPE_NAME][i] = i;
	SHM->bsorted[BRD_GROUP_LL_TYPE_CLASS][i] = i;
    }
    qsort(SHM->bsorted[BRD_GROUP_LL_TYPE_NAME],
	  SHM->Bnumber, sizeof(int), cmpboardname);
    qsort(SHM->bsorted[BRD_GROUP_LL_TYPE_CLASS],
	  SHM->Bnumber, sizeof(int), cmpboardclass);

    build_board_children();
    __atomic_store_n(&SHM->Bbusystate, 0, __ATOMIC_RELEASE);
}

void
reload_bcache(void)
{
    int     i, fd;
    for (i = 0; i < 10; ++i) {
	if (__sync_bool_compare_and_swap(&SHM->Bbusystate, 0, 1))
	    break;
	fprintf(stderr, "SHM->Bbusystate is currently locked (value: %d). "
	       "please wait... \r\n", SHM->Bbusystate);
	sleep(1);
    }
    if (i == 10)
	return;
    if ((fd = open(FN_BOARD, O_RDONLY)) >= 0) {
	ssize_t n = read(fd, bcache, MAX_BOARD * sizeof(boardheader_t));

	// Kept on an error: -1 / sizeof() is a huge size_t.
	if (n >= 0)
	    SHM->Bnumber = n / sizeof(boardheader_t);
	close(fd);
    }
    for (i = 0; i < MAX_BOARD; ++i)
        touchbtotal(i + 1);
    for (i = 0; i < MAX_BOARD; ++i)
        setbottomtotal(i + 1);

    // log_usies("CACHE", "reload bcache");
    fprintf(stderr, "cache: reload bcache\r\n");
    __atomic_store_n(&SHM->Bbusystate, 0, __ATOMIC_RELEASE);
    sort_bcache();
}

int num_boards(void)
{
    return SHM->Bnumber;
}

void addbrd_touchcache(void)
{
    SHM->Bnumber++;
    reset_board(num_boards());
    sort_bcache();
}

void
reset_board(int bid) /* XXXbid: from 1 */
{				/* Ptt: 這樣就不用老是touch board了 */
    int             fd;
    boardheader_t  *bhdr;

    if (--bid < 0 || bid >= MAX_BOARD)
	return;
    if (SHM->Bbusystate)
	return;

    time4_t zero = 0;
    time4_t cur_time = COMMON_TIME;
    if (!__atomic_compare_exchange_n(&SHM->busystate_b[bid], &zero, cur_time,
                                     false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)) {
        if (time4_diff(cur_time, zero) < 10)
            return;
        if (!__atomic_compare_exchange_n(&SHM->busystate_b[bid], &zero, cur_time,
                                         false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE))
            return;
    }

    bhdr = bcache;
    bhdr += bid;
    if ((fd = open(FN_BOARD, O_RDONLY)) >= 0) {
	lseek(fd, (off_t) (bid * sizeof(boardheader_t)), SEEK_SET);
	read(fd, bhdr, sizeof(boardheader_t));
	close(fd);
	if (bhdr->bclass[4] == ' ')
	    bhdr->bclass[4] = '\0';
    }
    __atomic_store_n(&SHM->busystate_b[bid], 0, __ATOMIC_RELEASE);
}

// Whether bid is listed in its group: a board can't be in itself.
static int
in_group(int bid, const boardheader_t *bh)
{
    return bh->brdname[0] && 1 <= bh->gid && bh->gid <= MAX_BOARD &&
        bh->gid != bid;
}

/*
 * Rebuilds SHM->bchildren from bsorted and .BRD.links, under Bbusystate.
 * Readers see gen odd while it runs, as in a seqlock.
 */
#define BCHILDREN_MAGIC 0x32484342	/* "BCH2" */

static void
build_board_children(void)
{
    board_children_t *c = &SHM->bchildren;
    int n = SHM->Bnumber, type, k;
    int cap = MAX_BOARD + MAX_BOARD_LINKS;
    uint32_t gen = __atomic_load_n(&c->gen, __ATOMIC_ACQUIRE) | 1;

    if (n < 0 || n > MAX_BOARD)
        n = 0;

    // Index valid links by target_bid so the bsorted scan emits them in order.
    board_link_t *links = malloc(sizeof(board_link_t) * MAX_BOARD_LINKS);
    int *lhead = malloc(sizeof(int) * (MAX_BOARD + 1));
    int *lnext = malloc(sizeof(int) * MAX_BOARD_LINKS);
    int nlinks = 0;
    if (links && lhead && lnext) {
        for (k = 0; k <= MAX_BOARD; k++)
            lhead[k] = -1;
        nlinks = board_links_load(NULL, links, MAX_BOARD_LINKS);
        if (nlinks < 0)
            nlinks = 0;
        if (nlinks > MAX_BOARD_LINKS)
            nlinks = MAX_BOARD_LINKS;
        for (k = nlinks - 1; k >= 0; k--) {
            int g = links[k].group_bid, t = links[k].target_bid;
            if (g < 1 || g > n || t < 1 || t > n || g == t)
                continue;
            const boardheader_t *gh = &bcache[g - 1];
            const boardheader_t *th = &bcache[t - 1];
            if (g != 1 && !GROUP_LISTS_BOARDS(gh))
                continue;
            if (!th->brdname[0] || (th->brdattr & BRD_GROUPBOARD) ||
                th->gid == g)
                continue;
            lnext[k] = lhead[t];
            lhead[t] = k;
        }
    }

    __atomic_store_n(&c->gen, gen, __ATOMIC_RELEASE);
    __atomic_thread_fence(__ATOMIC_SEQ_CST);
    for (type = 0; type < 2; type++) {
        int32_t *start = c->start[type], *bids = c->bids[type];

        // Count into start[g + 1], sum up, then fill moving start[g] on to
        // where g + 1 begins, and shift it back.
        memset(c->start[type], 0, sizeof(c->start[type]));
        for (k = 0; k < n; k++) {
            int bid = SHM->bsorted[type][k] + 1;
            if (bid < 1 || bid > MAX_BOARD)
                continue;
            const boardheader_t *bh = &bcache[bid - 1];
            if (in_group(bid, bh))
                start[bh->gid + 1]++;
            if (lhead) {
                for (int li = lhead[bid]; li >= 0; li = lnext[li])
                    start[links[li].group_bid + 1]++;
            }
        }
        for (k = 1; k <= MAX_BOARD + 1; k++)
            start[k] += start[k - 1];
        for (k = 0; k < n; k++) {
            int bid = SHM->bsorted[type][k] + 1;
            if (bid < 1 || bid > MAX_BOARD)
                continue;
            const boardheader_t *bh = &bcache[bid - 1];
            if (in_group(bid, bh) && start[bh->gid] < cap)
                bids[start[bh->gid]++] = bid;
            if (lhead) {
                for (int li = lhead[bid]; li >= 0; li = lnext[li]) {
                    int g = links[li].group_bid;
                    if (start[g] < cap)
                        bids[start[g]++] = bid | BCHILD_LINK;
                }
            }
        }
        memmove(start + 1, start, sizeof(c->start[type]) - sizeof(*start));
        start[0] = 0;
    }
    c->bnumber = SHM->Bnumber;  // older binaries rebuild if it differs
    __atomic_thread_fence(__ATOMIC_SEQ_CST);
    __atomic_store_n(&c->gen, gen + 1, __ATOMIC_RELEASE);
    __atomic_store_n(&c->magic, BCHILDREN_MAGIC, __ATOMIC_RELEASE);

    free(links);
    free(lhead);
    free(lnext);
}

/*
 * Copies the boards and links in group gid, in the order of type
 * (BRD_GROUP_LL_TYPE_*), into out (at most max); links have BCHILD_LINK set.
 * Returns how many there are, which may be more than max.
 */
int
board_children_raw(int gid, int type, int *out, int max)
{
    board_children_t *c = &SHM->bchildren;
    int tries, count = 0;
    int cap = MAX_BOARD + MAX_BOARD_LINKS;

    if (gid < 1 || gid > MAX_BOARD || type < 0 || type > 1)
        return 0;
    if (__atomic_load_n(&c->magic, __ATOMIC_ACQUIRE) != BCHILDREN_MAGIC &&
        __sync_bool_compare_and_swap(&SHM->Bbusystate, 0, 1)) {
        build_board_children();
        __atomic_store_n(&SHM->Bbusystate, 0, __ATOMIC_RELEASE);
    }
    if (__atomic_load_n(&c->magic, __ATOMIC_ACQUIRE) != BCHILDREN_MAGIC)
        return 0;
    for (tries = 0; tries < 1000; tries++) {
        uint32_t gen = __atomic_load_n(&c->gen, __ATOMIC_ACQUIRE);
        if (gen & 1) {
            usleep(1000);
            continue;
        }
        int s = c->start[type][gid], e = c->start[type][gid + 1];
        if (s < 0 || e < s || e > cap)
            s = e = 0;
        count = e - s;
        if (out && max > 0)
            memcpy(out, &c->bids[type][s],
                   sizeof(*out) * (count < max ? count : max));
        __atomic_thread_fence(__ATOMIC_ACQUIRE);
        if (__atomic_load_n(&c->gen, __ATOMIC_RELAXED) == gen)
            break;
    }
    return count;
}

/*
 * Copies the boards in group gid (plain bids, without BCHILD_LINK), in the
 * order of type (BRD_GROUP_LL_TYPE_*), into out (at most max); returns how
 * many there are, which may be more than max.
 */
int
board_children(int gid, int type, int *out, int max)
{
    int count = board_children_raw(gid, type, out, max);
    if (out && max > 0) {
        int n = count < max ? count : max;
        for (int i = 0; i < n; i++)
            out[i] = BCHILD_BID(out[i]);
    }
    return count;
}

int
getbottomtotal(int bid)
{
    if (bid < 1 || bid > MAX_BOARD)
        return 0;
    return getbrt(bid)->n_bottom;
}

/*
 * Checks the pinned posts of board bid (bh->bottom) against its .DIR: drops
 * those gone and updates the positions; fills out_recs (if not NULL) with
 * their records. A changed header is written by save (mbbsd: through BoF,
 * which also tells nest.svc: common/ cannot use bof), or only kept in the
 * board cache if save is NULL or fails: the slots are hints that are checked
 * again here each time. Returns how many are pinned.
 */
int
resolve_board_bottoms(int bid, int32_t out_recs[MAX_BOTTOM_POSTS],
                      int (*save)(int bid, const boardheader_t *bh))
{
    if (bid < 1 || bid > MAX_BOARD)
        return 0;
    boardheader_t *bh = getbcache(bid);
    if (!bh->brdname[0])
        return 0;

    int raw_count = 0;
    for (int i = 0; i < MAX_BOTTOM_POSTS; i++) {
        if (aidu_raw(bh->bottom[i]) != 0)
            raw_count++;
    }
    if (raw_count == 0)
        return 0;

    char fname[PATHLEN];
    setbfile(fname, bh->brdname, FN_DIR);
    int fd = open(fname, O_RDONLY);
    if (fd < 0)
        return 0;

    struct stat st;
    if (fstat(fd, &st) < 0) {
        close(fd);
        return 0;
    }
    int total = (int)(st.st_size / sizeof(fileheader_t));
    /* bh->bottom lives in SHM and may be changed by pin_post() while we do
     * .DIR I/O; work on a snapshot and only write back if unchanged. */
    aidu_t snap[MAX_BOTTOM_POSTS], new_slots[MAX_BOTTOM_POSTS];
    memcpy(snap, bh->bottom, sizeof(snap));
    memset(new_slots, 0, sizeof(new_slots));
    int valid_cnt = 0;
    int dirty = 0;

    for (int i = 0; i < MAX_BOTTOM_POSTS; i++) {
        aidu_t a = snap[i];
        if (aidu_raw(a) == 0)
            continue;
        int old_idx = aidu_idx(a);
        int found_idx = search_dir_by_aidu_fd(fd, total, a, FILE_BOTTOM, NULL);
        if (found_idx > 0) {
            int expected_idx = ((uint32_t)found_idx <= AIDU_IDX_MASK) ? found_idx : 0;
            new_slots[valid_cnt] = aidu_with_idx(a, expected_idx);
            if (out_recs)
                out_recs[valid_cnt] = found_idx;
            if (expected_idx != old_idx || valid_cnt != i)
                dirty = 1;
            valid_cnt++;
        } else {
            /* Original article was deleted from .DIR; drop dead bottom slot */
            dirty = 1;
        }
    }
    close(fd);

    if (dirty && memcmp(snap, bh->bottom, sizeof(snap)) == 0) {
        boardheader_t nb = *bh;
        memcpy(nb.bottom, new_slots, sizeof(nb.bottom));
        boardheader_storage_to_mem(&nb, 1);     // as save takes it
        if (!save || save(bid, &nb) != 0)
            memcpy(bh->bottom, new_slots, sizeof(bh->bottom));
    }
    set_bottomtotal(bid, valid_cnt);
    return valid_cnt;
}

void
setbottomtotal(int bid)
{
    if (bid < 1 || bid > MAX_BOARD)
        return;
    boardheader_t *bh = getbcache(bid);
    if (!bh->brdname[0])
        return;
    int n = 0;
    for (int i = 0; i < MAX_BOTTOM_POSTS; i++) {
        if (aidu_raw(bh->bottom[i]) != 0)
            n++;
    }
    set_bottomtotal(bid, n);
}

void
setbtotal(int bid)
{
    boardheader_t  *bh = getbcache(bid);
    struct stat     st;
    char            genbuf[PATHLEN];
    int             num, fd;

    assert(0<=bid-1 && bid-1<MAX_BOARD);
    setbfile(genbuf, bh->brdname, FN_DIR);
    if ((fd = open(genbuf, O_RDONLY)) < 0) {
        touchbtotal(bid);
        return;
    }
    fstat(fd, &st);
    num = st.st_size / sizeof(fileheader_t);
    assert(0<=bid-1 && bid-1<MAX_BOARD);
    set_btotal(bid, num);

    if (num > 0) {
	lseek(fd, (off_t) (num - 1) * sizeof(fileheader_t), SEEK_SET);
	if (read(fd, genbuf, FNSIZE) >= 0) {
	    board_set_lastposttime(bid,
				   time4_to_time(get_fhdr_stamp_ts(genbuf)));
	}
    } else
	board_set_lastposttime(bid, 0);
    close(fd);
}

// Expires the search results (SR) cached for the board: SRexpire only has
// to change.
void
board_touch_sr(int bid, time_t now_time)
{
    boardrt_t *rt;

    if (bid < 1 || bid > MAX_BOARD)
        return;
    rt = getbrt(bid);
    rt->SRexpire = now_time > rt->SRexpire ? now_time : rt->SRexpire + 1;
}

// Tells sessions in the board to check its permissions again.
void
board_touch_perm(int bid, time_t now_time)
{
    if (bid < 1 || bid > MAX_BOARD)
        return;
    getbrt(bid)->perm_reload = now_time;
}

void
touchbpostnum(int bid, int delta)
{
    if (bid <= 0 || bid > MAX_BOARD)
        return;
    assert(0 <= bid - 1 && bid - 1 < MAX_BOARD);
    int old_val, new_val;
    int32_t *total = &getbrt(bid)->total;
    do {
        old_val = __atomic_load_n(total, __ATOMIC_ACQUIRE);
        if (old_val <= 0)
            return;
        new_val = old_val + delta;
        if (new_val < 0)
            new_val = 0;
        if (__atomic_compare_exchange_n(total, &old_val, new_val,
                                        false, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE))
            break;
    } while (1);
}

int
getbnum(const char *bname)
{
    register int    i = 0, j, start = 0, end = SHM->Bnumber - 1;
    int *blist = SHM->bsorted[0];
    if(SHM->Bbusystate)
	sleep(1);
    for (i = ((start + end) / 2);; i = (start + end) / 2) {
	if (!(j = strcasecmp(bname, bcache[blist[i]].brdname)))
	    return (int)(blist[i] + 1);
	if (end == start) {
	    break;
	} else if (i == start) {
	    i = end;
	    start = end;
	} else if (j > 0)
	    start = i;
	else
	    end = i;
    }
    return 0;
}

// The board whose brdname_community_name() is that of bname, or 0.
int
getbnum_by_community_name(const char *bname)
{
    char want[IDLEN + 1], name[IDLEN + 1];
    int i;

    brdname_community_name(want, sizeof(want), bname);
    for (i = 0; i < SHM->Bnumber; i++) {
	if (!bcache[i].brdname[0])
	    continue;
	brdname_community_name(name, sizeof(name), bcache[i].brdname);
	if (strcmp(want, name) == 0)
	    return i + 1;
    }
    return 0;
}

int
does_board_have_bm(const boardheader_t *bp)
{
    return bp && bp->moderators[0].unum != 0;
}

char *
board_format_moderators(const boardheader_t *bh, char *buf, size_t buflen)
{
    if (!bh || !buf || buflen == 0)
        return buf;

    buf[0] = '\0';

    for (int m = 0; m < MAX_BMs; m++) {
        char name[IDLEN + 1];
        if (user_name(&bh->moderators[m], name, sizeof(name)) == 0 && *name) {
            if (buf[0] != '\0')
                strlcat(buf, "/", buflen);
            strlcat(buf, name, buflen);
        }
    }

    return buf;
}

/*
 * section - PTT cache (adbanner cache?)
 * 動態看板與其它
 */
// Loads the films of dir (a directory of the gem area of BN_NOTE) into
// SHM->notes from id; returns the next id, id itself if there is no dir.
static int
load_note_films(const char *dir, int id)
{
    char root[GEM_ROOT_SIZE];
    gem_entry_t *files;
    int n = 0;

    snprintf(root, sizeof(root), "board:%s", BN_NOTE);
    if (gem_list(root, dir, 0, 0, NULL, &n, NULL) < 0 || n <= 0 ||
        !(files = calloc(n, sizeof(gem_entry_t))))
        return id;
    n = gem_list(root, dir, 0, n, files, NULL, NULL);
    for (int j = 0; j < n && id < MAX_ADBANNER; j++) {
        size_t len;
        char *data;
        if (files[j].kind != GEM_KIND_FILE ||
            !(data = gem_get(root, dir, j, files[j].header.bbs_post_file, &len)))
            continue;
        if (len > sizeof(SHM->notes[0]) - 1)
            len = sizeof(SHM->notes[0]) - 1;
        memcpy(SHM->notes[id], data, len);
        SHM->notes[id][len] = 0;
        free(data);
        storage_to_mb(SHM->notes[id], SHM->notes[id], sizeof(SHM->notes[0]));
        id++;
    }
    free(files);
    return id;
}

/* cache for 動態看板 */
void
reload_pttcache(void)
{
    int zero = 0;
    int my_pid = getpid();
    if (my_pid <= 0)
        my_pid = 1;

    if (!__atomic_compare_exchange_n(&SHM->Pbusystate, &zero, my_pid,
                                     false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)) {
        if (zero > 0 && kill(zero, 0) == -1 && errno == ESRCH) {
            if (!__atomic_compare_exchange_n(&SHM->Pbusystate, &zero, my_pid,
                                             false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE))
                return;
        } else {
            return;
        }
    }

    static const char * const dirs[] = NOTE_FILM_DIRS;
    int id = 0;

	SHM->last_film = 0;
	bzero(SHM->notes, sizeof(SHM->notes));
	for (size_t i = 0; i < ARRAY_SIZE(dirs) && id < MAX_ADBANNER; i++) {
	    id = load_note_films(dirs[i], id);
	    if (strcmp(dirs[i], ORDERSONG_DIR) == 0)
		SHM->last_usong = id - 1;
	}
	SHM->last_film = id - 1;

	/* 等所有資料更新後再設定 uptime */

	SHM->Puptime = SHM->Ptouchtime;
	// log_usies("CACHE", "reload pttcache");
	fprintf(stderr, "cache: reload pttcache\r\n");
	__atomic_store_n(&SHM->Pbusystate, 0, __ATOMIC_RELEASE);
}

// Sets SHM->today_is to the line of etc/today_is for hour, rotating
// through its lines; -1 if there is no file.
int
reload_today_is(int hour)
{
    char buf[128] = "";
    FILE *fp = fopen("etc/today_is", "r");

    if (!fp)
	return -1;
    for (int i = 0; i <= hour; i++) {
	if (!fgets(buf, sizeof(buf), fp)) {
	    rewind(fp);
	    if (!fgets(buf, sizeof(buf), fp))
		buf[0] = '\0';
	}
    }
    fclose(fp);
    chomp(buf);
    memset(SHM->today_is, 0, sizeof(SHM->today_is));
    STRLCPY(SHM->today_is, buf);
    return 0;
}

void
resolve_garbage(void)
{
    if (time4_lt(SHM->Puptime, SHM->Ptouchtime)) {
	reload_pttcache();
    }
}

/* Resets the peak number of users online (SHM->max_user). */
void
reset_max_user(void)
{
    SHM->max_user = 0;
    fprintf(stderr, "cache: reset max_user\r\n");
}

/*
 * section - hbfl (hidden board friend list)
 */
void
hbflreload(int bid)
{
    assert(0<=bid-1 && bid-1<MAX_BOARD);
    friend_svc_hbfl_reload(bid, bcache ? getbcache(bid)->brdname : "");
}

/* 是否通過板友測試. 如果在板友名單中的話傳回 1, 否則為 0 */
int
is_hidden_board_friend(int bid, uint32_t person)
{
    int             i;
    char            buf[PATHLEN];
    char            userid[IDLEN + 1];

    assert(0<=bid-1 && bid-1<MAX_BOARD);
    if (!person)
	return 0;
    i = friend_svc_is_hidden_board_friend(bid, person);
    if (i >= 0)
	return i;
    if (person_userid(person, userid, sizeof(userid)) != 0 || !*userid)
	return 0;
    setbfile(buf, bcache[bid - 1].brdname, FN_VISABLE);
    return userlist_has(buf, userid);
}
