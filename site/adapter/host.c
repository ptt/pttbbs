/*
 * host.c - what bof calls of the BBS (bof_site.h) that takes its structs: the
 * lists of posts (.DIR), the board cache; and what it asks for by what it is,
 * not by the name that the BBS has for it.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "files_int.h"
#include "fs.h"
#include "bof_site.h"
#include "cleanup.h"
#include "site_files.h"
#include "site_policy.h"
#include "site_settings.h"
#include <inttypes.h>

extern SHM_t *SHM;
extern boardheader_t *bcache;

/* ------------------------------------------------------------------------
 * The lists of posts (.DIR), for bof (bof_site.h)
 * ------------------------------------------------------------------------ */

int
bof_site_count_posts(const char *list)
{
    int n = get_num_records(list, sizeof(fileheader_t));
    return n > 0 ? n : 0;
}

int
bof_site_read_posts(const char *list, bof_post_t *out, int index, int number,
                    int *fd)
{
    fileheader_t buf[64];
    int own = -1, n = 0;

    if (!fd)
        fd = &own;
    while (n < number) {
        int want = number - n < (int)ARRAY_SIZE(buf) ? number - n :
            (int)ARRAY_SIZE(buf);
        int got = get_records_keep(list, buf, sizeof(buf[0]), index + n, want,
                                   fd);
        if (got < 0 && n == 0)
            n = -1;
        if (got <= 0)
            break;
        for (int i = 0; i < got; i++)
            bof_post_import_stored(&out[n++], &buf[i]);
        if (got < want)
            break;
    }
    if (own >= 0)
        close(own);
    return n;
}

int
bof_site_find_post(const char *list, const char *file, bof_post_t *out)
{
    fileheader_t fh;
    int i = search_dir_by_filename(list, file, &fh);

    // As stored, for the whole title.
    if (i > 0 && out && bof_site_read_posts(list, out, i, 1, NULL) != 1)
        bof_post_import(out, &fh);
    return i;
}

/* ------------------------------------------------------------------------
 * The board cache
 * ------------------------------------------------------------------------ */

int
bof_site_attach(void)
{
    return SHM || attach_check_SHM() ? 0 : -1;
}

int
bof_site_communities(void)
{
    return SHM && bcache ? num_boards() : 0;
}

int
bof_site_find_community(const char *name)
{
    return SHM && bcache && name && *name ? getbnum(name) : 0;
}

int
bof_site_find_lemmy_community(const char *name)
{
    return SHM && bcache && name && *name ? getbnum_by_community_name(name) : 0;
}

// The board at bid, or NULL if there is none.
static const boardheader_t *
board_at(int bid)
{
    const boardheader_t *bh;

    if (!SHM || !bcache || bid < 1 || bid > MAX_BOARD ||
        !(bh = getbcache(bid))->brdname[0])
        return NULL;
    return bh;
}

int
bof_site_get_community(int id, bof_community_t *out, int access_only)
{
    const boardheader_t *bh = board_at(id);

    if (!bh)
        return 0;
    if (access_only)
        bof_community_import_access(out, bh, id);
    else
        bof_community_import_stored(out, bh, id);
    return 1;
}

int64_t
bof_site_last_post_at(int id)
{
    return SHM && id >= 1 && id <= MAX_BOARD ? getbrt(id)->lastposttime : 0;
}

int
bof_site_users_in(int id)
{
    return SHM && id >= 1 && id <= MAX_BOARD ? getbrt(id)->nuser : 0;
}

// bh as stored: resolve_board_bottoms() makes it of the cache.
static int
save_header(int bid, const boardheader_t *bh)
{
    return store_boardheader(bh, bid);
}

int
bof_site_is_pinned(int id, const char *file, int *count)
{
    aidu_t aid = aidu_raw(fn2aidu(file));
    const boardheader_t *bh = board_at(id);
    int pinned = 0;

    *count = 0;
    if (!bh || !aid)
        return 0;
    // Without those that are gone.
    resolve_board_bottoms(id, NULL, save_header);
    for (int i = 0; i < MAX_BOTTOM_POSTS; i++) {
        aidu_t a = aidu_raw(bh->bottom[i]);
        *count += a != 0;
        pinned |= a == aid;
    }
    return pinned;
}

