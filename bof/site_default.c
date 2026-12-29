/*
 * site_default.c - bof (Birds Of Feather): what the BBS provides
 * (bof_site.ops, see bof_site.h), or what bof does where it provides nothing.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof_int.h"
#include "bof_storage.h"
#include "stash_svc.h"

static const struct {
    const char *name;
    bof_scope_t scope;
    bof_field_type_t type;
} fields[] = {
#define X(id, name, scope, type) \
    [BOF_FIELD_##scope##_##id] = { #name, BOF_SCOPE_##scope, BOF_FIELD_##type },
    BOF_FIELDS(X)
#undef X
};

static const bof_site_ops_t none, *test_ops;

void
bof_site_set(const bof_site_ops_t *ops)
{
    test_ops = ops;
}

static const bof_site_ops_t *
host(void)
{
    return test_ops ? test_ops : bof_site.ops ? bof_site.ops : &none;
}

/* ------------------------------------------------------------------------
 * The texts
 * ------------------------------------------------------------------------ */

typedef enum { GET, SET, UPDATED_AT } action_t;

// The root in stash.svc of what scope keeps. Boards may take the name or the
// slot of one that is gone, so it is by the ID of the community.
static bof_error_t
stash_root(bof_scope_t scope, const char *community, char *root, size_t sz)
{
    bof_community_id_t id;
    bof_error_t err;

    if (scope == BOF_SCOPE_SITE) {
        strlcpy(root, "site", sz);
        return BOF_OK;
    }
    if ((err = bof_bbs_community_id(community, &id)) == BOF_OK)
        snprintf(root, sz, "community:%d", (int)id);
    return err;
}

// Texts are UTF-8 there, as in all services: these give a copy to free().
static char *
stored_of(const uint8_t *text, size_t len)
{
    char *s = malloc(len + 1);

    if (s)
        SERVICE_TO_STORAGE_N((const char *)text, len, s, len + 1);
    return s;
}

static char *
service_of(const char *text)
{
    size_t len = strlen(text), sz = len * 4 + 1;
    char *s = malloc(sz);

    if (s)
        STORAGE_TO_SERVICE_N(text, len, s, sz);
    return s;
}

// A field that the BBS does not keep is in stash.svc, its scope and name being
// the root and the name there. As the calls of the table.
static bof_error_t
default_field(action_t action, const bof_field_key_t *key, char **text,
              const char *new_text, int *changed, int64_t *updated_at)
{
    char root[32], name[64];
    uint8_t *value = NULL;
    bof_error_t err;
    char *utf8;
    int r;

    err = stash_root(fields[key->field].scope, key->community, root,
                     sizeof(root));
    if (err != BOF_OK)
        return err;
    if (fields[key->field].scope == BOF_SCOPE_POST_TAG)
        snprintf(name, sizeof(name), "%s.%d", fields[key->field].name,
                 key->index);
    else
        strlcpy(name, fields[key->field].name, sizeof(name));

    if (action == SET) {
        if (!new_text || !*new_text) {
            r = stashsvc_delete(root, name);
            *changed = r > 0;
        } else {
            utf8 = service_of(new_text);
            r = utf8 ? stashsvc_put(root, name, utf8, strlen(utf8), 0) : -1;
            free(utf8);
            *changed = r == 0;
        }
        return r < 0 ? BOF_ERR_COULDNT_UPDATE_COMMUNITY : BOF_OK;
    }
    size_t len = 0;
    int64_t at = 0;
    if ((r = stashsvc_get(root, name, &value, &len, &at, NULL)) > 0) {
        if (action == UPDATED_AT)
            *updated_at = at;
        else if (!(*text = stored_of(value, len)))
            r = -1;
    }
    free(value);
    return r < 0 ? BOF_ERR_UNKNOWN : BOF_OK;
}

// The table, if it has the fields; all three calls, or none.
static const bof_site_ops_t *
field_host(void)
{
    const bof_site_ops_t *h = host();

    return h->get_field && h->set_field && h->field_updated_at ? h : NULL;
}

static bof_error_t
field_result(int r, action_t action)
{
    if (r < 0)
        return action == SET ? BOF_ERR_COULDNT_UPDATE_COMMUNITY :
                               BOF_ERR_UNKNOWN;
    return BOF_OK;
}

bof_error_t
bof_get_field(bof_field_t field, const char *community, int index, char **text)
{
    const bof_field_key_t key = { field, community, index };
    const bof_site_ops_t *h = field_host();
    int r;

    *text = NULL;
    r = h ? h->get_field(&key, text) : BOF_SITE_NOT_KEPT;
    return r == BOF_SITE_NOT_KEPT ?
        default_field(GET, &key, text, NULL, NULL, NULL) : field_result(r, GET);
}

bof_error_t
bof_set_field(bof_field_t field, const char *community, int index,
              const char *text, int *changed)
{
    const bof_field_key_t key = { field, community, index };
    const bof_site_ops_t *h = field_host();
    int r = h ? h->set_field(&key, text) : BOF_SITE_NOT_KEPT, local;

    if (!changed)
        changed = &local;
    *changed = r > 0;
    return r == BOF_SITE_NOT_KEPT ?
        default_field(SET, &key, NULL, text, changed, NULL) :
        field_result(r, SET);
}

bof_error_t
bof_field_updated_at(bof_field_t field, const char *community, int index,
                     int64_t *updated_at)
{
    const bof_field_key_t key = { field, community, index };
    const bof_site_ops_t *h = field_host();
    int r;

    *updated_at = 0;
    r = h ? h->field_updated_at(&key, updated_at) : BOF_SITE_NOT_KEPT;
    return r == BOF_SITE_NOT_KEPT ?
        default_field(UPDATED_AT, &key, NULL, NULL, NULL, updated_at) :
        field_result(r, UPDATED_AT);
}

