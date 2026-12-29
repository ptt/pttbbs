/*
 * person_svc.h - the client of person.svc (bof/service/person), which keeps the
 * accounts.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_PERSON_SVC_H
#define INCLUDE_PERSON_SVC_H

#include "bof.h"
#include "bof_const.h"

struct bof_bbs_account_t;
struct bof_bbs_counters_t;

/* person.svc: -1 with person_svc_last_error() (a Lemmy error name). */
void person_svc_set_socket(const char *path);
const char *person_svc_last_error(void);
int  person_svc_register(const struct bof_bbs_account_t *a, const char *ip, uint32_t *person_id);
int  person_svc_set_password(uint32_t person_id, const char *userid, const char *fhash,
                             const char *bhash);
/* Money: -1 if no answer; a short debit without clamp is
 * -1 with bbs_insufficient_money. */
int  person_svc_money(uint32_t person_id, int64_t *balance);
int  person_svc_add_money(uint32_t person_id, int64_t delta, int clamp,
                          const char *reason, int64_t *before, int64_t *after);
int  person_svc_set_money(uint32_t person_id, int64_t balance, const char *reason);
/* Takes debit from one account and gives credit to each of n others, in one
 * write; before and after (n + 1 each, may be NULL) get the balances, of
 * from first. */
int  person_svc_transfer(uint32_t from, int64_t debit, const uint32_t *to, int n,
                         int64_t credit, const char *reason, int64_t *before,
                         int64_t *after);
/* Changes the money, moderation and activity counters of an account at once:
 * deltas, then the values of the fields in set. On success c (may be NULL)
 * gets the counters as they are now, with money_before. */
typedef struct person_adjust_t {
    int64_t money;
    int clamp;                  /* a short debit takes the balance to 0 */
    int badpost, vl_count;
    int64_t numposts, numlogindays;
    unsigned set;               /* PERSON_SET_* */
    int64_t money_v;
    int badpost_v, vl_count_v;
    int64_t numposts_v, numlogindays_v;
    time_t timeviolatelaw, timeremovebadpost, lastlogin, lastseen;
    const char *lasthost;
} person_adjust_t;
#define PERSON_SET_MONEY             (1u << 0)
#define PERSON_SET_BADPOST           (1u << 1)
#define PERSON_SET_VL_COUNT          (1u << 2)
#define PERSON_SET_NUMPOSTS          (1u << 3)
#define PERSON_SET_NUMLOGINDAYS      (1u << 4)
#define PERSON_SET_TIMEVIOLATELAW    (1u << 5)
#define PERSON_SET_TIMEREMOVEBADPOST (1u << 6)
#define PERSON_SET_LASTLOGIN         (1u << 7)
#define PERSON_SET_LASTSEEN          (1u << 8)
#define PERSON_SET_LASTHOST          (1u << 9)
int  person_svc_adjust(uint32_t person_id, const person_adjust_t *a, const char *reason,
                       struct bof_bbs_counters_t *c);
/* The registration (verification) of an account: the fields in set
 * (PERSON_REG_*) and the permission bits, changed at once. */
typedef struct person_registration_t {
    unsigned set;
    const char *email, *justify, *realname, *address, *career;
    uint8_t ua_version;
    uint32_t perm_set, perm_clear;
} person_registration_t;
#define PERSON_REG_EMAIL      (1u << 0)
#define PERSON_REG_JUSTIFY    (1u << 1)
#define PERSON_REG_REALNAME   (1u << 2)
#define PERSON_REG_ADDRESS    (1u << 3)
#define PERSON_REG_CAREER     (1u << 4)
#define PERSON_REG_UA_VERSION (1u << 6)
// The email was verified: it becomes the account's for good.
#define PERSON_REG_EMAIL_VERIFIED (1u << 7)
int  person_svc_set_registration(uint32_t person_id, const person_registration_t *r,
                                 const char *reason, uint32_t *level_after);
