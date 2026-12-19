#include "bbs.h"
#include <sys/wait.h>
#include <string.h>
#include <inttypes.h>

extern SHM_t   *SHM;

/* utmp -------------------------------------------------------------------- */
int utmpfix(int argc, char **argv)
{
    if (dashf("bin/utmp.ctl")) {
        char cmd[PATHLEN * 2];
        strlcpy(cmd, "bin/utmp.ctl fix", sizeof(cmd));
        for (int i = 1; i < argc; i++) {
            strlcat(cmd, " ", sizeof(cmd));
            strlcat(cmd, argv[i], sizeof(cmd));
        }
        return system(cmd);
    }
    fprintf(stderr, "Error: bin/utmp.ctl not found. Please build service/utmp first.\n");
    return 1;
}

int utmpsortd(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    if (dashf("bin/utmp.svc")) {
        puts("Starting utmp.svc...");
        return system("bin/utmp.svc");
    }
    require_utmp_shm();
    utmp_update();
    puts("utmp_update done (utmp.svc not found)");
    return 0;
}
/* end of utmp ------------------------------------------------------------- */

char *CTIMEx(char *buf, time4_t t)
{
    strlcpy(buf, ctime4(&t), 32);
    buf[strlen(buf) - 1] = 0;
    return buf;
}
int utmpstatus(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    if (dashf("bin/utmp.ctl"))
        return system("bin/utmp.ctl status");
    require_utmp_shm();
    time_t  now;
    char    upbuf[64], nowbuf[64];
    now = time(NULL);
    CTIMEx(upbuf,  UTMP->UTMPuptime);
    CTIMEx(nowbuf, now);
    printf("now:        %s\n", nowbuf);
    printf("uptime:     %s\n", upbuf);
    printf("number:     %d\n", UTMP->UTMPnumber);
    printf("busystate:  %d\n", UTMP->UTMPbusystate);
    return 0;
}

int utmpreset(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    if (dashf("bin/utmp.ctl"))
        return system("bin/utmp.ctl reset");
    require_utmp_shm();
    UTMP->UTMPbusystate=0;
    utmpstatus(0, NULL);
    return 0;
}

#define TIMES	10
int utmpwatch(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    if (dashf("bin/utmp.ctl"))
        return system("bin/utmp.ctl watch");
    require_utmp_shm();
    int     i;
    while( 1 ){
	for( i = 0 ; i < TIMES ; ++i ){
	    usleep(300);
	    if( !UTMP->UTMPbusystate )
		break;
	    puts("busying...");
	}
	if( i == TIMES ){
	    puts("reset!");
	    UTMP->UTMPbusystate = 0;
	}
    }
    return 0;
}

int utmpnum(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    if (dashf("bin/utmp.ctl"))
        return system("bin/utmp.ctl num");
    require_utmp_shm();
    printf("%d.0\n", UTMP->UTMPnumber);
    return 0;
}

/* SHM->GV1 is upstream, SHM->GV2 is site local; off is from the start of SHM. */
#define GV_ENTRY(gv, f) { #gv, #f, offsetof(SHM_t, gv.e.f) + \
    0 * sizeof(char[sizeof(((SHM_t *)0)->gv.e.f) == sizeof(int) ? 1 : -1]) }
static const struct {
    const char  *gv;
    const char  *name;
    size_t       off;
} GVtbl[] = {
    GV_ENTRY(GV1, dymaxactive),
    GV_ENTRY(GV1, toomanyusers),
    GV_ENTRY(GV1, noonlineuser),
    GV_ENTRY(GV1, nWelcomes),
    GV_ENTRY(GV1, shutdown),
    GV_ENTRY(GV1, person_svc),

    GV_ENTRY(GV2, site_version),
};
#undef GV_ENTRY

_Static_assert(sizeof(((SHM_t *)0)->GV1) == 16 * sizeof(int), "GV1 overflow");
_Static_assert(sizeof(((SHM_t *)0)->GV2) == 16 * sizeof(int), "GV2 overflow");

static int *gv_var(int i)
{
    return (int *)((char *)SHM + GVtbl[i].off);
}

int showglobal(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    for (int i = 0; i < (int)ARRAY_SIZE(GVtbl); i++)
        printf("%s.%s = %d\n", GVtbl[i].gv, GVtbl[i].name, *gv_var(i));
    return 0;
}

