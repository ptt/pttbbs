/*
 * post.c - bof (Birds Of Feather), the files backend: posts kept in the
 * files of a board.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The calls of bof.h on posts, done with the records and files of a board
 * (files/record.c, files/content.c) and the time capsule.
 */

#include "../bof_int.h"
#include "bof_fs.h"

// What DeletePost and RemovePost share: the record is dropped (or replaced
// by a tombstone, titled by default after whether deleter is its owner),
// and the content archived in the same list.
static bof_error_t
drop_post(const bof_actor_t *actor, const bof_post_ref_t *post,
          int keep_record, const char *title, const char *reason,
          bof_post_result_t *out)
{
    const fileheader_t *fh = post->bbs_header;
    const char *deleter = actor ? actor->name : NULL;

    memset(out, 0, sizeof(*out));
    if (!post->bbs_dir || !fh || post->bbs_index <= 0 || !fh->filename[0])
        return BOF_ERR_INVALID_BODY_FIELD;

    if (keep_record &&
        bof_files_tombstone(post->bbs_dir, post->bbs_index, fh, title,
                            deleter) == 0)
        out->bbs_record_kept = 1;
    else if (delete_fileheader(post->bbs_dir, fh, post->bbs_index) != 0)
        return BOF_ERR_COULDNT_FIND_POST;

    out->bbs_content_result = bof_files_delete_content(
            post->bbs_dir, fh, post->bbs_dir, out->bbs_archived_path,
            sizeof(out->bbs_archived_path), reason, deleter,
            actor ? actor->from : NULL);
    return BOF_OK;
}

bof_error_t
bof_fs_delete_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                   const bof_delete_post_t *req, bof_post_result_t *out)
{
    if (!req->deleted)
        return BOF_ERR_INVALID_BODY_FIELD;
    return drop_post(actor, &req->post, req->bbs_keep_record,
                     req->bbs_title, NULL, out);
}

bof_error_t
bof_fs_remove_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                   const bof_remove_post_t *req, bof_post_result_t *out)
{
    const char *title = req->bbs_title;
    const fileheader_t *fh = req->post.bbs_header;

    if (!req->removed)
        return BOF_ERR_INVALID_BODY_FIELD;
    // The tombstone of an anonymous post can not tell by its owner that it
    // was removed rather than deleted: say it.
    if ((!title || !*title) && fh && (fh->filemode & FILE_ANONYMOUS))
        title = STR_SAFEREMOVE_TITLE;
    return drop_post(actor, &req->post, req->bbs_keep_record,
                     title, req->reason, out);
}

// The record of post at its position, changed as asked; out gets it.
static bof_error_t
change_record(const bof_post_ref_t *post, int32_t modified,
              const char *title, const char *owner,
              const char *date, const int32_t *money,
              uint16_t enable, uint16_t disable,
              bof_post_response_t *out)
{
    const fileheader_t *fh = post->bbs_header;
    fileheader_t updated;
    int32_t multi;

    if (!post->bbs_dir || !fh || post->bbs_index <= 0 || !fh->filename[0])
        return BOF_ERR_INVALID_BODY_FIELD;
    if (money)
        multi = *money;
    if (bof_files_modify_record(post->bbs_dir, post->bbs_index, fh->filename,
                                modified, title, owner, date, 0, 0,
                                money ? &multi : NULL, enable, disable,
                                &updated) != 0)
        return BOF_ERR_COULDNT_FIND_POST;
    if (out && out->bbs_header)
        *out->bbs_header = updated;
    return BOF_OK;
}

bof_error_t
bof_fs_edit_post(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                 const bof_edit_post_t *req, bof_post_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    int32_t modified = req->bbs_modified;

    if (out)
        out->bbs_body_saved = 0;
    if (req->bbs_body_path) {
        char path[PATHLEN], note[STRLEN];
        time4_t oldmt;
        int saved = 0;
        bof_error_t err;

        if (!req->bbs_body_version || !post->bbs_dir || !post->bbs_header ||
            !post->bbs_header->filename[0])
            return BOF_ERR_INVALID_BODY_FIELD;
        setdirpath(path, post->bbs_dir, post->bbs_header->filename);
        // The revision kept tells when the content it has was made.
        oldmt = dasht4(path);
        snprintf(note, sizeof(note), "\n" STR_POST_MARK "Last modified: %s",
                 Cdatelite(&oldmt));
        err = bof_files_replace_post(path, req->bbs_body_path,
                                     req->bbs_body_version,
                                     !req->bbs_no_revision, note, &saved);
        if (out)
            out->bbs_body_saved = saved;
        if (!saved)
            return err;
        if (!modified)
            modified = dasht4(path);
    }
    return change_record(post, modified, req->name,
                         req->bbs_owner, req->bbs_date,
                         req->bbs_money, 0, 0, out);
}

