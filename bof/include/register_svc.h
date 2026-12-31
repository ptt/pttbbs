/*
 * register_svc.h - the client of register.svc (bof/service/register).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_REGISTER_SVC_H
#define INCLUDE_REGISTER_SVC_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

/* register.svc: the codes mailed to verify an email (purpose: register,
 * contact, verify, unlock or confirm). -1 with register_svc_last_error(), e.g.
 * bbs_wrong_code, bbs_code_expired, bbs_too_many_tries, bbs_rate_limited. */
const char *register_svc_last_error(void);
int register_svc_email_send(const char *purpose, uint32_t person, const char *ip,
                            const char *email, char *ticket, size_t ticketsz);
/* etc/email/contact, etc/email/auto_approve: whether email may be a
 * contact email, and whether it approves the account. */
int register_svc_email_policy(const char *email, bool *contact, bool *auto_approve);
int register_svc_email_resend(const char *ticket);
int register_svc_email_check(const char *ticket, const char *code, uint32_t *person);
/* /recover: a code for a new password, mailed only if the account verified
 * the email (the reply is the same either way); the IDs of an email. */
int register_svc_recover_send(const char *userid, const char *email, const char *ip,
                              char *ticket, size_t ticketsz);
int register_svc_forgot_id(const char *email, const char *ip);
/* How the site accepts accounts, in the order to offer: "manual,email,sms". */
int register_svc_methods(char *out, size_t outsz);
/* SMS: the status of person ("none", "pending
 * <url>" or "expired <days>"), a code sent to phone (09...), its check. The
 * url is where to get the code, "" if it is sent to the phone. */
int register_svc_sms_status(uint32_t person, char *out, size_t outsz);
int register_svc_sms_send(uint32_t person, const char *ip, const char *phone,
                          char *url, size_t urlsz);
int register_svc_sms_check(uint32_t person, const char *code);
#define REGISTER_TICKET_SIZE (64)
#define REGISTER_SMS_URL_SIZE (256)

#endif
