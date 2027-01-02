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
author_of(const bof_post_t *fh, char *out, size_t sz)
{
    bof_person_t p;
    char uid[BOF_PERSON_NAME_SIZE];
    out[0] = '\0';
    snprintf(uid, sizeof(uid), "%.*s", bof_site_limits.actor_name_max_length,
             fh->creator_name);
    if (uid[0] && bof_get_person(uid, &p) == BOF_OK &&
        bof_bbs_is_post_creator(&p, fh))
        strlcpy(out, p.name, sz);
}

int
shim_post(const char *user, const shim_key_t *post, shim_post_t *out)
{
    shim_ctx_t x;
    bof_post_ref_t ref;
    bof_post_t fh;
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter_key(&x, user, "", post, &ref, &fh)) != BOF_OK)
        return err;
    const char *date = fh.bbs_date;
    while (*date == ' ')
        date++;
    strlcpy(out->board, x.board.name, sizeof(out->board));
    strlcpy(out->title, fh.name, sizeof(out->title));
    snprintf(out->date, sizeof(out->date), "%.5s", date);
    strlcpy(out->owner, fh.creator_name, sizeof(out->owner));
    author_of(&fh, out->author, sizeof(out->author));
    out->own = bof_bbs_is_post_creator(&x.person, &fh);
    out->can_moderate = shim_can(&x, BOF_CAN_MODERATE_COMMUNITY) == BOF_OK;
    out->may_post = shim_can(&x, BOF_CAN_CREATE_POST);
    out->may_delete = bof_can(&x.actor, BOF_CAN_DELETE_POST,
                              &(bof_target_t){ .community = &x.board, .post = &fh },
                              NULL);
    out->pinned = !!(fh.bbs_modes & BOF_POST_FLAG_FEATURED);
    out->marked = !!(fh.bbs_modes & BOF_POST_FLAG_BBS_MARKED);
    out->hidden = bof_bbs_post_hidden(&fh);
    out->petition = (x.board.bbs_attr & BRD_PETITION) ||
        (fh.bbs_modes & BOF_POST_FLAG_BBS_PETITION);
    out->anonymous = 0;
    out->runs_boards = shim_can(&x, BOF_CAN_BBS_REMOVE_PETITION) == BOF_OK;
    out->bad_posts = IS_ENABLED(CONFIG_ASSESS);
    out->no_self_delete = !!(x.board.bbs_attr & BRD_NOSELFDELPOST);
    out->read_only = !!x.board.bbs_read_only;
    out->earned = bof_site_post_earnings(&x.board, &fh);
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
    bof_post_t fh;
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
                    const char *title, int by_mod, const char *reason)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_modlog_t m;
    bof_edit_post_t req = { .name = title };
    bof_post_response_t res = { 0 };
    int err;

    if ((err = shim_enter_key(&x, user, from, post, &req.post, &fh)) != BOF_OK)
        return err;
    if (by_mod) {
        const char *date = fh.bbs_date;
        while (*date == ' ')
            date++;
        bof_modlog_init(&m, BOF_MODLOG_EDIT_POST_TITLE, date, fh.creator_name);
        bof_modlog_add_change(&m, bof_str_title, fh.name, title);
        if (*reason)
            bof_modlog_add(&m, bof_str_reason, "%s", reason);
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
    return bof_site_users_in(x->board.bbs_board_id) >= SAFE_ARTICLE_DELETE_NUSER;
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
    bof_post_t fh;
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
                 int badpost, const char *title, const char *reason,
                 shim_gone_t *out)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_modlog_t m, unarchived;
    char left[BOF_POST_NAME_SIZE];  // the site cuts it to what its records hold
    bof_remove_post_t req = {
        .removed = 1, .reason = reason, .bbs_modlog = &m,
        .bbs_modlog_unarchived = &unarchived, .bbs_title = left,
    };
    bof_post_result_t res = { 0 };
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter_key(&x, user, from, post, &req.post, &fh)) != BOF_OK)
        return err;
    if (*title) {
        strlcpy(left, title, sizeof(left));
        utf8_safe_trim(left);
    } else {
        bof_bbs_removed_post_title(&fh, reason, left, sizeof(left));
    }
    bof_modlog_add_post(bof_modlog_init(&m, badpost ?
        BOF_MODLOG_REMOVE_BADPOST : BOF_MODLOG_REMOVE_POST), &fh);
    bof_modlog_add_post(bof_modlog_init(&unarchived, BOF_MODLOG_REMOVE_POST),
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
in_selection(const bof_post_t *fh, int index GCC_UNUSED, void *ctx)
{
    const selection_t *s = ctx;

    for (int i = 0; i < s->n; i++)
        if (strcmp(fh->bbs_post_file, s->files[i]) == 0)
            return 1;
    return 0;
}

// The posts, a line each, as fields of a record; to free().
static char *
post_fields(const char *posts)
{
    char *out = NULL;
    size_t sz, n;
    FILE *fp = open_memstream(&out, &sz);

    if (!fp)
        return NULL;
    for (; *posts; posts += n + (posts[n] == '\n')) {
        n = strcspn(posts, "\n");
        fprintf(fp, MODLOG_INDENT "%s: %.*s\n", bof_str_post, (int)n, posts);
    }
    fclose(fp);
    return out;
}

int
shim_remove_posts(const char *user, const char *from, const char *board,
                  char **files, int n, const char *reason, const char *posts,
                  int *count)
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
    bof_modlog_init(&m, BOF_MODLOG_REMOVE_POSTS, n);
    char *fields = post_fields(posts);
    m.audit_fields = fields;
    bof_remove_posts_t req = {
        .community = x.board.name, .bbs_dir = dir,
        .bbs_selected = in_selection, .bbs_ctx = &s,
        .bbs_keep_modes = BOF_POST_FLAG_BBS_MARKED |
            BOF_POST_FLAG_FEATURED,
        .bbs_keep_record = keeps_records(&x),
        .reason = reason, .bbs_modlog = &m,
    };
    err = bof_remove_posts(&x.actor, &req, count);
    free(fields);
    if (err != BOF_OK)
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
              bof_post_t *fh)
{
    enum { BATCH = 64 };
    bof_post_t page[BATCH];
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
            if (strcmp(page[i].bbs_post_file, file) == 0) {
                *fh = page[i];
                return BOF_OK;
            }
        }
    }
    return BOF_ERR_COULDNT_FIND_POST;
}

