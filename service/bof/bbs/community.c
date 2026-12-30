/*
 * community.c - boards, and what their moderators change. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

// Posts to BN_POLICELOG after cooldown changes, sharing format with mbbsd.
static void
post_policelog_cooldown(const char *user, const char *from, const char *board,
                        const char *reason, int on)
{
    shim_ctx_t logx;
    char title[128], body[512], file[64];

    if (shim_enter_any(&logx, user, from, BN_POLICELOG) != BOF_OK)
        return;
    bbs_format_policelog_utf8(title, sizeof(title), body, sizeof(body),
                              user, from, board, NULL, "冷靜", reason, on);
    shim_system_post(&logx, site_str_owner_system, 0, title, body, file, sizeof(file));
}

int
shim_edit_community(const char *user, const char *from, const char *board,
                    const char *title, const char *cooldown_reason,
                    const shim_settings_t *s)
{
    const struct {
        int v;                  /* -1: as it is */
        uint32_t on, off;       /* what sets, or clears, the attribute */
    } flags[] = {
        { s->hidden, BRD_HIDE, 0 },
        { s->bmcount, BRD_BMCOUNT, 0 },
        { s->nsfw, BRD_OVER18, 0 },
        { s->comments, 0, BRD_NO_COMMENTS },
        { s->comment_edit, 0, BRD_COMMENT_READONLY },
        { s->rating, BRD_SCORE, 0 },
        { s->downvote, 0, BRD_NO_DOWNVOTE },
        { s->restricted_post, BRD_RESTRICTEDPOST, 0 },
        { s->no_reply, BRD_NOREPLY, 0 },
        { s->no_self_del, BRD_NOSELFDELPOST, 0 },
        { s->cooldown, BRD_COOLDOWN, 0 },
        { s->comment_show_ip, BRD_COMMENT_SHOWIP, 0 },
        { s->aligned_comment, BRD_ALIGNEDCMT, 0 },
        { s->cplog, BRD_CPLOG, 0 },
        { s->bm_mask_content, BRD_BM_MASK_CONTENT, 0 },
    };
    shim_ctx_t x;
    bof_community_t c;
    int err;

    if ((err = shim_enter_any(&x, user, from, board)) != BOF_OK)
        return err;
    if (shim_can(&x, BOF_CAN_SEE_COMMUNITY) == BOF_ERR_COULDNT_FIND_COMMUNITY)
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    if (s->nsfw == 1 && !x.board.nsfw && !x.person.show_nsfw)
        return BOF_ERR_BBS_NOT_ALLOWED;
    int was_cooldown = (x.board.bbs_attr & BRD_COOLDOWN) != 0;
    bof_bbs_edit_settings_t set = {
        .bbs_board_id = x.board.bbs_board_id, .title = title,
        .fast_comment_pause =
            s->fast_comment_pause >= 0 ? &s->fast_comment_pause : NULL,
        .petition_limit_logins =
            s->petition_limit_logins >= 0 ? &s->petition_limit_logins : NULL,
        .petition_limit_badpost =
            s->petition_limit_badpost >= 0 ? &s->petition_limit_badpost : NULL,
        .cooldown_reason = cooldown_reason,
    };
    for (size_t i = 0; i < sizeof(flags) / sizeof(flags[0]); i++) {
        if (flags[i].v < 0)
            continue;
        set.bbs_attr_on |= flags[i].v ? flags[i].on : flags[i].off;
        set.bbs_attr_off |= flags[i].v ? flags[i].off : flags[i].on;
    }
    if ((err = bof_bbs_edit_settings(&x.actor, &set)) != BOF_OK)
        return err;
    if (s->cooldown >= 0 && (s->cooldown != 0) != was_cooldown)
        post_policelog_cooldown(user, from, x.board.name, cooldown_reason,
                                s->cooldown != 0);

    // This goes with the notes, and is not a setting of BoF.
    if (s->bnote < 0 ||
        bof_bbs_get_community_at(x.board.bbs_board_id, &c) != BOF_OK ||
        !c.bbs_show_notes == !s->bnote)
        return BOF_OK;
    if ((err = shim_can(&x, BOF_CAN_MODERATE_COMMUNITY)) != BOF_OK)
        return err;
    c.bbs_show_notes = s->bnote;
    bof_edit_community_t ed = { .bbs_board_id = x.board.bbs_board_id,
                                .community = &c,
                                .set = BOF_COMMUNITY_SHOW_NOTES };
    return bof_edit_community(&x.actor, &ed);
}

