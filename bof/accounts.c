/*
 * accounts.c - bof (Birds Of Feather): changes of the accounts.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The calls name the account by a person ref, check the actor (as Lemmy
 * does for each call), then go to the backend of the accounts
 * (bof_person_ops_t in bof_storage.h), as mails go to theirs: person.svc
 * (bof/person/person.c).
 *
 * An actor without bbs_person is the caller that has checked (mbbsd, util).
 * With one: an account admin (a sysop, or PERM_ACCOUNTS) may change any
 * account, but only a sysop gives or takes PERM_SYSOP; a person may change
 * its own settings, password, 2FA and contact details, nothing else.
 */

#include "bof_int.h"
#include "bof_storage.h"

#define DEFAULT_PERSON bof_person_svc

static const bof_person_ops_t *backend;
static void *backend_ctx;

void
bof_person_set(const bof_person_ops_t *ops, void *ctx)
{
    backend = ops;
    backend_ctx = ops ? ctx : NULL;
}

static const bof_person_ops_t *
bof_person_get(void **ctx)
{
    if (!backend)
        bof_person_set(&DEFAULT_PERSON, NULL);
    *ctx = backend_ctx;
    return backend;
}

#define CALL(op, ...) ({                                                    \
    void *c_;                                                               \
    const bof_person_ops_t *b_ = bof_person_get(&c_);                       \
    b_->op ? b_->op(c_, __VA_ARGS__) : BOF_ERR_BBS_STORAGE_NOT_SUPPORTED; })

// What the actor may do to an account.
enum { SELF_OK = 1, SYSOP_ONLY = 2 };

static int
account_admin(const bof_person_t *p)
{
    return p->admin || (p->bbs_perms & (PERM_SYSOP | PERM_ACCOUNTS));
}

// The live account ref names, into *p and *id (its person ID), if the
// actor may change it (how: SELF_OK, SYSOP_ONLY).
static bof_error_t
account_of(const bof_actor_t *actor, const bof_person_ref_t *ref, int how,
           bof_person_t *p, int *id)
{
    const bof_person_t *a = actor ? actor->bbs_person : NULL;
    bof_error_t err;

    if (!ref)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = bof_bbs_resolve_person(ref, p)) != BOF_OK)
        return err;
    int pid;
    if (p->deleted || (pid = bof_bbs_person_id(p->bbs_local_user)) <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if (id)
        *id = pid;
    if (!a)
        return BOF_OK;
    if ((how & SYSOP_ONLY) && !a->admin && !(a->bbs_perms & PERM_SYSOP))
        return BOF_ERR_NOT_AN_ADMIN;
    if (account_admin(a))
        return BOF_OK;
    if ((how & SELF_OK) && a->bbs_local_user &&
        a->bbs_local_user == p->bbs_local_user)
        return BOF_OK;
    return BOF_ERR_NOT_AN_ADMIN;
}

#define ACCOUNT(ref, how) \
    bof_person_t p_; int pid; bof_error_t err_; \
    if ((err_ = account_of(actor, (ref), (how), &p_, &pid)) != BOF_OK) \
        return err_

bof_error_t
bof_bbs_set_perms(const bof_actor_t *actor, const bof_bbs_set_perms_t *req,
                  uint32_t *after)
{
    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(&req->person, ((req->set | req->clear) & PERM_SYSOP) ? SYSOP_ONLY : 0);
    return CALL(set_perms, &p_, req->set, req->clear, req->reason, after);
}

bof_error_t
bof_bbs_set_roles(const bof_actor_t *actor, const bof_bbs_set_perms_t *req,
                  uint32_t *after)
{
    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(&req->person, 0);
    return CALL(set_roles, &p_, req->set, req->clear, after);
}

bof_error_t
bof_bbs_set_2fa(const bof_actor_t *actor, const bof_person_ref_t *person,
                uint8_t mode)
{
    ACCOUNT(person, SELF_OK);
    return CALL(set_2fa, &p_, mode);
}

bof_error_t
bof_bbs_enable_2fa(const bof_actor_t *actor, const bof_bbs_enable_2fa_t *req)
{
    if (!req || !req->totp_secret || !*req->totp_secret || !req->mode)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(&req->person, SELF_OK);
    return CALL(enable_2fa, &p_, p_.name, req);
}