int
shim_restore_post(const char *user, const char *from, int32_t post,
                  const char *reason, shim_post_t *out)
{
    shim_ctx_t x;
    bof_post_key_t key;
    bof_post_t fh;
    bof_modlog_t m;
    char dir[PATHLEN];
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = bof_bbs_get_post_key(post, &key)) != BOF_OK ||
        (err = shim_enter(&x, user, from, key.community)) != BOF_OK)
        return err;
    // Before going through the recycle bin; BoF checks it too.
    if ((err = shim_can(&x, BOF_CAN_MODERATE_COMMUNITY)) != BOF_OK)
        return err;
    setbfile(dir, x.board.name, FN_DIR);
    if ((err = find_archived(x.board.name, dir, key.bbs_post_file, &fh)) !=
        BOF_OK)
        return err;
    bof_modlog_add_post(bof_modlog_init(&m, BOF_MODLOG_RESTORE_POST), &fh);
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
    bof_post_t fh;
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
        char stored_reason[256];
        UTF8_TO_STORAGE(reason ? reason : "", stored_reason,
                        sizeof(stored_reason));
        log_payment(path, (int)-money, (int)c.money_before, (int)c.money,
                    stored_reason, time_to_time4(time(NULL)));
    }
    site_notify_person(person, SITE_NOTICE_ACCOUNT_CHANGED);
    return BOF_OK;
}

int
shim_mail_file(const char *person, const char *title, const char *body,
               const char *file, size_t len)
{
    return shim_mail_from(site_str_owner_notice, person, title, body, file, len);
}

int
shim_mail_from(const char *owner, const char *person, const char *title,
               const char *body, const char *file, size_t len)
{
    static const bof_actor_t system = { .name = "" };
    const size_t sz = strlen(body) + 1;
    bof_post_t fh = { 0 };
    bof_private_message_t pm = { .bbs_header = &fh };
    char *content = malloc(sz + len);
    size_t head;
    int err;

    if (!content)
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    UTF8_TO_STORAGE(body, content, sz);
    head = strlen(content);
    if (len)
        memcpy(content + head, file, len);
    bof_create_private_message_t req = {
        .recipient = person, .content = content, .content_len = head + len,
        .bbs_title = title, .bbs_owner = owner, .bbs_creator = "",
    };
    err = bof_create_private_message(&system, &req, &pm);
    free(content);
    if (err == BOF_OK)
        site_notify_person(person, SITE_NOTICE_NEW_MAIL);
    return err;
}
