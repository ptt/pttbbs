// C client for stash.svc (service/stash/daemon):
//   PING\n                       -> OK\n
//   API <method> <len>\n<json>   -> OK <len>\n<json> | ERR <code>\n

#include "bbs.h"
#include "stash_svc.h"

#include <poll.h>
#include <sys/socket.h>
#include <sys/un.h>

#define STASHSVC_TIMEOUT_MS  (3000)
#define STASHSVC_MAX_REPLY   (1 << 20)

static char last_error[128];
static const char *stash_socket = GET_SVC_SOCKET(stash);

void
stashsvc_set_socket(const char *path)
{
    stash_socket = path ? path : GET_SVC_SOCKET(stash);
}

const char *
stashsvc_last_error(void)
{
    return last_error;
}

static void
set_error(const char *fmt, ...) GCC_CHECK_FORMAT(1, 2);

static void
set_error(const char *fmt, ...)
{
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(last_error, sizeof(last_error), fmt, ap);
    va_end(ap);
}

// --------------------------------------------------------------------------
// Base64 helpers (for Go []byte JSON fields)

static const char b64_enc[] =
    "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

static char *
b64_encode(const uint8_t *src, size_t len)
{
    size_t out_len = ((len + 2) / 3) * 4;
    char *out = malloc(out_len + 1);
    if (!out)
        return NULL;
    size_t i = 0, j = 0;
    while (i < len) {
        uint32_t a = src[i++];
        uint32_t b = (i < len) ? src[i++] : 0;
        uint32_t c = (i < len) ? src[i++] : 0;
        uint32_t t = (a << 16) | (b << 8) | c;
        out[j++] = b64_enc[(t >> 18) & 0x3f];
        out[j++] = b64_enc[(t >> 12) & 0x3f];
        out[j++] = b64_enc[(t >> 6) & 0x3f];
        out[j++] = b64_enc[t & 0x3f];
    }
    if (len % 3 == 1) {
        out[j - 2] = '=';
        out[j - 1] = '=';
    } else if (len % 3 == 2) {
        out[j - 1] = '=';
    }
    out[j] = '\0';
    return out;
}

static int
b64_val(unsigned char c)
{
    if (c >= 'A' && c <= 'Z') return c - 'A';
    if (c >= 'a' && c <= 'z') return c - 'a' + 26;
    if (c >= '0' && c <= '9') return c - '0' + 52;
    if (c == '+') return 62;
    if (c == '/') return 63;
    return -1;
}

static uint8_t *
b64_decode(const char *src, size_t len, size_t *out_len)
{
    size_t cap = (len / 4) * 3 + 3;
    uint8_t *out = malloc(cap + 1);
    if (!out)
        return NULL;
    size_t i = 0, j = 0;
    while (i + 3 < len) {
        int a = b64_val((unsigned char)src[i]);
        int b = b64_val((unsigned char)src[i + 1]);
        int c = (src[i + 2] == '=') ? -2 : b64_val((unsigned char)src[i + 2]);
        int d = (src[i + 3] == '=') ? -2 : b64_val((unsigned char)src[i + 3]);
        if (a < 0 || b < 0 || c == -1 || d == -1) {
            free(out);
            return NULL;
        }
        uint32_t t = ((uint32_t)a << 18) | ((uint32_t)b << 12) |
                     ((uint32_t)(c >= 0 ? c : 0) << 6) |
                     (uint32_t)(d >= 0 ? d : 0);
        out[j++] = (uint8_t)((t >> 16) & 0xff);
        if (c >= 0) out[j++] = (uint8_t)((t >> 8) & 0xff);
        if (d >= 0) out[j++] = (uint8_t)(t & 0xff);
        i += 4;
    }
    out[j] = '\0';
    if (out_len) *out_len = j;
    return out;
}

// --------------------------------------------------------------------------
// Socket I/O

static int
wait_fd(int fd, short events)
{
    struct pollfd pfd = { .fd = fd, .events = events };
    int rc = poll(&pfd, 1, STASHSVC_TIMEOUT_MS);
    return rc > 0 ? 0 : -1;
}

static int
write_all(int fd, const void *buf, size_t len)
{
    const uint8_t *p = buf;
    while (len > 0) {
        if (wait_fd(fd, POLLOUT) < 0)
            return -1;
        ssize_t n = send(fd, p, len, MSG_NOSIGNAL);
        if (n <= 0) {
            if (n < 0 && errno == EINTR)
                continue;
            return -1;
        }
        p += n;
        len -= (size_t)n;
    }
    return 0;
}

