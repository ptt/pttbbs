/*
 * record.c - bof (Birds Of Feather), the files of a BBS: the records of
 * posts in a list and their files.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * A board keeps its posts as files (boards/<c>/<board>/M.<stamp>.A.<xxx>)
 * listed in .DIR (fileheader_t records). Deleting a post drops its record
 * or leaves a tombstone record in its place (safe delete: written in place,
 * so the list is neither rewritten nor moves, and its title says why), and
 * moves its content into the time capsule.
 */

#include "../files_int.h"

int
bof_files_update_record(const char *direct, int ent, const char *fhdr_name,
                        void (*change)(fileheader_t *, const void *),
                        const void *ctx, fileheader_t *out)
{
    int fd;
    off_t sz = dashs(direct);
    fileheader_t fhdr;

    // prevent black holes
    if (ent <= 0 || sz < (off_t)sizeof(fileheader_t) * ent ||
        (fd = open(direct, O_RDWR)) < 0)
        return -1;

    // also check if fhdr->filename is same.
    // let sz = base offset
    sz = (sizeof(fileheader_t) * (ent - 1));
    if (lseek(fd, sz, SEEK_SET) < 0 ||
        read(fd, &fhdr, sizeof(fhdr)) != sizeof(fhdr) ||
        strcmp(fhdr.filename, fhdr_name) != 0)
    {
        close(fd);
        return -1;
    }

    change(&fhdr, ctx);

    if (lseek(fd, sz, SEEK_SET) < 0 ||
        write(fd, &fhdr, sizeof(fhdr)) != sizeof(fhdr)) {
        close(fd);
        return -1;
    }
    close(fd);
    if (out) {
        *out = fhdr;
        fileheader_storage_to_mem(out, 1);
    }
    return 0;
}

static int16_t
clamp_int16(int v)
{
    return v < INT16_MIN ? INT16_MIN : v > INT16_MAX ? INT16_MAX : v;
}

struct record_changes {
    time4_t modified;
    const char *title, *owner, *date;
    int upvote_delta, downvote_delta;
    int comments_delta;
    const int32_t *money;
    uint16_t enable_modes, disable_modes;
};

static void
apply_record_changes(fileheader_t *fhdr, const void *ctx)
{
    const struct record_changes *c = ctx;

    if (c->modified != 0)
        fhdr->modified = c->modified;
    if (c->enable_modes)
        fhdr->filemode |= c->enable_modes;
    if (c->disable_modes)
        fhdr->filemode &= ~c->disable_modes;
    if (c->title && *c->title)
        UTF8_TO_STORAGE(c->title, fhdr->title, sizeof(fhdr->title));
    if (c->owner && *c->owner)
        UTF8_TO_STORAGE(c->owner, fhdr->owner, sizeof(fhdr->owner));
    if (c->date && *c->date)
        UTF8_TO_STORAGE(c->date, fhdr->date, sizeof(fhdr->date));
    if (c->money)
        fhdr->money = *c->money;
    // Whole counts, as nest.svc keeps them; the list shows the score capped
    // (MAX_DISPLAY_SCORE).
    if (c->upvote_delta)
        fhdr->upvote = clamp_int16(fhdr->upvote + c->upvote_delta);
    if (c->downvote_delta)
        fhdr->downvote = clamp_int16(fhdr->downvote + c->downvote_delta);
    if (c->comments_delta) {
        int n = (int)fhdr->comments + c->comments_delta;
        fhdr->comments = n < 0 ? 0 : n > 65535 ? 65535 : n;
    }
}

int
bof_files_count_comments(const char *direct, int ent, const char *fhdr_name,
                         int64_t modified, int upvote_delta,
                         int downvote_delta, int comments_delta,
                         fileheader_t *out)
{
    struct record_changes c = {
        .modified = modified ? time_to_time4((time_t)modified) : 0,
        .upvote_delta = upvote_delta,
        .downvote_delta = downvote_delta,
        .comments_delta = comments_delta,
    };
    return bof_files_update_record(direct, ent, fhdr_name,
                                   apply_record_changes, &c, out);
}

