/*
 * register_svc.c - the client of register.svc. See bof/include/register_svc.h,
 * and bof/service/register/daemon for the commands.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "client_int.h"
#include "svcmsg.h"

#define REGISTER_TIMEOUT_MS  (15000)  // a mail is sent before the reply
#define REGISTER_UNAVAILABLE "bbs_register_unavailable"

static const char *last_error = svc_nothing;

const char *
register_svc_last_error(void)
{
    return last_error;
}

static int
fail(const char *error)
{
    svc_keep(&last_error, error);
    return -1;
}

// Does a command; reply (NULL: not wanted) is to free if it returns 0.
static int
call(const char *command, svcmsg_t *req, svcmsg_t *reply)
{
    int r = svcmsg_ask(GET_SVC_SOCKET(register), command, req, reply,
                       &last_error, REGISTER_TIMEOUT_MS);
    return r < 0 && !last_error[0] ? fail(REGISTER_UNAVAILABLE) : r;
}

// Does a command whose reply is the text key, not empty.
static int
call_text(const char *command, svcmsg_t *req, const char *key, char *out,
          size_t outsz)
{
    svcmsg_t reply;
    const char *v;
    int ok;

    if (call(command, req, &reply) < 0)
        return -1;
    v = svcmsg_get(&reply, key, NULL);
    ok = v && *v && strlcpy(out, v, outsz) < outsz;
    svcmsg_free(&reply);
    return ok ? 0 : fail(REGISTER_UNAVAILABLE);
}

static int
word_ok(const char *s, size_t max)
{
    return s && *s && strlen(s) < max && !strpbrk(s, " \t\r\n");
}

static int
email_ok(const char *s)
{
    return word_ok(s, (size_t)bof_site_limits.bbs_email_max_length + 1);
}

static void
add_ip(svcmsg_t *m, const char *ip)
{
    if (word_ok(ip, 64))
        svcmsg_add_str(m, "ip", ip);
}

int
register_svc_email_send(const char *purpose, uint32_t person, const char *ip,
                        const char *email, char *ticket, size_t ticketsz)
{
    svcmsg_t m = { 0 };

    if (!word_ok(purpose, 16) || !email_ok(email))
        return fail("bad_request");
    svcmsg_add_str(&m, "purpose", purpose);
    svcmsg_add_int(&m, "person_id", person);
    add_ip(&m, ip);
    svcmsg_add_str(&m, "email", email);
    return call_text("EMAIL_SEND", &m, "ticket", ticket, ticketsz);
}

int
register_svc_email_policy(const char *email, bool *contact, bool *auto_approve)
{
    svcmsg_t m = { 0 }, reply;

    if (!email_ok(email))
        return fail("bad_request");
    svcmsg_add_str(&m, "email", email);
    if (call("EMAIL_POLICY", &m, &reply) < 0)
        return -1;
    *contact = svcmsg_get_int(&reply, "contact", 0) != 0;
    *auto_approve = svcmsg_get_int(&reply, "auto_approve", 0) != 0;
    svcmsg_free(&reply);
    return 0;
}

int
register_svc_email_resend(const char *ticket)
{
    svcmsg_t m = { 0 }, reply;
    int n;

    if (!word_ok(ticket, 64))
        return fail("bbs_code_expired");
    svcmsg_add_str(&m, "ticket", ticket);
    if (call("EMAIL_RESEND", &m, &reply) < 0)
        return -1;
    n = (int)svcmsg_get_int(&reply, "sends", 0);
    svcmsg_free(&reply);
    return n;
}

int
register_svc_email_check(const char *ticket, const char *code, uint32_t *person)
{
    svcmsg_t m = { 0 }, reply;
    int64_t id;

    if (!word_ok(ticket, 64) || !code || strlen(code) > 64)
        return fail("bbs_code_expired");
    svcmsg_add_str(&m, "ticket", ticket);
    svcmsg_add_str(&m, "code", code);
    if (call("EMAIL_CHECK", &m, &reply) < 0)
        return -1;
    id = svcmsg_get_int(&reply, "person_id", -1);
    svcmsg_free(&reply);
    if (person) {
        if (id < 0 || id > UINT32_MAX)
            return fail(REGISTER_UNAVAILABLE);
        *person = (uint32_t)id;
    }
    return 0;
}

int
register_svc_recover_send(const char *userid, const char *email, const char *ip,
                          char *ticket, size_t ticketsz)
{
    svcmsg_t m = { 0 };

    if (!word_ok(userid,
                 (size_t)bof_site_limits.actor_name_max_length + 1) ||
        !email_ok(email))
        return fail("bad_request");
    svcmsg_add_str(&m, "person_name", userid);
    svcmsg_add_str(&m, "email", email);
    add_ip(&m, ip);
    return call_text("RECOVER_SEND", &m, "ticket", ticket, ticketsz);
}

int
register_svc_forgot_id(const char *email, const char *ip)
{
    svcmsg_t m = { 0 };

    if (!email_ok(email))
        return fail("bad_request");
    svcmsg_add_str(&m, "email", email);
    add_ip(&m, ip);
    return call("FORGOT_ID", &m, NULL);
}

int
register_svc_methods(char *out, size_t outsz)
{
    svcmsg_t m = { 0 }, reply;
    const char *v;
    bool fits;

    if (call("METHODS", &m, &reply) < 0)
        return -1;
    v = svcmsg_get(&reply, "methods", NULL);
    fits = v && strlcpy(out, v, outsz) < outsz;
    svcmsg_free(&reply);
    return fits ? 0 : fail(REGISTER_UNAVAILABLE);
}

int
register_svc_sms_status(uint32_t person, char *out, size_t outsz)
{
    svcmsg_t m = { 0 }, reply;
    const char *state, *more;

    svcmsg_add_int(&m, "person_id", person);
    if (call("SMS_STATUS", &m, &reply) < 0)
        return -1;
    state = svcmsg_get(&reply, "state", NULL);
    if (!(more = svcmsg_get(&reply, "url", NULL)))
        more = svcmsg_get(&reply, "days", NULL);
    snprintf(out, outsz, "%s%s%s", state ? state : "none", more ? " " : "",
             more ? more : "");
    svcmsg_free(&reply);
    return 0;
}

int
register_svc_sms_send(uint32_t person, const char *ip, const char *phone,
                      char *url, size_t urlsz)
{
    svcmsg_t m = { 0 }, reply;
    const char *v;
    bool fits;

    if (!word_ok(phone, 32))
        return fail("bbs_bad_phone");
    svcmsg_add_int(&m, "person_id", person);
    add_ip(&m, ip);
    svcmsg_add_str(&m, "phone", phone);
    if (call("SMS_SEND", &m, &reply) < 0)
        return -1;
    v = svcmsg_get(&reply, "url", NULL);
    fits = strlcpy(url, v ? v : "", urlsz) < urlsz;
    svcmsg_free(&reply);
    return fits ? 0 : fail(REGISTER_UNAVAILABLE);
}

int
register_svc_sms_check(uint32_t person, const char *code)
{
    svcmsg_t m = { 0 };

    if (!code || strlen(code) > 32)
        return fail("bbs_wrong_code");
    svcmsg_add_int(&m, "person_id", person);
    svcmsg_add_str(&m, "code", code);
    return call("SMS_CHECK", &m, NULL);
}
