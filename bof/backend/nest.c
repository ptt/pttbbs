/*
 * nest.c - bof (Birds Of Feather): the storage backend of nest.svc.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * It is not the default backend: a site with nest.svc running chooses it
 * (CONFIG_NEST, or BOF_DEFAULT_COMMUNITY in pttbbs.conf).
 *
 * nest.svc keeps the posts, comments and votes (a database); the files of
 * the board (.DIR, the articles) are a cache of it, compatible with the
 * files backend, so that reading needs no IPC. Each write goes to nest.svc
 * first (its error is the result), then to the cache: nest.svc writes the
 * article into the board itself on each change, and the records (.DIR) are
 * updated with the files backend (or the article rendered again with
 * BBS_RENDER_POST where it matters). nest.svc also keeps the reports and the
 * modlog (moderation.db): the audit record of a board is its cache, and
 * the public modlog the file that moderators edit.
 *
 * A command is a message of svcmsg.h (bof/service/nest/README.md). Posts are
 * named by board and file name, as nest.svc keys them; persons by name and by
 * their person ID as nest.svc keeps it (nest_person()). Text is UTF-8.
 */

#include "../bof_int.h"
#include "bof_storage.h"
#include "svcmsg.h"
#include <inttypes.h>

// The files of the boards (the cache), of the site.
#define FILES (bof_site.files)

// Where nest.svc listens; tests point it elsewhere (bof_nest_set_socket()).
static const char *nest_sock = GET_SVC_SOCKET(nest);

void
bof_nest_set_socket(const char *path)
{
    nest_sock = path ? path : GET_SVC_SOCKET(nest);
}
#define NEST_TIMEOUT_MS  (3000)

// Whether nest.svc refused a write as its community is locked, since
// nest_take_community_locked() last asked.
static int community_locked;

// --------------------------------------------------------------------------
// IPC

// Why the last command failed, read right after it: the name of the error
// ("" if nest.svc did not reply) and its message.
static const char *svc_error = svc_nothing, *svc_message = svc_nothing;

// The text of a field, "" if it is not there.
static const char *
text_of(const svcmsg_t *m, const char *key)
{
    const char *v = svcmsg_get(m, key, NULL);
    return v ? v : "";
}

// Sends a command with the fields of m (freed), waiting up to timeout_ms. The
// reply goes to reply (to free; NULL: dropped). Returns 0, or -1 with why in
// svc_error and svc_message, or -2 if nest.svc cannot be reached.
static int
ask_for(const char *cmd, svcmsg_t *m, svcmsg_t *reply, int timeout_ms)
{
    char head[16];
    svcmsg_t r;
    int ret = svcmsg_call(nest_sock, cmd, m, head, sizeof(head), &r,
                          timeout_ms);

    svc_keep(&svc_error, "");
    svc_keep(&svc_message, "");
    if (ret < 0)
        return ret;
    if (strcmp(head, "OK") != 0) {
        svc_keep(&svc_error, text_of(&r, "error"));
        svc_keep(&svc_message, text_of(&r, "message"));
        svcmsg_free(&r);
        if (strcmp(svc_error, "bbs_community_locked") == 0)
            community_locked = 1;
        return -1;
    }
    if (reply)
        *reply = r;
    else
        svcmsg_free(&r);
    return 0;
}

static int
ask(const char *cmd, svcmsg_t *m, svcmsg_t *reply)
{
    return ask_for(cmd, m, reply, NEST_TIMEOUT_MS);
}

// The next item of a list, each of which begins with the field first: its
// fields into *item (part of r, not to free). 0 if none is left.
static int
next_item(const svcmsg_t *r, const char *first, size_t *pos, svcmsg_t *item)
{
    const char *key = "";
    size_t start = *pos, at;

    while (svcmsg_next(r, pos, &key, NULL) && strcmp(key, first) != 0)
        start = *pos;
    if (start >= r->len)
        return 0;
    for (at = *pos; svcmsg_next(r, &at, &key, NULL) && strcmp(key, first) != 0;)
        *pos = at;
    *item = (svcmsg_t){ .buf = r->buf + start, .len = *pos - start };
    return 1;
}

static int
count_items(const svcmsg_t *r, const char *first)
{
    svcmsg_t item;
    size_t pos = 0;
    int n = 0;

    while (next_item(r, first, &pos, &item))
        n++;
    return n;
}

static void
get_text(const svcmsg_t *m, const char *key, char *out, size_t sz)
{
    strlcpy(out, text_of(m, key), sz);
}

static uint64_t
get_u64(const svcmsg_t *m, const char *key)
{
    return strtoull(text_of(m, key), NULL, 10);
}

static void
add_u64(svcmsg_t *m, const char *key, uint64_t v)
{
    char s[32];
    svcmsg_add(m, key, s, snprintf(s, sizeof(s), "%" PRIu64, v));
}

// Adds a text (UTF-8) for nest.svc, or nothing if it is NULL.
static void
add_text(svcmsg_t *m, const char *key, const char *s)
{
    if (s)
        svcmsg_add_str(m, key, s);
}

// Adds a comment as typed (or the line for the file), without the line break.
static void
add_comment(svcmsg_t *m, const char *text)
{
    char buf[BOF_LINE_SIZE * 4];
    size_t n;

    strlcpy(buf, text ? text : "", sizeof(buf));
    n = strlen(buf);
    while (n > 0 && (buf[n - 1] == '\n' || buf[n - 1] == '\r'))
        buf[--n] = '\0';
    add_text(m, "content", buf);
}

// Adds the first line of a reason.
static void
add_reason(svcmsg_t *m, const char *reason)
{
    char buf[1024];

    strlcpy(buf, reason ? reason : "", sizeof(buf));
    buf[strcspn(buf, "\r\n")] = '\0';
    add_text(m, "reason", buf);
}

// Adds a text as the files have it (NULL: m will not be sent).
static void
add_stored(svcmsg_t *m, const char *key, const char *text, size_t len)
{
    char *out = text ? malloc(len * 4 + 1) : NULL;

    if (!out) {
        m->failed = 1;
        return;
    }
    STORAGE_TO_SERVICE_N(text, len, out, len * 4 + 1);
    svcmsg_add_str(m, key, out);
    free(out);
}

// Adds the text at path; m will not be sent if it cannot be read.
static void
add_file(svcmsg_t *m, const char *key, const char *path)
{
    size_t len = 0;
    char *text = FILES->read_text(path, 0, &len);

    add_stored(m, key, text, len);
    free(text);
}

static const char *
who(const bof_actor_t *actor)
{
    return actor && actor->name && *actor->name ? actor->name : "system";
}

// A person as nest.svc keeps it (model.PersonOf): the top bit tells a
// person ID from the user_t of records written before.
#define NEST_PERSON_TAG (1ull << 63)

static uint64_t
nest_person(uint64_t bbs_local_user)
{
    bof_person_id_t id = bof_bbs_person_id(bbs_local_user);
    return id > 0 ? NEST_PERSON_TAG | (uint32_t)id : 0;
}

// The account of a person nest.svc gives; an old form it could not tell
// (nest.svc gives person IDs for the rest) is nobody.
static uint64_t
nest_local_user(uint64_t v)
{
    if (v & NEST_PERSON_TAG)
        return bof_bbs_local_person((int)(uint32_t)v, 0);
    return 0;
}

static uint64_t
uid(const bof_actor_t *actor)
{
    return actor ? nest_person(actor->bbs_local_user) : 0;
}

// Adds who does it: as "person", or "creator" of what is made.
static void
add_actor(svcmsg_t *m, const char *as, const bof_actor_t *actor)
{
    char key[32];

    snprintf(key, sizeof(key), "%s_name", as);
    add_text(m, key, who(actor));
    snprintf(key, sizeof(key), "%s_id", as);
    add_u64(m, key, uid(actor));
}

// Where actor is, if it is known.
static void
add_ip(svcmsg_t *m, const bof_actor_t *actor)
{
    if (actor && actor->from && *actor->from)
        add_text(m, "bbs_ip", actor->from);
}

// A request about a community (NULL: none).
static svcmsg_t
of_community(const char *community)
{
    svcmsg_t m = { 0 };
    add_text(&m, "community_name", community);
    return m;
}

static svcmsg_t
of_file(const char *community, const char *filename)
{
    svcmsg_t m = of_community(community);
    svcmsg_add_str(&m, "bbs_post_file", filename);
    return m;
}

static svcmsg_t
of_post(const bof_post_ref_t *post)
{
    return of_file(post->community, post->bbs_header->bbs_post_file);
}

static svcmsg_t
of_comment(const bof_post_ref_t *post, int floor)
{
    svcmsg_t m = of_post(post);
    svcmsg_add_int(&m, "bbs_floor", floor);
    return m;
}

// The file of a post in its board.
static void
post_path(char *path, const bof_post_ref_t *post)
{
    FILES->post_path(path, post->bbs_dir, post->bbs_header->bbs_post_file);
}

static int
valid(const bof_post_ref_t *post)
{
    return post->community && post->bbs_dir && post->bbs_header &&
        post->bbs_header->bbs_post_file[0];
}

// Has nest.svc render the article (the cache) of a post into its file.
static int
render(const char *community, const char *filename, const char *path)
{
    svcmsg_t m = of_file(community, filename);
    svcmsg_add_str(&m, "path", path);
    return ask("BBS_RENDER_POST", &m, NULL) == 0;
}

static int
render_post(const bof_post_ref_t *post)
{
    char path[PATHLEN];

    post_path(path, post);
    return render(post->community, post->bbs_header->bbs_post_file, path);
}

// Gets the body of a post (without comments) into path (NULL: nowhere);
// *modified gets its time in nest.svc (the version of the content), *format
// (if not NULL) its format.
static int
fetch_body(const bof_post_ref_t *post, const char *path, int64_t *modified,
           bof_body_format_t *format)
{
    svcmsg_t r, m = of_post(post);

    if (path)
        svcmsg_add_str(&m, "path", path);
    if (ask("BBS_FETCH_POST", &m, &r) < 0)
        return 0;
    *modified = svcmsg_get_int(&r, "updated_at", 0);
    if (format)
        *format = strcmp(text_of(&r, "bbs_body_format"), "markdown") == 0 ?
            BOF_BODY_FORMAT_MARKDOWN : BOF_BODY_FORMAT_BBS;
    svcmsg_free(&r);
    return 1;
}

// The body of a post as the files have it, to free(), and its version.
static bof_error_t
read_body(const bof_post_ref_t *post, char **text, size_t *len,
          int64_t *modified)
{
    char path[PATHLEN];
    int fetched;

    FILES->work_path(path, post->bbs_dir);
    fetched = fetch_body(post, path, modified, NULL);
    *text = fetched ? FILES->read_text(path, 0, len) : NULL;
    FILES->drop_text(path);
    return *text ? BOF_OK :
        fetched ? BOF_ERR_UNKNOWN : BOF_ERR_COULDNT_FIND_POST;
}

// Appends utf8 to such a text; 0 if there is no room, which leaves it.
static int
append_stored(char **text, size_t *len, const char *utf8)
{
    size_t sz = strlen(utf8) + 1;
    char *more = realloc(*text, *len + sz);

    if (!more)
        return 0;
    UTF8_TO_STORAGE(utf8, more + *len, sz);
    *text = more;
    *len += strlen(more + *len);
    return 1;
}

// For a write to a post that may be archived, which nest.svc refuses else.
static void
allow_archived(svcmsg_t *m, int allow)
{
    if (allow)
        svcmsg_add_int(m, "bbs_allow_archived", 1);
}

// An edit of a post by actor: its title, and only that unless a body is
// added.
static svcmsg_t
edit_of(const bof_actor_t *actor, const bof_post_ref_t *post,
        const char *title)
{
    svcmsg_t m = of_post(post);
    add_actor(&m, "person", actor);
    add_text(&m, "name", title);
    return m;
}

// Sends text (of read_body()) as the new body of a post, if it is still at
// the version modified; 1 if OK.
static int
send_body(const bof_actor_t *actor, const bof_post_ref_t *post,
          const char *text, size_t len, int64_t modified)
{
    svcmsg_t m = edit_of(actor, post, post->bbs_header->name);

    svcmsg_add_int(&m, "bbs_expected_updated_at", modified);
    add_stored(&m, "body", text, len);
    allow_archived(&m, 1);      // for moderators: masks and notes
    return ask("EDIT_POST", &m, NULL) == 0;
}

// Sends the filemode and money of a record; 1 if OK.
static int
set_meta(const char *community, const bof_post_t *fh)
{
    svcmsg_t m = of_file(community, fh->bbs_post_file);

    svcmsg_add_int(&m, "bbs_modes", fh->bbs_modes);
    svcmsg_add_int(&m, "bbs_money",
                   (fh->bbs_modes & BOF_POST_FLAG_BBS_PETITION) ? 0 : fh->bbs_money);
    return ask("BBS_SET_POST_META", &m, NULL) == 0;
}

// The record of a post as the cache has it now (at its index, if it is
// still there), or else as given.
static bof_post_t
current_record(const bof_post_ref_t *post)
{
    bof_post_t fh = *post->bbs_header;

    if (post->bbs_index > 0 && post->bbs_dir) {
        bof_post_t cur;
        if (FILES->read_record(post->bbs_dir, post->bbs_index, &cur) > 0 &&
            strcmp(cur.bbs_post_file, fh.bbs_post_file) == 0)
            fh = cur;
    }
    return fh;
}

// Logs a failure to update the cache: nest.svc has the change, and
// sync-dir makes the files again.
static void
cache_failed(const char *op, const char *community, const char *file,
             bof_error_t err)
{
    time4_t now = time4(NULL);
    file_appendf(BOF_STORAGE_LOG, "%s nest cache %s %s/%s: %s\n",
                 Cdatelite4(&now), op, community, file, bof_error_name(err));
}

// --------------------------------------------------------------------------
// Records in the cache

struct record_update {
    int64_t modified;       // 0: unchanged
    int upvote_delta, downvote_delta;
    int comments_delta;
};

static void
apply_update(bof_post_t *fh, const void *ctx)
{
    const struct record_update *u = ctx;

    if (u->modified)
        fh->updated_at = u->modified;
    // nest.svc keeps the whole counts; the list, what it has room for.
    fh->upvotes += u->upvote_delta;
    fh->downvotes += u->downvote_delta;
    fh->comments += u->comments_delta;
}

