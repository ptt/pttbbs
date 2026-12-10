/* convert_persons: turns what the BBS stored by slot of .PASSWDS into
 * person IDs, once, at the upgrade to accounts without slots:
 *
 *   - .BRD moderators (user_t: slot and firstlogin) -> PERSON_TAG | person
 *     ID (firstlogin: its published); unknown or deleted accounts dropped;
 *   - .DIR of every board, the authors of anonymous posts
 *     (multi.anon_uid: slot) -> PERSON_TAG | who held the slot when it was
 *     posted; unknown -> 0 (still anonymous, nobody's);
 *   - log/angel_state.txt version 2 (masters by slot) -> 3;
 *   - home/<c>/<id>/justify.reject "#<slot>" -> "#P<person ID>".
 *
 * Offline: run once with the BBS stopped, after person.svc imported
 * .PASSWDS (it wrote db/person.db/legacy_slots and runs: the person SHM
 * tells live accounts) and before mbbsd starts. A marker
 * ($BBSHOME/.persons_converted) stops a second run; a run that stopped
 * halfway may be run again. -n only reports. */
#define _UTIL_C_
#include <getopt.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

#include "bbs.h"
#include "legacy_slots.h"

#define MARKER BBSHOME "/.persons_converted"
#define ANGEL_STATE BBSHOME "/log/angel_state.txt"

static int opt_dry_run;

// The live account an old (slot, firstlogin) names; 0 if none.
static uint32_t
live(uint32_t id, person_shm_entry_t *e)
{
    return id && person_shm_get(id, e) ? id : 0;
}

static int
has_mod(const user_t *mods, int k, int unum)
{
    while (k-- > 0)
        if (mods[k].unum == unum)
            return 1;
    return 0;
}

static void
convert_moderators(void)
{
    boardheader_t bh;
    long n = 0, kept = 0, dropped = 0, boards = 0;
    FILE *fp = fopen(FN_BOARD, opt_dry_run ? "rb" : "r+b");

    if (!fp) {
        perror(FN_BOARD);
        exit(1);
    }
    for (long pos = 0; fread(&bh, sizeof(bh), 1, fp) == 1; pos++) {
        user_t mods[MAX_BMs];
        int m, k = 0, changed = 0;

        memset(mods, 0, sizeof(mods));
        for (m = 0; m < MAX_BMs; m++) {
            user_t *u = &bh.moderators[m];
            uint32_t v = (uint32_t)u->unum, id;
            person_shm_entry_t e;

            if (!v)
                continue;
            if (v & PERSON_TAG) {
                if (has_mod(mods, k, u->unum))
                    changed = 1;
                else
                    mods[k++] = *u;
                continue;
            }
            n++;
            changed = 1;
            id = live(legacy_slot_person((int)v, (uint32_t)u->firstlogin), &e);
            // Also listed by person ID (or by another old entry).
            if (id && has_mod(mods, k, (int)(PERSON_TAG | id)))
                kept++;
            else if (id) {
                mods[k].unum = (int)(PERSON_TAG | id);
                mods[k++].firstlogin = (time4_t)e.published;
                kept++;
            } else
                dropped++;
        }
        if (!changed)
            continue;
        boards++;
        memcpy(bh.moderators, mods, sizeof(mods));
        if (!opt_dry_run &&
            (fseek(fp, pos * (long)sizeof(bh), SEEK_SET) != 0 ||
             fwrite(&bh, sizeof(bh), 1, fp) != 1 ||
             fseek(fp, (pos + 1) * (long)sizeof(bh), SEEK_SET) != 0)) {
            perror(FN_BOARD);
            exit(1);
        }
    }
    fclose(fp);
    printf(".BRD: %ld boards, %ld old moderators: %ld kept, %ld dropped\n",
           boards, n, kept, dropped);
}

static long dir_files, dir_posts, dir_kept, dir_lost;

static void
convert_dir(const char *path)
{
    fileheader_t fh[1024];
    size_t got;
    off_t off = 0;
    int fd = open(path, opt_dry_run ? O_RDONLY : O_RDWR);

    if (fd < 0)
        return;
    dir_files++;
    while ((got = read(fd, fh, sizeof(fh)) / sizeof(fh[0])) > 0) {
        for (size_t i = 0; i < got; i++) {
            uint32_t v = (uint32_t)fh[i].multi.anon_uid, id = 0;
            time4_t posted;

            if (!(fh[i].filemode & FILE_ANONYMOUS) || !v || (v & PERSON_TAG))
                continue;
            dir_posts++;
            if ((posted = get_fhdr_stamp_ts(fh[i].filename)))
                id = legacy_slot_person_at((int)v, time4_to_time(posted));
            fh[i].multi.anon_uid = id ? (int)(PERSON_TAG | id) : 0;
            if (id)
                dir_kept++;
            else
                dir_lost++;
            if (!opt_dry_run &&
                pwrite(fd, &fh[i], sizeof(fh[i]), off + (off_t)(i * sizeof(fh[i]))) !=
                (ssize_t)sizeof(fh[i]))
                perror(path);
        }
        off += (off_t)(got * sizeof(fh[0]));
        if (lseek(fd, off, SEEK_SET) != off)
            break;
    }
    close(fd);
}

