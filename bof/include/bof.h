/*
 * bof.h - Birds Of Feather: the meta layer between BBS and community systems.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * bof is what a BBS user interface (mbbsd over telnet, a web front end, a
 * Lemmy gateway) calls to read and change the boards, posts, comments and
 * people of a site. Its API follows Lemmy (https://join-lemmy.org/docs/,
 * API v3): the same entities (person, community, post, comment, post_like),
 * the same field and method names (CreatePost, DeletePost, RemovePost,
 * LockPost, ...), and Lemmy's error names. What Lemmy cannot express follows
 * Reddit, then Discourse; BBS-only fields are prefixed with bbs_.
 *
 * The API is in-process C (no IPC), as a telnet UI calls it for every key
 * press. Behind it, a site's data may live in the files of a classic BBS
 * (.DIR, boards/, the time capsule) or in services such as nest.svc.
 *
 * All text fields and string arguments in this API are UTF-8 regardless of
 * the program's memory encoding (MB_IS_*). Files passed by path
 * (bbs_content_path, bbs_body_path, bbs_file) and cached post/mail files
 * stay in the site's storage encoding. BBS callers in another memory
 * encoding use include/bof_compat.h and site/include/site_convert.h.
 *
 * See bof/README.md.
 */

#ifndef INCLUDE_BOF_H
#define INCLUDE_BOF_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/* The types of comments in the files of posts: push, boo and arrow. */
enum {
    RECTYPE_GOOD,
    RECTYPE_BAD,
    RECTYPE_ARROW,

    RECTYPE_SIZE,
    RECTYPE_MAX     = RECTYPE_SIZE - 1,
    RECTYPE_DEFAULT = RECTYPE_GOOD,
};

/* What bof_files_delete_content() returns. */
#define DELETE_FILE_CONTENT_SUCCESS (0)
#define DELETE_FILE_CONTENT_FAILED  (-1)
#define DELETE_FILE_CONTENT_BACKUP_FAILED  (1)
#define IS_DELETE_FILE_CONTENT_OK(x) ((x) != DELETE_FILE_CONTENT_FAILED)

/* What bof_files_restore_content() returns. */
#define RESTORE_FILE_CONTENT_SUCCESS   (0)
#define RESTORE_FILE_CONTENT_FAILED    (-1)
#define RESTORE_FILE_CONTENT_NOT_FOUND (1)

#define BOF_VERSION "0.1.0"

/* ------------------------------------------------------------------------
 * Errors
 * ------------------------------------------------------------------------ */

/* Results of bof calls. Errors are Lemmy's (bof_error_name() returns the
 * name Lemmy uses, e.g. "couldnt_find_post"). */
typedef enum bof_error_t {
    BOF_OK = 0,
    BOF_ERR_UNKNOWN,                /* unknown */
    BOF_ERR_INVALID_BODY_FIELD,     /* invalid_body_field: a bad request */
    BOF_ERR_NOT_FOUND,              /* not_found */
    BOF_ERR_COULDNT_FIND_COMMUNITY, /* couldnt_find_community */
    BOF_ERR_COULDNT_FIND_POST,      /* couldnt_find_post */
    BOF_ERR_COULDNT_FIND_COMMENT,   /* couldnt_find_comment */
    BOF_ERR_COULDNT_UPDATE_POST,    /* couldnt_update_post */
    BOF_ERR_NOT_A_MODERATOR,        /* not_a_moderator */
    BOF_ERR_NO_POST_EDIT_ALLOWED,   /* no_post_edit_allowed */
    BOF_ERR_LOCKED,                 /* locked */
    BOF_ERR_COULDNT_CREATE_POST,    /* couldnt_create_post */
    BOF_ERR_COULDNT_CREATE_COMMENT, /* couldnt_create_comment */
    BOF_ERR_BBS_READ_ONLY,          /* bbs_read_only: the files are read only */
    BOF_ERR_COULDNT_UPDATE_COMMENT, /* couldnt_update_comment */
    /* bbs_storage_not_supported: not by the storage backend */
    BOF_ERR_BBS_STORAGE_NOT_SUPPORTED,
    BOF_ERR_NO_COMMENT_EDIT_ALLOWED, /* no_comment_edit_allowed */
    BOF_ERR_COULDNT_CREATE_REPORT,  /* couldnt_create_report */
    BOF_ERR_BBS_ALREADY_REPORTED,   /* bbs_already_reported: by them, open */
    BOF_ERR_COULDNT_RESOLVE_REPORT, /* couldnt_resolve_report */
    BOF_ERR_RATE_LIMITED,           /* rate_limit_error */
    BOF_ERR_COULDNT_FIND_PERSON,    /* couldnt_find_person */
    BOF_ERR_BANNED_FROM_COMMUNITY,  /* banned_from_community (muted) */
    BOF_ERR_BBS_NOT_ALLOWED,        /* bbs_not_allowed: by a BBS rule */
    BOF_ERR_NOT_AN_ADMIN,           /* not_an_admin */
    BOF_ERR_COULDNT_UPDATE_COMMUNITY, /* couldnt_update_community */
    BOF_ERR_BBS_POST_TOO_LARGE,     /* bbs_post_too_large: no room for more
                                       comments (nest.svc's limit of lines) */
    /* The limits of crossposts (bof_check_crosspost()). */
    BOF_ERR_BBS_ALREADY_CROSSPOSTED,      /* bbs_already_crossposted */
    BOF_ERR_BBS_CROSSPOST_BACK_TO_ORIGIN, /* bbs_crosspost_back_to_origin */
    BOF_ERR_BBS_CROSSPOST_PERSON_LIMIT,   /* bbs_crosspost_person_limit */
    BOF_ERR_BBS_CROSSPOST_POST_LIMIT,     /* bbs_crosspost_post_limit */
    /* bbs_community_locked: the community is locked for maintenance
     * (nest.ctl lock-community); it can be read but not written. */
    BOF_ERR_BBS_COMMUNITY_LOCKED,
    BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE,   /* couldnt_find_private_message */
    BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE, /* couldnt_create_private_message */
    BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE, /* couldnt_update_private_message */
    /* bbs_mailbox_locked: mailbox.ctl lock, while it is imported or put
     * back; it can be read but not changed. */
    BOF_ERR_BBS_MAILBOX_LOCKED,
    /* community_already_exists: also when only '-' or the case differ
     * (brdname_community_name()). */
    BOF_ERR_COMMUNITY_ALREADY_EXISTS,
    /* couldnt_update_user: what a service keeps of an account did not
     * follow it (deleted, renamed or restored), see bof_purge_person(). */
    BOF_ERR_COULDNT_UPDATE_USER,
    /* bbs_link_already_exists: the group already links to this board. */
    BOF_ERR_BBS_LINK_ALREADY_EXISTS,
    /* bbs_person_unavailable: person.svc, which keeps the accounts, did
     * not answer. */
    BOF_ERR_BBS_PERSON_UNAVAILABLE,
    /* bbs_insufficient_money: a debit larger than the balance, without
     * clamp; nothing changed. */
    BOF_ERR_BBS_INSUFFICIENT_MONEY,
    BOF_ERR_USER_ALREADY_EXISTS,    /* user_already_exists */
    /* bbs_registration_limit: too many accounts made today, this hour, or
     * from the IP (person.svc). */
    BOF_ERR_BBS_REGISTRATION_LIMIT,
    BOF_ERR_BBS_TOO_MANY_USERS,     /* bbs_too_many_users: the person SHM is full */
    BOF_ERR_INCORRECT_LOGIN,        /* incorrect_login */
    BOF_ERR_PASSWORDS_DONT_MATCH,   /* passwords_dont_match */
    BOF_ERR_INCORRECT_TOTP_TOKEN,   /* incorrect_totp_token */
    BOF_ERR_BBS_NO_2FA,             /* bbs_no_2fa: no secret set up */
    BOF_ERR_EMAIL_ALREADY_EXISTS,   /* email_already_exists: another's */
    BOF_ERR_BBS_EMAIL_BLOCKED,      /* bbs_email_blocked */
    /* bbs_mail_quota_exceeded: no free mails left today; not Lemmy's
     * rate_limit_error, as trying again soon does not help. */
    BOF_ERR_BBS_MAIL_QUOTA_EXCEEDED,
    /* bbs_bof_unavailable: bof.svc, which has the rules, did not answer. */
    BOF_ERR_BBS_BOF_UNAVAILABLE,
    BOF_ERR_BBS_RECIPIENT_REJECTED, /* bbs_recipient_rejected: takes none of
                                       the sender */
    BOF_ERR_BBS_MAILBOX_FULL,       /* bbs_mailbox_full: of the recipient */
    BOF_ERR_MAX
} bof_error_t;

/* Returns the Lemmy name of an error, e.g. "couldnt_find_post". */
const char *bof_error_name(bof_error_t err);

/* The result of the last write (BOF_OK if it succeeded), for callers that
 * only know that a write failed (e.g. to tell bbs_community_locked). */
bof_error_t bof_last_write_error(void);

/* Room for the names of communities (boards) and of the files of posts. */
#define BOF_COMMUNITY_NAME_MAX 16
#define BOF_PERSON_NAME_SIZE 16
#define BOF_POST_FILE_MAX 32

/* ------------------------------------------------------------------------
 * People
 * ------------------------------------------------------------------------ */

/* A person (Lemmy's person.id, an int32 serial never reused), given by
 * person.svc. 0 means unknown, the system, or not
 * given yet. The BBS account behind a person (Lemmy's local_user) is its
 * person ID and firstlogin (bof_bbs_local_person()). */
typedef int32_t bof_person_id_t;

/* A person as Lemmy shows one (GetPersonDetails), with what the rules of
 * the BBS need (bof_can()); nothing private (no mail address, real
 * name, IP or money). Texts are UTF-8. */
typedef struct bof_person_t {
    bof_person_id_t id;        /* from person.svc; 0 if not given yet */
    char name[BOF_PERSON_NAME_SIZE];    /* the BBS userid */
    char display_name[64];     /* the BBS nickname */
    int64_t published;         /* when the account was made (firstlogin) */
    int admin;                 /* Lemmy's admin: a sysop of the BBS */
    /* BBS: the account (as bof_actor_t.bbs_local_user), its permissions
     * (userlevel) and the counts the rules of boards look at. */
    uint64_t bbs_local_user;
    uint32_t bbs_perms;
    int bbs_numlogindays;
    int bbs_numposts;
    int bbs_badpost;
    int show_nsfw;              /* Lemmy's local_user: the BBS's over 18 */
    /* Lemmy's deleted: the account is gone; then only id, name and
     * bbs_local_user may be known. */
    int deleted;
} bof_person_t;

/* Lemmy's GetPersonDetails (the person only): from the BBS accounts.
 * Errors: couldnt_find_person. */
bof_error_t bof_get_person(const char *name, bof_person_t *out);

/* A person a request names, as Lemmy names one by its person ID; the BBS
 * may name it by its userid or account instead. Give any of them; those
 * given must be the same person. */
typedef struct bof_person_ref_t {
    bof_person_id_t id;
    const char *name;           /* BBS userid */
    uint64_t bbs_local_user;    /* BBS: the account (bof_bbs_local_person()) */
} bof_person_ref_t;

/* BBS: the person ref names, from the accounts (person SHM), or person.svc
 * for a person ID or a deleted account (then out->deleted). Errors:
 * invalid_body_field (nothing given, or not one person),
 * couldnt_find_person, bbs_storage_not_supported (a person ID without
 * person.svc). */
bof_error_t bof_bbs_resolve_person(const bof_person_ref_t *ref,
                                   bof_person_t *out);

/* BBS: the person ID of an account (bbs_local_user); 0 if none. */
bof_person_id_t bof_bbs_person_id(uint64_t bbs_local_user);

/* BBS: the account of person_id made at firstlogin, as bbs_local_user
 * names it. */
static inline uint64_t
bof_bbs_local_person(int person_id, uint32_t firstlogin)
{
    return (uint64_t)firstlogin << 32 | (uint32_t)person_id;
}


/* Who calls bof (Lemmy's authenticated local user). With bbs_person, bof
 * checks that the actor may do what it asks (as Lemmy does): the rules of
 * the BBS (bof_can()), being the author (no_post_edit_allowed,
 * no_comment_edit_allowed) or a moderator (not_a_moderator); and it takes
 * nothing about a post from the request but its board and file name: the
 * list is the board's own (.DIR), the record is read again from it (by
 * bbs_index if still there, else by the file name), a new post is the
 * actor's (from its title and body alone), a comment is made from what was
 * typed (bbs_text), and edited bodies come from tmp/. Without bbs_person,
 * the caller has checked. For any caller, file names and lists must stay
 * in their board (invalid_body_field). */
typedef struct bof_actor_t {
    bof_person_id_t person_id; /* from person.svc; 0 if not given yet */
    const char *name;          /* BBS userid */
    const char *from;          /* where from (host), for logs; may be NULL */
    /* BBS, for the modlog: how the actor is shown in it (the role, e.g.
     * the moderators of the board, rather than the account, as Lemmy does
     * with hide_modlog_mod_names; NULL: bof_bbs_mod_role() of bbs_person,
     * if given), and whether the account is also hidden in the audit
     * record (police doing police work). */
    const char *bbs_role;
    int bbs_hidden_in_audit;
    /* The BBS account (Lemmy's local_user): bof_bbs_local_person() of its
     * person ID and firstlogin; 0 for the system or unknown. */
    uint64_t bbs_local_user;
    /* The person, for bof to check the rules (bof_can()) itself, as
     * Lemmy does for each call; NULL: the caller has checked them (mbbsd,
     * which also posts for the system where the user could not). */
    const struct bof_person_t *bbs_person;
} bof_actor_t;

/* Lemmy's calls about the actor's own account (with bbs_local_user or
 * name), done through the bof_bbs_* calls below. */
typedef struct bof_save_user_settings_t {
    const char *display_name;   /* NULL: unchanged */
    const int *show_nsfw;       /* NULL: unchanged */
} bof_save_user_settings_t;
bof_error_t bof_save_user_settings(const bof_actor_t *actor,
                                   const bof_save_user_settings_t *req);

/* Errors: passwords_dont_match, incorrect_login (the old one). */
typedef struct bof_change_password_t {
    const char *new_password, *new_password_verify, *old_password;
} bof_change_password_t;
bof_error_t bof_change_password(const bof_actor_t *actor,
                                const bof_change_password_t *req);

/* Lemmy's GenerateTotpSecret: a new 2FA secret for the actor's account,
 * kept but not on until bof_update_totp(); totp_secret_url is for the
 * authenticator (otpauth://), with the secret and the (BBS) backup codes
 * to show. Errors: bbs_not_allowed (2FA is on already). */
#define BOF_BBS_BACKUP_CODES 10
typedef struct bof_totp_secret_t {
    char totp_secret_url[256];
    char bbs_secret[17];
    char bbs_backup_codes[BOF_BBS_BACKUP_CODES][9];
} bof_totp_secret_t;
bof_error_t bof_generate_totp_secret(const bof_actor_t *actor,
                                     bof_totp_secret_t *out);

/* Lemmy's UpdateTotp: with a code of the secret (totp_token), turns 2FA on
 * (in bbs_mode: U_2FA_ALWAYS if 0) or off. Errors: incorrect_totp_token,
 * bbs_no_2fa (no secret generated). */
typedef struct bof_update_totp_t {
    const char *totp_token;
    int enabled;
    uint8_t bbs_mode;
} bof_update_totp_t;
bof_error_t bof_update_totp(const bof_actor_t *actor,
                            const bof_update_totp_t *req);

/* Lemmy's AddAdmin: only a sysop (with bbs_person) makes or unmakes one. */
typedef struct bof_add_admin_t {
    bof_person_ref_t person;
    int added;
} bof_add_admin_t;
bof_error_t bof_add_admin(const bof_actor_t *actor, const bof_add_admin_t *req);

/* Lemmy's BlockPerson: lists or updates the actor's blocked persons. */
typedef struct bof_block_person_t {
    bof_person_ref_t person;
    int block;
} bof_block_person_t;
bof_error_t bof_person_blocks(const bof_actor_t *actor,
                              char names[][16], int max, int *count);
bof_error_t bof_block_person(const bof_actor_t *actor,
                             const bof_block_person_t *req);