void
bof_site_pin_post(int id, const char *file, int index, int pinned)
{
    aidu_t aid = aidu_raw(fn2aidu(file));
    boardheader_t bh;
    int n = 0;

    if (!aid || !board_at(id) || get_boardheader(&bh, id) <= 0)
        return;
    // In the order they were pinned, without gaps.
    for (int i = 0; i < MAX_BOTTOM_POSTS; i++)
        if (aidu_raw(bh.bottom[i]) && aidu_raw(bh.bottom[i]) != aid)
            bh.bottom[n++] = bh.bottom[i];
    if (pinned && n < MAX_BOTTOM_POSTS)
        bh.bottom[n++] = aidu_with_idx(aid, index);
    while (n < MAX_BOTTOM_POSTS)
        bh.bottom[n++] = 0;
    if (modify_boardheader(&bh, id) == 0)
        setbottomtotal(id);
}

/* ------------------------------------------------------------------------
 * The names of files and boards
 * ------------------------------------------------------------------------ */

int
bof_site_is_scratch(const char *path)
{
    return strncmp(path, DIR_SCRATCH "/", strlen(DIR_SCRATCH "/")) == 0;
}

static const char * const field_files[BOF_NUM_FIELDS] = {
#define X(field, file) [BOF_FIELD_##field] = file,
    SITE_FIELD_FILES(X)
#undef X
};

static int
field_path(const bof_field_key_t *key, char *path)
{
    const char *fn = field_files[key->field];

    if (!fn)
        return BOF_SITE_NOT_KEPT;
    if (key->field == BOF_FIELD_POST_TAG_TOPIC_TEMPLATE)
        setbnfile(path, key->community, fn, key->index);
    else if (key->community)
        setbfile(path, key->community, fn);
    else
        strlcpy(path, fn, PATHLEN);
    return 0;
}

static int
get_field(const bof_field_key_t *key, char **text)
{
    char path[PATHLEN];
    struct stat st;
    size_t got;
    FILE *fp;
    int r;

    if ((r = field_path(key, path)) != 0)
        return r;
    if (key->field == BOF_FIELD_SITE_REGISTRATION_MODE) {
        if (!dashf(path))
            return 0;
        return (*text = strdup("closed")) ? 1 : BOF_SITE_FAILED;
    }
    if (!(fp = fopen(path, "r")))
        return errno == ENOENT || errno == ENOTDIR ? 0 : BOF_SITE_FAILED;
    if (fstat(fileno(fp), &st) != 0 || !S_ISREG(st.st_mode) ||
        !(*text = malloc((size_t)st.st_size + 1))) {
        fclose(fp);
        return BOF_SITE_FAILED;
    }
    got = fread(*text, 1, (size_t)st.st_size, fp);
    (*text)[got] = '\0';
    r = ferror(fp) ? BOF_SITE_FAILED : 1;
    fclose(fp);
    if (r < 0) {
        free(*text);
        *text = NULL;
    }
    return r;
}

static int
field_updated_at(const bof_field_key_t *key, int64_t *updated_at)
{
    char path[PATHLEN];
    struct stat st;
    int r;

    if ((r = field_path(key, path)) != 0)
        return r;
    if (stat(path, &st) != 0)
        return errno == ENOENT || errno == ENOTDIR ? 0 : BOF_SITE_FAILED;
    *updated_at = (int64_t)st.st_mtime;
    return 1;
}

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

static int
set_field(const bof_field_key_t *key, const char *text)
{
    char path[PATHLEN];
    int r;

    if ((r = field_path(key, path)) != 0)
        return r;
    // The operators make this one, by hand.
    if (key->field == BOF_FIELD_SITE_REGISTRATION_MODE)
        return BOF_SITE_FAILED;
    return replace_file(path, text);
}

/* ------------------------------------------------------------------------
 * The special boards
 * ------------------------------------------------------------------------ */

static const char * const role_boards[BOF_NUM_ROLES] = {
    [BOF_ROLE_ALL_POSTS] = BN_ALLPOST,
    [BOF_ROLE_NEW_PERSONS_POSTS] = BN_NEWIDPOST,
    [BOF_ROLE_UNANONYMOUS_POSTS] = BN_UNANONYMOUS,
    [BOF_ROLE_SYSOP] = BN_SYSOP,
    [BOF_ROLE_TEST] = BN_TEST,
};

