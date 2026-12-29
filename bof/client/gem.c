/*
 * gem.c - the client of gem.svc (bof/service/gem/README.md): one command per
 * connection, as messages of svcmsg.h. See bof/include/gem_svc.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "client_int.h"
#include "gem_svc.h"
#include "svcmsg.h"

#define GEM_TIMEOUT_MS  (5000)
#define GEM_SLOW_TIMEOUT_MS  (120000)  /* EXPORT, IMPORT: a whole area */

static const char *last_error = svc_nothing;  // "<name> [detail]", only read right after the failed call
static const char *gem_socket = GET_SVC_SOCKET(gem);

void
gem_set_socket(const char *path)
{
    gem_socket = path ? path : GET_SVC_SOCKET(gem);
}

const char *
gem_last_error(void)
{
    return last_error;
}

int
gem_last_error_is(const char *code)
{
    size_t n = strlen(code);
    return strncmp(last_error, code, n) == 0 &&
           (last_error[n] == '\0' || last_error[n] == ' ');
}

static int
fail(const char *error, const char *detail)
{
    char buf[SVC_KEPT_SIZE];

    snprintf(buf, sizeof(buf), "%s%s%s", error,
             *detail ? " " : "", detail);
    svc_keep(&last_error, buf);
    return -1;
}

// --------------------------------------------------------------------------
// IPC

// Sends a command with the fields of m (freed). The reply goes to reply (to
// free; NULL: dropped). Returns 0, or -1 with the reason in last_error.
static int
ask_for(const char *cmd, svcmsg_t *m, svcmsg_t *reply, int timeout_ms)
{
    char head[16];
    svcmsg_t r;

    if (svcmsg_call(gem_socket, cmd, m, head, sizeof(head), &r,
                    timeout_ms) < 0)
        return fail(GEM_ERR_UNAVAILABLE, "no reply from gem.svc");
    if (strcmp(head, "OK") != 0) {
        const char *e = svcmsg_get(&r, "error", NULL);
        const char *why = svcmsg_get(&r, "message", NULL);
        fail(e && *e ? e : GEM_ERR_UNAVAILABLE, why ? why : "");
        svcmsg_free(&r);
        return -1;
    }
    svc_keep(&last_error, "");
    if (reply)
        *reply = r;
    else
        svcmsg_free(&r);
    return 0;
}

static int
ask(const char *cmd, svcmsg_t *m, svcmsg_t *reply)
{
    return ask_for(cmd, m, reply, GEM_TIMEOUT_MS);
}

static void
add_str(svcmsg_t *m, const char *key, const char *value)
{
    svcmsg_add_str(m, key, value ? value : "");
}

static svcmsg_t
of_area(const char *root)
{
    svcmsg_t m = { 0 };
    add_str(&m, "bbs_gem_area", root);
    return m;
}

static svcmsg_t
of_dir(const char *root, const char *sub)
{
    svcmsg_t m = of_area(root);
    add_str(&m, "bbs_path", sub);
    return m;
}

static svcmsg_t
of_entry(const char *root, const char *sub, int idx, const char *name)
{
    svcmsg_t m = of_dir(root, sub);
    svcmsg_add_int(&m, "bbs_index", idx);
    add_str(&m, "bbs_gem_file", name);
    return m;
}

// An entry of the trash of root.
static svcmsg_t
of_deleted(const char *root, const char *name)
{
    svcmsg_t m = of_area(root);
    add_str(&m, "bbs_gem_file", name);
    return m;
}

static int
kind_of(const char *name)
{
    static const char *const names[] = {
        [GEM_KIND_FILE] = "file", [GEM_KIND_DIR] = "dir",
        [GEM_KIND_LINK] = "link", [GEM_KIND_MISSING] = "missing",
        [GEM_KIND_INDEX] = "index",
    };
    for (int i = GEM_KIND_FILE; i < (int)ARRAY_SIZE(names); i++)
        if (strcmp(names[i], name) == 0)
            return i;
    return 0;
}

