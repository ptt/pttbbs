/*
 * community_fields.c - bof (Birds Of Feather): what the moderators of a board
 * write for it: the notes, the types of posts, and the lists of its members.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof_int.h"

// What the modlog calls them.
static const char * const labels[BOF_NUM_FIELDS] = {
    [BOF_FIELD_COMMUNITY_SIDEBAR] = bof_str_field_sidebar,
    [BOF_FIELD_COMMUNITY_SUBMIT_TEXT] = bof_str_field_submit_text,
    [BOF_FIELD_COMMUNITY_BBS_MODLOG_TEXT] = bof_str_field_bbs_modlog_text,
    [BOF_FIELD_COMMUNITY_ALLOWED_USERS] = bof_str_field_allowed_users,
    [BOF_FIELD_COMMUNITY_POLL_ALLOWED_USERS] = bof_str_field_poll_allowed_users,
    [BOF_FIELD_COMMUNITY_POST_TAGS] = bof_str_field_post_tags,
};

static bof_error_t
moderated(const bof_actor_t *actor, const char *community, bof_community_t *c)
{
    bof_error_t err;

    if (!community || !*community)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = bof_get_community(community, c)) != BOF_OK)
        return err;
    if (actor && actor->bbs_person) {
        if (bof_person_can(actor->bbs_person, BOF_CAN_SEE_COMMUNITY, c, NULL) ==
            BOF_ERR_COULDNT_FIND_COMMUNITY)
            return BOF_ERR_COULDNT_FIND_COMMUNITY;
        return bof_person_can(actor->bbs_person, BOF_CAN_MODERATE_COMMUNITY, c,
                              NULL);
    }
    return BOF_OK;
}

static void
note_edit(const bof_actor_t *actor, const bof_community_t *c,
          bof_field_t field, int removed)
{
    bof_modlog_t m;

    // The modlog tells of its own edits another way.
    if (field == BOF_FIELD_COMMUNITY_BBS_MODLOG_TEXT) {
        bof_modlog_note_edit(c->name, actor);
        return;
    }
    if (field == BOF_FIELD_COMMUNITY_ALLOWED_USERS)
        hbflreload(c->bbs_board_id);
    bof_modlog_init(&m, removed ? BOF_MODLOG_REMOVE_FILE :
                                  BOF_MODLOG_EDIT_FILE);
    bof_modlog_set_field(&m, bof_str_item, "%s", labels[field]);
    bof_modlog_write(c->name, actor, NULL, 0, &m);
}

static bof_error_t
save(const bof_actor_t *actor, const bof_community_t *c,
     bof_field_t field, const char *text)
{
    int changed;
    bof_error_t err = bof_set_field(field, c->name, 0, text, &changed);

    if (err != BOF_OK)
        return err;
    if (changed)
        note_edit(actor, c, field, !text || !*text);
    return BOF_OK;
}

bof_error_t
bof_bbs_set_community_field(const bof_actor_t *actor, const char *community,
                           const char *field, const char *text)
{
    int f = bof_find_field(BOF_SCOPE_COMMUNITY, field, BOF_FIELD_TEXT);
    bof_community_t c;
    bof_error_t err;
    char *stored = NULL;

    if (f < 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = moderated(actor, community, &c)) != BOF_OK)
        return err;
    if (text && *text) {
        size_t sz = strlen(text) + 1;
        if (!(stored = malloc(sz)))
            return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
        UTF8_TO_STORAGE(text, stored, sz);
    }
    err = save(actor, &c, (bof_field_t)f, stored);
    free(stored);
    return err;
}

int
bof_bbs_post_tag_name(const char *line, char *out, size_t sz)
{
    int w = 0;
    size_t len = 0;

    out[0] = '\0';
    line += strspn(line, " \t");
    if (*line == '#')
        return 0;
    while (*line && *line != '\r' && *line != '\n') {
        int n = utf8_bytes(line), cw = utf8_width(line);
        if (n <= 0)
            n = 1;
        if (cw <= 0)
            cw = 1;
        if (w + cw > 4 || len + (size_t)n >= sz)
            break;
        memcpy(out + len, line, (size_t)n);
        len += (size_t)n;
        w += cw;
        line += n;
    }
    while (len > 0 && (out[len - 1] == ' ' || out[len - 1] == '\t'))
        len--;
    out[len] = '\0';
    return len > 0;
}

int
bof_bbs_get_post_tags(const char *community, bof_bbs_post_tag_name_t *out)
{
    char stored[256], line[256 * 2];
    char *text;
    FILE *fp;
    int n = 0;
    bof_error_t err = bof_get_field(BOF_FIELD_COMMUNITY_POST_TAGS,
                                    community, 0, &text);

    if (err != BOF_OK)
        return err == BOF_ERR_BBS_STORAGE_NOT_SUPPORTED ? 0 : -1;
    if (!text)
        return 0;
    if (!*text || !(fp = fmemopen(text, strlen(text), "r"))) {
        n = *text ? -1 : 0;
        free(text);
        return n;
    }
    while (n < BOF_BBS_MAX_POST_TAGS && fgets(stored, sizeof(stored), fp)) {
        STORAGE_TO_UTF8(stored, line, sizeof(line));
        if (bof_bbs_post_tag_name(line, out[n], sizeof(out[n])))
            n++;
    }
    fclose(fp);
    free(text);
    return n;
}

bof_error_t
bof_bbs_set_post_tags(const bof_actor_t *actor, const char *community,
                       const bof_bbs_post_tag_t *types, int count)
{
    bof_community_t c;
    bof_error_t err;
    char list[BOF_BBS_MAX_POST_TAGS * 16] = "";
    int n = 0;

    if (count < 0 || count > BOF_BBS_MAX_POST_TAGS || (count && !types))
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = moderated(actor, community, &c)) != BOF_OK)
        return err;
    for (int i = 0; i < count; i++) {
        bof_bbs_post_tag_name_t name;
        char stored[16], *text = NULL;

        if (!bof_bbs_post_tag_name(types[i].name, name, sizeof(name)))
            continue;
        UTF8_TO_STORAGE(name, stored, sizeof(stored));
        strlcat(list, stored, sizeof(list));
        strlcat(list, "\n", sizeof(list));
        if (types[i].sample && *types[i].sample) {
            size_t sz = strlen(types[i].sample) + 1;
            if (!(text = malloc(sz)))
                return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
            UTF8_TO_STORAGE(types[i].sample, text, sz);
        }
        err = bof_set_field(BOF_FIELD_POST_TAG_TOPIC_TEMPLATE, c.name,
                            n++, text, NULL);
        free(text);
        if (err != BOF_OK)
            return err;
    }
    for (int i = n; i < BOF_BBS_MAX_POST_TAGS; i++)
        bof_set_field(BOF_FIELD_POST_TAG_TOPIC_TEMPLATE, c.name, i, NULL,
                      NULL);
    return save(actor, &c, BOF_FIELD_COMMUNITY_POST_TAGS, list);
}

bof_error_t
bof_bbs_set_community_users(const bof_actor_t *actor, const char *community,
                            const char *field,
                            const bof_bbs_community_user_t *users, int count)
{
    int f = bof_find_field(BOF_SCOPE_COMMUNITY, field, BOF_FIELD_USERS);
    bof_community_t c;
    bof_error_t err;
    char *text, *p;

    if (f < 0 || count < 0 || (count && !users))
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = moderated(actor, community, &c)) != BOF_OK)
        return err;
    if (!(text = p = malloc((size_t)count * BOF_TEXT_SIZE + 1)))
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    *p = '\0';
    for (int i = 0; i < count; i++) {
        char uid[BOF_PERSON_NAME_SIZE], note[64] = "", line[BOF_TEXT_SIZE - 1];
        uint32_t firstlogin = 0;

        if (!users[i].name || !*users[i].name)
            continue;
        // As userlist_parse() needs it: the account, not only its name,
        // which others may have later.
        if (searchuser(users[i].name, uid) <= 0 ||
            get_user_firstlogin(uid, &firstlogin) < 1 || !firstlogin) {
            free(text);
            return BOF_ERR_COULDNT_FIND_PERSON;
        }
        if (users[i].note)
            UTF8_TO_STORAGE(users[i].note, note, sizeof(note));
        note[strcspn(note, "\r\n")] = '\0';
        userlist_format(line, sizeof(line), uid, firstlogin, note);
        p += sprintf(p, "%s\n", line);
    }
    err = save(actor, &c, (bof_field_t)f, text);
    free(text);
    return err;
}
