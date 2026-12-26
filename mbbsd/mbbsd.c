#include "bbs.h"
#include "daemons.h"
#include "activity.h"
#include <sys/wait.h>
#include <netinet/tcp.h>
#include <execinfo.h>
#include <poll.h>

#ifdef __linux__
#    include <sys/prctl.h>
#    ifdef __GLIBC__
#        include <malloc.h>
#    endif
#    if IS_ENABLED(CONFIG_DEBUG)
#        include <mcheck.h>
#    endif
#endif


void do_aloha(void);
static void getremotename(const struct in_addr from, char *rhost);

//////////////////////////////////////////////////////////////////
// Site Optimization
// override these macro if you need more optimization,
// based on OS/lib/package...
#ifndef XAUTH_HOST
#define XAUTH_HOST(x) x
#endif

#ifndef XAUTH_GETREMOTENAME
#define XAUTH_GETREMOTENAME(x) x
#endif

static int listen_port;

#define MAX_BINDPORT 20
enum TermMode {
    TermMode_TELNET,
    TermMode_TTY,
};

struct ProgramOption {
    bool	daemon_mode;
    bool	tunnel_mode;
    enum TermMode term_mode;
    int		term_width, term_height;
    int		nport;
    int		port[MAX_BINDPORT];
    int		flag_listenfd;
    char*	flag_tunnel_path;

    bool	flag_fork;
    bool	flag_checkload;
    char	flag_user[IDLEN+1];
};

static void
free_program_option(struct ProgramOption *opt)
{
    if (!opt)
	return;
    free(opt->flag_tunnel_path);
    free(opt);
}

#ifdef DETECT_CLIENT
Fnv32_t client_code=FNV1_32_INIT;

void UpdateClientCode(unsigned char c)
{
    FNV1A_CHAR(c, client_code);
}

void LogClientCode()
{
    int fd = OpenCreate("log/client_code",O_WRONLY | O_APPEND);
    if(fd>=0) {
	write(fd, &client_code, sizeof(client_code));
	close(fd);
    }
}
#endif

// Fingerprint of the terminal client, or 0 without DETECT_CLIENT.
uint32_t
get_client_code(void)
{
#ifdef DETECT_CLIENT
    return client_code;
#else
    return 0;
#endif
}

// Program name of the client from logind (login_data.ua_name), "" if none.
static char client_ua_name[LOGIN_UA_NAME_LEN];

/* set signal handler, which won't be reset once signal comes */
static void
signal_restart(int signum, void (*handler) (int))
{
    struct sigaction act;
    act.sa_handler = handler;
    memset(&(act.sa_mask), 0, sizeof(sigset_t));
    act.sa_flags = 0;
    sigaction(signum, &act, NULL);
}

static void
start_daemon(struct ProgramOption *option)
{
#ifndef VALGRIND
    int             n, fd;
#endif

    /*
     * More idiot speed-hacking --- the first time conversion makes the C
     * library open the files containing the locale definition and time zone.
     * If this hasn't happened in the parent process, it happens in the
     * children, once per connection --- and it does add up.
     */
    time_t          dummy = time(NULL);
    struct tm       dummy_time;
    char            buf[32];

    localtime_r(&dummy, &dummy_time);
    strftime(buf, sizeof(buf), "%d/%b/%Y:%H:%M:%S", &dummy_time);

    if (option->flag_fork) {
	if (fork()) {
	    exit(0);
	}
    }

    /* rocker.011018: it's a good idea to close all unexcept fd!! */
#ifndef VALGRIND
    n = getdtablesize();
    while (n)
	close(--n);

    if( ((fd = OpenCreate("log/stderr", O_WRONLY | O_APPEND)) >= 0) && fd != 2 ){
	dup2(fd, 2);
	close(fd);
    }
#endif

    if(getenv("SSH_CLIENT"))
	unsetenv("SSH_CLIENT");
    if(getenv("SSH_CONNECTION"))
	unsetenv("SSH_CONNECTION");

    /*
     * rocker.011018: we don't need to remember original tty, so request a
     * new session id
     */
    setsid();

    /*
     * rocker.011018: after new session, we should insure the process is
     * clean daemon
     */
    if (option->flag_fork) {
	if (fork()) {
	    exit(0);
	}
    }
}

static void
reapchild(int sig GCC_UNUSED)
{
    int             state, pid;

    while ((pid = waitpid(-1, &state, WNOHANG | WUNTRACED)) > 0);
}

void
log_usies(const char *mode, const char *mesg)
{
    now = time(NULL);
    if (!mesg)
        file_appendf(FN_USIES,
                 "%s %s %-12s Stay:%d\n",
                 Cdate4(&now), mode, cuser.userid ,
                 (int)(time4_diff(now, login_start_time) / 60));
    else
        file_appendf(FN_USIES,
                 "%s %s %-12s %s\n",
                 Cdate4(&now), mode, cuser.userid, mesg);

    /* 追蹤使用者 */
    if (HasUserPerm(PERM_LOGUSER))
        log_user("logout");
}


void
u_exit(const char *mode)
{
    currmode = 0;

    term_uninit();

    /* close fd 0 & 1 to terminate network */
    close(0);
    close(1);

    scratch_cleanup();

    // verify if utmp is valid. only flush data if utmp is correct.
    if(strncmp(currutmp->userid, cuser.userid, IDLEN)!=0)
	return;

    auto_backup();
    save_brdbuf();
    brc_finalize();

    pwcuExitSave();
    setutmpbid(0);

    purge_utmp(currutmp);
    log_usies(mode, NULL);
}

void
abort_bbs(int sig GCC_UNUSED)
{
    /* ignore normal signals */
    Signal(SIGALRM, SIG_IGN);
    Signal(SIGUSR1, SIG_IGN);
    Signal(SIGUSR2, SIG_IGN);
    Signal(SIGHUP, SIG_IGN);
    Signal(SIGTERM, SIG_IGN);
    Signal(SIGPIPE, SIG_IGN);
    Signal(SIGXCPU, SIG_IGN);
    if (currmode) {
	STATINC(STAT_MBBSD_ABORTED);
	u_exit("ABORTED");
    }
    term_uninit();
    exit(0);
}

static const char *abort_block_file;	/* where the outermost region began */
static int abort_block_line;
static int abort_block_logged;		/* its violation is in the log */
static sigset_t abort_block_outer_mask;	/* the signal mask before it */

/* What block_abort_signals() blocks: the signals that run abort_bbs() and
 * SIGXCPU (the CPU limit). */
static const int abort_signals[] = {
    SIGHUP, SIGPIPE, SIGTERM,
#ifdef SIGXCPU
    SIGXCPU,
#endif
};

/* Block the signals that kill a session mid-way -- SIGHUP (hangup, or being
 * kicked by another login), SIGPIPE (a flush to a dead socket) and SIGTERM,
 * which run abort_bbs(), and SIGXCPU (the CPU limit) -- so a money/record
 * critical section completes instead of being torn: the session exit()s with
 * no unwinding. Pair with restore_abort_signals(). SIGALRM is left alone; it
 * only aborts during login, so don't use this there. The region must contain
 * no tty read: input EOF calls abort_bbs() directly, which no mask stops, and
 * a prompt that nobody answers (the user logged in elsewhere, a half-open
 * connection) would wait with SIGHUP masked, so the session couldn't be
 * kicked. Both input backends check this wherever they read or wait for input
 * (CHECK_NOT_IN_ABORT_BLOCK in vk_byte(), vkey_poll_ex(), vkey_prefetch(),
 * vkey_is_ready() and vkey_purge(), through which every tty read passes;
 * pmore's movie playback, under more(), also waits on the tty with a select()
 * of its own, checked there too); see abort_block_violation(). */
void TSA_NO_ANALYSIS
block_abort_signals_at(sigset_t *oldset, const char *file, int line)
{
    sigset_t set;
    sigemptyset(&set);
    for (size_t i = 0; i < ARRAY_SIZE(abort_signals); i++)
	sigaddset(&set, abort_signals[i]);
    sigprocmask(SIG_BLOCK, &set, oldset);
    if (abort_block_depth++ == 0) {
	abort_block_file = file;
	abort_block_line = line;
	abort_block_logged = 0;
	abort_block_outer_mask = *oldset;
    }
}

void TSA_NO_ANALYSIS
restore_abort_signals_at(const sigset_t *oldset, const char *file, int line)
{
    if (abort_block_depth <= 0) {
	// No block_abort_signals() filled oldset: leave the mask as it is.
	abort_block_violation("restore without a block", file, line);
	return;
    }
    if (--abort_block_depth == 0)
	abort_block_file = NULL;
    sigprocmask(SIG_SETMASK, oldset, NULL);
}

