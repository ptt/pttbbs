// The client of person.svc (service/person/README.md): one command per
// connection, a header line and its payload, then "OK <n>" and n bytes, or
// "ERR <reason>". See include/cmbbs.h.

#include "bbs.h"

#include <poll.h>
#include <time.h>
#include <sys/socket.h>

#define PERSON_TIMEOUT_MS  (5000)
// logind waits in its only thread: a stuck person.svc must not hold all.
#define PERSON_LOGIN_TIMEOUT_MS  (2000)
#define PERSON_MAX_REPLY   (1 << 20)

static char last_error[128];
static int default_timeout_ms = PERSON_TIMEOUT_MS;
static int timeout_ms = PERSON_TIMEOUT_MS;
static int64_t deadline_ms;     // of the whole reply: timeout_ms from call()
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

static int64_t
now_ms(void)
{
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (int64_t)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}

static int
read_full(int fd, void *buf, size_t n)
{
    struct pollfd pfd = { .fd = fd, .events = POLLIN };
    char *p = buf;

    while (n > 0) {
        int pr;
        ssize_t got;
        do {
            int64_t left = deadline_ms - now_ms();
            if (left <= 0)
                return -1;
            pr = poll(&pfd, 1, (int)left);
        } while (pr < 0 && errno == EINTR);
        if (pr <= 0)
            return -1;
        got = read(fd, p, n);
        if (got <= 0)
            return -1;
        p += got;
        n -= got;
    }
    return 0;
}

// Sends hdr (with its newline) and payload; the reply payload is put in
// *out (malloc'ed, NUL-terminated; NULL: dropped). Returns its size, or -1
// with the reason in last_error.
static int
call(const char *hdr, const void *payload, size_t len, char **out)
{
    char line[256];
    size_t n = 0;
    int fd, size;
    char *buf;

    if (out)
        *out = NULL;
    deadline_ms = now_ms() + timeout_ms;
    if ((fd = toconnect3(person_socket, 0, SVC_CONNECT_TIMEOUT_US * 10)) < 0) {
        strlcpy(last_error, "bbs_person_unavailable", sizeof(last_error));
        return -1;
    }
    if (towrite(fd, hdr, strlen(hdr)) != (int)strlen(hdr) ||
        (len && towrite(fd, payload, len) != (int)len)) {
        close(fd);
        strlcpy(last_error, "bbs_person_unavailable", sizeof(last_error));
        return -1;
    }
    shutdown(fd, SHUT_WR);
    // The reply line, a byte at a time: it is short, the payload follows.
    while (n < sizeof(line) - 1) {
        if (read_full(fd, line + n, 1) < 0)
            break;
        if (line[n] == '\n')
            break;
        n++;
    }
    line[n] = '\0';
    if (strncmp(line, "ERR ", 4) == 0) {
        strlcpy(last_error, line + 4, sizeof(last_error));
        close(fd);
        return -1;
    }
    if (strncmp(line, "OK ", 3) != 0 || (size = atoi(line + 3)) < 0 ||
        size > PERSON_MAX_REPLY) {
        strlcpy(last_error, "bbs_person_unavailable", sizeof(last_error));
        close(fd);
        return -1;
    }
    buf = malloc(size + 1);
    if (!buf || read_full(fd, buf, size) < 0) {
        free(buf);
        strlcpy(last_error, "bbs_person_unavailable", sizeof(last_error));
        close(fd);
        return -1;
    }
    buf[size] = '\0';
    close(fd);
    last_error[0] = '\0';
    if (out)
        *out = buf;
    else
        free(buf);
    return size;
}

int
person_svc_register(const userec_t *u, const char *ip, uint32_t *person_id)
{
    char hdr[96], *out = NULL;
    unsigned long id = 0;

    if (ip && *ip && !strpbrk(ip, " \t\r\n") && strlen(ip) < 64)
        snprintf(hdr, sizeof(hdr), "REGISTER %zu %s\n", sizeof(*u), ip);
    else
        snprintf(hdr, sizeof(hdr), "REGISTER %zu\n", sizeof(*u));
    if (call(hdr, u, sizeof(*u), &out) < 0)
        return -1;
    if (sscanf(out, "%lu", &id) != 1 || !id || id > UINT32_MAX) {
        free(out);
        strlcpy(last_error, "bbs_person_unavailable", sizeof(last_error));
        return -1;
    }
    free(out);
    *person_id = (uint32_t)id;
    return 0;
}

int
person_svc_set_password(uint32_t person_id, const char *userid, const char *fhash,
                        const char *bhash)
{
    char hdr[64], payload[PW_FHASH_SIZE + PW_BHASH_SIZE];
    int n;

    if (!userid || !is_validuserid(userid)) {
        strlcpy(last_error, "invalid_name", sizeof(last_error));
        return -1;
    }
    // The two fields as userec_t has them.
    memcpy(payload, fhash, PW_FHASH_SIZE);
    memcpy(payload + PW_FHASH_SIZE, bhash, PW_BHASH_SIZE);
    n = sizeof(payload);
    snprintf(hdr, sizeof(hdr), "SET_PASSWORD %u %s %d\n", person_id, userid, n);
    return call(hdr, payload, n, NULL) < 0 ? -1 : 0;
}

static size_t json_text(char *buf, size_t sz, const char *s);