/* BBS: changes of an account (Lemmy's local_user and what the BBS keeps
 * beyond it), by the backend of the accounts (bof_person_ops_t): person.svc.
 * Each is done at once: bits are set
 * and cleared, counts added, so that two sessions do not undo each other.
 * The account must exist (couldnt_find_person). With bbs_person, the actor
 * must be one who may (BOF_CAN_ADMINISTER_PERSON) or, for its own settings,
 * password, 2FA and contact details, the person itself (not_an_admin);
 * without it, the caller has checked.
 * Errors also: couldnt_update_user, bbs_person_unavailable. */

/* What becomes of an account, as Lemmy's calls have it. The site says which of
 * its permissions (bbs_perms, bits that bof does not know) that changes. */
typedef enum bof_person_action_t {
    BOF_PERSON_NO_ACTION,
    BOF_PERSON_REGISTER,        /* what a new account begins with */
    BOF_PERSON_ADD_ADMIN,
    BOF_PERSON_REMOVE_ADMIN,
    BOF_PERSON_BAN,
    BOF_PERSON_APPROVE_REGISTRATION_APPLICATION,
    BOF_PERSON_DENY_REGISTRATION_APPLICATION,
    BOF_PERSON_BBS_ALLOW_MODERATOR, /* to be one, of a kind of community */
} bof_person_action_t;

/* *after (may be NULL) gets the permissions as they are then. Errors also:
 * bbs_storage_not_supported (the site has no such action). */
typedef struct bof_bbs_change_person_t {
    bof_person_ref_t person;
    bof_person_action_t action;
    const struct bof_community_t *community;    /* NULL if not about one */
    const char *reason;         /* for the log; may be NULL */
} bof_bbs_change_person_t;
bof_error_t bof_bbs_change_person(const bof_actor_t *actor,
                                  const bof_bbs_change_person_t *req,
                                  uint32_t *after);

/* The roles, or the permissions, as bits of the site: the latter only by
 * bof_site_set_perms(), as the site has to tell what they are. */
typedef struct bof_bbs_set_perms_t {
    bof_person_ref_t person;
    uint32_t set, clear;
    const char *reason;         /* for the log; may be NULL */
} bof_bbs_set_perms_t;
bof_error_t bof_bbs_set_roles(const bof_actor_t *actor,
                              const bof_bbs_set_perms_t *req, uint32_t *after);

/* The 2FA mode (U_2FA_*): 0 turns 2FA off and drops its secret, others
 * need one set up (bbs_no_2fa); person.svc also ends the web logins. */
bof_error_t bof_bbs_set_2fa(const bof_actor_t *actor,
                            const bof_person_ref_t *person, uint8_t mode);

/* 2FA with a new secret (base32, Lemmy's totp_2fa_secret) and its backup
 * codes (BBS), in mode; for admins and tools (users: bof_update_totp()). */
typedef struct bof_bbs_enable_2fa_t {
    bof_person_ref_t person;
    uint8_t mode;
    const char *totp_secret;
    const char *bbs_backup_codes[BOF_BBS_BACKUP_CODES];
} bof_bbs_enable_2fa_t;
bof_error_t bof_bbs_enable_2fa(const bof_actor_t *actor,
                               const bof_bbs_enable_2fa_t *req);

/* Checks a 2FA code of the account: a TOTP code, or a backup code (used
 * up then). Errors: incorrect_totp_token. */
bof_error_t bof_bbs_verify_2fa(const bof_actor_t *actor,
                               const bof_person_ref_t *person,
                               const char *code);

/* The registration: email (Lemmy's local_user.email) and how the account
 * was verified, the fields in set (BOF_BBS_REG_*) and an action at once
 * (e.g. approving it). */
typedef struct bof_bbs_set_registration_t {
    bof_person_ref_t person;
    unsigned set;
    const char *email, *justify, *realname, *address, *career;
    uint8_t ua_version;
    bof_person_action_t action;
    const char *reason;
} bof_bbs_set_registration_t;
#define BOF_BBS_REG_EMAIL      (1u << 0)
#define BOF_BBS_REG_JUSTIFY    (1u << 1)
#define BOF_BBS_REG_REALNAME   (1u << 2)
#define BOF_BBS_REG_ADDRESS    (1u << 3)
#define BOF_BBS_REG_CAREER     (1u << 4)
#define BOF_BBS_REG_UA_VERSION (1u << 6)
/* BBS: the email was verified (a code, or an admin): it becomes the
 * account's for good and must be nobody else's. Not the person's own. */
#define BOF_BBS_REG_EMAIL_VERIFIED (1u << 7)
bof_error_t bof_bbs_set_registration(const bof_actor_t *actor,
                                     const bof_bbs_set_registration_t *req,
                                     uint32_t *level_after);

/* The personal settings (Lemmy's SaveUserSettings: the nickname is the
 * display_name) and the BBS extra: the fields in set (BOF_BBS_ST_*), the
 * flags, and deltas (results below 0 are 0). */
typedef struct bof_bbs_save_settings_t {
    bof_person_ref_t person;
    unsigned set;
    const char *display_name, *myangel;
    uint32_t uflag_set, uflag_clear, loginview;
    uint8_t show_nsfw, signature, comment_theme, pager, invisible;
    int64_t timesetangel, timeplayangel;
    uint16_t chess_elo_rating;
    int exmailbox, five[3], chc[3];     /* deltas; chess: win, lose, tie */
} bof_bbs_save_settings_t;
#define BOF_BBS_ST_DISPLAY_NAME  (1u << 0)
#define BOF_BBS_ST_LOGINVIEW     (1u << 1)
#define BOF_BBS_ST_SIGNATURE     (1u << 2)
#define BOF_BBS_ST_COMMENT_THEME (1u << 3)
#define BOF_BBS_ST_PAGER         (1u << 4)
#define BOF_BBS_ST_INVISIBLE     (1u << 5)
#define BOF_BBS_ST_MYANGEL       (1u << 6)
#define BOF_BBS_ST_TIMESETANGEL  (1u << 7)
#define BOF_BBS_ST_TIMEPLAYANGEL (1u << 8)
#define BOF_BBS_ST_ELO           (1u << 9)
#define BOF_BBS_ST_SHOW_NSFW     (1u << 10)
bof_error_t bof_bbs_save_settings(const bof_actor_t *actor,
                                  const bof_bbs_save_settings_t *req);

/* The counters of an account (Lemmy's person_aggregates and what the BBS
 * counts beyond it) and its money; times are Unix seconds. */
typedef struct bof_bbs_counters_t {
    int64_t money;
    int64_t money_before;       /* what bof_bbs_adjust() started from */
    int badpost, vl_count;
    int64_t numposts, numlogindays;
    int64_t timeviolatelaw, timeremovebadpost, lastlogin, lastseen;
    char lasthost[32];
} bof_bbs_counters_t;

/* Changes counters and money at once (a bad post and its fine): deltas,
 * then the values of the fields in set (BOF_BBS_SET_*). A debit larger
 * than the balance takes it to 0 with clamp, else changes nothing
 * (bbs_insufficient_money). *out (may be NULL) gets them after. */
typedef struct bof_bbs_adjust_t {
    bof_person_ref_t person;
    int64_t money;
    int clamp;
    int badpost, vl_count;
    int64_t numposts, numlogindays;
    unsigned set;
    int64_t money_v;
    int badpost_v, vl_count_v;
    int64_t numposts_v, numlogindays_v;
    int64_t timeviolatelaw, timeremovebadpost, lastlogin, lastseen;
    const char *lasthost;
    const char *reason;         /* of the money, for the logs */
} bof_bbs_adjust_t;
#define BOF_BBS_SET_MONEY             (1u << 0)
#define BOF_BBS_SET_BADPOST           (1u << 1)
#define BOF_BBS_SET_VL_COUNT          (1u << 2)
#define BOF_BBS_SET_NUMPOSTS          (1u << 3)
#define BOF_BBS_SET_NUMLOGINDAYS      (1u << 4)
#define BOF_BBS_SET_TIMEVIOLATELAW    (1u << 5)
#define BOF_BBS_SET_TIMEREMOVEBADPOST (1u << 6)
#define BOF_BBS_SET_LASTLOGIN         (1u << 7)
#define BOF_BBS_SET_LASTSEEN          (1u << 8)
#define BOF_BBS_SET_LASTHOST          (1u << 9)
bof_error_t bof_bbs_adjust(const bof_actor_t *actor,
                           const bof_bbs_adjust_t *req,
                           bof_bbs_counters_t *out);
bof_error_t bof_bbs_get_counters(const bof_person_ref_t *person,
                                 bof_bbs_counters_t *out);

/* BBS: an account with all that its owner and the admins see (Lemmy's person
 * and local_user, and more of the BBS). To register one, id and what person.svc
 * decides are not needed. */
typedef struct bof_bbs_account_t {
    bof_person_id_t id;
    char name[16];
    char display_name[64];
    char email[64];
    int64_t published_at;
    int show_nsfw;
    uint32_t bbs_perms, bbs_roles;
    char bbs_fhash[16], bbs_bhash[72];  /* of the password */
    int bbs_2fa;
    /* The limits of package profile (person.svc), in UTF-8. */
    char bbs_realname[96], bbs_address[256], bbs_career[192];
    char bbs_justify[64];               /* how it was verified */
    int bbs_ua_version;                 /* user agreement */
    uint32_t bbs_uflag, bbs_loginview;
    int bbs_signature, bbs_comment_theme, bbs_pager, bbs_invisible;
    char bbs_myangel[16];
    int64_t bbs_timesetangel, bbs_timeplayangel;
    int64_t bbs_exmailbox;
    int bbs_five[3], bbs_chc[3];        /* win, lose, tie */
    int bbs_chess_elo_rating;
    bof_bbs_counters_t bbs_counters;
} bof_bbs_account_t;

/* BBS: a new account (Lemmy's Register), registering from ip; *person_id gets its person ID. Errors:
 * user_already_exists, bbs_registration_limit, bbs_too_many_users,
 * email_already_exists, bbs_email_blocked (its email, if any). */
bof_error_t bof_bbs_register(const bof_actor_t *actor,
                             const bof_bbs_account_t *a, const char *ip,
                             int *person_id);

/* BBS: whether new accounts are taken now (Lemmy's registration_mode): 1, 0,
 * or -1 if that cannot be told. */
int bof_registration_open(void);

/* BBS: whether a new account may have this name: invalid_body_field,
 * bbs_not_allowed (reserved, etc/reserved.id), user_already_exists (or, with
 * *too_near 1, one that looks alike) or bbs_person_unavailable. */
bof_error_t bof_bbs_check_new_name(const char *name, int *too_near);

/* BBS: bof_bbs_register() with these checks, for a person who verified the
 * email of a: clears what was left of an account of that name, and approves
 * the new one if the site takes that email for it (etc/email/auto_approve).
 * *approved gets 1, 0, or -1 if it should be but could not. */
bof_error_t bof_bbs_create_account(const bof_actor_t *actor,
                                   const bof_bbs_account_t *a, const char *ip,
                                   int *person_id, int *approved);

/* BBS: the account as backup (from a backup of the accounts) has it, but its
 * password and 2FA, at once. Only an account admin, with bbs_person. */
bof_error_t bof_bbs_restore_account(const bof_actor_t *actor,
                                    const bof_person_ref_t *person,
                                    const bof_bbs_account_t *backup);

/* BBS: money from one account to others (red envelopes): debit from from,
 * credit to each of the count persons of to, all or nothing. A debit
 * larger than the balance changes nothing (bbs_insufficient_money). With
 * bbs_person the actor must be from or an account admin. before and after
 * (count + 1 each, may be NULL) get the balances, of from first. */
typedef struct bof_bbs_transfer_t {
    bof_person_ref_t from;
    int64_t debit, credit;
    int count;
    const bof_person_ref_t *to;
    const char *reason;         /* of the payer, for the logs */
} bof_bbs_transfer_t;
bof_error_t bof_bbs_transfer(const bof_actor_t *actor,
                             const bof_bbs_transfer_t *req,
                             int64_t *before, int64_t *after);

/* The password (Lemmy's ChangePassword), as its hashes, those of
 * bof_bbs_account_t; person.svc also ends the web logins. */
typedef struct bof_bbs_set_password_t {
    bof_person_ref_t person;
    const char *bbs_fhash, *bbs_bhash;
} bof_bbs_set_password_t;
bof_error_t bof_bbs_set_password(const bof_actor_t *actor,
                                 const bof_bbs_set_password_t *req);

/* The userid of an account (person.svc keeps the names it had); then
 * bof_bbs_rename_person() for what follows it. bbs_flags (a sysop's
 * decisions): BOF_BBS_RENAME_LOOKALIKE lets it look like another's name,
 * BOF_BBS_RENAME_RELEASE gives the old one up for others.
 * user_already_exists if another account has or had it (or it looks like
 * one of theirs). */
#define BOF_BBS_RENAME_LOOKALIKE 1
#define BOF_BBS_RENAME_RELEASE   2
bof_error_t bof_bbs_rename_account(const bof_actor_t *actor,
                                   const bof_person_ref_t *person,
                                   const char *new_name, unsigned bbs_flags);

/* ------------------------------------------------------------------------
 * Communities
 * ------------------------------------------------------------------------ */

/* Lemmy's community.id: as nest.svc gives it (boards are known by their
 * names, and their places in the board cache are taken again by new
 * boards); none in the files backend. */
typedef int32_t bof_community_id_t;

#define BOF_MODERATORS_MAX 8

/* The most posts pinned in a community. */
#define BOF_BBS_PINNED_MAX 5

/* A community (board) as Lemmy shows one (GetCommunity), with what the
 * rules of the BBS need (bof_can()) and what the BBS keeps of a board
 * beyond them. Texts are UTF-8. */
typedef struct bof_community_t {
    bof_community_id_t id;     /* 0 unless the backend keeps IDs */
    char name[BOF_COMMUNITY_NAME_MAX];
    char title[128];           /* the description of the board */
    int nsfw;                  /* only for adults (BRD_OVER18) */
    int hidden;                /* a hidden board (Lemmy's visibility) */
    /* BBS: its place in the board cache (bid; taken again by a new board
     * once it is removed), its attributes (brdattr) and the permissions to
     * read it (level), whether the system keeps it read only, and the
     * limits for posting (as the board header keeps them). */
    int bbs_board_id;
    uint32_t bbs_attr;
    uint32_t bbs_level;
    int bbs_read_only;
    int bbs_post_limit_logins;
    int bbs_post_limit_badpost;
    /* Its moderators (Lemmy's community_moderator), as person IDs (0: an
     * entry whose account is gone). */
    uint32_t moderators[BOF_MODERATORS_MAX];
    int nmoderators;
    int bbs_group_id;          /* the group it is in (1: the root) */
    char bbs_class[16];        /* shown before the title */
    char bbs_moderator_notes[64];
    int bbs_show_notes;        /* the notes are shown on entering */
    int bbs_lottery;           /* the state of its lottery */
    int bbs_polls;             /* polls open */
    int bbs_comment_pause;     /* seconds between comments */
    int bbs_petition_limit_logins;  /* as the board header keeps them: */
    int bbs_petition_limit_badpost; /* in tens; 255 less the most */
    uint64_t bbs_pinned[BOF_BBS_PINNED_MAX];  /* as the BBS names posts */
} bof_community_t;

/* Lemmy's GetCommunity, by name: from the board cache of the BBS (each
 * process of the BBS attaches it). Errors: couldnt_find_community. */
bof_error_t bof_get_community(const char *name, bof_community_t *out);

/* BBS: the same by its place in the board cache (bbs_board_id, 1-based), for a
 * user interface going through all of them (the lists of boards); its id
 * is left 0, as the backend may have to be asked (bof_bbs_community_id()).
 * Errors: couldnt_find_community. */
bof_error_t bof_bbs_get_community_at(int bbs_board_id, bof_community_t *out);

/* Lemmy's ListCommunities, in the order of the board cache, page by page;
 * hidden boards and boards with a reading level only if bbs_all (the
 * caller then checks BOF_CAN_SEE_COMMUNITY for whom it lists them). */
typedef struct bof_list_communities_t {
    int page;                  /* 1-based, of limit each; 0: the first */
    int limit;
    int bbs_all;
} bof_list_communities_t;