int setglobal(int argc, char **argv)
{
    int value;
    if (argc != 3) {
        puts("usage: shmctl setglobal <name> newvalue");
        return 1;
    }
    value = atoi(argv[2]);

    for (int i = 0; i < (int)ARRAY_SIZE(GVtbl); i++)
        if (strcmp(GVtbl[i].name, argv[1]) == 0) {
            int *v = gv_var(i);
            printf("%s.%s = %d -> ", GVtbl[i].gv, GVtbl[i].name, *v);
            printf("%d\n", *v = value);
            return 0;
        }
    printf("SHM global variable %s not found\n", argv[1]);
    return 1;
}

int listpid(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    int     i;
    require_utmp_shm();
    for( i = 0 ; i < USHM_SIZE ; ++i )
	if( UTMP->uinfo[i].pid > 0 )
	    printf("%d\n", UTMP->uinfo[i].pid);
    return 0;
}

int listbrd(int argc, char **argv)
{
    int     i = 0;

    if (argc == 2) 
	i = atoi(argv[1]);

    if(i > 0 && i < MAX_BOARD) 
    {
	int di = i;

	/* print details */
	boardheader_t b = bcache[di-1];
	printf("brdname(bid):\t%s\n", b.brdname);
	printf("bclass:\t%s\n", b.bclass);
	printf("desc:\t%s\n", b.desc);
	char bm_buf[BOARD_MODERATORS_FORMAT_SIZE];
	printf("BM:\t%s\n", board_format_moderators(&b, bm_buf, sizeof(bm_buf)));
	if (b.moderator_notes[0])
	    printf("moderator_notes:\t%s\n", b.moderator_notes);
	printf("brdattr:\t%08x ", b.brdattr);

#define SHOWBRDATTR(x) if(b.brdattr & x) printf(#x " ");

	// SHOWBRDATTR(BRD_NOZAP);
	SHOWBRDATTR(BRD_NOCOUNT);
	//SHOWBRDATTR(BRD_NOTRAN);
	SHOWBRDATTR(BRD_GROUPBOARD);
	SHOWBRDATTR(BRD_HIDE);
	SHOWBRDATTR(BRD_POSTMASK);
	SHOWBRDATTR(BRD_ANONYMOUS);
	SHOWBRDATTR(BRD_DEFAULTANONYMOUS);
	SHOWBRDATTR(BRD_NOCREDIT);
	SHOWBRDATTR(BRD_PETITION);
	SHOWBRDATTR(BRD_WARNEL);
	SHOWBRDATTR(BRD_TOP);
	SHOWBRDATTR(BRD_NO_COMMENTS);
	// SHOWBRDATTR(BRD_BLOG);
	SHOWBRDATTR(BRD_BMCOUNT);
	SHOWBRDATTR(BRD_NO_DOWNVOTE);
	//SHOWBRDATTR(BRD_LOCALSAVE);
	SHOWBRDATTR(BRD_RESTRICTEDPOST);
	SHOWBRDATTR(BRD_NOREG_CAN_POST);
	SHOWBRDATTR(BRD_COOLDOWN);
	SHOWBRDATTR(BRD_CPLOG);
	SHOWBRDATTR(BRD_NO_FAST_COMMENT);
	SHOWBRDATTR(BRD_COMMENT_SHOWIP);
	SHOWBRDATTR(BRD_OVER18);
	SHOWBRDATTR(BRD_NOREPLY);
	SHOWBRDATTR(BRD_ALIGNEDCMT);
	SHOWBRDATTR(BRD_NOSELFDELPOST);
	SHOWBRDATTR(BRD_BM_MASK_CONTENT);
	SHOWBRDATTR(BRD_SCORE);
	SHOWBRDATTR(BRD_COMMENT_READONLY);

	printf("\n");

        printf("post_limit_logins:\t%d\n", b.post_limit_logins);
        printf("post_limit_badpost:\t%d\n", b.post_limit_badpost);
        printf("level:\t%d\n", b.level);
        printf("gid:\t%d\n", b.gid);
        int nkids = board_children_raw(di, BRD_GROUP_LL_TYPE_NAME, NULL, 0);
        printf("children:\t%d\n", nkids);
        printf("nuser:\t%d\n", getbrt(di)->nuser);
        printf("---- children: ---- \n");
        if (nkids > 0) {
            int *kids = calloc(nkids, sizeof(int));
            int got = kids ? board_children_raw(di, BRD_GROUP_LL_TYPE_NAME, kids, nkids) : 0;
            if (got > nkids)
                got = nkids;
            for (i = 0; i < got; i++) {
                int cbid = BCHILD_BID(kids[i]);
                int is_link = BCHILD_IS_LINK(kids[i]);
                if (cbid < 1 || cbid > MAX_BOARD || !bcache[cbid - 1].brdname[0])
                    continue;
                char bm_buf[BOARD_MODERATORS_FORMAT_SIZE];
                board_format_moderators(&bcache[cbid - 1], bm_buf, sizeof(bm_buf));
                printf("%4d %-13s%-5.5s %-25.25s%s%s\n",
                        cbid, bcache[cbid - 1].brdname, bcache[cbid - 1].bclass,
                        bm_buf, is_link ? "[link] " : "", bcache[cbid - 1].desc);
            }
            free(kids);
        }
    } else
    for( i = 0 ; i < MAX_BOARD ; ++i )
    {
	if(bcache[i].brdname[0]) {
            char bm_buf[BOARD_MODERATORS_FORMAT_SIZE];
            board_format_moderators(&bcache[i], bm_buf, sizeof(bm_buf));
	    printf("%03d %-13s%-5.5s %-25.25s%s\n", i+1, bcache[i].brdname, bcache[i].bclass, bm_buf, bcache[i].desc);
        }
    }
    return 0;
}

