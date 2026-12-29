/*
 * Tests of what a BBS provides to bof (bof_site.ops): what bof does without,
 * with one that fails, and that ours has all of it.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_test.h"
#include "bof_storage.h"
#include "fake_svc.h"
#include "stash_svc.h"
#include "../bof_int.h"

int bof_test_failures;

#define BOARD "Alpha"
#define BDIR  "boards/A/" BOARD

static const char *
slurp(const char *path)
{
    static char buf[4096];
    size_t n = 0;
    FILE *fp = fopen(path, "r");

    if (fp) {
        n = fread(buf, 1, sizeof(buf) - 1, fp);
        fclose(fp);
    }
    buf[n] = '\0';
    return fp ? buf : "(none)";
}

static void
spill(const char *path, const char *text)
{
    FILE *fp = fopen(path, "w");

    if (!fp || fputs(text, fp) == EOF)
        EXPECT(!"spill");
    if (fp)
        fclose(fp);
}

// The names may be in stores, and the files are on every site.
static const struct {
    bof_field_t field;
    bof_scope_t scope;
    const char *name, *path;
} fields[] = {
    { BOF_FIELD_COMMUNITY_SIDEBAR, BOF_SCOPE_COMMUNITY, "sidebar",
      BDIR "/notes" },
    { BOF_FIELD_COMMUNITY_SUBMIT_TEXT, BOF_SCOPE_COMMUNITY, "submit_text",
      BDIR "/" FN_POST_NOTE },
    { BOF_FIELD_COMMUNITY_POST_TAGS, BOF_SCOPE_COMMUNITY, "post_tags",
      BDIR "/" FN_POSTTYPE },
    { BOF_FIELD_POST_TAG_TOPIC_TEMPLATE, BOF_SCOPE_POST_TAG, "topic_template",
      BDIR "/postsample.3" },
    { BOF_FIELD_COMMUNITY_ALLOWED_USERS, BOF_SCOPE_COMMUNITY, "allowed_users",
      BDIR "/" FN_VISABLE },
    { BOF_FIELD_COMMUNITY_POLL_ALLOWED_USERS, BOF_SCOPE_COMMUNITY,
      "poll_allowed_users", BDIR "/" FN_POLL_VOTERS },
    { BOF_FIELD_COMMUNITY_BBS_MODLOG_TEXT, BOF_SCOPE_COMMUNITY,
      "bbs_modlog_text", BDIR "/" FN_MODLOG },
    { BOF_FIELD_SITE_REGISTRATION_MODE, BOF_SCOPE_SITE, "registration_mode",
      "NO_REG" },
    { BOF_FIELD_SITE_RESERVED_USERNAMES, BOF_SCOPE_SITE, "reserved_usernames",
      FN_CONF_RESERVED_ID },
};

static void
test_bbs_has_all(void)
{
    // Nothing but pointers to functions.
    void *members[sizeof(bof_site_ops_t) / sizeof(void *)];
    bof_site_ops_t ops = *bof_site.ops;

    // Only bof.svc tells the role: mbbsd says it itself.
    EXPECT(ops.mod_role == NULL);
    ops.mod_role = bof_bbs_mod_role;
    memcpy(members, &ops, sizeof(members));
    for (size_t i = 0; i < ARRAY_SIZE(members); i++)
        EXPECT(members[i] != NULL);

    EXPECT_INT(ARRAY_SIZE(fields), BOF_NUM_FIELDS);
    for (size_t i = 0; i < ARRAY_SIZE(fields); i++) {
        for (size_t j = i + 1; j < ARRAY_SIZE(fields); j++)
            EXPECT(fields[i].scope != fields[j].scope ||
                   strcmp(fields[i].name, fields[j].name) != 0);
        bof_field_t f = fields[i].field;
        const char *path = fields[i].path;
        const char *c = strncmp(path, BDIR, strlen(BDIR)) == 0 ? BOARD : NULL;
        int n = f == BOF_FIELD_POST_TAG_TOPIC_TEMPLATE ? 3 : 0, changed;
        int64_t at;
        char *text;

        EXPECT_INT(f, i);
        EXPECT_STR(bof_field_name(f), fields[i].name);
        EXPECT_INT(bof_get_field(f, c, n, &text), BOF_OK);
        EXPECT(text == NULL);
        EXPECT_INT(bof_field_updated_at(f, c, n, &at), BOF_OK);
        EXPECT_INT(at, 0);
        if (f == BOF_FIELD_SITE_REGISTRATION_MODE) {
            // The operators make it; bof does not.
            EXPECT(bof_set_field(f, c, n, "closed", NULL) != BOF_OK);
            spill(path, "");
            EXPECT_INT(bof_get_field(f, c, n, &text), BOF_OK);
            EXPECT(text && strcmp(text, "closed") == 0);
            free(text);
            unlink(path);
            continue;
        }
        EXPECT_INT(bof_set_field(f, c, n, "one\ntwo\n", &changed), BOF_OK);
        EXPECT_INT(changed, 1);
        EXPECT_STR(slurp(path), "one\ntwo\n");
        EXPECT_INT(bof_get_field(f, c, n, &text), BOF_OK);
        EXPECT(text && strcmp(text, "one\ntwo\n") == 0);
        free(text);
        EXPECT_INT(bof_field_updated_at(f, c, n, &at), BOF_OK);
        EXPECT(at > time(NULL) - 60 && at <= time(NULL) + 1);
        EXPECT_INT(bof_set_field(f, c, n, NULL, &changed), BOF_OK);
        EXPECT_INT(changed, 1);
        EXPECT(access(path, F_OK) != 0);
        EXPECT_INT(bof_set_field(f, c, n, NULL, &changed), BOF_OK);
        EXPECT_INT(changed, 0);
    }

    // One there that cannot be read is not one that is not there.
    char *text;
    mkdir(BDIR "/" FN_POSTTYPE, 0755);
    EXPECT(bof_get_field(BOF_FIELD_COMMUNITY_POST_TAGS, BOARD, 0, &text) !=
           BOF_OK);
    EXPECT(text == NULL);
    rmdir(BDIR "/" FN_POSTTYPE);
}

static void
test_bbs_answers(void)
{
    char *archive = (char[PATHLEN]){ "" }, *mail = (char[PATHLEN]){ "" };

    EXPECT_INT(bof_registration_open(), 1);
    spill("NO_REG", "");
    EXPECT_INT(bof_registration_open(), 0);
    unlink("NO_REG");

    // The first word of a line.
    spill(FN_CONF_RESERVED_ID, "# names\n\n badname  why\ngood badword\n");
    EXPECT_INT(bof_bbs_check_new_name("BadName", NULL),
               BOF_ERR_BBS_NOT_ALLOWED);
    EXPECT(bof_bbs_check_new_name("badword", NULL) != BOF_ERR_BBS_NOT_ALLOWED);
    unlink(FN_CONF_RESERVED_ID);
    EXPECT(bof_bbs_check_new_name("badname", NULL) != BOF_ERR_BBS_NOT_ALLOWED);
    EXPECT_INT(bof_bbs_check_new_name("guest", NULL),
               BOF_ERR_INVALID_BODY_FIELD);

    for (int i = 0; i < BOF_NUM_ROLES; i++) {
        const char *name = bof_site_community_of_role(i);
        EXPECT(name && bof_site_has_role(name, i));
        EXPECT(!bof_site_has_role(BOARD, i));
    }

    // As uquery.svc reads it.
    bof_person_note("REGISTER", "tester", "1.2.3.4");
    EXPECT(strstr(slurp(FN_USIES), " REGISTER tester       1.2.3.4\n"));
    EXPECT_INT(bof_site_append_log(BOF_LOG_MODLOG, BOARD, "a\n", "b\n"), 0);
    EXPECT_STR(slurp(BDIR "/" FN_MODLOG), "a\n");
    EXPECT_STR(slurp(BDIR "/" FN_MODLOG_AUDIT), "b\n");

    bof_site_create_person_files("tester");
    EXPECT(dashd("home/t/tester"));
    mkdir("home/t/tester/man", 0755);
    EXPECT_INT(bof_site_restored_mail_folder("tester", mail, PATHLEN), 1);
    EXPECT_STR(mail, "home/t/tester/man");
    EXPECT_INT(bof_site_purge_person_files("tester", archive, PATHLEN), 0);
    EXPECT(dashd(archive) && !dashd("home/t/tester"));
    // An older one there steps aside.
    bof_site_archived_mail_folder(archive, mail, PATHLEN);
    EXPECT(!dashd(mail));
    EXPECT_INT(bof_site_restored_mail_folder("tester", mail, PATHLEN), 0);
}

/* ------------------------------------------------------------------------
 * A stash.svc
 * ------------------------------------------------------------------------ */

