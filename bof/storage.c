/*
 * storage.c - bof (Birds Of Feather): the storage virtualization, and the
 * calls of the bof API that go through it.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * See bof_storage.h: every call goes to the one backend. The work of the
 * bof API that is not about storage (the checks of the actor, the modlog
 * of moderation actions) is done here, once, for any backend.
 */

#include "bof_int.h"
#include "bof_storage.h"
#include "gem_svc.h"

// The one backend; NULL until set (or first used: the default one).
static const bof_community_ops_t *backend;
static void *backend_ctx;

void
bof_community_set(const bof_community_ops_t *ops, void *ctx)
{
    backend = ops;
    backend_ctx = ops ? ctx : NULL;
}

void
bof_community_reset(void)
{
    bof_community_set(NULL, NULL);
}

// The backend when none was set: that of the site, or nest.svc's.
static const bof_community_ops_t *
get_backend(void)
{
    if (!backend)
        bof_community_set(bof_site.community ? bof_site.community :
                          &bof_community_nest, NULL);
    return backend;
}

// Calls op of the backend; bbs_storage_not_supported if it has none.
// Writes and reads go the same way; they are named apart to show which
// calls change things.
#define CALL(op, ...) ({                                                    \
    const bof_community_ops_t *b_ = get_backend();                            \
    b_->op ? b_->op(backend_ctx, __VA_ARGS__) :                             \
        BOF_ERR_BBS_STORAGE_NOT_SUPPORTED; })
#define WRITE(op, out, ...) ({                                              \
    take_community_locked();                                                \
    bof_error_t w_ = CALL(op, __VA_ARGS__, (out));                          \
    if (w_ != BOF_OK && take_community_locked())                            \
        w_ = BOF_ERR_BBS_COMMUNITY_LOCKED;                                  \
    last_write_error = w_; })
#define READ(op, ...) CALL(op, __VA_ARGS__)

static bof_error_t last_write_error;

bof_error_t
bof_last_write_error(void)
{
    return last_write_error;
}

// Whether the backend refused a write since the last call, as its
// community is locked.
static int
take_community_locked(void)
{
    const bof_community_ops_t *b = get_backend();

    return b->bbs_take_community_locked &&
        b->bbs_take_community_locked(backend_ctx);
}

// Writes a record of the modlog. Returns 0, or -1.
static int
modlog_write_all(const char *community, const bof_actor_t *actor,
                 const char *reason, int reason_audit_only,
                 const bof_modlog_t *m)
{
    const bof_community_ops_t *b = get_backend();
    bof_community_t c;
    bof_actor_t shown;

    if (actor && !actor->bbs_role && actor->bbs_person && community &&
        bof_get_community(community, &c) == BOF_OK) {
        shown = *actor;
        shown.bbs_role = bof_bbs_mod_role(actor->bbs_person, &c);
        actor = &shown;
    }
    if (!b->write_modlog ||
        b->write_modlog(backend_ctx, community, actor, reason,
                        reason_audit_only, m) != 0)
        return -1;
    return 0;
}

// Writes the record of a moderation action, once it is done.
static void
modlog_done(const char *community, const bof_actor_t *actor,
            const char *reason, const bof_modlog_t *m)
{
    if (m && actor && community)
        modlog_write_all(community, actor, reason, 0, m);
}

// The same for an action on a post (and floor), of kind (see
// bof_modlog_t.bbs_kind), unless the caller told already.
static void
modlog_done_post(const char *community, const bof_actor_t *actor,
                 const char *reason, const bof_modlog_t *m, const char *kind,
                 const char *post_file, int floor, int undo)
{
    bof_modlog_t r;

    if (!m || m->bbs_kind) {
        modlog_done(community, actor, reason, m);
        return;
    }
    r = *m;
    r.bbs_kind = kind;
    r.bbs_post_file = post_file;
    r.bbs_floor = floor;
    r.bbs_undo = undo;
    modlog_done(community, actor, reason, &r);
}

#define POST_FILE(ref) ((ref).bbs_header ? (ref).bbs_header->bbs_post_file : NULL)

// Resolves the reports of what a moderator took down, as Lemmy does: those
// of the post and its comments (floor 0), or of the comment. A failure
// leaves them open, for the moderators to resolve.
static void
resolve_reports_of(const bof_actor_t *actor, const char *community,
                   const char *post_file, int floor)
{
    const bof_community_ops_t *b = get_backend();
    bof_bbs_resolve_item_reports_t req = {
        .community = community, .bbs_post_file = post_file,
        .bbs_floor = floor, .resolved = 1,
    };
    int n;

    if (b->resolve_item_reports && actor && actor->name && community &&
        post_file)
        b->resolve_item_reports(backend_ctx, actor, &req, &n);
}

/* ------------------------------------------------------------------------
 * The checks of requests, and of an actor with a person
 *
 * For any caller, names and paths in a request must stay where they
 * belong: a file name is a name in its list, and a list is in the
 * directory of its board. For an actor with a person (a gateway, as Lemmy
 * checks each call), bof also takes nothing about the post from the
 * caller: the list is the board's own, the record is read again from it,
 * the author is the actor and the line of a comment is made by bof.
 * ------------------------------------------------------------------------ */

int
bof_bbs_valid_post_file(const char *name)
{
    size_t n;

    if (!name || !isalpha((unsigned char)name[0]))
        return 0;
    for (n = 0; name[n]; n++) {
        unsigned char ch = (unsigned char)name[n];
        if (!isalnum(ch) && ch != '.' && ch != '_' && ch != '-')
            return 0;
    }
    return n <= (size_t)bof_site_limits.bbs_post_file_max_length;
}

int
bof_bbs_is_hidden_mode(uint16_t bbs_modes)
{
    return (bbs_modes & BOF_POST_FLAG_HIDDEN) != 0;
}

int
bof_bbs_post_hidden(const bof_post_t *fh)
{
    return fh && bof_bbs_is_hidden_mode(fh->bbs_modes);
}

#define LOCKED_MODES (BOF_POST_FLAG_BBS_MARKED | BOF_POST_FLAG_SOLVED)

int
bof_bbs_is_locked_mode(uint16_t bbs_modes)
{
    return (bbs_modes & LOCKED_MODES) == LOCKED_MODES;
}

int
bof_bbs_post_locked(const bof_post_t *fh)
{
    return fh && bof_bbs_is_locked_mode(fh->bbs_modes);
}

// Whether a file name given by any caller cannot leave its list: no '/',
// and not one of the files of the list itself. "" is a record without a file,
// and what is left of a deleted post keeps a name of its own.
static int
safe_post_file(const char *name)
{
    if (bof_site.files->is_tombstone(name))
        return 1;
    return !strchr(name, '/') && name[0] != '.' &&
        strlen(name) <= (size_t)bof_site_limits.bbs_post_file_max_length;
}

// Whether path has no way up ("..").
static int
safe_path(const char *path)
{
    return path && !strstr(path, "..");
}

// Whether dir is a list of community, or, without one, of some community.
static int
dir_in_community(const char *community, const char *dir)
{
    if (!safe_path(dir) || (community && !is_valid_existing_brdname(community)))
        return 0;
    return bof_site.files->is_list_of(dir, community);
}

// Whether text (a title) is free of control codes (ANSI colors and line
// breaks are not for a title given by a person).
static int
plain_text(const char *text)
{
    for (; text && *text; text++)
        if ((unsigned char)*text < ' ' || *text == 0x7f)
            return 0;
    return 1;
}

static const bof_person_t *
person_of(const bof_actor_t *actor)
{
    return actor ? actor->bbs_person : NULL;
}

// A list as bof will use it: for an actor with a person, the list of the
// board itself (by the name the board has), whatever the caller
// gave; else what was given, if it is in the board.
typedef struct {
    char community[BOF_COMMUNITY_NAME_MAX];
    char dir[PATHLEN];
} gated_dir_t;

static bof_error_t
gate_dir(const bof_actor_t *actor, const char **community, const char **dir,
         gated_dir_t *g)
{
    bof_community_t c;

    if (!person_of(actor)) {
        if (*dir && !dir_in_community(*community, *dir))
            return BOF_ERR_INVALID_BODY_FIELD;
        return BOF_OK;
    }
    if (!*community || bof_get_community(*community, &c) != BOF_OK)
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    strlcpy(g->community, c.name, sizeof(g->community));
    bof_site.files->list_path(g->dir, g->community);
    *community = g->community;
    *dir = g->dir;
    return BOF_OK;
}

