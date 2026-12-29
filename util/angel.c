#include "bbs.h"
#include "daemons.h"

#define QUOTE(x) #x
#define EXPAND_AND_QUOTE(x) QUOTE(x)
#define STR_ANGELBEATS_PERF_MIN_PERIOD \
        EXPAND_AND_QUOTE(ANGELBEATS_PERF_MIN_PERIOD)
#define die(format...) { fprintf(stderr, format); exit(1); }

#define REPORT_AUTHOR   "[天使公會]"
#define REPORT_SUBJECT  "小天使統計資料"


void slurp(FILE* to, FILE* from) {
    char buf[4096]; // 4K block
    int count;

    while ((count = fread(buf, 1, sizeof(buf), from)) > 0) {
	char * p = buf;
	while (count > 0) {
	    int i = fwrite(p, 1, count, to);

	    if (i <= 0) return;

	    p += i;
	    count -= i;
	}
    }
}

void appendLogFile(FILE *output,
                   const char *filename,
                   const char *prefix,
                   int delete_file) {
    FILE *fp = fopen(filename, "r");
    if (!fp)
        return;
    if (delete_file)
        remove(filename);

    fputs(prefix, output);
    slurp(output, fp);
    fclose(fp);
}

typedef struct {
    int uid;
    int is_angel;
    int masters;
    int masters_week;
    int masters_month;
    int masters_quarter;
    int masters_season;
    int masters_period;
} AngelRecord;

static int cmpAngelRecordUid(const void *pa, const void *pb) {
    const AngelRecord *a = (const AngelRecord *)pa,
          *b = (const AngelRecord *)pb;
    return (a->uid > b->uid) - (a->uid < b->uid);
}

typedef struct {
    int angel_uid;
    time4_t timeplayangel;
} MasterLink;

// Every account by its person ID (sorted, into *out, *nrecs of them), with
// the masters of each angel; returns how many are angels.
int buildMasterInfo(AngelRecord **out, int *nrecs) {
    userec_t user;
    int uid = 0, angel_uid;
    passwd_iter_t *it;
    int count = 0, n = 0, cap = 0, nlinks = 0, caplinks = 0, r;
    AngelRecord *rec = NULL;
    MasterLink *links = NULL;
    time4_t now = time4(NULL);

    *out = NULL;
    *nrecs = 0;
    if (!(it = passwd_iter_open()))
        return 0;
    while ((r = passwd_iter_next(it, &uid, &user)) > 0) {
        if (n == cap) {
            cap = cap ? cap * 2 : 4096;
            rec = (AngelRecord *)realloc(rec, sizeof(*rec) * cap);
            assert(rec);
        }
        AngelRecord *r = rec + n++;
        memset(r, 0, sizeof(*r));
        r->uid = uid;
        if (user.role & ROLE_ANGEL_ACTIVITY)
            continue;
        if (user.userlevel & PERM_ANGEL) {
            r->is_angel = 1;
            count++;
        }
        if (!*user.myangel)
            continue;
        angel_uid = searchuser(user.myangel, NULL);
        if (!angel_uid)
            continue;
        if (nlinks == caplinks) {
            caplinks = caplinks ? caplinks * 2 : 4096;
            links = (MasterLink *)realloc(links, sizeof(*links) * caplinks);
            assert(links);
        }
        links[nlinks].angel_uid = angel_uid;
        links[nlinks++].timeplayangel = user.timeplayangel;
    }
    passwd_iter_close(it);
    // A partial report would look complete.
    if (r < 0)
        die("Failed to read the accounts: %s\n", person_svc_last_error());

    // Person IDs are not in the order of the slots.
    if (n)
        qsort(rec, n, sizeof(*rec), cmpAngelRecordUid);
    for (int i = 0; i < nlinks; i++) {
        AngelRecord key = { .uid = links[i].angel_uid }, *angel;
        time4_t t = links[i].timeplayangel;
        if (!n || !(angel = (AngelRecord *)bsearch(&key, rec, n, sizeof(*rec),
                                                   cmpAngelRecordUid)))
            continue;
        angel->masters++;
        if (time4_diff(now, t) < DAY_SECONDS * 7)
            angel->masters_week++;
        if (time4_diff(now, t) < DAY_SECONDS * 30)
            angel->masters_month++;
        if (time4_diff(now, t) < DAY_SECONDS * 90)
            angel->masters_quarter++;
        if (time4_diff(now, t) < DAY_SECONDS * 120)
            angel->masters_season++;
        if (time4_diff(now, t) < DAY_SECONDS * 180)
            angel->masters_period++;
    }
    free(links);
    *out = rec;
    *nrecs = n;
    return count;
}

int sortAngelRecord(const void *pb, const void *pa) {
    const AngelRecord *a = (const AngelRecord *)pa,
          *b = (const AngelRecord *)pb;
    assert(a->is_angel == b->is_angel);
    if (a->masters_month != b->masters_month)
        return a->masters_month - b->masters_month;
    return a->masters - b->masters;
}