#define STASH_SOCK "stash.svc.sock"

static struct {
    char root[32], name[64], value[64];
} entries[32];
static int stash_asked, stash_broken;

static const char *
stash_answer(const char *cmd, const svcmsg_t *req, svcmsg_t *reply)
{
    const char *root = svcmsg_get(req, "root", NULL);
    const char *name = svcmsg_get(req, "name", NULL);
    size_t at = 0, n = ARRAY_SIZE(entries);

    stash_asked++;
    if (stash_broken) {
        svcmsg_add_str(reply, "error", "bbs_stash_unavailable");
        return "ERR";
    }
    while (at < n && (strcmp(entries[at].root, root) != 0 ||
                      strcmp(entries[at].name, name) != 0))
        at++;
    if (strcmp(cmd, "PUT") == 0) {
        for (size_t i = 0; at == n && i < n; i++)
            if (!entries[i].root[0])
                at = i;
        strlcpy(entries[at].root, root, sizeof(entries[at].root));
        strlcpy(entries[at].name, name, sizeof(entries[at].name));
        strlcpy(entries[at].value, svcmsg_get(req, "value", NULL),
                sizeof(entries[at].value));
    } else if (strcmp(cmd, "DELETE") == 0) {
        svcmsg_add_int(reply, "deleted", at < n);
        if (at < n)
            memset(&entries[at], 0, sizeof(entries[at]));
    } else {
        svcmsg_add_int(reply, "found", at < n);
        if (at < n) {
            svcmsg_add_str(reply, "value", entries[at].value);
            svcmsg_add_int(reply, "updated", 4102444800);
        }
    }
    return "OK";
}