static int
read_some(int fd, char *buf, size_t cap)
{
    for (;;) {
        if (wait_fd(fd, POLLIN) < 0)
            return -1;
        ssize_t n = recv(fd, buf, cap, 0);
        if (n < 0 && errno == EINTR)
            continue;
        return (int)n;
    }
}

static int
connect_sock(void)
{
    struct sockaddr_un sa;
    memset(&sa, 0, sizeof(sa));
    sa.sun_family = AF_UNIX;
    if (strlen(stash_socket) >= sizeof(sa.sun_path)) {
        set_error("socket path too long");
        return -1;
    }
    strlcpy(sa.sun_path, stash_socket, sizeof(sa.sun_path));
    int fd = socket(AF_UNIX, SOCK_STREAM, 0);
    if (fd < 0) {
        set_error("socket: %s", strerror(errno));
        return -1;
    }
    if (connect(fd, (struct sockaddr *)&sa, sizeof(sa)) < 0) {
        set_error("connect: %s", strerror(errno));
        close(fd);
        return -1;
    }
    return fd;
}

static int
call_api(const char *method, const char *req_json, char **resp_out, size_t *resp_len)
{
    int fd = connect_sock();
    if (fd < 0)
        return -1;

    size_t body_len = strlen(req_json);
    char hdr[128];
    int hlen = snprintf(hdr, sizeof(hdr), "API %s %zu\n", method, body_len);
    if (hlen <= 0 || (size_t)hlen >= sizeof(hdr) ||
        write_all(fd, hdr, (size_t)hlen) < 0 ||
        write_all(fd, req_json, body_len) < 0) {
        set_error("send failed");
        close(fd);
        return -1;
    }

    char line[256];
    size_t used = 0;
    char *nl = NULL;
    while (!nl && used + 1 < sizeof(line)) {
        int n = read_some(fd, line + used, sizeof(line) - 1 - used);
        if (n <= 0)
            break;
        used += (size_t)n;
        line[used] = '\0';
        nl = strchr(line, '\n');
    }
    if (!nl) {
        set_error("bad reply");
        close(fd);
        return -1;
    }
    *nl = '\0';
    if (strncmp(line, "ERR ", 4) == 0) {
        set_error("%s", line + 4);
        close(fd);
        return -1;
    }
    if (strncmp(line, "OK ", 3) != 0) {
        set_error("bad reply: %s", line);
        close(fd);
        return -1;
    }
    unsigned long n = strtoul(line + 3, NULL, 10);
    if (n > STASHSVC_MAX_REPLY) {
        set_error("reply too large");
        close(fd);
        return -1;
    }
    char *buf = malloc(n + 1);
    if (!buf) {
        set_error("out of memory");
        close(fd);
        return -1;
    }
    size_t got = used - (size_t)((nl + 1) - line);
    if (got > n)
        got = n;
    if (got > 0)
        memcpy(buf, nl + 1, got);
    while (got < n) {
        int r = read_some(fd, buf + got, n - got);
        if (r <= 0) {
            free(buf);
            set_error("truncated reply");
            close(fd);
            return -1;
        }
        got += (size_t)r;
    }
    buf[n] = '\0';
    close(fd);
    *resp_out = buf;
    if (resp_len) *resp_len = n;
    return 0;
}

// --------------------------------------------------------------------------
// Minimal JSON field extraction (stash.svc outputs compact Go JSON)

static int
json_bool(const char *json, const char *key)
{
    char pat[64];
    snprintf(pat, sizeof(pat), "\"%s\":", key);
    const char *p = strstr(json, pat);
    if (!p) return 0;
    p += strlen(pat);
    return strncmp(p, "true", 4) == 0;
}

static int64_t
json_int64(const char *json, const char *key)
{
    char pat[64];
    snprintf(pat, sizeof(pat), "\"%s\":", key);
    const char *p = strstr(json, pat);
    if (!p) return 0;
    return strtoll(p + strlen(pat), NULL, 10);
}

static char *
json_str_span(const char *json, const char *key, size_t *out_len)
{
    char pat[64];
    snprintf(pat, sizeof(pat), "\"%s\":\"", key);
    const char *p = strstr(json, pat);
    if (!p) return NULL;
    p += strlen(pat);
    const char *e = strchr(p, '"');
    if (!e) return NULL;
    *out_len = (size_t)(e - p);
    return (char *)p;
}

// --------------------------------------------------------------------------
// Public API

