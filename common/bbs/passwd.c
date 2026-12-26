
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

// userec_t

#define REG_FIELDS(F) F(email) F(justify) F(realname) F(address) F(career) \
                      F(ua_version)
#define SETTINGS_FIELDS(F) F(nickname) F(over_18) F(uflag) F(loginview) F(signature) \
    F(comment_theme) F(chatmsg) F(invisible) F(myangel) F(timesetangel) \
    F(timeplayangel) F(exmailbox) F(five_win) F(five_lose) F(five_tie) \
    F(chc_win) F(chc_lose) F(chc_tie) F(chess_elo_rating)
#define COUNTER_FIELDS(F) F(numlogindays) F(numposts) F(badpost) F(vl_count) \
    F(timeviolatelaw) F(timeremovebadpost) F(lastlogin) F(lastseen) \
    F(lasthost) F(money)

// person.svc keeps the records; these copy one part of src into dst.
#define COPY_FIELD(x) memcpy(&dst->x, &src->x, sizeof(dst->x));
void
userec_copy_registration(userec_t *dst, const userec_t *src)
{
    REG_FIELDS(COPY_FIELD)
}

void
userec_copy_settings(userec_t *dst, const userec_t *src)
{
    SETTINGS_FIELDS(COPY_FIELD)
}

void
userec_copy_counters(userec_t *dst, const userec_t *src)
{
    COUNTER_FIELDS(COPY_FIELD)
}
#undef COPY_FIELD

static void
userec_storage_to_mem(userec_t *u)
{
    if (!NEED_STORAGE_CONV || !u)
        return;
#define CONV_FROM_S(field) \
    storage_to_mb(u->field, u->field, sizeof(u->field))
    CONV_FROM_S(realname);
    CONV_FROM_S(nickname);
    CONV_FROM_S(address);
    CONV_FROM_S(career);
    CONV_FROM_S(justify);
#undef CONV_FROM_S
}

// u (memory encoding) as stored.
void
userec_mem_to_storage(userec_t *u)
{
    if (!NEED_STORAGE_CONV || !u)
        return;
#define CONV_TO_S(field) mb_to_storage(u->field, u->field, sizeof(u->field))
    CONV_TO_S(realname);
    CONV_TO_S(nickname);
    CONV_TO_S(address);
    CONV_TO_S(career);
    CONV_TO_S(justify);
#undef CONV_TO_S
}

// Formats t as YYYY/MM/DD HH:MM for the log of accounts, "-" if unset.
static const char *
account_event_time(char *buf, size_t sz, time4_t t)
{
    time_t tt = time4_to_time(t);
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
log_account_event(const char *action, int id, const userec_t *u,
                  const char *from)
{
    char now[8], first[20], last[20];
    time_t t = time(NULL);
    struct tm tm;

    if (!u || !u->userid[0])
        return;
    if (!from || !*from)
        from = u->lasthost[0] ? u->lasthost : "-";
    localtime_r(&t, &tm);
    strftime(now, sizeof(now), "%H:%M", &tm);
    file_appendf(FN_ACCOUNT_EVENTS,
                 "%s %-15s %-12s #%-7d %s days=%-5u posts=%u\n"
                 "      %-16s - %-16s %-15s %s\n",
                 now, action, u->userid, id,
                 (u->userlevel & PERM_ACCEPTED) ? "regok" : "unreg",
                 u->numlogindays, u->numposts,
                 account_event_time(first, sizeof(first), u->firstlogin),
                 account_event_time(last, sizeof(last), u->lastlogin),
                 from, u->email[0] ? u->email : "-");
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
    userec_t old = {0};
    char src[PATH_MAX];
    char *archive = NULL;
    int narchive = 0;

    if (!userid || !*userid || id <= 0)
        return -1;

    // The record as it was, for the log.
    if (passwd_query(id, &old) != 0 || strcasecmp(old.userid, userid) != 0)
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
    // read marks) is the caller's: bof_bbs_purge_person().
    return 0;
}

// Accounts are read from person.svc, not the file; one not in the person
// SHM is an error (buf zeroed), as person.svc failing.
int
passwd_query(int id, userec_t *buf)
{
    memset(buf, 0, sizeof(*buf));
    if (id <= 0)
	return -1;
    if (!person_shm_ready())
        return -1;
    if (!person_shm_get((uint32_t)id, NULL))
        return -1;
    if (person_svc_account((uint32_t)id, buf) != 0) {
        memset(buf, 0, sizeof(*buf));
        return -1;
    }
    userec_storage_to_mem(buf);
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
    uint32_t ids[ITER_PAGE];
    userec_t recs[ITER_PAGE];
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
                                                  it->ids, it->recs)) < 0)
                return -1;
            it->k = 0;
            if (!it->n || it->ids[it->n - 1] == UINT32_MAX) {
                it->done = 1;
                if (!it->n)
                    return 0;
            } else
                it->next = it->ids[it->n - 1] + 1;
        }
        *u = it->recs[it->k++];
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
checkuser_passwd(const userec_t *u, char *plain)
{
    /* If fhash is available, the user has previously set a password <= 8
     * characters so verifying with fcrypt is enough.
     * Do not try bcrypt first because they may consider 'extra chars are fine'.
     * Only when fhash is empty, we can make sure the user did set a long
     * password with the right prompt.
     */
    if (u->pw_fhash[0] != '\0')
        return checkpasswd(u->pw_fhash, plain);
    return checkpasswd(u->pw_bhash, plain);
}

void
setuser_passwd(userec_t *u, const char *plain)
{
    size_t len = strlen(plain);
    char salt[32];
    const int fcrypt_input_max = 8;

    assert(plain && *plain);

    explicit_bzero(u->pw_bhash, sizeof(u->pw_bhash));
    explicit_bzero(u->pw_fhash, sizeof(u->pw_fhash));

    if (bcrypt_gensalt(10, salt, sizeof(salt)) == 0) {
        bcrypt_hashpass(plain, salt, u->pw_bhash, sizeof(u->pw_bhash));
    }

    // In theory, we may drop the fhash; but to allow better fail-safe
    // we'd like to retain the fhash as long as possible.
    // However, with plain text >= 8 characters, fhash-style users may expect
    // (or get confused) they can add random garbage to the end, so we should
    // enforce them using bcrypt only.
    if (len < fcrypt_input_max) {
        const char *des_hash = genpasswd(plain);
        STRLCPY(u->pw_fhash, des_hash);
    }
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