static bof_error_t
community_id(void *ctx GCC_UNUSED, const char *name, bof_community_id_t *id)
{
    *id = 7;
    return strcmp(name, BOARD) == 0 ? BOF_OK : BOF_ERR_COULDNT_FIND_COMMUNITY;
}

static const bof_community_ops_t with_ids = {
    .name = "ids", .get_community_id = community_id,
};

static const char *
in_stash(const char *root, const char *name)
{
    for (size_t i = 0; i < ARRAY_SIZE(entries); i++)
        if (strcmp(entries[i].root, root) == 0 &&
            strcmp(entries[i].name, name) == 0)
            return entries[i].value;
    return "(none)";
}

// What the BBS does not keep is in stash.svc by scope and name.
static void
expect_in_stash(void)
{
    // A Big5 character of the files, UTF-8 in the service.
    static const char stored[] = "\xa4\xa4\n", utf8[] = "\xe4\xb8\xad\n";

    for (size_t i = 0; i < ARRAY_SIZE(fields); i++) {
        bof_field_t f = fields[i].field;
        int site = f == BOF_FIELD_SITE_REGISTRATION_MODE ||
            f == BOF_FIELD_SITE_RESERVED_USERNAMES;
        int n = f == BOF_FIELD_POST_TAG_TOPIC_TEMPLATE ? 3 : 0, changed;
        const char *c = site ? NULL : BOARD;
        const char *root = site ? "site" : "community:7";
        char name[64], *text;
        int64_t at;

        if (n)
            snprintf(name, sizeof(name), "%s.%d", fields[i].name, n);
        else
            strlcpy(name, fields[i].name, sizeof(name));
        EXPECT_INT(bof_get_field(f, c, n, &text), BOF_OK);
        EXPECT(text == NULL);
        EXPECT_INT(bof_field_updated_at(f, c, n, &at), BOF_OK);
        EXPECT_INT(at, 0);
        EXPECT_INT(bof_set_field(f, c, n, stored, &changed), BOF_OK);
        EXPECT_INT(changed, 1);
        EXPECT_STR(in_stash(root, name), utf8);
        EXPECT(access(fields[i].path, F_OK) != 0);
        EXPECT_INT(bof_get_field(f, c, n, &text), BOF_OK);
        EXPECT_STR(text, stored);
        free(text);
        EXPECT_INT(bof_field_updated_at(f, c, n, &at), BOF_OK);
        EXPECT_INT(at, 4102444800);
        if (n) {
            EXPECT_INT(bof_get_field(f, c, n + 1, &text), BOF_OK);
            EXPECT(text == NULL);
        }
        if (c)
            EXPECT(bof_get_field(f, "Nope", n, &text) != BOF_OK);

        // One that fails is an error, not a field that is not there.
        stash_broken = 1;
        EXPECT_INT(bof_get_field(f, c, n, &text), BOF_ERR_UNKNOWN);
        EXPECT(text == NULL);
        EXPECT_INT(bof_field_updated_at(f, c, n, &at), BOF_ERR_UNKNOWN);
        EXPECT_INT(bof_set_field(f, c, n, "x", &changed),
                   BOF_ERR_COULDNT_UPDATE_COMMUNITY);
        EXPECT_INT(changed, 0);
        stash_broken = 0;

        EXPECT_INT(bof_set_field(f, c, n, "", &changed), BOF_OK);
        EXPECT_INT(changed, 1);
        EXPECT_INT(bof_set_field(f, c, n, NULL, &changed), BOF_OK);
        EXPECT_INT(changed, 0);
        EXPECT_STR(in_stash(root, name), "(none)");
    }
}

