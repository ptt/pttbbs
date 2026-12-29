// svcmsg.c against a server that gives canned replies, and svcjson.c.
#include "bbs.h"
#include "svcjson.h"
#include "svcmsg.h"

#include <sys/socket.h>
#include <sys/un.h>
#include <sys/wait.h>

static int failures;
static char path[64];

#define EXPECT(cond)                                                       \
    do {                                                                   \
        if (!(cond)) {                                                     \
            fprintf(stderr, "%s:%d: expected %s\n", __FILE__, __LINE__, #cond); \
            failures++;                                                    \
        }                                                                  \
    } while (0)

// Sends req to a server that wants want and answers with sz bytes of answer.
static int
talk(svcmsg_t *req, const char *want, const char *answer, size_t sz,
     char *head, svcmsg_t *reply)
{
    struct sockaddr_un sa = { .sun_family = AF_UNIX };
    int s = socket(AF_UNIX, SOCK_STREAM, 0), status, r;
    pid_t pid;

    unlink(path);
    strlcpy(sa.sun_path, path, sizeof(sa.sun_path));
    if (bind(s, (struct sockaddr *)&sa, sizeof(sa)) < 0 || listen(s, 1) < 0)
        abort();
    if ((pid = fork()) == 0) {
        char buf[1024];
        size_t n = 0, len = strlen(want);
        int c = accept(s, NULL, NULL);
        ssize_t k;
        while (n < len && (k = read(c, buf + n, sizeof(buf) - n)) > 0)
            n += k;
        if (write(c, answer, sz) != (ssize_t)sz)
            _exit(2);
        close(c);
        _exit(n == len && memcmp(buf, want, n) == 0 ? 0 : 1);
    }
    close(s);
    r = svcmsg_call(path, "CMD", req, head, 8, reply, 2000);
    waitpid(pid, &status, 0);
    EXPECT(WIFEXITED(status) && WEXITSTATUS(status) == 0);
    unlink(path);
    return r;
}

static int
str_is(const char *value, const char *want)
{
    size_t len;
    char *s = svcjson_str(value, &len);
    int r = s && len == strlen(want) && strcmp(s, want) == 0;

    free(s);
    return r;
}

static void
test_json(void)
{
    static const char js[] =
        "{ \"a\\\"\":\"}\",\"n\":-5000000000, \"u\":18446744073709551615,"
        "\"t\":true,\"f\":false,\"z\":null,\"o\":{\"n\":7,\"l\":[[1],{}]},"
        "\"l\":[ 1 , [2,3],\"a,]\", {\"x\":4}],\"e\":[],"
        "\"s\":\"q\\\"\\\\\\/\\n\\u001b[m\\u4e2d\\ud83d\\ude00\\ud800\\u0000\"}";
    static const char * const bad[] = {
        "", "[", "[]", "{", "{}", "{\"k\"", "{\"k\":", "{\"k\":\"x", "{\"k\":\"\\",
        "{\"k\":[1", "{\"k\":]}", "{\"k\" 1}", "{\"a\":1 \"k\":1}", "{\"k\":,}",
    };
    const char *v, *l = svcjson_get(js, "l");

    EXPECT(svcjson_int(svcjson_get(js, "n")) == -5000000000);
    EXPECT(svcjson_uint(svcjson_get(js, "u")) == UINT64_MAX);
    EXPECT(svcjson_int(svcjson_get(js, "t")) == 1 &&
           svcjson_int(svcjson_get(js, "f")) == 0 &&
           svcjson_int(svcjson_get(js, "z")) == 0);
    EXPECT(svcjson_int(svcjson_get(svcjson_get(js, "o"), "n")) == 7);
    EXPECT(!svcjson_get(js, "x") && !svcjson_get(l, "x") && !svcjson_get(NULL, "x"));
    EXPECT(svcjson_int(v = svcjson_first(l)) == 1);
    v = svcjson_next(v);
    EXPECT(svcjson_int(svcjson_next(svcjson_first(v))) == 3);
    EXPECT(str_is(v = svcjson_next(v), "a,]"));
    EXPECT(svcjson_int(svcjson_get(v = svcjson_next(v), "x")) == 4);
    EXPECT(!svcjson_next(v) && !svcjson_next(NULL));
    EXPECT(!svcjson_first(svcjson_get(js, "e")) && !svcjson_first(js));
    EXPECT(str_is(svcjson_get(js, "s"),
                  "q\"\\/\n\x1b[m\xe4\xb8\xad\xf0\x9f\x98\x80??"));
    EXPECT(str_is(NULL, "") && str_is("7", "") && str_is("\"", "") && str_is("\"\"", ""));
    for (size_t i = 0; i < ARRAY_SIZE(bad); i++)
        if (svcjson_get(bad[i], "k")) {
            fprintf(stderr, "taken as good: %s\n", bad[i]);
            failures++;
        }
}

int
main(void)
{
    static const char good[] = "OK 31\nbin 3\n\0\n\1\nn 2\n-5\na 0\n\na 4\nlast\n";
    static const char * const bad[] = {
        "", "OK\n", "OK x\n", "OK 5\nab", "TOOLONGAHEAD 0\n", "OK 99999999\n",
        "OK 3\nabc", "OK 4\na 0\n", "OK 6\na 9\nb\n", "OK 6\na 1\nbc",
        "OK 7\na -1\nb\n", "OK 28\na 99999999999999999999999\nb\n",
    };
    svcmsg_t m = { 0 }, r;
    char head[8];
    const char *v, *k;
    size_t len, pos = 0;

    test_json();
    snprintf(path, sizeof(path), "/tmp/test_svcmsg.%d", (int)getpid());
    svcmsg_add(&m, "b", "\n x", 3);
    svcmsg_add_str(&m, "e", "");
    svcmsg_add_int(&m, "i", 5000000000);
    EXPECT(talk(&m, "CMD 29\nb 3\n\n x\ne 0\n\ni 10\n5000000000\n", good,
                sizeof(good) - 1, head, &r) == 0);
    EXPECT(m.buf == NULL && strcmp(head, "OK") == 0);
    v = svcmsg_get(&r, "bin", &len);
    EXPECT(v && len == 3 && memcmp(v, "\0\n\1", 4) == 0);
    EXPECT(svcmsg_get_int(&r, "n", 0) == -5 && svcmsg_get_int(&r, "x", 7) == 7);
    EXPECT(svcmsg_get_int(&r, "a", 7) == 7 && !svcmsg_get(&r, "x", NULL));
    EXPECT(svcmsg_next(&r, &pos, &k, &len) && strcmp(k, "bin") == 0);
    EXPECT(svcmsg_next(&r, &pos, &k, &len) && strcmp(k, "n") == 0 && len == 2);
    EXPECT(svcmsg_next(&r, &pos, &k, &len) && strcmp(k, "a") == 0 && len == 0);
    v = svcmsg_next(&r, &pos, &k, &len);
    EXPECT(v && strcmp(v, "last") == 0 && !svcmsg_next(&r, &pos, &k, &len));
    svcmsg_free(&r);

    for (size_t i = 0; i < ARRAY_SIZE(bad); i++) {
        if (talk(&m, "CMD 0\n", bad[i], strlen(bad[i]), head, &r) == 0) {
            fprintf(stderr, "taken as good: %s\n", bad[i]);
            failures++;
            svcmsg_free(&r);
        }
    }
    EXPECT(svcmsg_call(path, "CMD", &m, head, 8, &r, 100) < 0);     // no server
    puts(failures ? "FAILED" : "OK");
    return failures != 0;
}