bof_error_t
bof_fs_bbs_set_post_modes(void *ctx GCC_UNUSED,
                          const bof_actor_t *actor GCC_UNUSED,
                          const bof_bbs_set_post_modes_t *req,
                          bof_post_response_t *out)
{
    if (!req->enable && !req->disable)
        return BOF_ERR_INVALID_BODY_FIELD;
    return change_record(&req->post, 0, NULL, NULL, NULL, NULL,
                         req->enable, req->disable, out);
}

static int
valid_ref(const bof_post_ref_t *post)
{
    const fileheader_t *fh = post->bbs_header;
    return post->bbs_dir && fh && post->bbs_index > 0 && fh->filename[0];
}

// An older lock left the content of the post name (M.<stamp>) in dir as
// X.<stamp> or L.<stamp>: moves it back over M.<stamp>. Returns 1 if moved,
// 0 if none, -1 on errors.
static int
restore_locked_file(const char *dir, const char *name)
{
    char old[FNLEN + 1], src[PATHLEN], dst[PATHLEN];

    setdirpath(dst, dir, name);
    strlcpy(old, name, sizeof(old));
    for (const char *p = "XL"; *p; p++) {
        old[0] = *p;
        setdirpath(src, dir, old);
        if (access(src, F_OK) == 0)
            return Rename(src, dst) == 0 ? 1 : -1;
    }
    return 0;
}