int fixbrd(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    int     i = 0;

    for( i = 0 ; i < MAX_BOARD ; ++i )
    {
	if(!bcache[i].brdname[0])
	    continue;
	/* do whatever you wanna fix below. */
    }
    return 0;
}

int bBMC(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    /* Deprecated: board moderators are stored in boardheader_t.moderators */
    return 0;
}

#define CONDITIONAL_SVC(tag, name) IF_ENABLED(CONFIG_##tag##_SVC, name,)

int start_services()
{
    int err = 0;
    const char *services[] = {
        "person",  // first: the others ask it about accounts
        "utmp", "friend", "search", "stat", "ipc",
        // Before mailer.svc, which delivers into it.
        IF_ENABLED(CONFIG_MAILBOX, "mailbox",)
        "mailer",
        "register",  // after mailer.svc, which sends its codes
        CONDITIONAL_SVC(ENTROPY, "entropy")
        CONDITIONAL_SVC(ACTIVITY, "activity")
        CONDITIONAL_SVC(CONTENT, "content")
        CONDITIONAL_SVC(UQUERY, "uquery")
        IF_ENABLED(CONFIG_NEST, "nest",)
        "poll",
        "gem",
        "readmark",
    };

    for (size_t i = 0; i < ARRAY_SIZE(services); i++) {
        const char *name = services[i];
        char rchar = ' ';
        AUTO_STR(path, "bin/%s.svc", name);
        if (!dashf(path)) {
            rchar = '-';
            err++;
        } else {
            AUTO_STR(cmd, "%s >/dev/null", path);
            // All svc should return 0 on success, 1 if a previous service is
            // still serving.
            int r = system(cmd);
            if (r < 0 || !WIFEXITED(r)) {
                rchar = '!';
                err++;
            } else if (WEXITSTATUS(r) == 0 || WEXITSTATUS(r) == 1) {
                rchar = '+';
            } else {
                rchar = '?';
                err++;
            }
        }
        fprintf(stderr, "%c%s", rchar, name);
    }
    return err;
}

// Creates the SHM, or checks the one there; the person SHM is person.svc's.
static void
setup_shm(void)
{
    int is_new = 0;
    SHM = create_shm(&is_new);
    if (!SHM) {
        fprintf(stderr, "Error: cannot create or attach SHM.\n");
        exit(1);
    }

    // version 0: the SHM exists but was never initialized
    if (is_new || SHM->version == 0) {
        SHM->loaded = 0;
        SHM->version = SHM_VERSION;
        SHM->size    = sizeof(SHM_t);
        SHM->GV1.e.person_svc = 1;  // person.svc keeps the accounts
    }

    if (SHM->version != SHM_VERSION || SHM->size != sizeof(SHM_t)) {
        fprintf(stderr, "Error: SHM version %d size %d, want %d size %d.\n"
                "Stop the BBS and remove the old SHM (%s) first.\n",
                SHM->version, SHM->size, SHM_VERSION, (int)sizeof(SHM_t),
                SHM_NAME);
        exit(1);
    }

    if (!SHM->loaded) {
        SHM->today_is[0] = '\0';
        SHM->loaded = 1;
    }
}

