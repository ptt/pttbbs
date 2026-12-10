#include "bbs.h"

// The brc_*() calls (proto.h) on the read marks of BoF (bof/readmarks.c),
// which readmark.svc keeps; these give BoF the user and the board.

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
    bof_bbs_read_marks_set_person(
        cuser.userid, cuser.userlevel != 0,
        login_start_time ? (int64_t)time4_to_time(login_start_time) : 0,
        cuser.firstlogin ? (int64_t)time4_to_time(cuser.firstlogin) : 0);
}

int
brc_initialize(void)
{
    brc_person();
    int r = bof_bbs_read_marks_initialize();
    rdmk_tell_down();
    return r;
}

void
brc_finalize(void)
{
    brc_person();
    bof_bbs_read_marks_finalize();
}

void
brc_update(void)
{
    brc_person();
    bof_bbs_read_marks_update();
}

/**
 * @return number of records in \a boardname
 */
int
brc_initial_board(const char *boardname)
{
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
    brc_person();
    bof_bbs_mark_community_read(bid, is_all_read);
}

void
brc_toggle_read(int bid, time4_t newtime)
{
    brc_person();
    bof_bbs_mark_community_read_until(
        bid, newtime ? (int64_t)time4_to_time(newtime) : 0);
}

void
brc_addlist(const char *fname, time4_t modified)
{
    brc_person();
    bof_mark_post_as_read(&(bof_mark_post_as_read_t){
        .bbs_board_id = currbid, .bbs_post_file = fname,
        .bbs_modified = modified ? (int64_t)time4_to_time(modified) : 0,
        .read = 1 });
}

int
brc_unread_time(int bid, time4_t ftime, time4_t modified)
{
    brc_person();
    return bof_bbs_post_unread_time(
        bid, ftime ? (int64_t)time4_to_time(ftime) : 0,
        modified ? (int64_t)time4_to_time(modified) : 0);
}

int
brc_unread(int bid, const char *fname, time4_t modified)
{
    brc_person();
    return bof_bbs_post_is_unread(
        bid, fname, modified ? (int64_t)time4_to_time(modified) : 0);
}

int
brc_search_read(int bid, time4_t ftime, int forward, time4_t *result)
{
    int64_t r = 0;
    int found;

    brc_person();
    found = bof_bbs_search_read(
        bid, ftime ? (int64_t)time4_to_time(ftime) : 0, forward,
        result ? &r : NULL);
    if (found > 0 && result)
        *result = time_to_time4((time_t)r);
    return found;
}