// Marked and pinned posts of the archive are in the list of the board and in
// that of their year: finds the record of post in the one that
// post->bbs_dir is not. 0 if it is not there.
static int
find_other(const bof_post_ref_t *post, char *dir, bof_post_t *rec)
{
    const char *file = post->bbs_header->bbs_post_file;

    if (post->bbs_index <= 0)
        return 0;
    if (FILES->is_archive(post->bbs_dir))
        FILES->list_path(dir, post->community);
    else if (!FILES->archive_path(dir, post->community, file))
        return 0;
    return FILES->find_record(dir, file, rec);
}

// Makes the other record of a post as the one at post, which has changed.
static void
mirror_record(const bof_post_ref_t *post)
{
    char dir[PATHLEN];
    bof_post_t cur, other;
    int i;

    if (post->bbs_index > 0 &&
        FILES->read_record(post->bbs_dir, post->bbs_index, &cur) > 0 &&
        strcmp(cur.bbs_post_file, post->bbs_header->bbs_post_file) == 0 &&
        ((cur.bbs_modes | post->bbs_header->bbs_modes) &
         (BOF_POST_FLAG_BBS_MARKED | BOF_POST_FLAG_FEATURED)) &&
        (i = find_other(post, dir, &other)) > 0)
        FILES->replace_record(dir, &other, &cur, i);
}

static int
update_record(const bof_post_ref_t *post, int64_t modified, int upvote_delta,
              int downvote_delta, int comments_delta, bof_post_t *out)
{
    struct record_update u = { modified, upvote_delta, downvote_delta,
                               comments_delta };

    if (post->bbs_index <= 0) {
        if (out)
            *out = *post->bbs_header;
        return 0;
    }
    if (FILES->update_record(post->bbs_dir, post->bbs_index,
                             post->bbs_header->bbs_post_file, apply_update,
                             &u, out) != 0)
        return -1;
    mirror_record(post);
    return 0;
}

// --------------------------------------------------------------------------
// Posts

static bof_error_t
nest_create_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
               const bof_create_post_t *req, bof_post_response_t *out)
{
    bof_post_t named;
    const bof_post_t *fh = &named;
    bof_create_post_t cache;
    char path[PATHLEN], *text = NULL;
    const char *author, *sig_from = req->bbs_from;
    uint64_t author_uid;
    int money, made = 0;
    int markdown = req->bbs_body_format == BOF_BODY_FORMAT_MARKDOWN;

    if (!req->community || !req->bbs_dir || !req->bbs_header ||
        (req->bbs_content_path && req->body) ||
        (markdown && !req->body && !req->bbs_content_path))
        return BOF_ERR_INVALID_BODY_FIELD;
    // Aggregate boards that only list the posts of others (live ALLPOST)
    // have no posts of their own in nest.svc.
    if (bof_bbs_is_aggregate(req->community))
        return FILES->community->create_post(NULL, actor, req, out);

    // Named here if not yet: nest.svc keys posts by board and file name.
    named = *req->bbs_header;
    if (!named.bbs_post_file[0]) {
        if (FILES->name_post(req->community, &named) != BOF_OK)
            return BOF_ERR_COULDNT_CREATE_POST;
        made = 1;
    }
    FILES->post_path(path, req->bbs_dir, fh->bbs_post_file);
    const char *raw_title = (req->name && req->name[0]) ? req->name : fh->name;
    // The body alone (a Lemmy client): nest.svc shows the header and the site
    // signature around it. It may make no comment lines (COMMENT_LINE_MARK).
    if (req->body && !markdown) {
        if (!(text = malloc(strlen(req->body) + 2))) {
            if (made)
                FILES->drop_post(req->bbs_dir, fh->bbs_post_file);
            return BOF_ERR_COULDNT_CREATE_POST;
        }
        char *p = text;
        for (const char *s = req->body; *s; s++)
            if (*s != COMMENT_LINE_MARK)
                *p++ = *s;
        if (p > text && p[-1] != '\n')
            *p++ = '\n';
        *p = '\0';
    }
    // The shown name may be a nickname (anonymous posts), but the account
    // is always who posted it; system posts have none.
    bof_community_t c;
    int found = bof_site_get_community(
        bof_site_find_community(req->community), &c, 1);
    int filemode = fh->bbs_modes;
    author = fh->creator_name[0] ? fh->creator_name : who(actor);
    if (found && (c.bbs_attr & BRD_ANONYMOUS) &&
        (c.bbs_attr & BRD_DEFAULTANONYMOUS) && actor && actor->name &&
        strcasecmp(author, actor->name) == 0) {
        author = "Anonymous.";
    }
    author_uid = (actor && actor->name && strcasecmp(author, actor->name) == 0) ?
        uid(actor) : 0;
    money = (!author_uid || (filemode & BOF_POST_FLAG_BBS_PETITION)) ?
        0 : fh->bbs_money;
    // For the site signature, which nest.svc makes when it shows the post.
    if ((markdown || text) && !sig_from && actor)
        sig_from = actor->from;
    svcmsg_t m = of_file(req->community, fh->bbs_post_file);
    add_text(&m, "creator_name", author);
    add_u64(&m, "creator_id", author_uid);
    svcmsg_add_int(&m, "bbs_modes", filemode);
    svcmsg_add_int(&m, "bbs_money", money);
    svcmsg_add_int(&m, "published_at", time(NULL));
    add_text(&m, "bbs_from", sig_from);
    add_text(&m, "bbs_url", req->bbs_url);
    svcmsg_add_str(&m, "bbs_body_format", markdown ? "markdown" : "bbs");
    if (found && actor && actor->bbs_person &&
        actor->bbs_person->bbs_numlogindays < 14 && bof_bbs_is_open(&c))
        svcmsg_add_int(&m, "bbs_new_id", 1);
    add_text(&m, "name", raw_title);
    // Markdown goes as it is: nest.svc renders it into the file.
    if (req->body)
        add_text(&m, "bbs_nickname", req->bbs_nickname);
    if (markdown && req->body) {
        add_text(&m, "body", req->body);
    } else if (text) {
        add_text(&m, "body", text);
        svcmsg_add_int(&m, "bbs_render_headers", 1);
    } else {
        add_file(&m, "body", req->bbs_content_path ?
                 req->bbs_content_path : path);
    }
    free(text);
    if (ask("CREATE_POST", &m, NULL) < 0) {
        if (made)
            FILES->drop_post(req->bbs_dir, fh->bbs_post_file);
        return BOF_ERR_COULDNT_CREATE_POST;
    }

    // nest.svc keeps it with the original of the source.
    if (req->bbs_crosspost_community && req->bbs_crosspost_file) {
        m = of_file(req->bbs_crosspost_community, req->bbs_crosspost_file);
        add_text(&m, "to_community_name", req->community);
        svcmsg_add_str(&m, "to_bbs_post_file", fh->bbs_post_file);
        add_actor(&m, "creator", actor);
        svcmsg_add_int(&m, "published_at", time(NULL));
        svcmsg_add_int(&m, "bbs_exempt", req->bbs_crosspost_exempt ? 1 : 0);
        ask("BBS_CREATE_CROSSPOST", &m, NULL);
    }

    // The record in the cache. nest.svc writes the article into the board
    // itself; the content is copied there only if it has not.
    cache = *req;
    cache.bbs_header = &named;
    cache.body = NULL;
    cache.bbs_body_format = BOF_BODY_FORMAT_BBS;
    cache.bbs_content_path = markdown ? NULL : req->bbs_content_path;
    int64_t size = 0;
    FILES->stat_post(req->bbs_dir, fh->bbs_post_file, &size, NULL);
    if (markdown && size <= 0) {
        render(req->community, fh->bbs_post_file, path);
        FILES->stat_post(req->bbs_dir, fh->bbs_post_file, &size, NULL);
    }
    if (size > 0)
        cache.bbs_content_path = NULL;
    else if (!markdown)
        cache.body = req->body;
    bof_error_t err = FILES->community->create_post(NULL, actor, &cache, out);
    if (err != BOF_OK) {
        // The post is in nest.svc (the result), not yet in the cache: the
        // caller still gets its record, as nest.svc has it.
        cache_failed("create_post", req->community, fh->bbs_post_file, err);
        if (out && out->bbs_header)
            *out->bbs_header = named;
    }
    return BOF_OK;
}

