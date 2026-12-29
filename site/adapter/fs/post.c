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

#include "../files_int.h"
#include "fs.h"

// What DeletePost and RemovePost share: the record is dropped (or replaced
// by a tombstone, titled by default after whether deleter is its owner),
// and the content archived in the same list.
static bof_error_t
drop_post(const bof_actor_t *actor, const bof_post_ref_t *post,
          int keep_record, const char *title, const char *reason,
          bof_post_result_t *out)
{
    fileheader_t rec;
    const fileheader_t *fh = record_of(post->bbs_header, &rec);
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

    if (!req->removed)
        return BOF_ERR_INVALID_BODY_FIELD;
    return drop_post(actor, &req->post, req->bbs_keep_record,
                     title, req->reason, out);
}

// The record of post at its position, changed as asked; out gets it.
static bof_error_t
change_record(const bof_post_ref_t *post, int64_t modified,
              const char *title, const int32_t *money,
              uint16_t enable, uint16_t disable,
              bof_post_response_t *out)
{
    fileheader_t rec;
    const fileheader_t *fh = record_of(post->bbs_header, &rec);
    fileheader_t updated;

    if (!post->bbs_dir || !fh || post->bbs_index <= 0 || !fh->filename[0])
        return BOF_ERR_INVALID_BODY_FIELD;
    if (bof_files_modify_record(post->bbs_dir, post->bbs_index, fh->filename,
                                modified, title, NULL, NULL, 0, 0,
                                money, enable, disable,
                                &updated) != 0)
        return BOF_ERR_COULDNT_FIND_POST;
    if (out && out->bbs_header)
        bof_post_import(out->bbs_header, &updated);
    return BOF_OK;
}

// An edit with the body in memory: written to a file in the storage
// encoding, from the version there now if none is given.
static bof_error_t
edit_with_body(const bof_actor_t *actor, const bof_edit_post_t *req,
               bof_post_response_t *out)
{
    char path[PATHLEN];
    size_t sz = strlen(req->body) * 2 + 1;
    char *stored = malloc(sz);
    bof_post_version_t ver;
    bof_edit_post_t rec = *req;
    bof_error_t err;
    FILE *fp;

    if (!stored)
        return BOF_ERR_UNKNOWN;
    scratch_path(path, sizeof(path), "bof_edit");
    if (!req->bbs_body_version &&
        (err = bof_fs_bbs_get_post_body(NULL, &req->post, path, &ver)) != BOF_OK) {
        free(stored);
        return err;
    }
    UTF8_TO_STORAGE(req->body, stored, sz);
    if (!(fp = fopen(path, "w"))) {
        free(stored);
        return BOF_ERR_UNKNOWN;
    }
    fputs(stored, fp);
    free(stored);
    if (fclose(fp) != 0) {
        unlink(path);
        return BOF_ERR_UNKNOWN;
    }
    rec.body = NULL;
    rec.bbs_body_path = path;
    if (!rec.bbs_body_version)
        rec.bbs_body_version = &ver;
    err = bof_fs_edit_post(NULL, actor, &rec, out);
    unlink(path);
    return err;
}