const char *
bof_field_name(bof_field_t field)
{
    return fields[field].name;
}

int
bof_find_field(bof_scope_t scope, const char *name, bof_field_type_t type)
{
    for (size_t i = 0; name && i < ARRAY_SIZE(fields); i++)
        if (fields[i].scope == scope && fields[i].type == type &&
            strcmp(fields[i].name, name) == 0)
            return (int)i;
    return -1;
}

/* ------------------------------------------------------------------------
 * The rest
 * ------------------------------------------------------------------------ */

int
bof_site_append_log(bof_log_t log, const char *community, const char *text,
                    const char *audit_text)
{
    const bof_site_ops_t *h = host();

    return h->append_log ? h->append_log(log, community, text, audit_text) : 0;
}

int
bof_site_has_role(const char *community, bof_role_t role)
{
    const bof_site_ops_t *h = host();

    return h->has_role ? h->has_role(community, role) : 0;
}

const char *
bof_site_community_of_role(bof_role_t role)
{
    const bof_site_ops_t *h = host();

    return h->community_of_role ? h->community_of_role(role) : NULL;
}

int
bof_site_is_system_username(const char *username)
{
    const bof_site_ops_t *h = host();

    return h->is_system_username ? h->is_system_username(username) : 0;
}

int64_t
bof_site_ban_expires(const char *username, const char *community)
{
    const bof_site_ops_t *h = host();

    int64_t expires = 0;
    bof_error_t err;

    if (h->ban_expires)
        return h->ban_expires(username, community);
    err = bof_get_ban_expires(community, username, &expires);
    return err == BOF_OK ? expires :
        err == BOF_ERR_BBS_STORAGE_NOT_SUPPORTED ? 0 : -1;
}

void
bof_site_create_person_files(const char *username)
{
    const bof_site_ops_t *h = host();

    if (h->create_person_files)
        h->create_person_files(username);
}

int
bof_site_purge_person_files(const char *username, char *archive, size_t sz)
{
    const bof_site_ops_t *h = host();

    archive[0] = '\0';
    return h->purge_person_files ?
        h->purge_person_files(username, archive, sz) : 0;
}

void
bof_site_purged_person_files(const char *username, char *archive, size_t sz)
{
    const bof_site_ops_t *h = host();

    archive[0] = '\0';
    if (h->purged_person_files)
        h->purged_person_files(username, archive, sz);
}

void
bof_site_archived_mail_folder(const char *archive, char *path, size_t sz)
{
    const bof_site_ops_t *h = host();

    path[0] = '\0';
    if (h->archived_mail_folder)
        h->archived_mail_folder(archive, path, sz);
}

int
bof_site_restored_mail_folder(const char *username, char *path, size_t sz)
{
    const bof_site_ops_t *h = host();

    path[0] = '\0';
    return h->restored_mail_folder ?
        h->restored_mail_folder(username, path, sz) : 0;
}

/* ------------------------------------------------------------------------
 * The rules
 * ------------------------------------------------------------------------ */

bof_error_t
bof_can(const bof_actor_t *actor, bof_ability_t ability,
        const bof_target_t *target, bof_denial_t *why)
{
    static const bof_actor_t guest;
    static const bof_target_t nothing;
    const bof_site_ops_t *h = host();
    bof_denial_t reason = BOF_DENIED_NONE;
    bof_error_t err;

    if (!actor)
        actor = &guest;
    if (!target)
        target = &nothing;
    err = (h->can ? h->can : bof_default_can)(actor, ability, target, &reason);
    if (why)
        *why = reason;
    return err >= BOF_OK && err < BOF_ERR_MAX ? err : BOF_ERR_UNKNOWN;
}

int
bof_site_is_admin(const bof_bbs_account_t *account)
{
    const bof_site_ops_t *h = host();

    return h->is_admin ? h->is_admin(account) : 0;
}

int
bof_site_person_action(bof_person_action_t action, const bof_community_t *c,
                       uint32_t *set, uint32_t *clear)
{
    const bof_site_ops_t *h = host();

    *set = *clear = 0;
    return action == BOF_PERSON_NO_ACTION ||
        (h->person_action && h->person_action(action, c, set, clear));
}

bof_error_t
bof_site_set_perms(const bof_actor_t *actor, const bof_bbs_set_perms_t *req,
                   uint32_t *after)
{
    const bof_site_ops_t *h = host();

    return h->set_perms ? h->set_perms(actor, req, after) :
        BOF_ERR_BBS_STORAGE_NOT_SUPPORTED;
}

int
bof_bbs_is_open(const bof_community_t *c)
{
    const bof_site_ops_t *h = host();

    return h->is_open ? h->is_open(c) : !c->hidden;
}

const char *
bof_bbs_mod_role(const bof_person_t *p, const bof_community_t *c)
{
    const bof_site_ops_t *h = host();

    if (h->mod_role)
        return h->mod_role(p, c);
    return bof_default_is_moderator(p, c) ? bof_str_role_moderator :
        p->admin ? bof_str_role_sysop : bof_str_role_staff;
}

int
bof_site_post_earnings(const bof_community_t *c, const bof_post_t *post)
{
    const bof_site_ops_t *h = host();

    return h->post_earnings ? h->post_earnings(c, post) : 0;
}

const bof_bbs_setting_t *
bof_site_bbs_settings(size_t *count)
{
    const bof_site_ops_t *h = host();

    if (h->bbs_settings)
        return h->bbs_settings(count);
    *count = 0;
    return NULL;
}
