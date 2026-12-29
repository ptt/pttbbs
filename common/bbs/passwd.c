
#include <assert.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/types.h>
#include <unistd.h>
#include <errno.h>
#include <fcntl.h>
#include "cmbbs.h"
#include "site_convert.h"
#include "bof_site.h"
#include "common.h"
#include "uflags.h"
#include "var.h"

//////////////////////////////////////////////////////////////////////////
// This is shared by utility library and core BBS,
// so do not put code using currutmp/cuser here.
//////////////////////////////////////////////////////////////////////////

// these cannot be used!
#define currutmp  YOU_FAILED
#define usernum	  YOU_FAILED
#undef  cuser
#undef  cuser_ref
#define cuser     YOU_FAILED
#define cuser_ref YOU_FAILED
#define abort_bbs YOU_FAILED
#define log_usies YOU_FAILED

// Formats t as YYYY/MM/DD HH:MM for the log of accounts, "-" if unset.
static const char *
account_event_time(char *buf, size_t sz, int64_t t)
{
    time_t tt = (time_t)t;
    struct tm tm;

    if (!t || !localtime_r(&tt, &tm))
        strlcpy(buf, "-", sz);
    else
        strftime(buf, sz, "%Y/%m/%d %H:%M", &tm);
    return buf;
}

// Logs an account made or deleted to FN_ACCOUNT_EVENTS, which bin/account
// posts to Security every day: what admins need to tell a deleted account
// from a new one of the same name (registered when, last seen when and
// from where, how active, the email). PTT-specific: Lemmy keeps no such
// log (an admin purging a person is in its modlog).
//
// Two lines, to fit in 80 columns (only a long email goes past). The day
// is that of the post, so only the time of the event is written (not
// with log_filef, which puts the date and seconds before each):
//
//   00:30 EXPIRE(REPLACE) olduser      #123456  regok days=812   posts=37
//         2009/03/14 21:05 - 2025/11/02 23:40 1.2.3.4         x@example.com
//
// The second line is the first and last login, where from (the last login,
// or where a new account registers from) and the email.
void
log_account_event(const char *action, int id, const bof_bbs_account_t *a,
                  const char *from)
{
    char now[8], first[20], last[20];
    time_t t = time(NULL);
    struct tm tm;

    if (!a || !a->name[0])
        return;
    if (!from || !*from)
        from = a->bbs_counters.lasthost[0] ? a->bbs_counters.lasthost : "-";
    localtime_r(&t, &tm);
    strftime(now, sizeof(now), "%H:%M", &tm);
    file_appendf(FN_ACCOUNT_EVENTS,
                 "%s %-15s %-12s #%-7d %s days=%-5u posts=%u\n"
                 "      %-16s - %-16s %-15s %s\n",
                 now, action, a->name, id,
                 (a->bbs_perms & PERM_ACCEPTED) ? "regok" : "unreg",
                 (unsigned)a->bbs_counters.numlogindays,
                 (unsigned)a->bbs_counters.numposts,
                 account_event_time(first, sizeof(first), a->published_at),
                 account_event_time(last, sizeof(last), a->bbs_counters.lastlogin),
                 from, a->email[0] ? a->email : "-");
}

/**
 * Purge a user account: person.svc deletes it; then the audit logs and the
 * archive of its home.
 *
 * @param id The person ID of the account
 * @param userid User ID string
 * @param action_tag Action description tag for audit logging (e.g. "KILL")
 * @param by The person ID of the sysop deleting it (0: none)
 * @param reason Why, kept by person.svc with the deleted account
 * @return 0 on success, -1 on failure
 */