typedef struct bof_list_communities_response_t {
    bof_community_t *communities;   /* by the caller, room for limit */
    int count;
} bof_list_communities_response_t;

bof_error_t bof_list_communities(const bof_list_communities_t *req,
                                 bof_list_communities_response_t *out);

/* The ID of a community (Lemmy's community.id), into *id (0 if none).
 * Errors: couldnt_find_community, bbs_storage_not_supported (the files
 * backend). */
bof_error_t bof_bbs_community_id(const char *name, bof_community_id_t *id);

/* Changing communities. For an actor with a person, the calls check that
 * may (bof_can(): not_an_admin). */

/* The fields of bof_community_t that bof_edit_community() may change. */
#define BOF_COMMUNITY_NAME             (1u << 0)
#define BOF_COMMUNITY_TITLE            (1u << 1)
#define BOF_COMMUNITY_ATTR             (1u << 2)    /* bbs_attr */
#define BOF_COMMUNITY_LEVEL            (1u << 3)
#define BOF_COMMUNITY_MODERATORS       (1u << 4)    /* and nmoderators */
#define BOF_COMMUNITY_MODERATOR_NOTES  (1u << 5)
#define BOF_COMMUNITY_GROUP            (1u << 6)
#define BOF_COMMUNITY_CLASS            (1u << 7)
#define BOF_COMMUNITY_SHOW_NOTES       (1u << 8)
#define BOF_COMMUNITY_LOTTERY          (1u << 9)
#define BOF_COMMUNITY_POLLS            (1u << 10)
#define BOF_COMMUNITY_COMMENT_PAUSE    (1u << 11)
#define BOF_COMMUNITY_POST_LIMITS      (1u << 12)
#define BOF_COMMUNITY_PETITION_LIMITS  (1u << 13)
#define BOF_COMMUNITY_PINNED           (1u << 14)
#define BOF_COMMUNITY_ALL              ((1u << 15) - 1)

/* Lemmy's EditCommunity: changes the fields in set of the board at slot
 * bbs_board_id (1-based), to those of community; the rest of the board, and
 * what the BBS keeps of it that bof does not know, stays. bof writes it into
 * the board list and the board cache, and tells the backend (nest.svc mirrors
 * the slot). The caller keeps what else goes with it (sorting the board
 * cache, ...). A name of "" empties the slot, for a board or link that is
 * deleted (its title may say so). The moderators of the board may do it too.
 * nsfw and hidden go by bbs_attr. Errors: invalid_body_field,
 * couldnt_update_community. */
typedef struct bof_edit_community_t {
    int bbs_board_id;
    const bof_community_t *community;
    uint32_t set;               /* BOF_COMMUNITY_*; 0: just written again */
    uint32_t bbs_attr_mask;     /* the bits of bbs_attr to take; 0: all */
} bof_edit_community_t;

bof_error_t bof_edit_community(const bof_actor_t *actor,
                               const bof_edit_community_t *req);

/* BBS: the settings of a board that its moderators change: its title, the
 * limits of petitions, and the BRD_* below (bof_bbs_get_setting()). Only
 * what is asked changes, of the board as it is now, and each change is
 * noted in the modlog by the role of actor. Nothing is noted if nothing
 * changed. That a moderator who asks for BRD_OVER18 is an adult is for the
 * user interface to check. Errors: couldnt_find_community,
 * not_a_moderator, invalid_body_field, bbs_not_allowed (downvotes while
 * bof_bbs_may_set_downvote() is false), couldnt_update_community. */
typedef struct bof_bbs_edit_settings_t {
    int bbs_board_id;
    const char *title;                  /* NULL: as it is, as those below */
    uint32_t bbs_attr_on, bbs_attr_off; /* BRD_* to set, and to clear */
    const int *fast_comment_pause;      /* 0: off; 5 to 240 seconds */
    const int *post_limit_logins;       /* 0 to 2550, in tens; 0: none */
    const int *post_limit_badpost;      /* at most: 0 to 255; 255: none */
    const int *petition_limit_logins;   /* 0 to 2550, in tens; 0: none */
    const int *petition_limit_badpost;  /* at most: 0 to 255; 255: none */
    const char *cooldown_reason;        /* required when toggling cooldown */
} bof_bbs_edit_settings_t;

bof_error_t bof_bbs_edit_settings(const bof_actor_t *actor,
                                  const bof_bbs_edit_settings_t *req);

#define BOF_SETTING_ALSO_MODERATE (1u << 0)
#define BOF_SETTING_NEEDS_REASON  (1u << 1)
#define BOF_SETTING_FAST_COMMENT  (1u << 2)

/* What the modlog and the user interface call a setting, and its values.
 * Those not here are bof_str_set_title and bof_str_set_petition_limits. */
typedef struct bof_bbs_setting_t {
    const char *key;                    /* API / policy key */
    uint32_t bbs_attr;                  /* a BRD_*, or 0 if not a flag */
    const char *label, *on, *off;
    int ability;                        /* bof_ability_t; 0: MODERATE_COMMUNITY */
    uint8_t flags;                      /* BOF_SETTING_* */
    const char *role;                   /* required role label */
} bof_bbs_setting_t;

/* The setting for attr (non-zero) or key, or NULL if not found. */
const bof_bbs_setting_t *bof_bbs_get_setting(uint32_t attr);
const bof_bbs_setting_t *bof_bbs_get_setting_by_key(const char *key);
/* Whether a board of these BRD_* takes votes at all, or else its downvotes
 * can not be set. */
int bof_bbs_may_set_downvote(uint32_t attr);
/* The limits of petitions of a board, in words. Returns buf. */
char *bof_bbs_petition_limits(const bof_community_t *community, char *buf,
                              size_t sz);

/* BBS: replaces what the moderators of a board write for it, in UTF-8 (NULL
 * or "": removes it), with the modlog. field: the name of a text of
 * BOF_FIELDS (bof_site.h); lists have calls of their own below. */
bof_error_t bof_bbs_set_community_field(const bof_actor_t *actor,
                                       const char *community, const char *field,
                                       const char *text);

/* The types of posts of a board: names of up to 4 columns, which may have
 * samples to start posts from. */
#define BOF_BBS_MAX_POST_TAGS 8
typedef char bof_bbs_post_tag_name_t[16];
typedef struct bof_bbs_post_tag_t {
    const char *name;
    const char *sample;         /* may be NULL */
} bof_bbs_post_tag_t;

/* The name in a line of the list; 0 if it has none. */
int bof_bbs_post_tag_name(const char *line, char *out, size_t sz);
/* Room for BOF_BBS_MAX_POST_TAGS; returns how many, 0 for the default, or
 * -1. */
int bof_bbs_get_post_tags(const char *community,
                           bof_bbs_post_tag_name_t *out);
bof_error_t bof_bbs_set_post_tags(const bof_actor_t *actor,
                                   const char *community,
                                   const bof_bbs_post_tag_t *types, int count);

typedef struct bof_bbs_community_user_t {
    const char *name;
    const char *note;           /* may be NULL */
} bof_bbs_community_user_t;

bof_error_t bof_bbs_set_community_users(const bof_actor_t *actor,
                                        const char *community, const char *field,
                                        const bof_bbs_community_user_t *users,
                                        int count);

/* Lemmy's CreateCommunity: all of community (but its id) into a free slot
 * the caller chose (bbs_board_id), or with bbs_board_id 0 into a new slot
 * after the last; *out gets the slot. */
typedef struct bof_create_community_t {
    int bbs_board_id;                /* 0: a new slot */
    const bof_community_t *community;
} bof_create_community_t;

typedef struct bof_create_community_response_t {
    int bbs_board_id;
} bof_create_community_response_t;

bof_error_t bof_create_community(const bof_actor_t *actor,
                                 const bof_create_community_t *req,
                                 bof_create_community_response_t *out);

/* BBS: takes an account off the moderators of every board, as Lemmy drops
 * the moderator rows (AddModToCommunity, added: false) of a deleted
 * person. They are matched by person ID (the account may be gone already);
 * each board changed is written as bof_edit_community() does, and noted in
 * log/removebm.log with name. *count (if not NULL) gets how many. */
typedef struct bof_bbs_remove_moderator_t {
    uint32_t bbs_person;       /* its person ID */
    const char *name;          /* the BBS userid, for the log */
} bof_bbs_remove_moderator_t;

bof_error_t bof_bbs_remove_moderator(const bof_actor_t *actor,
                                     const bof_bbs_remove_moderator_t *req,
                                     int *count);

/* What the services keep of an account apart from its home (its home/<c>/<id>
 * directory) follows the account through these, so that the BBS calls one
 * place: the mail folder (the gem area user:<id>, gem.svc), the mailbox
 * (mailbox.svc) and the read marks (readmark.svc).
 * Each part is tried; those that fail are noted in the log of accounts and
 * leave couldnt_update_user. */

/* BBS: an account deleted (purge_user_account() moved its home to
 * bbs_home, relative to BBSHOME; NULL: purged/home/<name>), as Lemmy's
 * PurgePerson: what a new account of the userid must not find goes. It is
 * taken off the moderators (as bof_bbs_remove_moderator()), its mail
 * folder is written to bbs_home/man (as it
 * went with the home before gem.svc), its mailbox (whose files went with
 * the home) and its read marks are dropped. */
typedef struct bof_purge_person_t {
    const char *name;          /* the BBS userid */
    uint32_t bbs_person;       /* its person ID, taken before it was deleted */
    const char *bbs_home;
} bof_purge_person_t;

bof_error_t bof_purge_person(const bof_actor_t *actor,
                                 const bof_purge_person_t *req);

/* BBS: an account renamed (its home moved already): its mail folder,
 * mailbox and read marks follow. Lemmy never renames a person. */
typedef struct bof_bbs_rename_person_t {
    const char *name;
    const char *new_name;
} bof_bbs_rename_person_t;

bof_error_t bof_bbs_rename_person(const bof_actor_t *actor,
                                  const bof_bbs_rename_person_t *req);

/* BBS: an account restored with its home (moved back from purged/home):
 * the mail folder in it (home/<c>/<id>/man) goes back to gem.svc, and its
 * mails to mailbox.svc. The read marks readmark.svc kept went as it was
 * purged and do not come back. */
bof_error_t bof_bbs_restore_person(const bof_actor_t *actor, const char *name);

/* What the board header cannot say goes through the calls below, which
 * change the posts and files of the boards, in the backend first: if it
 * fails, nothing is changed, and the caller must not change the header
 * either. */

/* Lemmy's RemoveCommunity: the site takes a board down (it is deleted). Its
 * files go (kept as purged/boards/<name>.tgz); a backend that keeps posts of
 * its own keeps them (bbs_posts_kept), and records who removed it and why,
 * as Lemmy's modlog does. Group leads of the board may do it too, as on
 * PTT. Unlike Lemmy, removed must be 1: a removed board cannot come back,
 * as its name is free for a new board right away (Lemmy keeps the name of
 * a removed community taken). */
typedef struct bof_remove_community_t {
    const char *community;
    int removed;               /* must be 1 */
    const char *reason;        /* may be NULL */
} bof_remove_community_t;

typedef struct bof_remove_community_response_t {
    int bbs_posts_kept;        /* the backend still has its posts */
} bof_remove_community_response_t;

bof_error_t bof_remove_community(const bof_actor_t *actor,
                                 const bof_remove_community_t *req,
                                 bof_remove_community_response_t *out);

/* BBS: renames a board (its directories, and its community where the
 * backend keeps one). Lemmy and Reddit never rename a community; Discourse
 * changes the slug of a category. Group operators of the board may do it
 * too. Errors: couldnt_find_community, couldnt_update_community (e.g. the
 * new name is taken), invalid_body_field. */
typedef struct bof_bbs_rename_community_t {
    const char *community;
    const char *new_name;
} bof_bbs_rename_community_t;

bof_error_t bof_bbs_rename_community(const bof_actor_t *actor,
                                     const bof_bbs_rename_community_t *req);

/* BBS: moves the posts of board from into board to (Discourse moves topics
 * between categories; Lemmy and Reddit cannot), except those whose file
 * name to already has. Both lists are made again. */
typedef struct bof_bbs_merge_communities_t {
    const char *from;
    const char *to;
} bof_bbs_merge_communities_t;

typedef struct bof_bbs_merge_communities_response_t {
    int moved;                 /* posts moved; -1 if not known */
    int collisions;            /* posts left, their file names taken */
} bof_bbs_merge_communities_response_t;

bof_error_t bof_bbs_merge_communities(
    const bof_actor_t *actor, const bof_bbs_merge_communities_t *req,
    bof_bbs_merge_communities_response_t *out);

/* BBS: makes the list of a board (.DIR) again: from its files, or from the
 * backend where the files are its cache. Errors: couldnt_find_community
 * (the backend does not know the board), couldnt_update_community. */
typedef struct bof_bbs_rebuild_community_t {
    const char *community;
} bof_bbs_rebuild_community_t;

typedef struct bof_bbs_rebuild_community_response_t {
    int in_background;         /* started, not done yet */
} bof_bbs_rebuild_community_response_t;

bof_error_t bof_bbs_rebuild_community(
    const bof_actor_t *actor, const bof_bbs_rebuild_community_t *req,
    bof_bbs_rebuild_community_response_t *out);

/* BBS: a symbolic link of board bbs_target_id into group bbs_group_id,
 * stored in .BRD.links and merged into SHM->bchildren. Group leads of
 * bbs_group_id (or admins) may add and remove links; target permissions
 * stay with the target's own gid chain. */
typedef struct bof_bbs_community_link_t {
    int bbs_group_id;
    int bbs_target_id;
    int64_t published;         /* 0: now */
} bof_bbs_community_link_t;

bof_error_t bof_bbs_create_community_link(const bof_actor_t *actor,
                                          const bof_bbs_community_link_t *req);
bof_error_t bof_bbs_delete_community_link(const bof_actor_t *actor,
                                          const bof_bbs_community_link_t *req);
/* BBS: removes every link to or from bbs_board_id (when it is deleted). */
bof_error_t bof_bbs_remove_community_links(const bof_actor_t *actor,
                                           int bbs_board_id, int *count);

/* ------------------------------------------------------------------------
 * The rules of the BBS (who may do what)
 * ------------------------------------------------------------------------ */

typedef struct bof_post_t bof_post_t;

/* What bof asks before it does something for an actor: X(enum, name), Lemmy's
 * actions, else Discourse's (lib/guardian), else BBS. The names are for
 * services and other languages (bof/siteapi in Go): never change one. */
#define BOF_ABILITIES(X) \
    X(SEE_COMMUNITY, see_community) \
    X(CREATE_POST, create_post) \
    X(EDIT_POST, edit_post) \
    X(DELETE_POST, delete_post)                 /* its creator */ \
    X(CREATE_COMMENT, create_comment)           /* on target.post */ \
    X(CREATE_POST_LIKE, create_post_like)       /* on target.post */ \
    X(MODERATE_COMMUNITY, moderate_community) \
    X(EDIT_COMMUNITY, edit_community) \
    X(CREATE_COMMUNITY, create_community) \
    X(REMOVE_COMMUNITY, remove_community) \
    X(ADD_MOD_TO_COMMUNITY, add_mod_to_community) /* NULL: of any */ \
    X(PURGE_PERSON, purge_person)               /* also to rename, restore */ \
    X(LIST_REPORTS, list_reports)               /* of the whole site */ \
    X(GET_MODLOG, get_modlog)                   /* of the whole site */ \
    X(SEE_IP, see_ip) \
    X(CREATE_PRIVATE_MESSAGE, create_private_message) /* NULL: to anyone */ \
    X(CREATE_GROUP_PRIVATE_MESSAGE, create_group_private_message) \
    X(APPROVE_REGISTRATION_APPLICATION, approve_registration_application) \
    X(EDIT_PERSON, edit_person)                 /* as oneself also may */ \
    X(ADMINISTER_PERSON, administer_person)     /* NULL: anyone */ \
    X(ADD_ADMIN, add_admin)                     /* or make one no longer */ \
    X(BBS_ANNOUNCE, bbs_announce)               /* in the title of a post */ \
    X(BBS_HIDE_POST, bbs_hide_post)             /* besides moderating */ \
    X(BBS_RENAME_COMMUNITY, bbs_rename_community) \
    X(BBS_REBUILD_COMMUNITY, bbs_rebuild_community) /* also from others */ \
    X(BBS_LINK_COMMUNITY, bbs_link_community)   /* in the group community */ \
    X(BBS_VOTE_POLL, bbs_vote_poll)             /* besides its own limits */ \
    X(BBS_SIGN_PETITION, bbs_sign_petition)     /* the same */ \
    X(BBS_REMOVE_PETITION, bbs_remove_petition) /* besides moderating */ \
    X(BBS_REGISTER_BY_EMAIL, bbs_register_by_email) /* the person itself */ \
    X(MANAGE_COMMUNITY_SETTINGS, manage_community_settings) \
    X(SET_COMMUNITY_SLOW_MODE, set_community_slow_mode) \
    X(ADMINISTER_COMMUNITY, administer_community) \
    X(BBS_SEE_HIDDEN_GEM, bbs_see_hidden_gem) \
    X(BBS_QUERY_LOGINS, bbs_query_logins) \
    X(BBS_EDIT_XFILES, bbs_edit_xfiles) \
    X(BBS_SEARCH_USERS, bbs_search_users) \
    X(BBS_VERIFY_SEARCH, bbs_verify_search) \
    X(BBS_VIOLATE_LAW, bbs_violate_law)

