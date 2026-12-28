/*
 * community.c - bof (Birds Of Feather), the files backend: changing
 * communities (boards) beyond their header.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The board header of each board is a slot of .BRD, also kept in the board
 * cache (SHM); the directories of a board are boards/<c>/<name>/ (the list
 * and the articles) and man/boards/<c>/<name>/ (the gem area).
 */

#include "../files_int.h"
#include <inttypes.h>
#include "fs.h"
#include "gem_svc.h"

bof_error_t
bof_fs_edit_community(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                      const bof_edit_community_t *req)
{
    boardheader_t bh = *getbcache(req->bbs_board_id);

    // Fewer than BOF_MODERATORS_MAX.
    if ((req->set & BOF_COMMUNITY_MODERATORS) &&
        req->community->nmoderators > MAX_BMs)
        return BOF_ERR_INVALID_BODY_FIELD;
    bof_community_export_stored(&bh, req->community, req->set,
                                req->bbs_attr_mask);
    return store_boardheader(&bh, req->bbs_board_id) == 0 ? BOF_OK :
        BOF_ERR_COULDNT_UPDATE_COMMUNITY;
}

bof_error_t
bof_fs_create_community(void *ctx GCC_UNUSED,
                        const bof_actor_t *actor GCC_UNUSED,
                        const bof_create_community_t *req,
                        bof_create_community_response_t *out)
{
    boardheader_t bh = { .brdname = "" };
    int bid = req->bbs_board_id;

    if (req->community->nmoderators > MAX_BMs)
        return BOF_ERR_INVALID_BODY_FIELD;
    bof_community_export_stored(&bh, req->community, BOF_COMMUNITY_ALL, 0);
    if (bid > 0) {
        if (store_boardheader(&bh, bid) != 0)
            return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
        if (out)
            out->bbs_board_id = bid;
        return BOF_OK;
    }
    // After the last slot; the board cache is loaded again.
    if (append_record(FN_BOARD, &bh, sizeof(bh)) == -1)
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    addbrd_touchcache();
    bid = num_boards();
    if (out)
        out->bbs_board_id = bid;
    return BOF_OK;
}

bof_error_t
bof_fs_remove_community(void *ctx GCC_UNUSED,
                        const bof_actor_t *actor GCC_UNUSED,
                        const bof_remove_community_t *req,
                        bof_remove_community_response_t *out)
{
    char bpath[PATHLEN], root[GEM_ROOT_SIZE], cmd[PATHLEN * 3];

    setbpath(bpath, req->community);
    // The gem area is in gem.svc, removed there; the copy below is of the
    // files of the board only.
    snprintf(root, sizeof(root), "board:%s", req->community);
    gem_root_delete(root);
    // A copy of the files, as the BBS has always kept (the name is checked:
    // no shell characters).
    char tgz[PATHLEN], name[IDLEN + 16];
    snprintf(name, sizeof(name), "%s.tgz", req->community);
    purged_path(tgz, sizeof(tgz), DIR_PURGED_BOARDS, name);
    snprintf(cmd, sizeof(cmd), "/bin/tar zcvf %s %s >/dev/null 2>&1",
             tgz, bpath);
    if (system(cmd) == -1) {
        // Removed all the same, as before.
    }
    RmTree(bpath);
    if (out)
        out->bbs_posts_kept = 0;
    return BOF_OK;
}

// muted/b_<board> in the home of the person: the time the ban ends, then
// the reason (see bof_community_ban_expires_at()).
bof_error_t
bof_fs_ban_from_community(void *ctx GCC_UNUSED,
                          const bof_actor_t *actor GCC_UNUSED,
                          const bof_ban_from_community_t *req)
{
    char path[PATHLEN], reason[STRLEN];
    FILE *fp;

    sethomefile(path, req->person.name, FN_MUTED "/b_");
    strlcat(path, req->community, sizeof(path));
    if (!req->ban)
        return (unlink(path) == 0 || errno == ENOENT) ? BOF_OK :
            BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    sethomefile(reason, req->person.name, FN_MUTED);
    if (!dashd(reason) && mkdir(reason, 0755) != 0)
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    strlcpy(reason, req->reason ? req->reason : "", sizeof(reason));
    for (char *c = reason; *c; c++)
        if (*c == '\n' || *c == '\r')
            *c = ' ';
    UTF8_TO_STORAGE(reason, reason, sizeof(reason));
    if (!(fp = fopen(path, "w")))
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    fprintf(fp, "%" PRId64 "\n%s\n", req->expires, reason);
    fclose(fp);
    return BOF_OK;
}

bof_error_t
bof_fs_rename_community(void *ctx GCC_UNUSED,
                        const bof_actor_t *actor GCC_UNUSED,
                        const bof_bbs_rename_community_t *req)
{
    char src[PATHLEN], dst[PATHLEN];

    setbpath(src, req->community);
    setbpath(dst, req->new_name);
    if (!dashd(src))
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    // Only the case may change (boards/<c>/ is by the first letter).
    if (strcasecmp(req->community, req->new_name) != 0 && dashd(dst))
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    if (Rename(src, dst) != 0)
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    // The gem area follows; a board may have none.
    snprintf(src, sizeof(src), "board:%s", req->community);
    snprintf(dst, sizeof(dst), "board:%s", req->new_name);
    gem_root_rename(src, dst);
    return BOF_OK;
}