// A post as bof will use it: for an actor with a person, in the list of
// its board, with its record read again from there (at post->bbs_index if
// it is still there, else found by its file name), so the checks look at
// the author and modes the list has; else as given, if its names are safe.
typedef struct {
    gated_dir_t d;
    bof_post_t fh;
    bof_post_ref_t ref;
} gated_post_t;

static bof_error_t
gate_post(const bof_actor_t *actor, const bof_post_ref_t *in,
          gated_post_t *g)
{
    const char *community = in->community, *dir = in->bbs_dir;
    bof_error_t err;

    g->ref = *in;
    if (in->bbs_header && !safe_post_file(in->bbs_header->bbs_post_file))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!person_of(actor)) {
        if (dir && !dir_in_community(community, dir))
            return BOF_ERR_INVALID_BODY_FIELD;
        return BOF_OK;
    }
    if (!in->bbs_header || !bof_bbs_valid_post_file(in->bbs_header->bbs_post_file))
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = gate_dir(actor, &community, &dir, &g->d)) != BOF_OK)
        return err;
    g->ref.community = community;
    g->ref.bbs_dir = dir;
    g->ref.bbs_header = &g->fh;
    if (in->bbs_index > 0 &&
        bof_site_read_posts(dir, &g->fh, in->bbs_index, 1, NULL) > 0 &&
        strcmp(g->fh.bbs_post_file, in->bbs_header->bbs_post_file) == 0)
        return BOF_OK;

    bof_post_key_t key;
    bof_found_post_t found = { .bbs_header = &g->fh };
    strlcpy(key.community, community, sizeof(key.community));
    strlcpy(key.bbs_post_file, in->bbs_header->bbs_post_file,
            sizeof(key.bbs_post_file));
    if ((err = READ(find_post, &key, &found)) != BOF_OK)
        return err == BOF_ERR_BBS_STORAGE_NOT_SUPPORTED ?
            BOF_ERR_COULDNT_FIND_POST : err;
    // It may be in the list of an archive.
    strlcpy(g->d.dir, found.bbs_dir, sizeof(g->d.dir));
    g->ref.bbs_index = found.bbs_index;
    return BOF_OK;
}

// Whether the post is hidden as its list has it now, not only as the
// caller saw it: a session may hold a record from before it was hidden.
int
bof_post_hidden_now(const bof_post_ref_t *post)
{
    const bof_post_t *in = post->bbs_header;
    bof_post_t fh;

    if (!in)
        return 0;
    if (bof_bbs_post_hidden(in))
        return 1;
    if (!post->bbs_dir || !in->bbs_post_file[0])
        return 0;
    if (post->bbs_index > 0 &&
        bof_site_read_posts(post->bbs_dir, &fh, post->bbs_index, 1, NULL) > 0 &&
        strcmp(fh.bbs_post_file, in->bbs_post_file) == 0)
        return bof_bbs_post_hidden(&fh);
    return bof_site_find_post(post->bbs_dir, in->bbs_post_file, &fh) > 0 &&
           bof_bbs_post_hidden(&fh);
}

// Replaces the post field of *req (of type T) with the post gate_post()
// gives, for the rest of the call.
#define GATE_POST(T, field) \
    T gated_req_ = *req; \
    gated_post_t gated_post_; \
    do { \
        bof_error_t ge_ = gate_post(actor, &req->field, &gated_post_); \
        if (ge_ != BOF_OK) \
            return ge_; \
        gated_req_.field = gated_post_.ref; \
        req = &gated_req_; \
    } while (0)

// Replaces the community and bbs_dir of *req (of type T) as gate_dir().
#define GATE_DIR(T) \
    T gated_req_ = *req; \
    gated_dir_t gated_dir_; \
    do { \
        bof_error_t ge_ = gate_dir(actor, &gated_req_.community, \
                                   &gated_req_.bbs_dir, &gated_dir_); \
        if (ge_ != BOF_OK) \
            return ge_; \
        req = &gated_req_; \
    } while (0)

// For a call without an actor (reads): the names of the post must be safe.
#define SAFE_POST(post) do { \
    gated_post_t sp_; \
    bof_error_t se_ = gate_post(NULL, (post), &sp_); \
    if (se_ != BOF_OK) \
        return se_; \
} while (0)

// The author is the one shown in the list, and posts made before the account
// are not its own, as mbbsd's is_file_owner() checks.
int
bof_bbs_is_post_creator(const bof_person_t *p, const bof_post_t *post)
{
    if (!post || strcasecmp(post->creator_name, p->name) != 0)
        return 0;
    if (p->published) {
        time4_t ts = get_fhdr_stamp_ts(post->bbs_post_file);
        if (!ts || (int64_t)time4_to_time(ts) < p->published)
            return 0;
    }
    return 1;
}

// Without a person, the caller has checked.
static bof_error_t
check(const bof_actor_t *actor, bof_ability_t ability, const bof_community_t *c,
      const bof_post_t *post)
{
    const bof_target_t target = { .community = c, .post = post };

    return person_of(actor) ? bof_can(actor, ability, &target, NULL) : BOF_OK;
}

// What is done in a community, by those who may also see it.
static bof_error_t
check_actor(const bof_actor_t *actor, const char *community,
            bof_ability_t ability, const bof_post_t *post)
{
    bof_community_t c;
    bof_error_t err;

    if (!person_of(actor))
        return BOF_OK;
    if (!community || bof_get_community(community, &c) != BOF_OK)
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    if ((err = check(actor, BOF_CAN_SEE_COMMUNITY, &c, NULL)) != BOF_OK ||
        ability == BOF_CAN_SEE_COMMUNITY)
        return err;
    return check(actor, ability, &c, post);
}

#define CHECK(actor, community, ability, post) do {                         \
    bof_error_t ce_ = check_actor((actor), (community), (ability), (post)); \
    if (ce_ != BOF_OK)                                                      \
        return ce_;                                                         \
} while (0)

// For an actor with a person: the comment at floor of post must be theirs
// as the backend has it (not only as the caller says, claimed).
static bof_error_t
check_comment_creator(const bof_actor_t *actor, const bof_post_ref_t *post,
                      int floor, const char *claimed)
{
    const bof_person_t *p = person_of(actor);
    bof_comment_t c;
    bof_get_comments_t q = { .post = *post, .page = floor, .limit = 1 };
    bof_get_comments_response_t r = { .comments = &c };

    if (!p)
        return BOF_OK;
    if (floor <= 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!claimed || strcasecmp(claimed, p->name) != 0)
        return BOF_ERR_NO_COMMENT_EDIT_ALLOWED;
    if (READ(get_comments, &q, &r) != BOF_OK || r.count < 1 ||
        c.bbs_floor != floor)
        return BOF_ERR_COULDNT_FIND_COMMENT;
    if (c.removed || c.deleted || strcasecmp(c.creator, p->name) != 0)
        return BOF_ERR_NO_COMMENT_EDIT_ALLOWED;
    return BOF_OK;
}

/* ------------------------------------------------------------------------
 * Posts
 * ------------------------------------------------------------------------ */

bof_error_t
bof_create_post(const bof_actor_t *actor, const bof_create_post_t *req,
                bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    bof_post_t fh;
    GATE_DIR(bof_create_post_t);
    if (req->bbs_body_format != BOF_BODY_FORMAT_BBS &&
        (req->bbs_body_format != BOF_BODY_FORMAT_MARKDOWN ||
         !req->body == !req->bbs_content_path))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (req->bbs_header && req->bbs_header->bbs_post_file[0] &&
        !safe_post_file(req->bbs_header->bbs_post_file))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK(actor, req->community, BOF_CAN_CREATE_POST, NULL);
    if (person_of(actor)) {
        const char *title = req->name && req->name[0] ? req->name :
            req->bbs_header ? req->bbs_header->name : NULL;
        // A new post of the actor, from its title and body alone.
        if (!actor->name || !req->body || req->bbs_content_path ||
            req->bbs_crosspost_community || req->bbs_crosspost_file ||
            !req->bbs_header || !title || !title[0] || !plain_text(title))
            return BOF_ERR_INVALID_BODY_FIELD;
        memset(&fh, 0, sizeof(fh));
        strlcpy(fh.name, title, sizeof(fh.name));
        strlcpy(fh.creator_name, actor->name, sizeof(fh.creator_name));
        gated_req_.bbs_header = &fh;
    }
    return WRITE(create_post, out ? out : &local, actor, req);
}