int
site_has_role(const char *community, bof_role_t role)
{
    // Older boards may have it in other letters.
    if (role == BOF_ROLE_SYSOP)
        return strcasecmp(community, role_boards[role]) == 0;
    return strcmp(community, role_boards[role]) == 0;
}

static const char *
community_of_role(bof_role_t role)
{
    return role_boards[role];
}

static int
site_is_open(const bof_community_t *c)
{
    if (c->bbs_attr & (BRD_HIDE | BRD_TOP))
        return 0;
    // Or read by those of permissions that everybody gets.
    return !c->bbs_level || (c->bbs_attr & BRD_POSTMASK) ||
        !(c->bbs_level & ~(PERM_BASIC | PERM_CHAT | PERM_PAGE | PERM_POST |
                           PERM_ACCEPTED));
}

/* ------------------------------------------------------------------------
 * Accounts
 * ------------------------------------------------------------------------ */

static int
is_system_username(const char *name)
{
    // SYSOP is for the mails of the system; admins are made by
    // person.ctl enable-sysop.
    return strcasecmp(name, STR_REGNEW) == 0 ||
        strcasecmp(name, STR_GUEST) == 0 || strcasecmp(name, BN_SYSOP) == 0;
}

static int
is_admin(const bof_bbs_account_t *u)
{
    return (u->bbs_perms & PERM_SYSOP) != 0;
}

static void
create_person_files(const char *userid)
{
    char home[PATHLEN];

    sethomepath(home, userid);
    if (!dashd(home))
        Mkdir(home);
}

static int
purge_person_files(const char *userid, char *home, size_t sz)
{
    char now[PATHLEN], as[IDLEN + 16];

    sethomepath(now, userid);
    snprintf(as, sizeof(as), "%s.%u", userid, (unsigned)time(NULL));
    purged_path(home, sz, DIR_PURGED_HOME, as);
    if (!dashd(now) || Rename(now, home) == 0)
        return 0;
    log_filef("log/home_fail.log", "%s: failed to remove.\n", userid);
    return -1;
}

static void
purged_person_files(const char *userid, char *home, size_t sz)
{
    purged_path(home, sz, DIR_PURGED_HOME, userid);
}

static void
archived_mail_folder(const char *home, char *path, size_t sz)
{
    char dir[PATHLEN];

    // One left from before gem.svc steps aside.
    snprintf(dir, sizeof(dir), "%s/man", home);
    if (dashd(dir)) {
        AUTO_STR(old, "%s.old", dir);
        RmTree(old);
        Rename(dir, old);
    }
    strlcpy(path, dir, sz);
}

static int
restored_mail_folder(const char *userid, char *path, size_t sz)
{
    char man[PATHLEN];

    sethomeman(man, userid);
    strlcpy(path, man, sz);
    return dashd(man) ? 1 : 0;
}

