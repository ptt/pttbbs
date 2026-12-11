/*
 * checkgroups: lists what is wrong with the board groups in .BRD, and with
 * -f fixes what it can.
 *
 * A board is in the group its gid names; the class root is bid 1. This
 * reports gids that are out of range, name an empty slot, a board that is
 * not a group, or the board itself; groups that never reach the root (a
 * loop, or a broken gid above); broken or redundant links in .BRD.links;
 * and BRD_TOP on boards that are not groups. Such boards are
 * listed in no group. Without -f it only reads .BRD and .BRD.links. Exits 1
 * if anything is found.
 *
 * -f moves the boards with a broken gid into LOST_GROUP (made in the first
 * group of the class root if missing), deletes broken or redundant links
 * from .BRD.links, and takes BRD_TOP off boards that are not groups, through
 * BoF as the site runs. Loops are left to be fixed by hand.
 *
 * -d deletes empty groups inside LOST_GROUP through BoF.
 */
#include "bbs.h"

#define LOST_GROUP BN_LOSTGROUP
#define LOST_CLASS "\xa5\xbb\xaf\xb8"      /* the class for this site */
#define LOST_DESC  "\xbf\xf2\xa5\xa2\xb8\x73\xb2\xd5\xb8\xea\xb0\x54" \
                   "\xaa\xba\xac\xdd\xaa\x4f" /* boards that lost their group */

enum {
    FIX_NONE = 0,
    FIX_GID = 1 << 0,
    FIX_TOP = 1 << 1,
};

static boardheader_t *brd;
static int nbrd, problems;
static unsigned char *fixes;
static board_link_t *bad_links;
static int n_bad_links;

static const char *
name_of(int bid)
{
    return (bid >= 1 && bid <= nbrd && brd[bid - 1].brdname[0]) ?
        brd[bid - 1].brdname : "(none)";
}

// The title of bid in w columns at most, not splitting a DBCS character.
static const char *
desc_of(int bid, int w)
{
    static char buf[BTLEN + 1];
    const char *s = brd[bid - 1].desc;
    int i = 0;

    while (s[i] && i < BTLEN) {
        int n = ((unsigned char)s[i] >= 0x80 && s[i + 1]) ? 2 : 1;
        if (i + n > w)
            break;
        memcpy(buf + i, s + i, n);
        i += n;
    }
    buf[i] = '\0';
    return buf;
}

static void
report(int bid, const char *what, int arg, int fix)
{
    problems++;
    fixes[bid - 1] |= fix;
    printf("%5d %-13s %-28s %s %d (%s)\n", bid, name_of(bid),
           desc_of(bid, 28), what, arg, name_of(arg));
}

static int
is_group(int bid)
{
    return bid >= 1 && bid <= nbrd && brd[bid - 1].brdname[0] &&
        (brd[bid - 1].brdattr & BRD_GROUPBOARD);
}

// Whether bid reaches the class root by its gids (bid 1 is the root).
static int
reaches_root(int bid)
{
    int depth;

    for (depth = 0; depth < nbrd && bid != 1; depth++) {
        int gid = brd[bid - 1].gid;
        if (!is_group(gid) || gid == bid)
            return 0;
        bid = gid;
    }
    return bid == 1;
}

// Whether the gids from bid lead back to bid.
static int
in_loop(int bid)
{
    int depth, at = bid;

    for (depth = 0; depth < nbrd; depth++) {
        at = brd[at - 1].gid;
        if (!is_group(at) || at == 1)
            return 0;
        if (at == bid)
            return 1;
    }
    return 0;
}

static int
load_brd(void)
{
    char fn[PATHLEN];
    struct stat st;
    FILE *fp;

    snprintf(fn, sizeof(fn), BBSHOME "/" FN_BOARD);
    if (!(fp = fopen(fn, "rb")) || fstat(fileno(fp), &st) < 0) {
        perror(fn);
        return -1;
    }
    nbrd = st.st_size / sizeof(boardheader_t);
    brd = calloc(nbrd ? nbrd : 1, sizeof(boardheader_t));
    fixes = calloc(nbrd ? nbrd : 1, 1);
    nbrd = fread(brd, sizeof(boardheader_t), nbrd, fp);
    fclose(fp);
    boardheader_storage_to_mem(brd, nbrd);
    return 0;
}