int generateReport(FILE *fp, AngelRecord *rec, int num_recs, int delete_file) {
    time_t t = time(NULL);
    int i;

    fprintf(fp, "作者: %s\n標題: %s\n時間: %s\n",
            REPORT_AUTHOR, REPORT_SUBJECT, ctime(&t));

    fprintf(fp, "現在全站小天使有 %d 位:\n", num_recs);
    fprintf(fp,
            " (後面數字為全部小主人數 |  7天內 | 30天內 | 90天內 |  120天 |  180天\n"
            "  的活躍小主人數(在該段時間內有傳送訊息給任一小天使的主人)\n"
	    "  但注意目前活躍小主人僅統計「主人有送訊息」，無法得知小天使\n"
	    "  是否掛站 - 所以請配合抽查結果評估。)\n");
    for (i = 0; i < num_recs; i++) {
        const char *userid = getuserid(rec[i].uid);
        fprintf(fp, "%15s | %6d | %6d | %6d | %6d | %6d | %6d\n",
                userid ? userid : "",
                rec[i].masters,
                rec[i].masters_week,
                rec[i].masters_month,
                rec[i].masters_quarter,
                rec[i].masters_season,
		rec[i].masters_period
		);
    }
    fputs("\n", fp);

    appendLogFile(fp, "log/angel_perf.txt",
                  "\n== 本周小天使活動資料記錄 ==\n"
                  " (說明: Start 是開始統計的時間\n"
                  "        Duration 是幾秒統計一次\n"
                  "        Sample 指的是每次統計時天使在線上的次數\n"
                  "        Pause1 指的是 Sample 中有幾次神諭呼叫器設停收\n"
                  "        Pause2 指的是 Sample 中有幾次神諭呼叫器設關閉)\n",
                  delete_file);

    appendLogFile(fp, "log/change_angel_nick.log",
                  "\n== 本周小天使暱稱變更記錄 ==\n",
                  delete_file);

    appendLogFile(fp, "log/changeangel.log",
                  "\n== 本周更換小天使記錄 ==\n",
                  delete_file);

    fprintf(fp, "\n--\n  本資料由%s%s自動產生\n\n", BBSNAME, REPORT_AUTHOR);
    return 0;
}

void usage(const char *myname) {
    fprintf(stderr, "Usage: %s [-m user][-b board]\n", myname);
    exit(1);
}

int main(int argc, char *argv[]){
    if (!IS_ENABLED(CONFIG_ANGEL))
        return 0;
    AngelRecord *rec, *angels;
    int count, i, iangel, nrecs;
    int bid;
    const char *myname = argv[0];
    const char *target = NULL;
    int target_is_user = 0;
    char target_name[PATHLEN];
    char output_path[PATHLEN] = "", output_dir[PATHLEN] = "";
    struct fileheader_t fhdr;
    bof_bbs_mail_t hm;
    FILE *fp = stdout;

    chdir(BBSHOME);
    attach_SHM();
    require_person_svc();

    while (argc > 2) {
        if (strcmp(argv[1], "-m") == 0) {
            target = argv[2];
            target_is_user = 1;
            argc -= 2, argv += 2;
            if (searchuser(target, target_name) < 1)
                die("Invalid user: %s\n", target);
            target = target_name;
        } else if (strcmp(argv[1], "-b") == 0) {
            boardheader_t *bp;
            target = argv[2];
            target_is_user = 0;
            argc -= 2, argv += 2;
            if ((bid = getbnum(target)) < 1)
                die("Invalid board: %s\n", target);
            bp = getbcache(bid);
            STRLCPY(target_name, bp->brdname);
            target = target_name;
            setbpath(output_path, target);
            setbfile(output_dir, target, ".DIR");
        } else {
            usage(myname);
        }
    }
    if (argc != 1)
        usage(myname);

    // Before the output: it may die.
    count = buildMasterInfo(&rec, &nrecs);

    if (target && target_is_user) {
        if (!(fp = bof_bbs_mail_begin(&hm)))
            die("Failed to mail to: %s\n", target);
    } else if (target) {
        stampfile(output_path, &fhdr);
        fp = fopen(output_path, "wt");
        if (!fp)
            die("Failed to create: %s\n", output_path);
    }

    // TODO remove expired angels.

    angels = (AngelRecord *)malloc(sizeof(AngelRecord) * (count ? count : 1));
    assert(angels);
    for (i = 0, iangel = 0; i < nrecs; i++) {
        if (!rec[i].is_angel)
            continue;
        memcpy(angels + iangel, rec + i, sizeof(AngelRecord));
        iangel++;
    }
    qsort(angels, count, sizeof(AngelRecord), sortAngelRecord);
    generateReport(fp, angels, count, target ? 1 : 0);

    if (target && target_is_user) {
        if (bbs_mail_to(&hm, target, REPORT_AUTHOR, REPORT_SUBJECT, 0) < 0)
            die("Failed to mail to: %s\n", target);
    } else if (target) {
        fclose(fp);
        STRLCPY(fhdr.title, REPORT_SUBJECT);
        STRLCPY(fhdr.owner, REPORT_AUTHOR);
        bof_actor_t sys = { .name = REPORT_AUTHOR };
        bof_create_post_t req = {
            .community = target, .bbs_dir = output_dir, .bbs_header = BOF_POST(&fhdr),
        };
        if (bbs_create_post(&sys, &req, NULL) != BOF_OK) {
            // Not a post (e.g. nest.svc failed): the file goes.
            unlink(output_path);
            die("Failed to post to: %s\n", target);
        }
        touchbtotal(bid);
    }
    return 0;
}