static int
do_shm_init(int force_reset, int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    if (force_reset) {
        puts("resetting existing SHM in-place...");
        attach_SHM();
        if (SHM) {
            SHM->Bbusystate = 0;
            SHM->Pbusystate = 0;
            SHM->loaded = 0;
            SHM->today_is[0] = '\0';
        }
    }

    // The scratch of processes gone (tmp/ is only for scratch).
    printf("cleaning tmp/: %d removed\n", scratch_purge(stdout));

    puts("setting up SHM...");
    setup_shm();
    attach_SHM();

    puts("loading bcache...");
    reload_bcache();

    if (force_reset) {
        // Retired, not cleared in-place: the sessions on it must end.
        puts("retiring utmp SHM (sessions dropped)...");
        if (!utmp_shm_reset())
            puts("no utmp SHM; start_services starts utmp.svc.");
        if (dashf("bin/utmp.ctl")) {
            puts("restarting utmp.svc...");
            if (system("bin/utmp.ctl restart >/dev/null") != 0)
                fputs("utmp.svc did not restart; start_services starts it.\n", stderr);
        }
    }

    puts("\nstarting BBS services...");
    start_services();
    puts("\n");

    // As bin/account does each hour: the notes come from gem.svc.
    struct tm tm;
    time_t t = time(NULL);
    localtime_r(&t, &tm);
    reload_pttcache();
    if (reload_today_is(tm.tm_hour) < 0)
        puts("no etc/today_is yet (bin/account writes it at midnight)");
    return 0;
}

int SHMinit(int argc, char **argv)
{
    return do_shm_init(0, argc, argv);
}

int SHMreset(int argc, char **argv)
{
    return do_shm_init(1, argc, argv);
}

int SHMrebuild_utmp(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    if (dashf("bin/utmp.ctl"))
        return system("bin/utmp.ctl rebuild");
    require_utmp_shm();
    printf("Rebuilding utmp_user table in-place from active sessions (%d online)...\n", UTMP->UTMPnumber);
    init_utmp_user();
    puts("Done. utmp_user table rebuilt cleanly.");
    return 0;
}

int hotboard(int argc, char **argv)
{
#define isvisiableboard(bptr)                                              \
        ((bptr)->brdname[0] &&                                             \
         !((bptr)->brdattr & BRD_GROUPBOARD) &&                            \
	 !(((bptr)->brdattr & (BRD_HIDE | BRD_TOP)) ||                     \
	   ((bptr)->level && !((bptr)->brdattr & BRD_POSTMASK) &&          \
	    ((bptr)->level &                                               \
	     ~(PERM_BASIC|PERM_CHAT|PERM_PAGE|PERM_POST|PERM_ACCEPTED)))))

    int     ch, topn = 20, i, nbrds, j, k, nusers;
    struct bs {
	int     nusers;
	boardheader_t *b;
    } *brd;

    while( (ch = getopt(argc, argv, "t:h")) != -1 )
	switch( ch ){
	case 't':
	    topn = atoi(optarg);
	    if( topn <= 0 ){
		goto hotboardusage;
		return 1;
	    }
	    break;
	case 'h':
	default:
	hotboardusage:
	    fprintf(stderr,
		    "usage: shmctl hotboard [-t topn]\n"
		    "    -t topn: # of boards to list. Default: -t %d\n",
		20);
	    return 1;
	}

    brd = (struct bs *)malloc(sizeof(struct bs) * topn);
    brd[0].b = &SHM->bcache[0];
    brd[0].nusers = brd[0].b->brdname[0] ? SHM->brt[0].nuser : 0;
    nbrds = 1;

    for( i = 1 ; i < MAX_BOARD ; ++i )
	if( (isvisiableboard(&SHM->bcache[i])) &&
	    (nbrds != topn ||
	     SHM->brt[i].nuser > brd[nbrds - 1].nusers) ){

	    nusers = SHM->brt[i].nuser; // no race ?
	    // insert after the last entry with more users
	    for( k = nbrds - 1 ; k >= 0 ; --k )
		if( brd[k].nusers > nusers )
		    break;

	    // Make room at k + 1. While the list is not full it grows by one,
	    // so the last entry moves down too; once full, the last one drops.
	    if( nbrds < topn )
		++nbrds;
	    for( j = nbrds - 1 ; j > k + 1 ; --j )
		brd[j] = brd[j - 1];
	    brd[k + 1].nusers = nusers;
	    brd[k + 1].b = &SHM->bcache[i];
	}

    for( i = 0 ; i < nbrds ; ++i )
	printf("%05d|%-12s|%-5.5s|%s\n",
	       brd[i].nusers, brd[i].b->brdname, brd[i].b->bclass, brd[i].b->desc);
    return 0;
}