// The order of records by the time in their file names.
static int
by_stamp(const void *a, const void *b)
{
    const fileheader_t *fa = a, *fb = b;
    return time4_cmp(get_fhdr_stamp_ts(fa->filename),
                     get_fhdr_stamp_ts(fb->filename));
}

bof_error_t
bof_fs_merge_communities(void *ctx GCC_UNUSED,
                         const bof_actor_t *actor GCC_UNUSED,
                         const bof_bbs_merge_communities_t *req,
                         bof_bbs_merge_communities_response_t *out)
{
    char dir_to[PATHLEN], dir_from[PATHLEN], file_to[PATHLEN];
    char file_from[PATHLEN], bak[PATHLEN];
    char *p_to, *p_from;
    int nto, nfrom, n, i, from_posts = 0, collisions = 0;
    fileheader_t *fh;

    setbfile(dir_to, req->to, FN_DIR);
    setbfile(dir_from, req->from, FN_DIR);
    {
        char bpath[PATHLEN];
        setbpath(bpath, req->to);
        if (!dashd(bpath))
            return BOF_ERR_COULDNT_FIND_COMMUNITY;
        setbpath(bpath, req->from);
        if (!dashd(bpath))
            return BOF_ERR_COULDNT_FIND_COMMUNITY;
    }
    strlcpy(file_to, dir_to, sizeof(file_to));
    strlcpy(file_from, dir_from, sizeof(file_from));
    p_to = strrchr(file_to, '/') + 1;
    p_from = strrchr(file_from, '/') + 1;

    nto = get_num_records(dir_to, sizeof(fileheader_t));
    nfrom = get_num_records(dir_from, sizeof(fileheader_t));
    if (nfrom <= 0)
        return BOF_OK;
    n = nto + nfrom;
    if (!(fh = malloc(n * sizeof(fileheader_t))))
        return BOF_ERR_UNKNOWN;
    if (nto > 0)
        get_records(dir_to, fh, sizeof(*fh), 1, nto);
    get_records(dir_from, fh + nto, sizeof(*fh), 1, nfrom);
    for (i = nto; i < n; i++)
        if (fh[i].filename[0])
            from_posts++;
    // Both lists, in the order of time; of two records of the same file,
    // the last is kept, with the modes of both.
    qsort(fh, n, sizeof(fileheader_t), by_stamp);
    snprintf(bak, sizeof(bak), "%s.bak", dir_to);
    Rename(dir_to, bak);
    for (i = 1; i <= n; i++) {
        if (!fh[i - 1].filename[0])
            continue;
        if (i == n || strcmp(fh[i - 1].filename, fh[i].filename) != 0) {
            fh[i - 1].upvote = fh[i - 1].downvote = 0;
            fh[i - 1].filemode |= 1;
            append_record(dir_to, &fh[i - 1], sizeof(*fh));
            strlcpy(p_to, fh[i - 1].filename,
                    sizeof(file_to) - (p_to - file_to));
            if (!dashf(file_to)) {
                strlcpy(p_from, fh[i - 1].filename,
                        sizeof(file_from) - (p_from - file_from));
                Copy(file_from, file_to);
            }
        } else {
            fh[i].filemode |= fh[i - 1].filemode;
            collisions++;
        }
    }
    free(fh);
    if (out) {
        out->moved = from_posts - collisions;
        out->collisions = collisions;
    }
    return BOF_OK;
}

bof_error_t
bof_fs_rebuild_community(void *ctx GCC_UNUSED,
                         const bof_actor_t *actor GCC_UNUSED,
                         const bof_bbs_rebuild_community_t *req,
                         bof_bbs_rebuild_community_response_t *out)
{
    char bpath[PATHLEN], cmd[PATHLEN * 2];

    setbpath(bpath, req->community);
    if (!dashd(bpath))
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    // buildir reads every article: in the background.
    snprintf(cmd, sizeof(cmd), BBSHOME "/bin/buildir %s &", bpath);
    if (system(cmd) == -1)
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    if (out)
        out->in_background = 1;
    return BOF_OK;
}

bof_error_t
bof_fs_create_community_link(void *ctx GCC_UNUSED,
                             const bof_actor_t *actor GCC_UNUSED,
                             const bof_bbs_community_link_t *req)
{
    int ret = board_links_add(req->bbs_group_id, req->bbs_target_id,
                              req->published);
    if (ret == 0)
        return BOF_OK;
    if (ret == 1)
        return BOF_ERR_BBS_LINK_ALREADY_EXISTS;
    return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
}

bof_error_t
bof_fs_delete_community_link(void *ctx GCC_UNUSED,
                             const bof_actor_t *actor GCC_UNUSED,
                             const bof_bbs_community_link_t *req)
{
    int ret = board_links_delete(req->bbs_group_id, req->bbs_target_id);
    if (ret == 0)
        return BOF_OK;
    if (ret == 1)
        return BOF_ERR_NOT_FOUND;
    return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
}

bof_error_t
bof_fs_remove_community_links(void *ctx GCC_UNUSED,
                              const bof_actor_t *actor GCC_UNUSED,
                              int bbs_board_id, int *count)
{
    int removed = board_links_remove_board(bbs_board_id, NULL, NULL);
    if (removed < 0)
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    if (count)
        *count = removed;
    return BOF_OK;
}
