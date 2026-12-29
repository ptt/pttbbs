/*
 * person.c - the client of person.svc (bof/service/person/README.md): one
 * command per connection, as messages of svcmsg.h. See
 * bof/include/person_svc.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "client_int.h"
#include "bof.h"
#include "svcmsg.h"

#define PERSON_TIMEOUT_MS  (5000)
// logind waits in its only thread: a stuck person.svc must not hold all.
#define PERSON_LOGIN_TIMEOUT_MS  (2000)

#define UNAVAILABLE "bbs_person_unavailable"

static const char *last_error = svc_nothing;
static int default_timeout_ms = PERSON_TIMEOUT_MS;
static int timeout_ms = PERSON_TIMEOUT_MS;
static const char *person_socket = BBSHOME "/run/person.svc.sock";

void
person_svc_set_timeout_ms(int ms)
{
    default_timeout_ms = timeout_ms = ms > 0 ? ms : PERSON_TIMEOUT_MS;
}

void
person_svc_set_socket(const char *path)
{
    person_socket = path ? path : BBSHOME "/run/person.svc.sock";
}

const char *
person_svc_last_error(void)
{
    return last_error;
}

static int
fail(const char *error)
{
    svc_keep(&last_error, error);
    return -1;
}

// Sends a command with the fields of m (freed). The reply goes to reply (to
// free; NULL: dropped). Returns 0, or -1 with the reason in last_error.
static int
call(const char *cmd, svcmsg_t *m, svcmsg_t *reply)
{
    char head[16];
    svcmsg_t r;

    if (reply)
        memset(reply, 0, sizeof(*reply));
    if (svcmsg_call(person_socket, cmd, m, head, sizeof(head), &r,
                    timeout_ms) < 0)
        return fail(UNAVAILABLE);
    if (strcmp(head, "OK") != 0) {
        const char *e = svcmsg_get(&r, "error", NULL);
        fail(e && *e ? e : UNAVAILABLE);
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

// Asked again once if no answer came.
static int
call_twice(const char *cmd, svcmsg_t *m, svcmsg_t *reply)
{
    svcmsg_t again = { .buf = malloc(m->len + 1), .len = m->len,
                       .cap = m->len + 1, .failed = m->failed };

    if (!again.buf)
        return call(cmd, m, reply);
    if (m->len)
        memcpy(again.buf, m->buf, m->len);
    int r = call(cmd, m, reply);
    if (r < 0 && strcmp(last_error, UNAVAILABLE) == 0)
        return call(cmd, &again, reply);
    explicit_bzero(again.buf, again.cap);
    svcmsg_free(&again);
    return r;
}

static svcmsg_t
of_person(uint32_t person_id)
{
    svcmsg_t m = { 0 };
    svcmsg_add_int(&m, "id", person_id);
    return m;
}

static void
add_str(svcmsg_t *m, const char *key, const char *value)
{
    svcmsg_add_str(m, key, value ? value : "");
}

// A request_id: person.svc answers one it has seen as it did, so that what is
// asked again is not done twice.
static void
add_request_id(svcmsg_t *m)
{
    static unsigned int seq;
    char id[48];

    snprintf(id, sizeof(id), "%d.%ld.%u", (int)getpid(), (long)time(NULL), ++seq);
    svcmsg_add_str(m, "request_id", id);
}

// The person ID in the field key of r (freed). Returns 0, or -1.
static int
take_id(svcmsg_t *r, const char *key, uint32_t *person_id)
{
    int64_t id = svcmsg_get_int(r, key, 0);

    svcmsg_free(r);
    if (id <= 0 || id > UINT32_MAX)
        return fail(UNAVAILABLE);
    *person_id = (uint32_t)id;
    return 0;
}

// --------------------------------------------------------------------------
// Accounts as fields (store.Account of person.svc)

typedef struct {
    const char *key;
    enum { STR, TEXT, INT } type;   // TEXT: as the records have it
    size_t off, size;
} field_t;

#define FIELD(key, type, f) \
    { key, type, offsetof(bof_bbs_account_t, f), \
      sizeof(((bof_bbs_account_t *)0)->f) }

static const field_t account_fields[] = {
    FIELD("id", INT, id),
    FIELD("name", STR, name),
    FIELD("published_at", INT, published_at),
    FIELD("bbs_userlevel", INT, bbs_perms),
    FIELD("bbs_role", INT, bbs_roles),
    FIELD("bbs_fhash", STR, bbs_fhash),
    FIELD("bbs_bhash", STR, bbs_bhash),
    FIELD("bbs_2fa", INT, bbs_2fa),
    FIELD("email", STR, email),
    FIELD("bbs_justify", TEXT, bbs_justify),
    FIELD("bbs_realname", TEXT, bbs_realname),
    FIELD("bbs_address", TEXT, bbs_address),
    FIELD("bbs_career", TEXT, bbs_career),
    FIELD("bbs_ua_version", INT, bbs_ua_version),
    FIELD("display_name", TEXT, display_name),
    FIELD("show_nsfw", INT, show_nsfw),
    FIELD("bbs_uflag", INT, bbs_uflag),
    FIELD("bbs_loginview", INT, bbs_loginview),
    FIELD("bbs_signature", INT, bbs_signature),
    FIELD("bbs_comment_theme", INT, bbs_comment_theme),
    FIELD("bbs_pager", INT, bbs_pager),
    FIELD("bbs_invisible", INT, bbs_invisible),
    FIELD("bbs_myangel", STR, bbs_myangel),
    FIELD("bbs_timesetangel", INT, bbs_timesetangel),
    FIELD("bbs_timeplayangel", INT, bbs_timeplayangel),
    FIELD("bbs_exmailbox", INT, bbs_exmailbox),
    FIELD("bbs_five_win", INT, bbs_five[0]),
    FIELD("bbs_five_lose", INT, bbs_five[1]),
    FIELD("bbs_five_tie", INT, bbs_five[2]),
    FIELD("bbs_chc_win", INT, bbs_chc[0]),
    FIELD("bbs_chc_lose", INT, bbs_chc[1]),
    FIELD("bbs_chc_tie", INT, bbs_chc[2]),
    FIELD("bbs_chess_elo_rating", INT, bbs_chess_elo_rating),
#define COUNTER(key, type, f) FIELD("bbs_" key, type, bbs_counters.f)
    COUNTER("money", INT, money),
    COUNTER("badpost", INT, badpost),
    COUNTER("vl_count", INT, vl_count),
    COUNTER("timeviolatelaw", INT, timeviolatelaw),
    COUNTER("timeremovebadpost", INT, timeremovebadpost),
    COUNTER("numlogindays", INT, numlogindays),
    COUNTER("numposts", INT, numposts),
    COUNTER("lastlogin", INT, lastlogin),
    COUNTER("lastseen", INT, lastseen),
    COUNTER("lasthost", STR, lasthost),
#undef COUNTER
};
#undef FIELD
#define ACCOUNT_FIELDS (sizeof(account_fields) / sizeof(account_fields[0]))

static int
is_unsigned(const field_t *f)
{
    return f->off == offsetof(bof_bbs_account_t, bbs_perms) ||
           f->off == offsetof(bof_bbs_account_t, bbs_roles) ||
           f->off == offsetof(bof_bbs_account_t, bbs_uflag) ||
           f->off == offsetof(bof_bbs_account_t, bbs_loginview);
}

static void
set_field(bof_bbs_account_t *a, const field_t *f, const char *v)
{
    char *p = (char *)a + f->off;

    if (f->type == INT) {
        int64_t n = strtoll(v, NULL, 10);
        if (f->size == sizeof(int64_t))
            memcpy(p, &n, sizeof(n));
        else {
            int32_t n4 = is_unsigned(f) ? (int32_t)(uint32_t)n :
                         n > INT32_MAX ? INT32_MAX :
                         n < INT32_MIN ? INT32_MIN : (int32_t)n;
            memcpy(p, &n4, sizeof(n4));
        }
    } else
        strlcpy(p, v, f->size);
}

static void
add_account(svcmsg_t *m, const bof_bbs_account_t *a)
{
    for (size_t i = 1; i < ACCOUNT_FIELDS; i++) {
        const field_t *f = &account_fields[i];
        const char *p = (const char *)a + f->off;
        int64_t n;
        int32_t n4;

        if (f->type == INT) {
            if (f->size == sizeof(n))
                memcpy(&n, p, sizeof(n));
            else {
                memcpy(&n4, p, sizeof(n4));
                n = is_unsigned(f) ? (int64_t)(uint32_t)n4 : n4;
            }
            if (n)
                svcmsg_add_int(m, f->key, n);
            continue;
        }
        if (*p)
            svcmsg_add_str(m, f->key, p);
    }
}

// Reads accounts from r, each beginning with its "id". Returns how many.
static int
read_accounts(const svcmsg_t *r, bof_bbs_account_t *out, int max)
{
    size_t pos = 0, next = 0;
    const char *key, *v;
    int n = 0;

    while ((v = svcmsg_next(r, &pos, &key, NULL))) {
        if (strcmp(key, "id") == 0) {
            if (n == max)
                break;
            memset(&out[n++], 0, sizeof(*out));
            next = 0;
        }
        if (!n)
            continue;
        // They come in the order of the table.
        for (size_t i = 0; i < ACCOUNT_FIELDS; i++) {
            const field_t *f = &account_fields[(next + i) % ACCOUNT_FIELDS];
            if (strcmp(f->key, key) == 0) {
                set_field(&out[n - 1], f, v);
                next += i + 1;
                break;
            }
        }
    }
    return n;
}

int
person_svc_register(const bof_bbs_account_t *a, const char *ip, uint32_t *person_id)
{
    svcmsg_t m = { 0 }, r;

    add_account(&m, a);
    add_str(&m, "ip", ip);
    return call("REGISTER", &m, &r) < 0 ? -1 : take_id(&r, "id", person_id);
}

int
person_svc_restore(uint32_t person_id, const bof_bbs_account_t *backup)
{
    svcmsg_t m = of_person(person_id);

    add_account(&m, backup);
    return call_twice("RESTORE", &m, NULL);
}

int
person_svc_account(uint32_t person_id, bof_bbs_account_t *a)
{
    svcmsg_t m = of_person(person_id), r;

    if (call("GET_ACCOUNT", &m, &r) < 0)
        return -1;
    int n = read_accounts(&r, a, 1);
    svcmsg_free(&r);
    return n == 1 ? 0 : fail(UNAVAILABLE);
}

int
person_svc_list_accounts(uint32_t from, int max, bof_bbs_account_t *out)
{
    svcmsg_t m = { 0 }, r;

    svcmsg_add_int(&m, "from", from);
    svcmsg_add_int(&m, "limit", max);
    if (call("LIST_ACCOUNTS", &m, &r) < 0)
        return -1;
    int n = read_accounts(&r, out, max);
    svcmsg_free(&r);
    return n;
}

int
person_svc_set_password(uint32_t person_id, const char *userid, const char *fhash,
                        const char *bhash)
{
    svcmsg_t m;

    if (!userid || !is_validuserid(userid))
        return fail("invalid_name");
    m = of_person(person_id);
    add_str(&m, "name", userid);
    add_str(&m, "bbs_fhash", fhash);
    add_str(&m, "bbs_bhash", bhash);
    return call("SET_PASSWORD", &m, NULL);
}

int
person_svc_purge(uint32_t person_id, const char *userid, const char *kind,
                 uint32_t by, const char *reason, char **archive)
{
    svcmsg_t m, r;
    const char *v;
    size_t n = 0;

    if (archive)
        *archive = NULL;
    if (!userid || !is_validuserid(userid))
        return fail("invalid_name");
    m = of_person(person_id);
    add_str(&m, "name", userid);
    add_str(&m, "kind", kind);
    svcmsg_add_int(&m, "by", by);
    add_str(&m, "reason", reason);
    if (call("PURGE", &m, &r) < 0)
        return -1;
    v = svcmsg_get(&r, "archive", &n);
    if (v && archive && (*archive = malloc(n + 1)))
        memcpy(*archive, v, n + 1);
    svcmsg_free(&r);
    return (int)n;
}

int
person_svc_remove(uint32_t person_id, const char *userid, const char *kind,
                  uint32_t by, const char *reason)
{
    svcmsg_t m;

    if (!userid || !is_validuserid(userid))
        return fail("invalid_name");
    m = of_person(person_id);
    add_str(&m, "name", userid);
    add_str(&m, "kind", kind);
    svcmsg_add_int(&m, "by", by);
    add_str(&m, "reason", reason);
    return call("REMOVE", &m, NULL);
}

int
person_svc_restore_person(uint32_t person_id, const char *userid, uint32_t by)
{
    svcmsg_t m;

    m = of_person(person_id);
    add_str(&m, "name", userid);
    svcmsg_add_int(&m, "by", by);
    return call("RESTORE_PERSON", &m, NULL);
}

int
person_svc_account_state(uint32_t person_id, const char *userid,
                         int *state, uint32_t *out_id, uint32_t *out_published)
{
    svcmsg_t m, r;
    const char *st;

    if (state)
        *state = PERSON_STATE_NONE;
    if (out_id)
        *out_id = 0;
    if (out_published)
        *out_published = 0;
    m = of_person(person_id);
    add_str(&m, "name", userid);
    if (call("ACCOUNT_STATE", &m, &r) < 0)
        return -1;
    st = svcmsg_get(&r, "state", NULL);
    if (state) {
        if (st && strcmp(st, "active") == 0)
            *state = PERSON_STATE_ACTIVE;
        else if (st && strcmp(st, "removed") == 0)
            *state = PERSON_STATE_REMOVED;
        else if (st && strcmp(st, "purged") == 0)
            *state = PERSON_STATE_PURGED;
        else
            *state = PERSON_STATE_NONE;
    }
    if (out_id)
        *out_id = (uint32_t)svcmsg_get_int(&r, "id", 0);
    if (out_published)
        *out_published = (uint32_t)svcmsg_get_int(&r, "published", 0);
    svcmsg_free(&r);
    return 0;
}

int
person_svc_rename(uint32_t person_id, const char *from, const char *to,
                  int flags)
{
    svcmsg_t m;

    if (!from || !to || !is_validuserid(from) || !is_validuserid(to))
        return fail("invalid_name");
    m = of_person(person_id);
    svcmsg_add_str(&m, "name", from);
    svcmsg_add_str(&m, "new_name", to);
    svcmsg_add_int(&m, "lookalike", !!(flags & PERSON_RENAME_LOOKALIKE));
    svcmsg_add_int(&m, "release", !!(flags & PERSON_RENAME_RELEASE));
    return call("RENAME", &m, NULL);
}

int
person_svc_name_available(const char *userid, uint32_t person_id)
{
    svcmsg_t m;

    if (!userid || !is_validuserid(userid))
        return 1;
    m = of_person(person_id);
    svcmsg_add_str(&m, "name", userid);
    if (call("NAME_AVAILABLE", &m, NULL) == 0)
        return 0;
    if (strcmp(last_error, "bbs_name_ambiguous") == 0)
        return 2;
    return strcmp(last_error, "user_already_exists") == 0 ? 1 : -1;
}

int
person_svc_inactive(uint32_t person_id)
{
    svcmsg_t m = of_person(person_id), r;

    if (call("INACTIVE", &m, &r) < 0)
        return -1;
    int in = svcmsg_get_int(&r, "inactive", 0) != 0;
    svcmsg_free(&r);
    return in;
}

int
person_svc_unlock(uint32_t person_id, const char *by)
{
    svcmsg_t m = of_person(person_id);

    svcmsg_add_str(&m, "by", by && *by ? by : "-");
    return call("UNLOCK", &m, NULL);
}

int
person_svc_person(uint32_t person_id, uint32_t *firstlogin,
                  char *name, size_t name_sz, int *deleted)
{
    svcmsg_t m = of_person(person_id), r;

    if (call("PERSON", &m, &r) < 0)
        return -1;
    const char *v = svcmsg_get(&r, "name", NULL);
    *firstlogin = (uint32_t)svcmsg_get_int(&r, "bbs_firstlogin", 0);
    *deleted = svcmsg_get_int(&r, "deleted", 0) != 0;
    if (name && name_sz)
        strlcpy(name, v ? v : "", name_sz);
    // Only accounts (bbs_kind 0); not anonymous or legacy persons.
    int account = v && svcmsg_get_int(&r, "bbs_kind", 0) == 0;
    svcmsg_free(&r);
    return account ? 0 : fail("couldnt_find_person");
}

int
person_svc_ping(void)
{
    svcmsg_t m = { 0 };
    return call("PING", &m, NULL);
}

// The values of key in r (freed), names, into names. Returns how many.
static int
take_names(svcmsg_t *r, const char *key, char names[][BOF_PERSON_NAME_SIZE],
           int max)
{
    size_t pos = 0, len;
    const char *k, *v;
    int n = 0;

    while (n < max && (v = svcmsg_next(r, &pos, &k, &len)))
        if (strcmp(k, key) == 0 && len > 0 &&
            len <= (size_t)bof_site_limits.actor_name_max_length)
            strlcpy(names[n++], v, sizeof(names[0]));
    svcmsg_free(r);
    return n;
}

int
person_svc_blocks(uint32_t person_id, char names[][BOF_PERSON_NAME_SIZE],
                  int max)
{
    svcmsg_t m, r;

    if (!person_id)
        return 0;
    m = of_person(person_id);
    return call("BLOCKS", &m, &r) < 0 ? -1 : take_names(&r, "name", names, max);
}

int
person_svc_block(uint32_t person_id, uint32_t target_id, int block)
{
    svcmsg_t m;

    if (!person_id || !target_id)
        return fail("invalid_body_field");
    m = of_person(person_id);
    svcmsg_add_int(&m, "target_id", target_id);
    svcmsg_add_int(&m, "block", !!block);
    return call("BLOCK", &m, NULL);
}

// --------------------------------------------------------------------------
// Emails and other verifications

int
person_svc_email_available(const char *email, uint32_t person_id)
{
    svcmsg_t m;

    if (!email || !*email || strlen(email) >= 256)
        return 1;
    m = of_person(person_id);
    svcmsg_add_str(&m, "email", email);
    if (call("EMAIL_AVAILABLE", &m, NULL) == 0)
        return 0;
    if (strcmp(last_error, "email_already_exists") == 0)
        return 1;
    return strcmp(last_error, "bbs_email_blocked") == 0 ? 2 : -1;
}

int
person_svc_email_users(const char *email, person_email_user_t *u, int max,
                       int *blocked)
{
    svcmsg_t m = { 0 }, r;
    size_t pos = 0;
    const char *k, *v;
    int n = 0;

    if (blocked)
        *blocked = 0;
    if (!email || !*email || strlen(email) >= 256)
        return fail("invalid_body_field");
    svcmsg_add_str(&m, "email", email);
    if (call("EMAIL_USERS", &m, &r) < 0)
        return -1;
    if (blocked)
        *blocked = (int)svcmsg_get_int(&r, "blocked", 0);
    while ((v = svcmsg_next(&r, &pos, &k, NULL))) {
        if (strcmp(k, "id") == 0) {
            if (n == max)
                break;
            memset(&u[n], 0, sizeof(u[n]));
            u[n++].person = (uint32_t)strtoul(v, NULL, 10);
        } else if (!n)
            continue;
        else if (strcmp(k, "name") == 0)
            snprintf(u[n - 1].userid, sizeof(u[n - 1].userid), "%.*s",
                     bof_site_limits.actor_name_max_length, v);
        else if (strcmp(k, "time") == 0)
            u[n - 1].time = strtoll(v, NULL, 10);
        else if (strcmp(k, "current") == 0)
            u[n - 1].current = atoi(v);
        else if (strcmp(k, "deleted") == 0)
            u[n - 1].deleted = atoi(v);
    }
    svcmsg_free(&r);
    return n;
}

static int
verify_key_ok(const char *key)
{
    size_t n = key ? strlen(key) : 0;
    return n <= PERSON_VERIFY_KEY_MAX && !strpbrk(key ? key : "", " \t\r\n");
}

int
person_svc_verify_set(uint32_t person_id, int32_t method, const char *key,
                      int64_t t)
{
    svcmsg_t m;

    if (!person_id || method <= 0 || !verify_key_ok(key))
        return fail("invalid_body_field");
    m = of_person(person_id);
    svcmsg_add_int(&m, "method", method);
    svcmsg_add_int(&m, "time", t);
    add_str(&m, "key", key);
    return call("VERIFY_SET", &m, NULL);
}

// The verifications in r (freed), each beginning with its "person".
static int
take_verifications(svcmsg_t *r, person_verification_t *v, int max)
{
    size_t pos = 0;
    const char *k, *s;
    int n = 0;

    while ((s = svcmsg_next(r, &pos, &k, NULL))) {
        person_verification_t *e = n ? &v[n - 1] : NULL;
        if (strcmp(k, "person") == 0) {
            if (n == max)
                break;
            e = &v[n++];
            memset(e, 0, sizeof(*e));
            e->person = (uint32_t)strtoul(s, NULL, 10);
        } else if (!e)
            continue;
        else if (strcmp(k, "method") == 0)
            e->method = atoi(s);
        else if (strcmp(k, "key") == 0)
            strlcpy(e->key, s, sizeof(e->key));
        else if (strcmp(k, "time") == 0)
            e->time = strtoll(s, NULL, 10);
        else if (strcmp(k, "deleted") == 0)
            e->deleted = atoi(s);
    }
    svcmsg_free(r);
    return n;
}

int
person_svc_verifications(uint32_t person_id, person_verification_t *v,
                         int max)
{
    svcmsg_t m = of_person(person_id), r;

    return call("VERIFICATIONS", &m, &r) < 0 ? -1 :
        take_verifications(&r, v, max);
}

// --------------------------------------------------------------------------
// Logins and 2FA

int
person_svc_check_login(const char *userid, const char *password,
                       const char *ip, uint32_t *person_id,
                       char *nonce, size_t nonce_sz)
{
    svcmsg_t m = { 0 }, r;
    const char *v;
    int ret;

    if (!is_validuserid(userid) || strlen(password) > BOF_MAX_PASSWORD_LENGTH)
        return fail("incorrect_login");
    svcmsg_add_str(&m, "name", userid);
    svcmsg_add_str(&m, "password", password);
    add_str(&m, "ip", ip);
    timeout_ms = MIN(PERSON_LOGIN_TIMEOUT_MS, default_timeout_ms);
    ret = call("CHECK_LOGIN", &m, &r);
    timeout_ms = default_timeout_ms;
    if (ret < 0)
        return -1;
    if ((v = svcmsg_get(&r, "nonce", NULL))) {
        strlcpy(nonce, v, nonce_sz);
        svcmsg_free(&r);
        return PERSON_LOGIN_2FA;
    }
    return take_id(&r, "person_id", person_id) < 0 ? -1 : PERSON_LOGIN_OK;
}

int
person_svc_check_totp(const char *nonce, const char *code, uint32_t *person_id)
{
    svcmsg_t m = { 0 }, r;
    int ret;

    if (!nonce || !*nonce)
        return fail("not_logged_in");
    svcmsg_add_str(&m, "nonce", nonce);
    svcmsg_add_str(&m, "code", code);
    timeout_ms = MIN(PERSON_LOGIN_TIMEOUT_MS, default_timeout_ms);
    ret = call("CHECK_TOTP", &m, &r);
    timeout_ms = default_timeout_ms;
    if (ret < 0)
        return -1;
    return take_id(&r, "person_id", person_id) < 0 ? -1 : PERSON_LOGIN_OK;
}

int
person_svc_enable_2fa(uint32_t person_id, uint8_t mode, const char *secret,
                      const char *const *codes, int n)
{
    svcmsg_t m;

    if (!secret || !*secret)
        return fail("invalid_body_field");
    m = of_person(person_id);
    svcmsg_add_int(&m, "mode", mode);
    svcmsg_add_str(&m, "totp_2fa_secret", secret);
    for (int i = 0; i < n; i++)
        svcmsg_add_str(&m, "bbs_backup_code", codes[i]);
    return call_twice("SET_2FA", &m, NULL);
}

int
person_svc_verify_2fa(uint32_t person_id, const char *code)
{
    svcmsg_t m = of_person(person_id);

    svcmsg_add_str(&m, "code", code);
    return call("VERIFY_2FA", &m, NULL);
}

int
person_svc_set_2fa(uint32_t person_id, uint8_t mode)
{
    svcmsg_t m = of_person(person_id);

    svcmsg_add_int(&m, "mode", mode);
    return call_twice("SET_2FA", &m, NULL);
}

// --------------------------------------------------------------------------
// Changes: money, permissions, registration, settings

// call_twice() for the fields "before" and "after" of the reply (NULL: not
// wanted).
static int
call_change(const char *cmd, svcmsg_t *m, int64_t *before, int64_t *after)
{
    svcmsg_t r;

    if (call_twice(cmd, m, &r) < 0)
        return -1;
    int ok = svcmsg_get(&r, "before", NULL) && svcmsg_get(&r, "after", NULL);
    if (before)
        *before = svcmsg_get_int(&r, "before", 0);
    if (after)
        *after = svcmsg_get_int(&r, "after", 0);
    svcmsg_free(&r);
    return ok ? 0 : fail(UNAVAILABLE);
}

static int
call_bits(const char *cmd, svcmsg_t *m, uint32_t *before, uint32_t *after)
{
    int64_t b, a;

    if (call_change(cmd, m, &b, &a) < 0)
        return -1;
    if (before)
        *before = (uint32_t)b;
    if (after)
        *after = (uint32_t)a;
    return 0;
}

int
person_svc_money(uint32_t person_id, int64_t *balance)
{
    svcmsg_t m = of_person(person_id), r;

    if (call("MONEY", &m, &r) < 0)
        return -1;
    *balance = svcmsg_get_int(&r, "money", 0);
    svcmsg_free(&r);
    return 0;
}

int
person_svc_add_money(uint32_t person_id, int64_t delta, int clamp, const char *reason,
                     int64_t *before, int64_t *after)
{
    svcmsg_t m = of_person(person_id);

    svcmsg_add_int(&m, "money", delta);
    svcmsg_add_int(&m, "clamp", !!clamp);
    add_request_id(&m);
    add_str(&m, "reason", reason);
    return call_change("ADD_MONEY", &m, before, after);
}

int
person_svc_set_money(uint32_t person_id, int64_t balance, const char *reason)
{
    svcmsg_t m = of_person(person_id);

    svcmsg_add_int(&m, "money", balance);
    add_request_id(&m);
    add_str(&m, "reason", reason);
    return call_change("SET_MONEY", &m, NULL, NULL);
}

int
person_svc_transfer(uint32_t from, int64_t debit, const uint32_t *to, int n,
                    int64_t credit, const char *reason, int64_t *before,
                    int64_t *after)
{
    svcmsg_t m, r;
    size_t pos = 0;
    const char *k, *v;
    int b = 0, a = 0;

    if (n <= 0)
        return fail("invalid_body_field");
    m = of_person(from);
    svcmsg_add_int(&m, "debit", debit);
    svcmsg_add_int(&m, "credit", credit);
    add_request_id(&m);
    for (int i = 0; i < n; i++)
        svcmsg_add_int(&m, "to", to[i]);
    add_str(&m, "reason", reason);
    if (call_twice("TRANSFER", &m, &r) < 0)
        return -1;
    while ((v = svcmsg_next(&r, &pos, &k, NULL))) {
        if (strcmp(k, "before") == 0 && b <= n) {
            if (before)
                before[b] = strtoll(v, NULL, 10);
            b++;
        } else if (strcmp(k, "after") == 0 && a <= n) {
            if (after)
                after[a] = strtoll(v, NULL, 10);
            a++;
        }
    }
    svcmsg_free(&r);
    return b == n + 1 && a == n + 1 ? 0 : fail(UNAVAILABLE);
}

int
person_svc_perms(uint32_t person_id, uint32_t set, uint32_t clear, const char *reason,
                 uint32_t *before, uint32_t *after)
{
    svcmsg_t m = of_person(person_id);

    svcmsg_add_int(&m, "set", set);
    svcmsg_add_int(&m, "clear", clear);
    add_request_id(&m);
    add_str(&m, "reason", reason);
    return call_bits("PERMS", &m, before, after);
}

int
person_svc_change_role(uint32_t person_id, uint32_t set, uint32_t clear, uint32_t *after)
{
    svcmsg_t m = of_person(person_id);

    svcmsg_add_int(&m, "set", set);
    svcmsg_add_int(&m, "clear", clear);
    return call_bits("SET_ROLE", &m, NULL, after);
}

// Setting it twice does no harm.
int
person_svc_set_registration(uint32_t person_id, const person_registration_t *r,
                            const char *reason, uint32_t *level_after)
{
    svcmsg_t m = of_person(person_id);

    svcmsg_add_int(&m, "set", r->perm_set);
    svcmsg_add_int(&m, "clear", r->perm_clear);
    if (r->set & PERSON_REG_EMAIL) {
        add_str(&m, "email", r->email);
        svcmsg_add_int(&m, "bbs_email_verified",
                       !!(r->set & PERSON_REG_EMAIL_VERIFIED));
    }
    if (r->set & PERSON_REG_JUSTIFY)
        add_str(&m, "bbs_justify", r->justify);
    if (r->set & PERSON_REG_REALNAME)
        add_str(&m, "bbs_realname", r->realname);
    if (r->set & PERSON_REG_ADDRESS)
        add_str(&m, "bbs_address", r->address);
    if (r->set & PERSON_REG_CAREER)
        add_str(&m, "bbs_career", r->career);
    if (r->set & PERSON_REG_UA_VERSION)
        svcmsg_add_int(&m, "bbs_ua_version", r->ua_version);
    add_str(&m, "reason", reason);
    return call_bits("SET_REGISTRATION", &m, NULL, level_after);
}

// Asked again once if no answer came (chess results may count twice), but
// not for bought mailboxes, which must not.
int
person_svc_set_settings(uint32_t person_id, const person_settings_t *s)
{
    static const char *const five[] = { "bbs_five_win", "bbs_five_lose", "bbs_five_tie" };
    static const char *const chc[] = { "bbs_chc_win", "bbs_chc_lose", "bbs_chc_tie" };
    svcmsg_t m = of_person(person_id);

    svcmsg_add_int(&m, "bbs_uflag_set", s->uflag_set);
    svcmsg_add_int(&m, "bbs_uflag_clear", s->uflag_clear);
    svcmsg_add_int(&m, "bbs_exmailbox", s->exmailbox);
    for (int i = 0; i < 3; i++) {
        svcmsg_add_int(&m, five[i], s->five[i]);
        svcmsg_add_int(&m, chc[i], s->chc[i]);
    }
    if (s->set & PERSON_ST_NICKNAME)
        add_str(&m, "display_name", s->nickname);
    if (s->set & PERSON_ST_MYANGEL)
        add_str(&m, "bbs_myangel", s->myangel);
    if (s->set & PERSON_ST_SHOW_NSFW)
        svcmsg_add_int(&m, "show_nsfw", s->show_nsfw);
    if (s->set & PERSON_ST_LOGINVIEW)
        svcmsg_add_int(&m, "bbs_loginview", s->loginview);
    if (s->set & PERSON_ST_SIGNATURE)
        svcmsg_add_int(&m, "bbs_signature", s->signature);
    if (s->set & PERSON_ST_COMMENT_THEME)
        svcmsg_add_int(&m, "bbs_comment_theme", s->comment_theme);
    if (s->set & PERSON_ST_PAGER)
        svcmsg_add_int(&m, "bbs_pager", s->pager);
    if (s->set & PERSON_ST_INVISIBLE)
        svcmsg_add_int(&m, "bbs_invisible", s->invisible);
    if (s->set & PERSON_ST_TIMESETANGEL)
        svcmsg_add_int(&m, "bbs_timesetangel", s->timesetangel);
    if (s->set & PERSON_ST_TIMEPLAYANGEL)
        svcmsg_add_int(&m, "bbs_timeplayangel", s->timeplayangel);
    if (s->set & PERSON_ST_ELO)
        svcmsg_add_int(&m, "bbs_chess_elo_rating", s->chess_elo_rating);
    return s->exmailbox ? call("SET_SETTINGS", &m, NULL) :
        call_twice("SET_SETTINGS", &m, NULL);
}

// The counters in r (freed), named as those of accounts but for "bbs_".
static void
take_counters(svcmsg_t *r, bof_bbs_counters_t *c)
{
    bof_bbs_account_t a;
    size_t pos = 0;
    const char *k, *v;

    memset(&a, 0, sizeof(a));
    while ((v = svcmsg_next(r, &pos, &k, NULL)))
        for (size_t i = ACCOUNT_FIELDS; i-- > 0 &&
             account_fields[i].off >= offsetof(bof_bbs_account_t, bbs_counters);)
            if (strcmp(account_fields[i].key + strlen("bbs_"), k) == 0)
                set_field(&a, &account_fields[i], v);
    *c = a.bbs_counters;
    c->money_before = svcmsg_get_int(r, "money_before", c->money);
    svcmsg_free(r);
}

int
person_svc_counters(uint32_t person_id, bof_bbs_counters_t *c)
{
    svcmsg_t m = of_person(person_id), r;

    if (call("COUNTERS", &m, &r) < 0)
        return -1;
    take_counters(&r, c);
    return 0;
}

int
person_svc_adjust(uint32_t person_id, const person_adjust_t *a, const char *reason,
                  bof_bbs_counters_t *c)
{
    svcmsg_t m = of_person(person_id), r;
    bof_bbs_counters_t unused;

    svcmsg_add_int(&m, "money", a->money);
    svcmsg_add_int(&m, "clamp", !!a->clamp);
    svcmsg_add_int(&m, "badpost", a->badpost);
    svcmsg_add_int(&m, "vl_count", a->vl_count);
    svcmsg_add_int(&m, "numposts", a->numposts);
    svcmsg_add_int(&m, "numlogindays", a->numlogindays);
    if (a->set & PERSON_SET_MONEY)
        svcmsg_add_int(&m, "set_money", a->money_v);
    if (a->set & PERSON_SET_BADPOST)
        svcmsg_add_int(&m, "set_badpost", a->badpost_v);
    if (a->set & PERSON_SET_VL_COUNT)
        svcmsg_add_int(&m, "set_vl_count", a->vl_count_v);
    if (a->set & PERSON_SET_NUMPOSTS)
        svcmsg_add_int(&m, "set_numposts", a->numposts_v);
    if (a->set & PERSON_SET_NUMLOGINDAYS)
        svcmsg_add_int(&m, "set_numlogindays", a->numlogindays_v);
    if (a->set & PERSON_SET_TIMEVIOLATELAW)
        svcmsg_add_int(&m, "set_timeviolatelaw", a->timeviolatelaw);
    if (a->set & PERSON_SET_TIMEREMOVEBADPOST)
        svcmsg_add_int(&m, "set_timeremovebadpost", a->timeremovebadpost);
    if (a->set & PERSON_SET_LASTLOGIN)
        svcmsg_add_int(&m, "set_lastlogin", a->lastlogin);
    if (a->set & PERSON_SET_LASTSEEN)
        svcmsg_add_int(&m, "set_lastseen", a->lastseen);
    if ((a->set & PERSON_SET_LASTHOST) && a->lasthost)
        svcmsg_add_str(&m, "set_lasthost", a->lasthost);
    add_request_id(&m);
    add_str(&m, "reason", reason);
    if (call_twice("ADJUST", &m, &r) < 0)
        return -1;
    take_counters(&r, c ? c : &unused);
    return 0;
}

// --------------------------------------------------------------------------
// Registration forms

static void
add_text(svcmsg_t *m, const char *key, const char *value)
{
    char utf8[1024];

    MB_TO_SERVICE(value ? value : "", utf8, sizeof(utf8));
    svcmsg_add_str(m, key, utf8);
}

int
person_svc_regform_submit(uint32_t person_id, const char *realname,
                          const char *career, const char *address,
                          const char *email, const char *lasthost)
{
    svcmsg_t m;

    if (!person_id)
        return fail("invalid_body_field");
    m = of_person(person_id);
    add_text(&m, "bbs_realname", realname);
    add_text(&m, "bbs_career", career);
    add_text(&m, "bbs_address", address);
    add_text(&m, "bbs_email", email);
    add_text(&m, "bbs_lasthost", lasthost);
    return call("REGFORM_SUBMIT", &m, NULL);
}

int
person_svc_regform_count(void)
{
    svcmsg_t m = { 0 }, r;

    if (call("REGFORM_COUNT", &m, &r) < 0)
        return -1;
    int n = (int)svcmsg_get_int(&r, "count", 0);
    svcmsg_free(&r);
    return n;
}

static void
get_text(const svcmsg_t *r, const char *key, char *dst, size_t dstsz)
{
    const char *v = svcmsg_get(r, key, NULL);

    dst[0] = '\0';
    if (v)
        SERVICE_TO_MB(v, dst, dstsz);
}

// The latest form of a person into out (may be NULL). Returns 1, 0 if none
// (or it is not pending, with pending_only), or -1.
static int
get_regform(uint32_t person_id, person_regform_t *out, int pending_only)
{
    svcmsg_t m, r;
    const char *status;

    if (out)
        memset(out, 0, sizeof(*out));
    if (!person_id)
        return 0;
    m = of_person(person_id);
    if (call("REGFORM_GET", &m, &r) < 0)
        return strcmp(last_error, "couldnt_find_registration_application") ? -1 : 0;
    status = svcmsg_get(&r, "status", NULL);
    int ok = !pending_only || (status && strcmp(status, "pending") == 0);
    if (ok && out) {
        out->app_id = (uint32_t)svcmsg_get_int(&r, "id", 0);
        out->person_id = (uint32_t)svcmsg_get_int(&r, "person_id", 0);
        get_text(&r, "bbs_realname", out->realname, sizeof(out->realname));
        get_text(&r, "bbs_career", out->career, sizeof(out->career));
        get_text(&r, "bbs_address", out->address, sizeof(out->address));
        get_text(&r, "bbs_email", out->email, sizeof(out->email));
        get_text(&r, "bbs_lasthost", out->lasthost, sizeof(out->lasthost));
    }
    svcmsg_free(&r);
    return ok;
}

int
person_svc_regform_pending(uint32_t person_id)
{
    return get_regform(person_id, NULL, 1);
}

int
person_svc_regform_get(uint32_t person_id, person_regform_t *out)
{
    return get_regform(person_id, out, 1);
}

int
person_svc_regform_get_any(uint32_t person_id, person_regform_t *out)
{
    return get_regform(person_id, out, 0);
}

int
person_svc_regform_delete(uint32_t person_id, uint32_t admin_id)
{
    svcmsg_t m = of_person(person_id);

    svcmsg_add_int(&m, "admin_id", admin_id);
    return call("REGFORM_DELETE", &m, NULL);
}

int
person_svc_regform_list_ids(char userids[][BOF_PERSON_NAME_SIZE], int max)
{
    svcmsg_t m = { 0 }, r;

    if (max <= 0 || !userids)
        return 0;
    svcmsg_add_int(&m, "unread_only", 1);
    svcmsg_add_int(&m, "limit", MIN(max, 100));
    return call("REGFORM_LIST", &m, &r) < 0 ? -1 :
        take_names(&r, "username", userids, max);
}

void
require_person_svc(void)
{
    if (!person_shm_ready()) {
        fprintf(stderr, "No person SHM (%s): start person.svc first.\n",
                PERSON_SHM_NAME);
        exit(1);
    }
    if (person_svc_ping() != 0) {
        fprintf(stderr, "person.svc does not answer (%s): aborted.\n",
                person_svc_last_error());
        exit(1);
    }
}
