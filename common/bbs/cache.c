#include <assert.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ctype.h>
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
 * section - user cache(including uhash)
 */

/* uhash ****************************************** */
/*
 * the design is this: we use another stand-alone program to create and load
 * data into the hash. (that program could be run in rc-scripts or something
 * like that) after loading completes, the stand-alone program sets loaded to
 * 1 and exits.
 * 
 * the bbs exits if it can't attach to the shared memory or the hash is not
 * loaded yet.
 */

void
add_to_uhash(int n, const char *id)
{
    if (!SHM || n < 0 || n >= MAX_USERS || !id)
        return;

    int h = StringHash(id) % (1 << HASH_BITS);
    STRLCPY(SHM->userid[n], id);

    int old_head;
    do {
        old_head = __atomic_load_n(&SHM->hash_head[h], __ATOMIC_ACQUIRE);
        __atomic_store_n(&SHM->next_in_hash[n], old_head, __ATOMIC_RELEASE);
    } while (!__atomic_compare_exchange_n(&SHM->hash_head[h], &old_head, n,
                                          false, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE));
}

void
remove_from_uhash(int n)
{
/*
 * note: after remove_from_uhash(), you should add_to_uhash() (likely with a
 * different name)
 */
    if (!SHM || n < 0 || n >= MAX_USERS)
        return;

    int h = StringHash(SHM->userid[n]) % (1 << HASH_BITS);

    while (1) {
        int head = __atomic_load_n(&SHM->hash_head[h], __ATOMIC_ACQUIRE);
        if (head == -1 || head >= MAX_USERS || head < 0)
            return;

        if (head == n) {
            int next = __atomic_load_n(&SHM->next_in_hash[n], __ATOMIC_ACQUIRE);
            if (__atomic_compare_exchange_n(&SHM->hash_head[h], &head, next,
                                            false, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE))
                return;
            continue;
        }

        int prev = head;
        int restart = 0;
        for (int times = 0; times < MAX_USERS && prev != -1 && prev >= 0 && prev < MAX_USERS; ++times) {
            int next = __atomic_load_n(&SHM->next_in_hash[prev], __ATOMIC_ACQUIRE);
            if (next == n) {
                int succ = __atomic_load_n(&SHM->next_in_hash[n], __ATOMIC_ACQUIRE);
                if (!__atomic_compare_exchange_n(&SHM->next_in_hash[prev], &next, succ,
                                                 false, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE)) {
                    restart = 1;
                    break;
                }
                return;
            }
            prev = next;
        }
        if (!restart)
            return;
    }
}

#if !defined(SKIP_HASH_BITS_CHECK) && ((1<<HASH_BITS)*10 < MAX_USERS)
// Changing HASH_BITS will change SHM size so we may skip this value if
// that's already decided.
#warning "Suggest to use bigger HASH_BITS for better searchuser() performance,"
#warning "searchuser() average chaining MAX_USERS/(1<<HASH_BITS) times."
#endif

int
dosearchuser(const char *userid, char *rightid)
{
    int             h, p, times;
    STATINC(STAT_SEARCHUSER);
    h = StringHash(userid) % (1 << HASH_BITS);
    p = __atomic_load_n(&SHM->hash_head[h], __ATOMIC_ACQUIRE);

    for (times = 0; times < MAX_USERS && p != -1 && p >= 0 && p < MAX_USERS; ++times) {
	if (strcasecmp(SHM->userid[p], userid) == 0) {
	    if (userid[0] && rightid) strlcpy(rightid, SHM->userid[p], IDLEN + 1);
	    return p + 1;
	}
	p = __atomic_load_n(&SHM->next_in_hash[p], __ATOMIC_ACQUIRE);
    }

    return 0;
}

int
searchuser(const char *userid, char *rightid)
{
    if(userid[0]=='\0')
	return 0;
    return dosearchuser(userid, rightid);
}

char           *
getuserid(int num)
{
    if (SHM && --num >= 0 && num < MAX_USERS)
	return ((char *)SHM->userid[num]);
    return NULL;
}