int
bof_files_modify_record(const char *direct, int ent, const char *fhdr_name,
                        int64_t modified, const char *title,
                        const char *owner, const char *date, int upvote_delta,
                        int downvote_delta, const int32_t *money,
                        uint16_t enable_modes, uint16_t disable_modes,
                        fileheader_t *out)
{
    struct record_changes c = {
        .modified = modified ? time_to_time4((time_t)modified) : 0,
        .title = title, .owner = owner, .date = date,
        .upvote_delta = upvote_delta, .downvote_delta = downvote_delta,
        .money = money,
        .enable_modes = enable_modes, .disable_modes = disable_modes,
    };
    return bof_files_update_record(direct, ent, fhdr_name,
                                   apply_record_changes, &c, out);
}

void
bof_files_set_tombstone(fileheader_t *fhdr, const char *newtitle,
                        const char *deleter)
{
    char title[BOF_POST_NAME_SIZE], owner[BOF_POST_CREATOR_SIZE];

    MB_TO_UTF8(fhdr->owner, owner, sizeof(owner));
    if (newtitle && *newtitle)
    {
        snprintf(title, sizeof(title), "%s", newtitle);
    }
    else if (!owner[0] ||
             (owner[0] == '-' && owner[1] == 0))
    {
        // Not putting the owner, as we can't tell if it was deleted by a
        // moderator or by the owner.
        snprintf(title, sizeof(title), "%s", bof_str_deleted_title);
    }
    else if (deleter && strcmp(owner, deleter) == 0)
    {
        // Deleted by its owner.
        snprintf(title, sizeof(title), "%s [%s]",
                 bof_str_deleted_title, owner);
    }
    else
    {
        // Removed by a moderator, the system, a sysop or another service.
        snprintf(title, sizeof(title), "%s <%s>",
                 bof_str_removed_title, owner);
    }
    // The fields are rewritten whole: what was after the end of the new value
    // (the old title, file name and author) is cleared, as readers that take
    // a whole field would show it.
    memset(fhdr->title, 0, sizeof(fhdr->title));
    bof_text_export(fhdr->title, sizeof(fhdr->title), title, 0);
    memset(fhdr->filename, 0, sizeof(fhdr->filename));
    strlcpy(fhdr->filename, FN_SAFEDEL, sizeof(fhdr->filename));
    memset(fhdr->owner, 0, sizeof(fhdr->owner));
    strlcpy(fhdr->owner, "-", sizeof(fhdr->owner));
    fhdr->modified = time4(NULL);
}

int
bof_files_tombstone(const char *direct, int ent, const fileheader_t *fhdr,
                    const char *newtitle, const char *deleter)
{
    fileheader_t newfhdr;
    memcpy(&newfhdr, fhdr, sizeof(fileheader_t));
    bof_files_set_tombstone(&newfhdr, newtitle, deleter);
    return substitute_fileheader(direct, fhdr, &newfhdr, ent);
}

int
bof_files_retire(const char *direct, int ent, const fileheader_t *fhdr,
                 const char *newtitle, const char *deleter)
{
    fileheader_t newfhdr = *fhdr;
    bof_files_set_tombstone(&newfhdr, newtitle, deleter);
    if (fhdr->filename[0] && fhdr->filename[1] == '.')
        snprintf(newfhdr.filename, sizeof(newfhdr.filename), ".d%s",
                 fhdr->filename + 2);
    return substitute_fileheader(direct, fhdr, &newfhdr, ent);
}