static void
check(void)
{
    int bid, tops = 0, unreachable = 0;

    for (bid = 2; bid <= nbrd; bid++) {
        boardheader_t *bh = &brd[bid - 1];
        int gid = bh->gid;

        if (!bh->brdname[0])
            continue;
        if (bh->brdattr & BRD_TOP) {
            tops++;
            if (!(bh->brdattr & BRD_GROUPBOARD))
                report(bid, "has BRD_TOP but is not a group; gid", gid,
                       FIX_TOP);
        }
        if (gid == bid)
            report(bid, "gid is itself:", gid, FIX_GID);
        else if (gid < 1 || gid > nbrd)
            report(bid, "gid is out of range:", gid, FIX_GID);
        else if (!brd[gid - 1].brdname[0])
            report(bid, "gid is an empty slot:", gid, FIX_GID);
        else if (!is_group(gid))
            report(bid, "gid is not a group:", gid, FIX_GID);
        else if (in_loop(bid))
            report(bid, "is in a loop of groups, through", gid, FIX_NONE);
        else if (!reaches_root(bid))
            unreachable++;

        if (bh->brdattr & BRD_SYMBOLIC)
            report(bid, "legacy BRD_SYMBOLIC in .BRD (run migrate_board_links); gid",
                   gid, FIX_NONE);
    }

    // Check .BRD.links for broken or redundant entries.
    char lfn[PATHLEN];
    snprintf(lfn, sizeof(lfn), BBSHOME "/" FN_BOARD_LINKS);
    board_link_t *links = calloc(MAX_BOARD_LINKS, sizeof(board_link_t));
    bad_links = calloc(MAX_BOARD_LINKS, sizeof(board_link_t));
    int nlinks = links ? board_links_load(lfn, links, MAX_BOARD_LINKS) : 0;
    if (nlinks > MAX_BOARD_LINKS)
        nlinks = MAX_BOARD_LINKS;
    for (int i = 0; i < nlinks; i++) {
        int g = links[i].group_bid, t = links[i].target_bid;
        const char *why = NULL;
        if (g < 1 || g > nbrd || (g != 1 && (!is_group(g) || (brd[g - 1].brdattr & BRD_TOP))))
            why = "link group is invalid";
        else if (t < 1 || t > nbrd || !brd[t - 1].brdname[0])
            why = "link target is gone";
        else if (brd[t - 1].brdattr & BRD_GROUPBOARD)
            why = "link target is a group";
        else if (brd[t - 1].gid == g)
            why = "link is redundant (target already in group)";
        if (why) {
            problems++;
            printf(" link %5d (%-12s) -> %5d (%-12s) %s\n",
                   g, name_of(g), t, name_of(t), why);
            if (bad_links && n_bad_links < MAX_BOARD_LINKS)
                bad_links[n_bad_links++] = links[i];
        }
    }
    free(links);
    if (tops > 1)
        printf("%d boards have BRD_TOP (the hot board group)\n", tops);
    if (unreachable)
        printf("%d boards are under the groups above\n", unreachable);
    printf("%d boards, %d problems\n", nbrd, problems);
}

// The first group listed in the class root (as mbbsd sorts it), or 0.
static int
first_root_group(void)
{
    int n = board_children(1, BRD_GROUP_LL_TYPE_CLASS, NULL, 0), i, bid = 0;
    int *kids = calloc(n + 1, sizeof(int));

    n = board_children(1, BRD_GROUP_LL_TYPE_CLASS, kids, n);
    for (i = 0; i < n && !bid; i++) {
        const boardheader_t *bh = getbcache(kids[i]);
        if ((bh->brdattr & BRD_GROUPBOARD) && !(bh->brdattr & BRD_TOP))
            bid = kids[i];
    }
    free(kids);
    return bid;
}

