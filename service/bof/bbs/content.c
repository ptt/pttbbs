/*
 * content.c - the posts, comments and votes of people. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"
#include "geoip_svc.h"

// A post to comment on, vote for or edit. Boards that hide who wrote what
// are for mbbsd only.
static int
enter(shim_ctx_t *x, const char *user, const char *from, int32_t id,
      bof_post_ref_t *ref, bof_post_t *fh)
{
    int err = shim_enter_post(x, user, from, id, ref, fh);

    return err == BOF_OK && (x->board.bbs_attr & BRD_ANONYMOUS) ?
        BOF_ERR_COULDNT_FIND_COMMUNITY : err;
}

static int
enter_key(shim_ctx_t *x, const char *user, const char *from,
          const shim_key_t *post, bof_post_ref_t *ref, bof_post_t *fh)
{
    int err = shim_enter_key(x, user, from, post, ref, fh);

    return err == BOF_OK && (x->board.bbs_attr & BRD_ANONYMOUS) ?
        BOF_ERR_COULDNT_FIND_COMMUNITY : err;
}

static int
touched(const shim_ctx_t *x, int err)
{
    if (err == BOF_OK)
        board_touch_sr(x->board.bbs_board_id, time(NULL));
    return err;
}

// A copy of text in the encoding of the files, to free().
static char *
to_storage(const char *text)
{
    size_t sz = strlen(text) + 1;
    char *out = malloc(sz);

    if (out)
        UTF8_TO_STORAGE(text, out, sz);
    return out;
}

// log/push of mbbsd, a line for each comment.
static void
log_comment(const char *user, const char *board, const char *file,
            const char *text)
{
    char *stored = LOG_CONF_PUSH ? to_storage(text) : NULL;

    if (!stored)
        return;
    for (char *p = stored; (p = strpbrk(p, "\r\n")); )
        *p = ' ';
    file_appendf("log/push", "%s %lld %s %s %s\n", user,
                 (long long)time(NULL), board, file, stored);
    free(stored);
}

// The record in .post, from which poststat makes the lists of hot topics.
static void
log_post(const char *user, const char *board, const char *title)
{
    struct {
        char author[IDLEN + 1];
        char board[IDLEN + 1];
        char title[66];
        time4_t date;
        int number;
    } r;
    char *stored = to_storage(subject(title));

    memset(&r, 0, sizeof(r));
    strlcpy(r.author, user, sizeof(r.author));
    strlcpy(r.board, board, sizeof(r.board));
    strlcpy(r.title, stored ? stored : "", sizeof(r.title));
    r.date = time_to_time4(time(NULL));
    r.number = 1;
    append_record(".post", &r, sizeof(r));
    free(stored);
}

int
shim_enter_new_post(shim_ctx_t *x, const char *user, const char *from,
                    const char *board)
{
    int err = shim_enter(x, user, from, board);

    if (err != BOF_OK)
        return err;
    if (x->board.bbs_attr & BRD_ANONYMOUS)
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    if ((err = shim_can(x, BOF_CAN_CREATE_POST)) != BOF_OK)
        return err;
    // Those have flows of their own.
    return x->board.bbs_attr & BRD_PETITION ? BOF_ERR_BBS_NOT_ALLOWED : BOF_OK;
}

int
shim_create_post(const char *user, const char *from, const char *board,
                 const char *title, const char *body, int markdown,
                 char *file, size_t fsz)
{
    shim_ctx_t x;
    bof_post_t fh = { 0 }, listed = { 0 };
    char dir[PATHLEN], where[STRLEN * 2];
    int err;

    file[0] = '\0';
    if ((err = shim_enter_new_post(&x, user, from, board)) != BOF_OK)
        return err;
    title = bof_bbs_allowed_title(&x.person, &x.board, title);
    if (!*title)
        return BOF_ERR_INVALID_BODY_FIELD;
    strlcpy(fh.creator_name, x.person.name, sizeof(fh.creator_name));
    strlcpy(fh.name, title, sizeof(fh.name));
    setbfile(dir, x.board.name, FN_DIR);
    bof_create_post_t req = {
        .community = x.board.name, .bbs_dir = dir, .name = title,
        .bbs_header = &fh, .body = body, .bbs_from = geoip_svc_from(where, sizeof(where), from),
        .bbs_nickname = x.person.display_name,
        .bbs_body_format = markdown ? BOF_BODY_FORMAT_MARKDOWN
                                    : BOF_BODY_FORMAT_BBS,
    };
    bof_post_response_t res = { .bbs_header = &listed };
    if ((err = bof_create_post(&x.actor, &req, &res)) == BOF_OK) {
        strlcpy(file, listed.bbs_post_file, fsz);
        setbtotal(x.board.bbs_board_id);
        log_post(x.person.name, x.board.name, title);
        bof_bbs_list_new_post(&x.actor, &req, &listed);
    }
    return err;
}

// By the rules of mbbsd's edit_post(). BoF lets moderators edit too, for
// titles; nobody puts words in the mouth of others here.
static int
enter_edit_post(shim_ctx_t *x, const char *user, const char *from,
                int32_t post, bof_post_ref_t *ref, bof_post_t *fh)
{
    int err = enter(x, user, from, post, ref, fh);

    if (err != BOF_OK)
        return err;
    if (!bof_bbs_is_post_creator(&x->person, fh))
        return BOF_ERR_NO_POST_EDIT_ALLOWED;
    if ((err = shim_can(x, BOF_CAN_CREATE_POST)) != BOF_OK)
        return err;
    return (x->board.bbs_attr & BRD_PETITION) ||
        (fh->bbs_modes & BOF_POST_FLAG_BBS_PETITION) ?
        BOF_ERR_BBS_NOT_ALLOWED : BOF_OK;
}

int
shim_check_edit_post(const char *user, int32_t post, shim_writer_t *out)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_post_ref_t ref;
    int err = enter_edit_post(&x, user, "", post, &ref, &fh);

    if (err == BOF_OK) {
        shim_tell_writer(&x, out);
        strlcpy(out->title, fh.name, sizeof(out->title));
    }
    return err;
}

int
shim_edit_post(const char *user, const char *from, int32_t post,
               const char *title, const char *body)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_edit_post_t req = { .name = title, .body = body };
    bof_post_response_t res = { 0 };
    char mark[WRAPMARGIN], ts[32];
    time_t t = time(NULL);
    struct tm tm;
    int err;

    if ((err = enter_edit_post(&x, user, from, post, &req.post, &fh)) != BOF_OK)
        return err;
    // A title it has already may stay.
    if (title && *title && strcmp(title, fh.name) != 0) {
        req.name = bof_bbs_allowed_title(&x.person, &x.board, title);
        if (!*req.name)
            return BOF_ERR_INVALID_BODY_FIELD;
    }
    if (body) {
        localtime_r(&t, &tm);
        strftime(ts, sizeof(ts), "%m/%d/%Y %H:%M:%S", &tm);
        snprintf(mark, sizeof(mark), "※ 編輯: %s (%s), %s", x.person.name,
                 *from ? from : "web", ts);
        req.bbs_edit_mark = mark;
        // Unlike in mbbsd, nobody writes the header lines here.
        req.bbs_body_only = 1;
    }
    return touched(&x, bof_edit_post(&x.actor, &req, &res));
}

int
shim_like_post(const char *user, const char *from, int32_t post, int score)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_create_post_like_t req = { .score = score };
    bof_post_like_response_t res = { 0 };
    int err = enter(&x, user, from, post, &req.post, &fh);

    return err ? err : touched(&x, bof_create_post_like(&x.actor, &req, &res));
}

static int
can_comment(const shim_ctx_t *x, const bof_post_t *fh)
{
    const bof_target_t post = { .community = &x->board, .post = fh };

    return bof_can(&x->actor, BOF_CAN_CREATE_COMMENT, &post, NULL);
}

int
shim_create_comment(const char *user, const char *from, int32_t post,
                    const char *text, int vote, int *floor)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_create_comment_t req = { .bbs_text = text, .bbs_vote = vote, .bbs_lock = 1 };
    bof_comment_response_t res = { 0 };
    int err;

    *floor = 0;
    if ((err = enter(&x, user, from, post, &req.post, &fh)) != BOF_OK)
        return err;
    // Petitions are signed, which is another flow.
    if ((x.board.bbs_attr & BRD_PETITION) ||
        (fh.bbs_modes & BOF_POST_FLAG_BBS_PETITION))
        return BOF_ERR_BBS_NOT_ALLOWED;
    if ((err = bof_create_comment(&x.actor, &req, &res)) != BOF_OK)
        return err;
    *floor = res.bbs_floor;
    log_comment(x.person.name, x.board.name, fh.bbs_post_file, text);
    // Only moderators get here if the board takes no comments.
    if (x.board.bbs_attr & BRD_NO_COMMENTS) {
        bof_modlog_t m;
        bof_modlog_init(&m, BOF_MODLOG_FORCE_COMMENT);
        bof_modlog_add_post(&m, &fh);
        bof_modlog_add(&m, bof_str_comment, "%s", text);
        bof_modlog_write(x.board.name, &x.actor, NULL, 0, &m);
    }
    return touched(&x, BOF_OK);
}

// The comment of post at floor, to edit or delete by the rules of mbbsd's
// pvcm_allowed(); BoF checks that it is user's own.
static int
enter_comment(shim_ctx_t *x, const char *user, const char *from, int32_t post,
              int floor, bof_post_ref_t *ref, bof_post_t *fh,
              bof_comment_t *now)
{
    int err;

    if (!IS_ENABLED(CONFIG_COMMENT_EDIT))
        return BOF_ERR_NO_COMMENT_EDIT_ALLOWED;
    if ((err = enter(x, user, from, post, ref, fh)) != BOF_OK)
        return err;
    if (x->board.bbs_attr & BRD_COMMENT_READONLY)
        return BOF_ERR_NO_COMMENT_EDIT_ALLOWED;
    if (shim_can(x, BOF_CAN_MODERATE_COMMUNITY) != BOF_OK &&
        (err = can_comment(x, fh)) != BOF_OK)
        return err;
    // As BoF has it: others may have it without colors or spaces.
    bof_get_comments_t get = { .post = *ref, .page = floor, .limit = 1 };
    bof_get_comments_response_t got = { .comments = now };
    if ((err = bof_get_comments(&get, &got)) != BOF_OK)
        return err;
    if (got.count != 1 || now->bbs_floor != floor || now->removed ||
        now->deleted)
        return BOF_ERR_COULDNT_FIND_COMMENT;
    return BOF_OK;
}

int
shim_check_comment(const char *user, int32_t post, int floor,
                   shim_writer_t *out)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_post_ref_t ref;
    bof_comment_t now;
    int err = floor ? enter_comment(&x, user, "", post, floor, &ref, &fh, &now) :
        enter(&x, user, "", post, &ref, &fh);

    if (err == BOF_OK && !floor)
        err = can_comment(&x, &fh);
    if (err == BOF_OK)
        shim_tell_writer(&x, out);
    return err;
}

int
shim_edit_comment(const char *user, const char *from, int32_t post, int floor,
                  const char *content)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_comment_t now;
    bof_edit_comment_t req = { .bbs_floor = floor, .content = content };
    bof_comment_response_t res = { 0 };
    int err;

    if ((err = enter_comment(&x, user, from, post, floor, &req.post, &fh,
                             &now)) != BOF_OK)
        return err;
    req.bbs_creator = now.creator;
    req.bbs_old_content = now.content;
    return bof_edit_comment(&x.actor, &req, &res);
}

int
shim_delete_comment(const char *user, const char *from, int32_t post, int floor)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_comment_t now;
    bof_delete_comment_t req = { .bbs_floor = floor, .deleted = 1 };
    bof_comment_response_t res = { 0 };
    int err;

    if ((err = enter_comment(&x, user, from, post, floor, &req.post, &fh,
                             &now)) != BOF_OK)
        return err;
    req.bbs_creator = now.creator;
    req.bbs_content = now.content;
    err = bof_delete_comment(&x.actor, &req, &res);
    // Deleted, though the list of posts does not know yet.
    return err == BOF_ERR_COULDNT_UPDATE_POST ? BOF_OK : err;
}

int
shim_remove_comment(const char *user, const char *from, int32_t post,
                    int floor, int vote, const char *author,
                    const char *content, int removed, const char *reason)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_modlog_t m;
    bof_remove_comment_t req = {
        .removed = removed, .bbs_floor = floor, .bbs_vote = vote,
        .bbs_author = author, .bbs_content = content, .reason = reason,
        .bbs_modlog = &m,
    };
    bof_comment_response_t res = { 0 };
    int err;

    if ((err = enter(&x, user, from, post, &req.post, &fh)) != BOF_OK)
        return err;
    bof_modlog_init(&m, removed ? BOF_MODLOG_REMOVE_COMMENT :
                                  BOF_MODLOG_RESTORE_COMMENT, author);
    bof_modlog_add_post(&m, &fh);
    // Moderators and the police see what it said.
    bof_modlog_add_audit(&m, bof_str_comment, "%s", content);
    return bof_remove_comment(&x.actor, &req, &res);
}

int
shim_comments(const char *user, const shim_key_t *post, const int *floors,
              int n, shim_comment_t *out, int *count)
{
    enum { PAGE = 256 };
    shim_ctx_t x;
    bof_post_t fh;
    bof_get_comments_t get = { .limit = PAGE };
    bof_get_comments_response_t got = { 0 };
    int err, i = 0;

    *count = 0;
    if ((err = enter_key(&x, user, "", post, &get.post, &fh)) != BOF_OK)
        return err;
    if (!(got.comments = malloc(PAGE * sizeof(*got.comments))))
        return BOF_ERR_UNKNOWN;
    while (err == BOF_OK && i < n) {
        // Pages without any of the floors are not asked for.
        get.page = (floors[i] - 1) / PAGE + 1;
        if ((err = bof_get_comments(&get, &got)) != BOF_OK)
            break;
        for (int j = 0; j < got.count && i < n; j++) {
            const bof_comment_t *c = &got.comments[j];
            while (i < n && floors[i] < c->bbs_floor)
                i++;
            if (i >= n || floors[i] != c->bbs_floor)
                continue;
            i++;
            if (c->removed || c->deleted)
                continue;
            shim_comment_t *o = &out[(*count)++];
            o->floor = c->bbs_floor;
            o->vote = c->bbs_vote;
            strlcpy(o->author, c->creator, sizeof(o->author));
            strlcpy(o->content, c->content, sizeof(o->content));
        }
        while (i < n && (floors[i] - 1) / PAGE < get.page)
            i++;
    }
    free(got.comments);
    return err;
}

// What the comments said, a line each, for the audit record; to free().
// Their history keeps the rest of many.
static char *
comment_fields(const bof_comment_t *cs, int n)
{
    enum { MAX_LINES = 255 };
    char *out = NULL;
    size_t sz;
    FILE *fp = open_memstream(&out, &sz);

    if (!fp)
        return NULL;
    for (int i = 0; i < n && i < MAX_LINES; i++) {
        fprintf(fp, MODLOG_INDENT "%s: #%d %s: ", bof_str_comment,
                cs[i].bbs_floor, cs[i].creator);
        for (const char *p = cs[i].content; *p; p++)
            fputc((unsigned char)*p < ' ' ? ' ' : *p, fp);
        fputc('\n', fp);
    }
    if (n > MAX_LINES)
        fputs(MODLOG_INDENT "...\n", fp);
    fclose(fp);
    return out;
}

int
shim_remove_comments(const char *user, const char *from,
                     const shim_key_t *post, const shim_comment_t *cs, int n,
                     const char *reason, int *count)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_modlog_t m;
    bof_comment_t *list;
    char *fields;
    int err;

    *count = 0;
    if (n <= 0)
        return BOF_ERR_COULDNT_FIND_COMMENT;
    if (!(list = calloc(n, sizeof(*list))))
        return BOF_ERR_UNKNOWN;
    for (int i = 0; i < n; i++) {
        list[i].bbs_floor = cs[i].floor;
        list[i].bbs_vote = cs[i].vote;
        strlcpy(list[i].creator, cs[i].author, sizeof(list[i].creator));
        strlcpy(list[i].content, cs[i].content, sizeof(list[i].content));
    }
    bof_bbs_remove_comments_t req = {
        .bbs_comments = list, .bbs_ncomments = n, .reason = reason,
        .bbs_modlog = &m,
    };
    if ((err = enter_key(&x, user, from, post, &req.post, &fh)) == BOF_OK) {
        bof_modlog_init(&m, BOF_MODLOG_REMOVE_COMMENTS, n);
        bof_modlog_add_post(&m, &fh);
        m.audit_fields = fields = comment_fields(list, n);
        err = bof_bbs_remove_comments(&x.actor, &req, count);
        free(fields);
        // Removed, though the list of posts does not know yet.
        if (err == BOF_ERR_COULDNT_UPDATE_POST && *count > 0)
            err = BOF_OK;
        touched(&x, err);
    }
    free(list);
    return err;
}