int
purge_user_account(int id, const char *userid, const char *action_tag,
                   uint32_t by, const char *reason)
{
    bof_bbs_account_t old;
    char src[PATH_MAX];
    char *archive = NULL;
    int narchive = 0;

    if (!userid || !*userid || id <= 0)
        return -1;

    // The record as it was, for the log.
    if (bof_site_get_account(id, &old) != 0 || strcasecmp(old.name, userid) != 0)
        memset(&old, 0, sizeof(old));
    if (!action_tag || !*action_tag)
        action_tag = "CLEAN(PURGE)";
    if ((narchive = person_svc_purge((uint32_t)id, userid, action_tag, by,
                                     reason, &archive)) < 0) {
        file_appendf(FN_USIES, "%s PURGE-FAIL %-12s person.svc: %s\n",
                     Cdate(time(NULL)), userid, person_svc_last_error());
        return -1;
    }

    // Audit log entry to USIES log
    time_t now_t = time(NULL);
    file_appendf(FN_USIES, "%s %s %-12s\n", Cdate(now_t), action_tag, userid);
    log_account_event(action_tag, id, &old, NULL);

    // Archive or remove user home directory, with what person.svc kept.
    sethomepath(src, userid);
    if (dashd(src) || archive) {
        char dst[PATHLEN];
        purged_path(dst, sizeof(dst), DIR_PURGED_HOME, userid);
        // One removed before (not yet packed by rotatelog) steps aside.
        if (dashd(dst)) {
            AUTO_STR(aside, "%s.%u", dst, (unsigned int)now_t);
            Rename(dst, aside);
        }
        if (dashd(src) && Rename(src, dst) != 0) {
            RmTree(src);
        }
        if (archive) {
            int fd;
            AUTO_STR(fn, "%s/person.json", dst);
            if (!dashd(dst))
                Mkdir(dst);
            // It has the password hashes and the email.
            if ((fd = open(fn, O_WRONLY | O_CREAT | O_TRUNC, 0600)) >= 0) {
                write(fd, archive, narchive);
                close(fd);
            }
            free(archive);
        }
    }

    // What the services keep of the account (its mail folder, mailbox and
    // read marks) is the caller's: bof_purge_person().
    return 0;
}

int
remove_user_account(int id, const char *userid, const char *action_tag,
                    uint32_t by, const char *reason)
{
    bof_bbs_account_t old;

    if (!userid || !*userid || id <= 0)
        return -1;
    if (bof_site_get_account(id, &old) != 0 || strcasecmp(old.name, userid) != 0)
        memset(&old, 0, sizeof(old));
    if (!action_tag || !*action_tag)
        action_tag = "REMOVE";
    if (person_svc_remove((uint32_t)id, userid, action_tag, by, reason) < 0) {
        file_appendf(FN_USIES, "%s REMOVE-FAIL %-12s person.svc: %s\n",
                     Cdate(time(NULL)), userid, person_svc_last_error());
        return -1;
    }
    file_appendf(FN_USIES, "%s %s %-12s\n", Cdate(time(NULL)), action_tag, userid);
    log_account_event(action_tag, id, &old, NULL);
    return 0;
}

int
restore_user_account(int id, const char *userid, uint32_t by)
{
    if (!userid || !*userid)
        return -1;
    if (person_svc_restore_person((uint32_t)id, userid, by) < 0) {
        file_appendf(FN_USIES, "%s RESTORE-FAIL %-12s person.svc: %s\n",
                     Cdate(time(NULL)), userid, person_svc_last_error());
        return -1;
    }
    file_appendf(FN_USIES, "%s RESTORE %-12s\n", Cdate(time(NULL)), userid);
    return 0;
}

// Accounts are read from person.svc, not the file; buf is zeroed on errors.
int
passwd_query(int id, userec_t *buf)
{
    bof_bbs_account_t a;

    memset(buf, 0, sizeof(*buf));
    if (bof_site_get_account(id, &a) != 0)
        return -1;
    buf->version = PASSWD_VERSION;
    bof_account_export(buf, &a);
    explicit_bzero(&a, sizeof(a));
    return 0;
}