static bof_error_t
nest_create_post_like(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                    const bof_create_post_like_t *req,
                    bof_post_like_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    int up, down;

    if (!valid(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    svcmsg_t r, m = of_post(post);
    add_actor(&m, "creator", actor);
    svcmsg_add_int(&m, "score", req->score);
    svcmsg_add_int(&m, "published_at", time(NULL));
    add_ip(&m, actor);
    if (ask("CREATE_POST_LIKE", &m, &r) < 0)
        return strcmp(svc_error, "locked") == 0 ? BOF_ERR_LOCKED :
            BOF_ERR_COULDNT_UPDATE_POST;
    up = (int)svcmsg_get_int(&r, "bbs_upvotes_change", 0);
    down = (int)svcmsg_get_int(&r, "bbs_downvotes_change", 0);
    svcmsg_free(&r);
    out->bbs_upvote_delta = up;
    out->bbs_downvote_delta = down;
    if (update_record(post, 0, up, down, 0, out->bbs_header) != 0)
        cache_failed("create_post_like", post->community,
                     post->bbs_header->bbs_post_file, BOF_ERR_COULDNT_UPDATE_POST);
    return BOF_OK;
}

static bof_error_t
nest_list_post_likes(void *ctx GCC_UNUSED, const bof_list_post_likes_t *req,
                   bof_list_post_likes_response_t *out)
{
    int first = (req->page > 0 ? req->page - 1 : 0) * req->limit, n = 0;
    svcmsg_t r, m, item;
    size_t pos = 0;

    if (!valid(&req->post))
        return BOF_ERR_INVALID_BODY_FIELD;
    m = of_post(&req->post);
    if (ask("LIST_POST_LIKES", &m, &r) < 0)
        return BOF_ERR_COULDNT_FIND_POST;
    for (; next_item(&r, "person_name", &pos, &item); n++) {
        if (n < first || out->count >= req->limit)
            continue;
        bof_post_like_t *v = &out->post_likes[out->count++];
        memset(v, 0, sizeof(*v));
        get_text(&item, "person_name", v->creator, sizeof(v->creator));
        v->bbs_local_user = nest_local_user(get_u64(&item, "person_id"));
        v->score = (int)svcmsg_get_int(&item, "score", 0);
        v->published = svcmsg_get_int(&item, "published_at", 0);
        strlcpy(v->bbs_from, text_of(&item, "bbs_ip"), sizeof(v->bbs_from));
    }
    out->bbs_total = n;
    svcmsg_free(&r);
    return BOF_OK;
}

static bof_error_t
nest_list_crossposts(void *ctx GCC_UNUSED, const bof_list_crossposts_t *req,
                     bof_list_crossposts_response_t *out)
{
    int first = (req->page > 0 ? req->page - 1 : 0) * req->limit, n = 0;
    svcmsg_t r, m, item;
    size_t pos = 0;

    if (!valid(&req->post))
        return BOF_ERR_INVALID_BODY_FIELD;
    m = of_post(&req->post);
    if (ask("BBS_GET_CROSSPOSTS", &m, &r) < 0)
        return BOF_ERR_COULDNT_FIND_POST;
    for (; next_item(&r, "community_name", &pos, &item); n++) {
        if (n < first || out->count >= req->limit)
            continue;
        bof_crosspost_t *c = &out->crossposts[out->count++];
        memset(c, 0, sizeof(*c));
        strlcpy(c->community, text_of(&item, "community_name"),
                sizeof(c->community));
        strlcpy(c->bbs_file, text_of(&item, "bbs_post_file"),
                sizeof(c->bbs_file));
        get_text(&item, "creator_name", c->creator, sizeof(c->creator));
        c->published = svcmsg_get_int(&item, "published_at", 0);
    }
    out->bbs_total = n;
    svcmsg_free(&r);
    return BOF_OK;
}

// Sends a command that replies with the record of a post, and takes its key.
static bof_error_t
ask_post_key(const char *cmd, svcmsg_t *m, bof_post_key_t *key)
{
    svcmsg_t r;

    if (ask(cmd, m, &r) < 0)
        return BOF_ERR_COULDNT_FIND_POST;
    strlcpy(key->community, text_of(&r, "community_name"),
            sizeof(key->community));
    strlcpy(key->bbs_post_file, text_of(&r, "bbs_post_file"),
            sizeof(key->bbs_post_file));
    svcmsg_free(&r);
    return key->community[0] && key->bbs_post_file[0] ? BOF_OK :
        BOF_ERR_COULDNT_FIND_POST;
}

static bof_error_t
nest_get_crosspost_parent(void *ctx GCC_UNUSED,
                          const bof_get_crosspost_parent_t *req,
                          bof_post_key_t *out)
{
    if (!valid(&req->post))
        return BOF_ERR_INVALID_BODY_FIELD;
    svcmsg_t m = of_post(&req->post);
    return ask_post_key("BBS_GET_CROSSPOST_PARENT", &m, out);
}

static bof_error_t
nest_check_crosspost(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                     const bof_check_crosspost_t *req,
                     bof_check_crosspost_response_t *out)
{
    static const struct {
        const char *name;
        bof_error_t err;
    } errs[] = {
        { "bbs_already_crossposted", BOF_ERR_BBS_ALREADY_CROSSPOSTED },
        { "bbs_crosspost_back_to_origin",
          BOF_ERR_BBS_CROSSPOST_BACK_TO_ORIGIN },
        { "bbs_crosspost_person_limit", BOF_ERR_BBS_CROSSPOST_PERSON_LIMIT },
        { "bbs_crosspost_post_limit", BOF_ERR_BBS_CROSSPOST_POST_LIMIT },
    };
    const bof_post_ref_t *post = &req->post;

    if (!valid(post) || strpbrk(req->community, " \t\r\n"))
        return BOF_ERR_INVALID_BODY_FIELD;
    svcmsg_t m = of_post(post);
    add_actor(&m, "creator", actor);
    add_text(&m, "to_community_name", req->community);
    svcmsg_add_int(&m, "bbs_exempt", req->bbs_exempt ? 1 : 0);
    if (ask("BBS_CHECK_CROSSPOST", &m, NULL) == 0)
        return BOF_OK;
    for (size_t i = 0; i < ARRAY_SIZE(errs); i++)
        if (strcmp(svc_error, errs[i].name) == 0) {
            // The message is the limit, if it is of one.
            out->bbs_limit = atoi(svc_message);
            return errs[i].err;
        }
    return strncmp(svc_error, "couldnt_find_", 13) == 0 ?
        BOF_ERR_COULDNT_FIND_POST : BOF_ERR_UNKNOWN;
}

static bof_error_t
nest_edit_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
             const bof_edit_post_t *req, bof_post_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    const bof_post_t *fh = post->bbs_header;
    const char *name = req->name && *req->name ? req->name : fh->name;
    char path[PATHLEN];
    int64_t modified = req->bbs_modified;
    bof_post_t updated;
    bof_post_response_t res = { .bbs_header = &updated };
    bof_edit_post_t rec;
    bof_error_t err;

    if (!valid(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (out)
        out->bbs_body_saved = 0;
    // The money goes to nest.svc first (with the filemode): if nest.svc does
    // not take it, nothing is changed.
    if (req->bbs_money) {
        bof_post_t m = current_record(post);
        m.bbs_money = *req->bbs_money;
        if (!set_meta(post->community, &m))
            return BOF_ERR_COULDNT_UPDATE_POST;
    }

    if (req->bbs_body_path || req->body) {
        svcmsg_t r, m = edit_of(actor, post, name);

        svcmsg_add_int(&m, "bbs_expected_updated_at", req->bbs_body_version ?
                       (int64_t)req->bbs_body_version->hash : 0);
        // The edit line, for the site signature.
        add_text(&m, "bbs_edit_mark", req->bbs_edit_mark);
        // Without it, nest.svc keeps the format.
        if (req->bbs_body_format)
            svcmsg_add_str(&m, "bbs_body_format", *req->bbs_body_format ==
                           BOF_BODY_FORMAT_MARKDOWN ? "markdown" : "bbs");
        svcmsg_add_int(&m, "bbs_body_only", req->bbs_body_only ? 1 : 0);
        allow_archived(&m, req->bbs_allow_archived);
        if (req->body)
            add_text(&m, "body", req->body);
        else
            add_file(&m, "body", req->bbs_body_path);
        // Changed since the version (bbs_edit_conflict), or failed: the
        // file of the edit stays, as with the files backend.
        if (ask("EDIT_POST", &m, &r) < 0)
            goto failed;
        int64_t updated_at = svcmsg_get_int(&r, "updated_at", 0);
        svcmsg_free(&r);
        if (req->bbs_body_path)
            FILES->drop_text(req->bbs_body_path);
        if (out)
            out->bbs_body_saved = 1;
        post_path(path, post);
        if (!render(post->community, fh->bbs_post_file, path))
            cache_failed("edit_post", post->community, fh->bbs_post_file,
                         BOF_ERR_UNKNOWN);
        if (!modified && (modified = updated_at) <= 0) {
            modified = 0;
            FILES->stat_post(post->bbs_dir, fh->bbs_post_file, NULL, &modified);
        }
    } else if (req->name && *req->name && strcmp(req->name, fh->name)) {
        svcmsg_t m = edit_of(actor, post, req->name);
        allow_archived(&m, req->bbs_allow_archived);
        if (ask("EDIT_POST", &m, NULL) < 0)
            goto failed;
    }

    if (post->bbs_index <= 0) {
        // It has no record in the list.
        updated = *fh;
        strlcpy(updated.name, name, sizeof(updated.name));
        if (modified)
            updated.updated_at = modified;
        if (out && out->bbs_header)
            *out->bbs_header = updated;
        return BOF_OK;
    }

    // The record in the cache.
    rec = *req;
    rec.bbs_body_path = NULL;
    rec.body = NULL;
    rec.bbs_body_only = 0;
    rec.bbs_body_format = NULL;
    rec.bbs_modified = modified;
    err = FILES->community->edit_post(NULL, actor, &rec, &res);
    if (err != BOF_OK) {
        if (req->bbs_money || (out && out->bbs_body_saved))
            cache_failed("edit_post", post->community, fh->bbs_post_file, err);
        return out && out->bbs_body_saved ? BOF_ERR_COULDNT_UPDATE_POST : err;
    }
    mirror_record(post);
    if (out && out->bbs_header)
        *out->bbs_header = updated;
    return BOF_OK;

failed:
    // nest.svc has taken the money already: so does the cache.
    if (req->bbs_money) {
        memset(&rec, 0, sizeof(rec));
        rec.post = req->post;
        rec.bbs_money = req->bbs_money;
        err = FILES->community->edit_post(NULL, actor, &rec, &res);
        if (err != BOF_OK)
            cache_failed("edit_post", post->community, fh->bbs_post_file, err);
    }
    return strcmp(svc_error, "locked") == 0 ? BOF_ERR_LOCKED :
        BOF_ERR_COULDNT_UPDATE_POST;
}

// What deleting and removing share: nest.svc keeps it as deleted by its
// creator (DELETE_POST, without a reason: reason is NULL) or as removed, with
// a reason (REMOVE_POST), with its content: in its recycle bin
// (nest_list_archived_posts) and history, so nothing goes to the time capsule.
// nest.svc writes a note of that over the article at once, so out (if not
// NULL) gets a copy of the article made first, with the notes of the deletion
// as the files backend archives it: a scratch file of the process (e.g. to
// mail it to its author), valid until the next call. If nest.svc fails, the
// article stays as it was.
static bof_error_t
drop_post(const bof_actor_t *actor, const bof_post_ref_t *post,
          const char *reason, bof_post_result_t *out)
{
    const char *dir = post->bbs_dir;
    char copy[PATHLEN] = "";

    if (out)
        memset(out, 0, sizeof(*out));
    if (!valid(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    const char *file = post->bbs_header->bbs_post_file;
    if (!FILES->stat_post(dir, file, NULL, NULL))
        render_post(post);
    if (out && FILES->copy_post(dir, file, copy) != 0)
        *copy = '\0';
    svcmsg_t m = of_post(post);
    add_actor(&m, "person", actor);
    if (reason)
        add_reason(&m, reason);
    if (ask(reason ? "REMOVE_POST" : "DELETE_POST", &m, NULL) < 0) {
        if (*copy)
            FILES->drop_text(copy);
        return BOF_ERR_COULDNT_UPDATE_POST;
    }
    if (*copy) {
        time4_t now = time4(NULL);

        if (reason && *reason)
            FILES->append_text(copy, "\n%s%s: %s", bof_str_post_mark,
                               bof_str_delete_reason, reason);
        FILES->append_text(copy, "\n%sDeleted by: %s (%s) %s\n",
                           bof_str_post_mark,
                           actor && actor->name ? actor->name : "",
                           actor && actor->from ? actor->from : "",
                           Cdatelite4(&now));
        strlcpy(out->bbs_archived_path, copy, sizeof(out->bbs_archived_path));
    }
    return BOF_OK;
}

// The cache follows a post nest.svc took down: its record goes (or a
// tombstone titled title takes its place, as the files backend leaves one)
// and so does its article (the note nest.svc wrote), archived nowhere.
static bof_error_t
drop_cached(const bof_actor_t *actor, const bof_post_ref_t *post,
            int keep_record, const char *title, bof_post_result_t *out)
{
    const bof_post_t *fh = post->bbs_header;

    if (post->bbs_index <= 0) {
        // It has no record.
        FILES->drop_post(post->bbs_dir, fh->bbs_post_file);
        return BOF_OK;
    }
    char dir[PATHLEN];
    bof_post_t other;
    int i = find_other(post, dir, &other);
    if (i > 0 && FILES->retire_record(dir, i, &other, title,
                                      actor ? actor->name : NULL) != 0)
        cache_failed("retire", post->community, fh->bbs_post_file,
                     BOF_ERR_UNKNOWN);
    if (FILES->is_archive(post->bbs_dir)) {
        if (FILES->retire_record(post->bbs_dir, post->bbs_index, fh, title,
                                 actor ? actor->name : NULL) != 0)
            return BOF_ERR_COULDNT_FIND_POST;
        out->bbs_record_kept = 1;
    } else if (keep_record &&
        FILES->tombstone(post->bbs_dir, post->bbs_index, fh, title,
                            actor ? actor->name : NULL) == 0)
        out->bbs_record_kept = 1;
    else if (FILES->drop_record(post->bbs_dir, fh, post->bbs_index) != 0)
        return BOF_ERR_COULDNT_FIND_POST;
    FILES->drop_post(post->bbs_dir, fh->bbs_post_file);
    return BOF_OK;
}

static bof_error_t
nest_delete_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
               const bof_delete_post_t *req, bof_post_result_t *out)
{
    bof_post_result_t local;
    bof_error_t err;

    if (!req->deleted)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!out)
        out = &local;
    if ((err = drop_post(actor, &req->post, NULL, out)) != BOF_OK)
        return err;
    // nest.svc has taken it down (the result); the cache follows.
    if ((err = drop_cached(actor, &req->post, req->bbs_keep_record,
                           req->bbs_title, out)) != BOF_OK)
        cache_failed("delete_post", req->post.community,
                     req->post.bbs_header->bbs_post_file, err);
    return BOF_OK;
}

static bof_error_t
nest_remove_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
               const bof_remove_post_t *req, bof_post_result_t *out)
{
    const char *title = req->bbs_title;
    bof_post_result_t local;
    bof_error_t err;

    if (!req->removed)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!out)
        out = &local;
    if ((err = drop_post(actor, &req->post,
                         req->reason ? req->reason : "", out)) != BOF_OK)
        return err;
    if ((err = drop_cached(actor, &req->post, req->bbs_keep_record, title,
                           out)) != BOF_OK)
        cache_failed("remove_post", req->post.community,
                     req->post.bbs_header->bbs_post_file, err);
    return BOF_OK;
}

// The posts nest.svc did not take down, which the cache keeps: the
// selection of the caller, without them.
typedef struct {
    int (*selected)(const bof_post_t *fh, int index, void *ctx);
    void (*removed)(const bof_post_t *fh, void *ctx);
    void *ctx;
    char (*failed)[BOF_POST_FILE_MAX];
    int nfailed;
} kept_posts_t;

static int
select_dropped(const bof_post_t *fh, int index, void *vctx)
{
    const kept_posts_t *k = vctx;

    for (int i = 0; i < k->nfailed; i++)
        if (strncmp(fh->bbs_post_file, k->failed[i], BOF_POST_FILE_MAX) == 0)
            return 0;
    return k->selected(fh, index, k->ctx);
}

static void
removed_dropped(const bof_post_t *fh, void *vctx)
{
    const kept_posts_t *k = vctx;

    k->removed(fh, k->ctx);
}

// Notes that nest.svc did not take fh down.
static void
keep_post(kept_posts_t *k, const bof_post_t *fh)
{
    char (*more)[BOF_POST_FILE_MAX] = realloc(k->failed,
                                  (k->nfailed + 1) * sizeof(*k->failed));
    if (!more)
        return;
    k->failed = more;
    strlcpy(k->failed[k->nfailed++], fh->bbs_post_file, BOF_POST_FILE_MAX);
}

static bof_error_t
nest_remove_posts(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                const bof_remove_posts_t *req, int *count)
{
    kept_posts_t k = {
        req->bbs_selected, req->bbs_removed, req->bbs_ctx, NULL, 0,
    };
    bof_post_t fh;
    int fd, index, n;

    *count = 0;
    if (!req->bbs_dir || !req->bbs_selected || !req->community)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((fd = FILES->open_list(req->bbs_dir)) < 0)
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    for (index = 1; FILES->next_record(fd, &fh) == 1; index++) {
        if ((fh.bbs_modes & req->bbs_keep_modes) ||
            !req->bbs_selected(&fh, index, req->bbs_ctx))
            continue;
        bof_post_ref_t post = {
            .community = req->community, .bbs_dir = req->bbs_dir,
            .bbs_index = index, .bbs_header = &fh,
        };
        if (drop_post(actor, &post, req->reason ? req->reason : "",
                      NULL) != BOF_OK) {
            cache_failed("remove_posts", req->community, fh.bbs_post_file,
                         BOF_ERR_COULDNT_UPDATE_POST);
            keep_post(&k, &fh);
        }
    }
    close(fd);
    // Only those nest.svc took down leave the cache, archived nowhere:
    // nest.svc keeps them (its recycle bin).
    n = FILES->prune(req->bbs_dir, req->bbs_keep_modes,
                        req->bbs_keep_record, 0, select_dropped,
                        req->bbs_removed ? removed_dropped : NULL, &k,
                        actor ? actor->name : NULL);
    free(k.failed);
    if (n < 0)
        return BOF_ERR_COULDNT_UPDATE_POST;
    *count = n;
    return BOF_OK;
}

// Expired posts (PurgePost): nest.svc keeps them as removed, as before
// (nest.ctl purges them for good), rather than dropping them at once;
// the cache drops them as the files backend does. They are not archived,
// so what nest.svc writes over the article does not matter. Expiring is
// durable, as it always was: a post nest.svc did not take is logged, and
// dropped from the cache all the same (sync-dir brings it back).
static bof_error_t
nest_purge_posts(void *ctx GCC_UNUSED, const bof_actor_t *actor,
               const bof_purge_posts_t *req, int *count)
{
    bof_post_t fh;
    int fd, index;

    if (!req->bbs_dir || !req->bbs_selected || !req->community)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (bof_bbs_is_aggregate(req->community))
        return FILES->community->purge_posts(NULL, actor, req, count);
    if ((fd = FILES->open_list(req->bbs_dir)) < 0)
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    for (index = 1; FILES->next_record(fd, &fh) == 1; index++) {
        if (!fh.bbs_post_file[0] || fh.creator_name[0] == '-' ||
            !req->bbs_selected(&fh, index, req->bbs_ctx))
            continue;
        svcmsg_t m = of_file(req->community, fh.bbs_post_file);
        add_actor(&m, "person", actor);
        add_reason(&m, req->reason);
        if (ask("REMOVE_POST", &m, NULL) < 0)
            cache_failed("purge_posts", req->community, fh.bbs_post_file,
                         BOF_ERR_COULDNT_UPDATE_POST);
    }
    close(fd);
    return FILES->community->purge_posts(NULL, actor, req, count);
}

// Has nest.svc take a post back.
static int
take_back(const char *community, const char *filename)
{
    svcmsg_t m = of_file(community, filename);
    return ask("BBS_RESTORE_POST", &m, NULL) == 0;
}

// A post taken down before nest.svc kept the recycle bin is in the time
// capsule only (or nest.svc never had it, as it was deleted before the
// switch): the files backend puts the archived article and its record back
// first; then nest.svc takes the post back (importing it from the article if
// it has to), which writes the article again as it has it. If nest.svc does
// not, the cache is put back as it was, so that the two agree: nest.svc's
// result is the result.
static bof_error_t
restore_archived(const bof_actor_t *actor, const bof_bbs_restore_post_t *req,
                 int had, const bof_post_t *before, bof_post_response_t *out)
{
    const bof_post_t *ar = req->bbs_archived;
    bof_post_t rec;
    bof_error_t err;
    int i;

    if ((err = FILES->community->restore_post(NULL, actor, req, out)) != BOF_OK)
        return err;
    if (take_back(req->community, ar->bbs_post_file))
        return BOF_OK;
    // nest.svc keeps it down: so does the cache.
    if ((i = FILES->find_record(req->bbs_dir, ar->bbs_post_file, &rec)) > 0) {
        if (had > 0 ? FILES->replace_record(req->bbs_dir, &rec, before, i) :
            FILES->drop_record(req->bbs_dir, &rec, i))
            cache_failed("restore_post", req->community, ar->bbs_post_file,
                         BOF_ERR_COULDNT_UPDATE_POST);
    }
    FILES->drop_post(req->bbs_dir, ar->bbs_post_file);
    if (out && out->bbs_header)
        memset(out->bbs_header, 0, sizeof(*out->bbs_header));
    return BOF_ERR_COULDNT_UPDATE_POST;
}

// nest.svc keeps what it took down (its recycle bin): it takes the post back
// and writes its article again; then its record (ar, as
// nest_list_archived_posts gave it, with its marks and money) goes back into
// the list, in place of its record if only its file was gone, or else in the
// order of time. A post nest.svc does not have taken down is put back from the
// time capsule (restore_archived()).
static bof_error_t
nest_restore_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                const bof_bbs_restore_post_t *req,
                bof_post_response_t *out)
{
    const bof_post_t *ar = req->bbs_archived;
    const char *dir = req->bbs_dir;
    char path[PATHLEN];
    bof_post_t before, restored;
    bof_error_t err;
    int had, there, aside = 0;

    if (!req->community || !req->bbs_dir || !ar || !ar->bbs_post_file[0] ||
        ar->bbs_post_file[0] == '.' || strchr(ar->bbs_post_file, '/'))
        return BOF_ERR_INVALID_BODY_FIELD;
    const char *file = ar->bbs_post_file;
    had = FILES->find_record(dir, file, &before);
    there = FILES->stat_post(dir, file, NULL, NULL);
    // Its record and its file: not deleted, or restored already.
    if (had > 0 && there)
        return BOF_ERR_COULDNT_UPDATE_POST;
    // A file without its record is a note nest.svc wrote over the article
    // when it took the post down (left by older versions): aside.
    if (there) {
        if (FILES->set_aside(dir, file) != 0)
            return BOF_ERR_COULDNT_UPDATE_POST;
        aside = 1;
    }

    if (!take_back(req->community, file)) {
        // Not in nest.svc's recycle bin: from the time capsule.
        err = restore_archived(actor, req, had, &before, out);
        if (aside)
            FILES->end_aside(dir, file, err != BOF_OK);
        return err;
    }
    if (aside)
        FILES->end_aside(dir, file, 0);

    // nest.svc has it back (the result), and has written its article;
    // the cache follows.
    if (!FILES->stat_post(dir, file, NULL, NULL)) {
        FILES->post_path(path, dir, file);
        render(req->community, file, path);
    }
    memset(&restored, 0, sizeof(restored));
    strlcpy(restored.bbs_post_file, ar->bbs_post_file, sizeof(restored.bbs_post_file));
    strlcpy(restored.creator_name, ar->creator_name, sizeof(restored.creator_name));
    strlcpy(restored.bbs_date, ar->bbs_date, sizeof(restored.bbs_date));
    strlcpy(restored.name, ar->name, sizeof(restored.name));
    restored.bbs_modes = ar->bbs_modes;
    restored.bbs_money = ar->bbs_money;
    if (!FILES->stat_post(dir, file, NULL, &restored.updated_at) ||
        FILES->put_back_record(dir, &restored) != 0)
        cache_failed("restore_post", req->community, ar->bbs_post_file,
                     BOF_ERR_COULDNT_UPDATE_POST);
    if (out && out->bbs_header)
        *out->bbs_header = restored;
    return BOF_OK;
}