typedef enum bof_ability_t {
    BOF_CAN_NOTHING,            /* so that one not set is denied */
#define X(id, name) BOF_CAN_##id,
    BOF_ABILITIES(X)
#undef X
    BOF_NUM_ABILITIES
} bof_ability_t;

/* What of; those that an ability does not need are NULL. */
typedef struct bof_target_t {
    const struct bof_community_t *community;
    const bof_post_t *post;
    const bof_person_t *person;
} bof_target_t;

/* Why not, so that the UI can say it in its own words. X(enum, name), as
 * above. */
#define BOF_DENIALS(X) \
    X(NONE, none) \
    X(NO_COMMUNITY, no_community)               /* there is no such board */ \
    X(READ_ONLY, read_only)                     /* the system keeps it so */ \
    X(MUTED, muted)                             /* in the board */ \
    X(NOT_VERIFIED, not_verified)               /* no permission to post */ \
    X(RESTRICTED, restricted)                   /* only its friends post */ \
    X(UNPAID_TICKET, unpaid_ticket) \
    X(LEVEL, level)                             /* the board asks for */ \
    X(TOO_FEW_LOGINS, too_few_logins)           /* the same */ \
    X(TOO_MANY_BADPOSTS, too_many_badposts)     /* the same */ \
    X(NO_COMMENTS, no_comments)                 /* on the board or post */ \
    X(DELETED, deleted)                         /* the post */ \
    X(HIDDEN, hidden)                           /* and not a friend of it */ \
    X(ADULTS_ONLY, adults_only) \
    X(ROLE, role)                               /* others may, by theirs */ \
    X(TOO_NEW, too_new)                         /* the account */ \
    X(RECIPIENT, recipient)                     /* takes no messages */

typedef enum bof_denial_t {
#define X(id, name) BOF_DENIED_##id,
    BOF_DENIALS(X)
#undef X
    BOF_NUM_DENIALS
} bof_denial_t;

const char *bof_ability_name(bof_ability_t ability);
const char *bof_denial_name(bof_denial_t why);

/* Whether actor may do ability to target: the site decides
 * (bof_site_ops_t.can), or else the rules in bof/policy.c. Here an actor
 * without bbs_person is a guest, not one whom the caller has checked. Returns
 * BOF_OK, or the error to give; *why (may be NULL) is the reason. If allowed
 * it is BOF_DENIED_HIDDEN for a hidden community that does not hide its posts,
 * to one who is not a friend of it. */
bof_error_t bof_can(const bof_actor_t *actor, bof_ability_t ability,
                    const bof_target_t *target, bof_denial_t *why);

/* The same, for what is about a community alone (may be NULL). */
static inline bof_error_t
bof_person_can(const bof_person_t *person, bof_ability_t ability,
               const struct bof_community_t *community, bof_denial_t *why)
{
    const bof_actor_t actor = { .bbs_person = person };
    const bof_target_t target = { .community = community };

    return bof_can(&actor, ability, &target, why);
}

/* BBS: whether community is a group that lists its boards, and whether it is
 * one that anybody may read (its posts are listed for all). */
int bof_bbs_lists_communities(const bof_community_t *community);
int bof_bbs_is_open(const bof_community_t *community);

/* BBS: until when person is muted in community, 0 if not, or -1 if that
 * cannot be told. */
int64_t bof_community_ban_expires_at(const bof_person_t *person,
                            const bof_community_t *community);

/* Lemmy's BanFromCommunity: the person may not post or comment in the
 * board until expires (PTT mutes; there is no ban without an end), or
 * may again (ban 0). The files backend keeps it in the home of the person
 * (muted/b_<board>, what bof_community_ban_expires_at() reads); nest.svc keeps it
 * and writes that file as its cache. bbs_modlog is written with the kind
 * mod_ban_from_community. For moderators. */
typedef struct bof_ban_from_community_t {
    const char *community;
    bof_person_ref_t person;         /* Lemmy's person_id; not deleted */
    int ban;
    int64_t expires;                 /* Unix timestamp (seconds) */
    const char *reason;
    const struct bof_modlog_t *bbs_modlog;
} bof_ban_from_community_t;

bof_error_t bof_ban_from_community(const bof_actor_t *actor,
                                   const bof_ban_from_community_t *req);

/* ------------------------------------------------------------------------
 * Posts
 * ------------------------------------------------------------------------ */

/* A post (or a mail) as its list has it: Lemmy's post and its counts, with
 * what the BBS keeps beyond them. Texts are UTF-8.
 * Lists are arrays of it by the caller; no pointers in it. */
#define BOF_POST_NAME_SIZE 128
#define BOF_POST_CREATOR_SIZE 32
struct bof_post_t {
    char name[BOF_POST_NAME_SIZE];             /* Lemmy's name: the title */
    char creator_name[BOF_POST_CREATOR_SIZE];  /* as shown, "-" if deleted */
    char bbs_post_file[BOF_POST_FILE_MAX];     /* "" if not named yet */
    char bbs_date[8];                          /* as listed, "MM/DD" */
    int64_t updated_at;        /* when its content last changed; 0: unknown */
    int32_t upvotes, downvotes;
    int32_t comments;
    int32_t bbs_money;         /* what its author got for it */
    uint16_t bbs_modes;        /* FILE_* */
};

/* Its score, as Lemmy's post_aggregates.score. */
static inline int
bof_post_score(const bof_post_t *post)
{
    return post->upvotes - post->downvotes;
}

/* Room for the paths bof gives back. */
#define BOF_PATH_MAX 256

/* Where a post is. Lemmy names a post by its ID (post.id); posts kept in
 * the files of a board have none yet, so they are named by their board
 * and, as the UI last saw them, their record in a list and its position.
 * bof checks that the record there is still the same post. */
typedef struct bof_post_ref_t {
    const char *community;                  /* board name */
    const char *bbs_dir;                    /* the list (.DIR) */
    int bbs_index;                          /* 1-based position in bbs_dir */
    const bof_post_t *bbs_header;  /* the record there */
} bof_post_ref_t;

/* Lemmy's post.id: a global serial (int32, never used again), as nest.svc
 * gives its posts. The files of a board keep no such ID (a record has no
 * room for one), so the calls with IDs need a backend that keeps posts in
 * a database; the files backend gives
 * bbs_storage_not_supported. */
typedef int32_t bof_post_id_t;
#define BOF_POST_ID_MAX 0x7fffffff

/* Lemmy's comment.id: the post and the floor of the comment, as nest.svc
 * makes it (a comment is known by its post and floor, as on PTT and in
 * Discourse); it needs no counter of its own and is never used again. */
typedef int64_t bof_comment_id_t;
#define BOF_FLOOR_MAX 0xffff

static inline bof_comment_id_t
bof_comment_id(bof_post_id_t post_id, int floor)
{
    if (post_id <= 0 || floor <= 0 || floor > BOF_FLOOR_MAX)
        return 0;
    return (bof_comment_id_t)post_id << 16 | (bof_comment_id_t)floor;
}

/* The post and floor of a comment ID. Returns 1, or 0 if it is not one. */
static inline int
bof_comment_id_split(bof_comment_id_t id, bof_post_id_t *post_id, int *floor)
{
    int64_t p = id >> 16;
    int f = (int)(id & BOF_FLOOR_MAX);

    if (id <= 0 || p <= 0 || p > BOF_POST_ID_MAX || f <= 0)
        return 0;
    *post_id = (bof_post_id_t)p;
    *floor = f;
    return 1;
}

/* What names a post across backends: its board and the name of its file
 * (the time and the random part in it, as PTT's article IDs, AIDs). */
typedef struct bof_post_key_t {
    char community[BOF_COMMUNITY_NAME_MAX];
    char bbs_post_file[BOF_POST_FILE_MAX];
} bof_post_key_t;

/* BBS: whether name can be the file name of a post (as the BBS names
 * them: a letter, then letters, digits, '.', '_' or '-', up to
 * bbs_post_file_max_length (bof_site.h)
 * long), e.g. for a key from a gateway. */
int bof_bbs_valid_post_file(const char *name);

/* The ID of a post (Lemmy's post.id). Errors: couldnt_find_post,
 * bbs_storage_not_supported (the files backend). */
bof_error_t bof_bbs_get_post_id(const bof_post_ref_t *post, bof_post_id_t *id);

/* The post an ID names. Errors: couldnt_find_post,
 * bbs_storage_not_supported (the files backend). */
bof_error_t bof_bbs_get_post_key(bof_post_id_t id, bof_post_key_t *key);

/* BBS: where the post named by key is now: its board's list (bbs_dir),
 * its position there (bbs_index) and its record (into *bbs_header, room by
 * the caller), so that a bof_post_ref_t can be made of them, e.g. from an
 * ID (bof_bbs_get_post_key()). Errors: couldnt_find_community,
 * couldnt_find_post. */
typedef struct bof_found_post_t {
    char bbs_dir[BOF_PATH_MAX];
    int bbs_index;
    bof_post_t *bbs_header;
} bof_found_post_t;

bof_error_t bof_bbs_find_post(const bof_post_key_t *key,
                              bof_found_post_t *out);

/* BBS: the version of the content of a post as read, like an ETag: its
 * first size bytes, by their hash. The file of a post is its body followed
 * by lines appended later (comments); a change of the content made from a
 * version checks that those bytes are still there, and keeps the lines
 * appended after them meanwhile (the files backend without
 * CONFIG_EDITPOST_SMARTMERGE fails with couldnt_update_post instead). */
/* BBS: the format of a body (bbs_body_format of nest.svc's Lemmy API):
 * the text the BBS shows, or Markdown (what Lemmy bodies always are). */
typedef enum bof_body_format_t {
    BOF_BODY_FORMAT_BBS = 0,
    BOF_BODY_FORMAT_MARKDOWN = 1,
} bof_body_format_t;

typedef struct bof_post_version_t {
    int64_t size;
    uint64_t hash;
    bof_body_format_t bbs_body_format;  /* of the body read (not compared) */
} bof_post_version_t;

/* The body of a post (post.body of Lemmy's GetPost) copied to dest_path,
 * e.g. for editing, and its version (and format: a Markdown body is its
 * source). Errors: couldnt_find_post. */
bof_error_t bof_bbs_get_post_body(const bof_post_ref_t *post,
                                  const char *dest_path,
                                  bof_post_version_t *ver);

/* BBS: md_text (Markdown, UTF-8) as the BBS shows the body of a Markdown
 * post, rendered by nest.svc; *out_utf8 (to free()) in UTF-8. For previews.
 * Errors: bbs_storage_not_supported (nest.svc cannot be reached),
 * invalid_body_field. */
bof_error_t bof_bbs_render_markdown(const char *md_text, char **out_utf8);

/* Lemmy's Post::is_post_creator: whether person wrote the post fh, and not an
 * older account of the same name. An anonymous post is its author's. */
int bof_bbs_is_post_creator(const bof_person_t *person,
                            const bof_post_t *fh);

/* BBS: what of title person may use in community: without the prefix of
 * announcements, unless they run it. It points into title; "" if nothing is
 * left. */
const char *bof_bbs_allowed_title(const bof_person_t *person,
                                  const bof_community_t *community,
                                  const char *title);

/* BBS: the title that a post removed by a moderator leaves in its place, with
 * its author (unless anonymous) and the reason (may be ""). */
void bof_bbs_removed_post_title(const bof_post_t *post,
                                const char *reason, char *buf, size_t sz);

/* Lemmy's DeletePost: the creator deletes the post. For an actor with a
 * person, only its creator may (no_post_edit_allowed otherwise, as Lemmy
 * answers): moderators remove others' posts with bof_remove_post(). */
typedef struct bof_delete_post_t {
    bof_post_ref_t post;
    int deleted;            /* must be 1: see bof_bbs_restore_post() */
    /* BBS: keep a record (with bbs_title) in the list instead of dropping
     * it, as boards with many readers do: one write in place rather than a
     * rewrite of the list, cursors do not jump, and the title says why. */
    int bbs_keep_record;
    const char *bbs_title;  /* NULL or "": the default for deleted posts */
} bof_delete_post_t;

/* Lemmy's RemovePost: a moderator removes the post, for a reason. */
typedef struct bof_remove_post_t {
    bof_post_ref_t post;
    int removed;            /* must be 1: see bof_bbs_restore_post() */
    const char *reason;     /* also appended to the archived post */
    int bbs_keep_record;    /* as in bof_delete_post_t */
    const char *bbs_title;  /* NULL or "": the default for removed posts */
    /* The record for the modlog (see bof_bbs_hide_post_t), and the one to write
     * instead if the content could not be archived (e.g. a bad post is
     * not given then); NULL: bbs_modlog. */
    const struct bof_modlog_t *bbs_modlog;
    const struct bof_modlog_t *bbs_modlog_unarchived;
} bof_remove_post_t;


/* What changing a post did, as far as the files tell (Lemmy's PostResponse
 * has the post view; PTT callers need where its content went). */
typedef struct bof_post_result_t {
    /* Where the content was archived ("" if it was not), e.g. to mail it
     * back to its author. */
    char bbs_archived_path[BOF_PATH_MAX];
    /* DELETE_FILE_CONTENT_SUCCESS, _FAILED (the content could not be
     * removed) or _BACKUP_FAILED (removed, but not archived). */
    int bbs_content_result;
    /* The record was kept in the list as a tombstone (so positions after
     * it did not move), rather than dropped. */
    int bbs_record_kept;
} bof_post_result_t;

/* Deletes a post (DeletePost) or removes it (RemovePost): drops its record
 * from the list (or replaces it with a record titled as deleted or
 * removed), and moves its content to the archive, noting who did it. The
 * record must still be at post.bbs_index (BOF_ERR_COULDNT_FIND_POST
 * otherwise). Other boards (ALLPOST) and caches are the caller's. */
bof_error_t bof_delete_post(const bof_actor_t *actor,
                            const bof_delete_post_t *req,
                            bof_post_result_t *out);
bof_error_t bof_remove_post(const bof_actor_t *actor,
                            const bof_remove_post_t *req,
                            bof_post_result_t *out);

/* Lemmy's CreatePost. Its content (Lemmy's body) is given as a whole file
 * the caller wrote, as the editor of the BBS writes it (bbs_content_path:
 * bof copies it into place, and the caller removes its own), or as the
 * body alone (body, in UTF-8), which bof writes as a
 * post of the BBS, with the header of its author, board, title and time
 * and the line of where it was posted from (bof_bbs_format_post_header(),
 * bof_bbs_format_post_origin()). Without either, the content is at its
 * place already or there is none (PTT: the copies in ALLPOST). With
 * bbs_header->filename empty, bof names the post; out->bbs_header gets the
 * record as listed. */