int
bof_files_delete_content(const char *direct, const fileheader_t *fh,
                         const char *backup_direct, char *backup_path,
                         size_t sz_backup_path, const char *reason,
                         const char *deleter, const char *host)
{
    char fpath[PATHLEN];
    fileheader_t backup = { {0} };
    int backup_failed = DELETE_FILE_CONTENT_SUCCESS;
    time4_t now = time4(NULL);

    if (!is_valid_fileheader(fh) || !fh->filename[0] || !direct)
        return DELETE_FILE_CONTENT_FAILED;

    // A tombstone has no content.
    if (strcmp(fh->filename, FN_SAFEDEL) == 0)
        return DELETE_FILE_CONTENT_SUCCESS;

    if (backup_path) {
        assert(backup_direct);
        assert(sz_backup_path > 0);
        *backup_path = 0;
    }

    // solve source file name
    setdirpath(fpath, direct, fh->filename);
    if (!dashf(fpath))
        return DELETE_FILE_CONTENT_BACKUP_FAILED;

    // FIXME some announcements were made by sym-links, especial for those
    // in mail. we should ignore them.
    if (backup_direct &&
        !dashl(fpath) &&
        strncmp(fh->owner, bof_str_recycle_bin, strlen(bof_str_recycle_bin)) != 0) {

        // FIXME maybe for non-board files we should do this by simply touching
        // file instead of full log.
        if (reason && *reason)
            file_appendf_utf8(fpath, "\n%s%s: %s", bof_str_post_mark,
                              bof_str_delete_reason, reason);
        file_appendf_utf8(fpath, "\n%sDeleted by: %s (%s) %s\n",
                          bof_str_post_mark, deleter ? deleter : "",
                          host ? host : "", Cdatelite4(&now));

        // TODO or only memcpy(&backup, fh, sizeof(backup)); ?
        strlcpy(backup.owner, fh->owner, sizeof(backup.owner));
        strlcpy(backup.date, fh->date, sizeof(backup.date));
        strlcpy(backup.title, fh->title, sizeof(backup.title));
        strlcpy(backup.filename, fh->filename, sizeof(backup.filename));

        if (backup_direct != direct &&
            strcmp(backup_direct, direct) != 0) {
            // need to create a new file entry.
            char *slash = NULL;
            char bakpath[PATHLEN];

            strlcpy(bakpath, backup_direct, sizeof(bakpath));
            slash = strrchr(bakpath, '/');
            if (slash)
                *slash = 0;
            if (stampfile_u(bakpath, &backup) == 0 &&
                Rename(fpath, bakpath) == 0) {
                strlcpy(fpath, bakpath, sizeof(fpath));
            } else {
                backup_direct = NULL;
                backup_failed = 1;
            }
        }

        // now, always backup according to fpath
        if (backup_direct) {
            fileheader_mem_to_storage(&backup);
            if (!timecapsule_archive_new_revision(
                        fpath, &backup, sizeof(backup),
                        backup_path, sz_backup_path))
                backup_failed = DELETE_FILE_CONTENT_BACKUP_FAILED;
        }
    }

    // the file should be already in time capsule
    if (*fpath && unlink(fpath) != 0)
        return DELETE_FILE_CONTENT_FAILED;
    return backup_failed;
}

/* ------------------------------------------------------------------------
 * Removing many posts of a list at once
 * ------------------------------------------------------------------------ */

// Opens fname for writing, replacing a stale one (left by a crash) that is
// more than an hour old.
static int
force_open(const char *fname)
{
    time4_t expire = time4_add(time4(NULL), -3600);

    if (time4_gt(dasht4(fname), expire))
        return -1;
    unlink(fname);
    return OpenCreate(fname, O_WRONLY | O_TRUNC);
}