int 
passwd_load_user(const char *userid, userec_t *buf)
{
    int id = 0;

   if( !userid ||
       !userid[0] ||
       !(id = searchuser(userid, NULL)))
      return -1;

   if (passwd_query(id, buf) != 0 || !buf->userid[0])
       return -1;

   return id;
}

int
passwd_apply(void *ctx, int (*fptr) (void *ctx, int, userec_t *))
{
    return passwd_fast_apply(ctx, fptr);
}

// The accounts in the order of their person IDs, from person.svc page by
// page. Records as stored.
enum { ITER_PAGE = 2000 };
struct passwd_iter_t {
    uint32_t next;              // the first person ID of the next page
    int n, k, done;             // the page from person.svc
    bof_bbs_account_t accounts[ITER_PAGE];
};

passwd_iter_t *
passwd_iter_open(void)
{
    passwd_iter_t *it = calloc(1, sizeof(*it));
    if (!it)
        return NULL;
    it->next = 1;
    return it;
}

int
passwd_iter_next(passwd_iter_t *it, int *id, userec_t *u)
{
    do {
        if (it->k == it->n) {
            if (it->done)
                return 0;
            if ((it->n = person_svc_list_accounts(it->next, ITER_PAGE,
                                                  it->accounts)) < 0)
                return -1;
            it->k = 0;
            if (!it->n) {
                it->done = 1;
                return 0;
            }
            it->next = (uint32_t)it->accounts[it->n - 1].id + 1;
            it->done = !it->next;
        }
        memset(u, 0, sizeof(*u));
        u->version = PASSWD_VERSION;
        bof_account_export_stored(u, &it->accounts[it->k++]);
    } while (!u->userid[0] || !u->person_id);
    *id = (int)u->person_id;
    return 1;
}

void
passwd_iter_close(passwd_iter_t *it)
{
    free(it);
}

int
passwd_fast_apply(void *ctx, int(*fptr)(void *ctx, int, userec_t *))
{
    passwd_iter_t *it = passwd_iter_open();
    userec_t user;
    int id, r, ret = 0;

    if (!it)
        exit(1);
    while ((r = passwd_iter_next(it, &id, &user)) > 0)
        if ((*fptr)(ctx, id, &user) < 0) {
            ret = -1;
            break;
        }
    passwd_iter_close(it);
    return r < 0 ? -1 : ret;
}

int
is_bcrypt_hash(const char *hash)
{
    return (hash && strncmp(hash, "$2b$", 4) == 0);
}

// XXX NOTE: string in plain will be destroyed.
static int
checkpasswd(const char *pwhash, char *plain)
{
    int ok = 0;
    if (is_bcrypt_hash(pwhash)) {
        ok = (bcrypt_checkpass(plain, pwhash) == 0);
    } else if (pwhash && pwhash[0]) {
        char buf[9];
        STRLCPY(buf, plain);
        char *pw = fcrypt(buf, pwhash);
        if (pw && strcmp(pw, pwhash) == 0)
            ok = 1;
        explicit_bzero(buf, sizeof(buf));
    }
    explicit_bzero(plain, strlen(plain));
    return ok;
}

int
bof_site_check_password(const char *fhash, const char *bhash, char *plain)
{
    /* If fhash is available, the user has previously set a password <= 8
     * characters so verifying with fcrypt is enough.
     * Do not try bcrypt first because they may consider 'extra chars are fine'.
     * Only when fhash is empty, we can make sure the user did set a long
     * password with the right prompt.
     */
    return checkpasswd(fhash[0] ? fhash : bhash, plain);
}

int
checkuser_passwd(const userec_t *u, char *plain)
{
    return bof_site_check_password(u->pw_fhash, u->pw_bhash, plain);
}