typedef struct bof_create_post_t {
    const char *community;                  /* board name */
    const char *bbs_dir;                    /* the list (.DIR) to add it to */
    const char *name;                       /* full title; overrides bbs_header->title */
    /* Its record: the title (Lemmy's name), author, modes, money; the file
     * name (or "" for bof to name it) and date. */
    const bof_post_t *bbs_header;
    const char *bbs_content_path;
    const char *body;
    const char *bbs_nickname;  /* of the author, for the header of body */
    /* A crosspost (Reddit's crosspost_parent): the post it was copied
     * from, by its board and file name; NULL if none. */
    const char *bbs_crosspost_community;
    const char *bbs_crosspost_file;
    /* The crosspost is not counted against the limits of crossposts (see
     * bof_check_crosspost()). */
    int bbs_crosspost_exempt;
    /* BBS: the site signature of bbs_content_path: where it was posted
     * from, as the origin line shows it (e.g. "1.2.3.4 (TW)"), and its web
     * address; NULL: none (the content may have its own). Files get them
     * after "--"; nest.svc keeps them apart, so editing never touches
     * them. Lemmy has neither (nor keeps IPs). */
    const char *bbs_from;
    const char *bbs_url;
    /* BBS: the format of the content. BOF_BODY_FORMAT_MARKDOWN: body is
     * Markdown in UTF-8, or bbs_content_path a file of it in the storage
     * encoding (header lines of the BBS at its start are dropped), kept as Markdown by
     * nest.svc, which writes what the BBS shows of it (a header and the
     * text in color) as the file; bbs_from (or the actor's from) goes to
     * the site signature. The files backend has no Markdown
     * (bbs_storage_not_supported). */
    bof_body_format_t bbs_body_format;
} bof_create_post_t;

/* What changing a post gives back (Lemmy's PostResponse has the post view;
 * PTT callers keep the record of the post they show). */
typedef struct bof_post_response_t {
    /* If not NULL, gets the updated record of the post. */
    bof_post_t *bbs_header;
    /* EditPost with a body: whether the body was saved (it may be, while
     * the record could not be changed). */
    int bbs_body_saved;
} bof_post_response_t;

bof_error_t bof_create_post(const bof_actor_t *actor,
                            const bof_create_post_t *req,
                            bof_post_response_t *out);

/* BBS: lists a post that actor made with req (listed: its record then) in the
 * boards that have those of all: of new accounts too if the actor is new, and
 * of the anonymous ones with who it is by (bof_role_t). */
void bof_bbs_list_new_post(const bof_actor_t *actor,
                           const bof_create_post_t *req,
                           const bof_post_t *listed);

/* Removes many posts of a board at once, e.g. those tagged in the UI.
 * Lemmy and Reddit have none; this is Discourse's bulk delete of posts
 * (destroy_many), as RemovePost does each: the content of each is archived
 * (with reason), then the records are dropped, or replaced with
 * tombstones (bbs_keep_record), in one rewrite of the list. Posts with any
 * of bbs_keep_modes (e.g. marked, pinned), and hidden ones, are kept. Posts
 * are chosen by bbs_selected (index is 1-based) rather than by IDs, which
 * posts in files do not have; bbs_removed (if not NULL) is called for each
 * removed.
 * *count gets how many. */
typedef struct bof_remove_posts_t {
    const char *community;
    const char *bbs_dir;
    int (*bbs_selected)(const bof_post_t *fh, int index, void *ctx);
    void (*bbs_removed)(const bof_post_t *fh, void *ctx);
    void *bbs_ctx;
    uint16_t bbs_keep_modes;
    int bbs_keep_record;
    const char *reason;     /* may be NULL */
    /* BBS: the record of this action for the modlog of the board, written
     * when it is done (as Lemmy writes a mod_* row with the action), with
     * the reason. NULL: not recorded. */
    const struct bof_modlog_t *bbs_modlog;
} bof_remove_posts_t;

bof_error_t bof_remove_posts(const bof_actor_t *actor,
                             const bof_remove_posts_t *req, int *count);

/* Lemmy's PurgePost, for the posts of a board that bbs_selected selects
 * (the posts expired by the limits of the board): gone for good, neither
 * archived nor left as tombstones. bbs_selected may be called once per
 * backend, so it should not keep state (e.g. pick the posts beforehand).
 * *count gets how many were purged. */
typedef struct bof_purge_posts_t {
    const char *community;
    const char *bbs_dir;
    int (*bbs_selected)(const bof_post_t *fh, int index, void *ctx);
    void *bbs_ctx;
    const char *reason;     /* may be NULL */
    /* BBS: also hidden posts, which are otherwise never selected. */
    int bbs_hidden_too;
} bof_purge_posts_t;

bof_error_t bof_purge_posts(const bof_actor_t *actor,
                            const bof_purge_posts_t *req, int *count);

/* BBS: the archive of a board, as Reddit's archived posts: old posts that
 * are no longer in its list, and take no comments, votes or edits
 * (locked), but comments and edits with bbs_allow_archived. Their records
 * are in a list for each year (bbs_dir is .DIR.a<year>, which nest.svc
 * makes); marking one lists it in the board again too, open as any other. Not the
 * recycle bin (bof_bbs_list_archived_posts()). */
typedef struct bof_bbs_archive_year_t {
    int year;
    int count;                  /* records, with those of deleted posts */
} bof_bbs_archive_year_t;

/* The years there are, the oldest first; *count gets how many. */
bof_error_t bof_bbs_get_archive_years(const char *community,
                                      bof_bbs_archive_year_t *years,
                                      int limit, int *count);

/* Lemmy's CreatePostLike, a vote alone (score +1, -1 or 0 to take it
 * back), for boards that keep votes apart from comments. One vote per
 * person. The files backend keeps votes only with comments: there, it is
 * bbs_storage_not_supported. */
typedef struct bof_create_post_like_t {
    bof_post_ref_t post;
    int score;
} bof_create_post_like_t;

typedef struct bof_post_like_response_t {
    /* If not NULL, gets the updated record of the post. */
    bof_post_t *bbs_header;
    int bbs_upvote_delta;      /* how the upvotes of the post changed */
    int bbs_downvote_delta;    /* and its downvotes */
} bof_post_like_response_t;

bof_error_t bof_create_post_like(const bof_actor_t *actor,
                                 const bof_create_post_like_t *req,
                                 bof_post_like_response_t *out);

/* Lemmy's ListPostLikes: who voted on a post and how, page by page, where
 * the backend keeps votes apart from comments (nest.svc); the files backend
 * gives bbs_storage_not_supported. Unlike Lemmy, which shows them only to
 * moderators and admins, anyone who may read the board sees them, as
 * anyone sees the pushes and boos of a post on PTT; where a vote came from
 * (bbs_from) is private, for admins only (left empty for an actor with a
 * person who is not one). */
typedef struct bof_post_like_t {
    bof_person_id_t creator_id; /* 0 if not known */
    char creator[16];          /* the BBS userid (Lemmy's creator.name) */
    uint64_t bbs_local_user;   /* the account (see bof_actor_t) */
    int score;                 /* +1, -1, or 0: taken back */
    int64_t published;         /* when */
    char bbs_from[40];         /* where from (an IP) */
} bof_post_like_t;

typedef struct bof_list_post_likes_t {
    bof_post_ref_t post;
    int page;                  /* 1-based, of limit each; 0: the first */
    int limit;
} bof_list_post_likes_t;

typedef struct bof_list_post_likes_response_t {
    bof_post_like_t *post_likes;   /* by the caller, room for limit */
    int count;
    int bbs_total;                 /* of all pages */
} bof_list_post_likes_response_t;

bof_error_t bof_list_post_likes(const bof_actor_t *actor,
                                const bof_list_post_likes_t *req,
                                bof_list_post_likes_response_t *out);

/* The crossposts of a post, oldest first (Lemmy's cross_posts, Reddit's
 * crossposts). The files backend gives bbs_storage_not_supported. A board
 * the actor may not read is left empty: PTT never names a hidden board. */
typedef struct bof_crosspost_t {
    char community[16];        /* the board it went to; "" if hidden */
    char bbs_file[32];         /* the file of the copy there */
    char creator[16];          /* who crossposted it */
    int64_t published;         /* when */
} bof_crosspost_t;

typedef struct bof_list_crossposts_t {
    bof_post_ref_t post;
    int page;                  /* 1-based, of limit each; 0: the first */
    int limit;
} bof_list_crossposts_t;

typedef struct bof_list_crossposts_response_t {
    bof_crosspost_t *crossposts;   /* by the caller, room for limit */
    int count;
    int bbs_total;                 /* of all pages */
} bof_list_crossposts_response_t;

bof_error_t bof_list_crossposts(const bof_actor_t *actor,
                                const bof_list_crossposts_t *req,
                                bof_list_crossposts_response_t *out);

/* The post a crosspost was copied from (Reddit's crosspost_parent), its
 * community left empty if the actor may not read it. Errors:
 * couldnt_find_post (not a crosspost), bbs_storage_not_supported (the
 * files backend). */
typedef struct bof_get_crosspost_parent_t {
    bof_post_ref_t post;
} bof_get_crosspost_parent_t;

bof_error_t bof_get_crosspost_parent(const bof_actor_t *actor,
                                     const bof_get_crosspost_parent_t *req,
                                     bof_post_key_t *out);

/* BBS: whether the actor may crosspost a post to a board, before it is
 * copied (Lemmy and Reddit have no such limits). A crosspost of a crosspost
 * counts as one of the original: one copy per board and none back to the
 * board of the original, for good; and, within a day, at most so many
 * boards per person and crossposts per original, unless bbs_exempt (and
 * then not counted). Errors: bbs_already_crossposted,
 * bbs_crosspost_back_to_origin, bbs_crosspost_person_limit and
 * bbs_crosspost_post_limit (with the limit in out->bbs_limit), and
 * bbs_storage_not_supported (the files backend keeps no crossposts). */
typedef struct bof_check_crosspost_t {
    bof_post_ref_t post;        /* the post to crosspost */
    const char *community;      /* the board to crosspost it to */
    /* By a moderator of that board, or of a post by the site staff. */
    int bbs_exempt;
} bof_check_crosspost_t;

typedef struct bof_check_crosspost_response_t {
    int bbs_limit;              /* the limit reached, if any */
} bof_check_crosspost_response_t;

bof_error_t bof_check_crosspost(const bof_actor_t *actor,
                                const bof_check_crosspost_t *req,
                                bof_check_crosspost_response_t *out);

/* BBS: whether the content of a post is still of version ver (see
 * bof_bbs_get_post_body()), to tell early that an edit would fail. */
int bof_bbs_post_version_matches(const bof_post_ref_t *post,
                                 const bof_post_version_t *ver);

/* BBS: the file to read a post from, up to date, into path (a backend that
 * keeps posts elsewhere writes it first, as a cache of them), so that the
 * UI reads posts without knowing where they are kept. Errors:
 * couldnt_find_post. */
bof_error_t bof_bbs_get_post_file(const bof_post_ref_t *post, char *path,
                                  size_t sz);

/* BBS: the earlier versions of a post the time capsule keeps (Discourse's
 * post_revisions; Lemmy keeps none): how many (*count; 1 is the oldest),
 * and the file to read version rev from. Also for a post deleted or
 * removed, by its record in the recycle bin (bof_bbs_list_archived_posts()).
 * Errors: couldnt_find_post (version rev is not kept). */
bof_error_t bof_get_post_revisions(const bof_post_ref_t *post,
                                       int *count);
bof_error_t bof_get_post_revision_file(const bof_post_ref_t *post,
                                           int rev, char *path, size_t sz);

/* BBS: what is known of those versions, oldest first, from the start-th
 * (0 is the oldest) up to limit; bbs_total is how many are kept. As
 * Discourse's post_revisions (and bof_comment_revision_t): its number
 * (as bof_get_post_revision_file() takes it), when it was saved and
 * by whom, and its title (Lemmy's name) then. The time capsule of the
 * files keeps neither the editor nor the title (""), and its time is
 * that of the file kept. */
typedef struct bof_bbs_post_revision_t {
    int number;              /* 1-based */
    int64_t edited_at;       /* 0 if not known */
    char editor[16];         /* "" if not kept */
    char name[80];           /* "" if not kept */
    int bbs_lines_added;     /* lines added by this edit */
    int bbs_lines_removed;   /* lines removed by this edit */
} bof_bbs_post_revision_t;

typedef struct bof_list_post_revisions_t {
    bof_post_ref_t post;     /* bbs_index is not checked (may be 0) */
    int start;
    int limit;
} bof_list_post_revisions_t;

typedef struct bof_list_post_revisions_response_t {
    bof_bbs_post_revision_t *revisions;  /* by the caller, room for limit */
    int count;
    int bbs_total;
} bof_list_post_revisions_response_t;

bof_error_t bof_list_post_revisions(
    const bof_list_post_revisions_t *req,
    bof_list_post_revisions_response_t *out);

/* BBS: the posts deleted or removed from a list (its recycle bin), as the
 * time capsule keeps them (the files backend) or nest.svc does (after
 * those the time capsule archived before it): their records from the
 * start-th (0 is the oldest), up to limit, and how many it keeps
 * (bbs_total). */
typedef struct bof_bbs_list_archived_posts_t {
    const char *community;
    const char *bbs_dir;
    int start;
    int limit;
} bof_bbs_list_archived_posts_t;

typedef struct bof_bbs_list_archived_posts_response_t {
    bof_post_t *posts;     /* by the caller, room for limit */
    int count;
    int bbs_total;
} bof_bbs_list_archived_posts_response_t;

bof_error_t bof_bbs_list_archived_posts(
    const bof_bbs_list_archived_posts_t *req,
    bof_bbs_list_archived_posts_response_t *out);

/* BBS: names a new post of community before it is created (e.g. to put its
 * address, which comes from the name, in its content): its file name and
 * date into fh, the rest of fh kept. The name is taken until
 * bof_create_post() uses it. Errors: couldnt_find_community. */
bof_error_t bof_bbs_name_post(const char *community, bof_post_t *post);

/* BBS: the header a post of the BBS starts with, as its editor writes it:
 * the lines of its author (with nickname) and board (none if community is
 * NULL, as for mails), title and time, each ending with a newline, into buf.
 * Returns the length, or -1 if it does not fit. */
int bof_bbs_format_post_header(char *buf, size_t sz, const char *author,
                               const char *nickname, const char *community,
                               const char *title, int64_t when);

/* BBS: the line that ends a post of the BBS (after "--"): the site and
 * where it was posted from. Returns the length, or -1 if it does not fit. */
int bof_bbs_format_post_origin(char *buf, size_t sz, const char *from);

/* BBS: puts a deleted or removed post back from the archive (the time
 * capsule, or nest.svc; its recycle bin lists the archived records) into
 * its list, in place of its record if only its file was gone, or else in
 * the order of time (a tombstone it left stays).
 * The time capsule keeps its author, date, title and content (with the
 * notes of its deletion, and now of who restored it); its marks and money
 * are not kept. nest.svc keeps the post as it was, and the record as its
 * recycle bin listed it. Errors: couldnt_find_post (not in the archive anymore),
 * couldnt_update_post (it is in the list already, or cannot be written).
 * Copies in other boards (ALLPOST) are not restored. For moderators.
 *
 * Lemmy restores a post with DeletePost (deleted: false) or RemovePost
 * (removed: false) on the post itself, by its ID; a post taken out of the
 * files of a board is no longer in its list and has no ID, and is given by
 * its record in the archive instead, so this is a call of its own, as
 * Discourse's recover (PUT /posts/{id}/recover). bof_delete_post() and
 * bof_remove_post() take only deleted: 1 and removed: 1. Nothing in mbbsd
 * calls it yet (see TODO.md). */
typedef struct bof_bbs_restore_post_t {
    const char *community;
    const char *bbs_dir;
    const bof_post_t *bbs_archived;  /* its record in the archive */
    const char *reason;                       /* may be NULL */
    const struct bof_modlog_t *bbs_modlog;    /* see bof_bbs_hide_post_t */
} bof_bbs_restore_post_t;

bof_error_t bof_bbs_restore_post(const bof_actor_t *actor,
                                 const bof_bbs_restore_post_t *req,
                                 bof_post_response_t *out);

/* Lemmy's EditPost: the title, the body, and (BBS) other fields of the
 * record. */
