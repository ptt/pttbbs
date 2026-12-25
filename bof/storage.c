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
#include "gem.h"

// The board cache of the BBS (each process attaches it).
extern SHM_t *SHM;
extern boardheader_t *bcache;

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

// The backend when none was set: BOF_DEFAULT_COMMUNITY (config.h), the
// files backend unless pttbbs.conf names another (a bof_community_ops_t
// declared in bof_storage.h).

static const bof_community_ops_t *
get_backend(void)
{
    if (!backend)
        bof_community_set(&BOF_DEFAULT_COMMUNITY, NULL);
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

#define POST_FILE(ref) ((ref).bbs_header ? (ref).bbs_header->filename : NULL)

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
    return n <= FNLEN;
}

int
bof_bbs_post_hidden(const fileheader_t *fh)
{
    return fh && (fh->filemode & FILE_HIDE);
}

#define LOCKED_MODES (FILE_MARKED | FILE_SOLVED)

int
bof_bbs_post_locked(const fileheader_t *fh)
{
    return fh && (fh->filemode & LOCKED_MODES) == LOCKED_MODES;
}

// Whether a file name given by any caller cannot leave its list: no '/',
// and not one of the files of the list itself (.DIR, ...). "" is a record
// without a file, FN_SAFEDEL the name tombstones keep.
static int
safe_post_file(const char *name)
{
    if (strcmp(name, FN_SAFEDEL) == 0)
        return 1;
    return !strchr(name, '/') && name[0] != '.' && strlen(name) <= FNLEN;
}

// Whether path has no way up ("..").
static int
safe_path(const char *path)
{
    return path && !strstr(path, "..");
}

// Whether dir is a list in the directory of community (boards/c/Name/),
// or, without a community, of some board.
static int
dir_in_community(const char *community, const char *dir)
{
    size_t n;

    if (!safe_path(dir))
        return 0;
    if (!community)
        return strncmp(dir, "boards/", 7) == 0;
    if (!is_valid_existing_brdname(community))
        return 0;
    // Under boards/<c>/<community>/ (as setbpath() makes it), compared
    // without making it: lists are read record by record through here.
    n = strlen(community);
    return strncasecmp(dir, "boards/", 7) == 0 &&
           tolower((unsigned char)dir[7]) ==
               tolower((unsigned char)community[0]) &&
           dir[8] == '/' && strncasecmp(dir + 9, community, n) == 0 &&
           dir[9 + n] == '/' && dir[10 + n];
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
// board itself (.DIR, by the name the board has), whatever the caller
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
    setbfile(g->dir, g->community, FN_DIR);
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
    fileheader_t fh;
    bof_post_ref_t ref;
} gated_post_t;

static bof_error_t
gate_post(const bof_actor_t *actor, const bof_post_ref_t *in,
          gated_post_t *g)
{
    const char *community = in->community, *dir = in->bbs_dir;
    bof_error_t err;

    g->ref = *in;
    if (in->bbs_header && !safe_post_file(in->bbs_header->filename))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!person_of(actor)) {
        if (dir && !dir_in_community(community, dir))
            return BOF_ERR_INVALID_BODY_FIELD;
        return BOF_OK;
    }
    if (!in->bbs_header || !bof_bbs_valid_post_file(in->bbs_header->filename))
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = gate_dir(actor, &community, &dir, &g->d)) != BOF_OK)
        return err;
    g->ref.community = community;
    g->ref.bbs_dir = dir;
    g->ref.bbs_header = &g->fh;
    if (in->bbs_index > 0 &&
        get_fileheader(dir, &g->fh, in->bbs_index) > 0 &&
        strcmp(g->fh.filename, in->bbs_header->filename) == 0)
        return BOF_OK;

    bof_post_key_t key;
    bof_found_post_t found = { .bbs_header = &g->fh };
    strlcpy(key.community, community, sizeof(key.community));
    strlcpy(key.bbs_post_file, in->bbs_header->filename,
            sizeof(key.bbs_post_file));
    if ((err = READ(find_post, &key, &found)) != BOF_OK)
        return err == BOF_ERR_BBS_STORAGE_NOT_SUPPORTED ?
            BOF_ERR_COULDNT_FIND_POST : err;
    g->ref.bbs_index = found.bbs_index;
    return BOF_OK;
}