int usermode(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    int     i, modes[MAX_MODES];
    memset(modes, 0, sizeof(modes));
    require_utmp_shm();
    for( i = 0 ; i < USHM_SIZE ; ++i )
	if( UTMP->uinfo[i].userid[0] )
	    ++modes[ (int)UTMP->uinfo[i].mode ];

    for( i = 0 ; i < MODE_MAX ; ++i )
	printf("%03d|%05d|%s\n", i, modes[i], ModeTypeTable[i]);
    return 0;
}

int torb(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    reload_bcache();
    puts("bcache reloaded");
    return 0;
}

int touchbtotal_cmd(int argc, char **argv)
{
    int force_set = 0, rc = 0;

    if (argc > 1 && strcmp(argv[1], "-s") == 0) {
	force_set = 1;
	argc--;
	argv++;
    }
    if (argc < 2 || strcmp(argv[1], "-h") == 0) {
	fprintf(stderr, "usage: shmctl touchbtotal [-s] board_name ...\n");
	return 1;
    }
    for (int i = 1; i < argc; i++) {
	int bid = SHM->Bnumber > 0 ? getbnum(argv[i]) : 0;
	if (bid <= 0) {
	    fprintf(stderr, "ERR: board `%s' not found\n", argv[i]);
	    rc = 1;
	    continue;
	}
	if (force_set)
	    setbtotal(bid);
	else
	    touchbtotal(bid);
    }
    return rc;
}

void
lockbcache(void)
{
    int     i;
    for (i = 0; i < 10; ++i) {
	if (__sync_bool_compare_and_swap(&SHM->Bbusystate, 0, 1))
	    return;
	printf("SHM->Bbusystate is currently locked (value: %d). "
		"please wait... ", SHM->Bbusystate);
	sleep(1);
    }
    puts("steal bcache lock\n");
    SHM->Bbusystate = 1;
}

void unlockbcache(void)
{
    SHM->Bbusystate = 0;
}

int fixbcache(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    int     fd, bid, changed = 0;
    boardheader_t bh;

    if( (fd = open(FN_BOARD, O_RDONLY)) < 0 ){
	perror("open .BRD");
	return 1;
    }

    for( bid = 0 ;
	 (bid < MAX_BOARD && read(fd, &bh, sizeof(bh)) == sizeof(bh)) ;
	 ++bid ){
	if( strcmp(bh.brdname, bcache[bid].brdname) != 0 ){
	    printf("bid: %d, brdname not match(.BRD: %s, bcache: %s). "
		   "fix it!\n",
		   bid + 1, bh.brdname, bcache[bid].brdname);
	    changed = 1;
	    lockbcache();
	    bcache[bid] = bh;
	    unlockbcache();

	    setbottomtotal(bid + 1);
	}
    }
    close(fd);
    if( changed ){
	puts("re-sort bcache");
	sort_bcache();
    }
    return 0;
}
int expireboardsr(int argc, char **argv){
    int i;

    if(argc < 2){
	puts("no board specified");
	return 0;
    }

    time_t now = time(NULL);
    for(i = 1; i < argc; ++i){
	int bid = getbnum(argv[i]);
	boardheader_t *bp;
	if (!bid || !(bp = getbcache(bid))) {
	    printf("board '%s' not found\n", argv[i]);
	    continue;
	}

	int64_t prev_expire = board_sr_version(bid);
	board_touch_sr(bid, now);

	printf("%s processed: %" PRId64 " -> %" PRId64 "\n", bp->brdname,
		prev_expire, board_sr_version(bid));
    }
    return 0;
}

int rlfcache(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    reset_max_user();
    puts("max_user reset");
    return 0;
}