typedef struct bof_edit_post_t {
    bof_post_ref_t post;
    const char *name;          /* the new title; NULL or "": unchanged */
    /* The body (Lemmy's body), as a file the editor wrote from the content
     * of version bbs_body_version (see bof_bbs_get_post_body()); it is
     * moved over the post, after the old one is kept in the time capsule
     * and the lines appended since that version are added to it. NULL:
     * unchanged. If the content has changed otherwise since that version,
     * nothing changes (couldnt_update_post) and the file stays. */
    const char *bbs_body_path;
    const bof_post_version_t *bbs_body_version;
    /* Or the body in memory (UTF-8),
     * for API clients; not with bbs_body_path. A Markdown post stays
     * Markdown. bbs_body_version NULL: saved over whatever is there
     * (Lemmy's EditPost has no version). */
    const char *body;
    /* BBS: the body has not the header lines of a BBS post (who wrote it, its
     * title and time), which stay as they are, with the title in them. For
     * nest.svc's backend only. */
    int bbs_body_only;
    /* BBS: the new format of the body (given with one); NULL keeps it.
     * Markdown drops the header lines of the BBS, BBS text gets them. */
    const bof_body_format_t *bbs_body_format;
    /* BBS, for sysops and the editor: NULL or 0 leaves them unchanged. */
    int64_t bbs_modified;      /* when the content was last changed (with a
                                * body: 0 for when it is saved) */
    const int32_t *bbs_money;
    /* BBS: do not keep the old body in the time capsule, for changes made
     * by the system that come often (a petition signed). Lemmy keeps no
     * revisions at all; Discourse (post_revisions) skips them for such
     * changes too. */
    int bbs_no_revision;
    /* BBS: for a change by moderators, as in bof_bbs_hide_post_t (no reason). */
    const struct bof_modlog_t *bbs_modlog;
    /* BBS: the "edited by ..." line of the site signature: nest.svc keeps
     * it there, apart from the body, in place of those of the edits
     * before; NULL keeps them. Lemmy shows an edit by post.updated alone. */
    const char *bbs_edit_mark;
    /* BBS: also if the post is archived (else locked): the caller has asked
     * its user, and taken the fee of the site, if any. */
    int bbs_allow_archived;
} bof_edit_post_t;

bof_error_t bof_edit_post(const bof_actor_t *actor,
                          const bof_edit_post_t *req,
                          bof_post_response_t *out);

/* BBS: marks of a post that Lemmy does not have: BOF_POST_FLAG_BBS_MARKED (m,
 * kept), _SOLVED (L; Discourse has it) and _BBS_SUSPICIOUS. */
typedef struct bof_bbs_set_post_modes_t {
    bof_post_ref_t post;
    uint16_t enable;           /* filemode bits to set */
    uint16_t disable;          /* filemode bits to clear */
} bof_bbs_set_post_modes_t;

bof_error_t bof_bbs_set_post_modes(const bof_actor_t *actor,
                                   const bof_bbs_set_post_modes_t *req,
                                   bof_post_response_t *out);

/* BBS: hides a post (what PTT calls locking it) or shows it again: nobody
 * comments on, edits or deletes a hidden post, and Lemmy clients see it
 * removed. Not Lemmy's LockPost, which only closes a post to comments.
 * Hiding keeps the content as a revision (moderators read it in the edit
 * history) and leaves the header with the text of the site for hidden posts, or
 * bof_str_hidden_body; the record keeps its name and gets BOF_POST_FLAG_HIDDEN.
 * Showing pops that revision back. Hiding is for those of
 * BOF_CAN_BBS_HIDE_POST, showing for moderators. Hiding a hidden post does
 * nothing. */
typedef struct bof_bbs_hide_post_t {
    bof_post_ref_t post;
    int hidden;
    const char *reason;        /* may be NULL */
    /* BBS: the record of this action for the modlog of the board, written
     * when it is done (as Lemmy writes a mod_* row with the action), with
     * the reason. NULL: not recorded. */
    const struct bof_modlog_t *bbs_modlog;
} bof_bbs_hide_post_t;

bof_error_t bof_bbs_hide_post(const bof_actor_t *actor,
                              const bof_bbs_hide_post_t *req,
                              bof_post_response_t *out);

/* BBS: whether the record fh is of a hidden post
 * (BOF_POST_FLAG_HIDDEN); the other by its bbs_modes alone, for the BBS, whose records are not bof_post_t. */
int bof_bbs_post_hidden(const bof_post_t *post);
int bof_bbs_is_hidden_mode(uint16_t bbs_modes);

/* Lemmy's LockPost, for moderators: nobody replies to, comments on or votes on
 * a locked post, but it can be read. On the BBS that is a post marked and
 * solved (m and L). Always go by these calls and never by the marks, so that
 * posts may be locked another way later (nest.svc: model.Post.Locked). What it
 * does goes to the modlog; a post that is so already is left alone.
 * Unlocking keeps the mark, which protects the post, and may be older. */
typedef struct bof_lock_post_t {
    bof_post_ref_t post;
    int locked;
    const char *reason;        /* may be NULL */
} bof_lock_post_t;

bof_error_t bof_lock_post(const bof_actor_t *actor, const bof_lock_post_t *req,
                          bof_post_response_t *out);
int bof_bbs_post_locked(const bof_post_t *post);
int bof_bbs_is_locked_mode(uint16_t bbs_modes);

/* Lemmy's FeaturePost, with feature_type Community: PTT's posts pinned to
 * the bottom of a board (BOF_POST_FLAG_FEATURED; a pinned post is also marked).
 * This changes the post; the list of pinned posts of the board (in its board
 * header) is still kept by the caller. */
typedef struct bof_feature_post_t {
    bof_post_ref_t post;
    int featured;
} bof_feature_post_t;

bof_error_t bof_feature_post(const bof_actor_t *actor,
                             const bof_feature_post_t *req,
                             bof_post_response_t *out);

/* BBS: sets the score of a post (its net votes in the list) back to 0,
 * noting who did it at the end of the post. Neither Lemmy nor Reddit lets
 * moderators do this. */
typedef struct bof_bbs_reset_post_score_t {
    bof_post_ref_t post;
    const char *reason;        /* may be NULL */
    /* BBS: the record of this action for the modlog of the board, written
     * when it is done (as Lemmy writes a mod_* row with the action), with
     * the reason. NULL: not recorded. */
    const struct bof_modlog_t *bbs_modlog;
} bof_bbs_reset_post_score_t;

bof_error_t bof_bbs_reset_post_score(const bof_actor_t *actor,
                                     const bof_bbs_reset_post_score_t *req,
                                     bof_post_response_t *out);

/* BBS: masks the lines of a post that have pattern (at least 2 bytes, in
 * the text without color codes), as moderators of some boards may. None of
 * Lemmy, Reddit or Discourse has it; the nearest is Discourse's staff edit
 * with an edit reason. Each such line becomes a mark, a note of who, when
 * and why is appended, and the post before is kept in the time capsule with
 * the pattern noted. Lines appended meanwhile (comments) are kept. Errors:
 * couldnt_find_post, not_found (no line has it), couldnt_update_post
 * (changed meanwhile). */
typedef struct bof_bbs_mask_post_t {
    bof_post_ref_t post;       /* bbs_index is not checked (may be 0) */
    const char *pattern;
    const char *reason;        /* may be NULL */
    /* BBS: the record of this action for the modlog of the board, written
     * when it is done (as Lemmy writes a mod_* row with the action), with
     * the reason. NULL: not recorded. */
    const struct bof_modlog_t *bbs_modlog;
} bof_bbs_mask_post_t;

bof_error_t bof_bbs_mask_post(const bof_actor_t *actor,
                              const bof_bbs_mask_post_t *req,
                              bof_post_response_t *out);

/* PTT: boards that collect copies (or notes) of the posts of other boards
 * (ALLPOST, NEWIDPOST, UnAnonymous). Lemmy and Reddit show
 * such listings (r/all) without copies. */
int bof_bbs_is_aggregate(const char *community);

/* The board a copy in an aggregate board came from, by the end of its
 * title, into board (sz bytes). Returns 1 if found. */
int bof_bbs_crosspost_origin(const bof_post_t *post, char *community,
                             size_t sz);

/* PTT: removes the original of a post whose copy in an aggregate board was
 * deleted; it has the same file name. The record is found by the time in
 * its file name; its content is archived with reason and removed even if
 * the record is not found (couldnt_find_post). out must not be NULL. */
typedef struct bof_bbs_remove_crosspost_t {
    const char *community;                  /* the board with the copy */
    const char *bbs_dir;                    /* its list */
    const bof_post_t *bbs_header;  /* the deleted post */
    int bbs_keep_record;    /* leave a tombstone, as in bof_remove_post_t */
    const char *reason;
} bof_bbs_remove_crosspost_t;

bof_error_t bof_bbs_remove_crosspost(const bof_actor_t *actor,
                                     const bof_bbs_remove_crosspost_t *req,
                                     bof_post_result_t *out);

/* ------------------------------------------------------------------------
 * Comments
 * ------------------------------------------------------------------------ */

/* Lemmy's CreateComment. A PTT board keeps the comments of a post as lines
 * appended to its file, and a push or boo also votes on the post (as
 * Lemmy's CreatePostLike would). */
typedef struct bof_create_comment_t {
    bof_post_ref_t post;
    /* The comment, as the lines for the file; if NULL, bof makes the line
     * from bbs_text (bof_bbs_format_comment()) as the board shows its
     * comments: the actor's name (aligned if BRD_ALIGNEDCMT), where from
     * (actor->from, if BRD_COMMENT_SHOWIP) and now. */
    const char *content;
    /* What the commenter typed (Lemmy's content), for backends that keep
     * comments apart from the file; NULL if only content is known. */
    const char *bbs_text;
    int bbs_vote;           /* +1 (push), -1 (boo) or 0 (arrow) */
    /* Lock the file while appending (it may be being edited), trying
     * again for a while; bbs_on_wait (if not NULL) is called before each
     * wait with the tries left. */
    int bbs_lock;
    void (*bbs_on_wait)(int tries_left, void *ctx);
    void *bbs_wait_ctx;
    int bbs_allow_archived; /* as in bof_edit_post_t */
} bof_create_comment_t;

typedef struct bof_comment_response_t {
    /* If not NULL, gets the updated record of the post. */
    bof_post_t *bbs_header;
    /* The size of the file after the comment (a token for live updates). */
    int64_t bbs_file_size;
    /* The floor of the comment, if the backend numbers them (0 if not),
     * and whether it was merged into the commenter's previous one. */
    int bbs_floor;
    int bbs_merged;
} bof_comment_response_t;

/* Errors: couldnt_find_post (no file), bbs_read_only,
 * couldnt_create_comment (the file stayed locked), couldnt_update_post
 * (appended, but the record of the post has changed meanwhile),
 * invalid_body_field (neither content nor bbs_text). */
bof_error_t bof_create_comment(const bof_actor_t *actor,
                               const bof_create_comment_t *req,
                               bof_comment_response_t *out);

/* A comment as found in the file of a post (Lemmy's CommentView, in
 * part). Comments in files have no IDs: they are numbered by their floor,
 * the order among the comments of the post (counting removed ones, whose
 * lines note it), as nest.svc keys them by (post, floor). */
#define BOF_COMMENT_CONTENT_SIZE (1024)

typedef struct bof_comment_t {
    int bbs_floor;           /* 1-based */
    int bbs_vote;            /* +1 (push), -1 (boo) or 0 (arrow) */
    /* Taken down: only a note is left. As in Lemmy, removed (by a
     * moderator) and deleted (by its creator) are apart and may both be
     * set (nest.svc; in files every note counts as removed). */
    int removed;
    int deleted;
    char creator[16];        /* BBS userid */
    /* Without the padding. One line in files; backends that keep comments
     * apart (nest.svc) may give several, separated by '\n'. */
    char content[BOF_COMMENT_CONTENT_SIZE];
    char bbs_tail[64];       /* what follows: where from and when */
    int bbs_width;           /* the room for the content in the line */
    /* Edited (Lemmy's updated is a time; a line keeps only the mark of an
     * edit, BOF_COMMENT_EDITED_MARK before its date). */
    int bbs_edited;
} bof_comment_t;

#define BOF_COMMENT_EDITED_MARK '~'

/* BBS: a comment of the BBS is one line as wide as the screen: its mark
 * (push, boo or arrow by vote: +1, -1, 0), the author as shown
 * (author_shown: the userid, padded for aligned boards, or the nickname
 * of an angel), what was typed, where from (from; NULL if the board does
 * not show it) and when. bof_bbs_comment_width() is the room left for what
 * is typed; bof_bbs_format_comment() makes the line (with its newline),
 * text cut to the room, control characters made spaces. */
int bof_bbs_comment_width(const char *author_shown, int show_from);
void bof_bbs_format_comment(char *buf, size_t sz, int vote,
                            const char *author_shown, const char *text,
                            const char *from, int64_t when);


/* Lemmy's GetComments, for one post, in order. */
typedef struct bof_get_comments_t {
    bof_post_ref_t post;     /* bbs_index is not checked (may be 0) */
    const char *bbs_creator; /* only those by them, or NULL for all */
    int page;                /* 1-based, of limit each; 0: the first */
    int limit;               /* room in comments */
} bof_get_comments_t;

typedef struct bof_get_comments_response_t {
    bof_comment_t *comments; /* by the caller, room for limit */
    int count;
} bof_get_comments_response_t;

/* Errors: couldnt_find_post. */
bof_error_t bof_get_comments(const bof_get_comments_t *req,
                             bof_get_comments_response_t *out);

/* Lemmy's EditComment, by its creator (the actor must be bbs_creator, else
 * no_comment_edit_allowed): the content (no control codes but '\n' between
 * lines; in files one line in the room of the old; else invalid_body_field)
 * replaces what the comment at bbs_floor says, which must still be by
 * bbs_creator and say bbs_old_content (else couldnt_update_comment); the
 * post before is kept in the time capsule, with a note of the edit. With
 * post.bbs_index, the record of the post gets the time of the change
 * (out->bbs_header). Lines appended meanwhile are kept. */
typedef struct bof_edit_comment_t {
    bof_post_ref_t post;
    int bbs_floor;
    const char *bbs_creator;
    const char *bbs_old_content;
    const char *content;
    int bbs_allow_archived; /* as in bof_edit_post_t */
} bof_edit_comment_t;

bof_error_t bof_edit_comment(const bof_actor_t *actor,
                             const bof_edit_comment_t *req,
                             bof_comment_response_t *out);

/* Lemmy's DeleteComment, by its creator. Posts in files cannot take a
 * comment back, so this backend gives bbs_storage_not_supported; neither
 * does nest.svc take one back for its creator (deleted: false), as PTT
 * lets only moderators restore (see bof_remove_comment_t). */
typedef struct bof_delete_comment_t {
    bof_post_ref_t post;
    int bbs_floor;
    const char *bbs_creator;
    const char *bbs_content;
    int deleted;
} bof_delete_comment_t;

bof_error_t bof_delete_comment(const bof_actor_t *actor,
                               const bof_delete_comment_t *req,
                               bof_comment_response_t *out);

/* Lemmy's RemoveComment, by a moderator. Comments in the files of a board
 * have no IDs yet, so the comment is given by its floor (as
 * bof_get_comments() numbers them) and what it is: the comment at
 * bbs_floor must still be of bbs_vote by bbs_author saying bbs_content
 * (else couldnt_find_comment); without a floor, the first line of the file
 * that looks like such a comment is it. That line is replaced with a note
 * of who removed it and why, and the file before is kept as a revision in
 * the time capsule.
 *
 * With removed 0 (Lemmy's removed: false) a moderator restores the comment
 * at bbs_floor, which must have been removed by a moderator, not deleted
 * by its creator (else couldnt_find_comment); only nest.svc keeps what it
 * said, so the files backend gives bbs_storage_not_supported. */
typedef struct bof_remove_comment_t {
    bof_post_ref_t post;       /* bbs_index is not checked (may be 0) */
    int removed;               /* 1: remove; 0: restore */
    int bbs_floor;             /* the floor if known; 0: found by the rest */
    int bbs_vote;              /* +1 (push), -1 (boo) or 0 (arrow) */
    const char *bbs_author;    /* the BBS userid who commented */
    const char *bbs_content;   /* what the comment says */
    const char *reason;        /* may be NULL */
    /* BBS: the record of this action for the modlog of the board, written
     * when it is done (as Lemmy writes a mod_* row with the action), with
     * the reason. NULL: not recorded. */
    const struct bof_modlog_t *bbs_modlog;
} bof_remove_comment_t;

/* Errors: couldnt_find_post (no file), couldnt_find_comment (no such line,
 * e.g. the post was edited). out->bbs_header (if not NULL) gets the
 * record of the post, which does not change. */