// The entry at *pos, a field "kind" and those after it, into out, its texts
// in the memory encoding. *pos moves to the next one. Returns 0 if none is
// left.
static int
next_entry(const svcmsg_t *r, size_t *pos, gem_entry_t *out)
{
    const char *key, *v;
    bof_post_t *h = &out->header;
    size_t at = *pos;
    int found = 0;

    memset(out, 0, sizeof(*out));
    for (; (v = svcmsg_next(r, &at, &key, NULL)); *pos = at) {
        if (strcmp(key, "kind") == 0) {
            if (found++)
                break;
            out->kind = kind_of(v);
        } else if (!found)
            continue;
        else if (strcmp(key, "bbs_gem_file") == 0)
            strlcpy(h->bbs_post_file, v, sizeof(h->bbs_post_file));
        else if (strcmp(key, "name") == 0)
            strlcpy(h->name, v, sizeof(h->name));
        else if (strcmp(key, "creator_name") == 0)
            strlcpy(h->creator_name, v, sizeof(h->creator_name));
        else if (strcmp(key, "bbs_date") == 0)
            strlcpy(h->bbs_date, v, sizeof(h->bbs_date));
        else if (strcmp(key, "updated_at") == 0)
            h->updated_at = strtoll(v, NULL, 10);
        else if (strcmp(key, "bbs_money") == 0)
            h->bbs_money = (int)strtoul(v, NULL, 10);
        else if (strcmp(key, "bbs_modes") == 0)
            h->bbs_modes = strtoul(v, NULL, 10);
        else if (strcmp(key, "upvotes") == 0)
            h->upvotes = atoi(v);
        else if (strcmp(key, "downvotes") == 0)
            h->downvotes = atoi(v);
        else if (strcmp(key, "comments") == 0)
            h->comments = atoi(v);
        else if (strcmp(key, "bbs_nodes") == 0)
            out->nodes = strtoul(v, NULL, 10);
        else if (strcmp(key, "bbs_bytes") == 0)
            out->bytes = strtoull(v, NULL, 10);
        else if (strcmp(key, "bbs_changed_at") == 0)
            out->mtime = strtoll(v, NULL, 10);
    }
    return found > 0;
}

// Sends a command that replies with an entry, to out (or NULL). Returns its
// index, or -1.
static int
ask_entry(const char *cmd, svcmsg_t *m, gem_entry_t *out)
{
    svcmsg_t r;
    gem_entry_t e;
    size_t pos = 0;

    if (ask(cmd, m, &r) < 0)
        return -1;
    int at = (int)svcmsg_get_int(&r, "bbs_index", 0);
    if (!next_entry(&r, &pos, out ? out : &e))
        at = fail(GEM_ERR_UNAVAILABLE, "bad reply");
    svcmsg_free(&r);
    return at;
}

static int16_t
clamp_int16(int v)
{
    return v < INT16_MIN ? INT16_MIN : v > INT16_MAX ? INT16_MAX : v;
}

// The fields of a new or changed entry.
static void
add_header(svcmsg_t *m, const bof_post_t *h)
{
    char name[sizeof(h->bbs_post_file)];

    strlcpy(name, h->bbs_post_file, sizeof(name));
    svcmsg_add_str(m, "new_gem_file", name);
    svcmsg_add_str(m, "name", h->name);
    svcmsg_add_str(m, "creator_name", h->creator_name);
    svcmsg_add_str(m, "bbs_date", h->bbs_date);
    svcmsg_add_int(m, "updated_at", h->updated_at);
    svcmsg_add_int(m, "bbs_money", (uint32_t)h->bbs_money);
    svcmsg_add_int(m, "bbs_modes", (uint16_t)h->bbs_modes);
    svcmsg_add_int(m, "upvotes", clamp_int16(h->upvotes));
    svcmsg_add_int(m, "downvotes", clamp_int16(h->downvotes));
    svcmsg_add_int(m, "comments", (uint16_t)h->comments);
}