int rlpttcache(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    reload_pttcache();
    puts("pttcache reloaded");
    return 0;
}

int showstat(int argc GCC_UNUSED, char *argv[])
{
    int i;
    int flag_clear=0;
    const char *stat_desc[]={
	"STAT_LOGIN",
	"STAT_SHELLLOGIN",
	"STAT_VEDIT",
	"STAT_TALKREQUEST",
	"STAT_WRITEREQUEST",
	"STAT_MORE",
	"STAT_SYSWRITESOCKET",
	"STAT_SYSSELECT",
	"STAT_SYSREADSOCKET",
	"STAT_DOSEND",
	"STAT_SEARCHUSER",
	"STAT_THREAD",
	"STAT_SELECTREAD",
	"STAT_QUERY",
	"STAT_DOTALK",
	"STAT_FRIENDDESC",
	"STAT_FRIENDDESC_FILE",
	"STAT_PICKMYFRIEND",
	"STAT_PICKBFRIEND",
	"STAT_GAMBLE",
	"STAT_DOPOST",
	"STAT_READPOST",
	"STAT_COMMENT",
	"STAT_TODAYLOGIN_MIN",
	"STAT_TODAYLOGIN_MAX",
	"STAT_SIGINT",
	"STAT_SIGQUIT",
	"STAT_SIGILL",
	"STAT_SIGABRT",
	"STAT_SIGFPE",
	"STAT_SIGBUS",
	"STAT_SIGSEGV",
	"STAT_READPOST_12HR",
	"STAT_READPOST_1DAY",
	"STAT_READPOST_3DAY",
	"STAT_READPOST_7DAY",
	"STAT_READPOST_OLD",
	"STAT_SIGXCPU",
	"STAT_BOARDREC",
	"STAT_BOARDREC_SCPU",
	"STAT_BOARDREC_UCPU",
	"STAT_DOCOMMENT",
	"STAT_DOCOMMENT_SCPU",
	"STAT_DOCOMMENT_UCPU",
	"STAT_QUERY_SCPU",
	"STAT_QUERY_UCPU",
	"STAT_LOGIND_NEWCONN",
	"STAT_LOGIND_OVERLOAD",
	"STAT_LOGIND_BANNED",
	"STAT_LOGIND_AUTHFAIL",
	"STAT_LOGIND_SERVSTART",
	"STAT_LOGIND_SERVFAIL",
	"STAT_LOGIND_PASSWDPROMPT",
	"STAT_MBBSD_ENTER",
	"STAT_MBBSD_EXIT",
	"STAT_MBBSD_ABORTED",
	"STAT_SELECT_BY_AID",
	"STAT_SEARCH_AIDU",
	"STAT_SEARCH_AIDU_SCPU",
	"STAT_SEARCH_AIDU_UCPU",
    };
    static_assert(STAT_NUM * sizeof(stat_desc[0]) == sizeof(stat_desc),
	    "Missing entry in stat_desc, please update");

    if(argv[1] && strcmp(argv[1],"-c")==0)
	flag_clear=1;
    for(i=0; i<STAT_NUM; i++) {
	const char *desc= i*sizeof(char*)<sizeof(stat_desc)?stat_desc[i]:"?";
	printf("%s:\t%u\n", desc, SHM->statistic[i]);
    }
    if(flag_clear)
	memset(SHM->statistic, 0, sizeof(SHM->statistic));
    return 0;
}

// The films of the moving board: one line each (its first non-empty line,
// without ANSI), or film argv[1] in full.
int showfilms(int argc, char **argv)
{
    if (argc > 1) {
	int i = atoi(argv[1]);
	if (i < 0 || i > SHM->last_film || i >= MAX_ADBANNER) {
	    fprintf(stderr, "no film %d (0-%d)\n", i, SHM->last_film);
	    return 1;
	}
	fputs(SHM->notes[i], stdout);
	return 0;
    }
    printf("last_film=%d last_usong=%d (the menus come first, then the songs "
	   "up to last_usong)\n", SHM->last_film, SHM->last_usong);
    for (int i = 0; i <= SHM->last_film && i < MAX_ADBANNER; i++) {
	const char *s = SHM->notes[i];
	char line[64];
	size_t n = 0;
	while (*s == '\n' || *s == '\r' || *s == ' ')
	    s++;
	while (*s && *s != '\n' && n < sizeof(line) - 2) {
	    if (*s == '\033') {
		// ESC [ ... letter
		for (s++; *s && !isalpha((unsigned char)*s); s++)
		    ;
		if (*s)
		    s++;
		continue;
	    }
	    if ((unsigned char)*s >= 0x80 && s[1])
		line[n++] = *s++;
	    line[n++] = *s++;
	}
	line[n] = '\0';
	printf("%3d%c %s\n", i, i == SHM->last_usong ? '*' : ' ', line);
    }
    return 0;
}

