#define PWCU_IMPL
#include "bbs.h"
#include "time.h"

#ifdef _BBS_UTIL_C_
#error sorry, mbbsd/passwd.c does not support utility mode anymore. please use libcmbbs instead.
#endif

#if IS_ENABLED(CONFIG_CONST_CUSER)
 #undef  cuser
 #define cuser pwcuser
#endif

int
initcuser(const char *userid)
{
    usernum = passwd_load_user(userid, &cuser);
    return usernum;
}

int
passwd_sync_query(int id, userec_t * buf)
{
    if (passwd_query(id, buf) < 0)
	return -1;

    // person.svc's record has the balance.
    if (id == usernum)
	cuser.money = buf->money;

    return 0;
}

// pwcu*: current user password helpers

static int
pwcuInitCUser(userec_t *u)
{
    assert(usernum > 0);
    if (passwd_sync_query(usernum, u) != 0)
	return -1;
    if (IS_ENABLED(CONFIG_DEBUG))
	log_filef("log/pwcu_exitsave.log", "%s InitCUser  invoked\n",
		cuser.userid);
    assert(strncmp(u->userid, cuser.userid, IDLEN) == 0);
    if    (strncmp(u->userid, cuser.userid, IDLEN) != 0)
	return -1;
    return 0;
}

// The current user, for bof.
static bof_person_ref_t
pwcu_me(void)
{
    return (bof_person_ref_t){
	.bbs_local_user = bof_bbs_local_user(usernum, cuser.firstlogin) };
}

// The counters of the current user as bof has them, into u.
static int
pwcu_counters(userec_t *u)
{
    bof_bbs_counters_t c;
    bof_person_ref_t me = pwcu_me();
    if (bof_bbs_get_counters(&me, &c) != BOF_OK)
	return -1;
    bof_bbs_counters_into(&c, u);
    return 0;
}

// The permissions of the current user through bof, and cuser with them.
static int
pwcu_level(unsigned int set, unsigned int clear)
{
    uint32_t after;
    bof_bbs_set_perms_t req = { .person = pwcu_me(), .set = set, .clear = clear };
    if (bof_bbs_set_perms(NULL, &req, &after) != BOF_OK)
	return -1;
    cuser.userlevel = after;
    return 0;
}

// The registration of the current user through bof; the caller copies
// the fields to cuser.
static int
pwcu_registration(bof_bbs_set_registration_t *r)
{
    uint32_t after;
    r->person = pwcu_me();
    if (bof_bbs_set_registration(NULL, r, &after) != BOF_OK)
	return -1;
    cuser.userlevel = after;
    return 0;
}

// The settings of the current user through bof, and cuser with them; not
// the fields saved at exit.
static int
pwcu_settings(bof_bbs_save_settings_t *s)
{
    userec_t u;
    s->person = pwcu_me();
    if (bof_bbs_save_settings(NULL, s) != BOF_OK || passwd_query(usernum, &u) != 0)
	return -1;
    STRLCPY(cuser.nickname, u.nickname);
    STRLCPY(cuser.myangel, u.myangel);
    cuser.uflag = u.uflag;
    cuser.loginview = u.loginview;
    cuser.comment_theme = u.comment_theme;
    cuser.timesetangel = u.timesetangel;
    cuser.timeplayangel = u.timeplayangel;
    cuser.exmailbox = u.exmailbox;
    cuser.five_win = u.five_win;
    cuser.five_lose = u.five_lose;
    cuser.five_tie = u.five_tie;
    cuser.chc_win = u.chc_win;
    cuser.chc_lose = u.chc_lose;
    cuser.chc_tie = u.chc_tie;
    cuser.chess_elo_rating = u.chess_elo_rating;
    return 0;
}

int pwcuBitEnableLevel	(unsigned int mask)
{
    return pwcu_level(mask, 0);
}

int pwcuBitDisableLevel	(unsigned int mask)
{
    return pwcu_level(0, mask);
}

// Changes counters of the current user through bof, and cuser with them.
static int
pwcu_adjust(bof_bbs_adjust_t *a, const char *reason)
{
    bof_bbs_counters_t c;
    userec_t u = cuser;
    a->person = pwcu_me();
    a->reason = reason;
    if (bof_bbs_adjust(NULL, a, &c) != BOF_OK)
	return -1;
    bof_bbs_counters_into(&c, &u);
    cuser.money = u.money;
    cuser.badpost = u.badpost;
    cuser.vl_count = u.vl_count;
    cuser.numposts = u.numposts;
    cuser.numlogindays = u.numlogindays;
    cuser.timeviolatelaw = u.timeviolatelaw;
    cuser.timeremovebadpost = u.timeremovebadpost;
    cuser.lastlogin = u.lastlogin;
    cuser.lastseen = u.lastseen;
    STRLCPY(cuser.lasthost, u.lasthost);
    return 0;
}

