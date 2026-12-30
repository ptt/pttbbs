/*
 * Tests of the C side of bof.svc (../bbs/), with the files backends and
 * without the services: the Makefile wraps the calls to stat.svc and
 * mailbox.svc. ASCII only, as the headers of the BBS are in Big5.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <chungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "mailbox_svc.h"
#include "../../../bof/tests/bof_test.h"
#include "../../../bof/tests/records.h"
#include "../bbs/shim.h"

int bof_test_failures;

#define BOARD "Test"
#define BDIR "boards/T/" BOARD
#define ZHONG "\xe4\xb8\xad"
#define QUOTA_ERROR "bbs_mail_quota_exceeded"

#define EXPECT_ERR(call, name) EXPECT_STR(shim_error_name(call), name)

// --------------------------------------------------------------------------
// Accounts

static bof_bbs_account_t accounts[8];
static int naccounts;

static int
find_account(const char *userid)
{
    for (int i = 0; i < naccounts; i++)
        if (!strcasecmp(accounts[i].name, userid))
            return accounts[i].id;
    return 0;
}

static int
get_account(int id, bof_bbs_account_t *out)
{
    if (id < 1 || id > naccounts)
        return -1;
    *out = accounts[id - 1];
    return 0;
}

static const bof_accounts_ops_t accounts_ops = { find_account, get_account };

static void
add_account(const char *userid, uint32_t perms, int numlogindays)
{
    bof_bbs_account_t *u = &accounts[naccounts++];

    strlcpy(u->name, userid, sizeof(u->name));
    u->id = naccounts;
    u->published_at = 1000000000 + naccounts;
    u->bbs_perms = PERM_BASIC | PERM_ACCEPTED | PERM_READMAIL | perms;
    u->bbs_counters.numlogindays = numlogindays;
}

// --------------------------------------------------------------------------
// stat.svc and mailbox.svc

static struct {
    int down, sent, gets, adds;
} stat_svc;

int
__wrap_StatGetUserDailyMail(const char *userid GCC_UNUSED)
{
    stat_svc.gets++;
    return stat_svc.down ? -1 : stat_svc.sent;
}

int
__wrap_StatAddUserDailyMail(const char *userid GCC_UNUSED, int count)
{
    stat_svc.adds++;
    return stat_svc.down ? -1 : (stat_svc.sent += count);
}

static int64_t money_left;

int
__wrap_person_svc_money(uint32_t id GCC_UNUSED, int64_t *balance)
{
    *balance = money_left;
    return 0;
}

static struct {
    int calls;
    char subject[256], rcpt[80];
} mailer;

int
__wrap_mail_internet(const char *path, const char *title, const char *rcpt,
                     const char *from GCC_UNUSED)
{
    EXPECT(dashs(path) > 0);
    mailer.calls++;
    strlcpy(mailer.subject, title, sizeof(mailer.subject));
    strlcpy(mailer.rcpt, rcpt, sizeof(mailer.rcpt));
    return 0;
}

static struct {
    int calls, deny;
    time_t mtime;
} activity;

int
__wrap_activity_forward(const char *userid GCC_UNUSED, int32_t token GCC_UNUSED,
                        const char *ip GCC_UNUSED, uint32_t code GCC_UNUSED,
                        int exempt GCC_UNUSED, int bid GCC_UNUSED,
                        const char *file GCC_UNUSED, int kind GCC_UNUSED,
                        const char *address GCC_UNUSED,
                        const char *via GCC_UNUSED, time_t mtime,
                        char *msg GCC_UNUSED, size_t sz GCC_UNUSED)
{
    activity.calls++;
    activity.mtime = mtime;
    return activity.deny;
}

static struct {
    int calls;
    content_verdict_t say;
    char path[256], text[1024], title[256], target[16];
    unsigned flags;
    int extra;
} filter;

int
__wrap_content_filter(int kind, const char *userid GCC_UNUSED,
                      const char *ip GCC_UNUSED, const char *board GCC_UNUSED,
                      const char *target, unsigned flags, int extra,
                      const char *path, const char *title,
                      const char *text GCC_UNUSED, size_t text_len GCC_UNUSED,
                      int timeout_ms GCC_UNUSED, content_verdict_t *v)
{
    FILE *fp = fopen(path, "r");

    EXPECT_INT(kind, CONTENT_KIND_MAIL);
    filter.calls++;
    filter.flags = flags;
    filter.extra = extra;
    strlcpy(filter.path, path, sizeof(filter.path));
    strlcpy(filter.title, title, sizeof(filter.title));
    strlcpy(filter.target, target, sizeof(filter.target));
    if (fp) {
        filter.text[fread(filter.text, 1, sizeof(filter.text) - 1, fp)] = '\0';
        fclose(fp);
    }
    *v = filter.say;
    return 1;
}

static char svc_title[BOF_POST_NAME_SIZE];

int
__wrap_mailbox_create(const char *mailbox GCC_UNUSED,
                      const char *creator GCC_UNUSED,
                      const char *recipient GCC_UNUSED,
                      const bof_post_t *header, const void *content GCC_UNUSED,
                      size_t len GCC_UNUSED,
                      const char *copy_mailbox GCC_UNUSED,
                      const char *copy_file GCC_UNUSED, mail_entry_t *out)
{
    strlcpy(svc_title, header->name, sizeof(svc_title));
    memset(out, 0, sizeof(*out));
    strlcpy(out->header.bbs_post_file, "M.1.A.001",
            sizeof(out->header.bbs_post_file));
    return 0;
}

// --------------------------------------------------------------------------
// The rules, which are in Go: here they allow all, or nothing.

void shim_use_verdicts(void);

static void
judge(const char *user, const char *board, const shim_key_t *post,
      const char *to, int allowed)
{
    shim_facts_t facts;
    shim_verdicts_t v;

    shim_facts(user, board, 0, post, to, &facts);
    memset(&v, 0, sizeof(v));
    if (!allowed)
        memset(v.err, BOF_ERR_BBS_NOT_ALLOWED, sizeof(v.err));
    shim_judge(&v, &v, SHIM_ROLE_STAFF);
}

// --------------------------------------------------------------------------
// Mails

static int
nmails(const char *mailbox)
{
    char dir[PATHLEN];

    sethomedir(dir, mailbox);
    return get_num_records(dir, sizeof(fileheader_t));
}

static int
send_mail(const char *from, const char *to, int sent_today)
{
    shim_mail_t out;

    memset(&stat_svc, 0, sizeof(stat_svc));
    stat_svc.sent = sent_today;
    judge(from, NULL, NULL, to, 1);
    return shim_send_mail(from, "127.0.0.1", to, "hi", "(copy) hi", "text",
                          &out);
}

static void
test_mail_quota(void)
{
    // The last free one; the copy does not count.
    EXPECT_ERR(send_mail("alice", "bob", 224), "ok");
    EXPECT_INT(stat_svc.sent, 225);
    EXPECT_INT(stat_svc.gets, 1);
    EXPECT_INT(stat_svc.adds, 1);
    EXPECT_INT(nmails("bob"), 1);
    EXPECT_INT(nmails("alice"), 1);

    EXPECT_ERR(send_mail("alice", "bob", 225), QUOTA_ERROR);
    EXPECT_INT(stat_svc.adds, 0);
    EXPECT_INT(nmails("bob"), 1);
    EXPECT_INT(nmails("alice"), 1);

    // New accounts have less.
    EXPECT_ERR(send_mail("newbie", "bob", 49), "ok");
    EXPECT_ERR(send_mail("newbie", "bob", 50), QUOTA_ERROR);
    EXPECT_INT(nmails("bob"), 2);
}

static void
test_mail_quota_exempt(void)
{
    // To oneself: neither checked nor counted.
    EXPECT_ERR(send_mail("alice", "Alice", 225), "ok");
    EXPECT_INT(stat_svc.gets + stat_svc.adds, 0);

    // Who is exempt is still counted, as mbbsd does.
    EXPECT_ERR(send_mail("bm", "bob", 225), "ok");
    EXPECT_INT(stat_svc.sent, 226);
    EXPECT_ERR(send_mail("host", "bob", 225), QUOTA_ERROR);
    fclose(fopen("home/h/host/" FN_MAIL_QUOTA_EXEMPT, "w"));
    EXPECT_ERR(send_mail("host", "bob", 225), "ok");
    EXPECT_INT(stat_svc.sent, 226);
}

static void
test_mail_quota_failures(void)
{
    // Not sent, not counted: no home to put it in.
    EXPECT_ERR(send_mail("alice", "zed", 0), "couldnt_create_private_message");
    EXPECT_INT(stat_svc.adds, 0);
    // Why it cannot be sent at all comes before the quota.
    EXPECT_ERR(send_mail("alice", "nobody", 225), "couldnt_find_person");
    EXPECT_INT(stat_svc.gets, 0);

    // Without stat.svc mails are free, as in mbbsd.
    shim_mail_t out;
    memset(&stat_svc, 0, sizeof(stat_svc));
    stat_svc.down = 1;
    judge("alice", NULL, NULL, "bob", 1);
    EXPECT_ERR(shim_send_mail("alice", "127.0.0.1", "bob", "hi", "", "text",
                              &out), "ok");
}

// n characters of 3 bytes, after prefix.
static const char *
chinese(const char *prefix, int n)
{
    static char buf[1024];

    strlcpy(buf, prefix, sizeof(buf));
    while (n-- > 0)
        strlcat(buf, ZHONG, sizeof(buf));
    return buf;
}

static void
test_mailbox_svc_title(void)
{
    char title[1024];
    shim_mail_t out;

    // mailbox.svc refuses what is not UTF-8.
    memset(&stat_svc, 0, sizeof(stat_svc));
    strlcpy(title, chinese("", 60), sizeof(title));
    bof_mailbox_set(&bof_mailbox_svc, NULL);
    judge("alice", NULL, NULL, "bob", 1);
    EXPECT_ERR(shim_send_mail("alice", "127.0.0.1", "bob", title, "", "text",
                              &out), "ok");
    bof_mailbox_set(&bof_mailbox_files, NULL);
    EXPECT_STR(svc_title, chinese("", (BOF_POST_NAME_SIZE - 1) / 3));
}

static void
put(const char *path, const char *text)
{
    FILE *fp = fopen(path, "w");
    fputs(text, fp);
    fclose(fp);
}

static void
test_mail_recipient(void)
{
    char name[16];
#define ASK(to, allowed) \
    (judge("alice", NULL, NULL, to, allowed), \
     shim_mail_recipient("alice", to, name, sizeof(name)))

    EXPECT_ERR(ASK("BOB", 1), "ok");
    EXPECT_STR(name, "bob");
    EXPECT_ERR(ASK("bob", 0), "bbs_not_allowed");
    EXPECT_ERR(ASK("nobody", 1), "couldnt_find_person");
    put("home/b/bob/" FN_REJECT, "alice\n");
    EXPECT_ERR(ASK("bob", 1), "bbs_recipient_rejected");
    put("home/b/bob/" FN_OVERRIDES, "alice\n");
    EXPECT_ERR(ASK("bob", 1), "ok");
    unlink("home/b/bob/" FN_REJECT);
    unlink("home/b/bob/" FN_OVERRIDES);

    // zed has no home, so its list may be made anywhere: many mails.
    mkdir("home/z", 0755);
    mkdir("home/z/zed", 0755);
    put("home/z/zed/.DIR", "");
    EXPECT_INT(truncate("home/z/zed/.DIR", sizeof(fileheader_t) *
                        (off_t)MAX_KEEPMAIL * MAILBOX_RECV_FACTOR), 0);
    EXPECT_ERR(ASK("zed", 1), "ok");
    EXPECT_INT(truncate("home/z/zed/.DIR", sizeof(fileheader_t) *
                        ((off_t)MAX_KEEPMAIL * MAILBOX_RECV_FACTOR + 1)), 0);
    EXPECT_ERR(ASK("zed", 1), "bbs_mailbox_full");
    shim_mail_t m;
    memset(&stat_svc, 0, sizeof(stat_svc));
    judge("alice", NULL, NULL, "zed", 1);
    EXPECT_ERR(shim_send_mail("alice", "", "zed", "t", "", "text", &m),
               "bbs_mailbox_full");
#undef ASK
}

static void
test_group_quota(void)
{
    shim_mail_quota_t q;

    memset(&stat_svc, 0, sizeof(stat_svc));
    stat_svc.sent = 220;
    money_left = 7;
    EXPECT_ERR(shim_mail_quota("alice", 5, &q), "ok");
    EXPECT(q.free == 5 && !q.exempt && q.money == 0);
    EXPECT_ERR(shim_mail_quota("alice", 6, &q), "ok");
    EXPECT(q.free == 5 && q.fee == 5 && q.money == 7);
    EXPECT_ERR(shim_mail_quota("bm", 1000, &q), "ok");
    EXPECT_INT(q.exempt, 1);
    stat_svc.sent = 300;
    EXPECT_ERR(shim_mail_quota("alice", 1, &q), "ok");
    EXPECT_INT(q.free, 0);
    EXPECT_ERR(shim_count_mails("alice", 3), "ok");
    EXPECT_INT(stat_svc.sent, 303);
}

static void
test_deliver_mail(void)
{
    shim_mail_t first, second, copy;
    const int bobs = nmails("bob"), hosts = nmails("host");
    char path[PATHLEN], text[2048] = "";
    FILE *fp;

    EXPECT_ERR(shim_deliver_mail("alice", "127.0.0.1", "bob", "to many",
                                 "raw text\n", 1, "", "", &first), "ok");
    EXPECT_ERR(shim_deliver_mail("alice", "127.0.0.1", "host", "to many", "", 1,
                                 "bob", first.file, &second), "ok");
    EXPECT_INT(nmails("bob"), bobs + 1);
    EXPECT_INT(nmails("host"), hosts + 1);
    EXPECT_STR(second.owner, "alice");
    sethomefile(path, "host", second.file);
    if ((fp = fopen(path, "r"))) {
        text[fread(text, 1, sizeof(text) - 1, fp)] = '\0';
        fclose(fp);
    }
    EXPECT_STR(text, "raw text\n");

    // Kept as the copy of a mail to one: from oneself.
    EXPECT_ERR(shim_copy_mail("alice", "127.0.0.1", "to many", "bob",
                              first.file, &copy), "ok");
    EXPECT_STR(copy.owner, "alice");
}

static void
test_filter(void)
{
    shim_draft_t d;
    content_verdict_t v;
    shim_verdict_t out;

    EXPECT_ERR(shim_draft_mail("alice", "127.0.0.1", "bob", ZHONG, "text " ZHONG,
                               1, 7, &d), "ok");
    filter.say = (content_verdict_t){ .deny = 1,
        .penalty = CONTENT_PENALTY_BAN, .reason = "\xa4\xa4" };
    shim_filter(&d, "127.0.0.1", &v);
    EXPECT_INT(filter.calls, 1);
    EXPECT_STR(filter.title, "\xa4\xa4");
    EXPECT_STR(filter.target, "bob");
    EXPECT_INT(filter.extra, 7);
    EXPECT(filter.flags & CONTENT_F_MULTI);
    // What content.svc takes, and as the editor of mbbsd saves it.
    EXPECT(strncmp(filter.path, "home/a/alice/", 13) == 0);
    EXPECT(strstr(filter.text, "text \xa4\xa4") != NULL);
    EXPECT(strstr(filter.text, "127.0.0.1") != NULL);

    shim_end_draft(&d, "127.0.0.1", &v, &out);
    EXPECT(out.deny && out.ban);
    EXPECT_STR(out.reason, ZHONG);
    EXPECT(!dashf(d.path));
}

static void
test_forward(void)
{
    static const char fwd[] = "home/b/bob/" FN_FORWARD;
    shim_mail_t m;
    shim_forward_t f;
    char path[PATHLEN];

    EXPECT_ERR(shim_deliver_mail("alice", "127.0.0.1", "bob", "t", "text\n", 1,
                                 "", "", &m), "ok");
    EXPECT_ERR(shim_find_forward("alice", "bob", m.file, &f), "ok");
    EXPECT_STR(f.address, "");

    // Not one of this BBS, which is taken away.
    put(fwd, "alice." BBSUSER "@" MYHOSTNAME "\n");
    EXPECT_ERR(shim_find_forward("alice", "bob", m.file, &f), "ok");
    EXPECT_STR(f.address, "");
    EXPECT(!dashf(fwd));

    put(fwd, "bob@example.com\n");
    EXPECT_ERR(shim_find_forward("alice", "BOB", m.file, &f), "ok");
    EXPECT_STR(f.address, "bob@example.com");
    shim_forward(&f, "127.0.0.1", m.file, "t");
    EXPECT_INT(mailer.calls, 1);
    EXPECT_STR(mailer.rcpt, "bob@example.com");
    EXPECT(strstr(mailer.subject, " t") != NULL);
    sethomefile(path, "bob", m.file);
    EXPECT(activity.mtime == dasht(path));
    EXPECT_ERR(shim_find_forward("alice", "bob", m.file, &f), "ok");
    activity.deny = 1;
    shim_forward(&f, "127.0.0.1", m.file, "t");
    EXPECT_INT(activity.calls, 2);
    EXPECT_INT(mailer.calls, 1);
    unlink(fwd);
}

// --------------------------------------------------------------------------
// Posts

static void
expect_left(const char *title, const char *reason, const char *want)
{
    static int n;
    shim_key_t k = { 0 };
    shim_gone_t gone;
    bof_post_t fh = { 0 };
    char path[PATHLEN];
    FILE *fp;

    snprintf(fh.bbs_post_file, sizeof(fh.bbs_post_file), "M.170000000%d.A.001",
             ++n);
    strlcpy(fh.creator_name, "bob", sizeof(fh.creator_name));
    strlcpy(fh.name, "a post", sizeof(fh.name));
    snprintf(path, sizeof(path), BDIR "/%s", fh.bbs_post_file);
    fp = fopen(path, "w");
    fputs("text\n", fp);
    fclose(fp);
    fp = fopen(BDIR "/" FN_DIR, "w");
    write_records(fp, &fh, 1);
    fclose(fp);

    strlcpy(k.board, BOARD, sizeof(k.board));
    strlcpy(k.file, fh.bbs_post_file, sizeof(k.file));
    judge("sysop", NULL, &k, NULL, 1);
    EXPECT_ERR(shim_remove_post("sysop", "127.0.0.1", &k, 1, 0, title, reason,
                                &gone), "ok");
    fp = fopen(BDIR "/" FN_DIR, "r");
    EXPECT_INT(read_records(fp, &fh, 1), 1);
    fclose(fp);
    EXPECT_STR(fh.name, want);
}

static void
test_removed_title(void)
{
    char want[256], title[256];
    const char *left = STR_SAFEREMOVE_TITLE " <bob>: ";

    // TTLEN is in the encoding of the files: 32 characters of Big5.
    strlcpy(title, chinese("", TTLEN / 2), sizeof(title));
    expect_left(title, "", title);
    expect_left(chinese("", 60), "", title);
    strlcpy(want, chinese("a", TTLEN / 2 - 1), sizeof(want));
    expect_left(chinese("a", 60), "", want);

    // A dual-color character stays one.
    strlcpy(title, chinese("\x1b[66;1;31m", TTLEN / 2 - 6), sizeof(title));
    expect_left(title, "", title);

    // The default, with the reason.
    int cols = strlen(TEMP_UTF8_TO_STORAGE_SZ(128, left));
    strlcpy(want, chinese(left, (TTLEN - cols) / 2), sizeof(want));
    expect_left("", chinese("", 60), want);
}

// Verdicts are good for the person and what they were about, once.
static void
test_verdicts(void)
{
    shim_mail_t out;
    shim_board_t b;
    shim_facts_t facts;
    const shim_key_t none = { .board = BOARD, .file = "M.1.A.001" };

    memset(&stat_svc, 0, sizeof(stat_svc));
#define SEND(from, to) shim_send_mail(from, "127.0.0.1", to, "hi", "", "text", &out)
    judge("alice", NULL, NULL, "bob", 0);
    EXPECT_ERR(SEND("alice", "bob"), "bbs_not_allowed");
    judge("alice", NULL, NULL, "bob", 1);
    EXPECT_ERR(SEND("alice", "bob"), "ok");
    EXPECT_ERR(SEND("alice", "host"), "bbs_not_allowed");
    EXPECT_ERR(SEND("sysop", "bob"), "bbs_not_allowed");
    shim_done();
    EXPECT_ERR(SEND("alice", "bob"), "bbs_not_allowed");
#undef SEND

    judge("alice", BOARD, NULL, NULL, 1);
    EXPECT_ERR(shim_board("alice", BOARD, &b), "ok");
    EXPECT_INT(b.can_moderate, 1);
    judge("alice", NULL, NULL, NULL, 1);
    EXPECT_ERR(shim_board("alice", BOARD, &b), "bbs_not_allowed");

    // What is not there is told by the call, not here.
    shim_facts("nobody", "NoBoard", 0, NULL, "nobody", &facts);
    EXPECT(!facts.id && !facts.board && !facts.to_id);
    shim_facts("alice", NULL, 0, &none, NULL, &facts);
    EXPECT(facts.board == 1 && !facts.has_post);
    shim_done();
}

// --------------------------------------------------------------------------

static void
setup(char *dir)
{
    static const char * const dirs[] = {
        "home", "home/a", "home/b", "home/h", "home/h/host", "home/n", "tmp",
        "boards", "boards/T", BDIR,
    };

    if (!mkdtemp(dir) || chdir(dir) != 0) {
        perror("setup");
        exit(1);
    }
    for (size_t i = 0; i < ARRAY_SIZE(dirs); i++)
        mkdir(dirs[i], 0755);

    if (!(SHM = calloc(1, sizeof(SHM_t))))
        exit(1);
    bcache = SHM->bcache;
    strlcpy(bcache[0].brdname, BOARD, sizeof(bcache[0].brdname));
    SHM->Bnumber = 1;

    shim_use_verdicts();
    bof_mailbox_set(&bof_mailbox_files, NULL);
    bof_accounts_set(&accounts_ops);
    person_svc_set_socket("/nonexistent/person.svc.sock");
    add_account("alice", 0, 100);
    add_account("bob", 0, 100);
    add_account("newbie", 0, NEW_ACCOUNT_LOGINDAYS - 1);
    add_account("bm", PERM_BM, 100);
    add_account("host", 0, 100);
    add_account("zed", 0, 100);
    add_account("sysop", PERM_SYSOP, 100);
}

int
main(void)
{
    char dir[] = "/tmp/bof_test_shim.XXXXXX", cmd[PATHLEN];

    setup(dir);
    RUN(test_mail_quota);
    RUN(test_mail_quota_exempt);
    RUN(test_mail_quota_failures);
    RUN(test_mailbox_svc_title);
    RUN(test_mail_recipient);
    RUN(test_group_quota);
    RUN(test_deliver_mail);
    RUN(test_filter);
    RUN(test_forward);
    RUN(test_removed_title);
    RUN(test_verdicts);
    free(SHM);
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", dir);
    return bof_test_report();
}