// Adds a content of the storage encoding. Returns 0, or -1 (m freed).
static int
add_content(svcmsg_t *m, const void *data, size_t len)
{
    char *body = malloc(len * 4 + 1);

    if (!body) {
        svcmsg_free(m);
        return fail(GEM_ERR_UNAVAILABLE, "out of memory");
    }
    STORAGE_TO_SERVICE_N(data ? data : "", len, body, len * 4 + 1);
    svcmsg_add_str(m, "content", body);
    free(body);
    return 0;
}

static void
take_totals(const svcmsg_t *r, gem_totals_t *t)
{
    t->files = svcmsg_get_int(r, "files", 0);
    t->dirs = svcmsg_get_int(r, "dirs", 0);
    t->links = svcmsg_get_int(r, "links", 0);
    t->missing = svcmsg_get_int(r, "missing", 0);
    t->bytes = svcmsg_get_int(r, "bytes", 0);
    t->depth = svcmsg_get_int(r, "depth", 0);
}

// --------------------------------------------------------------------------
// Calls

// Asks for a directory. Returns 1, or 0 if its area is not made yet, which is
// empty (r has nothing to free), or -1.
static int
ask_list(const char *root, const char *sub, int offset, int limit,
         const char *role, svcmsg_t *r, gem_totals_t *totals)
{
    svcmsg_t m = of_dir(root, sub);

    svcmsg_add_int(&m, "offset", offset);
    svcmsg_add_int(&m, "limit", limit);
    if (role)
        svcmsg_add_str(&m, "role", role);
    if (totals)
        memset(totals, 0, sizeof(*totals));
    if (ask("BBS_GET_GEMS", &m, r) < 0)
        return gem_last_error_is(GEM_ERR_NO_ROOT) && (!sub || !*sub) ? 0 : -1;
    if (totals)
        take_totals(r, totals);
    return 1;
}

int
gem_list(const char *root, const char *sub, int offset, int limit,
         gem_entry_t *out, int *count, gem_totals_t *totals)
{
    svcmsg_t r;
    gem_entry_t e;
    size_t pos = 0;
    int n = 0;

    if (count)
        *count = 0;
    int ret = ask_list(root, sub, offset, limit, NULL, &r, totals);
    if (ret <= 0)
        return ret;
    if (count)
        *count = (int)svcmsg_get_int(&r, "total", 0);
    while ((limit < 0 || n < limit) && next_entry(&r, &pos, out ? &out[n] : &e))
        n++;
    svcmsg_free(&r);
    return n;
}

int
gem_list_all(const char *root, const char *sub, const char *role,
             gem_entry_t **out, gem_totals_t *totals)
{
    svcmsg_t r;
    size_t pos = 0;
    int n = 0;

    *out = NULL;
    int ret = ask_list(root, sub, 0, -1, role, &r, totals);
    if (ret <= 0)
        return ret;
    int64_t total = svcmsg_get_int(&r, "total", 0);
    if (total > 0 && !(*out = calloc(total, sizeof(gem_entry_t)))) {
        svcmsg_free(&r);
        return fail(GEM_ERR_UNAVAILABLE, "out of memory");
    }
    while (n < total && next_entry(&r, &pos, &(*out)[n]))
        n++;
    svcmsg_free(&r);
    return n;
}

int
gem_entry(const char *root, const char *sub, int idx, const char *name,
          gem_entry_t *out, int *index, char *target, size_t targetsz)
{
    svcmsg_t r, m = of_entry(root, sub, idx, name);
    size_t pos = 0;

    if (ask("BBS_GET_GEM", &m, &r) < 0)
        return -1;
    if (index)
        *index = (int)svcmsg_get_int(&r, "bbs_index", 0);
    if (target && targetsz) {
        const char *t = svcmsg_get(&r, "bbs_target", NULL);
        strlcpy(target, t ? t : "", targetsz);
    }
    int ok = !out || next_entry(&r, &pos, out);
    svcmsg_free(&r);
    return ok ? 0 : fail(GEM_ERR_UNAVAILABLE, "bad reply");
}