int
pwcuIncNumPost()
{
    bof_bbs_adjust_t a = { .numposts = 1 };
    return pwcu_adjust(&a, NULL);
}

int
pwcuDecNumPost()
{
    bof_bbs_adjust_t a = { .numposts = -1 };
    return pwcu_adjust(&a, NULL);
}

int
pwcuViolateLaw	()
{
    bof_bbs_adjust_t a = { .vl_count = 1, .set = BOF_BBS_SET_TIMEVIOLATELAW,
			   .timeviolatelaw = time4_to_time(now) };
    // The counters first: the perm alone would let the ticket be paid at once.
    if (pwcu_adjust(&a, NULL) < 0)
	return -1;
    return pwcu_level(PERM_VIOLATELAW, 0);
}

int
pwcuSaveViolateLaw()
{
    return pwcu_level(0, PERM_VIOLATELAW);
}

int
pwcuCancelBadpost()
{
    userec_t c = cuser;
    if (pwcu_counters(&c) < 0)
	return -1;
    // no matter what, reload the timebomb
    cuser.badpost = c.badpost;
    cuser.timeremovebadpost = c.timeremovebadpost;
    if (time4_days_elapsed(now, c.timeremovebadpost) < BADPOST_CLEAR_DURATION ||
	c.badpost < 1)
	return -1;
    bof_bbs_adjust_t a = { .badpost = -1, .set = BOF_BBS_SET_TIMEREMOVEBADPOST,
			   .timeremovebadpost = time4_to_time(now) };
    return pwcu_adjust(&a, NULL);
}

int pwcuSetMyAngel	(const char *angel_uid)
{
    syncnow();
    bof_bbs_save_settings_t s = { .set = BOF_BBS_ST_MYANGEL | BOF_BBS_ST_TIMESETANGEL,
    .myangel = angel_uid, .timesetangel = time4_to_time(now) };
    return pwcu_settings(&s);
}

int pwcuPlayAngel       (void)
{
    syncnow();
    bof_bbs_save_settings_t s = { .set = BOF_BBS_ST_TIMEPLAYANGEL,
    .timeplayangel = time4_to_time(now) };
    return pwcu_settings(&s);
}

int pwcuSetNickname	(const char *nickname)
{
    bof_bbs_save_settings_t s = { .set = BOF_BBS_ST_DISPLAY_NAME, .display_name = nickname };
    return pwcu_settings(&s);
}

int
pwcuToggleOutMail()
{
    return pwcuToggleUserFlag(UF_REJ_OUTTAMAIL);
}

int
pwcuSetLoginView(unsigned int bits)
{
    bof_bbs_save_settings_t s = { .set = BOF_BBS_ST_LOGINVIEW, .loginview = bits };
    return pwcu_settings(&s);
}

int
pwcuSetEmail(const char *email)
{
    // Verified (change_contact_email()): the account's for good.
    bof_bbs_set_registration_t r = { .set = BOF_BBS_REG_EMAIL |
    BOF_BBS_REG_EMAIL_VERIFIED, .email = email };
    if (pwcu_registration(&r) < 0)
	return -1;
    STRLCPY(cuser.email, email);
    return 0;
}

int
pwcuRegCompleteJustify(const char *justify)
{
    bof_bbs_set_registration_t r = { .set = BOF_BBS_REG_JUSTIFY, .justify = justify,
    .perm_set = PERM_POST | PERM_ACCEPTED };
    if (pwcu_registration(&r) < 0)
	return -1;
    STRLCPY(cuser.justify, justify);
    return 0;
}

int
pwcuRegCompleteEmailJustify(const char *email, const char *justify)
{
    bof_bbs_set_registration_t r = { .set = BOF_BBS_REG_EMAIL | BOF_BBS_REG_JUSTIFY |
    BOF_BBS_REG_EMAIL_VERIFIED,
    .email = email, .justify = justify,
    .perm_set = PERM_POST | PERM_ACCEPTED };
    if (pwcu_registration(&r) < 0)
	return -1;
    STRLCPY(cuser.email, email);
    STRLCPY(cuser.justify, justify);
    return 0;
}