int
bof_files_prune(const char *direct, uint16_t keep_modes, int keep_records,
                int durable,
                int (*selected)(const fileheader_t *fh, int index, void *ctx),
                void (*removed)(const fileheader_t *fh, void *ctx),
                void *ctx, const char *deleter)
{
    fileheader_t fhdr;
    char path[PATHLEN], newfn[PATHLEN], oldfn[PATHLEN], lockfn[PATHLEN];
    int fdr, fdw, fd, index, count = 0;

    if (keep_records) {
        // Tombstones in place, so positions don't change.
        if ((fd = open(direct, O_RDONLY)) == -1)
            return -1;
        for (index = 1; read_fileheader(fd, &fhdr) == 1; index++) {
            if ((fhdr.filemode & keep_modes) || !selected(&fhdr, index, ctx))
                continue;
            if (bof_files_tombstone(direct, index, &fhdr, NULL, deleter) == 0) {
                count++;
                if (removed)
                    removed(&fhdr, ctx);
            }
        }
        close(fd);
        return count;
    }

    snprintf(newfn, sizeof(newfn), "%s.new", direct);
    snprintf(oldfn, sizeof(oldfn), "%s.old", direct);
    snprintf(lockfn, sizeof(lockfn), "%s.lock", direct);

    if ((fd = OpenCreate(lockfn, O_RDWR | O_APPEND)) == -1)
        return -1;
    flock(fd, LOCK_EX);

    if ((fdr = open(direct, O_RDONLY)) == -1) {
        flock(fd, LOCK_UN);
        close(fd);
        return -1;
    }
    if (((fdw = OpenCreate(newfn, O_WRONLY | O_EXCL)) == -1) &&
        ((fdw = force_open(newfn)) == -1)) {
        close(fdr);
        flock(fd, LOCK_UN);
        close(fd);
        return -1;
    }

    for (index = 1;
         read(fdr, &fhdr, sizeof(fileheader_t)) == sizeof(fileheader_t);
         index++) {
        fileheader_t seen = fhdr;   // the record itself is copied as stored
        fileheader_storage_to_mem(&seen, 1);
        if ((fhdr.filemode & keep_modes) || !selected(&seen, index, ctx)) {
            if (write(fdw, &fhdr, sizeof(fileheader_t)) == -1) {
                close(fdr);
                close(fdw);
                unlink(newfn);
                flock(fd, LOCK_UN);
                close(fd);
                return -1;
            }
        } else {
            setdirpath(path, direct, fhdr.filename);
            unlink(path);
            count++;
            if (removed)
                removed(&seen, ctx);
        }
    }
    close(fdr);
    // On disk before it takes the place of the list, where asked: it
    // holds the lock of the list, which the BBS waits for.
    if (durable && fsync(fdw) != 0) {
        close(fdw);
        unlink(newfn);
        flock(fd, LOCK_UN);
        close(fd);
        return -1;
    }
    close(fdw);
    if (Rename(direct, oldfn) == -1 || Rename(newfn, direct) == -1) {
        flock(fd, LOCK_UN);
        close(fd);
        return -1;
    }
    flock(fd, LOCK_UN);
    close(fd);
    return count;
}

bof_error_t
bof_bbs_name_post(const char *community, bof_post_t *post)
{
    char path[PATHLEN];
    fileheader_t fh;

    if (!community || !is_valid_existing_brdname(community) || !post)
        return BOF_ERR_INVALID_BODY_FIELD;
    setbpath(path, community);
    if (!dashd(path))
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    memset(&fh, 0, sizeof(fh));
    // An empty file takes the name (stamped by the time, as all posts).
    if (stampfile_u(path, &fh) != 0)
        return BOF_ERR_COULDNT_CREATE_POST;
    STRLCPY(post->bbs_post_file, fh.filename);
    STRLCPY(post->bbs_date, fh.date);
    return BOF_OK;
}

int
bof_files_find_archived(const char *direct, const char *filename,
                        fileheader_t *ar)
{
    fileheader_t buf[64];
    int i = timecapsule_get_max_archive_number(direct, sizeof(fileheader_t));

    // The last archived first: a file deleted again after a restore.
    while (i > 0) {
        int n = i < (int)ARRAY_SIZE(buf) ? i : (int)ARRAY_SIZE(buf);
        i -= n;
        if (!timecapsule_get_archive_blobs(direct, i, n, buf, sizeof(buf[0])))
            return 0;
        fileheader_storage_to_mem(buf, n);
        while (n-- > 0) {
            if (strcmp(buf[n].filename, filename) == 0) {
                *ar = buf[n];
                return 1;
            }
        }
    }
    return 0;
}