// Whether the post is hidden as its list has it now, not only as the
// caller saw it: a session may hold a record from before it was hidden.
int
bof_post_hidden_now(const bof_post_ref_t *post)
{
    const fileheader_t *in = post->bbs_header;
    fileheader_t fh;

    if (!in)
        return 0;
    if (bof_bbs_post_hidden(in))
        return 1;
    if (!post->bbs_dir || !in->filename[0])
        return 0;
    if (post->bbs_index > 0 &&
        get_fileheader(post->bbs_dir, &fh, post->bbs_index) > 0 &&
        strcmp(fh.filename, in->filename) == 0)
        return bof_bbs_post_hidden(&fh);
    return search_dir_by_filename(post->bbs_dir, in->filename, &fh) > 0 &&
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

typedef enum {
    MAY_READ,       // read the community (e.g. to report)
    MAY_POST,       // post in it
    MAY_COMMENT,    // comment on (or vote on) post
    MAY_EDIT,       // change post as its author, or as a moderator
    MAY_DELETE,     // delete post as its creator only (Lemmy's DeletePost)
    MAY_MODERATE,   // as a moderator of the community (or an admin)
} may_t;

// The author is the one shown in the list, and posts made before the account
// are not its own, as mbbsd's is_file_owner() checks.
int
bof_bbs_is_post_creator(const bof_person_t *p, const fileheader_t *post)
{
    if (post && (post->filemode & FILE_ANONYMOUS))
        return p->id > 0 && anon_post_author(post) == (uint32_t)p->id;
    if (!post || strcasecmp(post->owner, p->name) != 0)
        return 0;
    if (p->published) {
        time4_t ts = get_fhdr_stamp_ts(post->filename);
        if (!ts || (int64_t)time4_to_time(ts) < p->published)
            return 0;
    }
    return 1;
}

static bof_error_t
check_actor(const bof_actor_t *actor, const char *community, may_t may,
            const fileheader_t *post)
{
    const bof_person_t *p = person_of(actor);
    bof_community_t c;
    bof_error_t err;

    if (!p)
        return BOF_OK;      // the caller has checked
    if (!community || bof_get_community(community, &c) != BOF_OK)
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    if ((err = bof_bbs_can_read(p, &c, NULL)) != BOF_OK)
        return err;
    switch (may) {
    case MAY_READ:
        return BOF_OK;
    case MAY_POST:
        return bof_bbs_can_post(p, &c, NULL);
    case MAY_COMMENT:
        return bof_bbs_can_comment(p, &c, post, NULL);
    case MAY_EDIT:
        if (bof_bbs_may_moderate(p, &c) ||
            (post && bof_bbs_is_post_creator(p, post)))
            return BOF_OK;
        return BOF_ERR_NO_POST_EDIT_ALLOWED;
    case MAY_DELETE:
        // Moderators take others' posts down with RemovePost, which is
        // recorded with a reason; as in Lemmy, DeletePost is not for them.
        return bof_bbs_is_post_creator(p, post) ? BOF_OK :
            BOF_ERR_NO_POST_EDIT_ALLOWED;
    case MAY_MODERATE:
        return bof_bbs_may_moderate(p, &c) ? BOF_OK :
            BOF_ERR_NOT_A_MODERATOR;
    }
    return BOF_ERR_UNKNOWN;
}

#define CHECK(actor, community, may, post) do {                             \
    bof_error_t ce_ = check_actor((actor), (community), (may), (post));     \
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
    fileheader_t fh;
    GATE_DIR(bof_create_post_t);
    if (req->bbs_body_format != BOF_BODY_FORMAT_BBS &&
        (req->bbs_body_format != BOF_BODY_FORMAT_MARKDOWN ||
         !req->body == !req->bbs_content_path))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (req->bbs_header && req->bbs_header->filename[0] &&
        !safe_post_file(req->bbs_header->filename))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK(actor, req->community, MAY_POST, NULL);
    if (person_of(actor)) {
        const char *title = req->name && req->name[0] ? req->name :
            req->bbs_header ? req->bbs_header->title : NULL;
        // A new post of the actor, from its title and body alone.
        if (!actor->name || !req->body || req->bbs_content_path ||
            req->bbs_crosspost_community || req->bbs_crosspost_file ||
            !req->bbs_header || !title || !title[0] || !plain_text(title))
            return BOF_ERR_INVALID_BODY_FIELD;
        memset(&fh, 0, sizeof(fh));
        strlcpy(fh.title, title, sizeof(fh.title));
        strlcpy(fh.owner, actor->name, sizeof(fh.owner));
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
    CHECK(actor, req->post.community, MAY_EDIT, req->post.bbs_header);
    if (bof_post_hidden_now(&req->post))
        return BOF_ERR_LOCKED;
    if (person_of(actor)) {
        // The title and body; the rest of the record is the editor's.
        bof_community_t c;
        if ((req->name && !plain_text(req->name)) ||
            (req->bbs_body_path &&
             strncmp(req->bbs_body_path, "tmp/", 4) != 0))
            return BOF_ERR_INVALID_BODY_FIELD;
        if ((req->bbs_money ||
             req->bbs_modified || req->bbs_no_revision) &&
            (bof_get_community(req->post.community, &c) != BOF_OK ||
             !bof_bbs_may_moderate(person_of(actor), &c)))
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
    CHECK(actor, req->post.community, MAY_DELETE, req->post.bbs_header);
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
    CHECK(actor, req->post.community, MAY_MODERATE, NULL);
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
    int (*selected)(const struct fileheader_t *fh, int index, void *ctx);
    void *ctx;
} visible_selection_t;

static int
visible_selected(const struct fileheader_t *fh, int index, void *ctx)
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
    CHECK(actor, req->community, MAY_MODERATE, NULL);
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
    CHECK(actor, req->community, MAY_MODERATE, NULL);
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
    if (req->bbs_archived && !safe_post_file(req->bbs_archived->filename))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK(actor, req->community, MAY_MODERATE, NULL);
    bof_error_t err = WRITE(restore_post, out ? out : &local, actor, req);
    if (err == BOF_OK)
        modlog_done_post(req->community, actor, req->reason, req->bbs_modlog,
                         "mod_remove_post",
                         req->bbs_archived ? req->bbs_archived->filename : NULL,
                         0, 1);
    return err;
}

bof_error_t
bof_bbs_hide_post(const bof_actor_t *actor, const bof_bbs_hide_post_t *req,
                  bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    GATE_POST(bof_bbs_hide_post_t, post);
    CHECK(actor, req->post.community, MAY_MODERATE, NULL);
    if (req->hidden) {
        // Only the site (sysop, police) hides; moderators may show again.
        const bof_person_t *p = person_of(actor);
        if (p && !p->admin && !(p->bbs_perms & (PERM_SYSOP | PERM_POLICE)))
            return BOF_ERR_NOT_AN_ADMIN;
    }
    bof_error_t err = WRITE(hide_post, out ? out : &local, actor, req);
    if (err == BOF_OK)
        modlog_done_post(req->post.community, actor, req->reason,
                         req->bbs_modlog, "bbs_mod_hide_post",
                         POST_FILE(req->post), 0, !req->hidden);
    if (err == BOF_OK && req->hidden)
        resolve_reports_of(actor, req->post.community, POST_FILE(req->post),
                           0);
    return err;
}

static int
save_bottom_header(int bid, const boardheader_t *bh)
{
    return modify_boardheader(bh, bid);
}

bof_error_t
bof_feature_post(const bof_actor_t *actor, const bof_feature_post_t *req,
                 bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    int bid = 0, slot_idx = -1, num = 0;
    boardheader_t bh;
    aidu_t target_raw = 0;

    GATE_POST(bof_feature_post_t, post);
    CHECK(actor, req->post.community, MAY_MODERATE, NULL);

    if (SHM && bcache && req->post.bbs_header) {
        bid = getbnum(req->post.community);
        if (bid >= 1 && bid <= MAX_BOARD && getbcache(bid)) {
            resolve_board_bottoms(bid, NULL, save_bottom_header);
            get_boardheader(&bh, bid);
            target_raw = aidu_raw(fn2aidu(req->post.bbs_header->filename));
            if (target_raw != 0) {
                for (int i = 0; i < MAX_BOTTOM_POSTS; i++) {
                    if (aidu_raw(bh.bottom[i]) == 0)
                        continue;
                    if (aidu_raw(bh.bottom[i]) == target_raw)
                        slot_idx = i;
                    num++;
                }
                if (req->featured && slot_idx < 0 && num >= MAX_BOTTOM_POSTS)
                    return BOF_ERR_BBS_NOT_ALLOWED;
            }
        }
    }

    bof_error_t err = WRITE(feature_post, out ? out : &local, actor, req);
    if (err != BOF_OK || target_raw == 0 || bid < 1 || bid > MAX_BOARD)
        return err;

    // Keep boardheader_t.bottom[] in sync so mbbsd sees pins from any client.
    if (req->featured && slot_idx < 0) {
        bh.bottom[num] = aidu_with_idx(target_raw, req->post.bbs_index);
        if (modify_boardheader(&bh, bid) == 0)
            setbottomtotal(bid);
    } else if (!req->featured && slot_idx >= 0) {
        for (int i = slot_idx; i + 1 < MAX_BOTTOM_POSTS; i++)
            bh.bottom[i] = bh.bottom[i + 1];
        bh.bottom[MAX_BOTTOM_POSTS - 1] = 0;
        if (modify_boardheader(&bh, bid) == 0)
            setbottomtotal(bid);
    }
    return BOF_OK;
}

bof_error_t
bof_bbs_set_post_modes(const bof_actor_t *actor,
                       const bof_bbs_set_post_modes_t *req,
                       bof_post_response_t *out)
{
    bof_post_response_t local = { 0 };
    GATE_POST(bof_bbs_set_post_modes_t, post);
    CHECK(actor, req->post.community, MAY_MODERATE, NULL);
    const fileheader_t *fh = req->post.bbs_header;
    int was = fh && (fh->filemode & FILE_SUSPICIOUS);
    int is = (was || (req->enable & FILE_SUSPICIOUS)) &&
        !(req->disable & FILE_SUSPICIOUS);
    // Before the record that fh points to may change.
    bof_modlog_t m;
    if (fh && was != is)
        bof_modlog_add_post(bof_modlog_init(&m, is ? "標記待查證" :
                                            "解除待查證"), fh);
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
    CHECK(actor, req->post.community, MAY_MODERATE, NULL);
    const fileheader_t *fh = req->post.bbs_header;
    if (!fh)
        return BOF_ERR_COULDNT_FIND_POST;
    if (bof_bbs_post_hidden(fh))
        return BOF_ERR_LOCKED;
    if (!bof_bbs_post_locked(fh) == !req->locked)
        return BOF_OK;
    bof_modlog_t m;     // before the record that fh points to may change
    bof_modlog_add_post(bof_modlog_init(&m, req->locked ? "鎖定文章(停止回應)" :
                                                          "解除鎖定(開放回應)"), fh);
    bof_bbs_set_post_modes_t modes = {
        .post = req->post,
        .enable = req->locked ? LOCKED_MODES : 0,
        .disable = req->locked ? 0 : FILE_SOLVED,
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
    CHECK(actor, req->post.community, MAY_MODERATE, NULL);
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
    CHECK(actor, req->post.community, MAY_MODERATE, NULL);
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
    if (!req->bbs_header || !safe_post_file(req->bbs_header->filename))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK(actor, req->community, MAY_MODERATE, NULL);
    return WRITE(remove_crosspost, out ? out : &local, actor, req);
}

bof_error_t
bof_create_post_like(const bof_actor_t *actor,
                     const bof_create_post_like_t *req,
                     bof_post_like_response_t *out)
{
    bof_post_like_response_t local = { 0 };
    GATE_POST(bof_create_post_like_t, post);
    CHECK(actor, req->post.community, MAY_COMMENT, req->post.bbs_header);
    if (bof_post_hidden_now(&req->post))
        return BOF_ERR_LOCKED;
    return WRITE(create_post_like, out ? out : &local, actor, req);
}

bof_error_t
bof_list_post_likes(const bof_actor_t *actor,
                    const bof_list_post_likes_t *req,
                    bof_list_post_likes_response_t *out)
{
    const bof_person_t *p = person_of(actor);
    bof_error_t err;

    if (!req || req->page < 0 || req->limit <= 0 || !out || !out->post_likes)
        return BOF_ERR_INVALID_BODY_FIELD;
    out->count = out->bbs_total = 0;
    GATE_POST(bof_list_post_likes_t, post);
    CHECK(actor, req->post.community, MAY_READ, NULL);
    if ((err = READ(list_post_likes, req, out)) != BOF_OK)
        return err;
    for (int i = 0; i < out->count; i++)
        if (!out->post_likes[i].creator_id)
            out->post_likes[i].creator_id =
                bof_bbs_person_id(out->post_likes[i].bbs_local_user);
    // Where the votes came from is private.
    if (p && !p->admin && !(p->bbs_perms & PERM_SYSOP))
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
    CHECK(actor, req->post.community, MAY_READ, NULL);
    if ((err = READ(list_crossposts, req, out)) != BOF_OK)
        return err;
    // A board the actor may not read is not named.
    for (int i = 0; i < out->count; i++)
        if (out->crossposts[i].community[0] &&
            check_actor(actor, out->crossposts[i].community, MAY_READ,
                        NULL) != BOF_OK)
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
    CHECK(actor, req->post.community, MAY_READ, NULL);
    if ((err = READ(get_crosspost_parent, req, out)) != BOF_OK)
        return err;
    // A board the actor may not read is not named.
    if (out->community[0] &&
        check_actor(actor, out->community, MAY_READ, NULL) != BOF_OK)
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
    CHECK(actor, req->post.community, MAY_READ, NULL);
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
    char line[STRLEN * 4];
    GATE_POST(bof_create_comment_t, post);
    CHECK(actor, req->post.community, MAY_COMMENT, req->post.bbs_header);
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
        char author[IDLEN + 1];
        uint32_t attr = 0;

        if (!req->bbs_text || !actor || !actor->name)
            return BOF_ERR_INVALID_BODY_FIELD;
        if (req->post.community &&
            bof_get_community(req->post.community, &c) == BOF_OK)
            attr = c.bbs_attr;
        snprintf(author, sizeof(author),
                 (attr & BRD_ALIGNEDCMT) ? "%-*s" : "%.*s", IDLEN,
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
    CHECK(actor, req->post.community, MAY_COMMENT, req->post.bbs_header);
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
    CHECK(actor, req->post.community, MAY_READ, NULL);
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
    CHECK(actor, req->post.community, MAY_MODERATE, NULL);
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

/* ------------------------------------------------------------------------
 * Reports and the modlog
 * ------------------------------------------------------------------------ */

bof_error_t
bof_create_report(const bof_actor_t *actor, const bof_create_report_t *req,
                  bof_report_t *out)
{
    bof_report_t local = { 0 };
    GATE_POST(bof_create_report_t, post);
    CHECK(actor, req->post.community, MAY_READ, NULL);
    return WRITE(create_report, out ? out : &local, actor, req);
}

bof_error_t
bof_resolve_report(const bof_actor_t *actor, const bof_resolve_report_t *req,
                   bof_report_t *out)
{
    bof_report_t local = { 0 };
    if (req->community && !is_valid_existing_brdname(req->community))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK(actor, req->community, MAY_MODERATE, NULL);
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
    CHECK(actor, req->community, MAY_MODERATE, NULL);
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
    CHECK(actor, req->community, MAY_MODERATE, NULL);
    return WRITE(resolve_item_reports, count ? count : &local, actor, req);
}

int
bof_bbs_report_matches_post(const char *bbs_dir, const bof_report_t *r)
{
    fileheader_t fh;
    bof_post_version_t ver = { .size = r->bbs_size, .hash = r->bbs_hash };

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.filename, r->bbs_post_file, sizeof(fh.filename));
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
    bid = SHM && bcache ? getbnum(req->community) : 0;
    for (int i = 0; i < out->count; i++) {
        int v = bid ? bof_bbs_post_is_unread(bid, out->posts[i].filename,
                                             out->posts[i].modified) : 1;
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
    const bof_person_t *p = actor ? actor->bbs_person : NULL;

    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (req->community)
        CHECK(actor, req->community, MAY_MODERATE, NULL);
    else if (p && !p->admin &&
             !(p->bbs_perms & (PERM_SYSOP | PERM_POLICE)))
        return BOF_ERR_NOT_AN_ADMIN;
    return READ(list_reports, req, out);
}

bof_error_t
bof_get_modlog(const bof_actor_t *actor, const bof_get_modlog_t *req,
               bof_get_modlog_response_t *out)
{
    const bof_person_t *p = actor ? actor->bbs_person : NULL;

    if (!req || !out || !out->entries || req->limit <= 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    out->count = 0;
    if (req->community)
        CHECK(actor, req->community, req->bbs_audit ? MAY_MODERATE : MAY_READ,
              NULL);
    else if (p && !p->admin &&
             !(p->bbs_perms & (PERM_SYSOP | PERM_POLICE)))
        return BOF_ERR_NOT_AN_ADMIN;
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
        !post->bbs_header->filename[0] || !path || !sz)
        return BOF_ERR_INVALID_BODY_FIELD;
    SAFE_POST(post);
    // The files of a board are the posts, or the cache of the backend.
    if ((err = READ(refresh_post, post)) != BOF_OK)
        return err;
    setdirpath(buf, post->bbs_dir, post->bbs_header->filename);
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
bof_bbs_get_post_revisions(const bof_post_ref_t *post, int *count)
{
    if (!post || !post->bbs_dir || !post->bbs_header ||
        !post->bbs_header->filename[0] || !count)
        return BOF_ERR_INVALID_BODY_FIELD;
    *count = 0;
    SAFE_POST(post);
    return READ(get_post_revisions, post, count);
}

bof_error_t
bof_bbs_get_post_revision_file(const bof_post_ref_t *post, int rev,
                               char *path, size_t sz)
{
    if (!post || !post->bbs_dir || !post->bbs_header ||
        !post->bbs_header->filename[0] || rev <= 0 || !path || !sz)
        return BOF_ERR_INVALID_BODY_FIELD;
    SAFE_POST(post);
    return READ(get_post_revision_file, post, rev, path, sz);
}

bof_error_t
bof_bbs_list_post_revisions(const bof_bbs_list_post_revisions_t *req,
                            bof_bbs_list_post_revisions_response_t *out)
{
    if (!req || !req->post.bbs_dir || !req->post.bbs_header ||
        !req->post.bbs_header->filename[0] || req->start < 0 ||
        req->limit <= 0 || !out || !out->revisions)
        return BOF_ERR_INVALID_BODY_FIELD;
    out->count = out->bbs_total = 0;
    SAFE_POST(&req->post);
    return READ(list_post_revisions, req, out);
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

// For an actor with a person: an admin (sysop) or board admin, or (where
// group_roles allows) a group operator or lead of the community.
static bof_error_t
check_admin(const bof_actor_t *actor, const char *community, int group_roles)
{
    const bof_person_t *p = person_of(actor);
    bof_community_t c;

    if (!p || p->admin || (p->bbs_perms & (PERM_SYSOP | PERM_BOARDS)))
        return BOF_OK;
    if (group_roles && community &&
        bof_get_community(community, &c) == BOF_OK &&
        (bof_bbs_group_roles(p, &c) & group_roles))
        return BOF_OK;
    return BOF_ERR_NOT_AN_ADMIN;
}

#define CHECK_ADMIN(actor, community, group_roles) do {                     \
    bof_error_t ca_ = check_admin((actor), (community), (group_roles));     \
    if (ca_ != BOF_OK)                                                      \
        return ca_;                                                         \
} while (0)

// Whether h may be written into slot bid: a board (or link) of a valid
// name, or an empty slot (no name; mbbsd leaves a note in it).
static int
valid_header(int bid, const boardheader_t *h)
{
    if (bid < 1 || bid > MAX_BOARD || !h)
        return 0;
    return !h->brdname[0] || is_valid_brdname(h->brdname);
}

// Whether name would share the community name of a board other than bid.
static int
community_name_taken(const char *name, int bid)
{
    int other;

    if (!SHM || !bcache || !name[0])
        return 0;
    other = getbnum_by_community_name(name);
    return other && other != bid;
}

bof_error_t
bof_edit_community(const bof_actor_t *actor, const bof_edit_community_t *req)
{
    const bof_person_t *p = person_of(actor);
    bof_community_t c;

    if (!req || !req->bbs_header)
        return BOF_ERR_INVALID_BODY_FIELD;
    int found = bof_bbs_get_community_at(req->bbs_board_id, &c) == BOF_OK;
    // A board keeps the name it has, even one the rules of names no longer
    // allow (older boards may have only 2 letters); a new name must be valid.
    if (!valid_header(req->bbs_board_id, req->bbs_header) &&
        !(found && req->bbs_board_id >= 1 && req->bbs_board_id <= MAX_BOARD &&
          strcmp(c.name, req->bbs_header->brdname) == 0))
        return BOF_ERR_INVALID_BODY_FIELD;
    // Only a new name is checked: older boards may already clash.
    if (!(found && strcmp(c.name, req->bbs_header->brdname) == 0) &&
        community_name_taken(req->bbs_header->brdname, req->bbs_board_id))
        return BOF_ERR_COMMUNITY_ALREADY_EXISTS;
    // Its moderators change the settings of a board, and the operators of
    // its groups the rest of it, as admins do.
    if (p) {
        if (!(found && bof_bbs_may_moderate(p, &c)))
            CHECK_ADMIN(actor, found ? c.name : NULL, BOF_BBS_GROUP_OP);
    }
    return CALL(edit_community, actor, req);
}

bof_error_t
bof_create_community(const bof_actor_t *actor,
                     const bof_create_community_t *req,
                     bof_create_community_response_t *out)
{
    bof_create_community_response_t local = { 0 };

    if (!req ||
        (req->bbs_board_id &&
         !valid_header(req->bbs_board_id, req->bbs_header)) ||
        !req->bbs_header || !is_valid_brdname(req->bbs_header->brdname))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (community_name_taken(req->bbs_header->brdname, req->bbs_board_id))
        return BOF_ERR_COMMUNITY_ALREADY_EXISTS;
    CHECK_ADMIN(actor, NULL, 0);
    if (out)
        memset(out, 0, sizeof(*out));
    return WRITE(create_community, out ? out : &local, actor, req);
}

// Whether moderator entry u is the account of req.
static int
moderator_is(const user_t *u, const bof_bbs_remove_moderator_t *req)
{
    return user_person(u) == req->bbs_person;
}

bof_error_t
bof_bbs_remove_moderator(const bof_actor_t *actor,
                         const bof_bbs_remove_moderator_t *req, int *count)
{
    int changed = 0;

    if (!req || !req->bbs_person)
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK_ADMIN(actor, NULL, 0);
    for (int bid = 1; SHM && bid <= num_boards(); bid++) {
        boardheader_t bh;
        bof_edit_community_t ed = { .bbs_board_id = bid, .bbs_header = &bh };
        int m, kept = 0, found = 0;

        if (get_boardheader(&bh, bid) <= 0)
            continue;
        for (m = 0; m < MAX_BMs && !found; m++)
            found = moderator_is(&bh.moderators[m], req);
        if (!found)
            continue;
        for (m = 0; m < MAX_BMs; m++) {
            if (bh.moderators[m].unum == 0 ||
                moderator_is(&bh.moderators[m], req))
                continue;
            if (kept != m)
                bh.moderators[kept] = bh.moderators[m];
            kept++;
        }
        for (; kept < MAX_BMs; kept++)
            memset(&bh.moderators[kept], 0, sizeof(bh.moderators[kept]));
        log_filef("log/removebm.log", "[%s] %s\n",
                  req->name ? req->name : "?", bh.brdname);
        if (CALL(edit_community, actor, &ed) == BOF_OK)
            changed++;
    }
    if (count)
        *count = changed;
    return BOF_OK;
}

// --------------------------------------------------------------------------
// What the services keep of an account (bof_bbs_purge_person() and friends)

bof_error_t
bof_person_fail(const char *what, const char *userid, const char *why)
{
    file_appendf(FN_USIES, "%s %s %-12s %s\n", Cdate(time(NULL)), what, userid,
                 why ? why : "");
    return BOF_ERR_COULDNT_UPDATE_USER;
}

static void
person_root(char *root, size_t sz, const char *userid)
{
    snprintf(root, sz, "user:%s", userid);
}

// The mail folder of userid to home/man (home relative to BBSHOME), then
// out of gem.svc.
static bof_error_t
archive_mail_folder(const char *userid, const char *home)
{
    char root[GEM_ROOT_SIZE], dir[PATHLEN];

    person_root(root, sizeof(root), userid);
    if (gem_stat(root, NULL) != 0) {
        if (gem_last_error_is(GEM_ERR_NO_ROOT))
            return BOF_OK;
    } else {
        // A man/ left from before gem.svc: EXPORT wants an empty dir.
        snprintf(dir, sizeof(dir), "%s/man", home);
        if (dashd(dir)) {
            AUTO_STR(old, "%s.old", dir);
            RmTree(old);
            Rename(dir, old);
        }
        snprintf(dir, sizeof(dir), BBSHOME "/%s/man", home);
        if (gem_root_export(root, dir) == 0 && gem_root_delete(root) == 0)
            return BOF_OK;
    }
    return bof_person_fail("GEM_ARCHIVE_FAIL", userid, gem_last_error());
}

bof_error_t
bof_bbs_purge_person(const bof_actor_t *actor,
                     const bof_bbs_purge_person_t *req)
{
    bof_error_t err = BOF_OK;
    char home[PATHLEN];

    if (!req || !req->name || !is_validuserid(req->name) ||
        (req->bbs_home && !*req->bbs_home))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK_ADMIN(actor, NULL, 0);

    if (req->bbs_person) {
        bof_bbs_remove_moderator_t rm = {
            .bbs_person = req->bbs_person, .name = req->name,
        };
        bof_bbs_remove_moderator(actor, &rm, NULL);
    }
    if (req->bbs_home)
        strlcpy(home, req->bbs_home, sizeof(home));
    else
        purged_path(home, sizeof(home), DIR_PURGED_HOME, req->name);
    if (archive_mail_folder(req->name, home) != BOF_OK)
        err = BOF_ERR_COULDNT_UPDATE_USER;
    // The mails go with the home (the backend writes them out there).
    void *mctx;
    const bof_mailbox_ops_t *mb = bof_mailbox_get(&mctx);
    if (mb->purge_mailbox) {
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
    CHECK_ADMIN(actor, NULL, 0);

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
    char man[PATHLEN], root[GEM_ROOT_SIZE];

    if (!name || !is_validuserid(name))
        return BOF_ERR_INVALID_BODY_FIELD;
    CHECK_ADMIN(actor, NULL, 0);

    // The mail folder purge wrote into the home goes back to gem.svc.
    sethomeman(man, name);
    if (dashd(man)) {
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
    CHECK_ADMIN(actor, req->community, BOF_BBS_GROUP_LEAD);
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
                             SHM && bcache ? getbnum(req->community) : 0))
        return BOF_ERR_COMMUNITY_ALREADY_EXISTS;
    CHECK_ADMIN(actor, req->community, BOF_BBS_GROUP_OP);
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
    CHECK_ADMIN(actor, req->to, 0);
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
    CHECK_ADMIN(actor, req->community, 0);
    if (out)
        memset(out, 0, sizeof(*out));
    return WRITE(rebuild_community, out ? out : &local, actor, req);
}

static bof_error_t
check_group_lead(const bof_actor_t *actor, int group_bid)
{
    const bof_person_t *p = person_of(actor);

    if (!p || p->admin || (p->bbs_perms & (PERM_SYSOP | PERM_BOARDS)))
        return BOF_OK;
    if (bof_bbs_group_roles_at(p, group_bid) & BOF_BBS_GROUP_LEAD)
        return BOF_OK;
    return BOF_ERR_NOT_AN_ADMIN;
}

bof_error_t
bof_bbs_create_community_link(const bof_actor_t *actor,
                              const bof_bbs_community_link_t *req)
{
    if (!req || req->bbs_group_id < 1 || req->bbs_group_id > MAX_BOARD ||
        req->bbs_target_id < 1 || req->bbs_target_id > MAX_BOARD ||
        req->bbs_group_id == req->bbs_target_id)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (SHM && bcache) {
        const boardheader_t *gh = getbcache(req->bbs_group_id);
        const boardheader_t *th = getbcache(req->bbs_target_id);
        if (req->bbs_group_id != 1 && !GROUP_LISTS_BOARDS(gh))
            return BOF_ERR_COULDNT_FIND_COMMUNITY;
        if (!th->brdname[0])
            return BOF_ERR_COULDNT_FIND_COMMUNITY;
        if ((th->brdattr & BRD_GROUPBOARD) || th->gid == req->bbs_group_id)
            return BOF_ERR_INVALID_BODY_FIELD;
    }
    bof_error_t err = check_group_lead(actor, req->bbs_group_id);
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
    bof_error_t err = check_group_lead(actor, req->bbs_group_id);
    if (err != BOF_OK)
        return err;
    return CALL(delete_community_link, actor, req);
}

bof_error_t
bof_bbs_remove_community_links(const bof_actor_t *actor, int bbs_board_id,
                               int *count)
{
    const bof_person_t *p = person_of(actor);
    bof_community_t c;

    if (bbs_board_id < 1 || bbs_board_id > MAX_BOARD)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (p && !p->admin && !(p->bbs_perms & (PERM_SYSOP | PERM_BOARDS))) {
        if (bof_bbs_get_community_at(bbs_board_id, &c) != BOF_OK ||
            !(bof_bbs_group_roles(p, &c) & BOF_BBS_GROUP_LEAD))
            return BOF_ERR_NOT_AN_ADMIN;
    }
    if (count)
        *count = 0;
    return CALL(remove_community_links, actor, bbs_board_id, count);
}