/* The block_abort_signals() rules were broken. Log where, and where the
 * region began -- once per region and a few times per session, so one doesn't
 * hide the next. A test build (DEBUG_ABORT_BLOCK) then aborts, so the bug
 * can't be missed. Production carries on rather than abort half-way through
 * the region; should it then wait for input, the backend lets the abort
 * signals through for the wait (abort_block_wait_begin()). */
void
abort_block_violation(const char *what, const char *file, int line)
{
    static int logged;
    // A prompt read in a region is checked at every byte typed.
    if (logged < 5 && !(abort_block_depth > 0 && abort_block_logged)) {
	logged++;
	if (abort_block_depth > 0)
	    abort_block_logged = 1;
	if (abort_block_file)
	    log_filef("log/abort_block.log",
		      "%s: %s at %s:%d, in the region begun at %s:%d (depth %d)\n",
		      cuser.userid, what, file, line,
		      abort_block_file, abort_block_line, abort_block_depth);
	else
	    log_filef("log/abort_block.log",
		      "%s: %s at %s:%d, with no region open\n",
		      cuser.userid, what, file, line);
    }
#ifdef DEBUG_ABORT_BLOCK
    abort();
#endif
}

/* A region that broke the rules is about to wait for input (production goes
 * on, see above): let the abort signals through for the wait, so a kick or
 * a shutdown can still end the session, if the key never comes. Only the
 * abort signals, and only those the outermost region found unblocked; any
 * other signal is left as it is. Returns whether it did, with the mask to
 * put back after the wait in saved (abort_block_wait_end()), which blocks
 * them again for the rest of the region. */
int
abort_block_wait_begin(sigset_t *saved)
{
    if (abort_block_depth <= 0)
	return 0;
    sigset_t set;
    sigemptyset(&set);
    for (size_t i = 0; i < ARRAY_SIZE(abort_signals); i++)
	if (!sigismember(&abort_block_outer_mask, abort_signals[i]))
	    sigaddset(&set, abort_signals[i]);
    sigprocmask(SIG_UNBLOCK, &set, saved);
    return 1;
}

void
abort_block_wait_end(const sigset_t *saved)
{
    sigprocmask(SIG_SETMASK, saved, NULL);
}

#ifdef GCC_NORETURN
static void abort_bbs_debug(int sig) GCC_NORETURN;
#endif

extern const char * const build_hash;

#define FN_CRASH_STACK "log/crash.stack.log"

// Appends the stack of a crash to FN_CRASH_STACK. Frames of static functions
// show as offsets: addr2line -fipe bin/mbbsd.<build> <offset>.
static void
crash_log_stack(int sig)
{
    void *frames[64];
    char head[128];
    int n = backtrace(frames, ARRAY_SIZE(frames));
    int fd = open(FN_CRASH_STACK, O_WRONLY | O_CREAT | O_APPEND, 0644);
    int len;

    if (fd < 0)
	return;
    len = snprintf(head, sizeof(head), "%d %d %d %.12s %s\n",
		   (int)time4(NULL), getpid(), sig, cuser.userid, build_hash);
    if (len > 0)
	write(fd, head, MIN(len, (int)sizeof(head) - 1));
    backtrace_symbols_fd(frames, n, fd);
    close(fd);
}

// Appends what eu-stack (elfutils), if installed, tells of this process to
// FN_CRASH_STACK: the names and lines of all frames, inlined ones too.
static void
crash_run_eu_stack(void)
{
#ifdef __linux__
    static const struct timespec tick = { 0, 100 * 1000 * 1000 };
    char pid[16];
    int go[2], i;
    pid_t child;

    snprintf(pid, sizeof(pid), "%d", (int)getpid());
    if (pipe(go) < 0)
	return;
    if ((child = fork()) < 0) {
	close(go[0]);
	close(go[1]);
	return;
    }
    if (child == 0) {
	char c;
	int fd = open(FN_CRASH_STACK, O_WRONLY | O_CREAT | O_APPEND, 0644);

	close(go[1]);
	// Until the parent lets it trace (Yama ptrace_scope 1).
	if (fd < 0 || read(go[0], &c, 1) < 0)
	    _exit(1);
	dup2(fd, STDOUT_FILENO);
	dup2(fd, STDERR_FILENO);
	close(STDIN_FILENO);
	execl("/usr/bin/eu-stack", "eu-stack", "-i", "-s", "-p", pid, NULL);
	execlp("eu-stack", "eu-stack", "-i", "-s", "-p", pid, NULL);
	_exit(127);
    }
    close(go[0]);
    prctl(PR_SET_PTRACER, child, 0, 0, 0);
    close(go[1]);
    // It may hang on a broken process: at most 10 seconds.
    for (i = 0; i < 100; i++) {
	if (waitpid(child, NULL, WNOHANG) != 0)
	    return;
	nanosleep(&tick, NULL);
    }
    kill(child, SIGKILL);
    waitpid(child, NULL, 0);
#endif
}

/* NOTE: It's better to use signal-safe functions. Avoid to call
 * functions with global/static variable -- data may be corrupted */
static void
abort_bbs_debug(int sig)
{
    int    i;
    sigset_t sigset;

    switch(sig) {
      case SIGINT: STATINC(STAT_SIGINT); break;
      case SIGQUIT: STATINC(STAT_SIGQUIT); break;
      case SIGILL: STATINC(STAT_SIGILL); break;
      case SIGABRT: STATINC(STAT_SIGABRT); break;
      case SIGFPE: STATINC(STAT_SIGFPE); break;
      case SIGBUS: STATINC(STAT_SIGBUS); break;
      case SIGSEGV: STATINC(STAT_SIGSEGV); break;
      case SIGXCPU: STATINC(STAT_SIGXCPU); break;
    }
    /* ignore normal signals */
    Signal(SIGALRM, SIG_IGN);
    Signal(SIGUSR1, SIG_IGN);
    Signal(SIGUSR2, SIG_IGN);
    Signal(SIGHUP, SIG_IGN);
    Signal(SIGTERM, SIG_IGN);
    Signal(SIGPIPE, SIG_IGN);
    Signal(SIGXCPU, SIG_IGN);
    Signal(SIGSEGV, SIG_DFL);

    /* unblock */
    sigemptyset(&sigset);
    sigaddset(&sigset, SIGINT);
    sigaddset(&sigset, SIGQUIT);
    sigaddset(&sigset, SIGILL);
    sigaddset(&sigset, SIGABRT);
    sigaddset(&sigset, SIGFPE);
    sigaddset(&sigset, SIGBUS);
    sigaddset(&sigset, SIGSEGV);
    sigprocmask(SIG_UNBLOCK, &sigset, NULL);

    fprintf(stderr, "%u %d %d %.12s\n", (uint32_t)time4(NULL), getpid(), sig, cuser.userid);
    crash_log_stack(sig);
#define CRASH_MSG ANSI_RESET \
    "\r\n程式異常, 立刻斷線. \r\n" \
    "請洽 " BN_BUGREPORT " 板詳述問題發生經過。\r\n"

#define XCPU_MSG ANSI_RESET \
    "\r\n程式耗用過多計算資源, 立刻斷線。\r\n" \
    "可能是 (a)執行太多耗用資源的動作 或 (b)程式掉入無窮迴圈. "\
    "請洽 " BN_BUGREPORT " 板詳述問題發生經過。\r\n"

    if(sig==SIGXCPU)
	write(1, XCPU_MSG, sizeof(XCPU_MSG));
    else
	write(1, CRASH_MSG, sizeof(CRASH_MSG));

    crash_run_eu_stack();

    sleep(5);

    term_uninit();

    /* close all file descriptors (including the network connection) */
    for (i = 0; i < 256; ++i)
	close(i);

    /* log */
    /* assume vsnprintf() in log_file() is signal-safe, is it? */
    log_filef("log/crash.log",
	    "%d %d %d %.12s\n", (int)time4(NULL), getpid(), sig, cuser.userid);

    /* try logout... not a good idea, maybe crash again. now disabled */
    /*
    if (currmode) {
	currmode = 0;
	u_exit("AXXED");
    }
    */

    if (IS_ENABLED(CONFIG_DEBUGSLEEP)) {
#ifndef VALGRIND
	setproctitle("debug me!(%d)(%s,%d)", sig, cuser.userid, currstat);
#endif
	/* do this manually to prevent broken stuff */
	/* will broken currutmp cause problems here? hope not... */
	if (currutmp && strncmp(cuser.userid, currutmp->userid, IDLEN) == EQUSTR)
	    currutmp->mode = DEBUGSLEEPING;

	sleep(DEBUGSLEEP_SECONDS);
    }

    exit(0);
}