int
stashsvc_ping(void)
{
    int fd = connect_sock();
    if (fd < 0)
        return -1;
    if (write_all(fd, "PING\n", 5) < 0) {
        set_error("send failed");
        close(fd);
        return -1;
    }
    char buf[32];
    int n = read_some(fd, buf, sizeof(buf) - 1);
    close(fd);
    if (n <= 0) {
        set_error("no reply");
        return -1;
    }
    buf[n] = '\0';
    return strncmp(buf, "OK", 2) == 0 ? 0 : -1;
}

int
stashsvc_get(const char *root, const char *name,
             uint8_t **out_val, size_t *out_len,
             int64_t *out_updated, int64_t *out_expires)
{
    if (!root || !name || !out_val) {
        set_error("invalid argument");
        return -1;
    }
    char req[384];
    int rlen = snprintf(req, sizeof(req),
                        "{\"root\":\"%s\",\"name\":\"%s\"}", root, name);
    if (rlen <= 0 || (size_t)rlen >= sizeof(req)) {
        set_error("request too long");
        return -1;
    }
    char *resp = NULL;
    if (call_api("Get", req, &resp, NULL) < 0)
        return -1;
    int found = json_bool(resp, "found");
    if (!found) {
        free(resp);
        *out_val = NULL;
        if (out_len) *out_len = 0;
        if (out_updated) *out_updated = 0;
        if (out_expires) *out_expires = 0;
        return 0;
    }
    if (out_updated) *out_updated = json_int64(resp, "updated");
    if (out_expires) *out_expires = json_int64(resp, "expires");
    size_t blen = 0;
    const char *b64 = json_str_span(resp, "value", &blen);
    uint8_t *val = NULL;
    size_t vlen = 0;
    if (b64 && blen > 0) {
        val = b64_decode(b64, blen, &vlen);
        if (!val) {
            free(resp);
            set_error("bad base64");
            return -1;
        }
    } else {
        val = calloc(1, 1);
        vlen = 0;
    }
    free(resp);
    *out_val = val;
    if (out_len) *out_len = vlen;
    return 1;
}

int
stashsvc_put(const char *root, const char *name,
             const void *val, size_t len, int64_t ttl_sec)
{
    if (!root || !name || (!val && len > 0)) {
        set_error("invalid argument");
        return -1;
    }
    char *b64 = b64_encode(val ? (const uint8_t *)val : (const uint8_t *)"", len);
    if (!b64) {
        set_error("out of memory");
        return -1;
    }
    size_t cap = strlen(root) + strlen(name) + strlen(b64) + 128;
    char *req = malloc(cap);
    if (!req) {
        free(b64);
        set_error("out of memory");
        return -1;
    }
    if (ttl_sec > 0) {
        snprintf(req, cap,
                 "{\"root\":\"%s\",\"name\":\"%s\",\"value\":\"%s\",\"ttl_sec\":%lld}",
                 root, name, b64, (long long)ttl_sec);
    } else {
        snprintf(req, cap,
                 "{\"root\":\"%s\",\"name\":\"%s\",\"value\":\"%s\"}",
                 root, name, b64);
    }
    free(b64);
    char *resp = NULL;
    int rc = call_api("Put", req, &resp, NULL);
    free(req);
    free(resp);
    return rc;
}

int
stashsvc_delete(const char *root, const char *name)
{
    if (!root || !name) {
        set_error("invalid argument");
        return -1;
    }
    char req[384];
    int rlen = snprintf(req, sizeof(req),
                        "{\"root\":\"%s\",\"name\":\"%s\"}", root, name);
    if (rlen <= 0 || (size_t)rlen >= sizeof(req)) {
        set_error("request too long");
        return -1;
    }
    char *resp = NULL;
    if (call_api("Delete", req, &resp, NULL) < 0)
        return -1;
    int deleted = json_bool(resp, "deleted");
    free(resp);
    return deleted ? 1 : 0;
}

int
stashsvc_get_person(uint64_t person_id, const char *name,
                    uint8_t **out_val, size_t *out_len)
{
    if (person_id == 0) {
        set_error("invalid person_id");
        return -1;
    }
    char root[32];
    snprintf(root, sizeof(root), "person:%llu", (unsigned long long)person_id);
    return stashsvc_get(root, name, out_val, out_len, NULL, NULL);
}

int
stashsvc_put_person(uint64_t person_id, const char *name,
                    const void *val, size_t len)
{
    if (person_id == 0) {
        set_error("invalid person_id");
        return -1;
    }
    char root[32];
    snprintf(root, sizeof(root), "person:%llu", (unsigned long long)person_id);
    return stashsvc_put(root, name, val, len, 0);
}