bof_error_t
bof_fs_edit_post(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                 const bof_edit_post_t *req, bof_post_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    int64_t modified = req->bbs_modified;

    if (out)
        out->bbs_body_saved = 0;
    if ((req->bbs_body_format &&
         *req->bbs_body_format != BOF_BODY_FORMAT_BBS) || req->bbs_body_only)
        return BOF_ERR_BBS_STORAGE_NOT_SUPPORTED;
    if (req->body)
        return edit_with_body(actor, req, out);
    if (req->bbs_body_path) {
        char path[PATHLEN], note[STRLEN];
        time4_t oldmt;
        int saved = 0;
        bof_error_t err;

        if (!req->bbs_body_version || !post->bbs_dir || !post->bbs_header ||
            !post->bbs_header->bbs_post_file[0])
            return BOF_ERR_INVALID_BODY_FIELD;
        setdirpath(path, post->bbs_dir, post->bbs_header->bbs_post_file);
        // The revision kept tells when the content it has was made.
        oldmt = dasht4(path);
        snprintf(note, sizeof(note), "\n%sLast modified: %s",
                 bof_str_post_mark, Cdatelite4(&oldmt));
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
    return change_record(&req->post, 0, NULL, NULL,
                         req->enable, req->disable, out);
}

static int
valid_ref(const bof_post_ref_t *post)
{
    fileheader_t rec;
    const fileheader_t *fh = record_of(post->bbs_header, &rec);
    return post->bbs_dir && fh && post->bbs_index > 0 && fh->filename[0];
}

bof_error_t
bof_fs_bbs_hide_record(const bof_post_ref_t *post, int hidden,
                       bof_post_response_t *out)
{
    if (!valid_ref(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (bof_bbs_post_hidden(post->bbs_header) != !!hidden)
        return change_record(post, 0, NULL, NULL, hidden ? FILE_HIDE : 0,
                             hidden ? 0 : FILE_HIDE, out);
    if (out && out->bbs_header)
        *out->bbs_header = *post->bbs_header;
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
    fileheader_t rec;
    const fileheader_t *fh = record_of(post->bbs_header, &rec);
    char path[PATHLEN], tmp[PATHLEN];
    int fd = -1, rev = 0;
    bof_error_t err;

    if (!valid_ref(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (fh->filename[0] != 'M')
        return BOF_ERR_INVALID_BODY_FIELD;
    setdirpath(path, post->bbs_dir, fh->filename);
    if (bof_bbs_post_hidden(post->bbs_header) == !!req->hidden) {
        if (out && out->bbs_header)
            *out->bbs_header = *post->bbs_header;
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
    } else {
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
        return change_record(&req->post, 0, NULL, NULL,
                             FILE_BOTTOM | FILE_MARKED, 0, out);
    return change_record(&req->post, 0, NULL, NULL,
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
    char path[PATHLEN], note[ANSILINELEN];
    time4_t now = time4(NULL);

    if (!valid_ref(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (bof_files_update_record(post->bbs_dir, post->bbs_index,
                                post->bbs_header->bbs_post_file, reset_score,
                                NULL, &updated) != 0)
        return BOF_ERR_COULDNT_FIND_POST;
    if (out && out->bbs_header)
        bof_post_import(out->bbs_header, &updated);
    // Readers of the post see who did it.
    setdirpath(path, post->bbs_dir, post->bbs_header->bbs_post_file);
    if (dashf(path)) {
        bof_format_text(note, sizeof(note), bof_str_note_score_reset,
                        actor && actor->name ? actor->name : "",
                        Cdatelite4(&now));
        file_appendf_utf8(path, "%s%s", bof_str_ref_mark, note);
    }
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
    bof_post_t hdr;
    fileheader_t fh;
    char path[PATHLEN], tmp[PATHLEN];
    int named = 0, placed = 0;

    if (!req->bbs_dir || !req->bbs_header ||
        (req->bbs_content_path && req->body))
        return BOF_ERR_INVALID_BODY_FIELD;
    hdr = *req->bbs_header;
    if (req->name && *req->name)
        strlcpy(hdr.name, req->name, sizeof(hdr.name));
    if (!record_of(&hdr, &fh))
        return BOF_ERR_INVALID_BODY_FIELD;
    // Markdown is rendered by nest.svc; files keep only what the BBS shows.
    if (req->bbs_body_format != BOF_BODY_FORMAT_BBS)
        return BOF_ERR_BBS_STORAGE_NOT_SUPPORTED;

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
            bof_files_write_post(tmp, hdr.creator_name, req->bbs_nickname,
                                 req->community, hdr.name, time4(NULL),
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

    int at = append_fileheader(req->bbs_dir, &fh);
    if (at == -1) {
        if (named || placed)
            unlink(path);
        return BOF_ERR_COULDNT_CREATE_POST;
    }
    // The whole title: fh.title is cut short in UTF-8.
    if (NEED_STORAGE_CONV && req->name && *req->name && at > 0)
        bof_files_modify_record(req->bbs_dir, at, fh.filename, 0, req->name,
                                NULL, NULL, 0, 0, NULL, 0, 0, NULL);
    if (out && out->bbs_header)
        bof_post_import(out->bbs_header, &fh);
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
    n = bof_fs_prune(req->bbs_dir, 0, 0, 1, req->bbs_selected, NULL,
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
            !req->bbs_selected(BOF_POST(&fh), index, req->bbs_ctx))
            continue;
        // With the reason, as RemovePost appends it.
        bof_files_delete_content(req->bbs_dir, &fh, req->bbs_dir, NULL, 0,
                                 req->reason, deleter,
                                 actor ? actor->from : NULL);
    }
    close(fd);

    n = bof_fs_prune(req->bbs_dir, req->bbs_keep_modes, req->bbs_keep_record,
                     0, req->bbs_selected, req->bbs_removed, req->bbs_ctx,
                     deleter);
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
    fileheader_t restored, rec;
    const fileheader_t *archived = record_of(req->bbs_archived, &rec);

    if (!req->bbs_dir || !archived)
        return BOF_ERR_INVALID_BODY_FIELD;
    switch (bof_files_restore_content(req->bbs_dir, archived, 0,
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
        bof_post_import(out->bbs_header, &restored);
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

    setdirpath(path, post->bbs_dir, post->bbs_header->bbs_post_file);
    n = timecapsule_get_max_revision_number(path);
    *count = n > 0 ? n : 0;
    return BOF_OK;
}

bof_error_t
bof_fs_get_post_revision_file(void *ctx GCC_UNUSED, const bof_post_ref_t *post,
                              int rev, char *path, size_t sz)
{
    char base[PATHLEN];

    setdirpath(base, post->bbs_dir, post->bbs_header->bbs_post_file);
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

    setdirpath(base, req->post.bbs_dir, req->post.bbs_header->bbs_post_file);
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
    fileheader_t *fhs;
    int n;

    out->bbs_total = total > 0 ? total : 0;
    n = out->bbs_total - req->start;
    if (n > req->limit)
        n = req->limit;
    if (n <= 0)
        return BOF_OK;
    // All of them, or none (it returns whether it could).
    if (!(fhs = calloc(n, sizeof(*fhs))))
        return BOF_ERR_UNKNOWN;
    if (timecapsule_get_archive_blobs(req->bbs_dir, req->start, n, fhs,
                                      sizeof(*fhs))) {
        for (int i = 0; i < n; i++)
            bof_post_import_stored(&out->posts[i], &fhs[i]);
        out->count = n;
    }
    free(fhs);
    return BOF_OK;
}