bof_error_t
bof_edit_post(const bof_actor_t *actor, const bof_edit_post_t *req,
              bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    GATE_POST(bof_edit_post_t, post);
    if ((req->bbs_body_path && !safe_path(req->bbs_body_path)) ||
        (req->bbs_body_path && req->body) ||
        (req->bbs_body_format && ((!req->bbs_body_path && !req->body) ||
         (*req->bbs_body_format != BOF_BODY_FORMAT_BBS &&
          *req->bbs_body_format != BOF_BODY_FORMAT_MARKDOWN))))
        return BOF_ERR_INVALID_BODY_FIELD;
    // The body is its creator's alone; moderators may change the rest.
    if (req->body || req->bbs_body_path ||
        check_actor(actor, req->post.community, BOF_CAN_MODERATE_COMMUNITY,
                    NULL) != BOF_OK)
        CHECK(actor, req->post.community, BOF_CAN_EDIT_POST,
              req->post.bbs_header);
    if (bof_post_hidden_now(&req->post))
        return BOF_ERR_LOCKED;
    if (person_of(actor)) {
        // The title and body; the rest of the record is the editor's.
        bof_community_t c;
        if ((req->name && !plain_text(req->name)) ||
            (req->bbs_body_path &&
             !bof_site_is_scratch(req->bbs_body_path)))
            return BOF_ERR_INVALID_BODY_FIELD;
        if ((req->bbs_money ||
             req->bbs_modified || req->bbs_no_revision) &&
            (bof_get_community(req->post.community, &c) != BOF_OK ||
             check(actor, BOF_CAN_MODERATE_COMMUNITY, &c, NULL) != BOF_OK))
            return BOF_ERR_NO_POST_EDIT_ALLOWED;
    }
    bof_error_t err = WRITE(edit_post, out ? out : &local, actor, req);
    if (err == BOF_OK)
        modlog_done_post(req->post.community, actor, NULL, req->bbs_modlog,
                         "bbs_edit_post", POST_FILE(req->post), 0, 0);
    return err;
}

bof_error_t
bof_delete_post(const bof_actor_t *actor, const bof_delete_post_t *req,
                bof_post_result_t *out)
{
    bof_post_result_t local = { 0 };
    GATE_POST(bof_delete_post_t, post);
    CHECK(actor, req->post.community, BOF_CAN_DELETE_POST,
          req->post.bbs_header);
    if (bof_post_hidden_now(&req->post))
        return BOF_ERR_LOCKED;
    return WRITE(delete_post, out ? out : &local, actor, req);
}