// The bid of LOST_GROUP, made if missing; 0 on errors.
static int
lost_group(const bof_actor_t *sys)
{
    boardheader_t bh = { 0 };
    bof_create_community_t req = { .bbs_header = &bh };
    bof_create_community_response_t res = { 0 };
    char path[PATHLEN];
    bof_error_t err;
    int bid = getbnum(LOST_GROUP);

    if (bid > 0) {
        if (!(getbcache(bid)->brdattr & BRD_GROUPBOARD)) {
            fprintf(stderr, "%s is not a group.\n", LOST_GROUP);
            return 0;
        }
        return bid;
    }
    if (SHM->Bnumber >= MAX_BOARD) {
        fprintf(stderr, "No slot for %s: .BRD is full.\n", LOST_GROUP);
        return 0;
    }
    strlcpy(bh.brdname, LOST_GROUP, sizeof(bh.brdname));
    strlcpy(bh.bclass, LOST_CLASS, sizeof(bh.bclass));
    strlcpy(bh.desc, LOST_DESC, sizeof(bh.desc));
    bh.brdattr = BRD_GROUPBOARD;
    if (!(bh.gid = first_root_group())) {
        fprintf(stderr, "No group in the class root to put %s in.\n",
                LOST_GROUP);
        return 0;
    }
    setbpath(path, bh.brdname);
    if (Mkdir(path) != 0 && errno != EEXIST) {
        perror(path);
        return 0;
    }
    if ((err = bof_create_community(sys, &req, &res)) != BOF_OK) {
        fprintf(stderr, "Cannot make %s: %s\n", LOST_GROUP,
                bof_error_name(err));
        return 0;
    }
    snprintf(path, sizeof(path), "board:%s", bh.brdname);
    gem_root_create(path);
    printf("made %s (bid %d) in %s\n", LOST_GROUP, res.bbs_board_id,
           getbcache(bh.gid)->brdname);
    return res.bbs_board_id;
}

// Applies the fixes found by check(), each checked again on the live board.
static int
fix(void)
{
    bof_actor_t sys = { .name = "system" };
    int bid, lost = 0, done = 0, failed = 0, need_lost = 0;

    for (bid = 1; bid <= nbrd; bid++)
        need_lost |= fixes[bid - 1] & FIX_GID;
    if (need_lost && !(lost = lost_group(&sys)))
        return -1;
    for (bid = 2; bid <= nbrd; bid++) {
        boardheader_t bh;
        bof_edit_community_t req = { .bbs_board_id = bid, .bbs_header = &bh };
        bof_error_t err;
        int changed = 0;

        if (!fixes[bid - 1] || bid == lost ||
            get_boardheader(&bh, bid) <= 0 ||
            strcmp(bh.brdname, brd[bid - 1].brdname) != 0)
            continue;
        if ((fixes[bid - 1] & FIX_GID) && bh.gid == brd[bid - 1].gid) {
            printf("%5d %-13s gid %d -> %d\n", bid, bh.brdname, bh.gid, lost);
            bh.gid = lost;
            changed = 1;
        }
        if ((fixes[bid - 1] & FIX_TOP) && (bh.brdattr & BRD_TOP) &&
            !(bh.brdattr & BRD_GROUPBOARD)) {
            printf("%5d %-13s BRD_TOP removed\n", bid, bh.brdname);
            bh.brdattr &= ~BRD_TOP;
            changed = 1;
        }
        if (!changed)
            continue;
        if ((err = bof_edit_community(&sys, &req)) != BOF_OK) {
            fprintf(stderr, "%s: %s\n", bh.brdname, bof_error_name(err));
            failed++;
        } else {
            done++;
        }
    }
    for (int i = 0; i < n_bad_links; i++) {
        bof_bbs_community_link_t req = {
            .bbs_group_id = bad_links[i].group_bid,
            .bbs_target_id = bad_links[i].target_bid,
        };
        bof_error_t err = bof_bbs_delete_community_link(&sys, &req);
        if (err != BOF_OK && err != BOF_ERR_NOT_FOUND) {
            fprintf(stderr, "link %d -> %d: %s\n",
                    req.bbs_group_id, req.bbs_target_id, bof_error_name(err));
            failed++;
        } else {
            printf(" link %5d -> %5d removed\n",
                   req.bbs_group_id, req.bbs_target_id);
            done++;
        }
    }
    sort_bcache();
    printf("%d items fixed, %d failed\n", done, failed);
    return failed ? -1 : 0;
}

