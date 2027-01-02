// notice.c with the samples of the site, and with what is wrong in them.
#include "bbs.h"
#include "notice.h"

static int failures;
static char path[64];

#define EXPECT(cond)                                                       \
    do {                                                                   \
        if (!(cond)) {                                                     \
            fprintf(stderr, "%s:%d: expected %s\n", __FILE__, __LINE__, #cond); \
            failures++;                                                    \
        }                                                                  \
    } while (0)

static const ticket_t sample = {
    .userid = "BadGuy", .reason = "許功蓋\n{userid}", .result = "罰單一張",
    .details = "a {b}\nc", .time = 1798862400,
};

// What is said of the template text (NULL: it works).
static const char *
wrong(const char *text, bool mail, notice_t *out)
{
    static char err[512];
    FILE *fp = fopen(path, "w");

    fputs(text, fp);
    fclose(fp);
    return notice_from_file(out, path, mail, &sample, err, sizeof(err)) < 0 ?
        err : NULL;
}

static void
test_sample(const char *file, bool mail, const char *police, const char *owner)
{
    ticket_t t = sample;
    notice_t n;

    t.police = police;
    char err[512] = "";

    if (notice_from_file(&n, file, mail, &t, err, sizeof(err)) < 0) {
        fprintf(stderr, "%s\n", err);
        failures++;
        return;
    }
    EXPECT(!strcmp(n.owner, owner) && *n.title);
    EXPECT(!strcmp(n.board, mail ? "" : BN_VIOLATELAW));
    EXPECT(n.text[0] != '#' && strstr(n.body, "BadGuy"));
    // Only the template is filled in, not what it is filled with.
    EXPECT(strstr(n.body, "BadGuy因許功蓋 {userid}行為"));
    EXPECT(police ? !!strstr(n.body, police) : !!strstr(n.body, "\na {b}\nc\n"));
    notice_free(&n);
}

static void
test_wrong(void)
{
#define POST "作者: a (看板: x) 看板: Test\n標題:  t {result} \n\n"
    notice_t n;
    const char *w;
    ticket_t t = sample;
    char err[64];

    EXPECT(!wrong("# {any}\n\n" POST "{ x {userid}\n{details}", false, &n));
    EXPECT(!strcmp(n.board, "Test") && !strcmp(n.owner, "a"));
    EXPECT(!strcmp(n.title, "t 罰單一張"));
    notice_free(&n);
    EXPECT((w = wrong(POST "{user}", false, &n)) && strstr(w, "不認得 {user}"));
    EXPECT((w = wrong(POST "{police}", false, &n)) && !strstr(w, "{police} {"));
    EXPECT((w = wrong("x\n", false, &n)) && strstr(w, "看板"));
    EXPECT((w = wrong("作者: a\n標題: t\n", false, &n)) && strstr(w, "看板"));
    EXPECT((w = wrong("作者: a\n\n", true, &n)) && strstr(w, "標題"));
    EXPECT(wrong("", false, &n) && wrong("# x", false, &n));
    EXPECT(notice_from_file(&n, "/nonexistent", false, &t, err, sizeof(err)) < 0);

    // Nothing was found: no gap for it.
    EXPECT(!wrong(POST "a\n\n{details}\n\nb", false, &n));
    notice_free(&n);
    t.details = NULL;
    EXPECT(!notice_from_file(&n, path, false, &t, err, sizeof(err)));
    EXPECT(!strcmp(n.body, "a\n\nb"));
    notice_free(&n);
}

// Without a template it is only logged.
static void
test_missing(void)
{
    char dir[] = "/tmp/noticeXXXXXX";
    notice_t n;

    if (!mkdtemp(dir) || chdir(dir) != 0 || mkdir("log", 0755) != 0)
        abort();
    EXPECT(notice_or_log(&n, "etc/x", false, &sample) < 0 && !n.text);
    EXPECT(dashs("log/notice.log") > 0);
    unlink("log/notice.log");
    rmdir("log");
    if (chdir("/") != 0 || rmdir(dir) != 0)
        failures++;
}

int
main(void)
{
    SNPRINTF(path, "/tmp/test_notice.%d", (int)getpid());
    test_sample("../../sample/" FN_SYSTEM_TICKET_POST, false, NULL, OWNER_COURT);
    test_sample("../../sample/" FN_SYSTEM_TICKET_MAIL, true, NULL, OWNER_NOTICE);
    test_sample("../../sample/" FN_POLICE_TICKET_POST, false, NAME_POLICE, OWNER_COURT);
    test_sample("../../sample/" FN_POLICE_TICKET_MAIL, true, NAME_POLICE, OWNER_NOTICE);
    test_wrong();
    unlink(path);
    test_missing();
    if (!failures)
        puts("notice: ok");
    return failures != 0;
}
