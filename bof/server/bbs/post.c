/*
 * post.c - what flows do with posts. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

// The account that wrote fh, or "": names of accounts that are gone may be
// others' now, who must not get the mails and fees of the old posts.
static void
author_of(const fileheader_t *fh, char *out, size_t sz)
{
    bof_person_t p;
    char uid[IDLEN + 1] = "";
    uint32_t person;

    out[0] = '\0';
    if (fh->filemode & FILE_ANONYMOUS) {
        if (!(person = anon_post_author(fh)) ||
            person_userid(person, uid, sizeof(uid)) != 0)
            return;
    } else {
        strlcpy(uid, fh->owner, sizeof(uid));
    }
    if (uid[0] && bof_get_person(uid, &p) == BOF_OK &&
        bof_bbs_is_post_creator(&p, fh))
        strlcpy(out, p.name, sz);
}

int
shim_post(const char *user, const shim_key_t *post, shim_post_t *out)
{
    shim_ctx_t x;
    bof_post_ref_t ref;
    fileheader_t fh;
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter_key(&x, user, "", post, &ref, &fh)) != BOF_OK)
        return err;
    const char *date = fh.date;
    while (*date == ' ')
        date++;
    strlcpy(out->board, x.board.name, sizeof(out->board));
    strlcpy(out->title, fh.title, sizeof(out->title));
    snprintf(out->date, sizeof(out->date), "%.5s", date);
    strlcpy(out->owner, fh.owner, sizeof(out->owner));
    author_of(&fh, out->author, sizeof(out->author));
    out->own = bof_bbs_is_post_creator(&x.person, &fh);
    out->can_moderate = bof_bbs_may_moderate(&x.person, &x.board);
    out->may_post = bof_bbs_can_post(&x.person, &x.board, NULL);
    out->pinned = !!(fh.filemode & FILE_BOTTOM);
    out->marked = !!(fh.filemode & FILE_MARKED);
    out->hidden = bof_bbs_post_hidden(&fh);
    out->petition = (x.board.bbs_attr & BRD_PETITION) ||
        (fh.filemode & FILE_PETITION);
    out->anonymous = !!(fh.filemode & FILE_ANONYMOUS);
    out->runs_boards = !!(x.person.bbs_perms & (PERM_SYSOP | PERM_BOARDS));
    out->bad_posts = IS_ENABLED(CONFIG_ASSESS);
    out->no_self_delete = !!(x.board.bbs_attr & BRD_NOSELFDELPOST);
    out->read_only = !!x.board.bbs_read_only;
    out->earned = bof_bbs_post_earnings(&x.board, &fh);
    return BOF_OK;
}

int
shim_allowed_title(const char *user, const char *board, const char *title,
                   char *out, size_t sz)
{
    shim_ctx_t x;
    int err;

    if ((err = shim_enter(&x, user, "", board)) != BOF_OK)
        return err;
    strlcpy(out, bof_bbs_allowed_title(&x.person, &x.board, title), sz);
    return BOF_OK;
}

int
shim_post_file(const char *user, const shim_key_t *post, char **out, size_t *len)
{
    shim_ctx_t x;
    bof_post_ref_t ref;
    fileheader_t fh;
    char path[PATHLEN];
    struct stat st;
    int err, fd;

    *out = NULL;
    *len = 0;
    if ((err = shim_enter_key(&x, user, "", post, &ref, &fh)) != BOF_OK ||
        (err = bof_bbs_get_post_file(&ref, path, sizeof(path))) != BOF_OK)
        return err;
    if ((fd = open(path, O_RDONLY | O_CLOEXEC)) < 0)
        return BOF_ERR_COULDNT_FIND_POST;
    if (fstat(fd, &st) == 0 && (*out = malloc((size_t)st.st_size + 1))) {
        ssize_t n;
        while (*len < (size_t)st.st_size &&
               (n = read(fd, *out + *len, (size_t)st.st_size - *len)) > 0)
            *len += (size_t)n;
    }
    close(fd);
    return *out ? BOF_OK : BOF_ERR_COULDNT_FIND_POST;
}

static void
post_changed(const shim_ctx_t *x)
{
    setbtotal(x->board.bbs_board_id);
    board_touch_sr(x->board.bbs_board_id, time(NULL));
}

int
shim_set_post_title(const char *user, const char *from, const shim_key_t *post,
                    const char *title, const char *action,
                    const char *reason)
{
    shim_ctx_t x;
    fileheader_t fh;
    bof_modlog_t m;
    bof_edit_post_t req = { .name = title };
    bof_post_response_t res = { 0 };
    int err;

    if ((err = shim_enter_key(&x, user, from, post, &req.post, &fh)) != BOF_OK)
        return err;
    if (*action) {
        bof_modlog_init(&m, "%s", action);
        bof_modlog_add_change(&m, "標題", fh.title, title);
        if (*reason)
            bof_modlog_add(&m, "原因", "%s", reason);
        req.bbs_modlog = &m;
    }
    if ((err = bof_edit_post(&x.actor, &req, &res)) == BOF_OK)
        board_touch_sr(x.board.bbs_board_id, time(NULL));
    return err;
}

// Boards with many readers keep a record of what is gone: the list is not
// written again, and cursors do not jump.
static int
keeps_records(const shim_ctx_t *x)
{
    return getbrt(x->board.bbs_board_id)->nuser >= SAFE_ARTICLE_DELETE_NUSER;
}

static void
gone(const shim_ctx_t *x, const bof_post_result_t *res, shim_gone_t *out)
{
    out->content_result = res->bbs_content_result;
    strlcpy(out->archived, res->bbs_archived_path, sizeof(out->archived));
    post_changed(x);
}

int
shim_delete_post(const char *user, const char *from, const shim_key_t *post,
                 shim_gone_t *out)
{
    shim_ctx_t x;
    fileheader_t fh;
    bof_delete_post_t req = { .deleted = 1 };
    bof_post_result_t res = { 0 };
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter_key(&x, user, from, post, &req.post, &fh)) != BOF_OK)
        return err;
    req.bbs_keep_record = keeps_records(&x);
    if ((err = bof_delete_post(&x.actor, &req, &res)) == BOF_OK)
        gone(&x, &res, out);
    return err;
}

int
shim_remove_post(const char *user, const char *from, const shim_key_t *post, int keep,
                 const char *title, const char *reason, const char *action,
                 const char *action_unarchived, shim_gone_t *out)
{
    shim_ctx_t x;
    fileheader_t fh;
    bof_modlog_t m, unarchived;
    char left[TTLEN + 1];
    bof_remove_post_t req = {
        .removed = 1, .reason = reason, .bbs_modlog = &m,
        .bbs_modlog_unarchived = &unarchived, .bbs_title = left,
    };
    bof_post_result_t res = { 0 };
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter_key(&x, user, from, post, &req.post, &fh)) != BOF_OK)
        return err;
    if (*title)
        strlcpy(left, title, sizeof(left));
    else
        bof_bbs_removed_post_title(&fh, reason, left, sizeof(left));
    bof_modlog_add_post(bof_modlog_init(&m, "%s", action), &fh);
    bof_modlog_add_post(bof_modlog_init(&unarchived, "%s", action_unarchived),
                        &fh);
    req.bbs_keep_record = keep || keeps_records(&x);
    if ((err = bof_remove_post(&x.actor, &req, &res)) == BOF_OK)
        gone(&x, &res, out);
    return err;
}

int
shim_post_key(int32_t post, shim_key_t *out)
{
    bof_post_key_t key;
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = bof_bbs_get_post_key(post, &key)) != BOF_OK)
        return err;
    strlcpy(out->board, key.community, sizeof(out->board));
    strlcpy(out->file, key.bbs_post_file, sizeof(out->file));
    return BOF_OK;
}

typedef struct {
    char **files;
    int n;
} selection_t;

static int
in_selection(const fileheader_t *fh, int index GCC_UNUSED, void *ctx)
{
    const selection_t *s = ctx;

    for (int i = 0; i < s->n; i++)
        if (strcmp(fh->filename, s->files[i]) == 0)
            return 1;
    return 0;
}

int
shim_remove_posts(const char *user, const char *from, const char *board,
                  char **files, int n, const char *reason, const char *action,
                  const char *audit, int *count)
{
    selection_t s = { files, n };
    shim_ctx_t x;
    bof_modlog_t m;
    char dir[PATHLEN];
    int err;

    *count = 0;
    if ((err = shim_enter(&x, user, from, board)) != BOF_OK)
        return err;
    setbfile(dir, x.board.name, FN_DIR);
    bof_modlog_init(&m, "%s", action);
    m.audit_fields = audit;
    bof_remove_posts_t req = {
        .community = x.board.name, .bbs_dir = dir,
        .bbs_selected = in_selection, .bbs_ctx = &s,
        .bbs_keep_modes = FILE_MARKED | FILE_BOTTOM,
        .bbs_keep_record = keeps_records(&x),
        .reason = reason, .bbs_modlog = &m,
    };
    if ((err = bof_remove_posts(&x.actor, &req, count)) != BOF_OK)
        return err;
    post_changed(&x);
    // As bof_remove_post() does: nothing is left to look at.
    for (int i = 0; i < n; i++) {
        bof_bbs_resolve_item_reports_t done = {
            .community = x.board.name, .bbs_post_file = files[i],
            .resolved = 1,
        };
        bof_bbs_resolve_item_reports(&x.actor, &done, NULL);
    }
    return BOF_OK;
}

// The record of a post in the recycle bin of its board, from the latest.
static int
find_archived(const char *board, const char *dir, const char *file,
              fileheader_t *fh)
{
    enum { BATCH = 64 };
    fileheader_t page[BATCH];
    bof_bbs_list_archived_posts_t req = { .community = board, .bbs_dir = dir,
                                          .limit = 1 };
    bof_bbs_list_archived_posts_response_t res = { .posts = page };
    int err;

    if ((err = bof_bbs_list_archived_posts(&req, &res)) != BOF_OK)
        return err;
    for (int end = res.bbs_total; end > 0; end -= req.limit) {
        req.limit = end < BATCH ? end : BATCH;
        req.start = end - req.limit;
        res = (bof_bbs_list_archived_posts_response_t){ .posts = page };
        if ((err = bof_bbs_list_archived_posts(&req, &res)) != BOF_OK)
            return err;
        for (int i = res.count - 1; i >= 0; i--) {
            if (strcmp(page[i].filename, file) == 0) {
                *fh = page[i];
                return BOF_OK;
            }
        }
    }
    return BOF_ERR_COULDNT_FIND_POST;
}

int
shim_restore_post(const char *user, const char *from, int32_t post,
                  const char *reason, const char *action, shim_post_t *out)
{
    shim_ctx_t x;
    bof_post_key_t key;
    fileheader_t fh;
    bof_modlog_t m;
    char dir[PATHLEN];
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = bof_bbs_get_post_key(post, &key)) != BOF_OK ||
        (err = shim_enter(&x, user, from, key.community)) != BOF_OK)
        return err;
    // Before going through the recycle bin; BoF checks it too.
    if (!bof_bbs_may_moderate(&x.person, &x.board))
        return BOF_ERR_NOT_A_MODERATOR;
    setbfile(dir, x.board.name, FN_DIR);
    if ((err = find_archived(x.board.name, dir, key.bbs_post_file, &fh)) !=
        BOF_OK)
        return err;
    bof_modlog_add_post(bof_modlog_init(&m, "%s", action), &fh);
    bof_bbs_restore_post_t req = {
        .community = x.board.name, .bbs_dir = dir, .bbs_archived = &fh,
        .reason = reason, .bbs_modlog = &m,
    };
    if ((err = bof_bbs_restore_post(&x.actor, &req, NULL)) != BOF_OK)
        return err;
    post_changed(&x);
    return shim_post(user, &(shim_key_t){ .id = post }, out);
}

int
shim_unpay_post(const char *user, const char *from, int32_t post)
{
    shim_ctx_t x;
    fileheader_t fh;
    const int32_t none = 0;
    bof_edit_post_t req = { .bbs_money = &none };
    int err;

    if ((err = shim_enter_post(&x, user, from, post, &req.post, &fh)) != BOF_OK)
        return err;
    x.actor.bbs_person = NULL;
    return bof_edit_post(&x.actor, &req, NULL);
}

int
shim_pay(const char *person, int64_t money, int posts, int clamp,
         const char *reason)
{
    bof_bbs_adjust_t a = {
        .person.name = person, .money = money, .numposts = posts,
        .clamp = clamp, .reason = reason,
    };
    bof_bbs_counters_t c;
    char path[PATHLEN];
    int err;

    if ((err = bof_bbs_adjust(NULL, &a, &c)) != BOF_OK)
        return err;
    // Who never logged in has no home.
    sethomepath(path, person);
    if (money && dashd(path)) {
        sethomefile(path, person, FN_RECENTPAY);
        rotate_text_logfile(path, SZ_RECENTPAY, 0.2f);
        log_payment(path, (int)-money, (int)c.money_before, (int)c.money,
                    reason, time_to_time4(time(NULL)));
    }
    ipc_alert_send(person, ALERT_PWD_PERM, 0);
    return BOF_OK;
}

int
shim_mail_file(const char *person, const char *title, const char *body,
               const char *file, size_t len)
{
    static const bof_actor_t system = { .name = "" };
    const size_t sz = strlen(body) + 1;
    fileheader_t fh = { 0 };
    bof_private_message_t pm = { .bbs_header = &fh };
    char *content = malloc(sz + len);
    size_t head;
    int err;

    if (!content)
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    mb_to_storage(body, content, sz);
    head = strlen(content);
    if (len)
        memcpy(content + head, file, len);
    bof_create_private_message_t req = {
        .recipient = person, .content = content, .content_len = head + len,
        // In brackets, as mbbsd has it, it does not fit fileheader_t in UTF-8.
        .bbs_title = title, .bbs_owner = "系統通知", .bbs_creator = "",
    };
    err = bof_create_private_message(&system, &req, &pm);
    free(content);
    if (err == BOF_OK)
        ipc_alert_send(person, ALERT_NEW_MAIL, 0);
    return err;
}