#ifdef CPULIMIT_PER_DAY
static void
signal_xcpu_handler(int sig)
{
    static time_t last_time_exceeded = 0;
    struct rlimit   rml;
    int margin_for_handler = 5;
    bool give_more_time = true;

    if (last_time_exceeded == 0)
	last_time_exceeded = time4_to_time(login_start_time);
    assert(last_time_exceeded);
    // 不用 (time(0) - login_start_time) 來平均, 避免用好幾天之後突然狂吃 cpu 的狀況.
    if (time(0) - last_time_exceeded < DAY_SECONDS)
	give_more_time = false;
    last_time_exceeded = time(0);

    getrlimit(RLIMIT_CPU, &rml);

    // reach hard limit
    if (rml.rlim_cur + CPULIMIT_PER_DAY + margin_for_handler > rml.rlim_max)
	give_more_time = false;

    if (!give_more_time) {
	// Kills are what activity.svc bans on (e.g. bots flooding Ctrl-L).
	activity_xcpu(cuser.userid, cuser.firstlogin, fromhost, get_client_code(),
		      HasUserPerm(ACTIVITY_XCPU_EXEMPT_PERMS) ? ACTIVITY_XCPU_EXEMPT :
		      HasUserPerm(ACTIVITY_EXEMPT_PERMS) ? ACTIVITY_XCPU_SCRIPT :
		      ACTIVITY_XCPU_TRACKED);
	abort_bbs_debug(sig);
	assert(0); // shout not reach here
    }

    rml.rlim_cur += CPULIMIT_PER_DAY;
    setrlimit(RLIMIT_CPU, &rml);
}
#endif



static userinfo_t*
getotherlogin(int num)
{
    userinfo_t *ui;
    do {
	if (!(ui = utmp_person(usernum, num)))
	    return NULL;		/* user isn't logged in */

	/* skip sleeping process, this is slow if lots */
	if(ui->mode == DEBUGSLEEPING)
	    num++;
	else if(ui->pid <= 0)
	    num++;
	else if(kill(ui->pid, 0) < 0)
	    num++;
	else
	    break;
    } while (1);

    return ui;
}

// Waits a random time at login, so that logins of the same account, which
// race each other in multi_user_check(), spread out. Not on test sites
// (without CONFIG_LOGIN_WAIT).
static void
login_wait(useconds_t min_usec, useconds_t range_usec)
{
    if (IS_ENABLED(CONFIG_LOGIN_WAIT))
	usleep(min_usec + arc4random_uniform(range_usec));
}

// After kicking the login ui (pid): 1~3 s, or on test sites until it has
// saved its data and left the utmp, up to 3 s.
static void
kick_wait(const userinfo_t *ui, pid_t pid)
{
    int i;

    if (IS_ENABLED(CONFIG_LOGIN_WAIT)) {
	login_wait(1000000, 2000000); // 1~3s
	return;
    }
    for (i = 0; i < 300 && pid > 0 && ui->pid == pid; i++)
	usleep(10000);
}

static void
multi_user_check(void)
{
    register userinfo_t *ui;
    char            genbuf[3];

    if (HasUserPerm(PERM_SYSOP))
	return;			/* don't check sysops */

    // race condition here, sleep may help..?
    if (cuser.userlevel) {
	login_wait(0, 1000000); // 0~1s
	ui = getotherlogin(1);
	if(ui == NULL)
	    return;

	move(b_lines-3, 0); clrtobot();
	outs("\n" ANSI_COLOR(1) "注意: 您有其它連線已登入此帳號。" ANSI_RESET);
	getdata(b_lines - 1, 0, "您想刪除其他重複登入的連線嗎？[Y/n] ",
		genbuf, 3, LCECHO);

	login_wait(0, 5000000); // 0~5s
	if (genbuf[0] != 'n') {
	    do {
		pid_t pid;

		// scan again, old ui may be invalid
		ui = getotherlogin(1);
		if(ui==NULL)
		    return;
		pid = ui->pid;
		if (pid > 0) {
		    if(kill(pid, SIGHUP)<0) {
			perror("kill SIGHUP fail");
			break;
		    }
		    log_usies("KICK ", cuser.nickname);
		}  else {
		    fprintf(stderr, "id=%s ui->pid=0\n", cuser.userid);
		}
		kick_wait(ui, pid);
	    } while(getotherlogin(3) != NULL);
	} else {
	    /* deny login if still have 3 */
	    if (getotherlogin(3) != NULL) {
		sleep(1);
		abort_bbs(0);	/* Goodbye(); */
	    }
	}
    }
}

void
mkuserdir(const char *userid)
{
    char genbuf[PATHLEN];
    sethomepath(genbuf, userid);
    // assume it is a dir, so just check if it is exist
    if (access(genbuf, F_OK) != 0)
	Mkdir(genbuf);
}

static int
load_current_user(const char *uid)
{
    // userid should be already normalized.
    int is_admin_only = 0;

#ifdef ADMIN_PORT
    // ----------------------------------------------------- PORT TESTING
    // XXX currently this does not work if we're using tunnel.
    is_admin_only = (listen_port == ADMIN_PORT);
#endif

    // ----------------------------------------------------- NEW ACCOUNT

#ifdef STR_REGNEW
    if (!is_admin_only && strcasecmp(uid, STR_REGNEW) == 0) {

	if (!IS_ENABLED(CONFIG_LOGINASNEW)) {
	    assert(false);
	    exit(0);
	}

	new_register();
	clear();
	mkuserdir(cuser.userid);
	reginit_fav();
    } else
#endif

    // ----------------------------------------------------- RECOVER ACCOUNT

#ifdef STR_RECOVER
    if (!is_admin_only && strcasecmp(uid, STR_RECOVER) == 0) {
	// Allow more time due to sending emails for verification code.
	alarm(1800);
	recover_account();
	// Should have exited.
	assert(false);
	exit(1);
    }
#endif

    // --------------------------------------------------- GUEST ACCOUNT

#ifdef STR_GUEST
    // guest is no longer supported. logind only redirects it to GUEST_URL,
    // but a legacy guest account may still pass password auth or come in via
    // tunnel, so never load it as a regular account.
    if (strcasecmp(uid, STR_GUEST) == 0) {
	puts("\r\n本站已不提供 " STR_GUEST " 參觀。\r\n");
	exit(0);
    }
#endif

    // ---------------------------------------------------- USER ACCOUNT
    {
	if (!cuser.userid[0] && initcuser(uid) < 1)
            exit(0);

        if (is_admin_only) {
            if (!HasUserPerm(PERM_SYSOP | PERM_BBSADM | PERM_BOARDS |
                             PERM_ACCOUNTS | PERM_CHATROOM |
                             PERM_VIEWSYSOP | PERM_PRG)) {
                puts("\r\n權限不足，請換其它 port 連線。\r\n");
                exit(0);
            }
        }

#ifdef LOCAL_LOGIN_MOD
	LOCAL_LOGIN_MOD();
#endif
	/* Reserved for system mails; admins are made with person.ctl enable-sysop. */
	if (strcasecmp(str_sysop, cuser.userid) == 0)
	    exit(0);
	/* 早該有 home 了, 不知道為何有的帳號會沒有, 被砍掉了? */
	mkuserdir(cuser.userid);
	logattempt(cuser.userid, ' ', login_start_time, fromhost);
	ensure_user_agreement_version();
	term_enable_mouse(term_get_mouse_mode());
    }

    // check multi user
    multi_user_check();
    return 1;
}

#define MSG_PERSON_UNAVAILABLE \
    ANSI_COLOR(1;31) "帳號系統維護中，暫時無法登入，請稍後再試。" ANSI_RESET

/* person.svc checks the password and 2FA, sharing the failures of the
 * account with the web: 1 ok, 0 a wrong password, -1 a failed 2FA, -2 the
 * account locked or person.svc not answering (told here). */
static int
person_login(int lineno, char *passbuf)
{
    char nonce[65], code[TFA_INPUT_LEN + 1];
    const char *err;
    int r;
    uint32_t id = 0;

    r = person_svc_check_login(cuser.userid, passbuf, fromhost, &id,
                               nonce, sizeof(nonce));
    explicit_bzero(passbuf, strlen(passbuf));
    if (r == PERSON_LOGIN_2FA) {
        mvouts(lineno + 1, 0, "此帳號已開啟兩步驟驗證。");
        for (int i = 0; i < 5; i++) {
            getdata(lineno, 0, "請輸入兩步驟驗證碼(6位限時數字 或 8位救援碼):",
                    code, sizeof(code), DOECHO);
            r = person_svc_check_totp(nonce, code, &id);
            explicit_bzero(code, sizeof(code));
            if (r == PERSON_LOGIN_OK) {
                mvouts(lineno, 0, "兩步驟驗證成功。");
                move(lineno + 1, 0); clrtoeol();
                break;
            }
            if (strcmp(person_svc_last_error(), "incorrect_totp_token") != 0)
                break;
            mvouts(lineno + 1, 0, ANSI_COLOR(1;31) "驗證碼錯誤。請確定在時限前輸入完畢。" ANSI_RESET);
        }
    }
    if (r == PERSON_LOGIN_OK)
        return id == (uint32_t)usernum;
    err = person_svc_last_error();
    if (strcmp(err, "incorrect_login") == 0)
        return 0;
    if (strcmp(err, "incorrect_totp_token") == 0 || strcmp(err, "not_logged_in") == 0) {
        mvouts(lineno, 0, ANSI_COLOR(1;31) "兩步驟驗證失敗次數過多。" ANSI_RESET);
        move(lineno + 1, 0); clrtoeol();
        return -1;
    }
    move(lineno + 1, 0); clrtoeol();
    outs(strcmp(err, "bbs_account_locked") == 0 ?
         ANSI_COLOR(1;31) "密碼錯誤次數過多，帳號暫時鎖定，請稍後再試。" ANSI_RESET :
         MSG_PERSON_UNAVAILABLE);
    return -2;
}