bof_error_t bof_remove_comment(const bof_actor_t *actor,
                               const bof_remove_comment_t *req,
                               bof_comment_response_t *out);

/* BBS: RemoveComment for many comments of a post at once (Lemmy has none;
 * this is Discourse's bulk delete of posts), with one record in the modlog.
 * bbs_comments are as bof_get_comments() gave them, in the order of their
 * floors; those gone or changed since are left out. *count (if not NULL)
 * gets how many were removed; couldnt_find_comment if none. */
typedef struct bof_bbs_remove_comments_t {
    bof_post_ref_t post;
    const bof_comment_t *bbs_comments;
    int bbs_ncomments;
    const char *reason;
    const struct bof_modlog_t *bbs_modlog;
} bof_bbs_remove_comments_t;

bof_error_t bof_bbs_remove_comments(const bof_actor_t *actor,
                                    const bof_bbs_remove_comments_t *req,
                                    int *count);

/* Discourse's post_revisions, for a comment (Lemmy keeps none): how the
 * comment at bbs_floor was before each change, oldest first. Comments in
 * files keep no revisions of their own (the time capsule keeps the whole
 * post): there, it is bbs_storage_not_supported. */
typedef struct bof_comment_revision_t {
    int number;              /* 1-based */
    int64_t edited_at;       /* when it was changed */
    char editor[16];         /* who changed it */
    /* What the change did besides editing, in Lemmy's words (Lemmy keeps
     * no revisions): deleted by its creator, removed by a moderator, or
     * restored by one (removed: false). */
    int deleted;
    int removed;
    int bbs_restored;
    char reason[64];         /* why, if it was taken out */
    char content[BOF_COMMENT_CONTENT_SIZE];  /* what it said then */
} bof_comment_revision_t;

typedef struct bof_get_comment_revisions_t {
    bof_post_ref_t post;     /* bbs_index is not checked (may be 0) */
    int bbs_floor;
    int limit;               /* room in revisions */
} bof_get_comment_revisions_t;

typedef struct bof_get_comment_revisions_response_t {
    bof_comment_revision_t *revisions;  /* by the caller, room for limit */
    int count;
} bof_get_comment_revisions_response_t;

/* Errors: couldnt_find_comment, bbs_storage_not_supported. */
bof_error_t bof_get_comment_revisions(
    const bof_get_comment_revisions_t *req,
    bof_get_comment_revisions_response_t *out);

/* ------------------------------------------------------------------------
 * Reading posts
 * ------------------------------------------------------------------------ */

/* Lemmy's GetPosts, for a board in the order of its list (oldest first,
 * as PTT shows it). Lemmy pages by page and limit; posts in files are
 * read by their position instead. Featured (pinned) posts come after the
 * list, as PTT shows them at the bottom (Lemmy lists them first): their
 * positions in the list are given by the caller (the board header keeps
 * them), and they get BOF_POST_FLAG_FEATURED. */
typedef struct bof_get_posts_t {
    const char *community;
    const char *bbs_dir;         /* NULL: the list of community itself */
    int bbs_start;               /* 1-based position of the first to get */
    int limit;                   /* how many at most */
    /* How many posts the list has, as the UI last saw it: none after that
     * many are given, and featured posts come after them; 0: as it has
     * now. */
    int bbs_total;
    const int32_t *bbs_featured; /* positions of featured posts */
    int bbs_nfeatured;
} bof_get_posts_t;

typedef struct bof_get_posts_response_t {
    bof_post_t *posts;  /* room for limit records, by the caller */
    int count;                   /* how many were got */
    int bbs_total;               /* the posts in the list, not featured */
    /* Lemmy's PostView.read of each, for the person in session (see the
     * read marks), and BBS: read but changed since (Lemmy's
     * unread_comments > 0; the BBS cannot count them). Room for limit, by
     * the caller; NULL: not looked up (it may ask readmark.svc). */
    uint8_t *read;
    uint8_t *bbs_changed;
} bof_get_posts_response_t;

bof_error_t bof_get_posts(const bof_get_posts_t *req,
                          bof_get_posts_response_t *out);

/* Lemmy's GetPost: the post at a position of a list, and where its
 * content is (its body and comments; see also bof_bbs_get_post_body()). */
typedef struct bof_get_post_t {
    const char *community;
    const char *bbs_dir;
    int bbs_index;               /* 1-based */
    /* If not NULL, the list is kept open there for the next call (-1 at
     * first; the caller closes it), for reading many one by one. */
    int *bbs_fd;
} bof_get_post_t;

typedef struct bof_get_post_response_t {
    bof_post_t *bbs_header;  /* gets the record, by the caller */
    char bbs_path[BOF_PATH_MAX];      /* "" for a record without a file */
} bof_get_post_response_t;

/* Errors: couldnt_find_post (no record there). */
bof_error_t bof_get_post(const bof_get_post_t *req,
                         bof_get_post_response_t *out);

/* Which posts a person has read (Lemmy's post_read), kept for the person
 * in session (one per process): per board (by bbs_board_id, as the files
 * backend has no community.id), ranges of posts read and an "all read up
 * to" time (see readmarks.c). Posts made a year before login count as read.
 * They are loaded when first needed and the boards changed are merged into
 * what readmark.svc keeps by bof_bbs_read_marks_finalize(). The session is PTT's (Lemmy keeps
 * post_read in its database), hence bbs_. published is the account's
 * (firstlogin; 0 if not known): marks of an older account of the same
 * name are dropped. */
void bof_bbs_read_marks_set_person(const char *username, int savable,
                                   int64_t login_time, int64_t published);
int bof_bbs_read_marks_initialize(void);  /* 1 if it was already */
void bof_bbs_read_marks_update(void);     /* done with the board entered */
void bof_bbs_read_marks_finalize(void);   /* saves and releases */
void bof_bbs_read_marks_release(void);
/* Makes community the board read now. Returns 0 if it has no marks. */
int bof_bbs_read_marks_enter(int bbs_board_id);
/* For a gateway serving many persons one call at a time: makes userid the
 * person in session, saving the marks of the one before (finalize) if it
 * was another; nothing if it is the same. Each switch loads the marks of
 * the person; a gateway may keep the calls of one person together. */
void bof_bbs_read_marks_switch(const char *username, int savable,
                               int64_t login_time, int64_t published);
/* For a gateway: keep the marks of up to persons others than the one in
 * session, so that switching back to one neither saves nor loads them;
 * what changed is saved when one is dropped (the least recently used) or
 * by bof_bbs_read_marks_flush(). Marks loaded more than reload_secs ago
 * are loaded again on a switch (merged, as saving merges too), for what
 * other sessions of the person read. persons 0 (as at first): none kept. */
void bof_bbs_read_marks_cache(int persons, int reload_secs);
/* Saves what changed of the persons kept and the one in session, if last
 * saved at least older_than seconds ago: on a timer, and with 0 at exit. */
void bof_bbs_read_marks_flush(int older_than);

/* Lemmy's MarkPostAsRead, for the person in session: the posts post_ids
 * (needs a backend with IDs) or, from a BBS UI, the post bbs_post_file of
 * board bbs_board_id changed at bbs_modified, marked read (read 1) or unread. A
 * board other than the one entered is entered for it, then left again.
 * Errors: couldnt_find_post, bbs_storage_not_supported, invalid_body_field. */
typedef struct bof_mark_post_as_read_t {
    const bof_post_id_t *post_ids;
    int npost_ids;
    int bbs_board_id;                 /* BBS: when npost_ids is 0 */
    const char *bbs_post_file;
    int64_t bbs_modified;
    int read;
} bof_mark_post_as_read_t;

bof_error_t bof_mark_post_as_read(const bof_mark_post_as_read_t *req);
/* Whether a post is unread (Lemmy's read: false): 0 read, 1 unread, 2 read
 * but changed since (Lemmy's unread_comments > 0; the BBS cannot count
 * them). By its file name, or by the time in it. */
int bof_bbs_post_is_unread(int bbs_board_id, const char *fname,
                           int64_t modified);
int bof_bbs_post_unread_time(int bbs_board_id, int64_t ftime,
                             int64_t modified);
/* BBS: marks a whole board read (or unread), or read up to a time. */
void bof_bbs_mark_community_read(int bbs_board_id, int is_all_read);
void bof_bbs_mark_community_read_until(int bbs_board_id, int64_t t);
/* BBS: a time read nearest to ftime, newer (forward) or older, into
 * *result: 1 found, 0 none, -1 no marks for the board. Marks are ranges,
 * so the caller looks for the first post read from there. */
int bof_bbs_search_read(int bbs_board_id, int64_t ftime, int forward,
                        int64_t *result);

/* BBS: whether readmark.svc failed this session: it
 * could not be reached, or gave no answer in 1s and then 5s more. Every
 * post then counts as read; what is read is kept and saved at the end if
 * it answers by then. For the caller to tell the person, once. */
int bof_bbs_read_marks_unavailable(void);
/* BBS: fn is called before asking readmark.svc again, for longer, as it
 * gave no answer in 1s: to tell the person to wait. */
void bof_bbs_read_marks_on_slow(void (*fn)(void));

/* ------------------------------------------------------------------------
 * Reports
 * ------------------------------------------------------------------------ */

/* A report of a post or a comment to the moderators of its board (Lemmy's
 * post_report and comment_report, in one list as Lemmy 1.0 lists them).
 * The files backend numbers them in their board, 1-based, in the order
 * made; nest.svc numbers them globally, as Lemmy, apart for each type.
 * Lemmy keeps the reported text; for a post this keeps its title and the
 * version of its content (the time capsule keeps what edits replace), for
 * a comment what it said. Who reported is for the site's admins: the UI
 * does not show it to moderators. */
enum {
    BOF_REPORT_POST = 1,
    BOF_REPORT_COMMENT = 2,
};

typedef struct bof_report_t {
    int64_t bbs_size;              /* the version of the post reported */
    uint64_t bbs_hash;
    int32_t id;
    int32_t type;                  /* BOF_REPORT_* */
    int64_t published;
    int64_t updated;               /* resolved or reopened; 0 if never */
    int32_t resolved;
    int32_t bbs_floor;             /* the comment's */
    int32_t violates_instance_rules; /* for the site's admins only */
    int32_t bbs_reserved;
    char creator[16];              /* who reported */
    char resolver[16];
    char bbs_post_file[BOF_POST_FILE_MAX];  /* the post's file name */
    char original_post_name[80];   /* its title */
    char original_comment_text[256];
    char reason[512];              /* up to six lines typed, as one */
    char bbs_community[BOF_COMMUNITY_NAME_MAX]; /* the board */
    /* The lines of the post the reporter marked (1-based, of its body as
     * then; 0 if none), and what they said (Lemmy's original_post_body,
     * here only those lines, control codes stripped). */
    int32_t bbs_line_from, bbs_line_to;
    char original_post_body[1024];
} bof_report_t;

/* At most this many reports by a person on a board in this many seconds
 * (rate_limit_error). */
#define BOF_REPORT_RATE_MAX     (5)
#define BOF_REPORT_RATE_WINDOW  (60 * 60)

/* Lemmy's CreatePostReport (no comment) and CreateCommentReport (with
 * bbs_floor and what the comment said). One open report per person per
 * post or comment (bbs_already_reported). out (if not NULL) gets it. */
typedef struct bof_create_report_t {
    bof_post_ref_t post;           /* bbs_index is not checked (may be 0) */
    int bbs_floor;                 /* 0: the post */
    const char *bbs_comment_text;  /* the comment's, as read */
    const char *reason;
    int violates_instance_rules;
    /* BBS: the lines of the post marked (1-based, of its body, as
     * bof_bbs_get_post_body() gives it) and what they say. */
    int bbs_line_from, bbs_line_to;
    const char *bbs_lines;
} bof_create_report_t;

bof_error_t bof_create_report(const bof_actor_t *actor,
                              const bof_create_report_t *req,
                              bof_report_t *out);

/* Lemmy's ListReports: the reports of a board, newest first, but those
 * that violate the rules of the site; or, with no community, those on all
 * boards, for the site's admins (deliberate deviation: Lemmy also shows
 * them to the moderators, but PTT's moderators do not judge the rules of
 * the site). */
typedef struct bof_list_reports_t {
    const char *community;         /* NULL: the site's */
    int unresolved_only;
    int limit;                     /* room in reports */
} bof_list_reports_t;

typedef struct bof_list_reports_response_t {
    bof_report_t *reports;         /* by the caller */
    int count;
    int bbs_unresolved;            /* open reports of the board, in all */
} bof_list_reports_response_t;

/* For an actor with a person: the moderators of the board
 * (BOF_CAN_MODERATE_COMMUNITY: not_a_moderator), or for the site's, its admins
 * and the police (not_an_admin). */
bof_error_t bof_list_reports(const bof_actor_t *actor,
                             const bof_list_reports_t *req,
                             bof_list_reports_response_t *out);

/* Lemmy's ResolvePostReport / ResolveCommentReport (resolved: 0 to open it
 * again). Errors: couldnt_resolve_report (no such report). */
typedef struct bof_resolve_report_t {
    const char *community;
    int32_t type;                  /* BOF_REPORT_*: IDs are per type */
    int32_t report_id;
    int resolved;
} bof_resolve_report_t;

bof_error_t bof_resolve_report(const bof_actor_t *actor,
                               const bof_resolve_report_t *req,
                               bof_report_t *out);

/* BBS: resolves (or opens again) every report of a post and its comments
 * (bbs_floor 0), or of the comment at bbs_floor; *count (if not NULL) gets
 * how many changed. Lemmy resolves the reports of what is removed this
 * way (bof does so after bof_remove_post(), bof_bbs_hide_post() and
 * bof_remove_comment()); PTT also lets moderators resolve those of an item
 * at once. For moderators. */
typedef struct bof_bbs_resolve_item_reports_t {
    const char *community;
    const char *bbs_post_file;
    int bbs_floor;
    const bof_comment_t *bbs_comments;  /* or of all these, if any */
    int bbs_ncomments;
    int resolved;
} bof_bbs_resolve_item_reports_t;

bof_error_t bof_bbs_resolve_item_reports(
    const bof_actor_t *actor, const bof_bbs_resolve_item_reports_t *req,
    int *count);

/* Whether a post still has the content reported (1), or was edited (0). */
int bof_bbs_report_matches_post(const char *bbs_dir, const bof_report_t *r);

/* ------------------------------------------------------------------------
 * Modlog
 * ------------------------------------------------------------------------ */

/* A record of the modlog of a board (Lemmy's modlog, which keeps a table
 * per kind of action: mod_remove_post, mod_lock_post, ...). PTT records
 * are text: an action (a short name) and fields, a line each, built with
 * bof_modlog_*() and written to the public modlog and the audit record of
 * the board. */
/* The actions: X(code, name, arguments), whose text is the format
 * bof_str_mod_<name> (bof_strings.h) of arguments s (const char *) and d
 * (int). */
#define BOF_MODLOG_ACTIONS(X) \
    X(EDIT_SETTINGS, edit_settings, "") \
    X(EDIT_FILE, edit_file, "") \
    X(REMOVE_FILE, remove_file, "") \
    X(EDIT_ATTRS, edit_attrs, "") \
    X(EDIT_PERMS, edit_perms, "") \
    X(EDIT_POST_LIMITS, edit_post_limits, "") \
    X(EDIT_PETITION_LIMITS, edit_petition_limits, "") \
    X(EDIT_MODERATORS, edit_moderators, "") \
    X(MERGE_BOARD, merge_board, "") \
    X(REBUILD_INDEX, rebuild_index, "") \
    X(EDIT_POST_TITLE, edit_post_title, "ss") \
    X(REMOVE_POST, remove_post, "") \
    X(REMOVE_BADPOST, remove_badpost, "") \
    X(REMOVE_POSTS, remove_posts, "d") \
    X(REMOVE_POST_RANGE, remove_post_range, "") \
    X(RESTORE_POST, restore_post, "") \
    X(HIDE_POST, hide_post, "") \
    X(UNHIDE_POST, unhide_post, "") \
    X(MASK_POST, mask_post, "") \
    X(LOCK_POST, lock_post, "") \
    X(UNLOCK_POST, unlock_post, "") \
    X(MARK_SUSPICIOUS, mark_suspicious, "") \
    X(UNMARK_SUSPICIOUS, unmark_suspicious, "") \
    X(RESET_POST_SCORE, reset_post_score, "d") \
    X(FORCE_COMMENT, force_comment, "") \
    X(REMOVE_COMMENT, remove_comment, "s") \
    X(REMOVE_COMMENTS, remove_comments, "d") \
    X(RESTORE_COMMENT, restore_comment, "s") \
    X(BAN, ban, "sd") \
    X(UNBAN, unban, "sd") \
    X(CREATE_POLL, create_poll, "") \
    X(CLOSE_POLL, close_poll, "") \
    X(REMOVE_POLL, remove_poll, "") \
    X(REMOVE_POLLS, remove_polls, "d") \
    X(CREATE_LOTTERY, create_lottery, "") \
    X(CLOSE_LOTTERY, close_lottery, "") \
    X(DRAW_LOTTERY, draw_lottery, "") \
    X(RESUME_LOTTERY, resume_lottery, "") \
    X(END_LOTTERY, end_lottery, "") \
    X(UNLOCK_LOTTERY, unlock_lottery, "")

