#include "bbs.h"
#include "gem.h"

static void initDir() {
    Mkdir("adm");
    Mkdir("boards");
    Mkdir("etc");
    Mkdir("log");
    Mkdir("out");
    Mkdir("tmp");
    Mkdir("run");
    Mkdir("jobspool");
}

static void initHome() {
    int i;
    char buf[256];
    
    Mkdir("home");
    STRLCPY(buf, "home/?");
    for(i = 0; i < 26; i++) {
	buf[5] = 'A' + i;
	Mkdir(buf);
	buf[5] = 'a' + i;
	Mkdir(buf);
    }
}

static void initBoardsDIR() {
    int i;
    char buf[256];
    
    Mkdir("boards");
    STRLCPY(buf, "boards/?");
    for(i = 0; i < 26; i++) {
	buf[7] = 'A' + i;
	Mkdir(buf);
	buf[7] = 'a' + i;
	Mkdir(buf);
	if(i >= 10)
	    continue;
	/* 0~9 */
	buf[7] = '0' + i;
	Mkdir(buf);
    }
}

static void initPasswds() {
    int i;
    userec_t u;
    FILE *fp = fopen(".PASSWDS", "w");
    
    memset(&u, 0, sizeof(u));
    if(fp) {
	for(i = 0; i < MAX_USERS; i++)
	    fwrite(&u, sizeof(u), 1, fp);
	fclose(fp);
    }
}

// The boards made, whose gem areas initGem() creates.
static char made[16][IDLEN + 1];
static int nmade;

static void newboard(FILE *fp, boardheader_t *b) {
    char buf[256];
    
    fwrite(b, sizeof(boardheader_t), 1, fp);
    setbpath(buf, b->brdname);
    Mkdir(buf);
    if (nmade < (int)ARRAY_SIZE(made))
	STRLCPY(made[nmade++], b->brdname);
}

static void initBoards() {
    FILE *fp = fopen(".BRD", "w");
    boardheader_t b;
    
    if(fp) {
	memset(&b, 0, sizeof(b));
	
	STRLCPY(b.brdname, "SYSOP");
	STRLCPY(b.bclass, "嘰哩");
	STRLCPY(b.desc, "站長好!");
	b.brdattr = BRD_POSTMASK;
	b.level = 0;
	b.gid = 2;
	newboard(fp, &b);

	STRLCPY(b.brdname, "1...........");
	STRLCPY(b.bclass, "....");
	STRLCPY(b.desc, "中央政府  《高壓危險,非人可敵》");
	b.brdattr = BRD_GROUPBOARD;
	b.level = PERM_SYSOP;
	b.gid = 1;
	newboard(fp, &b);
	
	STRLCPY(b.brdname, "junk");
	STRLCPY(b.bclass, "發電");
	STRLCPY(b.desc, "雜七雜八的垃圾");
	b.brdattr = 0;
	b.level = PERM_SYSOP;
	b.gid = 2;
	newboard(fp, &b);
	
	STRLCPY(b.brdname, "Security");
	STRLCPY(b.bclass, "發電");
	STRLCPY(b.desc, "站內系統安全");
	b.brdattr = 0;
	b.level = PERM_SYSOP;
	b.gid = 2;
	newboard(fp, &b);
	
	STRLCPY(b.brdname, "2...........");
	STRLCPY(b.bclass, "....");
	STRLCPY(b.desc, "市民廣場     報告  站長  ㄜ！");
	b.brdattr = BRD_GROUPBOARD;
	b.level = 0;
	b.gid = 1;
	newboard(fp, &b);
	
	STRLCPY(b.brdname, BN_ALLPOST);
	STRLCPY(b.bclass, "嘰哩");
	STRLCPY(b.desc, "跨板式LOCAL新文章");
	b.brdattr = BRD_POSTMASK;
	b.level = PERM_SYSOP;
	b.gid = 5;
	newboard(fp, &b);
	
	STRLCPY(b.brdname, "deleted");
	STRLCPY(b.bclass, "嘰哩");
	STRLCPY(b.desc, "資源回收筒");
	b.brdattr = 0;
	b.level = PERM_BM;
	b.gid = 5;
	newboard(fp, &b);
	
	STRLCPY(b.brdname, "Note");
	STRLCPY(b.bclass, "嘰哩");
	STRLCPY(b.desc, "動態看板及歌曲投稿");
	b.brdattr = 0;
	b.level = 0;
	b.gid = 5;
	newboard(fp, &b);
	
	STRLCPY(b.brdname, "Record");
	STRLCPY(b.bclass, "嘰哩");
	STRLCPY(b.desc, "我們的成果");
	b.brdattr = 0 | BRD_POSTMASK;
	b.level = 0;
	b.gid = 5;
	newboard(fp, &b);
	
	
	STRLCPY(b.brdname, "WhoAmI");
	STRLCPY(b.bclass, "嘰哩");
	STRLCPY(b.desc, "呵呵，猜猜我是誰！");
	b.brdattr = 0;
	b.level = 0;
	b.gid = 5;
	newboard(fp, &b);

	STRLCPY(b.brdname, "ALLHIDPOST");
	STRLCPY(b.bclass, "嘰哩");
	STRLCPY(b.desc, "跨板式LOCAL新文章(隱板)");
	b.brdattr = BRD_POSTMASK | BRD_HIDE;
	b.level = PERM_SYSOP;
	b.gid = 5;
	newboard(fp, &b);
	
#ifdef BN_FIVECHESS_LOG
	STRLCPY(b.brdname, BN_FIVECHESS_LOG);
	STRLCPY(b.bclass, "棋藝");
	STRLCPY(b.desc, BBSNAME "五子棋譜 站上對局全紀錄");
	b.brdattr = BRD_POSTMASK;
	b.level = PERM_SYSOP;
	b.gid = 5;
	newboard(fp, &b);
#endif

	fclose(fp);
    }
}