/* The personal settings and BBS extra of an account: the fields in set
 * (PERSON_ST_*), the flags, and deltas (results below 0 are 0), at once. */
typedef struct person_settings_t {
    unsigned set;
    const char *nickname, *myangel;
    uint32_t uflag_set, uflag_clear, loginview;
    uint8_t show_nsfw, signature, comment_theme, pager, invisible;
    time_t timesetangel, timeplayangel;
    uint16_t chess_elo_rating;
    int exmailbox, five[3], chc[3];     /* deltas; chess: win, lose, tie */
} person_settings_t;
#define PERSON_ST_NICKNAME      (1u << 0)
#define PERSON_ST_LOGINVIEW     (1u << 1)
#define PERSON_ST_SIGNATURE     (1u << 2)
#define PERSON_ST_COMMENT_THEME (1u << 3)
#define PERSON_ST_PAGER         (1u << 4)
#define PERSON_ST_INVISIBLE     (1u << 5)
#define PERSON_ST_MYANGEL       (1u << 6)
#define PERSON_ST_TIMESETANGEL  (1u << 7)
#define PERSON_ST_TIMEPLAYANGEL (1u << 8)
#define PERSON_ST_ELO           (1u << 9)
#define PERSON_ST_SHOW_NSFW     (1u << 10)
int  person_svc_set_settings(uint32_t person_id, const person_settings_t *s);
/* Sets and clears permission bits at once; -1 if no answer. */
int  person_svc_perms(uint32_t person_id, uint32_t set, uint32_t clear,
                      const char *reason, uint32_t *before, uint32_t *after);
int  person_svc_counters(uint32_t person_id, struct bof_bbs_counters_t *c);
/* Blocked person names of person_id (from person.svc); returns count or -1. */
int  person_svc_blocks(uint32_t person_id, char names[][BOF_PERSON_NAME_SIZE],
                       int max);
/* Blocks (block != 0) or unblocks (0) target_id for person_id; 0 or -1. */
int  person_svc_block(uint32_t person_id, uint32_t target_id, int block);
/* The account as backup has it, but password and 2FA. */
int  person_svc_restore(uint32_t person_id, const struct bof_bbs_account_t *backup);
int  person_svc_set_2fa(uint32_t person_id, uint8_t mode);
/* A new secret (base32) and n backup codes, in mode (0: not on yet). */
int  person_svc_enable_2fa(uint32_t person_id, uint8_t mode, const char *secret,
                           const char *const *codes, int n);
/* A TOTP or backup code (used up then); -1 with incorrect_totp_token. */
int  person_svc_verify_2fa(uint32_t person_id, const char *code);
int  person_svc_change_role(uint32_t person_id, uint32_t set, uint32_t clear,
                            uint32_t *after);
int  person_svc_purge(uint32_t person_id, const char *userid, const char *kind,
                      uint32_t by, const char *reason, char **archive);
int  person_svc_remove(uint32_t person_id, const char *userid, const char *kind,
                       uint32_t by, const char *reason);
int  person_svc_restore_person(uint32_t person_id, const char *userid, uint32_t by);
#define PERSON_STATE_NONE    0
#define PERSON_STATE_ACTIVE  1
#define PERSON_STATE_REMOVED 2
#define PERSON_STATE_PURGED  3
int  person_svc_account_state(uint32_t person_id, const char *userid,
                              int *state, uint32_t *out_id,
                              uint32_t *out_published);
// 0: no account but person_id (0: none) has or had userid; 1: taken;
// 2: looks like another's (1/l, 0/O, ...); -1.
int  person_svc_name_available(const char *userid, uint32_t person_id);
/* 1 if the account is inactive (not used for long: unlock by a code to its
 * email, or a sysop), 0 if not, -1 if it cannot be told. */
int  person_svc_inactive(uint32_t person_id);
int  person_svc_unlock(uint32_t person_id, const char *by);
// 0: account person_id (0: a new one) may verify email; 1: another's;
// 2: blocked; -1.
int  person_svc_email_available(const char *email, uint32_t person_id);
/* The accounts that ever verified email (at most max), oldest first; how
 * many, or -1. *blocked: no new account may verify it. */
