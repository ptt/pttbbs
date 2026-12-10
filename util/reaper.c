#define _UTIL_C_

#include "bbs.h"
#include "var.h"

// Takes a deleted account off the moderators of the boards and drops what
// the services keep of it (through BoF), before its userid goes to a new
// account.
static void
purge_person(int id, const userec_t *u)
{
    bof_bbs_purge_person_t req = { .name = u->userid, .bbs_person = (uint32_t)id };
    bof_bbs_purge_person(NULL, &req);
}


#undef MAX_GUEST_LIFE
#undef MAX_LIFE

// override max life
#define MAX_GUEST_LIFE     (365L * 24 * 60 * 60)
#define MAX_LIFE           (365L *10 * 24 * 60 * 60)

static int free_accs = 0;
int check_free(void *data GCC_UNUSED, int n GCC_UNUSED, userec_t *u)
{
    if (u->userid[0] == 0)
        free_accs++;
    return 0;
}

// Whether u is a guest account not logged in for MAX_GUEST_LIFE.
static int
expired(const userec_t *u)
{
    // ignore regged, violate-law, sysop and exempt accounts.
    if (u->userlevel & (PERM_LOGINOK | PERM_VIOLATELAW | PERM_SYSOP | PERM_XEMPT))
	return 0;
    return time4_diff(now, u->lastlogin) > MAX_GUEST_LIFE;
}

int check(void *data GCC_UNUSED, int n, userec_t *u) {
    char buf[256];
    userec_t fresh;
    int unum;

    if (u->userid[0] == '\0')
	return 0;
    if (!is_validuserid(u->userid)) {
	syslog(LOG_ERR, "bad userid(%d): %s", n, u->userid);
	return 0;
    }
    if (!expired(u))
	return 0;

    unum = searchuser(u->userid, u->userid);
    STRLCPY(buf, ctime4(&u->lastlogin));
    if (unum != n) {
	syslog(LOG_NOTICE, "out-of-sync user(%d/%d): %s %s", unum, n,
	       u->userid, buf);
	return 0;
    }
    // u is from a page read long ago: it may have logged in since.
    if (passwd_query(n, &fresh) != 0 ||
	strcasecmp(fresh.userid, u->userid) != 0 || !expired(&fresh))
	return 0;
    syslog(LOG_NOTICE, "kill user(%d): %s %s", n, u->userid, buf);
    if (purge_user_account(n, u->userid, "CLEAN(EXPIRE)") == 0)
	purge_person(n, u);
    return 0;
}

int check_last_login(void *data GCC_UNUSED, int n, userec_t *u) {
    char buf[256];

    if (u->userid[0] == 0)
        return 0;

    // ignore all XEMPTY users
    if (u->userlevel & PERM_XEMPT)
        return 0;

    STRLCPY(buf, Cdate4(&u->firstlogin));

    if (time4_diff(u->lastlogin, now) > 86400) // should not be newer than now plus one day.
    {
        // invalid record
        printf("使用者 %-*s (登入%3d 次, %s%s, %s [%04X])\n 最後登入日期異常 [%04X]: %s",
                IDLEN, u->userid, u->numlogindays,
                (u->userlevel & PERM_LOGINOK) ? "已過認證" : "未過認證",
                (u->userlevel & PERM_SYSOP) ? "[SYSOP]" : "",
                buf,
                (unsigned)u->firstlogin,
                (unsigned)u->lastlogin,
                ctime4(&u->lastlogin));
        // fix it
        u->lastlogin = u->firstlogin;

        if (time4_gt(u->lastlogin, now))
        {
            printf(" (首次登入日期也異常)");
            u->lastlogin = u->firstlogin = 0x362CFC7E;
        }

        printf(" 已修正登入日期為: %s\n", ctime4(&u->lastlogin));

        bof_bbs_adjust_t a = {
            .person.bbs_local_user = bof_bbs_local_user(n, u->firstlogin),
            .set = BOF_BBS_SET_LASTLOGIN,
            .lastlogin = time4_to_time(u->lastlogin) };
        bof_bbs_adjust(NULL, &a, NULL);
    }

    return 0;
}


int main(void)
{
    now = time(NULL);
    openlog("reaper", LOG_PID | LOG_PERROR, SYSLOG_FACILITY);
    chdir(BBSHOME);

    attach_SHM();
    require_person_svc();
    if (passwd_apply(NULL, check) < 0) {
	syslog(LOG_ERR, "accounts: %s", person_svc_last_error());
	return 1;
    }
    // passwd_apply(NULL, check_free);
    // printf("free accounts=%d\n", free_accs);
    
    return 0;
}