char *
gem_get(const char *root, const char *sub, int idx, const char *name,
        size_t *len)
{
    return gem_get_as(root, sub, idx, name, NULL, len, NULL);
}

char *
gem_get_as(const char *root, const char *sub, int idx, const char *name,
           const char *role, size_t *len, int64_t *mtime)
{
    svcmsg_t r, m = of_entry(root, sub, idx, name);
    char *out;
    size_t n = 0;

    if (role)
        svcmsg_add_str(&m, "role", role);
    if (ask("BBS_GET_GEM_CONTENT", &m, &r) < 0)
        return NULL;
    if (mtime)
        *mtime = svcmsg_get_int(&r, "bbs_changed_at", 0);
    // From UTF-8, as the file would be (escapes back to their bytes).
    const char *data = svcmsg_get(&r, "content", &n);
    if (!(out = malloc(n + 1)))
        fail(GEM_ERR_UNAVAILABLE, "out of memory");
    else {
        SERVICE_TO_STORAGE_N(data ? data : "", n, out, n + 1);
        if (len)
            *len = strlen(out);
    }
    svcmsg_free(&r);
    return out;
}

static int
write_file(const char *fpath, const char *data, size_t len)
{
    int fd = open(fpath, O_WRONLY | O_CREAT | O_TRUNC, 0644);
    int ok = fd >= 0 && (len == 0 || towrite(fd, data, len) == (int)len);

    if (fd >= 0)
        close(fd);
    return ok ? 0 : fail(GEM_ERR_UNAVAILABLE, "cannot write the file");
}

int
gem_get_to_file(const char *root, const char *sub, int idx, const char *name,
                const char *fpath)
{
    size_t len;
    char *data = gem_get(root, sub, idx, name, &len);

    if (!data)
        return -1;
    int ret = write_file(fpath, data, len);
    free(data);
    return ret;
}

int
gem_get_cached(const char *root, const char *sub, int idx, const char *name,
               const char *fpath, char *out, size_t outsz)
{
    svcmsg_t r, m = of_entry(root, sub, idx, name);
    size_t n = 0;
    int ret;

    if (ask("BBS_GET_CACHED_GEM", &m, &r) < 0)
        return -1;
    const char *path = svcmsg_get(&r, "path", NULL);
    int there = path && strlen(path) < outsz && access(path, R_OK) == 0;
    if (there)
        strlcpy(out, path, outsz);
    if (path)
        // Removed since (the cache was full): read as gem_get().
        ret = there ? 1 : gem_get_to_file(root, sub, idx, name, fpath);
    else {
        const char *data = svcmsg_get(&r, "content", &n);
        ret = write_file(fpath, data ? data : "", n);
    }
    svcmsg_free(&r);
    if (ret == 0)
        strlcpy(out, fpath, outsz);
    return ret;
}

int
gem_add(int kind, const char *root, const char *sub, int pos,
        const bof_post_t *h, const void *data, size_t len, gem_entry_t *out)
{
    svcmsg_t m = of_dir(root, sub);

    svcmsg_add_str(&m, "kind", kind == GEM_KIND_DIR ? "dir" : "file");
    svcmsg_add_int(&m, "pos", pos);
    add_header(&m, h);
    if (data && add_content(&m, data, len) < 0)
        return -1;
    return ask_entry("BBS_CREATE_GEM", &m, out);
}