static void
convert_dirs(void)
{
    boardheader_t bh;
    char path[PATHLEN];
    FILE *fp = fopen(FN_BOARD, "rb");

    if (!fp)
        return;
    while (fread(&bh, sizeof(bh), 1, fp) == 1) {
        if (!bh.brdname[0] || (bh.brdattr & BRD_SYMBOLIC))
            continue;
        setbfile(path, bh.brdname, FN_DIR);
        convert_dir(path);
    }
    fclose(fp);
    printf(".DIR: %ld files, %ld old anonymous posts: %ld kept, %ld nobody's\n",
           dir_files, dir_posts, dir_kept, dir_lost);
}

static void
convert_angel_state(void)
{
    char uid[256], tmp[PATHLEN];
    long long activity, assigned;
    int version = 0, master, samples, p1, p2, n = 0, lost = 0;
    unsigned start;
    FILE *in = fopen(ANGEL_STATE, "rt"), *out = NULL;

    if (!in)
        return;
    if (fscanf(in, "%d\n%u %d\n", &version, &start, &samples) != 3 || version != 2) {
        fclose(in);
        if (version != 3)
            printf("%s: version %d, left as it is\n", ANGEL_STATE, version);
        return;
    }
    snprintf(tmp, sizeof(tmp), "%s.persons", ANGEL_STATE);
    if (!opt_dry_run && !(out = fopen(tmp, "wt"))) {
        perror(tmp);
        fclose(in);
        return;
    }
    if (out)
        fprintf(out, "3\n%u %d\n", start, samples);
    while (fscanf(in, "%255s %lld %lld %d %d %d %d\n", uid, &activity, &assigned,
                  &master, &samples, &p1, &p2) == 7) {
        uint32_t id = master > 0 ? live(legacy_slot_person(master, 0), NULL) : 0;
        n++;
        lost += master > 0 && !id;
        if (out)
            fprintf(out, "%s %lld %lld %d %d %d %d\n", uid, activity, assigned,
                    (int)id, samples, p1, p2);
    }
    fclose(in);
    if (out) {
        fclose(out);
        if (rename(tmp, ANGEL_STATE) != 0)
            perror(ANGEL_STATE);
    }
    printf("%s: %d angels, %d masters gone\n", ANGEL_STATE, n, lost);
}

static void
convert_rejects(void)
{
    person_shm_entry_t e;
    uint32_t pos = 0;
    long n = 0, lost = 0;
    char path[PATHLEN], tmp[PATHLEN], line[64];

    while (person_shm_next(&pos, &e)) {
        FILE *fp;
        char *rest = NULL;
        size_t sz = 0;
        long len;
        uint32_t id;

        sethomefile(path, e.userid, "justify.reject");
        if (!(fp = fopen(path, "r")))
            continue;
        if (!fgets(line, sizeof(line), fp) || line[0] != '#' || line[1] == 'P') {
            fclose(fp);
            continue;
        }
        n++;
        id = live(legacy_slot_person(atoi(line + 1), 0), NULL);
        lost += !id;
        // The rest as it is, after the new first line.
        len = ftell(fp);
        fseek(fp, 0, SEEK_END);
        sz = (size_t)(ftell(fp) - len);
        if (!opt_dry_run && (rest = malloc(sz + 1))) {
            FILE *out;

            fseek(fp, len, SEEK_SET);
            sz = fread(rest, 1, sz, fp);
            snprintf(tmp, sizeof(tmp), "%s.persons", path);
            if (!(out = fopen(tmp, "w")))
                perror(tmp);
            else {
                fprintf(out, "#P%010u\n", (unsigned)id);
                fwrite(rest, 1, sz, out);
                int bad = ferror(out);
                if (fclose(out) != 0 || bad || rename(tmp, path) != 0) {
                    perror(path);
                    unlink(tmp);
                }
            }
            free(rest);
        }
        fclose(fp);
    }
    printf("justify.reject: %ld old reviewers, %ld gone\n", n, lost);
}

int
main(int argc, char **argv)
{
    int ch, n;

    while ((ch = getopt(argc, argv, "n")) != -1) {
        if (ch != 'n') {
            fprintf(stderr, "usage: %s [-n]\n  -n  report only\n", argv[0]);
            return 1;
        }
        opt_dry_run = 1;
    }
    if (chdir(BBSHOME) != 0) {
        perror(BBSHOME);
        return 1;
    }
    if (access(MARKER, F_OK) == 0) {
        fprintf(stderr, "%s exists: already converted.\n", MARKER);
        return 1;
    }
    if (!person_shm_ready()) {
        fprintf(stderr, "the person SHM is not ready: start person.svc first.\n");
        return 1;
    }
    if ((n = legacy_slots_open(NULL)) < 0) {
        // A site made after the slots has nothing stored by slot.
        if (access(FN_PASSWD, F_OK) == 0) {
            fprintf(stderr, "no %s, but %s exists: wait until person.svc "
                    "imported it (grep IMPORT log/person.svc.log).\n",
                    LEGACY_SLOTS_PATH, FN_PASSWD);
            return 1;
        }
        printf("no %s nor %s: nothing to convert\n", LEGACY_SLOTS_PATH, FN_PASSWD);
    } else {
        printf("%d slots of .PASSWDS%s\n", n, opt_dry_run ? " (dry run)" : "");
        convert_moderators();
        convert_dirs();
        convert_angel_state();
        convert_rejects();
        // SHM has the boards as .BRD had them.
        if (!opt_dry_run && attach_check_SHM())
            reload_bcache();
    }
    if (!opt_dry_run) {
        FILE *m = fopen(MARKER, "w");
        if (!m || fclose(m) != 0) {
            perror(MARKER);
            return 1;
        }
    }
    return 0;
}