int
shim_create_community(const char *user, const char *from, const char *name,
                      const char *title, int group_id, int nsfw, int hidden)
{
    bof_create_community_response_t res = { 0 };
    bof_community_t c = { .bbs_attr = BRD_SCORE, .bbs_group_id = group_id };
    bof_community_t group;
    char dir[PATHLEN], root[GEM_ROOT_SIZE];
    shim_ctx_t x;
    int err;

    if ((err = shim_enter_site(&x, user, from)) != BOF_OK)
        return err;
    // As group_exists() of mbbsd; 1 is the root.
    if (group_id < 1 ||
        (group_id != 1 &&
         (bof_bbs_get_community_at(group_id, &group) != BOF_OK ||
          !bof_bbs_lists_communities(&group))))
        return BOF_ERR_INVALID_BODY_FIELD;
    const bof_community_t *parent = group_id > 1 ? &group : NULL;
    if ((err = bof_person_can(&x.person, BOF_CAN_CREATE_COMMUNITY, parent,
                              NULL)) != BOF_OK)
        return err;
    // Only board admins set board attributes on creation, as in mbbsd.
    if ((nsfw || hidden) &&
        bof_person_can(&x.person, BOF_CAN_CREATE_COMMUNITY, NULL, NULL) !=
        BOF_OK)
        return BOF_ERR_NOT_AN_ADMIN;
    if (strlcpy(c.name, name, sizeof(c.name)) >= sizeof(c.name))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (nsfw)
        c.bbs_attr |= BRD_OVER18;
    if (hidden)
        c.bbs_attr |= BRD_HIDE | BRD_POSTMASK;
    strlcpy(c.title, title, sizeof(c.title));
    utf8_safe_trim(c.title);
    bof_create_community_t req = { .community = &c };

    // The directory first, as mbbsd does: it is there if the board is, or if
    // one was left behind, whose files a new board must not get.
    setbpath(dir, c.name);
    if (Mkdir(dir) != 0)
        return errno == EEXIST ? BOF_ERR_COMMUNITY_ALREADY_EXISTS :
                                 BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    if ((err = bof_create_community(&x.actor, &req, &res)) != BOF_OK) {
        rmdir(dir);
        return err;
    }
    snprintf(root, sizeof(root), "board:%s", c.name);
    if (gem_root_create(root) != 0)
        fprintf(stderr, "[bof.svc] no gem area for %s\n", c.name);
    return BOF_OK;
}

int
shim_set_community_file(const char *user, const char *from, const char *board,
                        const char *field, const char *text)
{
    shim_ctx_t x;
    int err = shim_enter_any(&x, user, from, board);

    return err == BOF_OK ?
        bof_bbs_set_community_field(&x.actor, x.board.name, field, text) : err;
}

int
shim_set_post_types(const char *user, const char *from, const char *board,
                    char **types, int n)
{
    bof_bbs_post_tag_t t[BOF_BBS_MAX_POST_TAGS];
    shim_ctx_t x;
    int err;

    if (n > BOF_BBS_MAX_POST_TAGS)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = shim_enter_any(&x, user, from, board)) != BOF_OK)
        return err;
    for (int i = 0; i < n; i++)
        t[i] = (bof_bbs_post_tag_t){ types[2 * i], types[2 * i + 1] };
    return bof_bbs_set_post_tags(&x.actor, x.board.name, t, n);
}

int
shim_set_community_users(const char *user, const char *from, const char *board,
                         const char *field, char **users, int n)
{
    bof_bbs_community_user_t *u;
    shim_ctx_t x;
    int err;

    if ((err = shim_enter_any(&x, user, from, board)) != BOF_OK)
        return err;
    if (!(u = calloc((size_t)n + 1, sizeof(*u))))
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    for (int i = 0; i < n; i++)
        u[i] = (bof_bbs_community_user_t){ users[2 * i], users[2 * i + 1] };
    err = bof_bbs_set_community_users(&x.actor, x.board.name, field, u, n);
    free(u);
    return err;
}