static void
login_query(char *ruid)
{
    /* uid 加一位, for gb login */
    char            uid[IDLEN + 2];
    int		    len;

    char	    passbuf[PW_PLAIN_SIZE];
    int             attempts;

    resolve_garbage();

    if (IS_ENABLED(CONFIG_DEBUG)) {
        move(1, 0);
        prints("debugging mode\ncurrent pid: %d\n", getpid());
    } else {
        show_file("etc/Welcome", 0, -1, SHOWFILE_ALLOW_ALL);
    }

    attempts = 0;
    while (1) {
	if (attempts++ >= LOGINATTEMPTS) {
	    more("etc/goodbye", NA);
	    pressanykey();
	    sleep(3);
	    exit(1);
	}
	pwcuInitZero();

	if (IS_ENABLED(CONFIG_DEBUG)) {
	    move(19, 0);
	    prints("current pid: %d ", getpid());
	}

	if (getdata(20, 0, "請輸入代號，或以 new 註冊: ",
		uid, sizeof(uid), DOECHO) < 1)
	{
	    // got nothing
	    outs("請重新輸入。\n");
	    continue;
	}
	telnet_turnoff_client_detect();

	/* switch encoding if uid ends with ',' (UTF-8) or '.' (Big5) */
	len = strlen(uid);
	if (uid[0] && uid[len - 1] == ',') {
	    set_converting_type(CONV_UTF8);
	    uid[len - 1] = 0;
	    redrawwin();
	}
	else if (uid[0] && uid[len - 1] == '.') {
	    set_converting_type(CONV_BIG5);
	    uid[len - 1] = 0;
	    redrawwin();
	}
	else if (len >= IDLEN + 1)
	    uid[IDLEN] = 0;

	if (0) {
	    assert(false);

#ifdef STR_REGNEW
	} else if (strcasecmp(uid, STR_REGNEW) == 0) {
	    if (!IS_ENABLED(CONFIG_LOGINASNEW)) {
		outs("本系統目前無法以 " STR_REGNEW " 註冊\n");
		continue;
	    }

	    strlcpy(ruid, STR_REGNEW, IDLEN+1);
	    break;

#endif // STR_REGNEW

#ifdef STR_RECOVER
	} else if (strcasecmp(uid, STR_RECOVER) == 0) {

	    strlcpy(ruid, STR_RECOVER, IDLEN+1);
	    break;

#endif // STR_RECOVER

	} else if (is_validuserid(uid)) {
	    /* normal user */

            int valid_user = 1, unavailable = 0;

            /* load the user record */
            if (initcuser(uid) < 1 || !cuser.userid[0]) {
                valid_user = 0;
                // In the person SHM (or no SHM) but not read: person.svc
                // failed, which is not a wrong password.
                unavailable = !person_shm_ready() ||
                    person_shm_find_name(uid, NULL) != 0;
            }

            /* ask user for password, even the user does not exists. */
	    getdata(21, 0, MSG_PASSWD,
		    passbuf, sizeof(passbuf), NOECHO);

	    move (22, 0); clrtoeol();
	    outs("正在檢查密碼...");
	    move(22, 0); refresh();

	    /* prepare for later */
	    clrtoeol();

            int ok;
            if (unavailable) {
                outs(MSG_PERSON_UNAVAILABLE);
                ok = -2;
            } else if (!valid_user)
                ok = 0;
            else
                ok = person_login(21, passbuf);

            if (ok == 0) {

		if(is_validuserid(cuser.userid))
		    logattempt(cuser.userid , '-', login_start_time, fromhost);
		sleep(1);
		outs(ERR_PASSWD);

	    } else if (ok == -1) {

                logattempt(cuser.userid, '2', login_start_time, fromhost);
                // error message was printed by checkuser_2fa.
                refresh();
                sleep(1);

            } else if (ok == -2) {

                refresh();
                sleep(1);

            } else {
		strlcpy(ruid, cuser.userid, IDLEN+1);
		outs("密碼正確！ 開始登入系統...");
		move(22, 0); refresh();
		clrtoeol();
		break;
	    }
	} else {
	    outs(ERR_UID);
	}
    }

    // auth ok.
#ifdef DETECT_CLIENT
    LogClientCode();
#endif
}

static void
setup_utmp(int mode)
{
    /* NOTE, 在 getnewutmpent 之前不應該有任何 slow/blocking function */
    userinfo_t      uinfo = {0};
    uinfo.pid	    = currpid = getpid();
    uinfo.person_id = usernum;
    uinfo.mode	    = currstat = mode;

    uinfo.userlevel = cuser.userlevel;
    uinfo.lastact   = time(NULL);

    // only enable this after you've really changed talk.c to NOT use from_alias.
    uinfo.from_ip   = inet_addr(fromhost);

    STRLCPY(uinfo.userid, cuser.userid);
    STRLCPY(uinfo.nickname, cuser.nickname);
    STRLCPY(uinfo.from, fromhost);

    uinfo.invisible = (cuser.invisible % 2) && (!HasUserPerm(PERM_VIOLATELAW));
    uinfo.chatmsg	    = CHATMSG_NORMALIZE(cuser.chatmsg);

    // Our entry stays in this utmp SHM; a new one ends the session.
    require_utmp_shm();
    utmp_shm_follow = 0;
    getnewutmpent(&uinfo);

    //////////////////////////////////////////////////////////////////
    // 以下可以進行比較花時間的運算。
    //////////////////////////////////////////////////////////////////

    currmode = MODE_STARTED;
    UTMP->UTMPneedupdate = 1;

    mbs_sanitize(currutmp->nickname, sizeof(currutmp->nickname));

    if (IS_ENABLED(CONFIG_FROMD)) {
	// resolve fromhost
	int fd;
	if ((fd = toconnect(FROMD_ADDR)) >= 0) {
	    char *p, *ptr;
	    char buf[STRLEN] = {0};

	    write(fd, fromhost, strlen(fromhost));
	    shutdown(fd, SHUT_WR);

	    read(fd, buf, sizeof(buf) - 1); // keep trailing zero
	    close(fd);

	    // Check for newline separating source name and country
	    p = strtok_r(buf, "\n", &ptr);

	    // copy to currutmp
	    if (p) {
		STRLCPY(currutmp->from, p);

		// Did fromd send country name separately?
		p = strtok_r(NULL, "\n", &ptr);
		if (p)
		    STRLCPY(from_cc, p);
	    }
	}
    }

    /* Sync friend_online via friend.svc. */
    friend_load();

    nice(3);
}

static void welcome_msg(void)
{
    prints(ANSI_RESET "      歡迎您再度拜訪，上次您是從 "
	    ANSI_COLOR(1;33) "%s" ANSI_COLOR(0;37) " 連往本站。"
	    ANSI_CLRTOEND "\n", cuser.lasthost);
    pressanykey();
}

static void check_bad_login(void)
{
    char            genbuf[200];
    setuserfile(genbuf, FN_BADLOGIN);
    if (more(genbuf, NA) != -1) {
	move(b_lines - 3, 0);
	outs("通常並沒有辦法知道該ip是誰所有, "
		"以及其意圖(是不小心按錯或有意測您密碼)\n"
		"若您有帳號被盜用疑慮, 請經常更改您的密碼或使用加密連線");
	if (vans("您要刪除以上錯誤嘗試的記錄嗎? [Y/n] ") != 'n')
	    unlink(genbuf);
    }
}