int dummy(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    return 0;
}

struct Cmd {
    int     (*func)(int, char **);
    const char    *cmd, *descript;
} cmd[] = { 
    {dummy,      "\b\b\b\bStart daemon:", ""},
    {utmpsortd,  "utmpsortd",  "utmp update daemon (active user and hotboard counter). Options: [usec: update interval]"},

    {dummy,      "\b\b\b\bBuild cache/fix tool:", ""},
    {torb,       "reloadbcache", "reload bcache"},
    {touchbtotal_cmd, "touchbtotal", "reset cached post count of board(s). Options: [-s] board_name ..."},
    {fixbcache,  "fixbcache",  "fix bcache"},
    {expireboardsr, "expireboardsr", "expire the search results cached for boards"},
    {rlfcache,   "reloadfcache", "reset the peak of users online"},
    {rlpttcache, "reloadpttcache", "reload pttcache"},
    {bBMC,       "bBMC",       "build BM cache (deprecated, no-op)"},
    {utmpfix,    "utmpfix",    "clear dead userlist entry & kick idle user. Options: [-h: see full usage]"},
    {utmpreset,  "utmpreset",  "SHM->busystate=0"},
    {utmpwatch,  "utmpwatch",  "to see if busystate is always 1 then fix it"},

    {dummy,      "\b\b\b\bShow info:", ""},
    {utmpnum,    "utmpnum",    "print the number of online users for snmpd"},
    {utmpstatus, "utmpstatus", "list utmpstatus"},
    {listpid,    "listpid",    "list all pids of mbbsd"},
    {listbrd,    "listbrd",    "list board info in SHM. Options: [board-id]"},
    {fixbrd,     "fixbrd",     "fix board info in SHM"},
    {hotboard,   "hotboard",   "list boards with the most bfriends. Options: [-h: see full usage]"},
    {usermode,   "usermode",   "list #users in the same mode"},
    {showstat,   "showstat",   "show statistics. Options: [-c: clear stats]"},
    {showfilms,  "showfilms",  "list the films of the moving board (* last_usong). Options: [n: show film n]"},

    {dummy,      "\b\b\b\bMisc:", ""},
    {showglobal, "showglobal", "show GV1/GV2 variables"},
    {setglobal,  "setglobal",  "set a GV1/GV2 variable. Options: [-h: see full usage]"},
    {SHMinit,    "init",       "initialize: set up SHM, reload bcache, and start services"},
    {SHMreset,   "reset",      "reset SHM in-place and restart utmp.svc (a new utmp SHM: sessions dropped)"},
    {SHMrebuild_utmp, "rebuild_utmp", "rebuild utmp_user table in-place from active sessions without kicking users"},
    {NULL, NULL, NULL}
};

extern char ** environ;

int main(int argc, char **argv)
{
    int     i = 0;
	
    chdir(BBSHOME);
    initsetproctitle(argc, argv, environ);
    if( argc >= 2 ){
	for( i = 0 ; cmd[i].func != NULL ; ++i )
	    if( strcmp(cmd[i].cmd, argv[1]) == 0 ){
		break;
	    }
    }
    if( argc == 1 || cmd[i].func == NULL ){
	/* usage */
	printf("usage: shmctl [command] [options]\n");
	printf("commands:\n");
	for( i = 0 ; cmd[i].func != NULL ; ++i )
	    printf("\t%-15s%s\n", cmd[i].cmd, cmd[i].descript);
	return 0;
    }

    bool do_init = (cmd[i].func == SHMinit || cmd[i].func == SHMreset);
    // These fix or show person_svc of SHM made for other programs.
    if (cmd[i].func == setglobal || cmd[i].func == showglobal)
	shm_check_person_svc = 0;
    if (!do_init) {
	attach_SHM();
	resolve_garbage();
    }
    return cmd[i].func(argc - 1, &argv[1]);
}