static int64_t
ban_expires(const char *userid, const char *community)
{
    char path[PATHLEN], buf[64], *p, *end;
    FILE *fp;
    size_t got;

    // muted/b_<board> in the home of the person: the time it ends, then
    // the reason. Empty: not muted; malformed or unreadable: -1 (deny).
    sethomefile(path, userid, FN_MUTED "/b_");
    strlcat(path, community, sizeof(path));
    if (!(fp = fopen(path, "r")))
        return errno == ENOENT || errno == ENOTDIR ? 0 : -1;
    got = fread(buf, 1, sizeof(buf) - 1, fp);
    int bad = ferror(fp);
    fclose(fp);
    if (bad)
        return -1;
    buf[got] = '\0';
    p = buf;
    while (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n')
        p++;
    if (!*p)
        return 0;
    if (*p < '0' || *p > '9')
        return -1;
    errno = 0;
    long long expire = strtoll(p, &end, 10);
    if (errno || end == p || expire <= 0 ||
        (*end && *end != ' ' && *end != '\t' && *end != '\r' && *end != '\n'))
        return -1;
    int64_t now = (int64_t)time(NULL);
    if (expire > now)
        return (int64_t)expire;
    if (now > expire)
        unlink(path);
    return 0;
}

/* ------------------------------------------------------------------------
 * The logs
 * ------------------------------------------------------------------------ */

static int
append_log(bof_log_t log, const char *community, const char *text,
           const char *audit_text)
{
    switch (log) {
    case BOF_LOG_MODLOG:
        bof_fs_append_modlog(community, text, audit_text);
        return 0;
    case BOF_LOG_USER_HISTORY:
        return file_appendf_utf8(FN_USIES, "%s %s\n", Cdate(time(NULL)), text);
    case BOF_LOG_BBS_MODERATOR_REMOVED:
        return log_filef("log/removebm.log", "%s\n", text);
    default:
        return -1;
    }
}

static const struct {
    uint32_t attr;
    const char *label, *on, *off;
} site_setting_labels[] = {
    { BRD_HIDE, bof_str_set_hidden, bof_str_hidden, bof_str_open_to_all },
    { BRD_BMCOUNT, bof_str_set_hot_when_hidden, bof_str_may, bof_str_may_not },
    { BRD_RESTRICTEDPOST, bof_str_set_post_by_others, bof_str_off, bof_str_on },
    { BRD_NOREPLY, bof_str_set_reply, bof_str_off, bof_str_on },
    { BRD_NOSELFDELPOST, bof_str_set_self_delete, bof_str_off, bof_str_on },
    { BRD_NO_COMMENTS, bof_str_set_comments, bof_str_off, bof_str_on },
    { BRD_COMMENT_READONLY, bof_str_set_comment_edit, bof_str_off, bof_str_on },
    IF_ENABLED(CONFIG_NEST,
    { BRD_SCORE, bof_str_set_rating, bof_str_on, bof_str_off },)
    { BRD_NO_DOWNVOTE, bof_str_set_downvote, bof_str_off, bof_str_on },
    { BRD_OVER18, bof_str_set_minors, bof_str_forbidden, bof_str_allowed },
    { BRD_COMMENT_SHOWIP, bof_str_set_comment_show_ip, bof_str_record_on,
      bof_str_record_off },
    { BRD_ALIGNEDCMT, bof_str_set_aligned_comment, bof_str_aligned,
      bof_str_unaligned },
    { BRD_BM_MASK_CONTENT, bof_str_set_bm_mask_content, bof_str_can,
      bof_str_cannot },
    { BRD_CPLOG, bof_str_set_cplog, bof_str_will, bof_str_will_not },
    { BRD_COOLDOWN, bof_str_set_cooldown, bof_str_cooldown_on,
      bof_str_cooldown_off },
    { BRD_NO_FAST_COMMENT, bof_str_set_fast_comment, NULL, NULL },
};

static bof_bbs_setting_t site_settings[] = {
#define X(key, attr, ab, flags, role, web) \
    { key, attr, NULL, NULL, NULL, BOF_CAN_##ab, flags, role },
    SITE_COMMUNITY_SETTINGS(X)
#undef X
};

static const bof_bbs_setting_t *
site_bbs_settings(size_t *count)
{
    static int inited;
    if (!inited) {
        for (size_t i = 0; i < ARRAY_SIZE(site_settings); i++) {
            if (!site_settings[i].bbs_attr)
                continue;
            for (size_t j = 0; j < ARRAY_SIZE(site_setting_labels); j++) {
                if (site_setting_labels[j].attr == site_settings[i].bbs_attr) {
                    site_settings[i].label = site_setting_labels[j].label;
                    site_settings[i].on = site_setting_labels[j].on;
                    site_settings[i].off = site_setting_labels[j].off;
                    break;
                }
            }
        }
        inited = 1;
    }
    *count = ARRAY_SIZE(site_settings);
    return site_settings;
}

// All of them (bof/tests/test_site.c checks it).
const bof_site_ops_t bof_site_ops = {
    .get_field = get_field,
    .set_field = set_field,
    .field_updated_at = field_updated_at,
    .append_log = append_log,
    .has_role = site_has_role,
    .community_of_role = community_of_role,
    .is_system_username = is_system_username,
    .ban_expires = ban_expires,
    .create_person_files = create_person_files,
    .purge_person_files = purge_person_files,
    .purged_person_files = purged_person_files,
    .archived_mail_folder = archived_mail_folder,
    .restored_mail_folder = restored_mail_folder,
    .can = site_can,
    .is_admin = is_admin,
    .person_action = site_person_action,
    .set_perms = site_set_perms,
    .is_open = site_is_open,
    .post_earnings = site_post_earnings,
    .bbs_settings = site_bbs_settings,
};