int
pwcuRegSetTemporaryJustify(const char *justify)
{
    bof_bbs_set_registration_t r = { .set = BOF_BBS_REG_JUSTIFY,
    .justify = justify, .perm_clear = PERM_POST | PERM_ACCEPTED };
    if (pwcu_registration(&r) < 0)
	return -1;
    STRLCPY(cuser.justify, justify);
    return 0;
}

int pwcuRegisterSetInfo (const char *rname,
			 const char *addr,
			 const char *career,
			 uint8_t     is_foreign)
{
    bof_bbs_set_registration_t r = { .set = BOF_BBS_REG_REALNAME |
    BOF_BBS_REG_ADDRESS | BOF_BBS_REG_CAREER,
    .realname = rname, .address = addr, .career = career };
    if (pwcu_registration(&r) < 0)
	return -1;
    STRLCPY(cuser.realname, rname);
    STRLCPY(cuser.address, addr);
    STRLCPY(cuser.career, career);
    bof_bbs_save_settings_t s = { 0 };
    if (is_foreign)
	s.uflag_set = UF_FOREIGN;
    else
	s.uflag_clear = UF_FOREIGN;
    return pwcu_settings(&s);
}

int pwcuSetUserAgreementVersion(uint8_t version)
{
    bof_bbs_set_registration_t r = { .set = BOF_BBS_REG_UA_VERSION,
    .ua_version = version };
    if (pwcu_registration(&r) < 0)
	return -1;
    cuser.ua_version = version;
    return 0;
}

#include "chess.h"
int
pwcuChessResult(int sigType, ChessGameResult r)
{
    // A win or tie takes back the loss counted when the game began.
    bof_bbs_save_settings_t s = { 0 };
    int *d = sigType == SIG_CHC ? s.chc : s.five;
    if (r == CHESS_RESULT_WIN)
	d[0] = 1, d[1] = -1;
    else if (r == CHESS_RESULT_TIE)
	d[2] = 1, d[1] = -1;
    else
	d[1] = 1;
    return pwcu_settings(&s) < 0 ? -1 : 0;
}

int
pwcuSetChessEloRating(uint16_t elo_rating)
{
    bof_bbs_save_settings_t s = { .set = BOF_BBS_ST_ELO, .chess_elo_rating = elo_rating };
    return pwcu_settings(&s);
}

int
pwcuToggleUserFlag	(unsigned int mask)
{
    // Set or clear, not toggle: asking twice must not undo it.
    bof_bbs_save_settings_t s = { 0 };
    if (cuser.uflag & mask)
	s.uflag_clear = mask;
    else
	s.uflag_set = mask;
    return pwcu_settings(&s);
}

int
pwcuSet2FA(uint8_t val)
{
    bof_person_ref_t me = pwcu_me();
    if (bof_bbs_set_2fa(NULL, &me, val) != BOF_OK)
	return -1;
    cuser.u_2fa = val;
    return 0;
}


int
pwcuSetCommentTheme(uint8_t theme)
{
    bof_bbs_save_settings_t s = { .set = BOF_BBS_ST_COMMENT_THEME, .comment_theme = theme };
    return pwcu_settings(&s);
}

int
pwcuToggleSortBoard ()
{
    // XXX if this is executed too often,
    // put it into 'non-important variable list'.
    return pwcuToggleUserFlag(UF_BRDSORT);
}

int
pwcuToggleFriendList()
{
    // XXX if this is executed too often,
    // put it into 'non-important variable list'.
    return pwcuToggleUserFlag(UF_FRIEND);
}

// non-important variables (only save on exit)

static char
pwcu_dirty;

int
pwcuSetSignature(unsigned char newsig)
{
    // XXX you MUST save this variable in pwcuExitSave();
    if (cuser.signature != newsig)
    {
	pwcu_dirty = 1;
	cuser.signature = newsig;
    }
    return 0;
}

// session save