typedef enum bof_modlog_action_t {
#define BOF_X(code, name, args) BOF_MODLOG_##code,
    BOF_MODLOG_ACTIONS(BOF_X)
#undef BOF_X
    BOF_MODLOG_NACTIONS
} bof_modlog_action_t;

typedef struct bof_modlog_t {
    char action[80];
    char fields[511 * 2];
    /* Fields only in the audit record, added by bof_modlog_add_audit(). */
    char audit_lines[511];
    /* More lines only in the audit record, after those (e.g. which posts). */
    const char *audit_fields;
    /* Set by bof_modlog_set_*(): put after the action on the first line if
     * it fits there (with the reason, if any, when both fit), or else
     * first_lines as the first fields. */
    char first[511];
    char first_lines[511 * 2];
    /* The action is also recorded in the police log: the reason is only in
     * the audit record. */
    int reason_audit_only;
    /* For the modlog of nest.svc: Lemmy's kind (mod_remove_post, ...) or
     * bbs_*, NULL for bbs_other; the post (file name) and floor it is
     * about; whether it undoes the action (restored, unlocked); and the
     * person it is about. bof sets them for the calls on posts, comments
     * and bans. */
    const char *bbs_kind;
    const char *bbs_post_file;
    int bbs_floor;
    int bbs_undo;
    const char *bbs_other_person;    /* e.g. who was banned */
} bof_modlog_t;

/* Format checks (the BBS is built with gcc or clang). */
#define BOF_PRINTF(f, a) __attribute__((format(printf, f, a)))

/* Starts a record of the action, with its arguments. Returns m. */
bof_modlog_t *bof_modlog_init(bof_modlog_t *m, bof_modlog_action_t action, ...);
/* Adds the field "label: value". */
void bof_modlog_add(bof_modlog_t *m, const char *label, const char *fmt, ...)
    BOF_PRINTF(3, 4);
/* Adds the field "label: from => to" (to on the next line if too long). */
void bof_modlog_add_change(bof_modlog_t *m, const char *label,
                           const char *from, const char *to);
/* Sets what the record is about: the value (or the change) after the action
 * on the first line if it fits there, or else as the first field. */
void bof_modlog_set_field(bof_modlog_t *m, const char *label,
                          const char *fmt, ...) BOF_PRINTF(3, 4);
void bof_modlog_set_change(bof_modlog_t *m, const char *label,
                           const char *from, const char *to);
/* The bits changed from from to to, as "+name -name" (names[i] for bit i):
 * as a field, or as what the record is about. Nothing if none changed. */
void bof_modlog_add_flags(bof_modlog_t *m, const char *label, uint32_t from,
                          uint32_t to, const char * const *names, int nnames);
void bof_modlog_set_flags(bof_modlog_t *m, const char *label, uint32_t from,
                          uint32_t to, const char * const *names, int nnames);
/* Adds the field "label: value" only to the audit record (e.g. what was
 * removed). */
void bof_modlog_add_audit(bof_modlog_t *m, const char *label,
                          const char *fmt, ...) BOF_PRINTF(3, 4);
/* Adds a post as "date author title" field. */
void bof_modlog_add_post(bof_modlog_t *m, const bof_post_t *post);

/* What person, who moderates community, is shown as in its modlog. */
const char *bof_bbs_mod_role(const bof_person_t *person,
                             const bof_community_t *community);

/* Formats the records of m by actor for the public modlog (*msg) and the
 * audit record (*amsg), to free(), e.g. for a preview. The reason is
 * left out of the public one if reason_audit_only (actions also recorded
 * in the police log). Returns -1 if out of memory. */
int bof_modlog_format(const bof_actor_t *actor, const char *reason,
                      int reason_audit_only, const bof_modlog_t *m,
                      char **msg, char **amsg);
/* Writes the records of m into the modlog of community. Returns 0, or -1
 * (invalid arguments, out of memory). */
int bof_modlog_write(const char *community, const bof_actor_t *actor,
                     const char *reason, int reason_audit_only,
                     const bof_modlog_t *m);
/* Notes in the audit record that actor edited the public modlog. Returns
 * 0, or -1 if it could not be written. */
int bof_modlog_note_edit(const char *community, const bof_actor_t *actor);
/* Where the public modlog (or the audit record) of community is (Lemmy's
 * GetModlog reads it from the database). */
void bof_get_modlog_path(const char *community, int audit, char *path,
                         size_t sz);

/* A record of the modlog as the backend keeps it (Lemmy's modlog views, all
 * kinds in one list as Lemmy 1.0 lists them). BBS records also keep the
 * texts of the files; texts are UTF-8, cut to fit. */
typedef struct bof_modlog_entry_t {
    int64_t id;                    /* a serial of the whole site */
    int64_t published;
    bof_comment_id_t comment_id;   /* 0 if not about a comment */
    uint64_t mod_person_id;        /* the account; 0 if hidden */
    bof_post_id_t post_id;         /* 0 if not about a post */
    int32_t bbs_undo;              /* restored, unlocked, unmuted */
    int64_t expires;               /* of a ban; 0 if none or not kept */
    char kind[32];                 /* mod_remove_post, ..., or bbs_* */
    char bbs_community[BOF_COMMUNITY_NAME_MAX];
    char mod_person_name[16];      /* "" if hidden */
    char bbs_mod_role[32];         /* shown instead of the mod */
    char other_person_name[16];    /* e.g. who was banned */
    char bbs_action[80];
    char reason[512];
    char bbs_text[2048];           /* of the public modlog; "" for none */
    char bbs_audit_text[4096];     /* bbs_audit only */
    char bbs_from[64];             /* bbs_audit only */
} bof_modlog_entry_t;

/* Lemmy's GetModlog: the records of a board (or all boards), newest first,
 * those matching every filter given. Deliberate deviations: the other
 * person is by name (records keep names, as the BBS does), and pages go
 * back by ID (bbs_before_id, as Lemmy 1.0's cursor). */
typedef struct bof_get_modlog_t {
    const char *community;         /* NULL: all boards, for the site's */
    const char *type_;             /* a kind; NULL: all */
    uint64_t mod_person_id;
    const char *bbs_other_person;
    bof_post_id_t post_id;
    bof_comment_id_t comment_id;
    int64_t bbs_before_id;         /* 0: from the newest */
    int limit;                     /* room in entries */
    /* BBS: also who did it and from where (bbs_audit_text, bbs_from, and
     * the mod where a role is shown), for moderators. */
    int bbs_audit;
} bof_get_modlog_t;

typedef struct bof_get_modlog_response_t {
    bof_modlog_entry_t *entries;   /* by the caller */
    int count;
} bof_get_modlog_response_t;

/* Anyone who may read the board, as Lemmy's modlog is public (but hidden
 * boards); bbs_audit for its moderators (not_a_moderator). All boards for
 * the site's admins and the police (not_an_admin), as some are hidden.
 * Errors: bbs_storage_not_supported (the files backend: the audit record
 * is the file of bof_get_modlog_path()). */
bof_error_t bof_get_modlog(const bof_actor_t *actor,
                           const bof_get_modlog_t *req,
                           bof_get_modlog_response_t *out);

/* ------------------------------------------------------------------------
 * Private messages (mails)
 *
 * Lemmy's private_message. Lemmy keeps a message once and only its creator
 * deletes it; PTT keeps a copy per mailbox (the recipient's, the sender's
 * saved copy), each read, marked and deleted on its own, as Reddit's inbox
 * and sent: so a mail is named by its mailbox and file name. mailbox.svc
 * keeps them (deleted ones in a trash, restored with deleted = 0); the
 * mailbox is read from its cache (home/<c>/<id>/.DIR and the M.* files).
 * ------------------------------------------------------------------------ */

/* Lemmy's private_message.id: mailbox.svc's, 0 with the files. */
typedef uint64_t bof_private_message_id_t;

/* Where a mail is: its mailbox (a userid as registered) and file name, and
 * where the UI last saw it in .DIR (1-based; 0 if not known). */
typedef struct bof_private_message_ref_t {
    const char *bbs_mailbox;
    const char *bbs_filename;
    int bbs_index;
} bof_private_message_ref_t;

/* A mail. Header texts are UTF-8; file content stays in storage encoding. */
typedef struct bof_private_message_t {
    bof_private_message_id_t id;
    char creator[16];                /* userid, or "" (system, Internet) */
    char recipient[16];              /* userid, or "" */
    int64_t published;
    int64_t updated;                 /* 0 if never edited */
    int read;
    int deleted;                     /* in the trash */
    int64_t bbs_deleted_at;
    char bbs_deleted_by[16];
    uint64_t bbs_bytes;
    char bbs_path[BOF_PATH_MAX];     /* its file (not of the trash) */
    bof_post_t *bbs_header; /* by the caller (or NULL): the record */
} bof_private_message_t;

/* Lemmy's CreatePrivateMessage. The content is content (content_len bytes),
 * the file bbs_file, or that of the mail bbs_copy_of (a saved copy: shared,
 * a hard link in the cache). The list shows bbs_owner (default: the actor)
 * and bbs_title; bbs_creator is who wrote it (default: the actor; "" for
 * the system or the Internet) and bbs_recipient whom to (default: the
 * mailbox; another for a saved copy). The recipient is alerted unless bbs_filemode
 * has BOF_PRIVATE_MESSAGE_FLAG_READ. The caller has checked the rules (limits,
 * rejections). Errors: couldnt_find_person, couldnt_create_private_message. */
typedef struct bof_create_private_message_t {
    const char *recipient;           /* the mailbox */
    const char *content;
    size_t content_len;
    const char *bbs_file;
    const bof_private_message_ref_t *bbs_copy_of;
    const char *bbs_title;
    const char *bbs_owner;
    const char *bbs_creator;
    const char *bbs_recipient;
    uint16_t bbs_filemode;           /* BOF_PRIVATE_MESSAGE_FLAG_* */
} bof_create_private_message_t;
bof_error_t bof_create_private_message(const bof_actor_t *actor,
                                       const bof_create_private_message_t *req,
                                       bof_private_message_t *out);

/* Lemmy's EditPrivateMessage: the content becomes the file bbs_file (or
 * content); bbs_title, if set, the title. Errors:
 * couldnt_find_private_message, couldnt_update_private_message. */
typedef struct bof_edit_private_message_t {
    bof_private_message_ref_t private_message;
    const char *content;
    size_t content_len;
    const char *bbs_file;
    const char *bbs_title;
} bof_edit_private_message_t;
bof_error_t bof_edit_private_message(const bof_actor_t *actor,
                                     const bof_edit_private_message_t *req);

/* Lemmy's MarkPrivateMessageAsRead; bof_bbs_mark_all_private_messages_as_read()
 * for all of a mailbox. Errors: couldnt_find_private_message,
 * couldnt_update_private_message. */
bof_error_t bof_mark_private_message_as_read(const bof_actor_t *actor,
                                             const bof_private_message_ref_t *pm,
                                             int read);
bof_error_t bof_bbs_mark_all_private_messages_as_read(const bof_actor_t *actor,
                                                      const char *mailbox);

/* BBS: sets and clears bits of the filemode of a mail
 * (BOF_PRIVATE_MESSAGE_FLAG_*); the record goes to *bbs_header (if given). */
bof_error_t bof_bbs_set_private_message_modes(const bof_actor_t *actor,
                                              const bof_private_message_ref_t *pm,
                                              uint16_t set, uint16_t clear,
                                              bof_post_t *bbs_header);

/* Lemmy's DeletePrivateMessage: deleted 1 moves the mail to the trash, 0
 * puts it back (with the files: from the time capsule, as read, its other
 * modes lost). Errors: couldnt_find_private_message, couldnt_update_private_message. */
bof_error_t bof_delete_private_message(const bof_actor_t *actor,
                                       const bof_private_message_ref_t *pm,
                                       int deleted);

/* BBS: deletes the mails of a mailbox that bbs_selected() picks (index
 * 1-based), but those with bits of bbs_keep_modes; bbs_removed() is told
 * of each. Returns the number deleted in *deleted. */
bof_error_t bof_bbs_delete_private_messages(
    const bof_actor_t *actor, const char *mailbox, uint16_t bbs_keep_modes,
    int (*bbs_selected)(const bof_post_t *fh, int index, void *ctx),
    void (*bbs_removed)(const bof_post_t *fh, void *ctx), void *ctx,
    int *deleted);

/* Lemmy's GetPrivateMessages of a mailbox (bbs_trash: of its trash), from
 * offset, up to limit into out (each with bbs_header, if set, filled).
 * Returns the number in *count and all of them in *total (if given).
 * With the files, the recipient is the mailbox and updated and
 * bbs_deleted_by are not known. */
typedef struct bof_get_private_messages_t {
    const char *bbs_mailbox;
    int bbs_trash;
    int unread_only;
    int offset;
    int limit;
} bof_get_private_messages_t;
bof_error_t bof_get_private_messages(const bof_get_private_messages_t *req,
                                     bof_private_message_t *out, int *count,
                                     int *total);

/* BBS: the counts of a mailbox: its mails, those unread (Lemmy's
 * GetUnreadCount, private_messages) and those in its trash; each only if
 * asked (not NULL). A mailbox never written counts 0. With the files, mails
 * are the records of .DIR, as the limits of mailboxes count them. */
bof_error_t bof_bbs_get_mailbox_counts(const char *mailbox, int *mails,
                                       int *unread, int *trash);

/* BBS: the content of a mail (also of the trash) into the file path. */
bof_error_t bof_bbs_get_private_message_file(const bof_private_message_ref_t *pm,
                                             const char *path);

/* BBS: the content of a mail (as in the home) as a file to read, its path in
 * path: the file cache of mailbox.svc or the file in the home (*shared = 1:
 * do not change or remove it), or a copy in tmp/<pid>/ (*shared = 0). */
bof_error_t bof_bbs_private_message_path(const bof_private_message_ref_t *pm,
                                         char *path, size_t sz, int *shared);

/* BBS: makes the list of a mailbox again (.DIR): from mailbox.svc, or from the
 * files (bin/buildir). */
bof_error_t bof_bbs_rebuild_mailbox(const bof_actor_t *actor,
                                    const char *mailbox);

/* BBS: a mail written as a stream: bof_bbs_mail_begin() opens it (NULL if it
 * cannot), bof_bbs_mail_end() creates the mail of what was written with req
 * (whose content it sets), and bof_bbs_mail_abort() forgets it. */
typedef struct bof_bbs_mail_t {
    char *text;
    size_t len;
    void *fp;                        /* FILE * */
} bof_bbs_mail_t;
void *bof_bbs_mail_begin(bof_bbs_mail_t *m);
bof_error_t bof_bbs_mail_end(bof_bbs_mail_t *m, const bof_actor_t *actor,
                             bof_create_private_message_t *req,
                             bof_private_message_t *out);
void bof_bbs_mail_abort(bof_bbs_mail_t *m);
/* BBS: bof_bbs_mail_end() into the mailbox of the account recipient (in
 * any case), from the system: bbs_owner shown, no creator. Returns 0, or -1
 * if it failed (and it is forgotten). */
int bof_bbs_mail_to(bof_bbs_mail_t *m, const char *recipient,
                    const char *owner, const char *title, uint16_t filemode);

#ifdef __cplusplus
}
#endif

#endif /* INCLUDE_BOF_H */