void
check_bad_clients(void) {
    // check bad clients
    int i, y;
    char buf[STRLEN];
    FILE *fp;
    AUTO_STR(src, "bad_clients/%s", cuser.userid);
    if (!dashf(src))
	return;

    AUTO_STR(dest, "%s.reply", src);
    if (dashf(dest))
	return;

    vs_hdr2("安全系統", "異常發文確認");
    outs(ANSI_COLOR(1;33)
	 "親愛的使用者您好，我們發現您曾在 SYSOP 看板有如下的回文，\n"
	 "看起來像是使用了某些不正常的程式導致發文結果異常: \n" ANSI_RESET);
    fp = fopen(src, "rt");
    for (i = 0; i < (t_lines - 7) && fgets(buf, sizeof(buf), fp); i++) {
	outs(buf);
    }
    fclose(fp);
    outs(ANSI_RESET ANSI_COLOR(1;31) "\n"
	 "為了避免類似的問題再度發生，我們必須請您回答下列問題:" ANSI_RESET
         "\n");
    y = vgety();

    do {
	mvouts(y, 0, "請問您發文時使用的程式是？(例: MiuPTT, BBSReader,... "
               ANSI_COLOR(1;33) "若是手機請告知完整App名稱" ANSI_RESET ")\n");
	getdata(y+1, 0, "發文程式: ", buf, DISP_TTLEN, DOECHO);
	trim(buf);
        if (strcasecmp(buf, "手機App") == 0 || strcasecmp(buf, "手機 App") ==0 ||
            strcasecmp(buf, "App") == 0) {
            vmsgf("要完整名稱，不能寫 %s", buf);
            *buf = 0;
        }
    } while (strlen(buf) < 2);
    mvprints(y-1, 0, "發文程式: %s\n", buf); clrtobot();
    log_filef(dest, "program: %s\n", buf);

    do {
	getdata(y, 0, "發文時你是在信箱(m)回文還是在看板(b)上回文？ [m/b]: ",
		buf, 3, LCECHO);
    } while (*buf != 'm' && *buf != 'b');
    mvprints(y++, 0, "發文位置: %s", *buf == 'm' ? "信箱" : "看板");
    log_filef(dest, "location: %c %s\n",
	      *buf, *buf == 'm' ? "mailbox" : "board");

    do {
	mvouts(y, 0, "當時有任何異常的資訊可以提供給我們參考嗎？");
	getdata(y+1, 0, "其它: ", buf, DISP_TTLEN, DOECHO);
	trim(buf);
    } while (0);
    log_filef(dest, "info: %s\n", buf);

    vmsg("謝謝您的合作。如果您想提供更多資訊歡迎至" BN_BUGREPORT "報告");
}

static void append_log_recent_login()
{
    char logfn[PATHLEN];

    // Trim by whole lines: the entries are not all the same length (a
    // fromhost longer than 15 characters, or older formats), and cutting
    // them as fixed-size records left a broken line at the top.
    setuserfile(logfn, FN_RECENTLOGIN);
    rotate_text_logfile(logfn, SZ_RECENTLOGIN, 0.25);
    file_appendf(logfn, "%s %-15s\n", Cdatelite4(&login_start_time), fromhost);
}

static void check_mailbox_quota(void)
{
    if (!HasUserPerm(PERM_READMAIL))
        return;

    if (chkmailbox()) do {
        m_read();
    } while (chkmailbox_tidy_limit());
}

static void
user_login(void)
{
    struct tm       ptime, lasttime;
    int             nowusers, i;

    /* log usies */
    STATINC(STAT_MBBSD_ENTER);
    {
        // The client code and name go after the address, so the parsers
        // that take the address as the first field after the user id
        // (saveloginptt.pl, uquery.svc) still work.
        AUTO_STR(mesg, "%s cc=%08x%s%s", fromhost, get_client_code(),
                 client_ua_name[0] ? " ua=" : "", client_ua_name);
        log_usies("ENTER", mesg ? mesg : fromhost);
    }
#ifndef VALGRIND
    setproctitle("%s: %s", margs, cuser.userid);
#endif

    /* get local time */
    localtime4_r(&now, &ptime);
    localtime4_r(&cuser.lastlogin, &lasttime);

    redrawwin();

    if (!IS_ENABLED(CONFIG_MULTI_WELCOME_LOGIN)) {
	more("etc/Welcome_login", NA);
    } else {
	if (SHM->GV1.e.nWelcomes) {
	    more(TEMPFORMAT(80, "etc/Welcome_login.%d",
			    (int)((uint32_t)login_start_time %
				  (uint32_t)SHM->GV1.e.nWelcomes)), NA);
	}
    }

    refresh();

    nowusers = UTMP->UTMPnumber;
    int cur_max = __atomic_load_n(&SHM->max_user, __ATOMIC_ACQUIRE);
    while (nowusers > cur_max) {
	if (__atomic_compare_exchange_n(&SHM->max_user, &cur_max, nowusers,
	                                false, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE)) {
	    SHM->max_time = now;
	    break;
	}
    }

    do_aloha();
    ipc_init(currutmp->userid, currutmp->pid, get_utmp_slot(currutmp));

    if (cuser.userlevel) {
	move(t_lines - 4, 0);
	clrtobot();
	welcome_msg();

	append_log_recent_login();
	check_bad_login();
#ifdef USE_CHECK_BAD_CLIENTS
        check_bad_clients();
#endif
	check_register();
	pwcuLoginSave();	// is_first_login_of_today is only valid after pwcuLoginSave.
	// cuser.lastlogin 由 pwcuLoginSave 後值就變了，要看 last_login_time

	restore_backup();
	check_mailbox_quota();

        if (!HasUserPerm(PERM_BASIC)) {
            vs_hdr2("停權通知", "部份功能已被暫停使用");
            outs(ANSI_COLOR(1;31) "\n\n\t抱歉，你的帳號已被停權。\n"
                 "\t詳情請至 " STR_BAN_NOTICE_BOARDS " 看板搜尋你的 ID。\n" ANSI_RESET);
            pressanykey();
        }


    } else {
	// No userlevel - broken or suspended account.
	clear();
	outs("抱歉，您的帳號資料異常或已被停權。\n");
	pressanykey();
	exit(1);
    }

    if(ptime.tm_yday!=lasttime.tm_yday)
	STATINC(STAT_TODAYLOGIN_MAX);

    if (!PERM_HIDE(currutmp)) {
	/* If you wanna do incremental upgrade
	 * (like, added a function/flag that wants user to confirm againe)
	 * put it here.
	 * But you must use 'lasttime' because cuser.lastlogin
	 * is already changed.
	 */

	/* login time update */
	if(ptime.tm_yday!=lasttime.tm_yday)
	    STATINC(STAT_TODAYLOGIN_MIN);
    }

    if(HasUserFlag(UF_FAV_ADDNEW)) {
	fav_load();
	if (get_fav_root() != NULL) {
	    int num;
	    num = updatenewfav(1);
	    if (num > NEW_FAV_THRESHOLD &&
		vans(TEMPFORMAT(STRLEN, "找到 %d 個新看板，確定要加入我的最愛嗎？[y/N]", num)) != 'y') {
		fav_free();
		fav_load();
	    }
	}
    }

    for (i = 0; i < NUMVIEWFILE; i++)
    {
	if ((cuser.loginview >> i) & 1)
	{
	    const char *fn = loginview_file[(int)i][0];
            // fn == '\0': ignore; NULL: break;
	    if (!fn)
		break;

            switch (*fn) {
                case '\0':
                    // simply ignore it.
                    break;

                default:
                    // use NA+pause or YEA?
                    more(fn, YEA);
                    break;
	    }
	}
    }
}

void
do_aloha(void)
{
    if ((HasUserPerm(PERM_SYSOP) && HasUserPerm(PERM_SYSOPHIDE)) ||
        HasUserRole(ROLE_HIDE_FROM) || currutmp->invisible) {
        return;
    }
    friend_svc_login(currutmp->userid, currutmp->pid, get_utmp_slot(currutmp));
}

static void
do_term_init(int w, int h)
{
    term_init();
    term_set_size(w, h);
    initscr();
}

