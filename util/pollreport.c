/*
 * pollreport: posts the reports of the board polls poll.svc has closed
 * (CONFIG_POLL_SVC). poll.svc runs it when polls close; it may also be run
 * by hand:
 *
 *   pollreport [-n]
 *
 * For each closed poll whose report is due it writes the report as mbbsd
 * did for the polls in files, posts it on the board as [皑隔贝], puts it
 * before the board's old results (the file R shows), sets the board's
 * npolls from its polls, and tells poll.svc the report is posted. A report
 * that fails is tried again on the next run. -n prints the reports
 * instead, and changes nothing.
 */
#define _UTIL_C_
#include "bbs.h"
#include "pollsvc.h"

#define MAX_POLL_NR (20)
#define MAX_DUE     (256)

// The userid of a packed local_user, "?" if the account is gone (or is
// another one by now).
static const char *
person_userid(uint64_t person, char *buf, size_t sz)
{
    user_t u;
    userec_t rec;

    _Static_assert(sizeof(u) == sizeof(person), "user_t");
    memcpy(&u, &person, sizeof(u));
    if (u.unum <= 0 || passwd_query(u.unum, &rec) < 0 || !rec.userid[0] ||
        rec.firstlogin != u.firstlogin)
        strlcpy(buf, "?", sz);
    else
        strlcpy(buf, rec.userid, sz);
    return buf;
}

// The 1-based position of an option.
static int
option_number(const pollsvc_poll_t *p, int64_t id)
{
    for (int i = 0; i < p->noptions; i++)
        if (p->options[i].id == id)
            return i + 1;
    return 0;
}

static double
percent(int n, int of)
{
    return of > 0 ? n * 100.0 / of : 0;
}

// Writes the report of a closed poll, as b_result_one() of mbbsd does.
static void
write_report(FILE *fp, const pollsvc_poll_t *p)
{
    char userid[IDLEN + 1];
    time4_t closed = (time4_t)p->closed;
    int i, total = 0;

    for (i = 0; i < p->noptions; i++)
        total += p->options[i].votes;
    fprintf(fp, "%s\n』 щ布嘿: %s\n\n", MSG_SEPARATOR, p->b.title);
    fprintf(fp, "%s\n』 щ布いゎ: %s\n\n\n』 布匡肈ヘ磞瓃:\n\n",
            MSG_SEPARATOR, Cdate(&closed));
    fputs(p->body, fp);
    fprintf(fp, "\n』щ布挡狦:(Τ %d щ布,–程щ %d 布)\n",
            p->voters, p->b.max_choices);
    fprintf(fp, "    匡    兜                                   羆布计  眔布瞯  眔布だガ\n");
    for (i = 0; i < p->noptions; i++)
        fprintf(fp, "    %-42s %3d 布 %6.2f%%  %6.2f%%\n", p->options[i].text,
                p->options[i].votes, percent(p->options[i].votes, p->voters),
                percent(p->options[i].votes, total));

    fprintf(fp, "%s\n』 ㄏノ某\n\n", MSG_SEPARATOR);
    for (i = 0; i < p->ncomments; i++) {
        char *s = p->comments[i].text, *nl;
        fprintf(fp, ANSI_COLOR(36) "〕ㄏノ" ANSI_COLOR(1;36) " %s "
                ANSI_COLOR(;36) "某" ANSI_RESET "\n",
                person_userid(p->comments[i].person, userid, sizeof(userid)));
        for (; *s; s = nl ? nl + 1 : s + strlen(s)) {
            nl = strchr(s, '\n');
            fprintf(fp, "  %.*s\n", nl ? (int)(nl - s) : (int)strlen(s), s);
        }
        fputc('\n', fp);
    }
    fprintf(fp, "%s\n』 羆布计 = %d 布\n\n", MSG_SEPARATOR, total);

    if (p->nlogged > 0) {
        fprintf(fp, "%s\n』 щ布魁 (度ㄑ把σ) \n\n", MSG_SEPARATOR);
        for (i = 0; i < p->nlogged; i++) {
            const pollsvc_voter_t *v = &p->logged[i];
            time4_t t = (time4_t)v->time;
            int head = 0;
            if (p->log_voter) {
                fprintf(fp, "щ布 %-12s ",
                        person_userid(v->person, userid, sizeof(userid)));
                head = 1;
            }
            if (p->log_ip) {
                fprintf(fp, "щ布ㄓ方 %-15s ", v->ip);
                head = 1;
            }
            if (p->log_time) {
                fprintf(fp, "щ布丁 %-23s ", Cdate(&t));
                head = 1;
            }
            if (head)
                fputc('\n', fp);
            if (p->log_choice) {
                fputs("щ布匡兜 ", fp);
                for (int k = 0; k < v->nchoices; k++)
                    fprintf(fp, "%d ", option_number(p, v->choices[k]));
                fputc('\n', fp);
            }
        }
    }
}