// The content of fpath, to free(); NULL if it cannot be read.
static char *
slurp(const char *fpath, size_t *len)
{
    struct stat st;
    char *data;
    int fd = open(fpath, O_RDONLY);

    if (fd < 0 || fstat(fd, &st) < 0 || !(data = malloc(st.st_size + 1))) {
        if (fd >= 0)
            close(fd);
        fail(GEM_ERR_UNAVAILABLE, "cannot read the file");
        return NULL;
    }
    if (st.st_size && toread(fd, data, st.st_size) != st.st_size) {
        close(fd);
        free(data);
        fail(GEM_ERR_UNAVAILABLE, "cannot read the file");
        return NULL;
    }
    close(fd);
    data[st.st_size] = '\0';
    *len = st.st_size;
    return data;
}

int
gem_add_file(const char *root, const char *sub, int pos, const bof_post_t *h,
             const char *fpath, gem_entry_t *out)
{
    size_t len;
    char *data = slurp(fpath, &len);
    int at;

    if (!data)
        return -1;
    at = gem_add(GEM_KIND_FILE, root, sub, pos, h, data, len, out);
    free(data);
    return at;
}

int
gem_set_header(const char *root, const char *sub, int idx, const char *name,
               const bof_post_t *h, gem_entry_t *out)
{
    svcmsg_t m = of_entry(root, sub, idx, name);
    add_header(&m, h);
    return ask_entry("BBS_EDIT_GEM", &m, out) < 0 ? -1 : 0;
}

int
gem_put(const char *root, const char *sub, int idx, const char *name,
        const void *data, size_t len)
{
    svcmsg_t m = of_entry(root, sub, idx, name);
    if (add_content(&m, data, len) < 0)
        return -1;
    return ask("BBS_SET_GEM_CONTENT", &m, NULL);
}

int
gem_put_file(const char *root, const char *sub, int idx, const char *name,
             const char *fpath)
{
    size_t len;
    char *data = slurp(fpath, &len);
    int rv;

    if (!data)
        return -1;
    rv = gem_put(root, sub, idx, name, data, len);
    free(data);
    return rv;
}

int
gem_remove(const char *root, const char *sub, int idx, const char *name)
{
    svcmsg_t m = of_entry(root, sub, idx, name);
    return ask("BBS_REMOVE_GEM", &m, NULL);
}

int
gem_is_trash(const char *root)
{
    return strncmp(root, GEM_TRASH_PREFIX, strlen(GEM_TRASH_PREFIX)) == 0;
}

int
gem_delete(const char *root, const char *sub, int idx, const char *name,
           const char *by)
{
    svcmsg_t m = of_entry(root, sub, idx, name);
    add_str(&m, "bbs_deleted_by", by);
    return ask("BBS_DELETE_GEM", &m, NULL);
}

// Sends a command that replies with a place: its directory goes to path (or
// NULL). Returns its index, or -1.
static int
ask_place(const char *cmd, svcmsg_t *m, char *path, size_t pathsz)
{
    svcmsg_t r;

    if (ask(cmd, m, &r) < 0)
        return -1;
    const char *p = svcmsg_get(&r, "bbs_path", NULL);
    if (path)
        strlcpy(path, p ? p : "", pathsz);
    int idx = (int)svcmsg_get_int(&r, "bbs_index", 0);
    svcmsg_free(&r);
    return idx;
}

int
gem_trash_from(const char *root, const char *name, char *path, size_t pathsz)
{
    svcmsg_t m = of_deleted(root, name);
    return ask_place("BBS_GET_DELETED_GEM", &m, path, pathsz);
}

int
gem_restore(const char *root, const char *name, char *path, size_t pathsz)
{
    svcmsg_t m = of_deleted(root, name);
    return ask_place("BBS_RESTORE_GEM", &m, path, pathsz);
}

int
gem_reorder(const char *root, const char *sub, int idx, const char *name,
            int to)
{
    svcmsg_t m = of_entry(root, sub, idx, name);
    svcmsg_add_int(&m, "pos", to);
    return ask_place("BBS_REORDER_GEM", &m, NULL, 0);
}