// Whether gem.svc answers (any reply but "cannot reach it").
static int gemAnswers(void) {
    return gem_stat("site", NULL) == 0 ||
	!gem_last_error_is("bbs_gem_unavailable");
}

// gem.svc keeps the gem areas: started here as shmctl init does, if it is
// not running yet. Returns 0 once it answers.
static int startGem(void) {
    if (gemAnswers())
	return 0;
    if (!dashf("bin/gem.svc")) {
	fprintf(stderr, "initbbs: bin/gem.svc is not installed\n");
	return -1;
    }
    if (system("bin/gem.svc >/dev/null") == -1)
	return -1;
    for (int i = 0; i < 100; i++) {
	if (gemAnswers())
	    return 0;
	usleep(100 * 1000);
    }
    fprintf(stderr, "initbbs: gem.svc does not answer: %s\n", gem_last_error());
    return -1;
}

// The gem areas of the site and of the boards, with the directories of Note
// that the songs and the moving board (films) use.
static int initGem(void) {
    static const struct { const char *name, *title; } note[] = {
	{ "SONGBOOK", "◆ 【點 歌 歌 本】" },
	{ "SYS", "◆ <系統> 動態看板" },
	{ "SONGO", "◆ <點歌> 動態看板" },
	{ "AD", "◆ <廣告> 動態看板" },
	{ "NEWS", "◆ <新聞> 動態看板" },
    };
    char root[GEM_ROOT_SIZE];
    fileheader_t f;

    if (startGem() < 0)
	return -1;
    if (gem_root_create("site") < 0 && !gem_last_error_is(GEM_ERR_AREA_EXISTS))
	goto fail;
    for (int i = 0; i < nmade; i++) {
	snprintf(root, sizeof(root), "board:%s", made[i]);
	if (gem_root_create(root) < 0 && !gem_last_error_is(GEM_ERR_AREA_EXISTS))
	    goto fail;
    }

    memset(&f, 0, sizeof(f));
    STRLCPY(f.owner, "SYSOP");
    fhdr_set_date(&f, (time4_t)time(NULL));
    for (size_t i = 0; i < ARRAY_SIZE(note); i++) {
	STRLCPY(f.filename, note[i].name);
	STRLCPY(f.title, note[i].title);
	if (gem_add(GEM_KIND_DIR, "board:Note", "", -1, &f, NULL, 0, NULL) < 0 &&
	    !gem_last_error_is(GEM_ERR_EXISTS))
	    goto fail;
    }
    return 0;
fail:
    fprintf(stderr, "initbbs: gem.svc: %s\n", gem_last_error());
    return -1;
}

static void initHistory() {
    FILE *fp = fopen("etc/history.data", "w");
    
    if(fp) {
	fprintf(fp, "0 0 0 0");
	fclose(fp);
    }
}

int main(int argc, char **argv)
{
    if( argc != 2 || strcmp(argv[1], "-DoIt") != 0 ){
	fprintf(stderr,
		"警告!  initbbs只用在「第一次安裝」的時候.\n"
		"若您的站台已經上線,  initbbs將會破壞掉原有資料!\n\n"
		"將把 BBS 安裝在 " BBSHOME "\n\n"
		"確定要執行, 請使用 initbbs -DoIt\n");
	return 1;
    }

    if(chdir(BBSHOME)) {
	perror(BBSHOME);
	exit(1);
    }
    
    initDir();
    initHome();
    initBoardsDIR();
    initPasswds();
    initBoards();
    initHistory();
    if (initGem() < 0) {
	fprintf(stderr, "initbbs: the gem areas are not made; fix gem.svc "
		"and run initbbs -DoIt again\n");
	return 1;
    }

    // .BRD is written here directly, before nest.svc runs: it learns of the
    // boards by importing them.
    if (BOF_FILES_ARE_CACHE)
        printf("nest.svc (CONFIG_NEST): start nest.svc, then run "
               "`nest.ctl import-boards`.\n");
    return 0;
}