// The recycle bin of a board (Discourse's deleted posts, for moderators):
// those the time capsule archived before nest.svc kept them first, then those
// nest.svc keeps taken down, the first taken down first. A board that nest.svc
// does not keep (the aggregate ones) has only the time capsule.
static int
svc_deleted_posts(const char *community, int start, int limit,
                  bof_post_t *posts, int *total)
{
    svcmsg_t r, item, m = of_community(community);
    size_t pos = 0;
    int n = 0;

    *total = 0;
    svcmsg_add_int(&m, "offset", start);
    svcmsg_add_int(&m, "limit", limit);
    if (ask("BBS_GET_DELETED_POSTS", &m, &r) < 0)
        return -1;
    *total = (int)svcmsg_get_int(&r, "total", 0);
    while (n < limit && next_item(&r, "post_id", &pos, &item)) {
        bof_post_t *fh = &posts[n++];
        memset(fh, 0, sizeof(*fh));
        strlcpy(fh->bbs_post_file, text_of(&item, "bbs_post_file"),
                sizeof(fh->bbs_post_file));
        get_text(&item, "creator_name", fh->creator_name,
                 sizeof(fh->creator_name));
        bof_format_post_date(fh->bbs_date, sizeof(fh->bbs_date),
                             svcmsg_get_int(&item, "published_at", 0));
        fh->bbs_modes = (uint16_t)svcmsg_get_int(&item, "bbs_modes", 0);
        fh->bbs_money = (int)svcmsg_get_int(&item, "bbs_money", 0);
        fh->updated_at = svcmsg_get_int(&item, "deleted_at", 0);
        get_text(&item, "name", fh->name, sizeof(fh->name));
    }
    svcmsg_free(&r);
    return n;
}

// A post as nest.svc keeps it (a record of its replies).
static void
post_of_item(const svcmsg_t *item, bof_post_t *fh)
{
    int64_t published = svcmsg_get_int(item, "published_at", 0);

    memset(fh, 0, sizeof(*fh));
    strlcpy(fh->bbs_post_file, text_of(item, "bbs_post_file"),
            sizeof(fh->bbs_post_file));
    get_text(item, "creator_name", fh->creator_name,
             sizeof(fh->creator_name));
    get_text(item, "name", fh->name, sizeof(fh->name));
    bof_format_post_date(fh->bbs_date, sizeof(fh->bbs_date), published);
    fh->bbs_modes = (uint16_t)svcmsg_get_int(item, "bbs_modes", 0);
    fh->bbs_money = (int32_t)svcmsg_get_int(item, "bbs_money", 0);
    fh->updated_at = published;
    fh->upvotes = (int32_t)svcmsg_get_int(item, "upvotes", 0);
    fh->downvotes = (int32_t)svcmsg_get_int(item, "downvotes", 0);
    fh->comments = (int32_t)svcmsg_get_int(item, "comments", 0);
}

static bof_error_t
nest_get_archive_years(void *ctx GCC_UNUSED, const char *community,
                       bof_bbs_archive_year_t *years, int limit, int *count)
{
    return FILES->community->get_archive_years(NULL, community, years, limit,
                                               count);
}

static bof_error_t
nest_list_archived_posts(void *ctx GCC_UNUSED,
                         const bof_bbs_list_archived_posts_t *req,
                         bof_bbs_list_archived_posts_response_t *out)
{
    int old, want, start, n, total = 0;
    bof_error_t err;

    if ((err = FILES->community->list_archived_posts(NULL, req, out)) != BOF_OK)
        return err;
    if (!req->community ||
        bof_bbs_is_aggregate(req->community))
        return BOF_OK;
    old = out->bbs_total;
    // What the time capsule should have given: if it could not, the rest
    // would not be at its place.
    want = old - req->start;
    if (want < 0)
        want = 0;
    if (want > req->limit)
        want = req->limit;
    start = req->start > old ? req->start - old : 0;
    n = req->limit - out->count;
    if (out->count != want || n < 0)
        n = 0;
    n = svc_deleted_posts(req->community, start, n, out->posts + out->count,
                          &total);
    if (n > 0)
        out->count += n;
    out->bbs_total = old + total;
    return BOF_OK;
}