static int
start_client(struct ProgramOption *option)
{
#ifdef CPULIMIT_PER_DAY
    struct rlimit   rml;
    getrlimit(RLIMIT_CPU, &rml);
    rml.rlim_cur = CPULIMIT_PER_DAY;
    setrlimit(RLIMIT_CPU, &rml);
#endif

    STATINC(STAT_LOGIN);
    /* system init */
    nice(2);			/* Ptt: lower priority */
    login_start_time = time(0);
    currmode = 0;

    Signal(SIGHUP, abort_bbs);
    Signal(SIGTERM, abort_bbs);
    Signal(SIGPIPE, abort_bbs);

    // The first backtrace() loads libgcc_s (and mallocs): not in the handler.
    {
	void *frame;
	backtrace(&frame, 1);
    }
    Signal(SIGINT, abort_bbs_debug);
    Signal(SIGQUIT, abort_bbs_debug);
    Signal(SIGILL, abort_bbs_debug);
    Signal(SIGABRT, abort_bbs_debug);
    Signal(SIGFPE, abort_bbs_debug);
    Signal(SIGBUS, abort_bbs_debug);
    Signal(SIGSEGV, abort_bbs_debug);
#ifdef CPULIMIT_PER_DAY
    Signal(SIGXCPU, signal_xcpu_handler);
#endif

    // We expect the special user loading - register or recover - should be
    // finished within a timing window, otherwise abort.
    Signal(SIGALRM, abort_bbs);
    alarm(2400);

    now = time(0);

    // if flag_user contains an uid, it is already authorized.
    if (!option->flag_user[0])
    {
	// query user
	login_query(option->flag_user);
    }
    // process new, register, and load user data
    load_current_user(option->flag_user);
    last_login_time = cuser.lastlogin;	// keep a backup

    /* NOTE! 在 setup_utmp 之前, 不應該有任何 blocking/slow function,
     * 否則可藉機 race condition 達到 multi-login */
    /* 初始化 uinfo、flag、mode */
    setup_utmp(LOGIN);

    alarm(0);
    Signal(SIGALRM, SIG_IGN);

    // user_login includes viewing files via pager so it could take a long time.
    user_login();

    return 0;
}

static void
getremotename(const struct in_addr fromaddr, char *rhost)
{
    /* get remote host name */
    XAUTH_HOST(strcpy(rhost, (char *)inet_ntoa(fromaddr)));
}

static int
set_connection_opt(int sock)
{
    const int szrecv = 1024, szsend=4096;
    const struct linger lin = {0};

    // keep alive: server will check target connection (default 2 hours)
    const int on = 1;
    setsockopt(sock, SOL_SOCKET, SO_KEEPALIVE, (void*)&on, sizeof(on));

#if defined(SOL_TCP) && defined(TCP_KEEPIDLE)
    {
	const int idle = 300*2; // experimental, minimal keep alive check
	setsockopt(sock, SOL_TCP,    TCP_KEEPIDLE, (void*)&idle, sizeof(idle));
    }
#endif

    // fast close
    setsockopt(sock, SOL_SOCKET, SO_LINGER, &lin, sizeof(lin));

    // adjust transmission window
    setsockopt(sock, SOL_SOCKET, SO_RCVBUF, (void*)&szrecv, sizeof(szrecv));
    setsockopt(sock, SOL_SOCKET, SO_SNDBUF, (void*)&szsend, sizeof(szsend));

    return 0;
}

static int
set_bind_opt(int sock)
{
    const int on = 1;

    setsockopt(sock, SOL_SOCKET, SO_REUSEADDR, (void*)&on, sizeof(on));
    set_connection_opt(sock);

    return 0;
}

static int
bind_port(int port)
{
    int    sock;
    struct sockaddr_in xsin;

    sock = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);

    set_bind_opt(sock);

    xsin.sin_family = AF_INET;
    xsin.sin_addr.s_addr = htonl(INADDR_ANY);
    xsin.sin_port = htons(port);
    if (bind(sock, (struct sockaddr *) & xsin, sizeof xsin) < 0) {
	syslog(LOG_ERR, "bbsd bind_port can't bind to %d", port);
	exit(1);
    }
    if (listen(sock, SOCKET_QLEN) < 0) {
	syslog(LOG_ERR, "bbsd bind_port can't listen to %d", port);
	exit(1);
    }
    return sock;
}


/*******************************************************/


static int	start_client (             struct ProgramOption *option);
static int      shell_login  (char *argv0, struct ProgramOption *option);
static int      daemon_login (char *argv0, struct ProgramOption *option);
static int      tunnel_login (char *argv0, struct ProgramOption *option);
static int      check_ban_and_load(int fd, struct ProgramOption *option,
                                   BanIpList *list, IPv4 addr,
                                   const char *override_ip);

// Without the utmp or person SHM (utmp.svc, person.svc down) nobody can log in.
#define MSG_NOSHM "系統維護中, 請稍後再來\r\n"
#define CHECK_NOSHM (-2)        /* check_ban_and_load(): no SHM */
// Refused connections stay open a while: closed at once, clients reconnect.
#define REFUSE_HOLD_SECS 5
#define REFUSE_HOLD_MAX  256

static void init(void)
{
    start_time = time(NULL);
    init_io();
    init_convert();

    /* avoid SIGPIPE */
    Signal(SIGPIPE, SIG_IGN);

    /* avoid erroneous signal from other mbbsd */
    Signal(SIGUSR1, SIG_IGN);
    Signal(SIGUSR2, SIG_IGN);

#ifdef __GLIBC__
    if (IS_ENABLED(CONFIG_CRITICAL_MEMORY)) {
	mallopt(M_MMAP_THRESHOLD, 1024 * 8);
	mallopt(M_MMAP_MAX, 0);
	mallopt(M_TRIM_THRESHOLD, 1024 * 8);
	mallopt(M_TOP_PAD, 0);
    } else {
	mallopt(M_TRIM_THRESHOLD, 1024 * 16);
	mallopt(M_TOP_PAD, 1024 * 4);
    }
#endif


}

static void usage(char *argv0)
{
    fprintf(stdout,
	    "Usage: %s { -d | -D } [options]\n"
	    "\n"
	    "daemon mode\n"
	    "\t-d                 use daemon mode, imply -t telnet\n"
	    "\t-n tunnel          enable tunnel mode, imply -d\n"
	    "\t-p port            listen port\n"
	    "\t-l fd              pre-listen fd\n"
	    "\t-f bindport_conf   read from configuration file\n"
	    "\n"
	    "non-daemon mode\n"
	    "\t-D                 use non-daemon mode, imply -t tty\n"
	    "\t-h hostip          hostip (default 127.0.0.1)\n"
	    "\t-u user            login as user directly without pw\n"
	    "\n"
	    "flags\n"
	    "\t-t type            terminal mode, telnet | tty\n"
	    "\t-e encoding        encoding (default big5), big5 | utf8\n"
	    "\n"
	    "testing flags\n"
	    "\t-F                 don't fork\n"
	    "\t-C                 don't check load\n"
	    "\n",
	    argv0
	  );
}

bool parse_bindport_conf(const char *path, struct ProgramOption *option)
{
    FILE *fp = fopen(path, "rt");
    char  buf[PATHLEN], vprogram[STRLEN], vport[STRLEN], vopt[STRLEN];
    int   port = 0;
    if (!fp)
	return false;

    while (fgets(buf, sizeof(buf), fp))
    {
	if (sscanf(buf, "%s%s", vprogram, vport) != 2 ||
	    strcmp(vprogram, "mbbsd") != 0)
	    continue;

	if (strcmp(vport, "tunnel") == 0)
	{
	    if (sscanf(buf, "%*s%*s%s", vopt) != 1 || !*vopt)
	    {
		fprintf(stderr, "error: invalid tunnel setting in %s.\r\n",
			path);
		exit(1);
	    }
	    option->tunnel_mode = true;
	    if (option->flag_tunnel_path)
	    {
		fprintf(stderr, "warning: ignore tunnel path specified in %s.\r\n",
			path);
		continue;
	    }
	    option->flag_tunnel_path = strdup(vopt);
	    continue;
	}

	// normal port?
	port = atoi(vport);
	if (!port)
	{
	    fprintf(stderr,"warning: unknown setting: %s\r\n", buf);
	    continue;
	}
	if (option->nport >= MAX_BINDPORT)
	{
	    fprintf(stderr, "too many port (>%d)\n", MAX_BINDPORT);
	    exit(1);
	}
	// add port
	option->port[option->nport++] = port;
    }

    fclose(fp);
    return true;
}