int
gem_copy(int move, const char *root, const char *sub, int idx,
         const char *name, const char *droot, const char *dsub, int pos,
         const bof_post_t *h, gem_entry_t *out)
{
    svcmsg_t m = of_entry(root, sub, idx, name);

    add_str(&m, "to_gem_area", droot);
    add_str(&m, "to_path", dsub);
    svcmsg_add_int(&m, "pos", pos);
    if (h)
        add_header(&m, h);
    return ask_entry(move ? "BBS_MOVE_GEM" : "BBS_COPY_GEM", &m, out);
}

char *
gem_index(const char *root, size_t *len)
{
    svcmsg_t r, m = of_area(root);
    size_t n = 0;
    char *out;

    if (ask("BBS_GET_GEM_INDEX", &m, &r) < 0)
        return NULL;
    const char *data = svcmsg_get(&r, "content", &n);
    if (!(out = malloc(n + 1)))
        fail(GEM_ERR_UNAVAILABLE, "out of memory");
    else {
        memcpy(out, data ? data : "", n);
        out[n] = '\0';
        if (len)
            *len = n;
    }
    svcmsg_free(&r);
    return out;
}

int
gem_stat(const char *root, gem_totals_t *t)
{
    svcmsg_t r, m = of_area(root);

    if (ask("BBS_STAT_GEM_AREA", &m, &r) < 0)
        return -1;
    if (t)
        take_totals(&r, t);
    svcmsg_free(&r);
    return 0;
}

static int
gem_root_exists(const char *root)
{
    return gem_stat(root, NULL) == 0;
}

int
gem_user_folder_exists(const char *userid)
{
    char root[GEM_ROOT_SIZE];
    snprintf(root, sizeof(root), "user:%s", userid);
    return gem_root_exists(root);
}

int
gem_roots(char (**out)[GEM_ROOT_SIZE])
{
    svcmsg_t r, m = { 0 };
    const char *key, *v;
    size_t pos;
    int n = 0, max = 0;

    *out = NULL;
    if (ask("BBS_GET_GEM_AREAS", &m, &r) < 0)
        return -1;
    for (pos = 0; svcmsg_next(&r, &pos, NULL, NULL);)
        max++;
    if (max && !(*out = malloc((size_t)max * GEM_ROOT_SIZE))) {
        svcmsg_free(&r);
        return fail(GEM_ERR_UNAVAILABLE, "out of memory");
    }
    for (pos = 0; (v = svcmsg_next(&r, &pos, &key, NULL));)
        if (strcmp(key, "bbs_gem_area") == 0)
            strlcpy((*out)[n++], v, GEM_ROOT_SIZE);
    svcmsg_free(&r);
    return n;
}

int
gem_root_create(const char *root)
{
    svcmsg_t m = of_area(root);
    return ask("BBS_CREATE_GEM_AREA", &m, NULL);
}

int
gem_root_delete(const char *root)
{
    svcmsg_t m = of_area(root);
    return ask("BBS_DELETE_GEM_AREA", &m, NULL);
}

int
gem_root_export(const char *root, const char *dir)
{
    svcmsg_t m = of_area(root);
    svcmsg_add_str(&m, "dir", dir);
    return ask_for("BBS_EXPORT_GEM_AREA", &m, NULL, GEM_SLOW_TIMEOUT_MS);
}

int
gem_root_import(const char *root)
{
    svcmsg_t m = of_area(root);
    return ask_for("BBS_IMPORT_GEM_AREA", &m, NULL, GEM_SLOW_TIMEOUT_MS);
}

int
gem_root_rename(const char *from, const char *to)
{
    svcmsg_t m = of_area(from);
    add_str(&m, "new_gem_area", to);
    return ask("BBS_RENAME_GEM_AREA", &m, NULL);
}