static void
expect_defaults(void)
{
    bof_bbs_post_tag_name_t types[BOF_BBS_MAX_POST_TAGS];
    char *text;

    bof_community_set(&with_ids, NULL);
    expect_in_stash();
    bof_community_set(&bof_community_files, NULL);
    // It is by the ID of a community, which these files do not have.
    EXPECT_INT(bof_get_field(BOF_FIELD_COMMUNITY_SIDEBAR, BOARD, 0, &text),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    EXPECT_INT(bof_registration_open(), 1);
    EXPECT_INT(bof_bbs_get_post_tags(BOARD, types), 0);
    EXPECT(bof_bbs_check_new_name("badname", NULL) != BOF_ERR_BBS_NOT_ALLOWED);
    stash_broken = 1;
    EXPECT_INT(bof_registration_open(), -1);
    EXPECT_INT(bof_bbs_check_new_name("badname", NULL), BOF_ERR_UNKNOWN);
    stash_broken = 0;
}

static void
test_nothing_provided(void)
{
    static const bof_site_ops_t none;
    bof_actor_t actor = { .name = "boss" };
    char path[PATHLEN] = "x";

    unlink(BDIR "/" FN_MODLOG);
    bof_site_set(&none);
    expect_defaults();
    EXPECT_INT(bof_site_append_log(BOF_LOG_MODLOG, BOARD, "a\n", "b\n"), 0);
    EXPECT(access(BDIR "/" FN_MODLOG, F_OK) != 0);
    EXPECT_INT(bof_site_has_role(BN_ALLPOST, BOF_ROLE_ALL_POSTS), 0);
    EXPECT(bof_site_community_of_role(BOF_ROLE_ALL_POSTS) == NULL);
    EXPECT_INT(bof_site_is_system_username("guest"), 0);
    // The files backend has no other way to tell.
    EXPECT_INT(bof_site_ban_expires("tester", BOARD), 0);
    EXPECT_INT(bof_site_purge_person_files("tester", path, sizeof(path)), 0);
    EXPECT_STR(path, "");
    // Nothing was taken out of the services, so nothing goes back.
    EXPECT_INT(bof_bbs_restore_person(&actor, "tester"), BOF_OK);
    bof_site_set(NULL);
}

static bof_error_t
can(const bof_person_t *p, bof_ability_t ability, const bof_community_t *c,
    const bof_post_t *post, bof_denial_t *why)
{
    const bof_actor_t actor = { .bbs_person = p };
    const bof_target_t target = { .community = c, .post = post };

    return bof_can(&actor, ability, &target, why);
}

// The rules of bof itself: admins, moderators and bans.
static void
test_default_rules(void)
{
    static const bof_site_ops_t none;
    const bof_person_t admin = { .id = 1, .name = "boss", .admin = 1 };
    const bof_person_t mod = { .id = 2, .name = "mod" };
    const bof_person_t user = { .id = 3, .name = "tester" };
    bof_community_t c = { .name = BOARD, .moderators = { 2 }, .nmoderators = 1 };
    bof_post_t post = { .creator_name = "tester", .bbs_post_file = "M.1.A" };
    bof_denial_t why;

    bof_site_set(&none);
    EXPECT_OK(can(NULL, BOF_CAN_SEE_COMMUNITY, &c, NULL, NULL));
    EXPECT_INT(can(NULL, BOF_CAN_CREATE_POST, &c, NULL, &why),
               BOF_ERR_BBS_NOT_ALLOWED);
    EXPECT_INT(why, BOF_DENIED_ROLE);
    EXPECT_OK(can(&user, BOF_CAN_CREATE_POST, &c, NULL, &why));
    EXPECT_INT(why, BOF_DENIED_NONE);
    EXPECT_OK(can(&user, BOF_CAN_CREATE_COMMENT, &c, &post, NULL));
    EXPECT_OK(can(&user, BOF_CAN_DELETE_POST, &c, &post, NULL));
    EXPECT_INT(can(&mod, BOF_CAN_DELETE_POST, &c, &post, NULL),
               BOF_ERR_NO_POST_EDIT_ALLOWED);
    EXPECT_OK(can(&mod, BOF_CAN_EDIT_POST, &c, &post, NULL));
    EXPECT_OK(can(&mod, BOF_CAN_MODERATE_COMMUNITY, &c, NULL, NULL));
    EXPECT_INT(can(&user, BOF_CAN_MODERATE_COMMUNITY, &c, NULL, NULL),
               BOF_ERR_NOT_A_MODERATOR);
    EXPECT_INT(can(&user, BOF_CAN_CREATE_POST, NULL, NULL, &why),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    EXPECT_INT(why, BOF_DENIED_NO_COMMUNITY);

    c.hidden = 1;
    EXPECT_INT(can(&user, BOF_CAN_CREATE_POST, &c, NULL, &why),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    EXPECT_INT(why, BOF_DENIED_HIDDEN);
    EXPECT_OK(can(&mod, BOF_CAN_CREATE_POST, &c, NULL, NULL));
    EXPECT_INT(bof_bbs_is_open(&c), 0);
    c.hidden = 0;
    post.bbs_modes = BOF_POST_FLAG_HIDDEN;
    EXPECT_INT(can(&user, BOF_CAN_CREATE_COMMENT, &c, &post, NULL),
               BOF_ERR_LOCKED);

    // The rest is for admins; what is not known is for nobody.
    for (int a = -1; a <= BOF_NUM_ABILITIES + 1; a++) {
        const int known = a > BOF_CAN_NOTHING && a < BOF_NUM_ABILITIES;
        EXPECT_INT(*bof_ability_name((bof_ability_t)a) != '\0', known);
        if (a > BOF_CAN_EDIT_COMMUNITY && known &&
            a != BOF_CAN_ADD_MOD_TO_COMMUNITY && a != BOF_CAN_BBS_ANNOUNCE &&
            a != BOF_CAN_CREATE_PRIVATE_MESSAGE &&
            a != BOF_CAN_CREATE_GROUP_PRIVATE_MESSAGE &&
            a != BOF_CAN_BBS_VOTE_POLL &&
            a != BOF_CAN_BBS_SIGN_PETITION) {
            EXPECT_OK(can(&admin, (bof_ability_t)a, &c, NULL, NULL));
            EXPECT(can(&mod, (bof_ability_t)a, &c, NULL, NULL) != BOF_OK);
        }
        if (!known)
            EXPECT(can(&admin, (bof_ability_t)a, &c, &post, NULL) != BOF_OK);
    }
    // Nor are there permissions to change.
    bof_bbs_change_person_t ban = { .person.name = "tester",
                                    .action = BOF_PERSON_BAN };
    EXPECT_INT(bof_bbs_change_person(NULL, &ban, NULL),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    EXPECT_INT(bof_site_set_perms(NULL, NULL, NULL),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    // Nor does the site let anyone do what is not known.
    bof_site_set(NULL);
    const bof_person_t sysop = { .id = 1, .admin = 1, .bbs_perms = ~0u };
    EXPECT(can(&sysop, BOF_CAN_NOTHING, &c, &post, NULL) != BOF_OK);
    EXPECT(can(&sysop, BOF_NUM_ABILITIES, &c, &post, NULL) != BOF_OK);
}

static bof_error_t
cannot_tell(const bof_actor_t *actor GCC_UNUSED,
            bof_ability_t ability GCC_UNUSED,
            const bof_target_t *target GCC_UNUSED, bof_denial_t *why GCC_UNUSED)
{
    return (bof_error_t)-1;
}

static int asked, answer;

static int
get_field(const bof_field_key_t *key GCC_UNUSED, char **text GCC_UNUSED)
{
    asked++;
    return answer;
}

static int
set_field(const bof_field_key_t *key GCC_UNUSED,
          const char *text GCC_UNUSED)
{
    asked++;
    return answer;
}

static int
field_updated_at(const bof_field_key_t *key GCC_UNUSED,
                 int64_t *at GCC_UNUSED)
{
    asked++;
    return answer;
}

static int64_t
no_expires(const char *username GCC_UNUSED, const char *community GCC_UNUSED)
{
    return -1;
}

static void
test_provider_fails(void)
{
    static const bof_site_ops_t ops = {
        .get_field = get_field, .set_field = set_field,
        .field_updated_at = field_updated_at, .ban_expires = no_expires,
    };
    bof_bbs_post_tag_name_t types[BOF_BBS_MAX_POST_TAGS];
    bof_actor_t actor = { .name = "boss" };
    char *text;
    int64_t at;

    bof_site_set(&ops);
    answer = BOF_SITE_FAILED;
    stash_asked = 0;
    // Not the defaults: neither open nor with no names reserved.
    for (size_t i = 0; i < ARRAY_SIZE(fields); i++) {
        bof_field_t f = fields[i].field;
        EXPECT_INT(bof_get_field(f, BOARD, 0, &text), BOF_ERR_UNKNOWN);
        EXPECT_INT(bof_field_updated_at(f, BOARD, 0, &at), BOF_ERR_UNKNOWN);
        EXPECT_INT(bof_set_field(f, BOARD, 0, "x", NULL),
                   BOF_ERR_COULDNT_UPDATE_COMMUNITY);
    }
    EXPECT_INT(asked, 3 * BOF_NUM_FIELDS);
    EXPECT_INT(stash_asked, 0);
    EXPECT_INT(bof_registration_open(), -1);
    EXPECT_INT(bof_bbs_check_new_name("badname", NULL), BOF_ERR_UNKNOWN);
    EXPECT_INT(bof_bbs_get_post_tags(BOARD, types), -1);
    int id, approved;
    bof_bbs_account_t a = { .name = "badname" };
    EXPECT_INT(bof_bbs_create_account(&actor, &a, "1.2.3.4", &id, &approved),
               BOF_ERR_UNKNOWN);

    // Nobody posts where it is not known whether they are banned.
    bof_person_t p = { .id = 1, .name = "tester" };
    bof_community_t c = { .name = BOARD };
    bof_denial_t why;
    EXPECT_INT(bof_person_can(&p, BOF_CAN_CREATE_POST, &c, &why), BOF_ERR_UNKNOWN);

    // Nor does anyone do what the site cannot tell.
    bof_site_ops_t broken = ops;
    broken.can = cannot_tell;
    bof_site_set(&broken);
    p.admin = 1;
    EXPECT_INT(bof_person_can(&p, BOF_CAN_SEE_COMMUNITY, &c, NULL),
               BOF_ERR_UNKNOWN);
    bof_site_set(&ops);

    // One that does not keep a field leaves it to bof.
    answer = BOF_SITE_NOT_KEPT;
    expect_defaults();
    bof_site_set(NULL);
}

int
main(void)
{
    char dir[] = "/tmp/bof_test_XXXXXX", cmd[64];

    if (!mkdtemp(dir) || chdir(dir) != 0)
        return 1;
    mkdir("home", 0755);
    mkdir("home/t", 0755);
    mkdir("boards", 0755);
    mkdir("boards/A", 0755);
    mkdir(BDIR, 0755);
    mkdir("etc", 0755);
    mkdir("log", 0755);
    person_svc_set_socket("/nonexistent/person.svc.sock");
    bof_community_set(&bof_community_files, NULL);
    stashsvc_set_socket(STASH_SOCK);
    fake_svc_start(STASH_SOCK, stash_answer);
    RUN(test_bbs_has_all);
    // The BBS keeps them all.
    EXPECT_INT(stash_asked, 0);
    RUN(test_bbs_answers);
    RUN(test_nothing_provided);
    RUN(test_default_rules);
    RUN(test_provider_fails);
    if (chdir("/") == 0) {
        snprintf(cmd, sizeof(cmd), "rm -rf %s", dir);
        if (system(cmd) != 0)
            return 1;
    }
    return bof_test_report();
}
