/*
 * community_files.c - bof (Birds Of Feather): what the moderators of a board
 * write for it: the notes, the types of posts, and the lists of its members.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof_int.h"

static const bof_bbs_community_file_t files[] = {
    { "notes", "notes", "編輯進板畫面", 0 },
    { "post_note", FN_POST_NOTE, "發文注意事項", 0 },
    { "modlog", FN_MODLOG, "看板管理紀錄", 0 },
    { "visible", FN_VISABLE, "可見會員名單", 1 },
    { "poll_voters", FN_POLL_VOTERS, "投票限制名單", 1 },
    { "post_types", FN_POSTTYPE, "文章類別設定", 0 },
};

const bof_bbs_community_file_t *
bof_bbs_get_community_file(const char *kind)
{
    for (size_t i = 0; kind && i < ARRAY_SIZE(files); i++)
        if (strcmp(files[i].kind, kind) == 0)
            return &files[i];
    return NULL;
}

static bof_error_t
moderated(const bof_actor_t *actor, const char *community, bof_community_t *c)
{
    bof_error_t err;

    if (!community || !*community)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = bof_get_community(community, c)) != BOF_OK)
        return err;
    if (actor && actor->bbs_person) {
        if (bof_bbs_can_read(actor->bbs_person, c, NULL) ==
            BOF_ERR_COULDNT_FIND_COMMUNITY)
            return BOF_ERR_COULDNT_FIND_COMMUNITY;
        if (!bof_bbs_may_moderate(actor->bbs_person, c))
            return BOF_ERR_NOT_A_MODERATOR;
    }
    return BOF_OK;
}

// Puts text (as the files keep it; NULL or "": none) in place of the file at
// path. Returns 1 if there is or was one, 0 if there was nothing to remove,
// or -1.
static int
replace_file(const char *path, const char *text)
{
    char tmp[PATHLEN], dir[PATHLEN], *p;
    FILE *fp;

    if (!text || !*text)
        return unlink(path) == 0 ? 1 : errno == ENOENT ? 0 : -1;
    strlcpy(dir, path, sizeof(dir));
    if ((p = strrchr(dir, '/'))) {
        *p = '\0';
        if (!dashd(dir))
            Mkdir(dir);
    }
    snprintf(tmp, sizeof(tmp), "%s.new", path);
    if (!(fp = fopen(tmp, "w")))
        return -1;
    int bad = fputs(text, fp) == EOF;
    if (fclose(fp) != 0 || bad || rename(tmp, path) != 0) {
        unlink(tmp);
        return -1;
    }
    return 1;
}

static void
note_edit(const bof_actor_t *actor, const bof_community_t *c,
          const bof_bbs_community_file_t *f, int removed)
{
    bof_modlog_t m;

    // The modlog tells of its own edits another way.
    if (strcmp(f->bbs_file, FN_MODLOG) == 0) {
        bof_modlog_note_edit(c->name, actor);
        return;
    }
    if (strcmp(f->bbs_file, FN_VISABLE) == 0)
        hbflreload(c->bbs_board_id);
    bof_modlog_init(&m, removed ? "刪除看板設定" : "編輯看板設定");
    bof_modlog_set_field(&m, "項目", "%s", f->label);
    bof_modlog_write(c->name, actor, NULL, 0, &m);
}

static bof_error_t
save(const bof_actor_t *actor, const bof_community_t *c,
     const bof_bbs_community_file_t *f, const char *text)
{
    char path[PATHLEN];
    int r;

    setbfile(path, c->name, f->bbs_file);
    if ((r = replace_file(path, text)) < 0)
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    if (r)
        note_edit(actor, c, f, !text || !*text);
    return BOF_OK;
}

bof_error_t
bof_bbs_set_community_file(const bof_actor_t *actor, const char *community,
                           const char *kind, const char *text)
{
    const bof_bbs_community_file_t *f = bof_bbs_get_community_file(kind);
    bof_community_t c;
    bof_error_t err;
    char *stored = NULL;

    if (!f || f->users || strcmp(f->bbs_file, FN_POSTTYPE) == 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = moderated(actor, community, &c)) != BOF_OK)
        return err;
    if (text && *text) {
        size_t sz = strlen(text) * 2 + 1;
        if (!(stored = malloc(sz)))
            return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
        mb_to_storage(text, stored, sz);
    }
    err = save(actor, &c, f, stored);
    free(stored);
    return err;
}

int
bof_bbs_post_type_name(const char *line, char *out, size_t sz)
{
    int w = 0;
    size_t len = 0;

    out[0] = '\0';
    line += strspn(line, " \t");
    if (*line == '#')
        return 0;
    while (*line && *line != '\r' && *line != '\n') {
        int n = mb_bytes(line), cw = mb_width(line);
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
bof_bbs_get_post_types(const char *community, bof_bbs_post_type_name_t *out)
{
    char path[PATHLEN], stored[256], line[256 * 2];
    FILE *fp;
    int n = 0;

    setbfile(path, community, FN_POSTTYPE);
    if (!(fp = fopen(path, "r")))
        return 0;
    while (n < BOF_BBS_MAX_POST_TYPES && fgets(stored, sizeof(stored), fp)) {
        storage_to_mb(stored, line, sizeof(line));
        if (bof_bbs_post_type_name(line, out[n], sizeof(out[n])))
            n++;
    }
    fclose(fp);
    return n;
}

static void
sample_path(char *path, const char *community, int i)
{
    char fn[32];

    snprintf(fn, sizeof(fn), "postsample.%d", i);
    setbfile(path, community, fn);
}

bof_error_t
bof_bbs_set_post_types(const bof_actor_t *actor, const char *community,
                       const bof_bbs_post_type_t *types, int count)
{
    bof_community_t c;
    bof_error_t err;
    char list[BOF_BBS_MAX_POST_TYPES * 16] = "", path[PATHLEN];
    int n = 0;

    if (count < 0 || count > BOF_BBS_MAX_POST_TYPES || (count && !types))
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = moderated(actor, community, &c)) != BOF_OK)
        return err;
    for (int i = 0; i < count; i++) {
        bof_bbs_post_type_name_t name;
        char stored[16], *text = NULL;
        int r;

        if (!bof_bbs_post_type_name(types[i].name, name, sizeof(name)))
            continue;
        mb_to_storage(name, stored, sizeof(stored));
        strlcat(list, stored, sizeof(list));
        strlcat(list, "\n", sizeof(list));
        if (types[i].sample && *types[i].sample) {
            size_t sz = strlen(types[i].sample) * 2 + 1;
            if (!(text = malloc(sz)))
                return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
            mb_to_storage(types[i].sample, text, sz);
        }
        sample_path(path, c.name, n++);
        r = replace_file(path, text);
        free(text);
        if (r < 0)
            return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    }
    for (int i = n; i < BOF_BBS_MAX_POST_TYPES; i++) {
        sample_path(path, c.name, i);
        unlink(path);
    }
    return save(actor, &c, bof_bbs_get_community_file("post_types"), list);
}

bof_error_t
bof_bbs_set_community_users(const bof_actor_t *actor, const char *community,
                            const char *kind,
                            const bof_bbs_community_user_t *users, int count)
{
    const bof_bbs_community_file_t *f = bof_bbs_get_community_file(kind);
    bof_community_t c;
    bof_error_t err;
    char *text, *p;

    if (!f || !f->users || count < 0 || (count && !users))
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = moderated(actor, community, &c)) != BOF_OK)
        return err;
    if (!(text = p = malloc((size_t)count * STRLEN + 1)))
        return BOF_ERR_COULDNT_UPDATE_COMMUNITY;
    *p = '\0';
    for (int i = 0; i < count; i++) {
        char uid[IDLEN + 1], note[64] = "", line[STRLEN - 1];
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
            mb_to_storage(users[i].note, note, sizeof(note));
        note[strcspn(note, "\r\n")] = '\0';
        userlist_format(line, sizeof(line), uid, firstlogin, note);
        p += sprintf(p, "%s\n", line);
    }
    err = save(actor, &c, f, text);
    free(text);
    return err;
}