bof_error_t
bof_fs_bbs_hide_record(const bof_post_ref_t *post, int hidden,
                       bof_post_response_t *out)
{
    const fileheader_t *fh = post->bbs_header;
    fileheader_t updated;

    if (!valid_ref(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    updated = *fh;
    if (updated.filename[0] == 'L' && updated.filename[1] == '.')
        updated.filename[0] = 'M';
    if (hidden)
        updated.filemode |= FILE_HIDE;
    else
        updated.filemode &= ~FILE_HIDE;
    if (memcmp(&updated, fh, sizeof(updated)) != 0 &&
        substitute_fileheader(post->bbs_dir, fh, &updated,
                              post->bbs_index) != 0)
        return BOF_ERR_COULDNT_FIND_POST;
    if (out && out->bbs_header)
        *out->bbs_header = updated;
    return BOF_OK;
}

// Hiding keeps the file in the time capsule and leaves the header with a
// placeholder; showing pops that revision back. The placeholder stays
// flock()ed until the record has FILE_HIDE, which comments check under it.
bof_error_t
bof_fs_bbs_hide_post(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                     const bof_bbs_hide_post_t *req, bof_post_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    const fileheader_t *fh = post->bbs_header;
    char name[FNLEN + 1], path[PATHLEN], tmp[PATHLEN];
    int legacy, moved, fd = -1, rev = 0;
    bof_error_t err;

    if (!valid_ref(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    // An older lock named the record L.<stamp>, and its file X.<stamp>.
    legacy = fh->filename[0] == 'L' && fh->filename[1] == '.';
    if (fh->filename[0] != 'M' && !legacy)
        return BOF_ERR_INVALID_BODY_FIELD;
    strlcpy(name, fh->filename, sizeof(name));
    name[0] = 'M';
    setdirpath(path, post->bbs_dir, name);
    if ((moved = restore_locked_file(post->bbs_dir, name)) < 0)
        return BOF_ERR_COULDNT_UPDATE_POST;
    if (bof_bbs_post_hidden(fh) == !!req->hidden && !legacy && !moved) {
        if (out && out->bbs_header)
            *out->bbs_header = *fh;
        return BOF_OK;
    }

    if (req->hidden) {
        snprintf(tmp, sizeof(tmp), "%s.hide", path);
        if (bof_files_write_hidden(path, tmp) != 0 ||
            (fd = open(tmp, O_RDONLY)) < 0 || flock(fd, LOCK_EX) != 0 ||
            (dashf(path) && !(rev = timecapsule_add_revision(path))) ||
            Rename(tmp, path) != 0) {
            if (rev)
                timecapsule_pop_revision(path, path);
            unlink(tmp);
            if (fd >= 0)
                close(fd);
            return BOF_ERR_COULDNT_UPDATE_POST;
        }
    } else if (!moved) {
        // None if it never had content: then only the flag goes.
        timecapsule_pop_revision(path, path);
    }
    err = bof_fs_bbs_hide_record(post, req->hidden, out);
    if (err != BOF_OK && rev)
        timecapsule_pop_revision(path, path);
    if (fd >= 0)
        close(fd);
    return err;
}

bof_error_t
bof_fs_feature_post(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                    const bof_feature_post_t *req, bof_post_response_t *out)
{
    if (req->featured)
        return change_record(&req->post, 0, NULL, NULL, NULL, NULL,
                             FILE_BOTTOM | FILE_MARKED, 0, out);
    return change_record(&req->post, 0, NULL, NULL, NULL, NULL,
                         0, FILE_BOTTOM, out);
}

static void
reset_score(fileheader_t *fhdr, const void *ctx GCC_UNUSED)
{
    fhdr->upvote = fhdr->downvote = 0;
}

bof_error_t
bof_fs_bbs_reset_post_score(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                            const bof_bbs_reset_post_score_t *req,
                            bof_post_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    fileheader_t updated;
    char path[PATHLEN];
    time4_t now = time4(NULL);

    if (!valid_ref(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (bof_files_update_record(post->bbs_dir, post->bbs_index,
                                post->bbs_header->filename, reset_score,
                                NULL, &updated) != 0)
        return BOF_ERR_COULDNT_FIND_POST;
    if (out && out->bbs_header)
        *out->bbs_header = updated;
    // Readers of the post see who did it.
    setdirpath(path, post->bbs_dir, post->bbs_header->filename);
    if (dashf(path))
        file_appendf(path, STR_REF_MARK STR_SCORE_RESET_NOTE,
                     actor && actor->name ? actor->name : "",
                     Cdatelite(&now));
    return BOF_OK;
}

// The directory of a list (bbs_dir without its file name), into dir.
static int
list_directory(const char *bbs_dir, char *dir, size_t sz)
{
    const char *slash = strrchr(bbs_dir, '/');
    size_t n = slash ? (size_t)(slash - bbs_dir) : 0;

    if (!n || n >= sz)
        return -1;
    memcpy(dir, bbs_dir, n);
    dir[n] = '\0';
    return 0;
}

bof_error_t
bof_fs_create_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                   const bof_create_post_t *req, bof_post_response_t *out)
{
    fileheader_t fh;
    char path[PATHLEN], tmp[PATHLEN];
    int named = 0, placed = 0;

    if (!req->bbs_dir || !req->bbs_header ||
        (req->bbs_content_path && req->body))
        return BOF_ERR_INVALID_BODY_FIELD;
    fh = *req->bbs_header;

    // Named here, in the directory of the list.
    if (!fh.filename[0]) {
        if (list_directory(req->bbs_dir, path, sizeof(path)) != 0 ||
            stampfile_u(path, &fh) != 0)
            return BOF_ERR_COULDNT_CREATE_POST;
        named = 1;
    } else {
        if (strchr(fh.filename, '/'))
            return BOF_ERR_INVALID_BODY_FIELD;
        setdirpath(path, req->bbs_dir, fh.filename);
    }

    // The content, written aside and moved into place at once.
    if (req->bbs_content_path || req->body) {
        snprintf(tmp, sizeof(tmp), "%s.new%d", path, (int)getpid());
        if (req->body ?
            bof_files_write_post(tmp, fh.owner, req->bbs_nickname,
                                 req->community, fh.title, time4(NULL),
                                 req->body, actor ? actor->from : NULL) :
            (Copy(req->bbs_content_path, tmp) ||
             bof_files_append_site_sig(tmp, req->bbs_from, req->bbs_url))) {
            unlink(tmp);
            if (named)
                unlink(path);
            return BOF_ERR_COULDNT_CREATE_POST;
        }
        if (Rename(tmp, path) != 0) {
            unlink(tmp);
            if (named)
                unlink(path);
            return BOF_ERR_COULDNT_CREATE_POST;
        }
        placed = 1;
        // A post given whole (body) gets the time of its file; a
        // caller that wrote the file keeps the time it set in the
        // record (none for anonymous posts).
        if (req->body)
            fh.modified = dasht4(path);
    }

    if (append_fileheader(req->bbs_dir, &fh) == -1) {
        if (named || placed)
            unlink(path);
        return BOF_ERR_COULDNT_CREATE_POST;
    }
    if (out && out->bbs_header)
        *out->bbs_header = fh;
    return BOF_OK;
}

bof_error_t
bof_fs_purge_posts(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                   const bof_purge_posts_t *req, int *count)
{
    int n;

    *count = 0;
    if (!req->bbs_dir || !req->bbs_selected)
        return BOF_ERR_INVALID_BODY_FIELD;
    // The records go and their files are unlinked, unarchived.
    // Durable, as expire always made it.
    n = bof_files_prune(req->bbs_dir, 0, 0, 1, req->bbs_selected, NULL,
                        req->bbs_ctx, actor ? actor->name : NULL);
    if (n < 0)
        return BOF_ERR_COULDNT_UPDATE_POST;
    *count = n;
    return BOF_OK;
}

bof_error_t
bof_fs_remove_posts(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                    const bof_remove_posts_t *req, int *count)
{
    const char *deleter = actor ? actor->name : NULL;
    fileheader_t fh;
    int fd, index, n;

    *count = 0;
    if (!req->bbs_dir || !req->bbs_selected)
        return BOF_ERR_INVALID_BODY_FIELD;

    // First archive the content of each, while the records are all there;
    // then drop the records (or leave tombstones) at once.
    if ((fd = open(req->bbs_dir, O_RDONLY)) < 0)
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    for (index = 1; read_fileheader(fd, &fh) == 1; index++) {
        if ((fh.filemode & req->bbs_keep_modes) ||
            !req->bbs_selected(&fh, index, req->bbs_ctx))
            continue;
        // With the reason, as RemovePost appends it.
        bof_files_delete_content(req->bbs_dir, &fh, req->bbs_dir, NULL, 0,
                                 req->reason, deleter,
                                 actor ? actor->from : NULL);
    }
    close(fd);

    n = bof_files_prune(req->bbs_dir, req->bbs_keep_modes,
                        req->bbs_keep_record, 0, req->bbs_selected,
                        req->bbs_removed, req->bbs_ctx, deleter);
    if (n < 0)
        return BOF_ERR_COULDNT_UPDATE_POST;
    *count = n;
    return BOF_OK;
}

bof_error_t
bof_fs_bbs_restore_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                        const bof_bbs_restore_post_t *req,
                        bof_post_response_t *out)
{
    fileheader_t restored;

    if (!req->bbs_dir || !req->bbs_archived)
        return BOF_ERR_INVALID_BODY_FIELD;
    switch (bof_files_restore_content(req->bbs_dir, req->bbs_archived, 0,
                                      actor ? actor->name : NULL,
                                      actor ? actor->from : NULL,
                                      &restored)) {
    case RESTORE_FILE_CONTENT_SUCCESS:
        break;
    case RESTORE_FILE_CONTENT_NOT_FOUND:
        return BOF_ERR_COULDNT_FIND_POST;
    default:
        return BOF_ERR_COULDNT_UPDATE_POST;
    }
    if (out && out->bbs_header)
        *out->bbs_header = restored;
    return BOF_OK;
}

/* ------------------------------------------------------------------------
 * The time capsule: versions of posts and the recycle bin
 * ------------------------------------------------------------------------ */

bof_error_t
bof_fs_get_post_revisions(void *ctx GCC_UNUSED, const bof_post_ref_t *post,
                          int *count)
{
    char path[PATHLEN];
    int n;

    setdirpath(path, post->bbs_dir, post->bbs_header->filename);
    n = timecapsule_get_max_revision_number(path);
    *count = n > 0 ? n : 0;
    return BOF_OK;
}

bof_error_t
bof_fs_get_post_revision_file(void *ctx GCC_UNUSED, const bof_post_ref_t *post,
                              int rev, char *path, size_t sz)
{
    char base[PATHLEN];

    setdirpath(base, post->bbs_dir, post->bbs_header->filename);
    if (!timecapsule_get_by_revision(base, rev, path, sz) || !dashf(path))
        return BOF_ERR_COULDNT_FIND_POST;
    return BOF_OK;
}

bof_error_t
bof_fs_list_post_revisions(void *ctx GCC_UNUSED,
                           const bof_bbs_list_post_revisions_t *req,
                           bof_bbs_list_post_revisions_response_t *out)
{
    char base[PATHLEN], path[PATHLEN];
    int total;

    setdirpath(base, req->post.bbs_dir, req->post.bbs_header->filename);
    total = timecapsule_get_max_revision_number(base);
    out->bbs_total = total > 0 ? total : 0;
    // The files keep only the content: the time is that of its file.
    for (int i = req->start; i < out->bbs_total && out->count < req->limit;
         i++) {
        bof_bbs_post_revision_t *r = &out->revisions[out->count++];
        memset(r, 0, sizeof(*r));
        r->number = i + 1;
        if (timecapsule_get_by_revision(base, r->number, path, sizeof(path)))
            r->edited_at = dasht4(path);
    }
    return BOF_OK;
}

bof_error_t
bof_fs_list_archived_posts(void *ctx GCC_UNUSED,
                          const bof_bbs_list_archived_posts_t *req,
                          bof_bbs_list_archived_posts_response_t *out)
{
    int total = timecapsule_get_max_archive_number(req->bbs_dir,
                                                   sizeof(fileheader_t));
    int n;

    out->bbs_total = total > 0 ? total : 0;
    n = out->bbs_total - req->start;
    if (n > req->limit)
        n = req->limit;
    if (n <= 0)
        return BOF_OK;
    // All of them, or none (it returns whether it could).
    if (timecapsule_get_archive_blobs(req->bbs_dir, req->start, n,
                                      out->posts, sizeof(fileheader_t))) {
        fileheader_storage_to_mem(out->posts, n);
        out->count = n;
    }
    return BOF_OK;
}