bool parse_argv(int argc, char *argv[], struct ProgramOption *option)
{
    int ch;
    bool given_mode = false;

    // init options
    memset(option, 0, sizeof(*option));
    option->flag_listenfd = -1;
    option->flag_checkload = true;

    while ((ch = getopt(argc, argv, "dn:p:f:l:Dt:h:e:bu:FC")) != -1) {
	switch (ch) {
	    case 'n':
		option->tunnel_mode = true;
		if (option->flag_tunnel_path)
		{
		    fprintf(stderr, "warning: changed tunnel path to %s.\r\n", optarg);
		}
		free(option->flag_tunnel_path);
		option->flag_tunnel_path = strdup(optarg);
		// reuse 'd' mode, no break here.
	    case 'd':
		given_mode = true;
		option->daemon_mode = true;
		option->term_mode = TermMode_TELNET;
		option->flag_fork = true;
		break;
	    case 'f':
		if (!parse_bindport_conf(optarg, option))
		{
		    perror(optarg);
		    exit(1);
		}
		break;
	    case 'p':
		if (option->nport < MAX_BINDPORT) {
		    int port = atoi(optarg);
		    option->port[option->nport++] = port;
		} else {
		    fprintf(stderr, "too many port (>%d)\n", MAX_BINDPORT);
		    exit(1);
		}
		break;
	    case 'l':
		option->flag_listenfd = atoi(optarg);
		break;
	    case 'D':
		given_mode = true;
		option->daemon_mode = false;
		option->term_mode = TermMode_TTY;
		break;
	    case 't':
		if (strcmp(optarg, "telnet") == 0) {
		    option->term_mode = TermMode_TELNET;
		} else if (strcmp(optarg, "tty") == 0) {
		    option->term_mode = TermMode_TTY;
		} else {
		    fprintf(stderr, "unknown type: %s\n", optarg);
		    exit(1);
		}
		break;
	    case 'h':
		STRLCPY(fromhost, optarg);
		break;
	    case 'e':
		if (strcmp(optarg, "big5") == 0) {
		    set_converting_type(CONV_BIG5);
		} else if (strcmp(optarg, "utf8") == 0) {
		    set_converting_type(CONV_UTF8);
		} else {
		    fprintf(stderr, "unknown encoding: %s\n", optarg);
		    exit(1);
		}
		break;
	    case 'u':
		STRLCPY(option->flag_user, optarg);
		break;
	    case 'F':
		option->flag_fork = false;
		break;
	    case 'C':
		option->flag_checkload = false;
		break;
	    default:
		fprintf(stderr, "unknown option -%c\n", ch);
		return false;
	}
    }

    if (!given_mode) {
	fprintf(stderr, "please specify -d or -D mode\n");
	return false;
    }

    if (option->daemon_mode) {

	if (option->flag_listenfd >= 0) {
	    if (option->nport != 1) {
		fprintf(stderr, "for pre-binded fd, you should give 1 port number (for information)\n");
		return false;
	    }
	}

	if ( option->tunnel_mode && option->nport)
	{
	    // should we do so?
	    signal_restart(SIGCHLD, reapchild);

	    // dual mode: we need to fork.
	    if (fork() == 0)
	    {
		// ports daemon
		option->tunnel_mode = false;
		free(option->flag_tunnel_path);
		option->flag_tunnel_path = NULL;
	    } else {
		// tunnel mode daemon
		option->nport = 0;
	    }
	}

	if ( option->tunnel_mode && option->nport != 0) {
	    fprintf(stderr, "you cannot bind ports port in tunnel mode.\n");
	    return false;
	}

	if (!option->tunnel_mode && option->nport == 0) {
	    fprintf(stderr, "don't forget specify port number (-p)\n");
	    return false;
	}

	if (option->nport > 1 && !option->flag_fork) {
	    fprintf(stderr, "you can bind only 1 port with non-fork flag\n");
	    return false;
	}
    }


    return true;
}

// A listener without utmp.svc or person.svc would take connections and
// refuse every login: wait a little for them at start (shmctl init does
// not wait for person.svc to build its SHM), else exit as without SHM.
static void
require_services_at_start(void)
{
    for (int i = 0; i < 30; i++) {
        if (utmp_shm_ready() && person_shm_ready() && person_svc_ping() == 0)
            return;
        sleep(1);
        utmp_shm_retry();
        person_shm_retry();
    }
    fprintf(stderr, "utmp.svc or person.svc is not up (%s): exit.\n",
            person_svc_last_error());
    exit(1);
}

int
main(int argc, char *argv[], char *envp[])
{
    bool oklogin = false;
    struct ProgramOption *option;

    init();

    option = (struct ProgramOption*) malloc(sizeof(struct ProgramOption));
    if (!parse_argv(argc, argv, option)) {
	usage(argv[0]);
	return 1;
    }
    initsetproctitle(argc, argv, envp);

    attach_SHM();
    if (option->daemon_mode)
	require_services_at_start();

    if (!option->daemon_mode)
	oklogin = shell_login (argv[0], option);
    else if (option->tunnel_mode)
	oklogin = tunnel_login(argv[0], option);
    else
	oklogin = daemon_login(argv[0], option);

    if (!oklogin) {
	free_program_option(option);
	return 0;
    }

    // The listener's failed tries (inherited) must not delay ours.
    utmp_shm_retry();
    person_shm_retry();
    if (!utmp_shm_ready() || !person_shm_ready()) {
	write(1, MSG_NOSHM, sizeof(MSG_NOSHM) - 1);
	sleep(REFUSE_HOLD_SECS);
	free_program_option(option);
	return 0;
    }

    do_term_init(option->term_width, option->term_height);

    if (option->tunnel_mode)
    {
	// force reset attribute because tunnel may not have enough time
	// to flush output...
	output(ANSI_RESET, sizeof(ANSI_RESET)-1);
	move(b_lines-1, 0);
	outs("登入中，請稍候...");
	doupdate();
    }

    start_client(option);
    free_program_option(option);
    is_login_ready = 1;
    site_on_login();

    // tail recursion!
    return main_menu();
}

static int
shell_login(char *argv0, struct ProgramOption *option)
{
    int fd;
    BanIpList *banip = NULL;

    STATINC(STAT_SHELLLOGIN);
    /* Give up root privileges: no way back from here */
    drop_privileges();
    chdir(BBSHOME);

#if defined(linux) && IS_ENABLED(CONFIG_DEBUG)
//    mtrace();
#endif

    /* Produce log. */
    listen_port = 22;

    SNPRINTF(margs, "%s ssh ", argv0);
    close(2);
    /* don't close fd 1, at least init_tty need it */
    if(((fd = OpenCreate("log/stderr", O_WRONLY | O_APPEND)) >= 0) &&
       fd != 2 ){
	dup2(fd, 2);
	close(fd);
    }

    init_tty();

    if (option->term_width <= 0 || option->term_height <= 0) {
        struct winsize ws;
        if (ioctl(0, TIOCGWINSZ, &ws) == 0) {
            if (ws.ws_col > 0)
                option->term_width = ws.ws_col;
            if (ws.ws_row > 0)
                option->term_height = ws.ws_row;
        }
    }

    // XXX overwrite fromhost here is better?
    if(getenv("SSH_CONNECTION") != NULL){
	char frombuf[50];
	sscanf(getenv("SSH_CONNECTION"), "%s", frombuf);
	STRLCPY(fromhost, frombuf);
    }

    // XXX shell_login 時 load banip table 比較慢, 所以用 cache.
    banip = cached_banip_list(FN_CONF_BANIP, FN_BANIP_CACHE);
    if (check_ban_and_load(0, option, banip, INADDR_ANY, fromhost)) {
	sleep(10);
	return 0;
    }
    banip = free_banip_list(banip);

#ifdef DETECT_CLIENT
    FNV1A_CHAR(123, client_code);
#endif
    return 1;
}

static int
tunnel_login(char *argv0, struct ProgramOption *option)
{
    int tunnel = 0, csock = 0;
    unsigned int pid;
    struct login_data dat = {0};
    char buf[PATHLEN];
    FILE *fp;

    /* setup standalone */
    start_daemon(option);
    pid = (unsigned int)getpid(); // the pid will be changed after start_daemon.
    if (IS_ENABLED(CONFIG_TUNNEL_AUTOREAP))
        // Let the kernel reap the children. Note they inherit SIG_IGN.
        signal(SIGCHLD, SIG_IGN);
    else
        signal_restart(SIGCHLD, reapchild);

    assert( option->flag_tunnel_path &&
	   *option->flag_tunnel_path);

    tunnel = toconnect(option->flag_tunnel_path);
    if (tunnel < 0)
    {
	syslog(LOG_ERR, "mbbsd tunnel connection failed: %s\n",
		option->flag_tunnel_path);
	exit(1);
    }

    /* Give up root privileges: no way back from here */
    drop_privileges();
    chdir(BBSHOME);

    // log pid
    SNPRINTF(buf, "run/mbbsd.%s.%u.pid", "tunnel",pid);
    if ((fp = fopen(buf, "w"))) {
	fprintf(fp, "%u\n", pid);
	fclose(fp);
    }

    // XXX on Linux, argv0 will change if you setproctitle.
    STRLCPY(buf, argv0);

    /* proctitle */
#ifndef VALGRIND
    SNPRINTF(margs, "%s tunnel(%u) ", buf, pid);
    setproctitle("%s: listening ", margs);
#endif

    /* main loop */
    while( 1 )
    {
	csock = recv_remote_fd(tunnel, option->flag_tunnel_path);

	// XXX use continue or return herer?
	if (csock < 0)
	{
	    return 0;
	}
	if (toread(tunnel, &dat, sizeof(dat)) < 0 ||
	    towrite(tunnel, &dat.ack, sizeof(dat.ack)) < 0)
	    return 0;

	assert(dat.cb == sizeof(dat));

	// optimize connection
	set_connection_opt(csock);

	// mbbsd is using blocking mode (tunnel daemon may use non-blocking mode)
	fcntl(csock, F_SETFL, fcntl(csock, F_GETFL) & ~O_NONBLOCK);

	if (option->flag_fork) {
	    if (fork() == 0)
		break;
	    else
		close(csock);
	}
    }
    /* here is only child running */

#ifndef VALGRIND
    SNPRINTF(margs, "%s tunnel(%u)-%s ", buf, pid, dat.port);
    setproctitle("%s: ...login wait... ", margs);
#endif
    close(tunnel);
    dup2(csock, 0);
    close(csock);
    dup2(0, 1);

    STRLCPY(option->flag_user, dat.userid);
    STRLCPY(fromhost, dat.hostip);
    STRLCPY(client_ua_name, dat.ua_name);
    listen_port = atoi(dat.port);
    option->term_width  = dat.t_cols;
    option->term_height = dat.t_lines;

    if (dat.encoding)
	set_converting_type(dat.encoding);

    telnet_init(0);

#ifdef DETECT_CLIENT
    telnet_turnoff_client_detect();
    client_code = dat.client_code;  // use the client code detected by remote daemon
    LogClientCode();
#endif

    return 1;
}