static bof_error_t
nest_hide_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
               const bof_bbs_hide_post_t *req, bof_post_response_t *out)
{
    const bof_post_ref_t *post = &req->post;

    if (!valid(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    // nest.svc takes the M. or L. name of the post, and writes its file.
    svcmsg_t m = of_post(post);
    add_actor(&m, "person", actor);
    svcmsg_add_int(&m, "hidden", req->hidden ? 1 : 0);
    if (ask("BBS_HIDE_POST", &m, NULL) < 0)
        return BOF_ERR_COULDNT_UPDATE_POST;
    return FILES->hide_record(post, req->hidden, out);
}

static bof_error_t nest_get_comments(void *ctx, const bof_get_comments_t *req,
                                   bof_get_comments_response_t *out);

// Changes the modes (marks) of a post: in nest.svc first (its error is the
// result), then in the cache. *sent gets the record as sent.
static int
send_modes(const bof_post_ref_t *post, uint16_t enable, uint16_t disable,
           bof_post_t *sent)
{
    *sent = current_record(post);
    sent->bbs_modes = (sent->bbs_modes | enable) & ~disable;
    return set_meta(post->community, sent);
}

// A post of the archive whose modes became sent: marked or pinned, it is
// also in the list of the board again, at its time.
static int
is_archived(const bof_post_ref_t *post)
{
    return post->bbs_index <= 0 || FILES->is_archive(post->bbs_dir);
}

static bof_error_t
listed_again(const bof_post_ref_t *post, const bof_post_t *sent)
{
    char dir[PATHLEN];

    FILES->list_path(dir, post->community);
    if (FILES->put_back_record(dir, sent) != 0)
        return BOF_ERR_COULDNT_UPDATE_POST;
    if (post->bbs_index > 0 &&
        FILES->replace_record(post->bbs_dir, post->bbs_header, sent,
                              post->bbs_index) != 0)
        cache_failed("unarchive", post->community,
                     post->bbs_header->bbs_post_file, BOF_ERR_UNKNOWN);
    return BOF_OK;
}

// After send_modes(): err is what the cache did; out gets the record.
static bof_error_t
modes_cached(const bof_post_ref_t *post, bof_error_t err,
             const bof_post_t *sent, const bof_post_t *updated,
             bof_post_response_t *out)
{
    if (err == BOF_OK)
        mirror_record(post);
    else {
        // nest.svc has them (the result); sync-dir makes the record again.
        cache_failed("post_modes", post->community,
                     post->bbs_header->bbs_post_file, err);
        updated = sent;
    }
    if (out && out->bbs_header)
        *out->bbs_header = *updated;
    return BOF_OK;
}

static bof_error_t
nest_feature_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                const bof_feature_post_t *req, bof_post_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    bof_post_t sent, updated;
    bof_post_response_t res = { .bbs_header = &updated };

    if (!valid(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    // As the files backend does (bof_fs_feature_post()).
    if (!send_modes(post, req->featured ? BOF_POST_FLAG_FEATURED |
                    BOF_POST_FLAG_BBS_MARKED : 0,
                    req->featured ? 0 : BOF_POST_FLAG_FEATURED, &sent))
        return BOF_ERR_COULDNT_UPDATE_POST;
    bof_feature_post_t listed = *req;
    if (req->featured && is_archived(post)) {
        bof_error_t err = listed_again(post, &sent);
        char dir[PATHLEN];
        bof_post_t found;
        FILES->list_path(dir, post->community);
        listed.post.bbs_header = &sent;
        listed.post.bbs_dir = dir;
        listed.post.bbs_index = FILES->find_record(
            dir, post->bbs_header->bbs_post_file, &found);
        if (err != BOF_OK || listed.post.bbs_index <= 0)
            return modes_cached(post, BOF_ERR_COULDNT_FIND_POST, &sent,
                                &sent, out);
        req = &listed;
    }
    return modes_cached(post,
                        FILES->community->feature_post(NULL, actor, req, &res),
                        &sent, &updated, out);
}

static bof_error_t
nest_set_post_modes(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                  const bof_bbs_set_post_modes_t *req,
                  bof_post_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    bof_post_t sent, updated;
    bof_post_response_t res = { .bbs_header = &updated };

    if (!valid(post) || (!req->enable && !req->disable))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!send_modes(post, req->enable, req->disable, &sent))
        return BOF_ERR_COULDNT_UPDATE_POST;
    if ((req->enable & (BOF_POST_FLAG_BBS_MARKED | BOF_POST_FLAG_FEATURED)) && is_archived(post))
        return modes_cached(post, listed_again(post, &sent), &sent, &sent,
                            out);
    return modes_cached(post, FILES->community->set_post_modes(NULL, actor, req,
                                                               &res),
                        &sent, &updated, out);
}

// Appends note to the body of a post in nest.svc: the body as it is now,
// with the note, as an edit (a revision) of the actor. The files backend
// appends such notes to the file of the post, which nest.svc writes
// again on each change; in the body, the note stays (above the comments).
static int
note_body(const bof_actor_t *actor, const bof_post_ref_t *post,
          const char *note)
{
    char *body;
    size_t len = 0;
    int64_t modified;
    int ok;

    if (read_body(post, &body, &len, &modified) != BOF_OK)
        return 0;
    ok = append_stored(&body, &len, note) &&
        send_body(actor, post, body, len, modified);
    free(body);
    return ok;
}

static void
zero_score(bof_post_t *fh, const void *ctx GCC_UNUSED)
{
    fh->upvotes = fh->downvotes = 0;
}

static bof_error_t
nest_reset_post_score(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                    const bof_bbs_reset_post_score_t *req,
                    bof_post_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    bof_post_t updated = *post->bbs_header;
    char note[BOF_LINE_SIZE];
    time4_t now = time4(NULL);
    int n;

    if (!valid(post) || post->bbs_index <= 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    svcmsg_t m = of_post(post);
    if (ask("BBS_RESET_POST_SCORE", &m, NULL) < 0)
        return BOF_ERR_COULDNT_UPDATE_POST;
    // Readers of the post see who did it, as with the files backend
    // (bof_fs_bbs_reset_post_score()), but in the body kept by nest.svc.
    n = snprintf(note, sizeof(note), "%s", bof_str_ref_mark);
    bof_format_text(note + n, sizeof(note) - n, bof_str_note_score_reset,
                    actor && actor->name ? actor->name : "", Cdatelite4(&now));
    if (!note_body(actor, post, note))
        cache_failed("reset_post_score note", post->community,
                     post->bbs_header->bbs_post_file, BOF_ERR_COULDNT_UPDATE_POST);
    if (!render_post(post))
        cache_failed("reset_post_score", post->community,
                     post->bbs_header->bbs_post_file, BOF_ERR_UNKNOWN);
    if (FILES->update_record(post->bbs_dir, post->bbs_index,
                                post->bbs_header->bbs_post_file, zero_score, NULL,
                                &updated) != 0) {
        cache_failed("reset_post_score", post->community,
                     post->bbs_header->bbs_post_file, BOF_ERR_COULDNT_FIND_POST);
        updated.upvotes = updated.downvotes = 0;
    }
    if (out && out->bbs_header)
        *out->bbs_header = updated;
    return BOF_OK;
}

// Sends the new text of the comment at floor; 1 if OK.
static int
send_comment_text(const bof_actor_t *actor, const bof_post_ref_t *post,
                  int floor, const char *text, int archived)
{
    svcmsg_t m = of_comment(post, floor);
    add_actor(&m, "person", actor);
    allow_archived(&m, archived);
    add_comment(&m, text);
    return ask("EDIT_COMMENT", &m, NULL) == 0;
}

// Calls fn for each comment of post (of creator, if not NULL), a page at
// a time, until fn returns nonzero. Returns that, or -1 if the comments
// could not be read.
static int
each_comment(const bof_post_ref_t *post, const char *creator,
             int (*fn)(const bof_comment_t *c, void *ctx), void *ctx)
{
    enum { PAGE = 256 };
    bof_comment_t *cs = calloc(PAGE, sizeof(*cs));
    int r = 0;

    if (!cs)
        return -1;
    for (int page = 1; !r; page++) {
        bof_get_comments_t get = {
            .post = *post, .bbs_creator = creator, .page = page,
            .limit = PAGE,
        };
        bof_get_comments_response_t res = { .comments = cs };

        if (nest_get_comments(NULL, &get, &res) != BOF_OK) {
            r = -1;
            break;
        }
        for (int i = 0; i < res.count && !r; i++)
            r = fn(&cs[i], ctx);
        if (res.count < PAGE)
            break;
    }
    free(cs);
    return r;
}

// Masks the lines of comments that have the pattern, as the files backend
// masks every line of the file (bof_fs_bbs_mask_post()): each such line
// of a comment says bof_str_masked_line instead, as an edit by the moderator
// (nest.svc keeps what it said in the revisions of the comment). If dry,
// only counts them.
typedef struct {
    const bof_actor_t *actor;
    const bof_post_ref_t *post;
    const char *pattern;
    int dry;
    int matched;
} mask_ctx;

static int
mask_comment(const bof_comment_t *c, void *vctx)
{
    mask_ctx *m = vctx;
    char masked[sizeof(c->content)] = "", line[sizeof(c->content)];
    char text[sizeof(c->content)];
    const char *p = c->content;
    int n = 0;

    if (c->removed || c->deleted)
        return 0;
    while (*p) {
        size_t len = strcspn(p, "\n");

        snprintf(line, sizeof(line), "%.*s", (int)len, p);
        strip_control_sequence(text, line);
        if (p != c->content)
            strlcat(masked, "\n", sizeof(masked));
        if (strstr(text, m->pattern)) {
            strlcat(masked, bof_str_masked_line, sizeof(masked));
            n++;
        } else {
            strlcat(masked, line, sizeof(masked));
        }
        p += len;
        if (*p)
            p++;
    }
    m->matched += n;
    if (n && !m->dry &&
        !send_comment_text(m->actor, m->post, c->bbs_floor, masked, 1))
        cache_failed("mask_post comment", m->post->community,
                     m->post->bbs_header->bbs_post_file,
                     BOF_ERR_COULDNT_UPDATE_COMMENT);
    return 0;
}

// The text of the files with each line that has the pattern masked, to free();
// *len gets its length, *matched how many were.
static char *
mask_text(const char *body, const char *pattern, size_t *len, int *matched)
{
    char line[BOF_LINE_SIZE], text[BOF_LINE_SIZE], *masked = NULL;
    const char *end = body + *len;
    FILE *out = open_memstream(&masked, len);

    *matched = 0;
    if (!out)
        return NULL;
    // As fgets(): a line too long is taken in parts.
    for (const char *p = body; p < end;) {
        const char *nl = memchr(p, '\n', (size_t)(end - p));
        size_t n = (size_t)((nl ? nl + 1 : end) - p);

        if (n >= sizeof(line))
            n = sizeof(line) - 1;
        memcpy(line, p, n);
        line[n] = '\0';
        p += n;
        strip_control_sequence(text, line);
        if (strstr(TEMP_STORAGE_TO_UTF8_SZ(BOF_LINE_SIZE, text), pattern)) {
            fprintf(out, "%s%s\n",
                    TEMP_UTF8_TO_STORAGE_SZ(8, bof_str_post_mark),
                    TEMP_UTF8_TO_STORAGE_SZ(64, bof_str_masked_line));
            (*matched)++;
        } else {
            fputs(line, out);
        }
    }
    if (fclose(out) != 0) {
        free(masked);
        return NULL;
    }
    return masked;
}

static bof_error_t
nest_mask_post(void *ctx GCC_UNUSED, const bof_actor_t *actor,
             const bof_bbs_mask_post_t *req, bof_post_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    char note[BOF_LINE_SIZE * 2 + 8], *body, *masked;
    time4_t now = time4(NULL);
    mask_ctx m = { actor, post, req->pattern, 1, 0 };
    int64_t modified;
    size_t len = 0;
    int matched, n, ok;
    bof_error_t err;

    if (!valid(post) || !req->pattern || strlen(req->pattern) < 2)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = read_body(post, &body, &len, &modified)) != BOF_OK)
        return err;
    masked = mask_text(body, req->pattern, &len, &matched);
    free(body);
    if (!masked)
        return BOF_ERR_UNKNOWN;
    // The comments too, as the files backend masks the whole file.
    each_comment(post, NULL, mask_comment, &m);
    if (!matched && !m.matched) {
        free(masked);
        return BOF_ERR_NOT_FOUND;
    }
    // The body with the note of who did it (even if only comments had
    // it), at the version read: if it changed meanwhile, nothing is done.
    n = snprintf(note, sizeof(note), "%s", bof_str_post_mark);
    bof_format_text(note + n, sizeof(note) - n, bof_str_note_masked, who(actor),
                    Cdatelite4(&now), req->reason ? req->reason : "");
    ok = append_stored(&masked, &len, note) &&
        send_body(actor, post, masked, len, modified);
    free(masked);
    if (!ok)
        return BOF_ERR_COULDNT_UPDATE_POST;
    if (m.matched) {
        m.dry = 0;
        m.matched = 0;
        each_comment(post, NULL, mask_comment, &m);
    }
    if (!render_post(post))
        cache_failed("mask_post", post->community,
                     post->bbs_header->bbs_post_file, BOF_ERR_UNKNOWN);
    if (out && out->bbs_header)
        *out->bbs_header = *post->bbs_header;
    return BOF_OK;
}

static bof_error_t
nest_remove_crosspost(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                    const bof_bbs_remove_crosspost_t *req,
                    bof_post_result_t *out)
{
    // A copy nest.svc keeps goes as a post it takes down (to the recycle
    // bin of its board there); the cache follows, archived nowhere. One it
    // does not keep (the aggregate boards) goes to the time capsule, as
    // with the files backend.
    if (req->community && req->bbs_dir &&
        req->bbs_header && req->bbs_header->bbs_post_file[0]) {
        bof_post_ref_t post = {
            .community = req->community, .bbs_dir = req->bbs_dir,
            .bbs_header = req->bbs_header,
        };
        if (drop_post(actor, &post, req->reason ? req->reason : "",
                      NULL) == BOF_OK) {
            bof_post_t found = *req->bbs_header;
            bof_error_t err = BOF_OK;

            memset(out, 0, sizeof(*out));
            if ((post.bbs_index = FILES->find_record(
                     req->bbs_dir, req->bbs_header->bbs_post_file, &found)) > 0) {
                post.bbs_header = &found;
                err = drop_cached(actor, &post, req->bbs_keep_record, NULL,
                                  out);
            } else {
                err = BOF_ERR_COULDNT_FIND_POST;
            }
            // Not left behind, even without its record.
            FILES->drop_post(req->bbs_dir, post.bbs_header->bbs_post_file);
            return err;
        }
    }
    return FILES->community->remove_crosspost(NULL, actor, req, out);
}

// --------------------------------------------------------------------------
// Comments

static bof_error_t
nest_create_comment(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                  const bof_create_comment_t *req,
                  bof_comment_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    int64_t published;
    int floor, merged;

    if (!valid(post) || (!req->bbs_text && !req->content))
        return BOF_ERR_INVALID_BODY_FIELD;
    svcmsg_t r, m = of_post(post);
    add_actor(&m, "creator", actor);
    add_ip(&m, actor);
    svcmsg_add_int(&m, "published_at", time(NULL));
    // nest.svc keeps votes apart (CREATE_POST_LIKE): the type is how it is
    // shown.
    svcmsg_add_int(&m, "bbs_type",
                   req->bbs_vote > 0 ? 1 : req->bbs_vote < 0 ? 2 : 3);
    add_comment(&m, req->bbs_text ? req->bbs_text : req->content);
    allow_archived(&m, req->bbs_allow_archived);
    if (ask("CREATE_COMMENT", &m, &r) < 0)
        return strcmp(svc_error, "locked") == 0 ? BOF_ERR_LOCKED :
            strcmp(svc_error, "bbs_post_too_large") == 0 ?
            BOF_ERR_BBS_POST_TOO_LARGE : BOF_ERR_COULDNT_CREATE_COMMENT;
    floor = (int)svcmsg_get_int(&r, "bbs_floor", 0);
    published = svcmsg_get_int(&r, "published_at", 0);
    merged = svcmsg_get_int(&r, "bbs_merged", 0) != 0;
    svcmsg_free(&r);

    // The record in the cache: when it changed, and how many comments
    // (nest.svc has written the article again itself).
    bof_post_t updated;
    if (update_record(post, published > 0 ? published : time(NULL), 0, 0,
                      merged ? 0 : 1, &updated) != 0)
        return BOF_ERR_COULDNT_UPDATE_POST;
    if (out) {
        if (out->bbs_header)
            *out->bbs_header = updated;
        out->bbs_floor = floor;
        out->bbs_merged = merged;
        // The size of the article nest.svc wrote, which tells live readers
        // (mbbsd's ipc_pub) where the new comment ends.
        int64_t size = 0;
        FILES->stat_post(post->bbs_dir, post->bbs_header->bbs_post_file, &size,
                         NULL);
        out->bbs_file_size = size;
    }
    return BOF_OK;
}

// After a comment changed: the article again, and the time of the change.
static bof_error_t
comment_changed(const bof_post_ref_t *post, bof_comment_response_t *out)
{
    int64_t size = -1, changed_at = time(NULL);
    bof_post_t updated;

    if (!render_post(post))
        cache_failed("comment", post->community, post->bbs_header->bbs_post_file,
                     BOF_ERR_UNKNOWN);
    FILES->stat_post(post->bbs_dir, post->bbs_header->bbs_post_file, &size,
                     &changed_at);
    if (update_record(post, changed_at, 0, 0, 0, &updated) != 0)
        return BOF_ERR_COULDNT_UPDATE_POST;
    if (out) {
        if (out->bbs_header)
            *out->bbs_header = updated;
        out->bbs_file_size = size;
    }
    return BOF_OK;
}

// What bof_edit_comment() checks for all backends (the input, and that
// the actor is the creator it names) is not checked again here; the
// comment at the floor must still be by that creator and say
// bbs_old_content, as the files backend checks in the line.
static bof_error_t
nest_edit_comment(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                const bof_edit_comment_t *req, bof_comment_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    bof_comment_t c;
    bof_get_comments_t get = { .post = *post, .page = req->bbs_floor,
                               .limit = 1 };
    bof_get_comments_response_t res = { .comments = &c };

    if (!valid(post) || req->bbs_floor <= 0 || !req->content ||
        !req->bbs_creator || !req->bbs_old_content)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (nest_get_comments(NULL, &get, &res) != BOF_OK || res.count < 1 ||
        c.bbs_floor != req->bbs_floor)
        return BOF_ERR_COULDNT_FIND_COMMENT;
    if (c.removed || c.deleted ||
        strcasecmp(c.creator, req->bbs_creator) != 0 ||
        strcmp(c.content, req->bbs_old_content) != 0)
        return BOF_ERR_COULDNT_UPDATE_COMMENT;
    if (!send_comment_text(actor, post, req->bbs_floor, req->content,
                           req->bbs_allow_archived))
        return strcmp(svc_error, "locked") == 0 ? BOF_ERR_LOCKED :
            BOF_ERR_COULDNT_UPDATE_COMMENT;
    return comment_changed(post, out);
}

// Sends a command that takes the comment at floor down, or back, for reason
// (NULL: none).
static bof_error_t
change_comment(const char *cmd, const bof_actor_t *actor,
               const bof_post_ref_t *post, int floor, const char *reason,
               bof_comment_response_t *out)
{
    svcmsg_t m = of_comment(post, floor);

    add_actor(&m, "person", actor);
    if (reason)
        add_reason(&m, reason);
    if (ask(cmd, &m, NULL) < 0)
        return BOF_ERR_COULDNT_FIND_COMMENT;
    return comment_changed(post, out);
}

static bof_error_t
nest_delete_comment(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                  const bof_delete_comment_t *req,
                  bof_comment_response_t *out)
{
    if (!valid(&req->post) || req->bbs_floor <= 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    // Only moderators take a comment back (nest_remove_comment()).
    if (!req->deleted)
        return BOF_ERR_BBS_STORAGE_NOT_SUPPORTED;
    return change_comment("DELETE_COMMENT", actor, &req->post, req->bbs_floor,
                          NULL, out);
}

// Finds the comment of remove_comment without a floor: the first one by
// the author (not removed) that says it, whole or in one of its lines, as
// nest.svc keeps the lines of a comment merged into it (the files backend
// has a line each). Removing it removes all of its lines.
typedef struct {
    const char *content;
    int floor;
} find_ctx;

static int
find_comment(const bof_comment_t *c, void *vctx)
{
    find_ctx *f = vctx;
    size_t n = strlen(f->content);
    const char *p = c->content;

    if (c->removed || c->deleted)
        return 0;
    while (*p) {
        size_t len = strcspn(p, "\n");
        if (len == n && strncmp(p, f->content, n) == 0) {
            f->floor = c->bbs_floor;
            return 1;
        }
        p += len;
        if (*p)
            p++;
    }
    if (strcmp(c->content, f->content) == 0) {
        f->floor = c->bbs_floor;
        return 1;
    }
    return 0;
}

static bof_error_t
nest_remove_comment(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                  const bof_remove_comment_t *req,
                  bof_comment_response_t *out)
{
    int floor = req->bbs_floor;

    if (!valid(&req->post))
        return BOF_ERR_INVALID_BODY_FIELD;
    // Restoring: nest.svc refuses one its creator deleted.
    if (!req->removed)
        return floor <= 0 ? BOF_ERR_INVALID_BODY_FIELD :
            change_comment("BBS_RESTORE_COMMENT", actor, &req->post, floor,
                           req->reason, out);
    // Without the floor: all comments by the author, page by page.
    if (floor <= 0 && req->bbs_author && *req->bbs_author &&
        req->bbs_content) {
        find_ctx f = { req->bbs_content, 0 };
        if (each_comment(&req->post, req->bbs_author, find_comment, &f) > 0)
            floor = f.floor;
    }
    if (floor <= 0)
        return BOF_ERR_COULDNT_FIND_COMMENT;
    return change_comment("REMOVE_COMMENT", actor, &req->post, floor,
                          req->reason, out);
}

// Adds a floor for each of n comments.
static void
add_floors(svcmsg_t *m, const bof_comment_t *comments, int n)
{
    for (int i = 0; i < n; i++)
        svcmsg_add_int(m, "bbs_floor", comments[i].bbs_floor);
}

static bof_error_t
nest_remove_comments(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                     const bof_bbs_remove_comments_t *req, int *count)
{
    if (!valid(&req->post))
        return BOF_ERR_INVALID_BODY_FIELD;
    svcmsg_t r, m = of_post(&req->post);
    add_floors(&m, req->bbs_comments, req->bbs_ncomments);
    add_actor(&m, "person", actor);
    if (req->reason)
        add_reason(&m, req->reason);
    if (ask("BBS_REMOVE_COMMENTS", &m, &r) < 0)
        return BOF_ERR_COULDNT_FIND_COMMENT;
    *count = (int)svcmsg_get_int(&r, "removed", 0);
    svcmsg_free(&r);
    return *count > 0 ? comment_changed(&req->post, NULL) :
                        BOF_ERR_COULDNT_FIND_COMMENT;
}

// --------------------------------------------------------------------------
// Reads

bof_error_t
bof_bbs_render_markdown(const char *mb_text, char **out_mb)
{
    svcmsg_t r, m = { 0 };
    const char *text;
    int ret;

    if (!mb_text || !out_mb)
        return BOF_ERR_INVALID_BODY_FIELD;
    *out_mb = NULL;
    add_text(&m, "body", mb_text);
    if ((ret = ask("BBS_RENDER_MARKDOWN", &m, &r)) < 0)
        return ret == -2 ? BOF_ERR_BBS_STORAGE_NOT_SUPPORTED :
            BOF_ERR_INVALID_BODY_FIELD;
    text = text_of(&r, "content");
    *out_mb = strdup(text);
    svcmsg_free(&r);
    return *out_mb ? BOF_OK : BOF_ERR_UNKNOWN;
}

static bof_error_t
nest_get_post_body(void *ctx GCC_UNUSED, const bof_post_ref_t *post,
                 const char *dest_path, bof_post_version_t *ver)
{
    int64_t modified = 0;

    if (!valid(post) || !dest_path || !ver)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!fetch_body(post, dest_path, &modified, &ver->bbs_body_format))
        return BOF_ERR_COULDNT_FIND_POST;
    // The version is the time of the content in nest.svc.
    ver->size = 0;
    ver->hash = (uint64_t)modified;
    return BOF_OK;
}

static int
nest_post_version_matches(void *ctx GCC_UNUSED, const bof_post_ref_t *post,
                        const bof_post_version_t *ver)
{
    int64_t modified = 0;

    if (!valid(post) || !ver || !fetch_body(post, NULL, &modified, NULL))
        return 0;
    return (uint64_t)modified == ver->hash;
}

// nest.svc writes the article again into the board on each change
// (RenderAndSave), so only a missing file is rendered.
static bof_error_t
nest_refresh_post(void *ctx GCC_UNUSED, const bof_post_ref_t *post)
{
    if (!valid(post))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (FILES->stat_post(post->bbs_dir, post->bbs_header->bbs_post_file, NULL,
                         NULL))
        return BOF_OK;
    return render_post(post) ? BOF_OK : BOF_ERR_COULDNT_FIND_POST;
}

// Text that is shown in a line, or has a width.
static void
to_spaces(char *s, const char *chars)
{
    for (; *(s += strcspn(s, chars)); s++)
        *s = ' ';
}

static bof_error_t
nest_get_comments(void *ctx GCC_UNUSED, const bof_get_comments_t *req,
                bof_get_comments_response_t *out)
{
    const bof_post_ref_t *post = &req->post;
    svcmsg_t r, m, item;
    size_t pos = 0;
    const int by_creator = req->bbs_creator && *req->bbs_creator;
    bof_community_t comm;
    int show_ip, skip = 0, start = 1, limit;

    out->count = 0;
    if (!valid(post) || !out->comments || req->limit <= 0 || req->page < 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    // Where they are shown with the line (BRD_COMMENT_SHOWIP), as the files
    // keep them: nest.svc keeps the address of every comment, which is
    // private otherwise.
    show_ip = bof_get_community(post->community, &comm) == BOF_OK &&
              (comm.bbs_attr & BRD_COMMENT_SHOWIP);
    // Lemmy's page of limit: comments of all are by floor; those of one
    // person are counted from the first.
    limit = req->limit;
    if (req->page > 1) {
        if ((int64_t)(req->page - 1) * req->limit > BOF_FLOOR_MAX)
            return BOF_OK;
        if (by_creator) {
            skip = (req->page - 1) * req->limit;
            limit += skip;
        } else {
            start = (req->page - 1) * req->limit + 1;
        }
    }
    m = of_post(post);
    svcmsg_add_int(&m, "bbs_start", start);
    svcmsg_add_int(&m, "limit", limit);
    if (by_creator)
        add_text(&m, "creator_name", req->bbs_creator);
    if (ask("BBS_GET_COMMENT_RECORDS", &m, &r) < 0)
        return BOF_ERR_COULDNT_FIND_POST;
    while (out->count < req->limit &&
           next_item(&r, "comment_id", &pos, &item)) {
        if (skip > 0) {
            skip--;
            continue;
        }
        bof_comment_t *c = &out->comments[out->count++];
        const char *ip = text_of(&item, "bbs_ip");
        int64_t type = svcmsg_get_int(&item, "bbs_type", 0);
        const char *date;

        memset(c, 0, sizeof(*c));
        c->bbs_floor = (int)svcmsg_get_int(&item, "bbs_floor", 0);
        get_text(&item, "creator_name", c->creator, sizeof(c->creator));
        c->removed = svcmsg_get_int(&item, "removed", 0) != 0;
        c->deleted = svcmsg_get_int(&item, "deleted", 0) != 0;
        // As the files backend gives a removed one (its note in the file):
        // who wrote it, and nothing of what it said.
        if (c->removed || c->deleted)
            continue;
        c->bbs_vote = type == 1 ? 1 : type == 2 ? -1 : 0;
        get_text(&item, "content", c->content, sizeof(c->content));
        to_spaces(c->content, "\t");
        c->bbs_edited = svcmsg_get_int(&item, "updated_at", 0) > 0;
        // An edited one has the mark in place of the space before the date,
        // as in the files.
        date = Cdate_mdHM((time_t)svcmsg_get_int(&item, "published_at", 0));
        snprintf(c->bbs_tail, sizeof(c->bbs_tail), "%s%s%c%s",
                 show_ip && *ip ? " " : "", show_ip ? ip : "",
                 c->bbs_edited ? BOF_COMMENT_EDITED_MARK : ' ', date);
        // The room of its longest line.
        for (const char *p = c->content; *p;) {
            int len = (int)strcspn(p, "\n");
            if (len > c->bbs_width)
                c->bbs_width = len;
            p += len;
            if (*p)
                p++;
        }
    }
    svcmsg_free(&r);
    return BOF_OK;
}

static bof_error_t
nest_get_comment_revisions(void *ctx GCC_UNUSED,
                         const bof_get_comment_revisions_t *req,
                         bof_get_comment_revisions_response_t *out)
{
    svcmsg_t r, m, item;
    size_t pos = 0;

    out->count = 0;
    if (!req->post.community || !req->post.bbs_header)
        return BOF_ERR_INVALID_BODY_FIELD;
    m = of_comment(&req->post, req->bbs_floor);
    if (ask("BBS_GET_COMMENT_REVISIONS", &m, &r) < 0)
        return BOF_ERR_COULDNT_FIND_COMMENT;
    while (out->count < req->limit &&
           next_item(&r, "bbs_revision", &pos, &item)) {
        bof_comment_revision_t *v = &out->revisions[out->count++];
        const char *action = text_of(&item, "bbs_action");

        memset(v, 0, sizeof(*v));
        v->number = (int)svcmsg_get_int(&item, "bbs_revision", 0);
        v->edited_at = svcmsg_get_int(&item, "edited_at", 0);
        get_text(&item, "editor_name", v->editor, sizeof(v->editor));
        v->deleted = strcmp(action, "delete") == 0;
        v->removed = strcmp(action, "remove") == 0;
        v->bbs_restored = strcmp(action, "restore") == 0;
        get_text(&item, "reason", v->reason, sizeof(v->reason));
        get_text(&item, "content", v->content, sizeof(v->content));
        to_spaces(v->content, "\t");
    }
    svcmsg_free(&r);
    return BOF_OK;
}

// --------------------------------------------------------------------------
// IDs: nest.svc's (Lemmy's post.id, community.id)

static bof_error_t
nest_get_post_id(void *ctx GCC_UNUSED, const bof_post_ref_t *post,
               bof_post_id_t *id)
{
    int64_t v;

    if (!post->community || !post->bbs_header ||
        !post->bbs_header->bbs_post_file[0])
        return BOF_ERR_INVALID_BODY_FIELD;
    svcmsg_t r, m = of_post(post);
    if (ask("BBS_GET_POST_RECORD", &m, &r) < 0)
        return BOF_ERR_COULDNT_FIND_POST;
    v = svcmsg_get_int(&r, "post_id", 0);
    svcmsg_free(&r);
    if (v <= 0 || v > INT32_MAX)
        return BOF_ERR_COULDNT_FIND_POST;
    *id = (bof_post_id_t)v;
    return BOF_OK;
}

static bof_error_t
nest_get_post_key(void *ctx GCC_UNUSED, bof_post_id_t id, bof_post_key_t *key)
{
    svcmsg_t m = { 0 };
    svcmsg_add_int(&m, "post_id", id);
    return ask_post_key("BBS_GET_POST_RECORD", &m, key);
}

static bof_error_t
nest_get_ban_expires(void *ctx GCC_UNUSED, const char *community,
                     const char *username, int64_t *expires)
{
    svcmsg_t r, m = of_community(community);

    add_text(&m, "person_name", username);
    if (ask("BBS_LIST_COMMUNITY_BANS", &m, &r) < 0)
        return BOF_ERR_UNKNOWN;
    // Not there if no ban is in effect.
    *expires = svcmsg_get_int(&r, "expires_at", *expires);
    svcmsg_free(&r);
    return BOF_OK;
}

static bof_error_t
nest_find_post(void *ctx GCC_UNUSED, const bof_post_key_t *key, bof_found_post_t *out)
{
    int64_t id;
    int i;

    if (!is_valid_existing_brdname(key->community) ||
        strchr(key->bbs_post_file, '/'))
        return BOF_ERR_INVALID_BODY_FIELD;
    FILES->list_path(out->bbs_dir, key->community);
    if (!FILES->has_list(out->bbs_dir))
        return BOF_ERR_COULDNT_FIND_COMMUNITY;

    // Fast path: M./G. posts in .DIR via AID lookup (no full .DIR scan).
    if ((key->bbs_post_file[0] == 'M' || key->bbs_post_file[0] == 'G') &&
        key->bbs_post_file[1] == '.') {
        if ((i = FILES->find_record(out->bbs_dir, key->bbs_post_file,
                                        out->bbs_header)) > 0) {
            out->bbs_index = i;
            return BOF_OK;
        }
        char dir[PATHLEN];
        if (FILES->archive_path(dir, key->community, key->bbs_post_file) &&
            (i = FILES->find_record(dir, key->bbs_post_file,
                                    out->bbs_header)) > 0) {
            strlcpy(out->bbs_dir, dir, sizeof(out->bbs_dir));
            out->bbs_index = i;
            return BOF_OK;
        }
    } else if (FILES->community->find_post(NULL, key, out) == BOF_OK) {
        return BOF_OK;
    }

    // Fallback: unindexed posts that live in nest.svc only.
    svcmsg_t r, m = of_file(key->community, key->bbs_post_file);
    if (ask("BBS_GET_POST_RECORD", &m, &r) < 0)
        return BOF_ERR_COULDNT_FIND_POST;
    id = svcmsg_get_int(&r, "post_id", 0);
    out->bbs_index = 0;
    if (id > 0 && id <= INT32_MAX && out->bbs_header)
        post_of_item(&r, out->bbs_header);
    svcmsg_free(&r);
    return id > 0 && id <= INT32_MAX ? BOF_OK : BOF_ERR_COULDNT_FIND_POST;
}

static bof_error_t
nest_get_community_id(void *ctx GCC_UNUSED, const char *name,
                    bof_community_id_t *id)
{
    svcmsg_t r, m = of_community(name);
    int64_t v;

    if (ask("GET_COMMUNITY", &m, &r) < 0)
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    v = svcmsg_get_int(&r, "community_id", 0);
    svcmsg_free(&r);
    if (v <= 0 || v > INT32_MAX)
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    *id = (bof_community_id_t)v;
    return BOF_OK;
}

// --------------------------------------------------------------------------
// The versions of posts: nest.svc keeps them; those from before it, in the time capsule of the files. Both are listed, the
// older first, numbered on.

// The versions nest.svc keeps of post, oldest first, into *r (to free, also if
// there are none). Returns how many.
static int
svc_revisions(const bof_post_ref_t *post, svcmsg_t *r)
{
    memset(r, 0, sizeof(*r));
    if (!post->community)
        return 0;
    svcmsg_t m = of_post(post);
    if (ask("BBS_GET_POST_REVISIONS", &m, r) < 0)
        memset(r, 0, sizeof(*r));
    return count_items(r, "bbs_revision");
}

// How many versions the time capsule keeps of post (those from before
// nest.svc, which come first).
static int
capsule_revisions(const bof_post_ref_t *post)
{
    int n = 0;

    if (FILES->community->get_post_revisions(NULL, post, &n) != BOF_OK || n < 0)
        return 0;
    return n;
}

// The versions are those of the time capsule (from before nest.svc),
// then those of nest.svc, numbered on from them.
static bof_error_t
nest_get_post_revisions(void *ctx GCC_UNUSED, const bof_post_ref_t *post,
                      int *count)
{
    svcmsg_t r;
    int n = svc_revisions(post, &r);

    svcmsg_free(&r);
    *count = capsule_revisions(post) + n;
    return BOF_OK;
}

static bof_error_t
nest_get_post_revision_file(void *ctx GCC_UNUSED, const bof_post_ref_t *post,
                          int rev, char *path, size_t sz)
{
    int old = capsule_revisions(post);
    svcmsg_t r, m, item = { 0 };
    size_t pos = 0;
    int64_t kept = 0;

    if (rev <= old)
        return FILES->community->get_post_revision_file(NULL, post, rev, path,
                                                        sz);
    rev -= old;
    svc_revisions(post, &r);
    while (rev > 0 && next_item(&r, "bbs_revision", &pos, &item))
        if (--rev == 0)
            kept = svcmsg_get_int(&item, "bbs_revision", 0);
    svcmsg_free(&r);
    if (!kept)
        return BOF_ERR_COULDNT_FIND_POST;
    // Fetched into a file of the process, valid until the next call.
    snprintf(path, sz, BBSHOME "/%s/bof_rev", scratch_dir());
    m = of_post(post);
    svcmsg_add_int(&m, "bbs_revision", kept);
    svcmsg_add_str(&m, "path", path);
    return ask("BBS_GET_POST_REVISION", &m, NULL) < 0 ?
        BOF_ERR_COULDNT_FIND_POST : BOF_OK;
}

static bof_error_t
nest_list_post_revisions(void *ctx GCC_UNUSED,
                       const bof_list_post_revisions_t *req,
                       bof_list_post_revisions_response_t *out)
{
    int old = capsule_revisions(&req->post), number = old, n;
    svcmsg_t r, item;
    size_t pos = 0;
    bof_error_t err;

    out->count = 0;
    if (req->start < old &&
        (err = FILES->community->list_post_revisions(NULL, req, out)) != BOF_OK)
        return err;
    n = svc_revisions(&req->post, &r);
    while (out->count < req->limit &&
           next_item(&r, "bbs_revision", &pos, &item)) {
        if (number++ < req->start)
            continue;
        bof_bbs_post_revision_t *v = &out->revisions[out->count++];
        memset(v, 0, sizeof(*v));
        v->number = number;
        v->edited_at = svcmsg_get_int(&item, "edited_at", 0);
        get_text(&item, "editor_name", v->editor, sizeof(v->editor));
        get_text(&item, "name", v->name, sizeof(v->name));
        v->bbs_lines_added = (int)svcmsg_get_int(&item, "bbs_lines_added", 0);
        v->bbs_lines_removed =
            (int)svcmsg_get_int(&item, "bbs_lines_removed", 0);
    }
    svcmsg_free(&r);
    out->bbs_total = old + n;
    return BOF_OK;
}

// --------------------------------------------------------------------------
// Communities. The board headers stay in .BRD, which nest.svc mirrors:
// told of each slot written (BBS_SYNC_BOARD), and all of it when it starts.
// What a header cannot say goes to nest.svc first, then to the files of
// the board, its cache.

// Merging and rebuilding boards go through all of their posts.
#define NEST_SLOW_TIMEOUT_MS (10 * 60 * 1000)

// ask_for() of a command about communities. What nest.svc did not do is
// logged, with what it was about and why, for the operators.
static int
ask_community(const char *cmd, const char *what, svcmsg_t *m, svcmsg_t *reply,
              int timeout_ms)
{
    int ret = ask_for(cmd, m, reply, timeout_ms);

    if (ret < 0) {
        time4_t now = time4(NULL);
        file_appendf(BOF_STORAGE_LOG, "%s nest %s %s: %s %.*s\n",
                     Cdatelite4(&now), cmd, what,
                     *svc_error ? svc_error : "no response",
                     (int)strcspn(svc_message, "\r\n"), svc_message);
    }
    return ret;
}

// Tells nest.svc to mirror slot bid of .BRD. .BRD has it already: if nest.svc
// does not take it, it is logged; nest.svc takes all of .BRD again when it
// starts (or with nest.ctl import-boards).
static void
mirror_slot(int bid)
{
    svcmsg_t m = { 0 };
    char what[16];

    snprintf(what, sizeof(what), "%d", bid);
    svcmsg_add_str(&m, "bbs_board_id", what);
    ask_community("BBS_SYNC_BOARD", what, &m, NULL, NEST_TIMEOUT_MS);
}

static void
mirror_links(void)
{
    svcmsg_t m = { 0 };
    ask_community("BBS_SYNC_BOARD_LINKS", "-", &m, NULL, NEST_TIMEOUT_MS);
}

// Sends a command that replies with the ID of a community, 0 if nest.svc does
// not know it. Returns that, or -1.
static int64_t
ask_community_id(const char *cmd, const char *what, svcmsg_t *m)
{
    svcmsg_t r;

    if (ask_community(cmd, what, m, &r, NEST_TIMEOUT_MS) < 0)
        return -1;
    int64_t id = svcmsg_get_int(&r, "community_id", 0);
    svcmsg_free(&r);
    return id;
}

static bof_error_t
nest_create_community_link(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                           const bof_bbs_community_link_t *req)
{
    bof_error_t err = FILES->community->create_community_link(NULL, actor, req);

    if (err == BOF_OK)
        mirror_links();
    return err;
}

static bof_error_t
nest_delete_community_link(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                           const bof_bbs_community_link_t *req)
{
    bof_error_t err = FILES->community->delete_community_link(NULL, actor, req);

    if (err == BOF_OK)
        mirror_links();
    return err;
}

static bof_error_t
nest_remove_community_links(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                            int bbs_board_id, int *count)
{
    int removed = 0;
    bof_error_t err = FILES->community->remove_community_links(
        NULL, actor, bbs_board_id, &removed);
    if (count)
        *count = removed;
    if (err == BOF_OK && removed > 0)
        mirror_links();
    return err;
}

static bof_error_t
nest_edit_community(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                  const bof_edit_community_t *req)
{
    bof_error_t err = FILES->community->edit_community(NULL, actor, req);

    if (err == BOF_OK)
        mirror_slot(req->bbs_board_id);
    return err;
}

static bof_error_t
nest_create_community(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                    const bof_create_community_t *req,
                    bof_create_community_response_t *out)
{
    bof_create_community_response_t res = { 0 };
    bof_error_t err = FILES->community->create_community(NULL, actor, req,
                                                         &res);

    if (err == BOF_OK)
        mirror_slot(res.bbs_board_id);
    if (out)
        *out = res;
    return err;
}

static bof_error_t
nest_remove_community(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                    const bof_remove_community_t *req,
                    bof_remove_community_response_t *out)
{
    svcmsg_t m = of_community(req->community);
    bof_error_t err;
    int64_t id;

    add_u64(&m, "person_id", uid(actor));
    add_reason(&m, req->reason);
    if ((id = ask_community_id("REMOVE_COMMUNITY", req->community, &m)) < 0)
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    err = FILES->community->remove_community(NULL, actor, req, out);
    if (err != BOF_OK && err != BOF_ERR_COULDNT_FIND_COMMUNITY)
        cache_failed("remove_community", req->community, "-", err);
    if (out)
        out->bbs_posts_kept = id != 0;
    return BOF_OK;
}

// Returns what ask_community_id() does.
static int64_t
svc_rename(const char *from, const char *to)
{
    svcmsg_t m = of_community(from);
    char what[BOF_COMMUNITY_NAME_MAX * 2 + 1];

    add_text(&m, "new_community_name", to);
    snprintf(what, sizeof(what), "%s %s", from, to);
    return ask_community_id("BBS_RENAME_COMMUNITY", what, &m);
}

static bof_error_t
nest_rename_community(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                    const bof_bbs_rename_community_t *req)
{
    int64_t id = svc_rename(req->community, req->new_name);
    bof_error_t err;

    if (id < 0)
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    err = FILES->community->rename_community(NULL, actor, req);
    // The board and its community must not part: put it back.
    if (err != BOF_OK && id != 0)
        svc_rename(req->new_name, req->community);
    return err;
}

// Makes the list and articles of a board again from nest.svc.
static bof_error_t
rebuild(const char *community)
{
    svcmsg_t m = of_community(community);

    svcmsg_add_int(&m, "rebuild", 1);
    if (ask_community("BBS_SYNC_DIR", community, &m, NULL,
                      NEST_SLOW_TIMEOUT_MS) == 0)
        return BOF_OK;
    return strcmp(svc_error, "couldnt_find_community") == 0 ?
        BOF_ERR_COULDNT_FIND_COMMUNITY : BOF_ERR_COULDNT_UPDATE_COMMUNITY;
}

static bof_error_t
nest_merge_communities(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                     const bof_bbs_merge_communities_t *req,
                     bof_bbs_merge_communities_response_t *out)
{
    svcmsg_t r, m = of_community(req->from);
    char what[BOF_COMMUNITY_NAME_MAX * 2 + 1];
    int moved, collisions;

    add_text(&m, "to_community_name", req->to);
    snprintf(what, sizeof(what), "%s %s", req->from, req->to);
    if (ask_community("BBS_MERGE_COMMUNITY", what, &m, &r,
                      NEST_SLOW_TIMEOUT_MS) < 0)
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    moved = (int)svcmsg_get_int(&r, "moved", 0);
    collisions = (int)svcmsg_get_int(&r, "collisions", 0);
    svcmsg_free(&r);
    // nest.svc has them; the cache of both boards is made again (what fails
    // is logged, and sync-dir makes it later).
    rebuild(req->to);
    rebuild(req->from);
    if (out) {
        out->moved = moved;
        out->collisions = collisions;
    }
    return BOF_OK;
}

static bof_error_t
nest_rebuild_community(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                     const bof_bbs_rebuild_community_t *req,
                     bof_bbs_rebuild_community_response_t *out)
{
    if (out)
        out->in_background = 0;
    return rebuild(req->community);
}

// --------------------------------------------------------------------------
// The modlog and the reports (moderation.db of nest.svc)

static void
modlog_failed(const char *community)
{
    time4_t now = time4(NULL);
    file_appendf(BOF_STORAGE_LOG, "%s nest modlog %s: only in the files\n",
                 Cdatelite4(&now), community);
}

// Keeps the record in nest.svc, then appends it to the files: the public
// modlog that moderators edit, and the audit record, its cache. A record
// that nest.svc did not take is still appended (and logged).
static int
nest_write_modlog(void *ctx GCC_UNUSED, const char *community,
                  const bof_actor_t *actor, const char *reason,
                  int reason_audit_only, const bof_modlog_t *m)
{
    char *msg, *amsg;
    int hidden, ok;

    if (!community || !*community || !actor || !m)
        return -1;
    if (bof_modlog_format(actor, reason, reason_audit_only, m, &msg,
                          &amsg) < 0)
        return -1;
    reason_audit_only |= m->reason_audit_only;
    hidden = actor->bbs_hidden_in_audit;
    // The reason of an action also in the police log, and who did what
    // the audit record hides, are only in the texts that keep them.
    svcmsg_t r = of_community(community);
    add_text(&r, "kind", m->bbs_kind);
    add_text(&r, "bbs_post_file", m->bbs_post_file);
    svcmsg_add_int(&r, "bbs_floor", m->bbs_floor);
    if (!hidden) {
        add_text(&r, "mod_person_name", actor->name);
        add_u64(&r, "mod_person_id", uid(actor));
        add_text(&r, "bbs_from", actor->from);
    }
    add_text(&r, "bbs_mod_role", actor->bbs_role);
    svcmsg_add_int(&r, "bbs_undo", m->bbs_undo ? 1 : 0);
    add_text(&r, "other_person_name", m->bbs_other_person);
    add_text(&r, "bbs_action", m->action);
    if (!reason_audit_only)
        add_text(&r, "reason", reason);
    add_text(&r, "bbs_text", msg);
    add_text(&r, "bbs_audit_text", amsg);
    ok = ask("BBS_CREATE_MODLOG", &r, NULL) == 0;
    if (!ok)
        modlog_failed(community);
    bof_site_append_log(BOF_LOG_MODLOG, community, msg, amsg);
    free(msg);
    free(amsg);
    return ok ? 0 : -1;
}

static int
nest_note_modlog_edit(void *ctx GCC_UNUSED, const char *community,
                      const bof_actor_t *actor)
{
    char *rec;
    int ok;

    if (!community || !*community || !actor ||
        !(rec = bof_modlog_edit_record(actor)))
        return -1;
    svcmsg_t r = of_community(community);
    add_text(&r, "kind", "bbs_edit_modlog");
    add_text(&r, "mod_person_name", actor->name);
    add_u64(&r, "mod_person_id", uid(actor));
    add_text(&r, "bbs_mod_role", actor->bbs_role);
    add_text(&r, "bbs_action", bof_str_modlog_edited);
    add_text(&r, "bbs_audit_text", rec);
    add_text(&r, "bbs_from", actor->from);
    ok = ask("BBS_CREATE_MODLOG", &r, NULL) == 0;
    if (!ok)
        modlog_failed(community);
    bof_site_append_log(BOF_LOG_MODLOG, community, NULL, rec);
    free(rec);
    return ok ? 0 : -1;
}

// Reads a report; 0 if it is none.
static int
take_report(const svcmsg_t *m, bof_report_t *r)
{
    memset(r, 0, sizeof(*r));
    r->type = (int)svcmsg_get_int(m, "bbs_report_type", 0);
    r->id = (int)svcmsg_get_int(m, "report_id", 0);
    r->published = svcmsg_get_int(m, "published_at", 0);
    r->updated = svcmsg_get_int(m, "updated_at", 0);
    r->resolved = (int)svcmsg_get_int(m, "resolved", 0);
    r->bbs_floor = (int)svcmsg_get_int(m, "bbs_floor", 0);
    r->violates_instance_rules =
        (int)svcmsg_get_int(m, "violates_instance_rules", 0);
    r->bbs_size = svcmsg_get_int(m, "bbs_size", 0);
    r->bbs_hash = get_u64(m, "bbs_hash");
    get_text(m, "creator_name", r->creator, sizeof(r->creator));
    get_text(m, "resolver_name", r->resolver, sizeof(r->resolver));
    strlcpy(r->bbs_community, text_of(m, "community_name"),
            sizeof(r->bbs_community));
    strlcpy(r->bbs_post_file, text_of(m, "bbs_post_file"),
            sizeof(r->bbs_post_file));
    get_text(m, "original_post_name", r->original_post_name,
             sizeof(r->original_post_name));
    get_text(m, "original_comment_text", r->original_comment_text,
             sizeof(r->original_comment_text));
    to_spaces(r->original_comment_text, "\t\r\n");
    get_text(m, "reason", r->reason, sizeof(r->reason));
    r->bbs_line_from = (int)svcmsg_get_int(m, "bbs_line_from", 0);
    r->bbs_line_to = (int)svcmsg_get_int(m, "bbs_line_to", 0);
    get_text(m, "original_post_body", r->original_post_body,
             sizeof(r->original_post_body));
    return r->id > 0;
}

// Sends a command that replies with a report, to out (or NULL); 1 if OK.
static int
ask_report(const char *cmd, svcmsg_t *m, bof_report_t *out)
{
    bof_report_t report;
    svcmsg_t r;

    if (ask(cmd, m, &r) < 0)
        return 0;
    int ok = take_report(&r, &report);
    svcmsg_free(&r);
    if (ok && out)
        *out = report;
    return ok;
}

static bof_error_t
nest_create_report(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                   const bof_create_report_t *req, bof_report_t *out)
{
    const bof_post_ref_t *post = &req->post;
    int comment = req->bbs_floor > 0;
    int64_t modified = 0;

    if (!valid(post) || !actor || !actor->name || !*actor->name ||
        !req->reason || !*req->reason || req->bbs_floor < 0 ||
        (comment && !req->bbs_comment_text))
        return BOF_ERR_INVALID_BODY_FIELD;
    // The post as reported, by the version of its content in nest.svc
    // (as nest_post_version_matches() tells it).
    if (!fetch_body(post, NULL, &modified, NULL))
        return BOF_ERR_COULDNT_FIND_POST;

    svcmsg_t m = of_post(post);
    add_actor(&m, "creator", actor);
    svcmsg_add_int(&m, "violates_instance_rules",
                   req->violates_instance_rules ? 1 : 0);
    svcmsg_add_int(&m, "bbs_hash", modified);
    svcmsg_add_int(&m, "rate_max", BOF_REPORT_RATE_MAX);
    svcmsg_add_int(&m, "rate_window", BOF_REPORT_RATE_WINDOW);
    add_text(&m, "original_post_name", post->bbs_header->name);
    add_text(&m, "reason", req->reason);
    if (comment) {
        svcmsg_add_int(&m, "bbs_floor", req->bbs_floor);
        add_text(&m, "original_comment_text", req->bbs_comment_text);
    } else if (req->bbs_line_from > 0 &&
               req->bbs_line_to >= req->bbs_line_from) {
        svcmsg_add_int(&m, "bbs_line_from", req->bbs_line_from);
        svcmsg_add_int(&m, "bbs_line_to", req->bbs_line_to);
        add_text(&m, "original_post_body", req->bbs_lines);
    }
    if (ask_report(comment ? "CREATE_COMMENT_REPORT" : "CREATE_POST_REPORT",
                   &m, out))
        return BOF_OK;
    return strcmp(svc_error, "bbs_already_reported") == 0 ?
        BOF_ERR_BBS_ALREADY_REPORTED :
        strcmp(svc_error, "rate_limit_error") == 0 ? BOF_ERR_RATE_LIMITED :
        BOF_ERR_COULDNT_CREATE_REPORT;
}

static bof_error_t
nest_resolve_report(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                    const bof_resolve_report_t *req, bof_report_t *out)
{
    if (!req->community || req->report_id <= 0 || !actor || !actor->name ||
        (req->type != BOF_REPORT_POST && req->type != BOF_REPORT_COMMENT))
        return BOF_ERR_INVALID_BODY_FIELD;
    svcmsg_t m = of_community(req->community);
    svcmsg_add_int(&m, "report_id", req->report_id);
    svcmsg_add_int(&m, "resolved", req->resolved ? 1 : 0);
    add_text(&m, "person_name", actor->name);
    return ask_report(req->type == BOF_REPORT_COMMENT ?
                      "RESOLVE_COMMENT_REPORT" : "RESOLVE_POST_REPORT", &m,
                      out) ? BOF_OK : BOF_ERR_COULDNT_RESOLVE_REPORT;
}

static bof_error_t
nest_resolve_item_reports(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                          const bof_bbs_resolve_item_reports_t *req,
                          int *count)
{
    if (count)
        *count = 0;
    if (!req->community || !req->bbs_post_file || !actor || !actor->name)
        return BOF_ERR_INVALID_BODY_FIELD;
    svcmsg_t r, m = of_file(req->community, req->bbs_post_file);
    if (req->bbs_ncomments > 0)
        add_floors(&m, req->bbs_comments, req->bbs_ncomments);
    else
        svcmsg_add_int(&m, "bbs_floor", MAX(req->bbs_floor, 0));
    svcmsg_add_int(&m, "resolved", req->resolved ? 1 : 0);
    add_text(&m, "person_name", actor->name);
    if (ask("BBS_RESOLVE_ITEM_REPORTS", &m, &r) < 0)
        return BOF_ERR_COULDNT_RESOLVE_REPORT;
    if (count)
        *count = (int)svcmsg_get_int(&r, "count", 0);
    svcmsg_free(&r);
    return BOF_OK;
}

// The ban in nest.svc, which writes muted/b_<board> in the home of the
// person itself (its cache).
static bof_error_t
nest_ban_from_community(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                        const bof_ban_from_community_t *req)
{
    svcmsg_t m = of_community(req->community);

    add_text(&m, "person_name", req->person.name);
    add_u64(&m, "person_id", nest_person(req->person.bbs_local_user));
    svcmsg_add_int(&m, "ban", req->ban ? 1 : 0);
    svcmsg_add_int(&m, "expires_at", req->ban ? req->expires : 0);
    add_text(&m, "mod_person_name", who(actor));
    add_text(&m, "reason", req->reason);
    return ask("BAN_FROM_COMMUNITY", &m, NULL) < 0 ?
        BOF_ERR_COULDNT_UPDATE_COMMUNITY : BOF_OK;
}

static bof_error_t
nest_list_reports(void *ctx GCC_UNUSED, const bof_list_reports_t *req,
                  bof_list_reports_response_t *out)
{
    svcmsg_t r, m, item;
    size_t pos = 0;

    out->count = 0;
    out->bbs_unresolved = 0;
    if (!out->reports || req->limit <= 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    m = of_community(req->community);
    svcmsg_add_int(&m, "unresolved_only", req->unresolved_only ? 1 : 0);
    svcmsg_add_int(&m, "limit", req->limit);
    if (ask("BBS_LIST_REPORTS", &m, &r) < 0)
        return BOF_ERR_UNKNOWN;
    while (out->count < req->limit &&
           next_item(&r, "bbs_report_type", &pos, &item))
        if (take_report(&item, &out->reports[out->count]))
            out->count++;
    out->bbs_unresolved = (int)svcmsg_get_int(&r, "unresolved", 0);
    svcmsg_free(&r);
    return BOF_OK;
}

// Reads a record of the modlog; 0 if it is none.
static int
take_modlog(const svcmsg_t *m, bof_modlog_entry_t *e)
{
    memset(e, 0, sizeof(*e));
    e->id = svcmsg_get_int(m, "id", 0);
    strlcpy(e->kind, text_of(m, "kind"), sizeof(e->kind));
    e->published = svcmsg_get_int(m, "published_at", 0);
    strlcpy(e->bbs_community, text_of(m, "community_name"),
            sizeof(e->bbs_community));
    e->bbs_undo = (int)svcmsg_get_int(m, "bbs_undo", 0);
    e->mod_person_id = get_u64(m, "mod_person_id");
    get_text(m, "mod_person_name", e->mod_person_name,
             sizeof(e->mod_person_name));
    get_text(m, "bbs_mod_role", e->bbs_mod_role, sizeof(e->bbs_mod_role));
    get_text(m, "other_person_name", e->other_person_name,
             sizeof(e->other_person_name));
    e->post_id = (bof_post_id_t)svcmsg_get_int(m, "post_id", 0);
    e->comment_id = svcmsg_get_int(m, "comment_id", 0);
    get_text(m, "bbs_action", e->bbs_action, sizeof(e->bbs_action));
    get_text(m, "reason", e->reason, sizeof(e->reason));
    get_text(m, "bbs_text", e->bbs_text, sizeof(e->bbs_text));
    get_text(m, "bbs_audit_text", e->bbs_audit_text,
             sizeof(e->bbs_audit_text));
    strlcpy(e->bbs_from, text_of(m, "bbs_from"), sizeof(e->bbs_from));
    e->expires = svcmsg_get_int(m, "expires_at", 0);
    return e->id > 0;
}

// Whether s is a name (or NULL).
static int
is_name(const char *s)
{
    return !s || (*s && !strpbrk(s, " \t\r\n"));
}

static bof_error_t
nest_get_modlog(void *ctx GCC_UNUSED, const bof_get_modlog_t *req,
                bof_get_modlog_response_t *out)
{
    svcmsg_t r, m, item;
    size_t pos = 0;

    if (!is_name(req->type_) || !is_name(req->bbs_other_person))
        return BOF_ERR_INVALID_BODY_FIELD;
    m = of_community(req->community);
    add_text(&m, "kind", req->type_);
    add_u64(&m, "mod_person_id", req->mod_person_id);
    add_text(&m, "other_person_name", req->bbs_other_person);
    svcmsg_add_int(&m, "post_id", MAX(req->post_id, 0));
    svcmsg_add_int(&m, "comment_id", MAX(req->comment_id, 0));
    svcmsg_add_int(&m, "before_id", MAX(req->bbs_before_id, 0));
    svcmsg_add_int(&m, "limit", req->limit);
    svcmsg_add_int(&m, "audit", req->bbs_audit ? 1 : 0);
    if (ask("GET_MODLOG", &m, &r) < 0)
        return strcmp(svc_error, "couldnt_find_community") == 0 ?
            BOF_ERR_COULDNT_FIND_COMMUNITY : BOF_ERR_UNKNOWN;
    while (out->count < req->limit && next_item(&r, "id", &pos, &item))
        if (take_modlog(&item, &out->entries[out->count]))
            out->count++;
    svcmsg_free(&r);
    return BOF_OK;
}

static int
nest_take_community_locked(void *ctx GCC_UNUSED)
{
    int locked = community_locked;

    community_locked = 0;
    return locked;
}

static bof_error_t
nest_get_posts(void *ctx GCC_UNUSED, const bof_get_posts_t *req,
               bof_get_posts_response_t *out)
{
    return FILES->community->get_posts(NULL, req, out);
}

static bof_error_t
nest_get_post(void *ctx GCC_UNUSED, const bof_get_post_t *req,
              bof_get_post_response_t *out)
{
    return FILES->community->get_post(NULL, req, out);
}

const bof_community_ops_t bof_community_nest = {
    .name = "nest",
    .bbs_lists_files = 1,
    .create_post = nest_create_post,
    .edit_post = nest_edit_post,
    .delete_post = nest_delete_post,
    .remove_post = nest_remove_post,
    .remove_posts = nest_remove_posts,
    .purge_posts = nest_purge_posts,
    .restore_post = nest_restore_post,
    .hide_post = nest_hide_post,
    .feature_post = nest_feature_post,
    .set_post_modes = nest_set_post_modes,
    .reset_post_score = nest_reset_post_score,
    .mask_post = nest_mask_post,
    .remove_crosspost = nest_remove_crosspost,
    .create_post_like = nest_create_post_like,
    .create_comment = nest_create_comment,
    .edit_comment = nest_edit_comment,
    .delete_comment = nest_delete_comment,
    .remove_comment = nest_remove_comment,
    .remove_comments = nest_remove_comments,
    // moderation.db of nest.svc; the modlog files are its cache, and the
    // public one is what moderators edit.
    .create_report = nest_create_report,
    .resolve_report = nest_resolve_report,
    .resolve_item_reports = nest_resolve_item_reports,
    .ban_from_community = nest_ban_from_community,
    .write_modlog = nest_write_modlog,
    .note_modlog_edit = nest_note_modlog_edit,
    .bbs_get_ban_expires = nest_get_ban_expires,
    .list_reports = nest_list_reports,
    .get_modlog = nest_get_modlog,
    .list_post_likes = nest_list_post_likes,
    .list_crossposts = nest_list_crossposts,
    .get_crosspost_parent = nest_get_crosspost_parent,
    .check_crosspost = nest_check_crosspost,
    // Read from the cache.
    .get_posts = nest_get_posts,
    .get_post = nest_get_post,
    .get_post_body = nest_get_post_body,
    .get_comments = nest_get_comments,
    .get_comment_revisions = nest_get_comment_revisions,
    .post_version_matches = nest_post_version_matches,
    .refresh_post = nest_refresh_post,
    // IDs from nest.svc; a key found where it is now in the cache.
    .get_post_id = nest_get_post_id,
    .get_post_key = nest_get_post_key,
    .find_post = nest_find_post,
    .get_community_id = nest_get_community_id,
    .get_post_revisions = nest_get_post_revisions,
    .get_post_revision_file = nest_get_post_revision_file,
    .list_post_revisions = nest_list_post_revisions,
    // The recycle bin is the time capsule of the cache.
    .list_archived_posts = nest_list_archived_posts,
    .get_archive_years = nest_get_archive_years,
    .edit_community = nest_edit_community,
    .create_community = nest_create_community,
    .remove_community = nest_remove_community,
    .rename_community = nest_rename_community,
    .merge_communities = nest_merge_communities,
    .rebuild_community = nest_rebuild_community,
    .create_community_link = nest_create_community_link,
    .delete_community_link = nest_delete_community_link,
    .remove_community_links = nest_remove_community_links,
    .bbs_take_community_locked = nest_take_community_locked,
};