// Posts the report in fname on the board; its post ID in *pid (0 if the
// storage has none).
static int
post_report(const char *bname, const char *fname, int32_t *pid)
{
    char path[PATHLEN], dirfn[PATHLEN], buf[512];
    fileheader_t fh;
    time4_t now = (time4_t)time(NULL);
    FILE *fp, *in;
    int bid;

    *pid = 0;
    if (!(in = fopen(fname, "r")))
        return -1;
    setbpath(path, bname);
    stampfile(path, &fh);
    if (!(fp = fopen(path, "w"))) {
        fclose(in);
        return -1;
    }
    SNPRINTF(fh.title, "[%s] 狾 匡薄厨旧", bname);
    STRLCPY(fh.owner, "[皑隔贝]");
    fprintf(fp, ": %s 狾: %s\n夹肈: %s\n丁: %s\n\n", fh.owner, bname,
            fh.title, ctime4(&now));
    while (fgets(buf, sizeof(buf), in))
        fputs(buf, fp);
    fclose(in);
    fclose(fp);

    setbfile(dirfn, bname, FN_DIR);
    bof_actor_t sys = { .name = fh.owner };
    bof_create_post_t req = {
        .community = bname, .bbs_dir = dirfn, .bbs_header = &fh,
    };
    if (bof_create_post(&sys, &req, NULL) != BOF_OK) {
        unlink(path);
        return -1;
    }
    if ((bid = getbnum(bname)) > 0)
        setbtotal(bid);
    bof_post_ref_t ref = { .community = bname, .bbs_dir = dirfn, .bbs_header = &fh };
    bof_post_id_t id;
    if (bof_bbs_get_post_id(&ref, &id) == BOF_OK)
        *pid = id;
    return 0;
}

// Puts the report before the old results of the board.
static void
keep_results(const char *bname, const char *fname)
{
    char path[PATHLEN], tmp[PATHLEN], buf[512];
    FILE *out, *in;

    setbfile(path, bname, "results");
    snprintf(tmp, sizeof(tmp), "%s.new%d", path, (int)getpid());
    if (!(out = fopen(tmp, "w")))
        return;
    if ((in = fopen(fname, "r"))) {
        while (fgets(buf, sizeof(buf), in))
            fputs(buf, out);
        fclose(in);
    }
    if ((in = fopen(path, "r"))) {
        while (fgets(buf, sizeof(buf), in))
            fputs(buf, out);
        fclose(in);
    }
    if (fclose(out) == 0)
        rename(tmp, path);
    else
        unlink(tmp);
}

// Sets npolls of the board from its polls: those in its files (as
// poll_count() of mbbsd counts them) and in poll.svc.
static void
update_npolls(int bid, const char *bname)
{
    pollsvc_brief_t list[MAX_POLL_NR];
    boardheader_t bh;
    char path[PATHLEN], name[32];
    int i, n = 0, svc;

    for (i = 0; i < MAX_POLL_NR; i++) {
        snprintf(name, sizeof(name), "control%d", i);
        setbfile(path, bname, name);
        if (dashs(path) > 0)
            n++;
    }
    if ((svc = pollsvc_list(bid, 0, list, MAX_POLL_NR)) < 0)
        return;
    n = MIN(n + svc, UINT8_MAX);
    if (get_boardheader(&bh, bid) <= 0 || bh.npolls == n)
        return;
    bh.npolls = n;
    bof_edit_community_t ed = { .bbs_board_id = bid, .bbs_header = &bh };
    if (bof_edit_community(NULL, &ed) != BOF_OK)
        fprintf(stderr, "pollreport: cannot set npolls of %s\n", bname);
}

// Reports one poll; 0 when done (or nothing to do).
static int
report(int64_t id, int dry)
{
    pollsvc_poll_t p;
    const boardheader_t *bp;
    char fname[PATHLEN];
    int32_t pid = 0;
    FILE *fp;
    int ret = -1;

    if (pollsvc_results(id, &p) < 0) {
        fprintf(stderr, "pollreport: poll %lld: %s\n", (long long)id,
                pollsvc_last_error());
        return -1;
    }
    bp = (p.community_id > 0 && p.community_id <= MAX_BOARD) ?
         getbcache(p.community_id) : NULL;
    if (p.removed || !bp || !bp->brdname[0]) {
        // Cancelled, or the board is gone: nothing to post.
        ret = dry ? 0 : pollsvc_ack_report(id, 0);
        goto done;
    }
    if (dry) {
        write_report(stdout, &p);
        ret = 0;
        goto done;
    }
    snprintf(fname, sizeof(fname), "tmp/pollreport.%d.%lld", (int)getpid(),
             (long long)id);
    if (!(fp = fopen(fname, "w")))
        goto done;
    write_report(fp, &p);
    fclose(fp);
    if (post_report(bp->brdname, fname, &pid) == 0) {
        keep_results(bp->brdname, fname);
        update_npolls(p.community_id, bp->brdname);
        ret = pollsvc_ack_report(id, pid);
        printf("pollreport: poll %lld of %s reported\n", (long long)id,
               bp->brdname);
    } else {
        fprintf(stderr, "pollreport: poll %lld: cannot post on %s\n",
                (long long)id, bp->brdname);
    }
    unlink(fname);
done:
    pollsvc_poll_free(&p);
    return ret;
}

int
main(int argc, char **argv)
{
    int64_t ids[MAX_DUE];
    int dry = argc == 2 && !strcmp(argv[1], "-n"), n, fails = 0;

    if (argc > 2 || (argc == 2 && !dry)) {
        fprintf(stderr, "usage: %s [-n]\n", argv[0]);
        return 2;
    }
    if (chdir(BBSHOME) != 0) {
        perror(BBSHOME);
        return 1;
    }
    attach_SHM();
    if ((n = pollsvc_due_reports(ids, MAX_DUE)) < 0) {
        fprintf(stderr, "pollreport: %s\n", pollsvc_last_error());
        return 1;
    }
    for (int i = 0; i < n; i++)
        if (report(ids[i], dry) < 0)
            fails++;
    return fails ? 1 : 0;
}