bof_error_t
bof_bbs_verify_2fa(const bof_actor_t *actor, const bof_person_ref_t *person,
                   const char *code)
{
    if (!code || !*code)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(person, SELF_OK);
    return CALL(verify_2fa, &p_, p_.name, code);
}

bof_error_t
bof_bbs_set_registration(const bof_actor_t *actor,
                         const bof_bbs_set_registration_t *req,
                         uint32_t *level_after)
{
    // How it was verified is the admins'; the contact details are the
    // person's own too.
    const unsigned own = BOF_BBS_REG_EMAIL | BOF_BBS_REG_ADDRESS |
                         BOF_BBS_REG_CAREER |
                         BOF_BBS_REG_UA_VERSION;
    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    int self = !(req->set & ~own) && !req->perm_set && !req->perm_clear;
    ACCOUNT(&req->person, (self ? SELF_OK : 0) |
            (((req->perm_set | req->perm_clear) & PERM_SYSOP) ? SYSOP_ONLY : 0));
    return CALL(set_registration, &p_, req, level_after);
}

bof_error_t
bof_bbs_save_settings(const bof_actor_t *actor,
                      const bof_bbs_save_settings_t *req)
{
    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    // Bought mailboxes and chess records are not the person's to set.
    int self = !req->exmailbox;
    for (int i = 0; i < 3; i++)
        self &= !req->five[i] && !req->chc[i];
    self &= !(req->set & BOF_BBS_ST_ELO);
    ACCOUNT(&req->person, self ? SELF_OK : 0);
    return CALL(save_settings, &p_, req);
}

void
bof_counters_of(const userec_t *u, bof_bbs_counters_t *c)
{
    c->money = u->money;
    c->badpost = u->badpost;
    c->vl_count = u->vl_count;
    c->numposts = u->numposts;
    c->numlogindays = u->numlogindays;
    c->timeviolatelaw = time4_to_time(u->timeviolatelaw);
    c->timeremovebadpost = time4_to_time(u->timeremovebadpost);
    c->lastlogin = time4_to_time(u->lastlogin);
    c->lastseen = time4_to_time(u->lastseen);
    strlcpy(c->lasthost, u->lasthost, sizeof(c->lasthost));
}

void
bof_bbs_counters_into(const bof_bbs_counters_t *c, userec_t *u)
{
    u->money = c->money > INT32_MAX ? INT32_MAX :
               c->money < INT32_MIN ? INT32_MIN : (int32_t)c->money;
    u->badpost = (uint8_t)c->badpost;
    u->vl_count = (uint16_t)c->vl_count;
    u->numposts = (uint32_t)c->numposts;
    u->numlogindays = (uint32_t)c->numlogindays;
    u->timeviolatelaw = time_to_time4(c->timeviolatelaw);
    u->timeremovebadpost = time_to_time4(c->timeremovebadpost);
    u->lastlogin = time_to_time4(c->lastlogin);
    u->lastseen = time_to_time4(c->lastseen);
    strlcpy(u->lasthost, c->lasthost, sizeof(u->lasthost));
}

bof_error_t
bof_bbs_adjust(const bof_actor_t *actor, const bof_bbs_adjust_t *req,
               bof_bbs_counters_t *out)
{
    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(&req->person, 0);
    return CALL(adjust, &p_, req, out);
}

bof_error_t
bof_bbs_get_counters(const bof_person_ref_t *person, bof_bbs_counters_t *out)
{
    const bof_actor_t *actor = NULL;
    if (!out)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(person, 0);
    return CALL(get_counters, &p_, out);
}

bof_error_t
bof_bbs_set_password(const bof_actor_t *actor,
                     const bof_bbs_set_password_t *req)
{
    if (!req || !req->bbs_fhash || !req->bbs_bhash)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(&req->person, SELF_OK);
    return CALL(set_password, &p_, p_.name, req->bbs_fhash, req->bbs_bhash);
}