static int
has_children(int target_bid)
{
    int i, n = num_boards();

    for (i = 0; i < n; i++) {
        const boardheader_t *b = &bcache[i];
        if (!b->brdname[0] || i + 1 == target_bid)
            continue;
        if (b->gid == target_bid)
            return 1;
    }
    return 0;
}

// Deletes empty groups inside LOST_GROUP through BoF.
static int
delete_empty_lost_groups(void)
{
    bof_actor_t sys = { .name = "system" };
    int lost = getbnum(LOST_GROUP);
    int bid, n = num_boards(), done = 0, failed = 0;

    if (lost <= 0 || !(getbcache(lost)->brdattr & BRD_GROUPBOARD)) {
        printf("no %s group\n", LOST_GROUP);
        return 0;
    }
    for (bid = 2; bid <= n; bid++) {
        boardheader_t bh;
        char bname[BRDNAME_SIZE];
        bof_remove_community_t rm = { .community = bname, .removed = 1 };
        bof_remove_community_response_t res;
        bof_edit_community_t ed = { .bbs_board_id = bid, .bbs_header = &bh };
        bof_error_t err;

        if (bid == lost || get_boardheader(&bh, bid) <= 0)
            continue;
        if (bh.gid != lost || !(bh.brdattr & BRD_GROUPBOARD) ||
            (bh.brdattr & BRD_TOP))
            continue;
        if (has_children(bid))
            continue;
        STRLCPY(bname, bh.brdname);
        if ((err = bof_remove_community(&sys, &rm, &res)) != BOF_OK) {
            fprintf(stderr, "%s: %s\n", bname, bof_error_name(err));
            failed++;
            continue;
        }
        bof_bbs_remove_community_links(&sys, bid, NULL);
        memset(&bh, 0, sizeof(bh));
        snprintf(bh.desc, sizeof(bh.desc), "%s deleted by checkgroups", bname);
        if ((err = bof_edit_community(&sys, &ed)) != BOF_OK) {
            fprintf(stderr, "%s: %s\n", bname, bof_error_name(err));
            failed++;
        } else {
            printf("%5d %-13s empty group deleted\n", bid, bname);
            done++;
        }
    }
    if (done)
        sort_bcache();
    printf("%d empty groups deleted, %d failed\n", done, failed);
    return failed ? -1 : 0;
}

int
main(int argc, char **argv)
{
    int opt, do_fix = 0, do_del = 0;

    while ((opt = getopt(argc, argv, "fd")) != -1) {
        switch (opt) {
        case 'f':
            do_fix = 1;
            break;
        case 'd':
            do_del = 1;
            break;
        default:
            fprintf(stderr, "usage: %s [-f] [-d]\n", argv[0]);
            return 2;
        }
    }
    if (optind < argc) {
        fprintf(stderr, "usage: %s [-f] [-d]\n", argv[0]);
        return 2;
    }
    if (load_brd() < 0)
        return 2;
    check();
    if (!do_fix && !do_del)
        return problems ? 1 : 0;
    chdir(BBSHOME);
    attach_SHM();
    if (do_fix && fix() < 0)
        return 1;
    if (do_del && delete_empty_lost_groups() < 0)
        return 1;
    return 0;
}
