/*
 * settings.c - bof (Birds Of Feather): the settings of a board, with their
 * per-field permission checks and modlog names.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof_int.h"

const bof_bbs_setting_t *
bof_bbs_get_setting(uint32_t attr)
{
    size_t n = 0;
    const bof_bbs_setting_t *settings = bof_site_bbs_settings(&n);

    if (!attr)
        return NULL;
    for (size_t i = 0; i < n; i++)
        if (settings[i].bbs_attr == attr)
            return &settings[i];
    return NULL;
}

const bof_bbs_setting_t *
bof_bbs_get_setting_by_key(const char *key)
{
    size_t n = 0;
    const bof_bbs_setting_t *settings = bof_site_bbs_settings(&n);

    if (!key || !*key)
        return NULL;
    for (size_t i = 0; i < n; i++)
        if (settings[i].key && strcmp(settings[i].key, key) == 0)
            return &settings[i];
    return NULL;
}

int
bof_bbs_may_set_downvote(uint32_t attr)
{
    return IS_ENABLED(CONFIG_RATING) ? !!(attr & BRD_SCORE) :
                                       !(attr & BRD_NO_COMMENTS);
}

char *
bof_bbs_petition_limits(const bof_community_t *c, char *buf, size_t sz)
{
    int logins = c->bbs_petition_limit_logins * 10;
    int bad = 255 - c->bbs_petition_limit_badpost;     // 255: no limit

    if (logins && bad < 255)
        snprintf(buf, sz, "%s %d %s / %s %d %s", bof_str_limit_logins, logins,
                 bof_str_limit_at_least, bof_str_limit_badpost, bad,
                 bof_str_limit_at_most);
    else if (logins)
        snprintf(buf, sz, "%s %d %s", bof_str_limit_logins, logins,
                 bof_str_limit_at_least);
    else if (bad < 255)
        snprintf(buf, sz, "%s %d %s", bof_str_limit_badpost, bad,
                 bof_str_limit_at_most);
    else
        strlcpy(buf, bof_str_no_limit, sz);
    return buf;
}

static void
note_change(const char *board, const bof_actor_t *actor, const char *reason,
            int reason_audit_only, const char *label, const char *from,
            const char *to)
{
    bof_modlog_t m;

    bof_modlog_set_change(bof_modlog_init(&m, BOF_MODLOG_EDIT_SETTINGS),
                          label, from, to);
    bof_modlog_write(board, actor, reason, reason_audit_only, &m);
}

static void
format_fast_pause(const bof_community_t *c, uint32_t fast_attr, char *buf,
                  size_t sz)
{
    if ((c->bbs_attr & fast_attr) && c->bbs_comment_pause > 0)
        snprintf(buf, sz, "%ds", c->bbs_comment_pause);
    else
        strlcpy(buf, bof_str_no_limit, sz);
}

static void
format_post_logins(int v, char *buf, size_t sz)
{
    if (v > 0)
        snprintf(buf, sz, "%d", v * 10);
    else
        strlcpy(buf, bof_str_no_limit, sz);
}

static void
format_post_badpost(int v, char *buf, size_t sz)
{
    if (v > 0)
        snprintf(buf, sz, "%d", 255 - v);
    else
        strlcpy(buf, bof_str_no_limit, sz);
}

// Checks every requested setting against its required ability.
static bof_error_t
check_settings_perm(const bof_person_t *p, const bof_community_t *old,
                    const bof_bbs_edit_settings_t *req,
                    const bof_bbs_setting_t *settings, size_t n, uint32_t asked)
{
    bof_error_t err;
    int checked = 0;

    if (req->title || req->petition_limit_logins ||
        req->petition_limit_badpost || req->fast_comment_pause) {
        checked = 1;
        if ((err = bof_person_can(p, BOF_CAN_MODERATE_COMMUNITY, old, NULL)) !=
            BOF_OK)
            return err;
    }
    if (req->post_limit_logins || req->post_limit_badpost) {
        checked = 1;
        if ((err = bof_person_can(p, BOF_CAN_MANAGE_COMMUNITY_SETTINGS, old,
                                  NULL)) != BOF_OK)
            return err;
    }
    for (size_t i = 0; i < n; i++) {
        const bof_bbs_setting_t *s = &settings[i];
        if (!s->bbs_attr || !(asked & s->bbs_attr))
            continue;
        checked = 1;
        bof_ability_t ab = s->ability ? (bof_ability_t)s->ability :
            BOF_CAN_MODERATE_COMMUNITY;
        err = bof_person_can(p, ab, old, NULL);
        if (err != BOF_OK && (s->flags & BOF_SETTING_ALSO_MODERATE))
            err = bof_person_can(p, BOF_CAN_MODERATE_COMMUNITY, old, NULL);
        if (err != BOF_OK)
            return err;
    }
    if (!checked)
        return bof_person_can(p, BOF_CAN_MODERATE_COMMUNITY, old, NULL);
    return BOF_OK;
}

bof_error_t
bof_bbs_edit_settings(const bof_actor_t *actor,
                      const bof_bbs_edit_settings_t *req)
{
    bof_community_t old, c;
    bof_edit_community_t ed = { .community = &c };
    char title[BOF_LINE_SIZE], stored[BOF_LINE_SIZE];
    uint32_t known = 0, fast_attr = 0, asked, changed;
    size_t n = 0;
    const bof_bbs_setting_t *settings = bof_site_bbs_settings(&n);
    bof_error_t err;

    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = bof_bbs_get_community_at(req->bbs_board_id, &old)) != BOF_OK)
        return err;
    asked = req->bbs_attr_on | req->bbs_attr_off;
    for (size_t i = 0; i < n; i++) {
        if (!settings[i].bbs_attr)
            continue;
        if (settings[i].flags & BOF_SETTING_FAST_COMMENT)
            fast_attr = settings[i].bbs_attr;
        else if (settings[i].label)
            known |= settings[i].bbs_attr;
    }
    if (actor && actor->bbs_person &&
        (err = check_settings_perm(actor->bbs_person, &old, req, settings, n,
                                   asked)) != BOF_OK)
        return err;
    if ((asked & ~known) || (req->bbs_attr_on & req->bbs_attr_off))
        return BOF_ERR_INVALID_BODY_FIELD;

    c = old;
    c.bbs_attr = (c.bbs_attr | req->bbs_attr_on) & ~req->bbs_attr_off;
    if (req->fast_comment_pause) {
        int v = *req->fast_comment_pause;
        if (v == 0) {
            c.bbs_attr &= ~fast_attr;
            c.bbs_comment_pause = 0;
        } else if (v >= 5 && v <= 240) {
            c.bbs_attr |= fast_attr;
            c.bbs_attr &= ~BRD_NO_COMMENTS;
            c.bbs_comment_pause = v;
        } else {
            return BOF_ERR_INVALID_BODY_FIELD;
        }
    }
    changed = c.bbs_attr ^ old.bbs_attr;
    for (size_t i = 0; i < n; i++) {
        if ((changed & settings[i].bbs_attr) &&
            (settings[i].flags & BOF_SETTING_NEEDS_REASON) &&
            (!req->cooldown_reason || !*req->cooldown_reason))
            return BOF_ERR_INVALID_BODY_FIELD;
    }
    if (((changed & BRD_NO_DOWNVOTE) || (req->bbs_attr_off & BRD_NO_DOWNVOTE)) &&
        !bof_bbs_may_set_downvote(c.bbs_attr))
        return BOF_ERR_BBS_NOT_ALLOWED;
    // A hidden board hides its posts as well.
    if (changed & BRD_HIDE)
        c.bbs_attr = (c.bbs_attr & BRD_HIDE) ? c.bbs_attr | BRD_POSTMASK :
                                               c.bbs_attr & ~BRD_POSTMASK;

    if (req->post_limit_logins) {
        int v = *req->post_limit_logins;
        if (v < 0 || v > 2550)
            return BOF_ERR_INVALID_BODY_FIELD;
        c.bbs_post_limit_logins = v / 10;
    }
    if (req->post_limit_badpost) {
        int v = *req->post_limit_badpost;
        if (v < 0 || v > 255)
            return BOF_ERR_INVALID_BODY_FIELD;
        c.bbs_post_limit_badpost = 255 - v;
    }
    if (req->petition_limit_logins) {
        int v = *req->petition_limit_logins;
        if (v < 0 || v > 2550)
            return BOF_ERR_INVALID_BODY_FIELD;
        c.bbs_petition_limit_logins = v / 10;
    }
    if (req->petition_limit_badpost) {
        int v = *req->petition_limit_badpost;
        if (v < 0 || v > 255)
            return BOF_ERR_INVALID_BODY_FIELD;
        c.bbs_petition_limit_badpost = 255 - v;
    }

    if (req->title) {
        strlcpy(title, req->title, sizeof(title));
        strip_control_sequence(title, title);
        for (char *p = title; *p; p++)
            if (*p == '\n' || *p == '\r' || *p == '\t')
                *p = ' ';
        UTF8_TO_STORAGE(title, stored, sizeof(stored));
        if (!*stored || strlen(stored) >
            (size_t)bof_site_limits.bbs_community_title_max_length)
            return BOF_ERR_INVALID_BODY_FIELD;
        strlcpy(c.title, title, sizeof(c.title));
        utf8_safe_trim(c.title);
    }

    ed.bbs_attr_mask = c.bbs_attr ^ old.bbs_attr;
    if (ed.bbs_attr_mask)
        ed.set |= BOF_COMMUNITY_ATTR;
    if (strcmp(c.title, old.title) != 0)
        ed.set |= BOF_COMMUNITY_TITLE;
    if (c.bbs_comment_pause != old.bbs_comment_pause)
        ed.set |= BOF_COMMUNITY_COMMENT_PAUSE;
    if (c.bbs_post_limit_logins != old.bbs_post_limit_logins ||
        c.bbs_post_limit_badpost != old.bbs_post_limit_badpost)
        ed.set |= BOF_COMMUNITY_POST_LIMITS;
    if (c.bbs_petition_limit_logins != old.bbs_petition_limit_logins ||
        c.bbs_petition_limit_badpost != old.bbs_petition_limit_badpost)
        ed.set |= BOF_COMMUNITY_PETITION_LIMITS;
    if (!ed.set)
        return BOF_OK;
    ed.bbs_board_id = req->bbs_board_id;
    if ((err = bof_edit_community(actor, &ed)) != BOF_OK)
        return err;
    if (changed & BRD_HIDE) {
        hbflreload(req->bbs_board_id);
        board_touch_perm(req->bbs_board_id, time(NULL));
    }

    if (ed.set & BOF_COMMUNITY_TITLE)
        note_change(c.name, actor, NULL, 0, bof_str_set_title, old.title,
                    c.title);
    for (size_t i = 0; i < n; i++) {
        const bof_bbs_setting_t *s = &settings[i];
        if (!s->bbs_attr || (s->flags & BOF_SETTING_FAST_COMMENT) ||
            !(changed & s->bbs_attr))
            continue;
        int needs_reason = (s->flags & BOF_SETTING_NEEDS_REASON) != 0;
        note_change(c.name, actor, needs_reason ? req->cooldown_reason : NULL,
                    needs_reason, s->label,
                    (old.bbs_attr & s->bbs_attr) ? s->on : s->off,
                    (c.bbs_attr & s->bbs_attr) ? s->on : s->off);
    }
    if ((changed & fast_attr) ||
        (ed.set & BOF_COMMUNITY_COMMENT_PAUSE)) {
        char a[64], b[64];
        format_fast_pause(&old, fast_attr, a, sizeof(a));
        format_fast_pause(&c, fast_attr, b, sizeof(b));
        note_change(c.name, actor, NULL, 0, bof_str_set_fast_comment, a, b);
    }
    if (c.bbs_post_limit_logins != old.bbs_post_limit_logins) {
        char a[64], b[64];
        format_post_logins(old.bbs_post_limit_logins, a, sizeof(a));
        format_post_logins(c.bbs_post_limit_logins, b, sizeof(b));
        note_change(c.name, actor, NULL, 0, bof_str_set_post_limit_logins, a,
                    b);
    }
    if (c.bbs_post_limit_badpost != old.bbs_post_limit_badpost) {
        char a[64], b[64];
        format_post_badpost(old.bbs_post_limit_badpost, a, sizeof(a));
        format_post_badpost(c.bbs_post_limit_badpost, b, sizeof(b));
        note_change(c.name, actor, NULL, 0, bof_str_set_post_limit_badpost, a,
                    b);
    }
    if (ed.set & BOF_COMMUNITY_PETITION_LIMITS) {
        char a[80], b[80];
        note_change(c.name, actor, NULL, 0, bof_str_set_petition_limits,
                    bof_bbs_petition_limits(&old, a, sizeof(a)),
                    bof_bbs_petition_limits(&c, b, sizeof(b)));
    }
    return BOF_OK;
}