bof_error_t
bof_bbs_restore_account(const bof_actor_t *actor, const bof_person_ref_t *person,
                        const userec_t *backup)
{
    if (!backup)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(person, 0);
    if (strcasecmp(backup->userid, p_.name) != 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    return CALL(restore_account, &p_, backup);
}

bof_error_t
bof_bbs_transfer(const bof_actor_t *actor, const bof_bbs_transfer_t *req,
                 int64_t *before, int64_t *after)
{
    bof_person_t *to;
    bof_error_t e;
    int tpid;
    if (!req || req->count <= 0 || !req->to || req->debit < 0 || req->credit < 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(&req->from, SELF_OK);
    if (!(to = malloc(sizeof(*to) * req->count)))
        return BOF_ERR_UNKNOWN;
    for (int i = 0; i < req->count; i++) {
        if ((e = account_of(NULL, &req->to[i], 0, &to[i], &tpid)) != BOF_OK ||
            tpid == pid) {
            free(to);
            return e != BOF_OK ? e : BOF_ERR_INVALID_BODY_FIELD;
        }
    }
    bof_error_t err = CALL(transfer, &p_, to, req->count, req, before, after);
    free(to);
    return err;
}

bof_error_t
bof_bbs_rename_account(const bof_actor_t *actor,
                       const bof_person_ref_t *person, const char *new_name,
                       unsigned bbs_flags)
{
    if (!new_name || !is_validuserid(new_name))
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(person, 0);
    return CALL(rename_account, &p_, p_.name, new_name, bbs_flags);
}

bof_error_t
bof_bbs_register(const bof_actor_t *actor GCC_UNUSED, const userec_t *u,
                 const char *ip, int *person_id)
{
    int id = 0;
    bof_error_t err;
    if (!u || !is_validuserid(u->userid))
        return BOF_ERR_INVALID_BODY_FIELD;
    err = CALL(register_account, u, ip, &id);
    if (err == BOF_OK && person_id)
        *person_id = id;
    return err;
}

// --------------------------------------------------------------------------
// Lemmy's calls about the accounts

// The actor's own account (Lemmy acts on the authenticated local user).
static bof_person_ref_t
own_ref(const bof_actor_t *actor)
{
    bof_person_ref_t r = { 0 };
    if (actor) {
        r.bbs_local_user = actor->bbs_local_user;
        r.name = r.bbs_local_user ? NULL : actor->name;
    }
    return r;
}

bof_error_t
bof_save_user_settings(const bof_actor_t *actor,
                       const bof_save_user_settings_t *req)
{
    if (!actor || !req)
        return BOF_ERR_INVALID_BODY_FIELD;
    bof_bbs_save_settings_t s = { .person = own_ref(actor) };
    if (req->display_name) {
        s.set |= BOF_BBS_ST_DISPLAY_NAME;
        s.display_name = req->display_name;
    }
    if (req->show_nsfw) {
        s.set |= BOF_BBS_ST_SHOW_NSFW;
        s.show_nsfw = *req->show_nsfw ? 1 : 0;
    }
    if (!s.set)
        return BOF_OK;
    return bof_bbs_save_settings(actor, &s);
}

bof_error_t
bof_change_password(const bof_actor_t *actor, const bof_change_password_t *req)
{
    userec_t u;
    bof_person_t p;
    int pid;
    bof_error_t err;

    if (!actor || !req || !req->new_password || !req->new_password_verify ||
        !req->old_password)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (strcmp(req->new_password, req->new_password_verify) != 0)
        return BOF_ERR_PASSWORDS_DONT_MATCH;
    bof_person_ref_t me = own_ref(actor);
    if ((err = account_of(NULL, &me, 0, &p, &pid)) != BOF_OK)
        return err;
    if (passwd_query(pid, &u) != 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    // checkuser_passwd() and setuser_passwd() wipe what they are given.
    char old[128], pw[128];
    if (strlen(req->old_password) >= sizeof(old) ||
        strlen(req->new_password) >= sizeof(pw))
        return BOF_ERR_INVALID_BODY_FIELD;
    strlcpy(old, req->old_password, sizeof(old));
    strlcpy(pw, req->new_password, sizeof(pw));
    int ok = checkuser_passwd(&u, old);
    if (ok)
        setuser_passwd(&u, pw);
    explicit_bzero(old, sizeof(old));
    explicit_bzero(pw, sizeof(pw));
    if (!ok)
        return BOF_ERR_INCORRECT_LOGIN;
    bof_bbs_set_password_t sp = { .person = me, .bbs_fhash = u.pw_fhash,
                                  .bbs_bhash = u.pw_bhash };
    err = bof_bbs_set_password(actor, &sp);
    explicit_bzero(&u, sizeof(u));
    return err;
}

bof_error_t
bof_add_admin(const bof_actor_t *actor, const bof_add_admin_t *req)
{
    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    bof_bbs_set_perms_t s = {
        .person = req->person, .reason = "AddAdmin",
        .set = req->added ? PERM_SITE_ADMIN : 0,
        .clear = req->added ? 0 : PERM_ADMIN_ONLY,
    };
    // Only a sysop makes or unmakes admins, as Lemmy's AddAdmin.
    const bof_person_t *a = actor ? actor->bbs_person : NULL;
    if (a && !a->admin && !(a->bbs_perms & PERM_SYSOP))
        return BOF_ERR_NOT_AN_ADMIN;
    return bof_bbs_set_perms(actor, &s, NULL);
}

bof_error_t
bof_person_blocks(const bof_actor_t *actor,
                  char names[][16], int max, int *count)
{
    bof_person_t p;
    bof_error_t err;
    void *ctx;
    const bof_person_ops_t *b;

    if (count)
        *count = 0;
    if (!actor || !names || max <= 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    bof_person_ref_t me = own_ref(actor);
    if ((err = account_of(NULL, &me, 0, &p, NULL)) != BOF_OK)
        return err;
    if (!p.id)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if (!(b = bof_person_get(&ctx)) || !b->blocks)
        return BOF_ERR_UNKNOWN;
    return b->blocks(ctx, p.id, names, max, count);
}

bof_error_t
bof_block_person(const bof_actor_t *actor, const bof_block_person_t *req)
{
    bof_person_t me_p, target_p;
    bof_error_t err;
    void *ctx;
    const bof_person_ops_t *b;

    if (!actor || !req)
        return BOF_ERR_INVALID_BODY_FIELD;
    bof_person_ref_t me = own_ref(actor);
    if ((err = account_of(NULL, &me, 0, &me_p, NULL)) != BOF_OK)
        return err;
    if ((err = account_of(NULL, &req->person, 0, &target_p, NULL)) != BOF_OK)
        return err;
    if (!me_p.id || !target_p.id || me_p.id == target_p.id)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!(b = bof_person_get(&ctx)) || !b->block)
        return BOF_ERR_UNKNOWN;
    return b->block(ctx, me_p.id, target_p.id, req->block);
}

bof_error_t
bof_generate_totp_secret(const bof_actor_t *actor, bof_totp_secret_t *out)
{
    bof_person_t p;
    userec_t u;
    int pid;
    bof_error_t err;

    if (!actor || !out)
        return BOF_ERR_INVALID_BODY_FIELD;
    bof_person_ref_t me = own_ref(actor);
    if ((err = account_of(NULL, &me, 0, &p, &pid)) != BOF_OK)
        return err;
    if (passwd_query(pid, &u) != 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if (u.u_2fa)
        return BOF_ERR_BBS_NOT_ALLOWED;
    memset(out, 0, sizeof(*out));
    generate_2fa_secret(out->bbs_secret);
    bof_bbs_enable_2fa_t req = { .person = me, .mode = 0,
                                 .totp_secret = out->bbs_secret };
    for (int i = 0; i < BOF_BBS_BACKUP_CODES; i++) {
        generate_backup_code(out->bbs_backup_codes[i]);
        req.bbs_backup_codes[i] = out->bbs_backup_codes[i];
    }
    snprintf(out->totp_secret_url, sizeof(out->totp_secret_url),
             "otpauth://totp/" BBSMNAME ":%s?secret=%s&issuer=" BBSMNAME,
             p.name, out->bbs_secret);
    // Kept, not on (mode 0): bof_update_totp() turns it on.
    if ((err = CALL(enable_2fa, &p, p.name, &req)) != BOF_OK)
        explicit_bzero(out, sizeof(*out));
    return err;
}

bof_error_t
bof_update_totp(const bof_actor_t *actor, const bof_update_totp_t *req)
{
    bof_person_t p;
    int pid;
    bof_error_t err;

    // A TOTP code: not a backup code, which this would use up.
    if (!actor || !req || !req->totp_token || strlen(req->totp_token) != 6)
        return BOF_ERR_INCORRECT_TOTP_TOKEN;
    bof_person_ref_t me = own_ref(actor);
    if ((err = account_of(NULL, &me, 0, &p, &pid)) != BOF_OK)
        return err;
    if ((err = CALL(verify_2fa, &p, p.name, req->totp_token)) != BOF_OK)
        return err == BOF_ERR_INCORRECT_TOTP_TOKEN ? err : BOF_ERR_BBS_NO_2FA;
    uint8_t mode = !req->enabled ? 0 : req->bbs_mode ? req->bbs_mode : U_2FA_ALWAYS;
    return CALL(set_2fa, &p, mode);
}