int
person_svc_purge(uint32_t person_id, const char *userid, const char *kind,
                 uint32_t by, const char *reason, char **archive)
{
    char hdr[96], js[512];
    size_t n = 0;

    if (!userid || !is_validuserid(userid)) {
        strlcpy(last_error, "invalid_name", sizeof(last_error));
        return -1;
    }
    // Why, as store.Deletion.
    n += snprintf(js, sizeof(js), "{\"by\":%u,\"kind\":", by);
    n += json_text(js + n, n < sizeof(js) ? sizeof(js) - n : 0, kind);
    n += snprintf(js + n, n < sizeof(js) ? sizeof(js) - n : 0, ",\"reason\":");
    n += json_text(js + n, n < sizeof(js) ? sizeof(js) - n : 0, reason);
    n += snprintf(js + n, n < sizeof(js) ? sizeof(js) - n : 0, "}");
    if (n >= sizeof(js)) {
        strlcpy(last_error, "invalid_body_field", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "PURGE %u %s %zu\n", person_id, userid, n);
    return call(hdr, js, n, archive);
}

int
person_svc_name_available(const char *userid, uint32_t person_id)
{
    char hdr[64];

    if (!userid || !is_validuserid(userid))
        return 1;
    snprintf(hdr, sizeof(hdr), "NAME_AVAILABLE %s %u\n", userid, person_id);
    if (call(hdr, NULL, 0, NULL) >= 0)
        return 0;
    if (strcmp(last_error, "bbs_name_ambiguous") == 0)
        return 2;
    return strcmp(last_error, "user_already_exists") == 0 ? 1 : -1;
}

int
person_svc_inactive(uint32_t person_id)
{
    char hdr[64], *out = NULL;
    int r;

    snprintf(hdr, sizeof(hdr), "INACTIVE %u\n", person_id);
    if (call(hdr, NULL, 0, &out) < 0)
        return -1;
    r = out[0] == '1';
    free(out);
    return r;
}

int
person_svc_unlock(uint32_t person_id, const char *by)
{
    char hdr[96];

    if (!by || !*by || strpbrk(by, " \t\r\n") || strlen(by) > 32)
        by = "-";
    snprintf(hdr, sizeof(hdr), "UNLOCK %u %s\n", person_id, by);
    return call(hdr, NULL, 0, NULL) < 0 ? -1 : 0;
}

int
person_svc_email_available(const char *email, uint32_t person_id)
{
    char hdr[64];
    size_t n = email ? strlen(email) : 0;

    if (!n || n >= 256)
        return 1;
    snprintf(hdr, sizeof(hdr), "EMAIL_AVAILABLE %zu %u\n", n, person_id);
    if (call(hdr, email, n, NULL) >= 0)
        return 0;
    if (strcmp(last_error, "email_already_exists") == 0)
        return 1;
    return strcmp(last_error, "bbs_email_blocked") == 0 ? 2 : -1;
}

int
person_svc_email_users(const char *email, person_email_user_t *u, int max,
                       int *blocked)
{
    char hdr[64], *out = NULL, *line, *save = NULL;
    size_t len = email ? strlen(email) : 0;
    int n = 0;

    if (blocked)
        *blocked = 0;
    if (!len || len >= 256) {
        strlcpy(last_error, "invalid_body_field", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "EMAIL_USERS %zu\n", len);
    if (call(hdr, email, len, &out) < 0)
        return -1;
    for (line = strtok_r(out, "\n", &save); line;
         line = strtok_r(NULL, "\n", &save)) {
        unsigned long id;
        long long t;
        int cur, del, b;
        char name[IDLEN + 2];

        if (sscanf(line, "blocked %d", &b) == 1) {
            if (blocked)
                *blocked = b;
        } else if (n < max &&
                   sscanf(line, "%lu %13s %lld %d %d", &id, name, &t, &cur,
                          &del) == 5) {
            u[n].person = (uint32_t)id;
            strlcpy(u[n].userid, name, sizeof(u[n].userid));
            u[n].time = t;
            u[n].current = cur;
            u[n].deleted = del;
            n++;
        }
    }
    free(out);
    return n;
}

int
person_svc_rename(uint32_t person_id, const char *from, const char *to,
                  int flags)
{
    char hdr[64];

    if (!from || !to || !is_validuserid(from) || !is_validuserid(to)) {
        strlcpy(last_error, "invalid_name", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "RENAME %u %s %s%s%s\n", person_id, from, to,
             (flags & PERSON_RENAME_LOOKALIKE) ? " lookalike" : "",
             (flags & PERSON_RENAME_RELEASE) ? " release" : "");
    return call(hdr, NULL, 0, NULL) < 0 ? -1 : 0;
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
    char hdr[96];
    size_t n = key ? strlen(key) : 0;

    if (!person_id || method <= 0 || !verify_key_ok(key)) {
        strlcpy(last_error, "invalid_body_field", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "VERIFY_SET %u %d %lld %zu\n", person_id,
             (int)method, (long long)t, n);
    return call(hdr, key, n, NULL) < 0 ? -1 : 0;
}

// Parses the lines of VERIFICATIONS ("method time key") or VERIFIED_BY
// ("person deleted time").
static int
parse_verifications(char *out, int by_key, int32_t method, const char *key,
                    person_verification_t *v, int max)
{
    int n = 0;
    char *line, *save = NULL;

    for (line = strtok_r(out, "\n", &save); line && n < max;
         line = strtok_r(NULL, "\n", &save)) {
        person_verification_t *e = &v[n];
        long long t = 0;
        unsigned long a = 0;
        int b = 0, off = 0;

        memset(e, 0, sizeof(*e));
        if (by_key) {
            if (sscanf(line, "%lu %d %lld", &a, &b, &t) != 3)
                continue;
            e->person = (uint32_t)a;
            e->deleted = b;
            e->method = method;
            strlcpy(e->key, key, sizeof(e->key));
        } else {
            if (sscanf(line, "%d %lld %n", &b, &t, &off) != 2 || !off)
                continue;
            e->method = b;
            strlcpy(e->key, line + off, sizeof(e->key));
        }
        e->time = t;
        n++;
    }
    return n;
}

int
person_svc_verifications(uint32_t person_id, person_verification_t *v,
                         int max)
{
    char hdr[64], *out = NULL;
    int n;

    snprintf(hdr, sizeof(hdr), "VERIFICATIONS %u\n", person_id);
    if (call(hdr, NULL, 0, &out) < 0)
        return -1;
    n = parse_verifications(out, 0, 0, NULL, v, max);
    for (int i = 0; i < n; i++)
        v[i].person = person_id;
    free(out);
    return n;
}

int
person_svc_verified_by(int32_t method, const char *key,
                       person_verification_t *v, int max)
{
    char hdr[64], *out = NULL;
    size_t len = key ? strlen(key) : 0;
    int n;

    if (!len || !verify_key_ok(key)) {
        strlcpy(last_error, "invalid_body_field", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "VERIFIED_BY %d %zu\n", (int)method, len);
    if (call(hdr, key, len, &out) < 0)
        return -1;
    n = parse_verifications(out, 1, method, key, v, max);
    free(out);
    return n;
}

// Reads "ok <id>" into *person_id.
static int
parse_ok(const char *out, uint32_t *person_id)
{
    unsigned long id = 0;

    if (sscanf(out, "ok %lu", &id) != 1 || !id || id > UINT32_MAX) {
        strlcpy(last_error, "bbs_person_unavailable", sizeof(last_error));
        return -1;
    }
    *person_id = (uint32_t)id;
    return PERSON_LOGIN_OK;
}

int
person_svc_check_login(const char *userid, const char *password,
                       const char *ip, uint32_t *person_id,
                       char *nonce, size_t nonce_sz)
{
    char hdr[64], payload[IDLEN + PW_PLAIN_SIZE + IPV4LEN + 8], *out = NULL;
    int n, ret;

    n = snprintf(payload, sizeof(payload), "%s%c%s%c%s", userid, 0,
                 password, 0, ip ? ip : "");
    if (n < 0 || n >= (int)sizeof(payload) || !is_validuserid(userid)) {
        explicit_bzero(payload, sizeof(payload));
        strlcpy(last_error, "incorrect_login", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "CHECK_LOGIN %d\n", n);
    timeout_ms = MIN(PERSON_LOGIN_TIMEOUT_MS, default_timeout_ms);
    ret = call(hdr, payload, n, &out);
    timeout_ms = default_timeout_ms;
    explicit_bzero(payload, sizeof(payload));
    if (ret < 0)
        return -1;
    if (strncmp(out, "2fa ", 4) == 0) {
        strlcpy(nonce, out + 4, nonce_sz);
        free(out);
        return PERSON_LOGIN_2FA;
    }
    ret = parse_ok(out, person_id);
    free(out);
    return ret;
}

int
person_svc_check_totp(const char *nonce, const char *code, uint32_t *person_id)
{
    char hdr[96], *out = NULL;
    int ret;

    if (!nonce || !*nonce || strpbrk(nonce, " \t\r\n") || strlen(nonce) > 64) {
        strlcpy(last_error, "not_logged_in", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "CHECK_TOTP %s %zu\n", nonce, strlen(code));
    timeout_ms = MIN(PERSON_LOGIN_TIMEOUT_MS, default_timeout_ms);
    ret = call(hdr, code, strlen(code), &out);
    timeout_ms = default_timeout_ms;
    if (ret < 0)
        return -1;
    ret = parse_ok(out, person_id);
    free(out);
    return ret;
}

// The value of "key": in a flat JSON object (person.svc's PERSON).
static const char *
json_field(const char *json, const char *key)
{
    char pat[48];
    const char *p;

    snprintf(pat, sizeof(pat), "\"%s\":", key);
    p = strstr(json, pat);
    return p ? p + strlen(pat) : NULL;
}

int
person_svc_person(uint32_t person_id, uint32_t *firstlogin,
                  char *name, size_t name_sz, int *deleted)
{
    char hdr[64], *out = NULL;
    const char *v;

    snprintf(hdr, sizeof(hdr), "PERSON %u\n", person_id);
    if (call(hdr, NULL, 0, &out) < 0)
        return -1;
    *firstlogin = (v = json_field(out, "bbs_firstlogin")) ?
                  (uint32_t)strtoul(v, NULL, 10) : 0;
    *deleted = (v = json_field(out, "deleted")) && strtoll(v, NULL, 10) != 0;
    if (name && name_sz) {
        name[0] = '\0';
        if ((v = json_field(out, "name")) && *v == '"') {
            size_t n = strcspn(v + 1, "\"");
            snprintf(name, name_sz, "%.*s", (int)n, v + 1);
        }
    }
    // Only accounts (bbs_kind 0); not anonymous or legacy persons.
    if (!(v = json_field(out, "bbs_kind")) || atoi(v) != 0) {
        free(out);
        strlcpy(last_error, "couldnt_find_person", sizeof(last_error));
        return -1;
    }
    free(out);
    return 0;
}

int
person_svc_account(uint32_t person_id, userec_t *u)
{
    char hdr[48], *out = NULL;
    int n;

    snprintf(hdr, sizeof(hdr), "GET_ACCOUNT %u\n", person_id);
    if ((n = call(hdr, NULL, 0, &out)) < 0)
        return -1;
    if (n != (int)sizeof(*u)) {
        free(out);
        strlcpy(last_error, "bbs_person_unavailable", sizeof(last_error));
        return -1;
    }
    memcpy(u, out, sizeof(*u));
    free(out);
    return 0;
}

int
person_svc_list_accounts(uint32_t from, int max, uint32_t *ids, userec_t *recs)
{
    char hdr[64], *out = NULL;
    const size_t each = 4 + sizeof(userec_t);
    int n, count;

    snprintf(hdr, sizeof(hdr), "LIST_ACCOUNTS %u %d\n", from, max);
    if ((n = call(hdr, NULL, 0, &out)) < 0)
        return -1;
    if (n % each || (count = n / each) > max) {
        free(out);
        strlcpy(last_error, "bbs_person_unavailable", sizeof(last_error));
        return -1;
    }
    for (int i = 0; i < count; i++) {
        memcpy(&ids[i], out + i * each, 4);
        memcpy(&recs[i], out + i * each + 4, sizeof(userec_t));
    }
    free(out);
    return count;
}

int
person_svc_money(uint32_t person_id, int64_t *balance)
{
    char hdr[48], *out = NULL;

    snprintf(hdr, sizeof(hdr), "MONEY %u\n", person_id);
    if (call(hdr, NULL, 0, &out) < 0)
        return -1;
    *balance = strtoll(out, NULL, 10);
    free(out);
    return 0;
}

// A money request, asked again once with the same request_id if no answer
// came: person.svc answers a request_id it has seen as it did, so nothing
// is paid twice.
static int
money_call(const char *cmd, const char *reason, int64_t *before, int64_t *after)
{
    static unsigned int seq;
    char hdr[160], rid[48], *out = NULL;
    size_t len = strlen(reason);
    long long b = 0, a = 0;
    int ret = -1;

    snprintf(rid, sizeof(rid), "%d.%ld.%u", (int)getpid(), (long)time(NULL), ++seq);
    snprintf(hdr, sizeof(hdr), "%s %s %zu\n", cmd, rid, len);
    for (int try = 0; try < 2 && ret < 0; try++) {
        ret = call(hdr, reason, len, &out);
        if (ret < 0 && strcmp(last_error, "bbs_person_unavailable") != 0)
            break;          // an answer: not to ask again
    }
    if (ret < 0)
        return -1;
    if (sscanf(out, "%lld %lld", &b, &a) != 2) {
        free(out);
        strlcpy(last_error, "bbs_person_unavailable", sizeof(last_error));
        return -1;
    }
    free(out);
    if (before)
        *before = b;
    if (after)
        *after = a;
    return 0;
}

int
person_svc_add_money(uint32_t person_id, int64_t delta, int clamp, const char *reason,
                     int64_t *before, int64_t *after)
{
    char cmd[96];

    snprintf(cmd, sizeof(cmd), "ADD_MONEY %u %lld %d", person_id,
             (long long)delta, clamp ? 1 : 0);
    return money_call(cmd, reason ? reason : "", before, after);
}

int
person_svc_perms(uint32_t person_id, uint32_t set, uint32_t clear, const char *reason,
                 uint32_t *before, uint32_t *after)
{
    char cmd[96];
    int64_t b = 0, a = 0;

    snprintf(cmd, sizeof(cmd), "PERMS %u %u %u", person_id, set, clear);
    if (money_call(cmd, reason ? reason : "", &b, &a) < 0)
        return -1;
    if (before)
        *before = (uint32_t)b;
    if (after)
        *after = (uint32_t)a;
    return 0;
}

// s as a JSON string of store.Text: each byte a rune.
static size_t
json_text(char *buf, size_t sz, const char *s)
{
    size_t n = 0;
#define PUT(...) n += snprintf(buf + n, n < sz ? sz - n : 0, __VA_ARGS__)
    PUT("\"");
    for (const unsigned char *p = (const unsigned char *)(s ? s : ""); *p; p++) {
        if (*p == '"' || *p == '\\')
            PUT("\\%c", *p);
        else if (*p < 0x20 || *p >= 0x7f)
            PUT("\\u%04x", *p);
        else
            PUT("%c", *p);
    }
    PUT("\"");
#undef PUT
    return n;
}

// Setting it twice does no harm: asked again once if no answer came.
int
person_svc_set_registration(uint32_t person_id, const person_registration_t *r,
                            const char *reason, uint32_t *level_after)
{
    char js[2048], hdr[64], *payload, *out = NULL;
    size_t n = 0, rlen = strlen(reason ? reason : "");
    unsigned long long b = 0, a = 0;
    int ret = -1;

#define ADD(...) n += snprintf(js + n, n < sizeof(js) ? sizeof(js) - n : 0, __VA_ARGS__)
#define TEXT(bit, key, v) if (r->set & bit) { \
        ADD(",\"" key "\":"); \
        n += json_text(js + n, n < sizeof(js) ? sizeof(js) - n : 0, v); }
    ADD("{\"set\":%u,\"clear\":%u", r->perm_set, r->perm_clear);
    TEXT(PERSON_REG_EMAIL, "email", r->email);
    TEXT(PERSON_REG_JUSTIFY, "bbs_justify", r->justify);
    TEXT(PERSON_REG_REALNAME, "bbs_realname", r->realname);
    TEXT(PERSON_REG_ADDRESS, "bbs_address", r->address);
    TEXT(PERSON_REG_CAREER, "bbs_career", r->career);
    if (r->set & PERSON_REG_UA_VERSION)
        ADD(",\"bbs_ua_version\":%d", r->ua_version);
    if ((r->set & PERSON_REG_EMAIL) && (r->set & PERSON_REG_EMAIL_VERIFIED))
        ADD(",\"bbs_email_verified\":true");
    ADD("}");
#undef TEXT
#undef ADD
    if (n >= sizeof(js)) {
        strlcpy(last_error, "invalid_body_field", sizeof(last_error));
        return -1;
    }
    if (!(payload = malloc(n + 1 + rlen)))
        return -1;
    memcpy(payload, js, n + 1);
    memcpy(payload + n + 1, reason ? reason : "", rlen);
    snprintf(hdr, sizeof(hdr), "SET_REGISTRATION %u %zu\n", person_id, n + 1 + rlen);
    for (int try = 0; try < 2 && ret < 0; try++) {
        ret = call(hdr, payload, n + 1 + rlen, &out);
        if (ret < 0 && strcmp(last_error, "bbs_person_unavailable") != 0)
            break;
    }
    free(payload);
    if (ret < 0)
        return -1;
    if (sscanf(out, "%llu %llu", &b, &a) != 2) {
        free(out);
        strlcpy(last_error, "bbs_person_unavailable", sizeof(last_error));
        return -1;
    }
    free(out);
    if (level_after)
        *level_after = (uint32_t)a;
    return 0;
}

static int
send_twice(const char *hdr, const void *payload, size_t len, char **out)
{
    int ret = -1;
    for (int try = 0; try < 2 && ret < 0; try++) {
        ret = call(hdr, payload, len, out);
        if (ret < 0 && strcmp(last_error, "bbs_person_unavailable") != 0)
            break;
    }
    return ret;
}

// Asked again once if no answer came (chess results may count twice), but
// not for bought mailboxes, which must not.
int
person_svc_set_settings(uint32_t person_id, const person_settings_t *s)
{
    char js[1024], hdr[64], *out = NULL;
    size_t n = 0;
    int ret;

#define ADD(...) n += snprintf(js + n, n < sizeof(js) ? sizeof(js) - n : 0, __VA_ARGS__)
#define TEXT(key, v) do { ADD(",\"" key "\":"); \
        n += json_text(js + n, n < sizeof(js) ? sizeof(js) - n : 0, v); } while (0)
    ADD("{\"bbs_uflag_set\":%u,\"bbs_uflag_clear\":%u,\"bbs_exmailbox\":%d,"
        "\"bbs_five\":{\"win\":%d,\"lose\":%d,\"tie\":%d},"
        "\"bbs_chc\":{\"win\":%d,\"lose\":%d,\"tie\":%d}",
        s->uflag_set, s->uflag_clear, s->exmailbox, s->five[0], s->five[1],
        s->five[2], s->chc[0], s->chc[1], s->chc[2]);
    if (s->set & PERSON_ST_NICKNAME)
        TEXT("display_name", s->nickname);
    if (s->set & PERSON_ST_MYANGEL)
        TEXT("bbs_myangel", s->myangel);
    if (s->set & PERSON_ST_SHOW_NSFW)
        ADD(",\"show_nsfw\":%d", s->show_nsfw);
    if (s->set & PERSON_ST_LOGINVIEW)
        ADD(",\"bbs_loginview\":%u", s->loginview);
    if (s->set & PERSON_ST_SIGNATURE)
        ADD(",\"bbs_signature\":%d", s->signature);
    if (s->set & PERSON_ST_COMMENT_THEME)
        ADD(",\"bbs_comment_theme\":%d", s->comment_theme);
    if (s->set & PERSON_ST_PAGER)
        ADD(",\"bbs_pager\":%d", s->pager);
    if (s->set & PERSON_ST_INVISIBLE)
        ADD(",\"bbs_invisible\":%d", s->invisible);
    if (s->set & PERSON_ST_TIMESETANGEL)
        ADD(",\"bbs_timesetangel\":%lld", (long long)s->timesetangel);
    if (s->set & PERSON_ST_TIMEPLAYANGEL)
        ADD(",\"bbs_timeplayangel\":%lld", (long long)s->timeplayangel);
    if (s->set & PERSON_ST_ELO)
        ADD(",\"bbs_chess_elo_rating\":%d", s->chess_elo_rating);
    ADD("}");
#undef TEXT
#undef ADD
    if (n >= sizeof(js)) {
        strlcpy(last_error, "invalid_body_field", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "SET_SETTINGS %u %zu\n", person_id, n);
    ret = s->exmailbox ? call(hdr, js, n, &out) : send_twice(hdr, js, n, &out);
    free(out);
    return ret < 0 ? -1 : 0;
}

// Only digits and base32 letters: nothing to escape in the JSON.
static int
plain_token(const char *s)
{
    return s && *s && strspn(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
                             "abcdefghijklmnopqrstuvwxyz0123456789") == strlen(s);
}

int
person_svc_restore(uint32_t person_id, const userec_t *backup)
{
    char hdr[64], *out = NULL;
    int ret;

    snprintf(hdr, sizeof(hdr), "RESTORE %u %zu\n", person_id, sizeof(*backup));
    ret = send_twice(hdr, backup, sizeof(*backup), &out);
    free(out);
    return ret < 0 ? -1 : 0;
}

int
person_svc_transfer(uint32_t from, int64_t debit, const uint32_t *to, int n,
                    int64_t credit, const char *reason, int64_t *before,
                    int64_t *after)
{
    static unsigned int seq;
    size_t rlen = strlen(reason ? reason : ""), len = 0, cap = (size_t)n * 12 + 2 + rlen;
    char hdr[160], rid[48], *payload, *out = NULL, *p;
    int ret = -1;

    if (n <= 0 || !(payload = malloc(cap)))
        return -1;
    for (int i = 0; i < n; i++)
        len += snprintf(payload + len, cap - len, "%s%u", i ? " " : "", to[i]);
    payload[len++] = '\0';
    memcpy(payload + len, reason ? reason : "", rlen);
    len += rlen;
    snprintf(rid, sizeof(rid), "t%d.%ld.%u", (int)getpid(), (long)time(NULL), ++seq);
    snprintf(hdr, sizeof(hdr), "TRANSFER %u %lld %lld %s %zu\n", from,
             (long long)debit, (long long)credit, rid, len);
    // Asked again once with the same request_id if no answer came.
    ret = send_twice(hdr, payload, len, &out);
    free(payload);
    if (ret < 0)
        return -1;
    p = out;
    for (int i = 0; i <= n; i++) {
        long long b = strtoll(p, &p, 10), a = strtoll(p, &p, 10);
        if (before)
            before[i] = b;
        if (after)
            after[i] = a;
    }
    free(out);
    return 0;
}

int
person_svc_enable_2fa(uint32_t person_id, uint8_t mode, const char *secret,
                      const char *const *codes, int n)
{
    char js[1024], hdr[64], *out = NULL;
    size_t len = 0;
    int ret;

    if (!plain_token(secret)) {
        strlcpy(last_error, "invalid_body_field", sizeof(last_error));
        return -1;
    }
    len += snprintf(js + len, sizeof(js) - len,
                    "{\"totp_2fa_secret\":\"%s\",\"bbs_backup_codes\":[", secret);
    for (int i = 0; i < n && len < sizeof(js); i++) {
        if (!plain_token(codes[i]))
            continue;
        len += snprintf(js + len, sizeof(js) - len, "%s{\"code\":\"%s\"}",
                        js[len - 1] == '[' ? "" : ",", codes[i]);
    }
    if (len < sizeof(js))
        len += snprintf(js + len, sizeof(js) - len, "]}");
    if (len >= sizeof(js)) {
        strlcpy(last_error, "invalid_body_field", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "SET_2FA %u %d %zu\n", person_id, mode, len);
    ret = send_twice(hdr, js, len, &out);
    explicit_bzero(js, sizeof(js));
    free(out);
    return ret < 0 ? -1 : 0;
}

int
person_svc_verify_2fa(uint32_t person_id, const char *code)
{
    char hdr[64], *out = NULL;
    int ret;

    snprintf(hdr, sizeof(hdr), "VERIFY_2FA %u %zu\n", person_id, strlen(code));
    ret = call(hdr, code, strlen(code), &out);
    free(out);
    return ret < 0 ? -1 : 0;
}

// Setting and clearing twice does no harm: asked again if no answer came.
int
person_svc_change_role(uint32_t person_id, uint32_t set, uint32_t clear, uint32_t *after)
{
    char hdr[64], *out = NULL;
    unsigned long long b = 0, a = 0;

    snprintf(hdr, sizeof(hdr), "SET_ROLE %u %u %u\n", person_id, set, clear);
    if (send_twice(hdr, NULL, 0, &out) < 0)
        return -1;
    if (sscanf(out, "%llu %llu", &b, &a) != 2) {
        free(out);
        strlcpy(last_error, "bbs_person_unavailable", sizeof(last_error));
        return -1;
    }
    free(out);
    if (after)
        *after = (uint32_t)a;
    return 0;
}

// Asked again once if no answer came: setting it twice does no harm.
int
person_svc_set_2fa(uint32_t person_id, uint8_t mode)
{
    char hdr[48], *out = NULL;
    int ret = -1;

    snprintf(hdr, sizeof(hdr), "SET_2FA %u %d\n", person_id, mode);
    for (int try = 0; try < 2 && ret < 0; try++) {
        ret = call(hdr, NULL, 0, &out);
        if (ret < 0 && strcmp(last_error, "bbs_person_unavailable") != 0)
            break;
    }
    free(out);
    return ret < 0 ? -1 : 0;
}

int
person_svc_set_money(uint32_t person_id, int64_t balance, const char *reason)
{
    char cmd[96];

    snprintf(cmd, sizeof(cmd), "SET_MONEY %u %lld", person_id, (long long)balance);
    return money_call(cmd, reason ? reason : "", NULL, NULL);
}

static int64_t
json_int(const char *json, const char *key)
{
    const char *v = json_field(json, key);
    return v ? strtoll(v, NULL, 10) : 0;
}

// The counters in a reply (store.Counters) into u.
static void
counters_into(const char *json, userec_t *u)
{
    const char *v;

    u->money = (int32_t)json_int(json, "money");
    u->badpost = (uint8_t)json_int(json, "badpost");
    u->vl_count = (uint16_t)json_int(json, "vl_count");
    u->numposts = (uint32_t)json_int(json, "numposts");
    u->numlogindays = (uint32_t)json_int(json, "numlogindays");
    u->timeviolatelaw = time_to_time4(json_int(json, "timeviolatelaw"));
    u->timeremovebadpost = time_to_time4(json_int(json, "timeremovebadpost"));
    u->lastlogin = time_to_time4(json_int(json, "lastlogin"));
    u->lastseen = time_to_time4(json_int(json, "lastseen"));
    u->lasthost[0] = '\0';
    if ((v = json_field(json, "lasthost")) && *v == '"')
        snprintf(u->lasthost, sizeof(u->lasthost), "%.*s",
                 (int)strcspn(v + 1, "\""), v + 1);
}

int
person_svc_counters(uint32_t person_id, userec_t *u)
{
    char hdr[48], *out = NULL;

    snprintf(hdr, sizeof(hdr), "COUNTERS %u\n", person_id);
    if (call(hdr, NULL, 0, &out) < 0)
        return -1;
    counters_into(out, u);
    free(out);
    return 0;
}

int
person_svc_adjust(uint32_t person_id, const person_adjust_t *a, const char *reason,
                  userec_t *u, int64_t *money_before)
{
    static unsigned int seq;
    char js[1024], hdr[128], rid[48], *payload, *out = NULL;
    size_t n = 0, rlen = strlen(reason ? reason : "");
    int ret = -1;

#define ADD(...) n += snprintf(js + n, sizeof(js) - n, __VA_ARGS__)
    ADD("{\"money\":%lld,\"clamp\":%s,\"badpost\":%d,\"vl_count\":%d,"
        "\"numposts\":%lld,\"numlogindays\":%lld,\"set\":{\"_\":0",
        (long long)a->money, a->clamp ? "true" : "false", a->badpost,
        a->vl_count, (long long)a->numposts, (long long)a->numlogindays);
    if (a->set & PERSON_SET_MONEY)
        ADD(",\"money\":%lld", (long long)a->money_v);
    if (a->set & PERSON_SET_BADPOST)
        ADD(",\"badpost\":%d", a->badpost_v);
    if (a->set & PERSON_SET_VL_COUNT)
        ADD(",\"vl_count\":%d", a->vl_count_v);
    if (a->set & PERSON_SET_NUMPOSTS)
        ADD(",\"numposts\":%lld", (long long)a->numposts_v);
    if (a->set & PERSON_SET_NUMLOGINDAYS)
        ADD(",\"numlogindays\":%lld", (long long)a->numlogindays_v);
    if (a->set & PERSON_SET_TIMEVIOLATELAW)
        ADD(",\"timeviolatelaw\":%lld", (long long)a->timeviolatelaw);
    if (a->set & PERSON_SET_TIMEREMOVEBADPOST)
        ADD(",\"timeremovebadpost\":%lld", (long long)a->timeremovebadpost);
    if (a->set & PERSON_SET_LASTLOGIN)
        ADD(",\"lastlogin\":%lld", (long long)a->lastlogin);
    if (a->set & PERSON_SET_LASTSEEN)
        ADD(",\"lastseen\":%lld", (long long)a->lastseen);
    // An IP or host name: nothing to escape, or it is left out.
    if ((a->set & PERSON_SET_LASTHOST) && a->lasthost &&
        !strpbrk(a->lasthost, "\"\\\r\n"))
        ADD(",\"lasthost\":\"%s\"", a->lasthost);
    ADD("}}");
#undef ADD
    if (n >= sizeof(js)) {
        strlcpy(last_error, "invalid_body_field", sizeof(last_error));
        return -1;
    }
    payload = malloc(n + 1 + rlen);
    if (!payload)
        return -1;
    memcpy(payload, js, n);
    payload[n] = '\0';
    memcpy(payload + n + 1, reason ? reason : "", rlen);

    snprintf(rid, sizeof(rid), "a%d.%ld.%u", (int)getpid(), (long)time(NULL), ++seq);
    snprintf(hdr, sizeof(hdr), "ADJUST %u %s %zu\n", person_id, rid, n + 1 + rlen);
    // Asked again once with the same request_id if no answer came.
    for (int try = 0; try < 2 && ret < 0; try++) {
        ret = call(hdr, payload, n + 1 + rlen, &out);
        if (ret < 0 && strcmp(last_error, "bbs_person_unavailable") != 0)
            break;
    }
    free(payload);
    if (ret < 0)
        return -1;
    if (u)
        counters_into(out, u);
    if (money_before)
        *money_before = json_field(out, "money_before") ?
                        json_int(out, "money_before") : json_int(out, "money");
    free(out);
    return 0;
}

int
person_svc_blocks(uint32_t person_id, char names[][IDLEN + 1], int max)
{
    char hdr[64], *out = NULL;
    int n = 0;

    if (!person_id)
        return 0;
    snprintf(hdr, sizeof(hdr), "BLOCKS %u\n", person_id);
    if (call(hdr, NULL, 0, &out) < 0)
        return -1;
    const char *p = out;
    while (p && n < max) {
        const char *k = strstr(p, "\"name\":\"");
        if (!k)
            break;
        k += 8;
        const char *q = strchr(k, '"');
        if (!q)
            break;
        size_t len = (size_t)(q - k);
        if (len > 0 && len <= IDLEN) {
            memcpy(names[n], k, len);
            names[n][len] = '\0';
            n++;
        }
        p = q + 1;
    }
    free(out);
    return n;
}

int
person_svc_block(uint32_t person_id, uint32_t target_id, int block)
{
    char hdr[64];

    if (!person_id || !target_id) {
        strlcpy(last_error, "invalid_body_field", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "BLOCK %u %u %d\n",
             person_id, target_id, block ? 1 : 0);
    return call(hdr, NULL, 0, NULL) < 0 ? -1 : 0;
}

int
person_svc_ping(void)
{
    return call("PING\n", NULL, 0, NULL) < 0 ? -1 : 0;
}

static size_t
append_json_str(char *dst, size_t cap, size_t pos, const char *src)
{
    char utf8[512];
    const char *s = src ? src : "";
    size_t slen = strlen(s);
    if (slen > 120)
        slen = 120;
    STORAGE_TO_SERVICE_N(s, slen, utf8, sizeof(utf8));
    if (pos + 2 < cap)
        dst[pos++] = '"';
    for (const unsigned char *p = (const unsigned char *)utf8; *p && pos + 6 < cap; p++) {
        if (*p == '"' || *p == '\\') {
            dst[pos++] = '\\';
            dst[pos++] = (char)*p;
        } else if (*p < 0x20) {
            pos += (size_t)snprintf(dst + pos, cap - pos, "\\u%04x", *p);
        } else {
            dst[pos++] = (char)*p;
        }
    }
    if (pos + 2 < cap)
        dst[pos++] = '"';
    dst[pos] = '\0';
    return pos;
}

int
person_svc_regform_submit(uint32_t person_id, const char *realname,
                          const char *career, const char *address,
                          const char *email, const char *lasthost)
{
    char hdr[64], payload[2048];
    size_t pos = 0;

    if (!person_id) {
        strlcpy(last_error, "invalid_body_field", sizeof(last_error));
        return -1;
    }
    pos += (size_t)snprintf(payload + pos, sizeof(payload) - pos, "{\"bbs_realname\":");
    pos = append_json_str(payload, sizeof(payload), pos, realname);
    pos += (size_t)snprintf(payload + pos, sizeof(payload) - pos, ",\"bbs_career\":");
    pos = append_json_str(payload, sizeof(payload), pos, career);
    pos += (size_t)snprintf(payload + pos, sizeof(payload) - pos, ",\"bbs_address\":");
    pos = append_json_str(payload, sizeof(payload), pos, address);
    pos += (size_t)snprintf(payload + pos, sizeof(payload) - pos, ",\"bbs_email\":");
    pos = append_json_str(payload, sizeof(payload), pos, email);
    pos += (size_t)snprintf(payload + pos, sizeof(payload) - pos, ",\"bbs_lasthost\":");
    pos = append_json_str(payload, sizeof(payload), pos, lasthost);
    if (pos + 2 < sizeof(payload)) {
        payload[pos++] = '}';
        payload[pos] = '\0';
    }
    snprintf(hdr, sizeof(hdr), "REGFORM_SUBMIT %u %zu\n", person_id, pos);
    return call(hdr, payload, pos, NULL) < 0 ? -1 : 0;
}

int
person_svc_regform_count(void)
{
    char *out = NULL;
    int n;

    if (call("REGFORM_COUNT\n", NULL, 0, &out) < 0)
        return -1;
    n = atoi(out);
    free(out);
    return n;
}

int
person_svc_regform_pending(uint32_t person_id)
{
    char hdr[64], *out = NULL;
    int pending;

    if (!person_id)
        return 0;
    snprintf(hdr, sizeof(hdr), "REGFORM_GET %u\n", person_id);
    if (call(hdr, NULL, 0, &out) < 0) {
        if (strcmp(last_error, "couldnt_find_registration_application") == 0)
            return 0;
        return -1;
    }
    pending = (strstr(out, "\"status\":\"pending\"") != NULL);
    free(out);
    return pending;
}

static void
json_copy_str(const char *json, const char *key, char *dst, size_t dstsz)
{
    char pat[64], utf8[512];
    size_t klen, i = 0;

    if (!dst || dstsz == 0)
        return;
    dst[0] = '\0';
    snprintf(pat, sizeof(pat), "\"%s\":\"", key);
    const char *p = strstr(json, pat);
    if (!p)
        return;
    p += strlen(pat);
    while (*p && *p != '"' && i + 1 < sizeof(utf8)) {
        if (*p == '\\' && p[1]) {
            p++;
            utf8[i++] = *p++;
        } else {
            utf8[i++] = *p++;
        }
    }
    utf8[i] = '\0';
    klen = i;
#if defined(MB_IS_UTF8) && MB_IS_UTF8
    (void)klen;
    strlcpy(dst, utf8, dstsz);
#else
    utf8_to_big5_n(utf8, klen, dst, dstsz);
#endif
}

static uint32_t
json_get_u32(const char *json, const char *key)
{
    char pat[64];
    snprintf(pat, sizeof(pat), "\"%s\":", key);
    const char *p = strstr(json, pat);
    if (!p)
        return 0;
    return (uint32_t)strtoul(p + strlen(pat), NULL, 10);
}

static int
regform_get_internal(uint32_t person_id, person_regform_t *out, int pending_only)
{
    char hdr[64], *buf = NULL;
    int ok;

    if (out)
        memset(out, 0, sizeof(*out));
    if (!person_id || !out)
        return 0;
    snprintf(hdr, sizeof(hdr), "REGFORM_GET %u\n", person_id);
    if (call(hdr, NULL, 0, &buf) < 0) {
        if (strcmp(last_error, "couldnt_find_registration_application") == 0)
            return 0;
        return -1;
    }
    ok = pending_only ? (strstr(buf, "\"status\":\"pending\"") != NULL) : 1;
    if (ok) {
        out->app_id = json_get_u32(buf, "id");
        out->person_id = json_get_u32(buf, "person_id");
        json_copy_str(buf, "bbs_realname", out->realname, sizeof(out->realname));
        json_copy_str(buf, "bbs_career", out->career, sizeof(out->career));
        json_copy_str(buf, "bbs_address", out->address, sizeof(out->address));
        json_copy_str(buf, "bbs_email", out->email, sizeof(out->email));
        json_copy_str(buf, "bbs_lasthost", out->lasthost, sizeof(out->lasthost));
    }
    free(buf);
    return ok;
}

int
person_svc_regform_get(uint32_t person_id, person_regform_t *out)
{
    return regform_get_internal(person_id, out, 1);
}

int
person_svc_regform_get_any(uint32_t person_id, person_regform_t *out)
{
    return regform_get_internal(person_id, out, 0);
}

int
person_svc_regform_approve(uint32_t app_id, uint32_t admin_id,
                           int approve, const char *deny_reason)
{
    char hdr[96], utf8[512];
    const char *src = deny_reason ? deny_reason : "";
    size_t slen = strlen(src), len;

    if (!app_id || !admin_id)
        return -1;
    if (slen > 180)
        slen = 180;
    STORAGE_TO_SERVICE_N(src, slen, utf8, sizeof(utf8));
    len = strlen(utf8);
    snprintf(hdr, sizeof(hdr), "REGFORM_APPROVE %u %u %d %zu\n",
             app_id, admin_id, approve ? 1 : 0, len);
    return call(hdr, utf8, len, NULL) < 0 ? -1 : 0;
}

int
person_svc_regform_list_ids(char userids[][IDLEN + 1], int max)
{
    char hdr[64], *buf = NULL;
    int n = 0;

    if (max <= 0 || !userids)
        return 0;
    if (max > 100)
        max = 100;
    snprintf(hdr, sizeof(hdr), "REGFORM_LIST 1 %d\n", max);
    if (call(hdr, NULL, 0, &buf) < 0)
        return -1;
    const char *p = buf;
    while (p && n < max) {
        const char *k = strstr(p, "\"username\":\"");
        if (!k)
            break;
        k += 12;
        const char *q = strchr(k, '"');
        if (!q)
            break;
        size_t len = (size_t)(q - k);
        if (len > 0 && len <= IDLEN) {
            memcpy(userids[n], k, len);
            userids[n][len] = '\0';
            n++;
        }
        p = q + 1;
    }
    free(buf);
    return n;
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