bof_error_t
bof_remove_post(const bof_actor_t *actor, const bof_remove_post_t *req,
                bof_post_result_t *out)
{
    bof_post_result_t local = { 0 };
    bof_post_result_t *res = out ? out : &local;
    GATE_POST(bof_remove_post_t, post);
    CHECK(actor, req->post.community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    if (bof_post_hidden_now(&req->post))
        return BOF_ERR_LOCKED;
    bof_error_t err = WRITE(remove_post, res, actor, req);

    if (err == BOF_OK && req->bbs_modlog) {
        // Not as asked when the content could not be archived.
        const bof_modlog_t *m = req->bbs_modlog;
        if (req->bbs_modlog_unarchived &&
            (res->bbs_content_result == DELETE_FILE_CONTENT_FAILED ||
             !res->bbs_archived_path[0]))
            m = req->bbs_modlog_unarchived;
        modlog_done_post(req->post.community, actor, req->reason, m,
                         "mod_remove_post", POST_FILE(req->post), 0, 0);
    }
    if (err == BOF_OK)
        resolve_reports_of(actor, req->post.community, POST_FILE(req->post),
                           0);
    return err;
}

// The selection of bulk removals without hidden posts, which must be shown
// before they go.
typedef struct {
    int (*selected)(const bof_post_t *fh, int index, void *ctx);
    void *ctx;
} visible_selection_t;

static int
visible_selected(const bof_post_t *fh, int index, void *ctx)
{
    const visible_selection_t *v = ctx;
    return !bof_bbs_post_hidden(fh) && v->selected(fh, index, v->ctx);
}

bof_error_t
bof_remove_posts(const bof_actor_t *actor, const bof_remove_posts_t *req,
                 int *count)
{
    int local;
    GATE_DIR(bof_remove_posts_t);
    CHECK(actor, req->community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    visible_selection_t visible = { req->bbs_selected, req->bbs_ctx };
    bof_remove_posts_t vreq = *req;
    if (req->bbs_selected) {
        vreq.bbs_selected = visible_selected;
        vreq.bbs_ctx = &visible;
        req = &vreq;
    }
    bof_error_t err = WRITE(remove_posts, count ? count : &local, actor,
                            req);
    if (err == BOF_OK)
        modlog_done_post(req->community, actor, req->reason, req->bbs_modlog,
                         "mod_remove_post", NULL, 0, 0);
    return err;
}

bof_error_t
bof_purge_posts(const bof_actor_t *actor, const bof_purge_posts_t *req,
                int *count)
{
    int local;
    GATE_DIR(bof_purge_posts_t);
    CHECK(actor, req->community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    if (!req->bbs_selected)
        return BOF_ERR_INVALID_BODY_FIELD;
    visible_selection_t visible = { req->bbs_selected, req->bbs_ctx };
    bof_purge_posts_t vreq = *req;
    if (!req->bbs_hidden_too) {
        vreq.bbs_selected = visible_selected;
        vreq.bbs_ctx = &visible;
        req = &vreq;
    }
    return WRITE(purge_posts, count ? count : &local, actor, req);
}

bof_error_t
bof_bbs_restore_post(const bof_actor_t *actor,
                     const bof_bbs_restore_post_t *req,
                     bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    GATE_DIR(bof_bbs_restore_post_t);
    if (req->bbs_archived && !safe_post_file(req->bbs_archived->bbs_post_file))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK(actor, req->community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    bof_error_t err = WRITE(restore_post, out ? out : &local, actor, req);
    if (err == BOF_OK)
        modlog_done_post(req->community, actor, req->reason, req->bbs_modlog,
                         "mod_remove_post",
                         req->bbs_archived ? req->bbs_archived->bbs_post_file : NULL,
                         0, 1);
    return err;
}

bof_error_t
bof_bbs_hide_post(const bof_actor_t *actor, const bof_bbs_hide_post_t *req,
                  bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    GATE_POST(bof_bbs_hide_post_t, post);
    CHECK(actor, req->post.community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    // Only the site hides; moderators may show again.
    bof_error_t err = req->hidden ?
        check(actor, BOF_CAN_BBS_HIDE_POST, NULL, NULL) : BOF_OK;
    if (err != BOF_OK)
        return err;
    err = WRITE(hide_post, out ? out : &local, actor, req);
    if (err == BOF_OK)
        modlog_done_post(req->post.community, actor, req->reason,
                         req->bbs_modlog, "bbs_mod_hide_post",
                         POST_FILE(req->post), 0, !req->hidden);
    if (err == BOF_OK && req->hidden)
        resolve_reports_of(actor, req->post.community, POST_FILE(req->post),
                           0);
    return err;
}

bof_error_t
bof_feature_post(const bof_actor_t *actor, const bof_feature_post_t *req,
                 bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    int id, pinned, count;

    GATE_POST(bof_feature_post_t, post);
    CHECK(actor, req->post.community, BOF_CAN_MODERATE_COMMUNITY, NULL);

    // The community keeps which posts are pinned, for any client.
    id = req->post.bbs_header ?
        bof_site_find_community(req->post.community) : 0;
    pinned = id && bof_site_is_pinned(
        id, req->post.bbs_header->bbs_post_file, &count);
    if (id && req->featured && !pinned && count >= BOF_BBS_PINNED_MAX)
        return BOF_ERR_BBS_NOT_ALLOWED;

    bof_error_t err = WRITE(feature_post, out ? out : &local, actor, req);
    if (err == BOF_OK && id && !pinned != !req->featured)
        bof_site_pin_post(id, req->post.bbs_header->bbs_post_file,
                          req->post.bbs_index, req->featured);
    return err;
}

bof_error_t
bof_bbs_set_post_modes(const bof_actor_t *actor,
                       const bof_bbs_set_post_modes_t *req,
                       bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    GATE_POST(bof_bbs_set_post_modes_t, post);
    CHECK(actor, req->post.community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    const bof_post_t *fh = req->post.bbs_header;
    int was = fh && (fh->bbs_modes & BOF_POST_FLAG_BBS_SUSPICIOUS);
    int is = (was || (req->enable & BOF_POST_FLAG_BBS_SUSPICIOUS)) &&
        !(req->disable & BOF_POST_FLAG_BBS_SUSPICIOUS);
    // Before the record that fh points to may change.
    bof_modlog_t m;
    if (fh && was != is)
        bof_modlog_add_post(bof_modlog_init(&m, is ? BOF_MODLOG_MARK_SUSPICIOUS :
                                BOF_MODLOG_UNMARK_SUSPICIOUS), fh);
    bof_error_t err = WRITE(set_post_modes, out ? out : &local, actor, req);
    if (err == BOF_OK && fh && was != is)
        bof_modlog_write(req->post.community, actor, NULL, 0, &m);
    return err;
}

bof_error_t
bof_lock_post(const bof_actor_t *actor, const bof_lock_post_t *req,
              bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    GATE_POST(bof_lock_post_t, post);
    CHECK(actor, req->post.community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    const bof_post_t *fh = req->post.bbs_header;
    if (!fh)
        return BOF_ERR_COULDNT_FIND_POST;
    if (bof_bbs_post_hidden(fh))
        return BOF_ERR_LOCKED;
    if (!bof_bbs_post_locked(fh) == !req->locked)
        return BOF_OK;
    bof_modlog_t m;     // before the record that fh points to may change
    bof_modlog_add_post(bof_modlog_init(&m, req->locked ? BOF_MODLOG_LOCK_POST :
                            BOF_MODLOG_UNLOCK_POST), fh);
    bof_bbs_set_post_modes_t modes = {
        .post = req->post,
        .enable = req->locked ? LOCKED_MODES : 0,
        .disable = req->locked ? 0 : BOF_POST_FLAG_SOLVED,
    };
    bof_error_t err = WRITE(set_post_modes, out ? out : &local, actor, &modes);
    if (err == BOF_OK)
        modlog_done_post(req->post.community, actor, req->reason, &m,
                         "mod_lock_post", POST_FILE(req->post), 0,
                         !req->locked);
    return err;
}

bof_error_t
bof_bbs_reset_post_score(const bof_actor_t *actor,
                         const bof_bbs_reset_post_score_t *req,
                         bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    GATE_POST(bof_bbs_reset_post_score_t, post);
    CHECK(actor, req->post.community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    bof_error_t err = WRITE(reset_post_score, out ? out : &local, actor, req);
    if (err == BOF_OK)
        modlog_done_post(req->post.community, actor, req->reason,
                         req->bbs_modlog, "bbs_reset_post_score",
                         POST_FILE(req->post), 0, 0);
    return err;
}

bof_error_t
bof_bbs_mask_post(const bof_actor_t *actor, const bof_bbs_mask_post_t *req,
                  bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    GATE_POST(bof_bbs_mask_post_t, post);
    CHECK(actor, req->post.community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    bof_error_t err = WRITE(mask_post, out ? out : &local, actor, req);
    if (err == BOF_OK)
        modlog_done_post(req->post.community, actor, req->reason,
                         req->bbs_modlog, "bbs_mask_post",
                         POST_FILE(req->post), 0, 0);
    return err;
}

bof_error_t
bof_bbs_remove_crosspost(const bof_actor_t *actor,
                         const bof_bbs_remove_crosspost_t *req,
                         bof_post_result_t *out)
{
    bof_post_result_t local = { 0 };
    GATE_DIR(bof_bbs_remove_crosspost_t);
    if (!req->bbs_header || !safe_post_file(req->bbs_header->bbs_post_file))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK(actor, req->community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    return WRITE(remove_crosspost, out ? out : &local, actor, req);
}

bof_error_t
bof_create_post_like(const bof_actor_t *actor,
                     const bof_create_post_like_t *req,
                     bof_post_like_response_t *out)
{
    bof_post_like_response_t local = { 0 };
    GATE_POST(bof_create_post_like_t, post);
    CHECK(actor, req->post.community, BOF_CAN_CREATE_POST_LIKE,
          req->post.bbs_header);
    if (bof_post_hidden_now(&req->post))
        return BOF_ERR_LOCKED;
    return WRITE(create_post_like, out ? out : &local, actor, req);
}

bof_error_t
bof_list_post_likes(const bof_actor_t *actor,
                    const bof_list_post_likes_t *req,
                    bof_list_post_likes_response_t *out)
{
    bof_error_t err;

    if (!req || req->page < 0 || req->limit <= 0 || !out || !out->post_likes)
        return BOF_ERR_INVALID_BODY_FIELD;
    out->count = out->bbs_total = 0;
    GATE_POST(bof_list_post_likes_t, post);
    CHECK(actor, req->post.community, BOF_CAN_SEE_COMMUNITY, NULL);
    if ((err = READ(list_post_likes, req, out)) != BOF_OK)
        return err;
    for (int i = 0; i < out->count; i++)
        if (!out->post_likes[i].creator_id)
            out->post_likes[i].creator_id =
                bof_bbs_person_id(out->post_likes[i].bbs_local_user);
    // Where the votes came from is private.
    if (check(actor, BOF_CAN_SEE_IP, NULL, NULL) != BOF_OK)
        for (int i = 0; i < out->count; i++)
            out->post_likes[i].bbs_from[0] = '\0';
    return BOF_OK;
}

bof_error_t
bof_list_crossposts(const bof_actor_t *actor,
                    const bof_list_crossposts_t *req,
                    bof_list_crossposts_response_t *out)
{
    bof_error_t err;

    if (!req || req->page < 0 || req->limit <= 0 || !out || !out->crossposts)
        return BOF_ERR_INVALID_BODY_FIELD;
    out->count = out->bbs_total = 0;
    GATE_POST(bof_list_crossposts_t, post);
    CHECK(actor, req->post.community, BOF_CAN_SEE_COMMUNITY, NULL);
    if ((err = READ(list_crossposts, req, out)) != BOF_OK)
        return err;
    // A board the actor may not read is not named.
    for (int i = 0; i < out->count; i++)
        if (out->crossposts[i].community[0] &&
            check_actor(actor, out->crossposts[i].community,
                        BOF_CAN_SEE_COMMUNITY, NULL) != BOF_OK)
            out->crossposts[i].community[0] = '\0';
    return BOF_OK;
}

bof_error_t
bof_get_crosspost_parent(const bof_actor_t *actor,
                         const bof_get_crosspost_parent_t *req,
                         bof_post_key_t *out)
{
    bof_error_t err;

    if (!req || !out)
        return BOF_ERR_INVALID_BODY_FIELD;
    memset(out, 0, sizeof(*out));
    GATE_POST(bof_get_crosspost_parent_t, post);
    CHECK(actor, req->post.community, BOF_CAN_SEE_COMMUNITY, NULL);
    if ((err = READ(get_crosspost_parent, req, out)) != BOF_OK)
        return err;
    // A board the actor may not read is not named.
    if (out->community[0] &&
        check_actor(actor, out->community, BOF_CAN_SEE_COMMUNITY,
                    NULL) != BOF_OK)
        out->community[0] = '\0';
    return BOF_OK;
}

bof_error_t
bof_check_crosspost(const bof_actor_t *actor,
                    const bof_check_crosspost_t *req,
                    bof_check_crosspost_response_t *out)
{
    bof_check_crosspost_response_t local;

    if (!req || !req->community || !*req->community)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!out)
        out = &local;
    out->bbs_limit = 0;
    GATE_POST(bof_check_crosspost_t, post);
    CHECK(actor, req->post.community, BOF_CAN_SEE_COMMUNITY, NULL);
    return READ(check_crosspost, actor, req, out);
}

/* ------------------------------------------------------------------------
 * Comments
 * ------------------------------------------------------------------------ */

bof_error_t
bof_create_comment(const bof_actor_t *actor, const bof_create_comment_t *req,
                   bof_comment_response_t *out)
{
    bof_comment_response_t local = { 0 };
    bof_create_comment_t made;
    char line[BOF_TEXT_SIZE * 4];
    GATE_POST(bof_create_comment_t, post);
    CHECK(actor, req->post.community, BOF_CAN_CREATE_COMMENT,
          req->post.bbs_header);
    if (bof_post_hidden_now(&req->post))
        return BOF_ERR_LOCKED;
    if (person_of(actor)) {
        // Only what was typed: the line is bof's, with the actor's name;
        // and the file is locked, as it may be being rewritten.
        if (req->content)
            return BOF_ERR_INVALID_BODY_FIELD;
        gated_req_.bbs_lock = 1;
    }
    if (!req->content) {
        // Only what was typed (a gateway): the line as the board shows it.
        bof_community_t c;
        char author[BOF_PERSON_NAME_SIZE];
        uint32_t attr = 0;

        if (!req->bbs_text || !actor || !actor->name)
            return BOF_ERR_INVALID_BODY_FIELD;
        if (req->post.community &&
            bof_get_community(req->post.community, &c) == BOF_OK)
            attr = c.bbs_attr;
        const int name_max = bof_site_limits.actor_name_max_length;
        snprintf(author, sizeof(author), "%-*.*s",
                 (attr & BRD_ALIGNEDCMT) ? name_max : 0, name_max,
                 actor->name);
        bof_bbs_format_comment(line, sizeof(line), req->bbs_vote, author,
                               req->bbs_text,
                               (attr & BRD_COMMENT_SHOWIP) ?
                               (actor->from ? actor->from : "") : NULL,
                               (int64_t)time(NULL));
        made = *req;
        made.content = line;
        req = &made;
    }
    return WRITE(create_comment, out ? out : &local, actor, req);
}

bof_error_t
bof_edit_comment(const bof_actor_t *actor, const bof_edit_comment_t *req,
                 bof_comment_response_t *out)
{
    bof_comment_response_t local = { 0 };
    bof_error_t err;
    GATE_POST(bof_edit_comment_t, post);
    CHECK(actor, req->post.community, BOF_CAN_CREATE_COMMENT,
          req->post.bbs_header);
    if (bof_post_hidden_now(&req->post))
        return BOF_ERR_LOCKED;
    // What every backend needs: plain text that fits; lines apart by '\n'
    // (only nest.svc keeps several; the files backend refuses them).
    if (!req->post.bbs_header || req->bbs_floor <= 0 || !req->bbs_creator ||
        !req->bbs_old_content || !req->content || !actor || !actor->name ||
        strlen(req->content) >= sizeof(((bof_comment_t *)0)->content))
        return BOF_ERR_INVALID_BODY_FIELD;
    for (const char *p = req->content; *p; p++)
        if (((unsigned char)*p < ' ' && *p != '\n') || *p == 0x7f)
            return BOF_ERR_INVALID_BODY_FIELD;
    // Only by its creator, as Lemmy's EditComment (also for callers
    // without a person, e.g. mbbsd, which check it themselves).
    if (strcasecmp(actor->name, req->bbs_creator) != 0)
        return BOF_ERR_NO_COMMENT_EDIT_ALLOWED;
    if ((err = check_comment_creator(actor, &req->post, req->bbs_floor,
                                     req->bbs_creator)) != BOF_OK)
        return err;
    return WRITE(edit_comment, out ? out : &local, actor, req);
}

bof_error_t
bof_delete_comment(const bof_actor_t *actor, const bof_delete_comment_t *req,
                   bof_comment_response_t *out)
{
    bof_comment_response_t local = { 0 };
    bof_error_t err;
    GATE_POST(bof_delete_comment_t, post);
    CHECK(actor, req->post.community, BOF_CAN_SEE_COMMUNITY, NULL);
    if (!req->post.bbs_header || req->bbs_floor <= 0 || !req->bbs_creator)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = check_comment_creator(actor, &req->post, req->bbs_floor,
                                     req->bbs_creator)) != BOF_OK)
        return err;
    return WRITE(delete_comment, out ? out : &local, actor, req);
}

bof_error_t
bof_remove_comment(const bof_actor_t *actor, const bof_remove_comment_t *req,
                   bof_comment_response_t *out)
{
    bof_comment_response_t local = { 0 };
    GATE_POST(bof_remove_comment_t, post);
    CHECK(actor, req->post.community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    bof_error_t err = WRITE(remove_comment, out ? out : &local, actor, req);
    if (err == BOF_OK)
        modlog_done_post(req->post.community, actor, req->reason,
                         req->bbs_modlog, "mod_remove_comment",
                         POST_FILE(req->post),
                         req->bbs_floor > 0 ? req->bbs_floor :
                         (out ? out : &local)->bbs_floor, !req->removed);
    if (err == BOF_OK && req->removed) {
        int floor = req->bbs_floor > 0 ? req->bbs_floor :
            (out ? out : &local)->bbs_floor;
        if (floor > 0)
            resolve_reports_of(actor, req->post.community,
                               POST_FILE(req->post), floor);
    }
    return err;
}

bof_error_t
bof_bbs_remove_comments(const bof_actor_t *actor,
                        const bof_bbs_remove_comments_t *req, int *count)
{
    int n = 0;
    GATE_POST(bof_bbs_remove_comments_t, post);
    CHECK(actor, req->post.community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    if (!req->post.bbs_header || !req->bbs_comments || req->bbs_ncomments <= 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    for (int i = 0, last = 0; i < req->bbs_ncomments; i++) {
        if (req->bbs_comments[i].bbs_floor <= last)
            return BOF_ERR_INVALID_BODY_FIELD;
        last = req->bbs_comments[i].bbs_floor;
    }
    bof_error_t err = WRITE(remove_comments, &n, actor, req);
    if (count)
        *count = n;
    // They are gone, even if the list of posts could not be updated.
    if (n > 0) {
        const bof_community_ops_t *b = get_backend();
        bof_bbs_resolve_item_reports_t done = {
            .community = req->post.community,
            .bbs_post_file = POST_FILE(req->post),
            .bbs_comments = req->bbs_comments,
            .bbs_ncomments = req->bbs_ncomments, .resolved = 1,
        };
        modlog_done_post(req->post.community, actor, req->reason,
                         req->bbs_modlog, "mod_remove_comment",
                         POST_FILE(req->post), 0, 0);
        if (b->resolve_item_reports && actor && actor->name)
            b->resolve_item_reports(backend_ctx, actor, &done, &n);
    }
    return err;
}

/* ------------------------------------------------------------------------
 * Reports and the modlog
 * ------------------------------------------------------------------------ */

bof_error_t
bof_create_report(const bof_actor_t *actor, const bof_create_report_t *req,
                  bof_report_t *out)
{
    bof_report_t local = { 0 };
    GATE_POST(bof_create_report_t, post);
    CHECK(actor, req->post.community, BOF_CAN_SEE_COMMUNITY, NULL);
    return WRITE(create_report, out ? out : &local, actor, req);
}

bof_error_t
bof_resolve_report(const bof_actor_t *actor, const bof_resolve_report_t *req,
                   bof_report_t *out)
{
    bof_report_t local = { 0 };
    if (req->community && !is_valid_existing_brdname(req->community))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK(actor, req->community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    return WRITE(resolve_report, out ? out : &local, actor, req);
}

bof_error_t
bof_ban_from_community(const bof_actor_t *actor,
                       const bof_ban_from_community_t *in)
{
    const bof_community_ops_t *b = get_backend();
    bof_ban_from_community_t resolved, *req = &resolved;
    bof_person_t who;
    bof_error_t err;

    if (!in || !in->community || !is_valid_existing_brdname(in->community) ||
        (in->ban && in->expires <= 0))
        return BOF_ERR_INVALID_BODY_FIELD;
    // The backends get the person whole, however it was named.
    if ((err = bof_bbs_resolve_person(&in->person, &who)) != BOF_OK)
        return err;
    if (who.deleted)
        return BOF_ERR_COULDNT_FIND_PERSON;
    resolved = *in;
    resolved.person = (bof_person_ref_t){ .id = who.id, .name = who.name,
                                          .bbs_local_user = who.bbs_local_user };
    CHECK(actor, req->community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    if (!b->ban_from_community)
        return BOF_ERR_BBS_STORAGE_NOT_SUPPORTED;
    take_community_locked();
    err = b->ban_from_community(backend_ctx, actor, req);
    if (err != BOF_OK && take_community_locked())
        err = BOF_ERR_BBS_COMMUNITY_LOCKED;
    last_write_error = err;
    if (err == BOF_OK && req->bbs_modlog && actor) {
        bof_modlog_t r = *req->bbs_modlog;
        if (!r.bbs_kind) {
            r.bbs_kind = "mod_ban_from_community";
            r.bbs_other_person = req->person.name;
            r.bbs_undo = !req->ban;
        }
        modlog_done(req->community, actor, req->reason, &r);
    }
    return err;
}

bof_error_t
bof_bbs_resolve_item_reports(const bof_actor_t *actor,
                             const bof_bbs_resolve_item_reports_t *req,
                             int *count)
{
    int local;
    if (!req->community || !is_valid_existing_brdname(req->community) ||
        !req->bbs_post_file || !bof_bbs_valid_post_file(req->bbs_post_file))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK(actor, req->community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    return WRITE(resolve_item_reports, count ? count : &local, actor, req);
}

int
bof_bbs_report_matches_post(const char *bbs_dir, const bof_report_t *r)
{
    bof_post_t fh;
    bof_post_version_t ver = { .size = r->bbs_size, .hash = r->bbs_hash };

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, r->bbs_post_file, sizeof(fh.bbs_post_file));
    bof_post_ref_t post = {
        .community = r->bbs_community, .bbs_dir = bbs_dir, .bbs_header = &fh,
    };
    return bof_bbs_post_version_matches(&post, &ver);
}

int
bof_modlog_write(const char *community, const bof_actor_t *actor,
                 const char *reason, int reason_audit_only,
                 const bof_modlog_t *m)
{
    return modlog_write_all(community, actor, reason, reason_audit_only, m);
}

int
bof_modlog_note_edit(const char *community, const bof_actor_t *actor)
{
    const bof_community_ops_t *b = get_backend();

    if (!b->note_modlog_edit ||
        b->note_modlog_edit(backend_ctx, community, actor) != 0)
        return -1;
    return 0;
}

/* ------------------------------------------------------------------------
 * Reads
 * ------------------------------------------------------------------------ */

int
bof_bbs_lists_files(const char *community, const char *dir)
{
    return get_backend()->bbs_lists_files && dir &&
           dir_in_community(community, dir);
}

bof_error_t
bof_get_posts(const bof_get_posts_t *req, bof_get_posts_response_t *out)
{
    bof_error_t err;
    int bid;

    if (req->bbs_dir && !dir_in_community(req->community, req->bbs_dir))
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = READ(get_posts, req, out)) != BOF_OK ||
        (!out->read && !out->bbs_changed))
        return err;
    bid = bof_site_find_community(req->community);
    for (int i = 0; i < out->count; i++) {
        int v = bid ? bof_bbs_post_is_unread(bid, out->posts[i].bbs_post_file,
                                             out->posts[i].updated_at) : 1;
        if (out->read)
            out->read[i] = v != 1;
        if (out->bbs_changed)
            out->bbs_changed[i] = v == 2;
    }
    return BOF_OK;
}

bof_error_t
bof_get_post(const bof_get_post_t *req, bof_get_post_response_t *out)
{
    if (req->bbs_dir && !dir_in_community(req->community, req->bbs_dir))
        return BOF_ERR_INVALID_BODY_FIELD;
    return READ(get_post, req, out);
}

bof_error_t
bof_bbs_get_post_body(const bof_post_ref_t *post, const char *dest_path,
                      bof_post_version_t *ver)
{
    SAFE_POST(post);
    if (dest_path && !safe_path(dest_path))
        return BOF_ERR_INVALID_BODY_FIELD;
    return READ(get_post_body, post, dest_path, ver);
}

bof_error_t
bof_get_comments(const bof_get_comments_t *req,
                 bof_get_comments_response_t *out)
{
    SAFE_POST(&req->post);
    return READ(get_comments, req, out);
}

bof_error_t
bof_get_comment_revisions(const bof_get_comment_revisions_t *req,
                          bof_get_comment_revisions_response_t *out)
{
    out->count = 0;
    if (!req->post.bbs_header || req->bbs_floor <= 0 || req->limit <= 0 ||
        !out->revisions)
        return BOF_ERR_INVALID_BODY_FIELD;
    SAFE_POST(&req->post);
    return READ(get_comment_revisions, req, out);
}

bof_error_t
bof_list_reports(const bof_actor_t *actor, const bof_list_reports_t *req,
                 bof_list_reports_response_t *out)
{
    bof_error_t err;

    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (req->community)
        CHECK(actor, req->community, BOF_CAN_MODERATE_COMMUNITY, NULL);
    else if ((err = check(actor, BOF_CAN_LIST_REPORTS, NULL, NULL)) != BOF_OK)
        return err;
    return READ(list_reports, req, out);
}

bof_error_t
bof_get_modlog(const bof_actor_t *actor, const bof_get_modlog_t *req,
               bof_get_modlog_response_t *out)
{
    bof_error_t err;

    if (!req || !out || !out->entries || req->limit <= 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    out->count = 0;
    if (req->community)
        CHECK(actor, req->community, req->bbs_audit ? BOF_CAN_MODERATE_COMMUNITY : BOF_CAN_SEE_COMMUNITY,
              NULL);
    else if ((err = check(actor, BOF_CAN_GET_MODLOG, NULL, NULL)) != BOF_OK)
        return err;
    return READ(get_modlog, req, out);
}

int
bof_bbs_post_version_matches(const bof_post_ref_t *post,
                             const bof_post_version_t *ver)
{
    const bof_community_ops_t *b = get_backend();
    return b->post_version_matches ?
        b->post_version_matches(backend_ctx, post, ver) : 0;
}

bof_error_t
bof_bbs_get_post_file(const bof_post_ref_t *post, char *path, size_t sz)
{
    char buf[PATHLEN];
    bof_error_t err;

    if (!post || !post->bbs_dir || !post->bbs_header ||
        !post->bbs_header->bbs_post_file[0] || !path || !sz)
        return BOF_ERR_INVALID_BODY_FIELD;
    SAFE_POST(post);
    // The files of a board are the posts, or the cache of the backend.
    if ((err = READ(refresh_post, post)) != BOF_OK)
        return err;
    bof_site.files->post_path(buf, post->bbs_dir,
                              post->bbs_header->bbs_post_file);
    if (strlcpy(path, buf, sz) >= sz)
        return BOF_ERR_INVALID_BODY_FIELD;
    return BOF_OK;
}

/* ------------------------------------------------------------------------
 * IDs
 * ------------------------------------------------------------------------ */

bof_error_t
bof_bbs_get_post_id(const bof_post_ref_t *post, bof_post_id_t *id)
{
    if (!post || !id)
        return BOF_ERR_INVALID_BODY_FIELD;
    *id = 0;
    SAFE_POST(post);
    return READ(get_post_id, post, id);
}

bof_error_t
bof_bbs_get_post_key(bof_post_id_t id, bof_post_key_t *key)
{
    if (id <= 0 || !key)
        return BOF_ERR_INVALID_BODY_FIELD;
    memset(key, 0, sizeof(*key));
    return READ(get_post_key, id, key);
}

bof_error_t
bof_bbs_find_post(const bof_post_key_t *key, bof_found_post_t *out)
{
    if (!key || !key->community[0] || !key->bbs_post_file[0] || !out ||
        !out->bbs_header || !is_valid_existing_brdname(key->community) ||
        !bof_bbs_valid_post_file(key->bbs_post_file))
        return BOF_ERR_INVALID_BODY_FIELD;
    return READ(find_post, key, out);
}

bof_error_t
bof_get_ban_expires(const char *community, const char *username,
                    int64_t *expires)
{
    *expires = 0;
    return READ(bbs_get_ban_expires, community, username, expires);
}

bof_error_t
bof_bbs_community_id(const char *name, bof_community_id_t *id)
{
    if (!name || !*name || !id)
        return BOF_ERR_INVALID_BODY_FIELD;
    *id = 0;
    return READ(get_community_id, name, id);
}

/* ------------------------------------------------------------------------
 * The time capsule
 * ------------------------------------------------------------------------ */

bof_error_t
bof_get_post_revisions(const bof_post_ref_t *post, int *count)
{
    if (!post || !post->bbs_dir || !post->bbs_header ||
        !post->bbs_header->bbs_post_file[0] || !count)
        return BOF_ERR_INVALID_BODY_FIELD;
    *count = 0;
    SAFE_POST(post);
    return READ(get_post_revisions, post, count);
}

bof_error_t
bof_get_post_revision_file(const bof_post_ref_t *post, int rev,
                               char *path, size_t sz)
{
    if (!post || !post->bbs_dir || !post->bbs_header ||
        !post->bbs_header->bbs_post_file[0] || rev <= 0 || !path || !sz)
        return BOF_ERR_INVALID_BODY_FIELD;
    SAFE_POST(post);
    return READ(get_post_revision_file, post, rev, path, sz);
}

bof_error_t
bof_list_post_revisions(const bof_list_post_revisions_t *req,
                            bof_list_post_revisions_response_t *out)
{
    if (!req || !req->post.bbs_dir || !req->post.bbs_header ||
        !req->post.bbs_header->bbs_post_file[0] || req->start < 0 ||
        req->limit <= 0 || !out || !out->revisions)
        return BOF_ERR_INVALID_BODY_FIELD;
    out->count = out->bbs_total = 0;
    SAFE_POST(&req->post);
    return READ(list_post_revisions, req, out);
}

bof_error_t
bof_bbs_get_archive_years(const char *community,
                          bof_bbs_archive_year_t *years, int limit,
                          int *count)
{
    if (!count)
        return BOF_ERR_INVALID_BODY_FIELD;
    *count = 0;
    if (!community || !is_valid_existing_brdname(community) || !years ||
        limit <= 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    return READ(get_archive_years, community, years, limit, count);
}

bof_error_t
bof_bbs_list_archived_posts(const bof_bbs_list_archived_posts_t *req,
                           bof_bbs_list_archived_posts_response_t *out)
{
    if (!req || !req->bbs_dir || req->start < 0 || req->limit <= 0 ||
        !out || !out->posts ||
        !dir_in_community(req->community, req->bbs_dir))
        return BOF_ERR_INVALID_BODY_FIELD;
    out->count = out->bbs_total = 0;
    return READ(list_archived_posts, req, out);
}

/* ------------------------------------------------------------------------
 * Communities: what the board header cannot say
 * ------------------------------------------------------------------------ */

// What admins do to a community, of which only the place, the moderators and
// the group are known; NULL if it is not about one.
static bof_error_t
check_admin(const bof_actor_t *actor, bof_ability_t ability, const char *community)
{
    bof_community_t c = { 0 };
    int found = community && person_of(actor) &&
        bof_site_get_community(bof_site_find_community(community), &c, 1);

    return check(actor, ability, found ? &c : NULL, NULL);
}

#define CHECK_ADMIN(actor, ability, community) do {                         \
    bof_error_t ca_ = check_admin((actor), (ability), (community));         \
    if (ca_ != BOF_OK)                                                      \
        return ca_;                                                         \
} while (0)

// Whether name would share the community name of a board other than bid.
static int
community_name_taken(const char *name, int bid)
{
    int other = bof_site_find_lemmy_community(name);

    return other && other != bid;
}

bof_error_t
bof_edit_community(const bof_actor_t *actor, const bof_edit_community_t *req)
{
    bof_error_t err;
    bof_community_t c;

    if (!req || !req->community || req->bbs_board_id < 1 ||
        req->bbs_board_id > MAX_BOARD)
        return BOF_ERR_INVALID_BODY_FIELD;
    int found = bof_bbs_get_community_at(req->bbs_board_id, &c) == BOF_OK;
    const char *name = req->community->name;
    // A board keeps the name it has, even one the rules of names no longer
    // allow (older boards may have only 2 letters) or that clashes; a new
    // name must be valid. None: the slot is emptied.
    if ((req->set & BOF_COMMUNITY_NAME) && name[0] &&
        !(found && strcmp(c.name, name) == 0)) {
        if (!is_valid_brdname(name))
            return BOF_ERR_INVALID_BODY_FIELD;
        if (community_name_taken(name, req->bbs_board_id))
            return BOF_ERR_COMMUNITY_ALREADY_EXISTS;
    }
    bof_ability_t need = BOF_CAN_EDIT_COMMUNITY;
    if (req->set == BOF_COMMUNITY_ATTR && req->bbs_attr_mask) {
        const bof_bbs_setting_t *s = bof_bbs_get_setting(req->bbs_attr_mask);
        if (s && s->ability == BOF_CAN_SET_COMMUNITY_SLOW_MODE)
            need = BOF_CAN_SET_COMMUNITY_SLOW_MODE;
    }
    if ((err = check(actor, need, found ? &c : NULL, NULL)) != BOF_OK)
        return err;
    return CALL(edit_community, actor, req);
}

bof_error_t
bof_create_community(const bof_actor_t *actor,
                     const bof_create_community_t *req,
                     bof_create_community_response_t *out)
{
    bof_create_community_response_t local = { 0 };

    if (!req || !req->community || req->bbs_board_id < 0 ||
        req->bbs_board_id > MAX_BOARD ||
        !is_valid_brdname(req->community->name))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (community_name_taken(req->community->name, req->bbs_board_id))
        return BOF_ERR_COMMUNITY_ALREADY_EXISTS;
    bof_community_t parent;
    const char *target = NULL;
    if (req->community->bbs_group_id > 1 &&
        bof_bbs_get_community_at(req->community->bbs_group_id, &parent) ==
        BOF_OK)
        target = parent.name;
    CHECK_ADMIN(actor, BOF_CAN_CREATE_COMMUNITY, target);
    if (out)
        memset(out, 0, sizeof(*out));
    return WRITE(create_community, out ? out : &local, actor, req);
}

bof_error_t
bof_bbs_remove_moderator(const bof_actor_t *actor,
                         const bof_bbs_remove_moderator_t *req, int *count)
{
    int changed = 0;

    if (!req || !req->bbs_person)
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK_ADMIN(actor, BOF_CAN_ADD_MOD_TO_COMMUNITY, NULL);
    for (int bid = 1, n = bof_site_communities(); bid <= n; bid++) {
        bof_community_t c;
        bof_edit_community_t ed = {
            .bbs_board_id = bid, .community = &c,
            .set = BOF_COMMUNITY_MODERATORS,
        };
        int kept = 0;

        if (!bof_site_get_community(bid, &c, 0))
            continue;
        for (int m = 0; m < c.nmoderators; m++)
            if (c.moderators[m] != req->bbs_person)
                c.moderators[kept++] = c.moderators[m];
        if (kept == c.nmoderators)
            continue;
        c.nmoderators = kept;
        char line[BOF_COMMUNITY_NAME_MAX + BOF_PERSON_NAME_SIZE + 8];
        snprintf(line, sizeof(line), "[%s] %s", req->name ? req->name : "?",
                 c.name);
        bof_site_append_log(BOF_LOG_BBS_MODERATOR_REMOVED, c.name, line, NULL);
        if (CALL(edit_community, actor, &ed) == BOF_OK)
            changed++;
    }
    if (count)
        *count = changed;
    return BOF_OK;
}

// --------------------------------------------------------------------------
// What the services keep of an account (bof_purge_person() and friends)

void
bof_person_note(const char *what, const char *userid, const char *more)
{
    char line[BOF_LINE_SIZE];

    snprintf(line, sizeof(line), "%s %-12s %s", what, userid, more ? more : "");
    bof_site_append_log(BOF_LOG_USER_HISTORY, NULL, line, NULL);
}

bof_error_t
bof_person_fail(const char *what, const char *userid, const char *why)
{
    bof_person_note(what, userid, why);
    return BOF_ERR_COULDNT_UPDATE_USER;
}

static void
person_root(char *root, size_t sz, const char *userid)
{
    snprintf(root, sz, "user:%s", userid);
}

// The mail folder of userid into home (relative to BBSHOME), then
// out of gem.svc.
static bof_error_t
archive_mail_folder(const char *userid, const char *home)
{
    char root[GEM_ROOT_SIZE], man[PATHLEN], dir[PATHLEN];

    person_root(root, sizeof(root), userid);
    if (gem_stat(root, NULL) != 0) {
        if (gem_last_error_is(GEM_ERR_NO_ROOT))
            return BOF_OK;
    } else {
        bof_site_archived_mail_folder(home, man, sizeof(man));
        snprintf(dir, sizeof(dir), BBSHOME "/%s", man);
        if (gem_root_export(root, dir) == 0 && gem_root_delete(root) == 0)
            return BOF_OK;
    }
    return bof_person_fail("GEM_ARCHIVE_FAIL", userid, gem_last_error());
}

bof_error_t
bof_purge_person(const bof_actor_t *actor,
                     const bof_purge_person_t *req)
{
    bof_error_t err = BOF_OK;
    char home[PATHLEN];

    if (!req || !req->name || !is_validuserid(req->name) ||
        (req->bbs_home && !*req->bbs_home))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK_ADMIN(actor, BOF_CAN_PURGE_PERSON, NULL);

    if (req->bbs_person) {
        bof_bbs_remove_moderator_t rm = {
            .bbs_person = req->bbs_person, .name = req->name,
        };
        bof_bbs_remove_moderator(actor, &rm, NULL);
    }
    if (req->bbs_home)
        strlcpy(home, req->bbs_home, sizeof(home));
    else
        bof_site_purged_person_files(req->name, home, sizeof(home));
    // Without a place for them, the services keep them.
    if (home[0] && archive_mail_folder(req->name, home) != BOF_OK)
        err = BOF_ERR_COULDNT_UPDATE_USER;
    // The mails go with the home (the backend writes them out there).
    void *mctx;
    const bof_mailbox_ops_t *mb = bof_mailbox_get(&mctx);
    if (home[0] && mb->purge_mailbox) {
        char dir[PATHLEN];
        snprintf(dir, sizeof(dir), BBSHOME "/%s", home);
        if (mb->purge_mailbox(mctx, req->name, dir) != BOF_OK)
            err = BOF_ERR_COULDNT_UPDATE_USER;
    }
    if (rdmk_drop_person(req->name) < 0)
        err = bof_person_fail("READMARK_DROP_FAIL", req->name, NULL);
    return err;
}

bof_error_t
bof_bbs_rename_person(const bof_actor_t *actor,
                      const bof_bbs_rename_person_t *req)
{
    bof_error_t err = BOF_OK;
    char from[GEM_ROOT_SIZE], to[GEM_ROOT_SIZE];

    if (!req || !req->name || !req->new_name || !is_validuserid(req->name) ||
        !is_validuserid(req->new_name))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK_ADMIN(actor, BOF_CAN_PURGE_PERSON, NULL);

    person_root(from, sizeof(from), req->name);
    person_root(to, sizeof(to), req->new_name);
    if (gem_root_rename(from, to) < 0 && !gem_last_error_is(GEM_ERR_NO_ROOT))
        err = bof_person_fail("GEM_RENAME_FAIL", req->name, gem_last_error());
    void *mctx;
    const bof_mailbox_ops_t *mb = bof_mailbox_get(&mctx);
    if (mb->rename_mailbox &&
        mb->rename_mailbox(mctx, req->name, req->new_name) != BOF_OK)
        err = BOF_ERR_COULDNT_UPDATE_USER;
    if (rdmk_rename_person(req->name, req->new_name) < 0)
        err = bof_person_fail("READMARK_RENAME_FAIL", req->name, NULL);
    return err;
}

bof_error_t
bof_bbs_restore_person(const bof_actor_t *actor, const char *name)
{
    bof_error_t err = BOF_OK;
    char home[PATHLEN], man[PATHLEN], root[GEM_ROOT_SIZE];

    if (!name || !is_validuserid(name))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK_ADMIN(actor, BOF_CAN_PURGE_PERSON, NULL);

    // Without a place for the files, purge left all in the services.
    bof_site_purged_person_files(name, home, sizeof(home));
    if (!home[0])
        return BOF_OK;
    // The mail folder purge wrote into the home goes back to gem.svc.
    if (bof_site_restored_mail_folder(name, man, sizeof(man))) {
        person_root(root, sizeof(root), name);
        if (gem_root_import(root) == 0)
            RmTree(man);
        else
            err = bof_person_fail("GEM_RESTORE_FAIL", name, gem_last_error());
    }
    // The mails came back with the home: the backend takes them again.
    void *mctx;
    const bof_mailbox_ops_t *mb = bof_mailbox_get(&mctx);
    if (mb->restore_mailbox && mb->restore_mailbox(mctx, name) != BOF_OK)
        err = BOF_ERR_COULDNT_UPDATE_USER;
    return err;
}

bof_error_t
bof_remove_community(const bof_actor_t *actor,
                     const bof_remove_community_t *req,
                     bof_remove_community_response_t *out)
{
    bof_remove_community_response_t local = { 0 };

    if (!req || !req->community || !is_valid_existing_brdname(req->community) ||
        req->removed != 1 || (req->reason && !plain_text(req->reason)))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK_ADMIN(actor, BOF_CAN_REMOVE_COMMUNITY, req->community);
    if (out)
        memset(out, 0, sizeof(*out));
    return WRITE(remove_community, out ? out : &local, actor, req);
}

bof_error_t
bof_bbs_rename_community(const bof_actor_t *actor,
                         const bof_bbs_rename_community_t *req)
{
    // The board may have an older name; the new one must follow the rules.
    if (!req || !req->community || !req->new_name ||
        !is_valid_existing_brdname(req->community) ||
        !is_valid_brdname(req->new_name))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (community_name_taken(req->new_name,
                             bof_site_find_community(req->community)))
        return BOF_ERR_COMMUNITY_ALREADY_EXISTS;
    CHECK_ADMIN(actor, BOF_CAN_BBS_RENAME_COMMUNITY, req->community);
    return CALL(rename_community, actor, req);
}

bof_error_t
bof_bbs_merge_communities(const bof_actor_t *actor,
                          const bof_bbs_merge_communities_t *req,
                          bof_bbs_merge_communities_response_t *out)
{
    bof_bbs_merge_communities_response_t local = { 0 };

    if (!req || !req->from || !req->to ||
        !is_valid_existing_brdname(req->from) ||
        !is_valid_existing_brdname(req->to) ||
        strcasecmp(req->from, req->to) == 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK_ADMIN(actor, BOF_CAN_BBS_REBUILD_COMMUNITY, req->to);
    if (out)
        memset(out, 0, sizeof(*out));
    return WRITE(merge_communities, out ? out : &local, actor, req);
}

bof_error_t
bof_bbs_rebuild_community(const bof_actor_t *actor,
                          const bof_bbs_rebuild_community_t *req,
                          bof_bbs_rebuild_community_response_t *out)
{
    bof_bbs_rebuild_community_response_t local = { 0 };

    if (!req || !req->community || !is_valid_existing_brdname(req->community))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK_ADMIN(actor, BOF_CAN_BBS_REBUILD_COMMUNITY, req->community);
    if (out)
        memset(out, 0, sizeof(*out));
    return WRITE(rebuild_community, out ? out : &local, actor, req);
}

static bof_error_t
check_link(const bof_actor_t *actor, int group_id)
{
    // Its place says all, also of one that is not there.
    const bof_community_t group = { .bbs_board_id = group_id };

    return check(actor, BOF_CAN_BBS_LINK_COMMUNITY, &group, NULL);
}

bof_error_t
bof_bbs_create_community_link(const bof_actor_t *actor,
                              const bof_bbs_community_link_t *req)
{
    if (!req || req->bbs_group_id < 1 || req->bbs_group_id > MAX_BOARD ||
        req->bbs_target_id < 1 || req->bbs_target_id > MAX_BOARD ||
        req->bbs_group_id == req->bbs_target_id)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (bof_site_communities()) {
        bof_community_t group, target;
        if (req->bbs_group_id != 1 &&
            !(bof_site_get_community(req->bbs_group_id, &group, 1) &&
              bof_bbs_lists_communities(&group)))
            return BOF_ERR_COULDNT_FIND_COMMUNITY;
        if (!bof_site_get_community(req->bbs_target_id, &target, 1))
            return BOF_ERR_COULDNT_FIND_COMMUNITY;
        if ((target.bbs_attr & BRD_GROUPBOARD) ||
            target.bbs_group_id == req->bbs_group_id)
            return BOF_ERR_INVALID_BODY_FIELD;
    }
    bof_error_t err = check_link(actor, req->bbs_group_id);
    if (err != BOF_OK)
        return err;
    return CALL(create_community_link, actor, req);
}

bof_error_t
bof_bbs_delete_community_link(const bof_actor_t *actor,
                              const bof_bbs_community_link_t *req)
{
    if (!req || req->bbs_group_id < 1 || req->bbs_group_id > MAX_BOARD ||
        req->bbs_target_id < 1 || req->bbs_target_id > MAX_BOARD ||
        req->bbs_group_id == req->bbs_target_id)
        return BOF_ERR_INVALID_BODY_FIELD;
    bof_error_t err = check_link(actor, req->bbs_group_id);
    if (err != BOF_OK)
        return err;
    return CALL(delete_community_link, actor, req);
}

bof_error_t
bof_bbs_remove_community_links(const bof_actor_t *actor, int bbs_board_id,
                               int *count)
{
    bof_community_t c = { 0 };
    bof_error_t err;

    if (bbs_board_id < 1 || bbs_board_id > MAX_BOARD)
        return BOF_ERR_INVALID_BODY_FIELD;
    int found = bof_site_get_community(bbs_board_id, &c, 1);
    if ((err = check(actor, BOF_CAN_REMOVE_COMMUNITY, found ? &c : NULL,
                     NULL)) != BOF_OK)
        return err;
    if (count)
        *count = 0;
    return CALL(remove_community_links, actor, bbs_board_id, count);
}