// Inserts fh into direct in the order of the times in the file names,
// before the first record of a later time, under the lock of the list.
// Returns 0, or -1.
static int
insert_record(const char *direct, const fileheader_t *fh)
{
    char newfn[PATHLEN], lockfn[PATHLEN];
    fileheader_t rec, stored = *fh;
    int fdr, fdw, fd, done = 0, ok = 1;
    int stamp = get_fhdr_stamp_ts(fh->filename);

    // The records are copied as stored; this one is converted to that.
    fileheader_mem_to_storage(&stored);
    snprintf(newfn, sizeof(newfn), "%s.ins", direct);
    snprintf(lockfn, sizeof(lockfn), "%s.lock", direct);
    if ((fd = OpenCreate(lockfn, O_RDWR | O_APPEND)) == -1)
        return -1;
    flock(fd, LOCK_EX);
    fdr = open(direct, O_RDONLY);
    if ((fdw = OpenCreate(newfn, O_WRONLY | O_TRUNC)) == -1) {
        if (fdr >= 0)
            close(fdr);
        flock(fd, LOCK_UN);
        close(fd);
        return -1;
    }
    while (fdr >= 0 && ok &&
           read(fdr, &rec, sizeof(rec)) == (ssize_t)sizeof(rec)) {
        if (!done && rec.filename[0] &&
            time4_gt(get_fhdr_stamp_ts(rec.filename), stamp)) {
            ok = write(fdw, &stored, sizeof(stored)) == (ssize_t)sizeof(stored);
            done = 1;
        }
        ok = ok && write(fdw, &rec, sizeof(rec)) == (ssize_t)sizeof(rec);
    }
    if (ok && !done)
        ok = write(fdw, &stored, sizeof(stored)) == (ssize_t)sizeof(stored);
    if (fdr >= 0)
        close(fdr);
    close(fdw);
    if (!ok || Rename(newfn, direct) != 0) {
        unlink(newfn);
        ok = 0;
    }
    flock(fd, LOCK_UN);
    close(fd);
    return ok ? 0 : -1;
}

int
bof_files_put_back_record(const char *direct, const fileheader_t *fh)
{
    fileheader_t rec;
    int i;

    if ((i = search_dir_by_filename(direct, fh->filename, &rec)) > 0)
        return substitute_fileheader(direct, &rec, fh, i) == 0 ? 0 : -1;
    return insert_record(direct, fh);
}

int
bof_files_restore_content(const char *direct, const fileheader_t *ar,
                          uint16_t filemode, const char *restorer,
                          const char *host, fileheader_t *out)
{
    char path[PATHLEN], revpath[PATHLEN], tmp[PATHLEN];
    fileheader_t restored;
    time4_t now = time4(NULL);
    int maxrev, i;

    if (!direct || !ar || !ar->filename[0] || ar->filename[0] == '.' ||
        strchr(ar->filename, '/'))
        return RESTORE_FILE_CONTENT_FAILED;
    setdirpath(path, direct, ar->filename);
    // Not deleted, or restored already.
    if (dashf(path))
        return RESTORE_FILE_CONTENT_FAILED;
    if ((maxrev = timecapsule_get_max_revision_number(path)) < 1 ||
        !timecapsule_get_by_revision(path, maxrev, revpath, sizeof(revpath)) ||
        !dashf(revpath))
        return RESTORE_FILE_CONTENT_NOT_FOUND;
    // Made aside and linked into place, which fails if something (another
    // restore) put the file back meanwhile.
    snprintf(tmp, sizeof(tmp), "%s.rs%d", path, (int)getpid());
    if (Copy(revpath, tmp) < 0) {
        unlink(tmp);
        return RESTORE_FILE_CONTENT_FAILED;
    }
    file_appendf_utf8(tmp, "\n%sRestored by: %s (%s) %s\n",
                      bof_str_post_mark, restorer ? restorer : "",
                      host ? host : "", Cdatelite4(&now));
    i = link(tmp, path);
    unlink(tmp);
    if (i != 0)
        return RESTORE_FILE_CONTENT_FAILED;

    // The archive keeps the author, date, title and file name.
    memset(&restored, 0, sizeof(restored));
    strlcpy(restored.filename, ar->filename, sizeof(restored.filename));
    strlcpy(restored.owner, ar->owner, sizeof(restored.owner));
    strlcpy(restored.date, ar->date, sizeof(restored.date));
    strlcpy(restored.title, ar->title, sizeof(restored.title));
    restored.modified = dasht4(path);
    restored.filemode = filemode;

    // In place of its record, if only the file was gone, or else into the
    // list in the order of time (a tombstone, FN_SAFEDEL, stays).
    if (bof_files_put_back_record(direct, &restored) != 0) {
        unlink(path);
        return RESTORE_FILE_CONTENT_FAILED;
    }
    if (out)
        *out = restored;
    return RESTORE_FILE_CONTENT_SUCCESS;
}
