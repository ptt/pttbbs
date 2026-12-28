/*
 * accounts.c - bof (Birds Of Feather): changes of the accounts.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The calls name the account by a person ref, check the actor (as Lemmy
 * does for each call), then go to the backend of the accounts
 * (bof_person_ops_t in bof_storage.h), as mails go to theirs: person.svc
 * (bof/backend/person.c).
 *
 * An actor without bbs_person is the caller that has checked (mbbsd, util).
 * With one, bof_can() says: who may administer persons may change any
 * account, but it takes more to make an admin; a person may change its own
 * settings, password, 2FA and contact details, nothing else.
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

// The live account ref names, into *p and *id (its person ID), if the
// actor has ability on it.
static bof_error_t
account_of(const bof_actor_t *actor, const bof_person_ref_t *ref,
           bof_ability_t ability, bof_person_t *p, int *id)
{
    const bof_target_t target = { .person = p };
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
    return actor && actor->bbs_person ?
        bof_can(actor, ability, &target, NULL) : BOF_OK;
}

#define ACCOUNT(ref, ability) \
    bof_person_t p_; int pid; bof_error_t err_; \
    if ((err_ = account_of(actor, (ref), (ability), &p_, &pid)) != BOF_OK) \
        return err_

bof_error_t
bof_bbs_change_perms(const bof_actor_t *actor, const bof_person_ref_t *person,
                     bof_ability_t ability, uint32_t set, uint32_t clear,
                     const char *reason, uint32_t *after)
{
    ACCOUNT(person, ability);
    return CALL(set_perms, &p_, set, clear, reason, after);
}

static bof_ability_t
ability_for(bof_person_action_t action)
{
    return action == BOF_PERSON_ADD_ADMIN || action == BOF_PERSON_REMOVE_ADMIN ?
        BOF_CAN_ADD_ADMIN : BOF_CAN_ADMINISTER_PERSON;
}

bof_error_t
bof_bbs_change_person(const bof_actor_t *actor,
                      const bof_bbs_change_person_t *req, uint32_t *after)
{
    uint32_t set, clear;

    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!bof_site_person_action(req->action, req->community, &set, &clear))
        return BOF_ERR_BBS_STORAGE_NOT_SUPPORTED;
    return bof_bbs_change_perms(actor, &req->person, ability_for(req->action),
                                set, clear, req->reason, after);
}

bof_error_t
bof_bbs_set_roles(const bof_actor_t *actor, const bof_bbs_set_perms_t *req,
                  uint32_t *after)
{
    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(&req->person, BOF_CAN_ADMINISTER_PERSON);
    return CALL(set_roles, &p_, req->set, req->clear, after);
}

bof_error_t
bof_bbs_set_2fa(const bof_actor_t *actor, const bof_person_ref_t *person,
                uint8_t mode)
{
    ACCOUNT(person, BOF_CAN_EDIT_PERSON);
    return CALL(set_2fa, &p_, mode);
}

bof_error_t
bof_bbs_enable_2fa(const bof_actor_t *actor, const bof_bbs_enable_2fa_t *req)
{
    if (!req || !req->totp_secret || !*req->totp_secret || !req->mode)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(&req->person, BOF_CAN_EDIT_PERSON);
    return CALL(enable_2fa, &p_, p_.name, req);
}

bof_error_t
bof_bbs_verify_2fa(const bof_actor_t *actor, const bof_person_ref_t *person,
                   const char *code)
{
    if (!code || !*code)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(person, BOF_CAN_EDIT_PERSON);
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
    int self = !(req->set & ~own) && req->action == BOF_PERSON_NO_ACTION;
    uint32_t set, clear;
    if (!bof_site_person_action(req->action, NULL, &set, &clear))
        return BOF_ERR_BBS_STORAGE_NOT_SUPPORTED;
    ACCOUNT(&req->person, self ? BOF_CAN_EDIT_PERSON : ability_for(req->action));
    return CALL(set_registration, &p_, req, set, clear, level_after);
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
    ACCOUNT(&req->person,
            self ? BOF_CAN_EDIT_PERSON : BOF_CAN_ADMINISTER_PERSON);
    return CALL(save_settings, &p_, req);
}

bof_error_t
bof_bbs_adjust(const bof_actor_t *actor, const bof_bbs_adjust_t *req,
               bof_bbs_counters_t *out)
{
    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(&req->person, BOF_CAN_ADMINISTER_PERSON);
    return CALL(adjust, &p_, req, out);
}

bof_error_t
bof_bbs_get_counters(const bof_person_ref_t *person, bof_bbs_counters_t *out)
{
    const bof_actor_t *actor = NULL;
    if (!out)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(person, BOF_CAN_ADMINISTER_PERSON);
    return CALL(get_counters, &p_, out);
}

bof_error_t
bof_bbs_set_password(const bof_actor_t *actor,
                     const bof_bbs_set_password_t *req)
{
    if (!req || !req->bbs_fhash || !req->bbs_bhash)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(&req->person, BOF_CAN_EDIT_PERSON);
    return CALL(set_password, &p_, p_.name, req->bbs_fhash, req->bbs_bhash);
}

bof_error_t
bof_bbs_restore_account(const bof_actor_t *actor, const bof_person_ref_t *person,
                        const bof_bbs_account_t *backup)
{
    if (!backup)
        return BOF_ERR_INVALID_BODY_FIELD;
    ACCOUNT(person, BOF_CAN_ADMINISTER_PERSON);
    if (strcasecmp(backup->name, p_.name) != 0)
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
    ACCOUNT(&req->from, BOF_CAN_EDIT_PERSON);
    if (!(to = malloc(sizeof(*to) * req->count)))
        return BOF_ERR_UNKNOWN;
    for (int i = 0; i < req->count; i++) {
        if ((e = account_of(NULL, &req->to[i], BOF_CAN_NOTHING, &to[i], &tpid)) != BOF_OK ||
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
    ACCOUNT(person, BOF_CAN_ADMINISTER_PERSON);
    return CALL(rename_account, &p_, p_.name, new_name, bbs_flags);
}

bof_error_t
bof_bbs_register(const bof_actor_t *actor GCC_UNUSED,
                 const bof_bbs_account_t *a, const char *ip, int *person_id)
{
    int id = 0;
    bof_error_t err;
    if (!a || !is_validuserid(a->name))
        return BOF_ERR_INVALID_BODY_FIELD;
    err = CALL(register_account, a, ip, &id);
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
    bof_bbs_account_t u;
    char fhash[BOF_SITE_FHASH_SIZE], bhash[BOF_SITE_BHASH_SIZE];
    bof_person_t p;
    int pid;
    bof_error_t err;

    if (!actor || !req || !req->new_password || !req->new_password_verify ||
        !req->old_password)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (strcmp(req->new_password, req->new_password_verify) != 0)
        return BOF_ERR_PASSWORDS_DONT_MATCH;
    bof_person_ref_t me = own_ref(actor);
    if ((err = account_of(NULL, &me, BOF_CAN_NOTHING, &p, &pid)) != BOF_OK)
        return err;
    if (bof_site_get_account(pid, &u) != 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    // bof_site_check_password() wipes what it is given.
    char old[128], pw[128];
    if (strlen(req->old_password) >= sizeof(old) ||
        strlen(req->new_password) >= sizeof(pw))
        return BOF_ERR_INVALID_BODY_FIELD;
    strlcpy(old, req->old_password, sizeof(old));
    strlcpy(pw, req->new_password, sizeof(pw));
    int ok = bof_site_check_password(u.bbs_fhash, u.bbs_bhash, old);
    if (ok)
        bof_site_hash_password(pw, fhash, bhash);
    explicit_bzero(old, sizeof(old));
    explicit_bzero(pw, sizeof(pw));
    if (!ok)
        return BOF_ERR_INCORRECT_LOGIN;
    bof_bbs_set_password_t sp = { .person = me, .bbs_fhash = fhash,
                                  .bbs_bhash = bhash };
    err = bof_bbs_set_password(actor, &sp);
    explicit_bzero(&u, sizeof(u));
    explicit_bzero(fhash, sizeof(fhash));
    explicit_bzero(bhash, sizeof(bhash));
    return err;
}

bof_error_t
bof_add_admin(const bof_actor_t *actor, const bof_add_admin_t *req)
{
    bof_error_t err;

    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    // Before telling whether there is such a person.
    if (actor && actor->bbs_person &&
        (err = bof_can(actor, BOF_CAN_ADD_ADMIN, NULL, NULL)) != BOF_OK)
        return err;
    bof_bbs_change_person_t change = {
        .person = req->person, .reason = "AddAdmin",
        .action = req->added ? BOF_PERSON_ADD_ADMIN : BOF_PERSON_REMOVE_ADMIN,
    };
    return bof_bbs_change_person(actor, &change, NULL);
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
    if ((err = account_of(NULL, &me, BOF_CAN_NOTHING, &p, NULL)) != BOF_OK)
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
    if ((err = account_of(NULL, &me, BOF_CAN_NOTHING, &me_p, NULL)) != BOF_OK)
        return err;
    if ((err = account_of(NULL, &req->person, BOF_CAN_NOTHING, &target_p, NULL)) != BOF_OK)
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
    bof_bbs_account_t u;
    int pid;
    bof_error_t err;

    if (!actor || !out)
        return BOF_ERR_INVALID_BODY_FIELD;
    bof_person_ref_t me = own_ref(actor);
    if ((err = account_of(NULL, &me, BOF_CAN_NOTHING, &p, &pid)) != BOF_OK)
        return err;
    if (bof_site_get_account(pid, &u) != 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if (u.bbs_2fa)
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
    if ((err = account_of(NULL, &me, BOF_CAN_NOTHING, &p, &pid)) != BOF_OK)
        return err;
    if ((err = CALL(verify_2fa, &p, p.name, req->totp_token)) != BOF_OK)
        return err == BOF_ERR_INCORRECT_TOTP_TOKEN ? err : BOF_ERR_BBS_NO_2FA;
    uint8_t mode = !req->enabled ? 0 : req->bbs_mode ? req->bbs_mode : U_2FA_ALWAYS;
    return CALL(set_2fa, &p, mode);
}