void
setuserid(int num, const char *userid)
{
    if (num > 0 && num <= MAX_USERS) {
/*  Ptt: it may cause problems
	if (num > SHM->number)
	    SHM->number = num;
	else
*/
        remove_from_uhash(num - 1);
	add_to_uhash(num - 1, userid);
    }
}


/* utmp user direct mapping functions (Lock-Free Harris CAS) */


static void
clean_marked_nodes(int unum)
{
    for (int attempts = 0; attempts < USHM_SIZE; attempts++) {
        int head = __atomic_load_n(&SHM->utmp_user.user_head[unum], __ATOMIC_ACQUIRE);
        if (!VALID_USHM_ENTRY(head))
            return;

        int head_next = __atomic_load_n(&SHM->utmp_user.next_session[head], __ATOMIC_ACQUIRE);
        if (UTMP_IS_DELETED(head_next)) {
            int next = UTMP_DECODE_SLOT(head_next);
            if (next == head || !VALID_USHM_ENTRY(next)) {
                __atomic_compare_exchange_n(&SHM->utmp_user.user_head[unum], &head, -1,
                                            false, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE);
                return;
            }
            __atomic_compare_exchange_n(&SHM->utmp_user.user_head[unum], &head, next,
                                        false, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE);
            continue;
        }

        int prev = head;
        int restart = 0;
        for (int count = 0; count < USHM_SIZE && VALID_USHM_ENTRY(prev); count++) {
            int prev_next = __atomic_load_n(&SHM->utmp_user.next_session[prev], __ATOMIC_ACQUIRE);
            if (UTMP_IS_DELETED(prev_next)) {
                restart = 1;
                break;
            }
            int curr = UTMP_DECODE_SLOT(prev_next);
            if (!VALID_USHM_ENTRY(curr) || curr == prev)
                break;

            int curr_next = __atomic_load_n(&SHM->utmp_user.next_session[curr], __ATOMIC_ACQUIRE);
            if (UTMP_IS_DELETED(curr_next)) {
                int succ = UTMP_DECODE_SLOT(curr_next);
                if (succ == curr || succ == prev)
                    succ = -1;
                int expected = UTMP_ENCODE_NEXT(curr);
                if (!__atomic_compare_exchange_n(&SHM->utmp_user.next_session[prev], &expected,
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
    if (!SHM)
        return;
    memset(SHM->utmp_user.user_head, 0xff, sizeof(SHM->utmp_user.user_head));
    memset(SHM->utmp_user.next_session, 0, sizeof(SHM->utmp_user.next_session));
    memset(SHM->utmp_user.session_user, 0, sizeof(SHM->utmp_user.session_user));
    for (int i = 0; i < USHM_SIZE; i++) {
        if (SHM->uinfo[i].pid > 0 && SHM->uinfo[i].uid > 0 && SHM->uinfo[i].uid <= MAX_USERS) {
            int uid = SHM->uinfo[i].uid;
            int old_head = SHM->utmp_user.user_head[uid];
            SHM->utmp_user.next_session[i] = UTMP_ENCODE_NEXT(old_head);
            SHM->utmp_user.user_head[uid] = i;
            SHM->utmp_user.session_user[i] = uid;
        }
    }
}

void
remove_from_utmp_user(int uslot, int unum)
{
    if (!SHM || !VALID_USHM_ENTRY(uslot) || unum <= 0 || unum > MAX_USERS)
        return;

    __atomic_store_n(&SHM->utmp_user.session_user[uslot], 0, __ATOMIC_RELEASE);

    int next_val;
    do {
        next_val = __atomic_load_n(&SHM->utmp_user.next_session[uslot], __ATOMIC_ACQUIRE);
        if (UTMP_IS_DELETED(next_val))
            break;
    } while (!__atomic_compare_exchange_n(&SHM->utmp_user.next_session[uslot],
                                          &next_val,
                                          UTMP_MARK_DELETED(next_val),
                                          false,
                                          __ATOMIC_RELEASE,
                                          __ATOMIC_ACQUIRE));

    clean_marked_nodes(unum);
}

void
add_to_utmp_user(int uslot, int unum)
{
    if (!SHM || !VALID_USHM_ENTRY(uslot) || unum <= 0 || unum > MAX_USERS)
        return;

    int old_uid = __atomic_load_n(&SHM->utmp_user.session_user[uslot], __ATOMIC_ACQUIRE);
    if (old_uid > 0 && old_uid <= MAX_USERS) {
        remove_from_utmp_user(uslot, old_uid);
    }

    __atomic_store_n(&SHM->utmp_user.session_user[uslot], unum, __ATOMIC_RELEASE);
    clean_marked_nodes(unum);

    int old_head;
    do {
        old_head = __atomic_load_n(&SHM->utmp_user.user_head[unum], __ATOMIC_ACQUIRE);
        if (old_head == uslot) {
            return;
        }
        __atomic_store_n(&SHM->utmp_user.next_session[uslot], UTMP_ENCODE_NEXT(old_head), __ATOMIC_RELEASE);
    } while (!__atomic_compare_exchange_n(&SHM->utmp_user.user_head[unum],
                                          &old_head,
                                          uslot,
                                          false,
                                          __ATOMIC_RELEASE,
                                          __ATOMIC_ACQUIRE));
}

int
utmp_apply_user(int unum, int (*callback)(userinfo_t *uentp, void *arg), void *arg)
{
    if (!SHM || unum <= 0 || unum > MAX_USERS)
        return 0;
    int uslot = __atomic_load_n(&SHM->utmp_user.user_head[unum], __ATOMIC_ACQUIRE);
    for (int count = 0; count < 32 && VALID_USHM_ENTRY(uslot); count++) {
        int next_val = __atomic_load_n(&SHM->utmp_user.next_session[uslot], __ATOMIC_ACQUIRE);
        int next_slot = UTMP_DECODE_SLOT(next_val);
        if (!UTMP_IS_DELETED(next_val)) {
            userinfo_t *uentp = &SHM->uinfo[uslot];
            if (uentp->uid == unum && uentp->pid > 0) {
                int ret = callback(uentp, arg);
                if (ret != 0)
                    return ret;
            } else {
                break;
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
search_ulistn(int uid, int unum)
{
    if (unum <= 0)
        return NULL;
    struct {
        int n;
        userinfo_t *res;
    } ctx = { unum, NULL };
    utmp_apply_user(uid, _find_nth_cb, &ctx);
    return ctx.res;
}

userinfo_t *
utmp_find(int unum)
{
    return search_ulistn(unum, 1);
}

userinfo_t *
search_ulist_userid(const char *userid)
{
    if (!userid || !*userid)
        return NULL;
    int unum = searchuser(userid, NULL);
    if (unum <= 0)
        return NULL;
    return search_ulist(unum);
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
    int unum = searchuser(userid, NULL);
    if (unum <= 0)
        return NULL;
    struct {
        pid_t pid;
        userinfo_t *res;
    } ctx = { pid, NULL };
    utmp_apply_user(unum, _find_pid_cb, &ctx);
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
    return strcasecmp(SHM->uinfo[uslot_a].userid, SHM->uinfo[uslot_b].userid);
}

static int
cmputmp_snapshot_from(const void *i, const void *j)
{
    int uslot_a = *(const int *)i;
    int uslot_b = *(const int *)j;
    return memcmp(&(SHM->uinfo[uslot_a].from_ip), &(SHM->uinfo[uslot_b].from_ip),
                  sizeof(SHM->uinfo[0].from_ip));
}

int
refresh_utmp_snapshot(int *slots)
{
    if (!slots || !SHM)
        return 0;
    int count = 0;
    for (int i = 0; i < USHM_SIZE; i++) {
        if (SHM->uinfo[i].pid > 0 && SHM->uinfo[i].userid[0])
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
int
setumoney(int uid, int money)
{
    if (uid <= 0 || uid > MAX_USERS)
        return -1;
    __atomic_store_n(&SHM->money[uid - 1], money, __ATOMIC_RELEASE);
    passwd_update_money(uid);
    return money;
}

// Adds money to uid's balance in one atomic step. A debit (money < 0)
// larger than the balance clamps it to 0 with clamp set, or otherwise
// changes nothing and returns -1.
static int
deumoney_cas(int uid, int money, int clamp, const char *fn)
{
    if (uid <= 0 || uid > MAX_USERS) {
	fprintf(stderr, "internal error: %s(%d, %d)\r\n", fn, uid, money);
	return -1;
    }

    int old_m, new_m;
    do {
        old_m = __atomic_load_n(&SHM->money[uid - 1], __ATOMIC_ACQUIRE);
        if (money < 0 && old_m < -money) {
            if (!clamp)
                return -1;
            new_m = 0;
        } else
            new_m = old_m + money;
    } while (!__atomic_compare_exchange_n(&SHM->money[uid - 1], &old_m, new_m,
                                          false, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE));

    passwd_update_money(uid);
    return new_m;
}

int
deumoney(int uid, int money)
{
    return deumoney_cas(uid, money, 1, "deumoney");
}

// Like deumoney(), but when a debit (money < 0) is larger than the balance
// it makes no change and returns -1, instead of clamping the balance to 0
// and reporting success. Callers that must not hand out value on a short
// balance (money transfers, ticket and item purchases) debit through this
// and abort when it fails; that also closes the double-spend race that two
// deumoney() debits allow after a separate, non-atomic balance check.
int
deumoney_if_enough(int uid, int money)
{
    return deumoney_cas(uid, money, 0, "deumoney_if_enough");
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

_Static_assert(offsetof(SHM_t, bchildren) + sizeof(board_children_t) <=
               offsetof(SHM_t, hotboards) +
               sizeof(int) * MAX_BOARD * (MAX_FRIEND + 1),
               "brt does not fit in the space of deprecated_hbfl");

#define BRT_READY 0x31545242	/* "BRT1" */
#define BRT_BUSY  0x30545242	/* "BRT0" */

/*
 * Clears SHM->brt once per SHM (the union space may hold older data).
 */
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
    SHM->Bbusystate = 0;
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
    SHM->Bbusystate = 0;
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
    c->bnumber = SHM->Bnumber;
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
    if ((__atomic_load_n(&c->magic, __ATOMIC_ACQUIRE) != BCHILDREN_MAGIC ||
         c->bnumber != SHM->Bnumber) &&
        __sync_bool_compare_and_swap(&SHM->Bbusystate, 0, 1)) {
        build_board_children();
        SHM->Bbusystate = 0;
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
    return bp && (bp->moderators[0].unum > 0);
}

char *
board_format_moderators(const boardheader_t *bh, char *buf, size_t buflen)
{
    if (!bh || !buf || buflen == 0)
        return buf;

    buf[0] = '\0';

    for (int m = 0; m < MAX_BMs; m++) {
        int uid = bh->moderators[m].unum;
        if (uid > 0 && uid <= MAX_USERS) {
            /* The firstlogin check is removed for performance, but invalid BMs
             * will be moved out weekly by util/check_moderators. This can be
             * added back if we have firstlogin in SHM. */
            const char *uid_name = getuserid(uid);
            if (uid_name && uid_name[0]) {
                if (buf[0] != '\0')
                    strlcat(buf, "/", buflen);
                strlcat(buf, uid_name, buflen);
            }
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
            !(data = gem_get(root, dir, j, files[j].header.filename, &len)))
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
    friend_svc_hbfl_reload(bid);
}

/* 是否通過板友測試. 如果在板友名單中的話傳回 1, 否則為 0 */
int
is_hidden_board_friend(int bid, int uid)
{
    int             i;
    char            buf[PATHLEN];
    const char     *userid;

    assert(0<=bid-1 && bid-1<MAX_BOARD);
    if (uid <= 0)
	return 0;
    i = friend_svc_is_hidden_board_friend(bid, uid);
    if (i >= 0)
	return i;
    userid = getuserid(uid);
    if (!userid || !*userid)
	return 0;
    setbfile(buf, bcache[bid - 1].brdname, FN_VISABLE);
    return userlist_has(buf, userid);
}