// XXX this is a little different - only invoked at login,
// which we should update/calculate every variables to log.
int pwcuLoginSave	()
{
    // XXX because LoginSave was called very long after
    // login_start_time, so we must reload passwd again
    // here to prevent race condition.
    // If you want to remove this reload, make sure
    // pwcuLoginSave is called AFTER login_start_time
    // was decided.
    int regdays = 0, prev_regdays = 0;
    time4_t reftime = login_start_time;
    time4_t   baseref = 0;
    struct tm baseref_tm = {0};

    // XXX one more read here... can we avoid it?
    userec_t u;
    if (pwcuInitCUser(&u) != 0 || pwcu_counters(&u) < 0)
	return -1;

    // new host from 'fromhost'
    strlcpy(    u.lasthost, fromhost, sizeof(    u.lasthost));
    STRLCPY(cuser.lasthost, fromhost);

    // this must be valid.
    assert(login_start_time != 0);

    // adjust base reference by rounding to beginning of each day (0:00am)
    baseref = u.firstlogin;
    if (localtime4_r(&baseref, &baseref_tm))
    {
	baseref_tm.tm_sec = baseref_tm.tm_min = baseref_tm.tm_hour = 0;
	baseref = mktime(&baseref_tm);
    }

    // invalid session?
    if (time4_lt(reftime, u.lastlogin))
	reftime = u.lastlogin;

    regdays =      time4_days_elapsed(reftime, baseref);
    prev_regdays = time4_days_elapsed(u.lastlogin, baseref);
    // assert(regdays >= prev_regdays);

    // plus one for initial day
    if ((int)u.numlogindays > prev_regdays+1)
	u.numlogindays = prev_regdays+1;

    // calculate numlogindays (only increase one per each key)
    if (regdays > prev_regdays)
    {
	++u.numlogindays;
	is_first_login_of_today = 1;
    }
    cuser.numlogindays = u.numlogindays;

    // update last login time
    cuser.lastlogin = u.lastlogin = reftime;

    if (!PERM_HIDE(currutmp))
	cuser.lastseen = u.lastseen = reftime;

    bof_bbs_adjust_t a = {
	.set = BOF_BBS_SET_NUMLOGINDAYS | BOF_BBS_SET_LASTLOGIN |
	       BOF_BBS_SET_LASTSEEN | BOF_BBS_SET_LASTHOST,
	.numlogindays_v = u.numlogindays,
	.lastlogin = time4_to_time(u.lastlogin),
	.lastseen = time4_to_time(u.lastseen),
	.lasthost = u.lasthost,
	};
	return pwcu_adjust(&a, NULL);
}

// XXX this is a little different - only invoked at exist,
// so no need to sync back to cuser.
int
pwcuExitSave	()
{
    // determine dirty
    if (pwcu_dirty	||
	cuser.chatmsg	!= currutmp->chatmsg  ||
	cuser.invisible != currutmp->invisible)
    {
	pwcu_dirty = 1;
	if (IS_ENABLED(CONFIG_DEBUG))
	    log_filef("log/pwcu_exitsave.log", "%s exit %s\n",
		    cuser.userid, pwcu_dirty ? "DIRTY" : "CLEAN");
	// The pager and invisibility of the session, the signature of cuser.
	bof_bbs_save_settings_t s = { .person = pwcu_me(),
	    .set = BOF_BBS_ST_PAGER | BOF_BBS_ST_INVISIBLE | BOF_BBS_ST_SIGNATURE,
	    .pager = currutmp->chatmsg, .invisible = currutmp->invisible,
	    .signature = cuser.signature };
	return bof_bbs_save_settings(NULL, &s) == BOF_OK ? 0 : -1;
    }
	if (IS_ENABLED(CONFIG_DEBUG))
	    log_filef("log/pwcu_exitsave.log", "%s exit %s\n",
		    cuser.userid, pwcu_dirty ? "DIRTY" : "CLEAN");
    return 0;
}

int
pwcuReload	()
{
    userec_t u;
    // cuser stays if person.svc fails or has another account there.
    if (passwd_sync_query(usernum, &u) != 0 || !u.userid[0] ||
	strcasecmp(u.userid, cuser.userid) != 0)
	return -1;
    cuser = u;
    pwcu_dirty = 0;
    return 0;
}

// Only the 2FA mode, as bof set it (pwcuReload() would drop pwcu_dirty).
int
pwcuReload2FA(void)
{
    userec_t u;
    if (passwd_query(usernum, &u) != 0)
	return -1;
    cuser.u_2fa = u.u_2fa;
    return 0;
}

int
pwcuReloadMoney ()
{
    cuser.money=moneyof(usernum);
    return 0;
}

int
pwcuDeMoney	(int money)
{
    deumoney(usernum, money);
    cuser.money = moneyof(usernum);
    return 0;
}

// Initialization

void pwcuInitZero	()
{
    bzero(&cuser, sizeof(cuser));
}