static int
daemon_login(char *argv0, struct ProgramOption *option)
{
    int             msock = 0, csock;	/* socket for Master and Child */
    FILE           *fp;
    int             len_of_sock_addr, overloading = 0;
    char            buf[256];
#if OVERLOADBLOCKFDS
    int             blockfd[OVERLOADBLOCKFDS];
    int             nblocked = 0;
#endif
    BanIpList      *banip = NULL;
    struct sockaddr_in xsin;
    struct { int fd; time_t until; } held[REFUSE_HOLD_MAX];
    int             nheld = 0;
    xsin.sin_family = AF_INET;

    /* setup standalone */
    start_daemon(option);
    signal_restart(SIGCHLD, reapchild);

    /* port binding */
    if (option->flag_listenfd < 0) {
	int i;
	assert(option->nport > 0);
	for (i = 0; i < option->nport; i++) {
	    listen_port = option->port[i];
	    if (i == option->nport - 1 || fork() == 0) {
		if( (msock = bind_port(listen_port)) < 0 ){
		    syslog(LOG_ERR, "mbbsd bind_port failed.\n");
		    exit(1);
		}
		break;
	    }
	}
    } else {
	msock = option->flag_listenfd;
	assert(option->nport == 1);
	listen_port = option->port[0];
    }

    /* Give up root privileges: no way back from here */
    drop_privileges();
    chdir(BBSHOME);

    /* proctitle */
#ifndef VALGRIND
    SNPRINTF(margs, "%s %d ", argv0, listen_port);
    setproctitle("%s: listening ", margs);
#endif

    // Load ban ip table.
    banip = load_banip_list(FN_CONF_BANIP, NULL);

#ifdef PRE_FORK
    if (option->flag_fork) {
	if( listen_port == 23 ){ // only pre-fork in port 23
	    int i;
	    for( i = 0 ; i < PRE_FORK ; ++i )
		if( fork() <= 0 )
		    break;
	}
    }
#endif

    SNPRINTF(buf, "run/mbbsd.%d.%d.pid", listen_port, (int)getpid());
    if ((fp = fopen(buf, "w"))) {
	fprintf(fp, "%d\n", (int)getpid());
	fclose(fp);
    }

    /* main loop */
    while( 1 ){
	// Wake at least once a second to let held connections go.
	if (nheld) {
	    struct pollfd pfd = { .fd = msock, .events = POLLIN };
	    time_t t;
	    int i, j;

	    poll(&pfd, 1, 1000);
	    t = time(NULL);
	    for (i = j = 0; i < nheld; i++) {
		if (held[i].until <= t)
		    close(held[i].fd);
		else
		    held[j++] = held[i];
	    }
	    nheld = j;
	    if (!(pfd.revents & POLLIN))
		continue;
	}

	len_of_sock_addr = sizeof(xsin);
	if ( (csock = accept(msock, (struct sockaddr *)&xsin,
			(socklen_t *)&len_of_sock_addr)) < 0 ) {
	    if (errno != EINTR)
		sleep(1);
	    continue;
	}

        overloading = check_ban_and_load(csock, option, banip,
                                         xsin.sin_addr.s_addr,
                                         NULL);
	if (overloading == CHECK_NOSHM) {
	    if (nheld == REFUSE_HOLD_MAX) {
		close(held[0].fd);
		memmove(held, held + 1, sizeof(held[0]) * --nheld);
	    }
	    held[nheld].fd = csock;
	    held[nheld++].until = time(NULL) + REFUSE_HOLD_SECS;
	    continue;
	}
#if OVERLOADBLOCKFDS
	if( (!overloading && nblocked) ||
	    (overloading && nblocked == OVERLOADBLOCKFDS) ){
	    int i;
	    for( i = 0 ; i < OVERLOADBLOCKFDS ; ++i )
		if( blockfd[i] != csock && blockfd[i] != msock )
		    /* blockfd[i] should not be msock, but it happened */
		    close(blockfd[i]);
	    nblocked = 0;
	}
#endif

	if( overloading ){
#if OVERLOADBLOCKFDS
	    blockfd[nblocked++] = csock;
#else
	    close(csock);
#endif
	    continue;
	}

	if (option->flag_fork) {
	    if (fork() == 0)
		break;
	    else
		close(csock);
	} else {
	    break;
	}
    }
    /* here is only child running */

#ifndef VALGRIND
    setproctitle("%s: ...login wait... ", margs);
#endif
    close(msock);
    // Not the session's: they would stay open as long as it does.
    while (nheld > 0)
	close(held[--nheld].fd);
    dup2(csock, 0);
    close(csock);
    dup2(0, 1);

    // Free the ban ip resource list.
    banip = free_banip_list(banip);

    XAUTH_GETREMOTENAME(getremotename(xsin.sin_addr, fromhost));
    telnet_init(1);
    return 1;
}

/*
 * check if we're banning login and if the load is too high. if login is
 * permitted, return 0; else CHECK_NOSHM without the SHMs, or -1; approriate
 * message is output to fd.
 */
static int
check_ban_and_load(int fd, struct ProgramOption *option,
                   BanIpList *banip, IPv4 addr, const char *override_ip)
{
    FILE           *fp;
    static time4_t   chkload_time = 0;
    static int      overload = 0;	/* overload or banned, update every 1
					 * sec  */
    static int      banned = 0;
    static int      noshm = 0;

    if (banip) {
        const char *msg = override_ip ? in_banip_list(banip, override_ip) :
                                        in_banip_list_addr(banip, addr);
        if (msg) {
            write(fd, msg, strlen(msg));
            return -1;
        }
    }

    // if you have your own banner, define as INSCREEN in pttbbs.conf
    // if you don't want anny benner, define NO_INSCREEN
#ifndef INSCREEN
#define INSCREEN "【" BBSNAME "】◎(" MYHOSTNAME ", " MYIP ") \r\n"
#endif
    if (IS_ENABLED(CONFIG_INSCREEN))
        write(fd, INSCREEN, sizeof(INSCREEN));

    if ((time(0) - time4_to_time(chkload_time)) > 1) {
	overload = 0;
	banned = 0;
	noshm = !utmp_shm_ready() || !person_shm_ready();

	if (noshm)
	    ;
	else if(cpuload(NULL) > MAX_CPULOAD)
	    overload = 1;
	else if (UTMP->UTMPnumber >= MAX_ACTIVE ||
		 (IS_ENABLED(CONFIG_DYMAX_ACTIVE) &&
		  SHM->GV1.e.dymaxactive > 2000 &&
		  UTMP->UTMPnumber >= SHM->GV1.e.dymaxactive)) {
	    __atomic_fetch_add(&SHM->GV1.e.toomanyusers, 1, __ATOMIC_RELAXED);
	    overload = 2;
	} else if(!access(BBSHOME "/" BAN_FILE, R_OK))
	    banned = 1;

	chkload_time = time(0);
    }

    if (!option->flag_checkload)
	overload = 0;

#ifdef ADMIN_PORT
    if (listen_port == ADMIN_PORT)
        overload = 0;
#endif

    if (noshm)
	write(fd, MSG_NOSHM, sizeof(MSG_NOSHM) - 1);
    else if(overload == 1)
	write(fd, "系統過載, 請稍後再來\r\n", 22);
    else if(overload == 2)
	write(fd, "由於人數過多，請您稍後再來。", 28);
    else if (banned && (fp = fopen(BBSHOME "/" BAN_FILE, "r"))) {
	char     buf[256];
	while (fgets(buf, sizeof(buf), fp))
	    write(fd, buf, strlen(buf));
	fclose(fp);
    }

    if (noshm)
	return CHECK_NOSHM;
    if (banned || overload)
	return -1;

    return 0;
}

// vim: sw=4
