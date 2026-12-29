// The client of register.svc (service/register): one command per
// connection, a header line and its payload, then "OK <n>" and n bytes, or
// "ERR <reason>". See include/cmbbs.h.

#include "bbs.h"

#include <poll.h>
#include <sys/socket.h>

#define REGISTER_TIMEOUT_MS  (15000)  // a mail is sent before the reply
#define REGISTER_MAX_REPLY   (4096)

static char last_error[64];

const char *
register_svc_last_error(void)
{
    return last_error;
}

static int
read_some(int fd, char *buf, size_t n, int timeout_ms)
{
    struct pollfd pfd = { .fd = fd, .events = POLLIN };
    int pr;

    do {
        pr = poll(&pfd, 1, timeout_ms);
    } while (pr < 0 && errno == EINTR);
    if (pr <= 0)
        return -1;
    return (int)read(fd, buf, n);
}

// Sends hdr and payload; the reply payload goes to out (NUL-terminated).
// Returns its size, or -1 with the reason in last_error.
static int
call(const char *hdr, const char *payload, char *out, size_t outsz)
{
    char buf[REGISTER_MAX_REPLY + 64];
    size_t got = 0;
    int fd, size;
    char *nl;

    strlcpy(last_error, "bbs_register_unavailable", sizeof(last_error));
    if ((fd = toconnect3(BBSHOME "/run/register.svc.sock", 0,
                         SVC_CONNECT_TIMEOUT_US * 10)) < 0)
        return -1;
    if (towrite(fd, hdr, strlen(hdr)) != (int)strlen(hdr) ||
        (payload && *payload &&
         towrite(fd, payload, strlen(payload)) != (int)strlen(payload))) {
        close(fd);
        return -1;
    }
    shutdown(fd, SHUT_WR);
    for (;;) {
        int r = read_some(fd, buf + got, sizeof(buf) - 1 - got, REGISTER_TIMEOUT_MS);
        if (r < 0) {
            close(fd);
            return -1;
        }
        if (r == 0 || (got += r) >= sizeof(buf) - 1)
            break;
    }
    close(fd);
    buf[got] = '\0';
    if (!(nl = strchr(buf, '\n')))
        return -1;
    *nl = '\0';
    if (strncmp(buf, "ERR ", 4) == 0) {
        strlcpy(last_error, buf + 4, sizeof(last_error));
        return -1;
    }
    if (strncmp(buf, "OK ", 3) != 0 || (size = atoi(buf + 3)) < 0 ||
        (size_t)size > strlen(nl + 1) || (size_t)size >= outsz)
        return -1;
    memcpy(out, nl + 1, size);
    out[size] = '\0';
    last_error[0] = '\0';
    return size;
}

static int
word_ok(const char *s, size_t max)
{
    return s && *s && strlen(s) < max && !strpbrk(s, " \t\r\n");
}

int
register_svc_email_send(const char *purpose, uint32_t person, const char *ip,
                        const char *email, char *ticket, size_t ticketsz)
{
    char hdr[160];

    if (!word_ok(purpose, 16) || !word_ok(email, EMAILSZ)) {
        strlcpy(last_error, "bad_request", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "EMAIL_SEND %s %u %s %zu\n", purpose, person,
             word_ok(ip, 64) ? ip : "-", strlen(email));
    return call(hdr, email, ticket, ticketsz) > 0 ? 0 : -1;
}

int
register_svc_email_policy(const char *email, bool *contact, bool *auto_approve)
{
    char hdr[64], out[32];
    int c = 0, a = 0;

    if (!word_ok(email, EMAILSZ)) {
        strlcpy(last_error, "bad_request", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "EMAIL_POLICY %zu\n", strlen(email));
    if (call(hdr, email, out, sizeof(out)) <= 0 || sscanf(out, "%d %d", &c, &a) != 2)
        return -1;
    *contact = c != 0;
    *auto_approve = a != 0;
    return 0;
}

int
register_svc_email_resend(const char *ticket)
{
    char hdr[96], out[32];

    if (!word_ok(ticket, 64)) {
        strlcpy(last_error, "bbs_code_expired", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "EMAIL_RESEND %s\n", ticket);
    return call(hdr, NULL, out, sizeof(out)) > 0 ? atoi(out) : -1;
}

int
register_svc_email_check(const char *ticket, const char *code, uint32_t *person)
{
    char hdr[96], out[256];
    unsigned long id = 0;

    if (!word_ok(ticket, 64) || !code || strlen(code) > 64) {
        strlcpy(last_error, "bbs_code_expired", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "EMAIL_CHECK %s %zu\n", ticket, strlen(code));
    if (call(hdr, code, out, sizeof(out)) <= 0)
        return -1;
    // "<purpose> <person> <email>"
    if (person) {
        if (sscanf(out, "%*s %lu", &id) != 1 || id > UINT32_MAX) {
            strlcpy(last_error, "bbs_register_unavailable", sizeof(last_error));
            return -1;
        }
        *person = (uint32_t)id;
    }
    return 0;
}

int
register_svc_recover_send(const char *userid, const char *email, const char *ip,
                          char *ticket, size_t ticketsz)
{
    char hdr[128], body[IDLEN + EMAILSZ + 4];

    if (!word_ok(userid, IDLEN + 1) || !word_ok(email, EMAILSZ)) {
        strlcpy(last_error, "bad_request", sizeof(last_error));
        return -1;
    }
    snprintf(body, sizeof(body), "%s %s", userid, email);
    snprintf(hdr, sizeof(hdr), "RECOVER_SEND %s %zu\n",
             word_ok(ip, 64) ? ip : "-", strlen(body));
    return call(hdr, body, ticket, ticketsz) > 0 ? 0 : -1;
}

int
register_svc_forgot_id(const char *email, const char *ip)
{
    char hdr[128], out[8];

    if (!word_ok(email, EMAILSZ)) {
        strlcpy(last_error, "bad_request", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "FORGOT_ID %s %zu\n", word_ok(ip, 64) ? ip : "-",
             strlen(email));
    return call(hdr, email, out, sizeof(out)) >= 0 ? 0 : -1;
}

int
register_svc_sms_status(uint32_t person, char *out, size_t outsz)
{
    char hdr[64];

    snprintf(hdr, sizeof(hdr), "SMS_STATUS %u\n", person);
    return call(hdr, NULL, out, outsz) > 0 ? 0 : -1;
}

int
register_svc_sms_send(uint32_t person, const char *ip, const char *phone,
                      char *session, size_t sessionsz)
{
    char hdr[128];

    if (!word_ok(phone, 32)) {
        strlcpy(last_error, "bbs_bad_phone", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "SMS_SEND %u %s %zu\n", person,
             word_ok(ip, 64) ? ip : "-", strlen(phone));
    return call(hdr, phone, session, sessionsz) > 0 ? 0 : -1;
}

int
register_svc_sms_check(uint32_t person, const char *code)
{
    char hdr[64], out[64];

    if (!code || strlen(code) > 32) {
        strlcpy(last_error, "bbs_wrong_code", sizeof(last_error));
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "SMS_CHECK %u %zu\n", person, strlen(code));
    return call(hdr, code, out, sizeof(out)) > 0 ? 0 : -1;
}