typedef struct {
    uint32_t person;
    char     userid[BOF_PERSON_NAME_SIZE];
    int64_t  time;      // first verified
    int      current;   // still its contact email
    int      deleted;
} person_email_user_t;
int  person_svc_email_users(const char *email, person_email_user_t *u, int max,
                            int *blocked);
/* What a sysop decided (PERSON_RENAME_*): the new userid may look like
 * another's; the old one is given up for others. */
#define PERSON_RENAME_LOOKALIKE 1
#define PERSON_RENAME_RELEASE   2
int  person_svc_rename(uint32_t person_id, const char *from, const char *to,
                       int flags);
#define PERSON_VERIFY_KEY_MAX 160
typedef struct {
    uint32_t person;
    int32_t  method;
    int64_t  time;
    int      deleted;   // the account (person_svc_verified_by())
    char     key[PERSON_VERIFY_KEY_MAX + 1];
} person_verification_t;
/* Records that person_id verified key by method at t (0: now); key "":
 * forgets it. 0 or -1. */
int  person_svc_verify_set(uint32_t person_id, int32_t method, const char *key,
                           int64_t t);
/* What person_id verified, at most max; how many, or -1. */
int  person_svc_verifications(uint32_t person_id, person_verification_t *v,
                              int max);
/* Telnet logins: PERSON_LOGIN_OK (person_id set), PERSON_LOGIN_2FA
 * (a code to check with the nonce), or -1 (incorrect_login,
 * incorrect_totp_token, bbs_account_locked, not_logged_in, or
 * bbs_person_unavailable). */
#define PERSON_LOGIN_OK  1
#define PERSON_LOGIN_2FA 2
int  person_svc_check_login(const char *userid, const char *password,
                            const char *ip, uint32_t *person_id,
                            char *nonce, size_t nonce_sz);
int  person_svc_check_totp(const char *nonce, const char *code, uint32_t *person_id);
/* The account of a person, deleted too (-1: not an account, or no answer). */
int  person_svc_person(uint32_t person_id, uint32_t *firstlogin,
                       char *name, size_t name_sz, int *deleted);
int  person_svc_account(uint32_t person_id, struct bof_bbs_account_t *a);
/* How long a call waits for the reply (ms <= 0: the default, 5s). */
void person_svc_set_timeout_ms(int ms);
/* 0 if person.svc answers. */
int  person_svc_ping(void);
/* Registration forms (reviewed by hand) kept by person.svc. */
int  person_svc_regform_submit(uint32_t person_id, const char *realname,
                               const char *career, const char *address,
                               const char *email, const char *lasthost);
int  person_svc_regform_count(void);
int  person_svc_regform_pending(uint32_t person_id);
typedef struct {
    uint32_t app_id;
    uint32_t person_id;
    char     realname[64];
    char     career[128];
    char     address[168];
    char     email[64];
    char     lasthost[32];
} person_regform_t;
int  person_svc_regform_get(uint32_t person_id, person_regform_t *out);
int  person_svc_regform_get_any(uint32_t person_id, person_regform_t *out);
/* Drops the pending form, if any, without telling the person. To approve or
 * deny it: bofsvc_review_regform(). */
int  person_svc_regform_delete(uint32_t person_id, uint32_t admin_id);
int  person_svc_regform_list_ids(char userids[][BOF_PERSON_NAME_SIZE], int max);
/* For programs that act on accounts: exits unless the person SHM is built
 * and person.svc answers, as attach_SHM() exits without SHM; then "not
 * found" means the account is gone, not that person.svc is down. */
void require_person_svc(void);
/* Up to max accounts from person from on, in order of their IDs; returns how
 * many (0: no more), or -1. */
int  person_svc_list_accounts(uint32_t from, int max, struct bof_bbs_account_t *out);

#endif