void
bof_site_hash_password(const char *plain, char fhash[BOF_SITE_FHASH_SIZE],
                       char bhash[BOF_SITE_BHASH_SIZE])
{
    size_t len = strlen(plain);
    char salt[32];
    const int fcrypt_input_max = 8;

    assert(plain && *plain);

    memset(fhash, 0, BOF_SITE_FHASH_SIZE);
    memset(bhash, 0, BOF_SITE_BHASH_SIZE);

    if (bcrypt_gensalt(10, salt, sizeof(salt)) == 0) {
        bcrypt_hashpass(plain, salt, bhash, sizeof(((userec_t *)0)->pw_bhash));
    }

    // In theory, we may drop the fhash; but to allow better fail-safe
    // we'd like to retain the fhash as long as possible.
    // However, with plain text >= 8 characters, fhash-style users may expect
    // (or get confused) they can add random garbage to the end, so we should
    // enforce them using bcrypt only.
    if (len < fcrypt_input_max) {
        const char *des_hash = genpasswd(plain);
        strlcpy(fhash, des_hash, BOF_SITE_FHASH_SIZE);
    }
}

void
setuser_passwd(userec_t *u, const char *plain)
{
    char fhash[BOF_SITE_FHASH_SIZE], bhash[BOF_SITE_BHASH_SIZE];

    bof_site_hash_password(plain, fhash, bhash);
    memset(u->pw_fhash, 0, sizeof(u->pw_fhash));
    memset(u->pw_bhash, 0, sizeof(u->pw_bhash));
    STRLCPY(u->pw_fhash, fhash);
    STRLCPY(u->pw_bhash, bhash);
    explicit_bzero(fhash, sizeof(fhash));
    explicit_bzero(bhash, sizeof(bhash));
}

const char *
genpasswd(const char *pw)
{
    if (pw[0]) {
	char            saltc[2], c;
	int             i;

	i = 9 * getpid();
	saltc[0] = i & 077;
	saltc[1] = (i >> 6) & 077;

	for (i = 0; i < 2; i++) {
	    c = saltc[i] + '.';
	    if (c > '9')
		c += 7;
	    if (c > 'Z')
		c += 6;
	    saltc[i] = c;
	}
	return fcrypt(pw, saltc);
    }
    return "";
}


void
log_recent_login(const char *uid, time4_t when, const char *from)
{
    char path[PATHLEN];

    sethomefile(path, uid, FN_RECENTLOGIN);
    // By whole lines, as they are not all of the same length.
    rotate_text_logfile(path, SZ_RECENTLOGIN, 0.25);
    file_appendf(path, "%s %-15s\n", Cdatelite4(&when), from);
}

void
log_web_login(const char *uid, time4_t when, const char *from)
{
    char home[PATHLEN];

    // Who never used mbbsd has no home for the logs yet.
    sethomepath(home, uid);
    if (!dashd(home))
        Mkdir(home);
    log_recent_login(uid, when, from);
    // As mbbsd's ENTER: the address first, for those that parse it.
    file_appendf(FN_USIES, "%s ENTER %-12s %s cc=%08x ua=web\n",
                 Cdate4(&when), uid, from, 0);
}

void
logattempt(const char *uid, char type, time4_t now, const char *loghost)
{
    char fname[PATHLEN];

    // log to public (BBSHOME)
    file_appendf(FN_BADLOGIN, "%c%-12s[%s] ?@%s\n", type, uid,
	    Cdate4(&now), loghost);

    // log to user private log
    if (type == '-') {
	sethomefile(fname, uid, FN_BADLOGIN);
	file_appendf(fname, "[%s] %s\n", Cdate4(&now), loghost);
	// A history that the user can not clear, for investigations.
	if (LOG_CONF_BADLOGIN_HISTORY) {
	    sethomefile(fname, uid, FN_BADLOGIN ".history");
	    rotate_text_logfile(fname, SZ_BADLOGIN_HISTORY, 0.5);
	    file_appendf(fname, "[%s] %s\n", Cdate4(&now), loghost);
	}
    }
}

