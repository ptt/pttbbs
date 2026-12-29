#define PWCU_IMPL
#include "bbs.h"
#include "bof_svc.h"
#include "daemons.h"

#define FN_REGISTER_LOG  "register.log"	// global registration history
#define FN_REJECT_NOTIFY "justify.reject"
#define FN_NOTIN_WHITELIST_NOTICE "etc/email/auto_approve.notice"

// Regform1 file name (deprecated)
#define fn_register	"register.new"

// New style (Regform2) file names:
#define FN_REGFORM	"regform"	// registration form in user home
#define FN_REGFORM_LOG	"regform.log"	// regform history in user home
#define FN_REQLIST	"reg.wait"	// request list file, in global directory (replacing fn_register)

#define FN_REG_METHODS	"etc/reg.methods"
#define FN_REG_SIGN_UP	"etc/reg/sign_up"	// shown at sign-up
#define FN_REG_ACCEPTED	"etc/reg/accepted"	// mailed when approved

// Max number of reg methods to load.
#define MAX_REG_METHODS (8)

typedef struct {
    const char *disp_name;
    void (*enter)();
} reg_method_t;

#define FN_REJECT_NOTES	"etc/reg_reject.notes"
#define REGNOTES_ROOT "etc/regnotes/"	// a folder to hold detail description

#define FN_JOBSPOOL_DIR	"jobspool/"

#define FN_REJECT_STR_NAME "etc/reg_reject_str.name"
#define FN_REJECT_STR_ADDR "etc/reg_reject_str.addr"
#define FN_REJECT_STR_CAREER "etc/reg_reject_str.career"


// #define DBG_DISABLE_CHECK	// disable all input checks
// #define DBG_DRYRUN	// Dry-run test (mainly for RegForm2)

#define MSG_ERR_MAXTRIES "您嘗試錯誤的輸入次數太多，請下次再來吧"

////////////////////////////////////////////////////////////////////////////
// Email Input Utility Functions
////////////////////////////////////////////////////////////////////////////

#define REGISTER_OK (0)
#define REGISTER_ERR_INVALID_EMAIL (-1)
#define REGISTER_ERR_RECORD (-2)
#define REGISTER_ERR_CANCEL (-4)
#define REGISTER_ERR_AGAIN (-5)

typedef struct email_input {
    const userec_t *u;
    uint32_t person;    // the account setting it (0: a new one)
    const char *purpose; // of the code (register.svc): register, contact, verify

    // Output variables
    char *email;
    bool is_trusted;

    // Input flags
    bool allow_untrusted;
    bool warn_untrusted;
} email_input_t;

static int
register_email_input(email_input_t *ein);

static int
register_record_email(uint32_t person, const char *email);

////////////////////////////////////////////////////////////////////////////
// Value Validation
////////////////////////////////////////////////////////////////////////////
static int
HaveRejectStr(const char *s, const char *fn_db)
{
    FILE *fp = fopen(fn_db, "r");
    char buf[256];
    int ret = 0;

    if (!fp)
        return 0;

    while (fgets(buf, sizeof(buf), fp) != NULL) {
        // strip \n
        buf[strlen(buf) - 1] = 0;
        if (*buf && mbs_strcasestr(s, buf)) {
            ret = 1;
            break;
        }
    }
    fclose(fp);
    return ret;
}

static int
strlen_without_space(const char *s)
{
    int i = 0;
    while (*s)
	if (*s++ != ' ') i++;
    return i;
}


int
bad_user_id(const char *userid)
{
    if(!is_validuserid(userid))
	return 1;

#if defined(STR_REGNEW)
    if (strcasecmp(userid, STR_REGNEW) == 0)
	return 1;
#endif

#ifdef STR_GUEST
    if (strcasecmp(userid, STR_GUEST) == 0)
	return 1;
#endif
    /* Reserved for system mails; admins are made with person.ctl enable-sysop. */
    if (strcasecmp(userid, str_sysop) == 0)
	return 1;
    return 0;
}

static char *
isvalidname(char *rname)
{
#ifdef DBG_DISABLE_CHECK
    return NULL;
#endif // DBG_DISABLE_CHECK

    if (strlen_without_space(rname) < 4 ||
        HaveRejectStr(rname, FN_REJECT_STR_NAME))
	return "您的輸入似乎不正確";

    return NULL;
}

static char *
isvalidcareer(char *career)
{
#ifdef DBG_DISABLE_CHECK
    return NULL;
#endif // DBG_DISABLE_CHECK

    if (strlen_without_space(career) < 6)
	return "您的輸入似乎不正確";

    if (HaveRejectStr(career, FN_REJECT_STR_CAREER))
	return "您的輸入似乎有誤";

    return NULL;
}

static char *
isvalidaddr(char *addr, int isForeign)
{
#ifdef DBG_DISABLE_CHECK
    return NULL;
#endif // DBG_DISABLE_CHECK

    // addr[0] > 0: check if address is starting by Chinese.
    if (mbs_strstr(addr, "信箱") != 0 ||
        mbs_strstr(addr, "郵政") != 0)
	return "抱歉我們不接受郵政信箱";

    if (strlen_without_space(addr) < 15)
	return "這個地址似乎並不完整";

    if (!isForeign &&
	((mbs_strstr(addr, "市") == 0 &&
	  mbs_strstr(addr, "巿") == 0 &&
	  mbs_strstr(addr, "縣") == 0 &&
	  mbs_strstr(addr, "室") == 0) ||
	 str_ends_with(addr, "段") ||
	 str_ends_with(addr, "路") ||
	 str_ends_with(addr, "巷") ||
	 str_ends_with(addr, "弄") ||
	 str_ends_with(addr, "區") ||
	 str_ends_with(addr, "市") ||
	 str_ends_with(addr, "街")))
	return "這個地址似乎並不完整";

    if (HaveRejectStr(addr, FN_REJECT_STR_ADDR))
	return "這個地址似乎有誤";

    return NULL;
}

////////////////////////////////////////////////////////////////////////////
// Justify Utilities
////////////////////////////////////////////////////////////////////////////

/* 使用者填寫註冊表格 */
static void
getfield(int line, const char *info, const char *notes_fn, const char *desc, char *buf, int len)
{
    char            prompt[STRLEN];
    char            genbuf[PATHLEN];

    // clear first
    move(line, 0); clrtobot();
    // notes appear in line+3 (+0=msg, +1=input, +2=blank)
    if (notes_fn && dashs(notes_fn) > 0 && (line+3) < b_lines )
    {
	show_file(notes_fn, line+3, t_lines - (line+3), SHOWFILE_ALLOW_ALL);
    }
    move(line, 0);
    prints("  原先設定：%-30.30s", buf);
    if (info) prints(" (%s)", info);
    SNPRINTF(prompt, ANSI_COLOR(1) ">>%s" ANSI_RESET "：",
	    desc);
    if (getdata_str(line + 1, 0, prompt, genbuf, len, DOECHO, buf))
	strlcpy(buf, genbuf, len);
    move(line, 0); clrtobot();
    prints("  %s：%s\n", desc, buf);
}


// Says why there is no new account, and leaves.
static void
new_account_failed(bof_error_t err)
{
    if (err == BOF_ERR_USER_ALREADY_EXISTS)
        vmsg("手腳不夠快，別人已經搶走了！");
    else if (err == BOF_ERR_BBS_REGISTRATION_LIMIT)
        vmsg("今日註冊人數已達上限，請明天再試。");
    else if (err == BOF_ERR_EMAIL_ALREADY_EXISTS ||
             err == BOF_ERR_BBS_EMAIL_BLOCKED)
        vmsg("此信箱已被其他帳號使用過或已被禁止，無法註冊。");
    else if (err == BOF_ERR_BBS_TOO_MANY_USERS)
        vmsg("抱歉，本站使用者帳號總數已達上限，暫時無法註冊新帳號。");
    else if (err == BOF_ERR_COULDNT_UPDATE_USER)
        vmsg("抱歉，系統出錯，此帳號已鎖定。");
    else
        vmsg("註冊系統暫時無法使用，請稍後再試。");
    exit(1);
}

// By admins: as they filled it in, without the checks for who registers.
int
setupnewuser(const userec_t *user)
{
    int             uid;

    // The backend of the accounts (person.svc) makes it.
    bof_error_t err = bof_bbs_register(NULL, user, fromhost, &uid);
    if (err != BOF_OK)
        new_account_failed(err);
    log_usies("APPLY", TEMPFORMAT(32, "uid %d", uid));
    log_account_event("CREATE", uid, user, fromhost);
    return uid;
}

int
query_adbanner_usong_pref_changed(const userec_t *u, char force_yn)
{
    char old = (u->uflag & UF_ADBANNER_USONG) ? 1 : 0,
	 new = 0,
	 defyes = 0,
	 ans = 1;

    assert(u);
    if ( !(u->uflag & UF_ADBANNER) )
	return 0;

#ifdef ADBANNER_DEFAULT_YES
    defyes = ADBANNER_DEFAULT_YES;
#endif
    vs_hdr("動態看板心情點播顯示設定");
    // draw a box here
    outs(
	"\n\n\t在使用 BBS 的過程中，您可能會在畫面上方此區看到一些動態的訊息告示，"
	"\n\n\t其內容開放給各使用者與公益團體申請，所以會包含非商業的活動資訊/網宣，"
	"\n\n\t還有來自各使用者的心情點播 (可能包含該使用者的政治性言論或各種留言)。"
	"\n\n\n\n"
	"\n\n\t" ANSI_COLOR(1)
	"此類由使用者自行發表的文字與圖像並不代表站方立場。" ANSI_RESET
	"\n\n\t由於心情點播部份較難定義出完整的審核標準，為了避免造成閱讀者的不快或"
	"\n\n\t誤會，在此要確認您是否希望顯示心情點播內容。"
	"\n\n\t(若之後想改變此類設定，可至 (U)個人設定區->(U)個人化設定 調整)\n");
    vs_rectangle_simple(1, 1, 78, MAX_ADBANNER_HEIGHT);

    do {
	// alert if not first rounod
	if (ans != 1) { move(b_lines-2, 0); outs("請確實輸入 y 或 n。"); bell(); }
	ans = vans(TEMPFORMAT(STRLEN, "請問您希望在動態告示區看到來自其它使用者的心情點播嗎? %s: ",
		force_yn ? "[y/n]" : defyes ? "[Y/n]" : "[y/N]"));

	// adjust answers
	if (!force_yn)
	{
	    if (defyes && ans != 'n')
		ans = 'y';
	    else if (!defyes && ans != 'y')
		ans = 'n';
	}
    } while (ans != 'y' && ans != 'n');

    if (ans == 'y')
	new = 1;
    else
	new = 0;

    return (new != old) ? 1 : 0;
}

/////////////////////////////////////////////////////////////////////////////
// User Agreement Version
/////////////////////////////////////////////////////////////////////////////

static uint8_t
get_system_user_agreement_version()
{
    unsigned int version = 0;
#ifdef HAVE_USERAGREEMENT_VERSION
    FILE *fp = fopen(HAVE_USERAGREEMENT_VERSION, "r");
    if (fp != NULL) {
	fscanf(fp, "%u", &version);
	fclose(fp);
    }
    if (version > 255)
	version = 0;
#endif
    return version;
}

#define UAVER_OK (0)
#define UAVER_UNKNOWN (-1)
#define UAVER_OUTDATED (-2)

static int
check_user_agreement_version(uint8_t version GCC_UNUSED)
{
#ifdef HAVE_USERAGREEMENT_ACCEPTABLE
    FILE *fp = fopen(HAVE_USERAGREEMENT_ACCEPTABLE, "r");
    if (fp == NULL)
	return UAVER_UNKNOWN;

    int result = UAVER_OUTDATED;
    unsigned int acceptable;
    while (fscanf(fp, "%u", &acceptable) == 1) {
	if (version == acceptable) {
	    result = UAVER_OK;
	    break;
	}
    }
    fclose(fp);
    return result;
#else
    return UAVER_OK;
#endif
}

static int
accept_user_aggrement()
{
#ifdef HAVE_USERAGREEMENT
    int haveag = more(HAVE_USERAGREEMENT, YEA);
    while (haveag != -1) {
	int c = vans("請問您接受這份使用者條款嗎? (yes/no) ");
	if (c == 'y')
	    break;
	else if (c == 'n')
	    return 0;
	vmsg("請輸入 y表示接受, n表示不接受");
    }
#endif
    return 1;
}

void
ensure_user_agreement_version()
{
    switch (check_user_agreement_version(cuser.ua_version)) {
	case UAVER_OK:
	    return;

	case UAVER_UNKNOWN:
	    vmsg("系統錯誤, 暫時無法登入");
	    break;

	case UAVER_OUTDATED:
	    vmsg("使用者條款已經更新, 請重新檢視.");
	    uint8_t version = get_system_user_agreement_version();
	    if (!accept_user_aggrement()) {
		vmsg("抱歉, 您須要接受使用者條款才能繼續使用我們的服務唷!");
		break;
	    }
	    pwcuSetUserAgreementVersion(version);
	    return;
    }
    exit(1);
}

static const char *
do_register_captcha()
{
#ifdef USE_REG_CAPTCHA
#ifndef USE_REMOTE_CAPTCHA
#error "To use USE_REG_CAPTCHA, you must also set USE_REMOTE_CAPTCHA"
#endif
    return remote_captcha();
#else
    return NULL;
#endif
}


static void
check_allow_register()
{
    if (bof_bbs_registration_open())
	return;
    vmsg("目前無法註冊帳號!");
    exit(1);
}

/////////////////////////////////////////////////////////////////////////////
// New Registration (Phase 1: Create Account)
/////////////////////////////////////////////////////////////////////////////

// Asks for the code of ticket, mailed to email (x mails it again).
static int
email_code_loop(const char *ticket, const char *email)
{
    char incode[16], buf[80];
    int num_sent = 1;
    while (1) {
	move(15, 0); clrtobot();
	outs("驗證碼已寄送至:");
	if (num_sent > 1) {
	    SNPRINTF(buf, ANSI_COLOR(1;31) " (第 %d 次)" ANSI_RESET, num_sent);
	    outs(buf);
	}
	outs("\n");
	outs(ANSI_COLOR(1;33) "  ");
	outs(email);
	outs(ANSI_RESET "\n");
	outs("驗證碼總共應有十三碼, 沒有空白字元.\n");
	outs("若過久沒收到驗證碼可輸入 x 重新寄送.\n");

	incode[0] = '\0';
	getdata(20, 0, "請輸入驗證碼：", incode, sizeof(incode), DOECHO);
	if (strcasecmp(incode, "x") == 0) {
	    int n = register_svc_email_resend(ticket);
	    if (n > 0) {
		num_sent = n;
		continue;
	    }
	    if (!strcmp(register_svc_last_error(), "bbs_rate_limited")) {
		vmsg("寄送次數過多，請稍後再試。");
		continue;
	    }
	} else if (register_svc_email_check(ticket, incode, NULL) == 0) {
	    break;
	} else if (!strcmp(register_svc_last_error(), "bbs_wrong_code")) {
	    vmsg("驗證碼錯誤");
	    continue;
	}
	if (!strcmp(register_svc_last_error(), "bbs_too_many_tries"))
	    vmsg("錯誤次數過多, 請稍後再試");
	else if (!strcmp(register_svc_last_error(), "bbs_code_expired"))
	    vmsg("驗證碼已過期，請重新操作。");
	else
	    vmsg("系統錯誤，請稍後再試。");
	return REGISTER_ERR_CANCEL;
    }
    return REGISTER_OK;
}

// register_email_verification
//
// given the email input, generate a random code and send to
// the email address to verify the validity of the email.
//
// Params:
//   ein: email input information.
//
//   skip_same_email_check:
//     whether to skip checking the input email is the same as the original
//     email.
//     0: not skip checking (to check whether they are the same.)
//     1: skip checking (not to check whether they are the same.)
//
// Return:
//     0 (REGISTER_OK): ok
//     < 0: error code
static int
register_email_verification(email_input_t *ein, bool skip_same_email_check)
{
    char *email = ein->email;
    clear();
    if (ein->allow_untrusted) {
	vs_hdr("驗證聯絡信箱");
	move(1, 0);
	outs("您好,\n"
	     "  請輸入您的 E-Mail，我們會寄發含有驗證碼的信件給您。\n"
	     "  收到後請輸入驗證碼。\n");
    } else {
	vs_hdr("信箱自動認證");
	move(1, 0);
	outs("使用自動認證名單內的信箱，驗證後即可通過帳號認證:\n"
	     "  請輸入您的 E-Mail，我們會寄發含有驗證碼的信件給您。\n"
	     "  收到後請輸入驗證碼，即可通過帳號認證。\n"
	     "  註: 只有自動認證名單內的網域可以使用這個方式。\n");
    }
    outs("\n"
	 "**********************************************************************\n"
	 "* 請填寫您能夠長期持有的信箱，勿填寫學校或公司的信箱等暫時信箱，     *\n"
	 "* 避免畢業或離職時信箱被收回。                                       *\n"
	 "* 信箱可在【忘記密碼】或【帳號被他人使用】時，用來重置您的帳號密碼。 *\n"
	 "* 變更【密碼】與【聯絡信箱】時，也將會需要透過聯絡信箱來驗證。       *\n"
	 "*                                                                    *\n"
	 "* 若過久未收到請到郵件垃圾桶檢查是否被當作垃圾信(SPAM)了。           *\n"
	 "* 另外若輸入後發生驗證碼錯誤請先確認輸入是否為最後一封。             *\n"
	 "* 收到的驗證信，若真的仍然不行請再重填一次 E-Mail.                   *\n"
	 "**********************************************************************\n");

    // Get a valid email from user.
    int err;
    int tries = 0;
    char ticket[REGISTER_TICKET_SIZE];
    char orig[EMAILSZ];
    STRLCPY(orig, email);
    do {
	if (++tries > 10)
	    return REGISTER_ERR_CANCEL;
	if (tries > 1)
	    strlcpy(email, orig, EMAILSZ);

	err = register_email_input(ein);
	switch (err) {
	    case REGISTER_OK:
		break;

	    case REGISTER_ERR_INVALID_EMAIL:
		// Error message already shown.
		break;

	    case REGISTER_ERR_CANCEL:
		vmsg("操作取消。");
		return REGISTER_ERR_CANCEL;

	    case REGISTER_ERR_AGAIN:
		break;

	    default:
		return err;
	}
	if (err != REGISTER_OK)
	    continue;

	// Nothing changed.
	if (!skip_same_email_check && !strcmp(email, orig)) {
	    vmsg("E-Mail 與原本相同。");
	    return REGISTER_ERR_CANCEL;
	}

	// Send the code, through register.svc; a throwaway email asks again.
	if (register_svc_email_send(ein->purpose ? ein->purpose : "verify",
				    ein->person, fromhost, email, ticket,
				    sizeof(ticket)) == 0)
	    break;
	if (!strcmp(register_svc_last_error(), "bbs_email_disposable")) {
	    vmsg("不接受拋棄式(臨時)信箱，請改用您長期使用的信箱。");
	    err = REGISTER_ERR_AGAIN;
	    continue;
	}
	if (!strcmp(register_svc_last_error(), "bbs_email_no_mx")) {
	    vmsg("此信箱的網域無法收信，請確認後重新輸入。");
	    err = REGISTER_ERR_AGAIN;
	    continue;
	}
	if (!strcmp(register_svc_last_error(), "bbs_email_not_allowed")) {
	    vmsg("本站不接受此信箱，請改用其他信箱。");
	    err = REGISTER_ERR_AGAIN;
	    continue;
	}
	if (!strcmp(register_svc_last_error(), "bbs_rate_limited"))
	    vmsg("寄送次數過多，請稍後再試。");
	else
	    vmsg("系統錯誤 - 無法寄出驗證碼，請稍後再試。");
	return REGISTER_ERR_CANCEL;
    } while (1);

    return email_code_loop(ticket, email);
}

static const char *
validate_newuser_nickname(const vform_field_t *f GCC_UNUSED, const void *val, void *priv GCC_UNUSED)
{
    const char *s = (const char *)val;
    if (!s || strlen(s) < 2)
        return "暱稱長度太短，至少需 2 個字元";
    return NULL;
}

static const char *
validate_newuser_name(const vform_field_t *f GCC_UNUSED, const void *val, void *priv GCC_UNUSED)
{
    const char *s = (const char *)val;
    if (!s || strlen(s) < 4)
        return "真實姓名長度不足";
    return isvalidname((char *)val);
}

static const char *
validate_newuser_career(const vform_field_t *f GCC_UNUSED, const void *val, void *priv GCC_UNUSED)
{
    const char *s = (const char *)val;
    if (!s || strlen(s) < 6)
        return "服務單位/學歷職業長度不足";
    return isvalidcareer((char *)val);
}

static const char *
validate_newuser_addr(const vform_field_t *f GCC_UNUSED, const void *val, void *priv GCC_UNUSED)
{
    const char *s = (const char *)val;
    if (!s || strlen(s) < 8)
        return "聯絡地址長度不足";
    return isvalidaddr((char *)val, 1);
}

static const vform_field_t newuser_profile_fields[] = {
    VFORM_FIELD_TEXT("綽號暱稱", "請輸入綽號或暱稱 (至少 2 字元)", NULL, userec_t, nickname, 0, validate_newuser_nickname),
    VFORM_FIELD_TEXT("真實姓名", "請輸入真實中文姓名", NULL, userec_t, realname, 0, validate_newuser_name),
    VFORM_FIELD_TEXT("服務單位", "請輸入服務單位或學校系所", NULL, userec_t, career, 0, validate_newuser_career),
    VFORM_FIELD_TEXT("聯絡地址", "請輸入目前聯絡居住地址", NULL, userec_t, address, 0, validate_newuser_addr),
    VFORM_FIELD_BOOL("年滿 18 歲", "本站部份看板可能有限制級內容只適合成年人士閱讀", userec_t, over_18),
};

static const vform_def_t newuser_profile_form = {
    .title        = "填寫個人資料",
    .subtitle     = "歡迎註冊！本站基於台灣教育部BBS站管理使用公約，需要使用者填寫以下基本個人資料。\n"
                    "完成後按 Ctrl-X 儲存",
    .mode         = VFORM_MODE_INPLACE,
    .fields       = newuser_profile_fields,
    .num_fields   = ARRAY_SIZE(newuser_profile_fields),
};

void
new_register(void)
{
    userec_t        newuser;
    char            passbuf[STRLEN];
    int             try, uid;
    const char 	   *errmsg = NULL;
    uint8_t         ua_version = get_system_user_agreement_version();
    int		    approved = 0;

    check_allow_register();

    if (!accept_user_aggrement()) {
	vmsg("抱歉, 您須要接受使用者條款才能註冊帳號享受我們的服務唷!");
	exit(1);
    }

    errmsg = do_register_captcha();
    if (errmsg) {
	vmsg(errmsg);
	exit(1);
    }

    // setup newuser
    memset(&newuser, 0, sizeof(newuser));
    newuser.version = PASSWD_VERSION;
    newuser.userlevel = PERM_DEFAULT;
    newuser.uflag = UF_BRDSORT | UF_ADBANNER;
    newuser.firstlogin = newuser.lastlogin = now;
    newuser.chatmsg = CHATMSG_ON;
    newuser.numlogindays = 1;
    newuser.ua_version = ua_version;
    STRLCPY(newuser.lasthost, fromhost);

    // Every account verifies an email at sign-up, its contact email; one
    // in the auto-approve list also approves the account.
    {
	email_input_t ein = {};
	ein.email = newuser.email;
	ein.purpose = "register";
	ein.allow_untrusted = true;
	ein.warn_untrusted = true;

	if (register_email_verification(&ein, 0) != REGISTER_OK)
	    exit(1);
    }

#ifdef UF_ADBANNER_USONG
    if (query_adbanner_usong_pref_changed(&newuser, 0))
	newuser.uflag |= UF_ADBANNER_USONG;
    clear(); // In case FN_REG_SIGN_UP does not exist.
#endif

    more(FN_REG_SIGN_UP, NA);
    try = 0;
    while (1) {
        int near;
        bool named = false;

	if (++try >= 6) {
	    vmsg(MSG_ERR_MAXTRIES);
	    exit(1);
	}
	getdata(17, 0, MSG_UID, newuser.userid,
		sizeof(newuser.userid), DOECHO);
        STRLCPY(passbuf, newuser.userid);

        switch (bof_bbs_check_new_name(passbuf, &near)) {
        case BOF_OK:
            named = true;
            break;
        case BOF_ERR_BBS_NOT_ALLOWED:
	    outs("此代號已由系統保留，請使用別的代號\n");
            break;
        case BOF_ERR_USER_ALREADY_EXISTS:
            outs(near ? "此代號過於近似它人帳號，請改用別的代號。\n" :
                 "此代號已經有人使用，請使用別的代號\n");
            break;
        case BOF_ERR_BBS_PERSON_UNAVAILABLE:
            outs("註冊系統暫時無法使用，請稍後再試。\n");
            break;
        default:
#ifdef MIN_ALLOWED_ID_LEN
            if (*passbuf && strlen(passbuf) < MIN_ALLOWED_ID_LEN) {
                prints("代號過短，請使用 %d 個字元以上的代號\n",
                       MIN_ALLOWED_ID_LEN);
                break;
            }
#endif
            outs("無法接受這個代號，請使用英文字母，並且不要包含空格\n");
            break;
        }
        if (named)
	    break;
    }

    while (!set_user_new_passwd(18, &newuser)) {
        if (++try > 8) {
            vmsg(MSG_ERR_MAXTRIES);
            exit(1);
        }
        vmsg("請確實輸入要使用的新密碼。");
    }

    while (!vform_run(&newuser_profile_form, &newuser, NULL)) {
        if (vans("確定要放棄註冊並離開嗎？(y/N): ") == 'y')
            exit(0);
    }

#ifdef REGISTER_VERIFY_CAPTCHA
    if (!verify_captcha("為了繼續您的註冊程序\n"))
    {
	vmsg(MSG_ERR_MAXTRIES);
	exit(1);
    }
#endif

    // Go on only as the account just made, not another of this name.
    bof_error_t err = bof_bbs_create_account(NULL, &newuser, fromhost, &uid,
                                             &approved);
    if (err != BOF_OK)
        new_account_failed(err);
    log_usies("APPLY", TEMPFORMAT(32, "uid %d", uid));
    if (uid <= 0 || initcuser(newuser.userid) != uid) {
	vmsg("無法建立帳號");
	exit(1);
    }
    log_usies("REGISTER", fromhost);

    if (approved < 0)
        vmsg("信箱自動認證設定失敗，請稍後至 (U) -> (R) 再試一次。");
}

static bool
normalize_email(char *email)
{
    char *c = strchr(email, '@');

    // reject no '@' or invalid email address
    if (!c || !is_valid_email(email))
	return false;

    // domain tolower
    str_lower(c, c);

    return true;
}

// Whether email approves the account (etc/email/auto_approve);
// *banned tells it may not even be a contact email (etc/email/contact).
// register.svc keeps both lists.
bool
check_email_allow_reject_lists(char *email, const char **errmsg, const char **notice_file,
			       bool *banned)
{
    bool contact = false, approve = false;

    if (banned)
	*banned = false;
    if (errmsg)
	*errmsg = NULL;
    if (notice_file)
	*notice_file = NULL;

    if (!normalize_email(email))
    {
	if (errmsg) *errmsg = "E-Mail 的格式不正確。";
	return false;
    }
    if (register_svc_email_policy(email, &contact, &approve) < 0) {
	if (banned)
	    *banned = true;
	if (errmsg)
	    *errmsg = "系統錯誤 - 無法確認此 Email，請稍後再試。";
	return false;
    }
    if (!contact) {
	if (banned)
	    *banned = true;
	if (errmsg)
	    *errmsg = "本站不接受此信箱。";
	return false;
    }
    if (!approve) {
	if (notice_file && dashf(FN_NOTIN_WHITELIST_NOTICE))
	    *notice_file = FN_NOTIN_WHITELIST_NOTICE;
	else if (notice_file && dashf("etc/whitemail.notice")) // its old name
	    *notice_file = "etc/whitemail.notice";
	if (errmsg)
	    *errmsg = "此信箱不在自動認證名單內，無法自動通過帳號認證。";
	return false;
    }
    return true;
}

static bool
check_regmail(email_input_t *ein)
{
    char *email = ein->email;

    if (!normalize_email(email)) {
	vmsg("E-Mail 的格式不正確。");
	return false;
    }

    const char *errmsg, *notice_file;
    bool banned;
    ein->is_trusted = check_email_allow_reject_lists(email, &errmsg, &notice_file,
						     &banned);
    if (ein->is_trusted)
	return true;

    // Untrusted email, but not a banned one.
    if (ein->allow_untrusted && !banned)
	return true;

    // Show whitemail notice if it exists.
    if (notice_file) {
	VREFSCR scr = vscr_save();
	more(notice_file, NA);
	pressanykey();
	vscr_restore(scr);
    } else if (errmsg) {
	vmsg(errmsg);
    } else {
	// Catch-all message.
	vmsg("無法使用此 Email。");
    }
    return false;
}

/////////////////////////////////////////////////////////////////////////////
// User Registration (Phase 2: Validation)
/////////////////////////////////////////////////////////////////////////////

// Without 2FA, a new contact email takes a code mailed to the one now
// first, so that a stolen password alone cannot move the account away.
// 0 to go on (2FA, or no email now), -1 to stop.
int
confirm_current_email(void)
{
    char ticket[REGISTER_TICKET_SIZE], shown[EMAILSZ];
    const char *at = strchr(cuser.email, '@');

    if (cuser.u_2fa || !is_valid_email(cuser.email) || !at)
	return 0;
    clear();
    vs_hdr("確認目前的聯絡信箱");
    move(2, 0);
    outs("變更聯絡信箱前，請先用目前的聯絡信箱收取驗證碼。\n"
	 "(已設定兩步驟驗證的帳號不需要這一步；無法收信時請洽站長。)\n\n");
    snprintf(shown, sizeof(shown), "%.2s***%s", cuser.email, at);
    prints("驗證碼將寄到: " ANSI_COLOR(1;33) "%s" ANSI_RESET "\n", shown);
    if (register_svc_email_send("confirm", (uint32_t)usernum, fromhost,
				cuser.email, ticket, sizeof(ticket)) < 0) {
	// A throwaway email (e.g. set by someone who took the account), or one
	// whose domain takes no mail, is none.
	if (!strcmp(register_svc_last_error(), "bbs_email_disposable") ||
	    !strcmp(register_svc_last_error(), "bbs_email_no_mx"))
	    return 0;
	if (!strcmp(register_svc_last_error(), "bbs_rate_limited"))
	    vmsg("寄送次數過多，請稍後再試。");
	else
	    vmsg("系統錯誤 - 無法寄出驗證碼，請稍後再試。");
	return -1;
    }
    return email_code_loop(ticket, shown) == REGISTER_OK ? 0 : -1;
}

// An inactive account (not used for long) goes on only with a code mailed
// to its contact email, so that an old password alone is not enough.
static void
unlock_inactive_account(void)
{
    char ticket[REGISTER_TICKET_SIZE], shown[EMAILSZ];
    const char *at = strchr(cuser.email, '@');

    clear();
    vs_hdr("閒置帳號");
    move(2, 0);
    outs("此帳號已經很久沒有使用，成為閒置帳號。\n"
	 "為了確認是您本人，請用聯絡信箱收取驗證碼後才能繼續使用。\n\n");
    if (!is_valid_email(cuser.email) || !at) {
	outs("此帳號沒有聯絡信箱，請聯絡站長解除閒置。\n");
	pressanykey();
	exit(0);
    }
    snprintf(shown, sizeof(shown), "%.2s***%s", cuser.email, at);
    prints("驗證碼將寄到您的聯絡信箱: " ANSI_COLOR(1;33) "%s" ANSI_RESET "\n", shown);
    if (vans("要寄送驗證碼嗎？[Y/n] ") == 'n')
	exit(0);
    if (register_svc_email_send("unlock", (uint32_t)usernum, fromhost,
				cuser.email, ticket, sizeof(ticket)) < 0) {
	if (!strcmp(register_svc_last_error(), "bbs_email_disposable")) {
	    vmsg("聯絡信箱是拋棄式信箱，無法收驗證碼，請聯絡站長解除閒置。");
	    exit(0);
	}
	if (!strcmp(register_svc_last_error(), "bbs_email_no_mx")) {
	    vmsg("聯絡信箱的網域無法收信，請聯絡站長解除閒置。");
	    exit(0);
	}
	if (!strcmp(register_svc_last_error(), "bbs_rate_limited"))
	    vmsg("寄送次數過多，請稍後再試。");
	else
	    vmsg("系統錯誤 - 無法寄出驗證碼，請稍後再試。");
	exit(0);
    }
    if (email_code_loop(ticket, shown) != REGISTER_OK)
	exit(0);
    if (person_svc_unlock((uint32_t)usernum, "email") < 0) {
	vmsg("系統錯誤，請稍後再試。");
	exit(0);
    }
    log_user_security(cuser.userid, "%s (Unlock) by email\n", fromhost);
    vmsg("已解除閒置，歡迎回來。");
}

void
check_register(void)
{
    char fn[PATHLEN];
    int ret GCC_UNUSED = 0;

    if (person_svc_inactive((uint32_t)usernum) == 1)
	unlock_inactive_account();

    // A contact email is required to log in; new accounts always have one.
    if (!is_valid_email(cuser.email)) {
        more("etc/ensurevalidcontactemail", NA);
        pressanykey();

        // additional parentheses around "ret =" to please compiler
        while ((ret = change_contact_email(0)));
#ifdef FORCE_UPDATE_CONTACT_EMAIL_LASTLOGIN
    } else if (time4_lt(last_login_time,
                        FORCE_UPDATE_CONTACT_EMAIL_LASTLOGIN)) {
        more("etc/forceupdatecontactemail", NA);
        pressanykey();

        // additional parentheses around "ret =" to please compiler
        while ((ret = change_contact_email(1)));
#endif //FORCE_UPDATE_CONTACT_EMAIL_LASTLOGIN
    }

    // 已經通過的就不用了
    if (HasUserPerm(PERM_ACCEPTED) || HasUserPerm(PERM_SYSOP))
	return;

    // 基本權限被拔應該是要讓他不能註冊用。
    if (!HasUserPerm(PERM_BASIC))
	return;

    /*
     * 避免使用者被退回註冊單後，在知道退回的原因之前，
     * 又送出一次註冊單。
     */
    setuserfile(fn, FN_REJECT_NOTIFY);
    if (dashf(fn))
    {
	int xun = 0, abort = 0;
	userec_t u = {0};
	char buf[PATHLEN] = "";
	FILE *fp = fopen(fn, "rt");

	// load reference
	fgets(buf, sizeof(buf), fp);
	fclose(fp);

	// parse reference
	if (buf[0] == '#')
	{
	    // #P<person ID> (old #<slot> ones were converted at the upgrade).
	    xun = buf[1] == 'P' ? atoi(buf + 2) : 0;
	    if (xun <= 0 ||
		passwd_sync_query(xun, &u) < 0 ||
		!(u.userlevel & (PERM_ACCOUNTS | PERM_ACCTREG)))
		memset(&u, 0, sizeof(u));
	    // now u is valid only if reference is loaded with account sysop.
	}

	// show message.
	more(fn, YEA);
	move(b_lines-4, 0); clrtobot();
	outs("\n" ANSI_COLOR(1;31)
	     "前次註冊認證申請單被退回。 (本記錄已備份於您的信箱中)\n"
	     "請依上面的說明修正後，重新送出註冊認證申請單。\n");

	if (u.userid[0])
	    outs("如有任何問題或需要與站務人員聯絡請按 r 回信。");

	outs(ANSI_RESET "\n");


	// force user to confirm.
	while (!abort)
	{
	    switch(vans(u.userid[0] ?
		    "請輸入 y 繼續或輸入 r 回信給站務: " :
		    "請輸入 y 繼續: "))
	    {
		case 'y':
		    abort = 1;
		    break;

		case 'r': {
		    if (!u.userid[0])
			break;

		    // mail to user
		    const edit_quote_t q = { TEMP_USERFILE(FN_REJECT_NOTIFY),
					     "[註冊認證申請單退回通知]" };
		    clear();
		    do_innersend(u.userid, NULL, "[帳號認證] 註冊認證申請單退回問題", NULL, &q);
		    // quick return to avoid confusing user
		    unlink(fn);
		    return;
		}

		default:
		    bell();
		    break;
	    }
	}

	unlink(fn);
    }

    if (cuser.numlogindays < 2 ||
        HasUserPerm(PERM_NEED_APPROVAL)) {
        clear();
        vs_hdr2("帳號尚未認證", "您的帳號尚未通過認證");
        move(9, 0);
        outs("  您的帳號尚未通過認證，" ANSI_COLOR(1;33)
	     "請至 (U) -> (R) 進行帳號認證" ANSI_RESET "\n"
             "  以取得完整的使用權限。\n\n");
        outs("  如果您之前曾通過帳號認證但又看到此訊息，\n"
             "  代表您的認證已被撤銷 (退註，常見於申請開新看板而資料不完整的板主)。\n");
	pressanykey();
    }
}

static int
create_regform_request()
{
    FILE *fn;

    char fname[PATHLEN];
    setuserfile(fname, FN_REGFORM);
    fn = fopen(fname, "wt");	// regform 2: replace model

    if (!fn)
	return 0;

    // create request data
    fprintf(fn, "uid: %s\n",    cuser.userid);
    fprintf(fn, "name: %s\n",   cuser.realname);
    fprintf(fn, "career: %s\n", cuser.career);
    fprintf(fn, "addr: %s\n",   cuser.address);
    fprintf(fn, "email: %s\n",  cuser.email);
    fprintf(fn, "----\n");
    fclose(fn);

    // Submit to person.svc queue (shared with web gateway).
    if (person_svc_regform_submit(cuser.person_id, cuser.realname, cuser.career,
                                  cuser.address, cuser.email, cuser.lasthost,
                                  !HasUserFlag(UF_FOREIGN)) < 0)
        return 0;

    // save justify information
    pwcuRegSetTemporaryJustify("<Manual>");
    return 1;
}

static int
register_email_input(email_input_t *ein)
{
    char *email = ein->email;
    getfield(15,
	    ein->allow_untrusted ? NULL : "自動認證用",
	    ein->allow_untrusted ? NULL : (REGNOTES_ROOT "email"),
	    "E-Mail Address", email, EMAILSZ);
    strip_blank(email, email);
    if (strlen(email) == 0)
	return REGISTER_ERR_CANCEL;

    // before long waiting, alert user
    move(18, 0); clrtobot();
    outs("正在確認 email, 請稍候...\n");
    doupdate();

    if (!check_regmail(ein))
	return REGISTER_ERR_INVALID_EMAIL;

    // An email is one account's for good, even of a deleted one.
    switch (person_svc_email_available(email, ein->person)) {
	case 0:
	    break;
	case 1:
	    vmsg("此信箱已被其他帳號使用過，請改用別的信箱。");
	    return REGISTER_ERR_INVALID_EMAIL;
	case 2:
	    vmsg("此信箱已被封鎖，無法使用。");
	    return REGISTER_ERR_INVALID_EMAIL;
	default:
	    vmsg("系統錯誤，請稍後再試。");
	    return REGISTER_ERR_INVALID_EMAIL;
    }

    if (!ein->allow_untrusted) {
	const char *reason = site_get_email_reject_reason(email);
	if (reason) {
	    move(15, 0); clrtobot();
	    mvouts(17, 0, reason);
	    pressanykey();
	    return REGISTER_ERR_INVALID_EMAIL;
	}
    }

    if (ein->is_trusted) {
	move(17, 0); clrtobot();
	outs(ANSI_COLOR(1;31)
		"\n提醒您: 如果之後發現您的資料有問題，不僅帳號認證會被撤銷，\n"
		"這個信箱也不能再用來自動認證。\n" ANSI_RESET);
    } else if (ein->warn_untrusted) {
	move(17, 0); clrtobot();
	outs(ANSI_COLOR(1;31)
		"\n提醒您: 這個信箱可當聯絡信箱，但不在自動認證名單內；\n"
		"之後請至 (U) -> (R) 完成帳號認證，才能使用完整功能。\n" ANSI_RESET);
    } else {
	move(17, 0); clrtobot();
    }
    char yn[3];
    getdata(16, 0, "請再次確認此 E-Mail 位置正確嗎? [y/N]",
	    yn, sizeof(yn), LCECHO);
    clrtobot();
    if (yn[0] != 'y')
	return REGISTER_ERR_AGAIN;
    return REGISTER_OK;
}

// Whether account person has not verified by method yet (tells the user
// when it has, or when it cannot be told).
bool
verifydb_check_vmethod_unused(uint32_t person, int32_t method)
{
    person_verification_t v[8];
    int n = person_svc_verifications(person, v, 8);

    if (n < 0) {
	vmsg("系統暫時無法使用，請稍候再試。");
	return false;
    }
    for (int i = 0; i < n; i++) {
	if (v[i].method == method) {
	    vmsg("您已經使用過此方式認證。");
	    return false;
	}
    }
    return true;
}

// Records that account person verified email (person.svc).
static int
register_record_email(uint32_t person, const char *email)
{
    char lcemail[EMAILSZ];

    str_lower(lcemail, email);
    if (person_svc_verify_set(person, VMETHOD_EMAIL, lcemail, 0) != 0)
	return REGISTER_ERR_RECORD;
    return REGISTER_OK;
}

void register_mail_complete_and_exit() {
    mail_muser(cuser, "[帳號認證通過]", FN_REG_ACCEPTED);
#if FOREIGN_REG_DAY > 0
    if(HasUserFlag(UF_FOREIGN))
	mail_muser(cuser, "[出入境管理局]", "etc/foreign_welcome");
#endif

    outs("\n帳號認證完成，重新上站後將取得完整權限\n"
	   "請按下任一鍵跳離後重新上站~ :)");
    pressanykey();
    u_exit("registed");
    exit(0);
    assert(!"unreached");
}

////////////////////////////////////////////////////////////////////////////
// Email Verification
////////////////////////////////////////////////////////////////////////////

// The email on disk: another session may have changed it since this one
// loaded cuser. Returns -1, saying so, when the slot does not hold this
// account any more (or cannot be read): nothing may be written to it then.
static int
disk_email(char *buf, size_t size)
{
    userec_t u;

    if (passwd_sync_query(usernum, &u) != 0 ||
	strcmp(u.userid, cuser.userid) != 0 ||
	u.firstlogin != cuser.firstlogin) {
	vmsg("系統錯誤，無法讀取帳號資料。");
	return -1;
    }
    strlcpy(buf, u.email, size);
    return 0;
}

static int notify_email_change(const char *userid, const char *email)
{
    int ret = bsmtp("etc/emailchanged",
		    TEMPFORMAT(128, " %s - %s (%s) - 聯絡信箱已變更",
			       BBSNAME, userid, fromhost),
		    email, "non-exist");

    return ret < 0 ? -1 : 0;
}

// Logs a change of the contact email and tells the old address.
static void
contact_email_changed(const char *tag, const char *oldemail, const char *email)
{
    log_user_security(cuser.userid, "%s (%s) %s -> %s\n", fromhost, tag,
		      oldemail, email);
    if (is_valid_email(oldemail))
	notify_email_change(cuser.userid, oldemail);
}

// Whether a listed email may approve this account now: not approved,
// allowed codes, old enough, and never approved by email before (a
// sysop may have taken it back).
static bool
may_register_by_email(void)
{
    person_verification_t v[8];
    int n;

    if (HasUserPerm(PERM_ACCEPTED) || (cuser.userlevel & PERM_NEED_APPROVAL))
	return false;
    if (REGISTER_MIN_ACCOUNT_DAYS > 0 &&
	time4_days_elapsed(now, cuser.firstlogin) < REGISTER_MIN_ACCOUNT_DAYS)
	return false;
    if ((n = person_svc_verifications((uint32_t)usernum, v, 8)) < 0)
	return false;
    for (int i = 0; i < n; i++)
	if (v[i].method == VMETHOD_EMAIL)
	    return false;
    return true;
}

// Approves the account by email, verified and in the allow list, as its
// contact email; ends the session (the new permissions need a login).
static void
register_by_email(const char *email, const char *oldemail)
{
    char justify[sizeof(cuser.justify)];

    log_user_security(cuser.userid, "%s (EmailVerify) %s -> %s\n", fromhost,
		      oldemail, email);
    if (register_record_email((uint32_t)usernum, email) != REGISTER_OK) {
	log_user_security(cuser.userid, "%s (EmailVerify) recording %s failed\n",
			  fromhost, email);
	return; // still the contact email
    }
    SNPRINTF(justify, "<E-Mail>: %s", Cdate4(&now));
    if (pwcuRegCompleteEmailJustify(email, justify) != 0) {
	log_user_security(cuser.userid,
			  "%s (EmailVerify) saving %s to passwd failed\n",
			  fromhost, email);
	vmsg("信箱自動認證設定失敗，請重新上站。");
	u_exit("regfail");
	exit(0);
    }
    if (strcmp(oldemail, email) != 0 && is_valid_email(oldemail))
	notify_email_change(cuser.userid, oldemail);
    register_mail_complete_and_exit();
}

// The email verification of the registration menu: an email in the allow
// list only (its notes and notice shown), which becomes the contact email.
static void
u_email_verification(void)
{
    char email[EMAILSZ] = {};
    char oldemail[sizeof(cuser.email)];

    if (!verifydb_check_vmethod_unused((uint32_t)usernum, VMETHOD_EMAIL))
	return;
    if (cuser.userlevel & PERM_NEED_APPROVAL) {
	vmsg("此帳號需經人工審核，請改填註冊認證申請單。");
	return;
    }
    // It replaces the contact email, a password-reset channel (/recover),
    // so re-authenticate as change_contact_email's caller does.
    if (reauth_password_and_2fa("未進行信箱自動認證") != 0)
	return;

    email_input_t ein = {};
    ein.email = email;
    ein.person = (uint32_t)usernum;
    ein.purpose = "verify";
    if (register_email_verification(&ein, 0) != REGISTER_OK)
	return;
    assert(ein.is_trusted);
    if (disk_email(oldemail, sizeof(oldemail)) != 0)
	return;
    if (strcasecmp(email, oldemail) != 0 && confirm_current_email() != 0)
	return;
    register_by_email(email, oldemail);
    vmsg("信箱自動認證設定失敗，請稍後至 (U) -> (R) 再試一次。");
}

static reg_method_t email_reg_method_ops = {
    .disp_name = "信箱自動認證",
    .enter = u_email_verification,
};

////////////////////////////////////////////////////////////////////////////
// SMS Verification
////////////////////////////////////////////////////////////////////////////

#ifdef USE_SMS_VERIFICATION

static reg_method_t sms_reg_method_ops = {
    .disp_name = "手機認證",
    .enter = u_sms_verification,
};
static reg_method_t prg_sms_reg_method_ops = {
    .disp_name = "手機認證 (程式組)",
    .enter = u_sms_verification,
};

#endif

////////////////////////////////////////////////////////////////////////////
// Manual Verification
////////////////////////////////////////////////////////////////////////////

typedef struct {
    bool is_living_in_tw;
    char rname[20];
    char career[40];
    char addr[50];
} manual_reg_form_data_t;

static const char *
validate_manual_reg_name(const vform_field_t *f GCC_UNUSED, const void *val, void *priv GCC_UNUSED)
{
    return isvalidname((char *)val);
}

static const char *
validate_manual_reg_career(const vform_field_t *f GCC_UNUSED, const void *val, void *priv GCC_UNUSED)
{
    return isvalidcareer((char *)val);
}

static const char *
validate_manual_reg_addr(const vform_field_t *f GCC_UNUSED, const void *val, void *priv)
{
    const manual_reg_form_data_t *data = (const manual_reg_form_data_t *)priv;
    return isvalidaddr((char *)val, data->is_living_in_tw ? 0 : 1);
}

static const vform_field_t manual_reg_fields[] = {
    VFORM_FIELD_BOOL_NOTES("是否現在住在台灣", "若居住於海外請選否",
                           REGNOTES_ROOT "foreign", manual_reg_form_data_t, is_living_in_tw),
    VFORM_FIELD_TEXT("真實姓名", "請用本名",
                     REGNOTES_ROOT "name", manual_reg_form_data_t, rname, 0, validate_manual_reg_name),
    VFORM_FIELD_TEXT("服務單位", "(畢業)學校(含系所年級)或單位職稱",
                     REGNOTES_ROOT "career", manual_reg_form_data_t, career, 0, validate_manual_reg_career),
    VFORM_FIELD_TEXT("目前住址", "含縣市及門寢號碼(台北請加行政區)",
                     REGNOTES_ROOT "address", manual_reg_form_data_t, addr, 0, validate_manual_reg_addr),
};

static const vform_def_t manual_reg_form = {
    .title        = "填寫註冊認證申請單",
    .mode         = VFORM_MODE_WIZARD,
    .fields       = manual_reg_fields,
    .num_fields   = ARRAY_SIZE(manual_reg_fields),
    .submit_prompt = "以上資料是否正確(Y/N)？(Q)取消申請 [N]: ",
    .show_summary = true,
};

void
u_manual_verification(void)
{
    int		    i = 0;

    if (cuser.userlevel & PERM_ACCEPTED) {
	vmsg("您的帳號已通過認證，不需要再填寫註冊認證申請單。");
	return;
    }


    // TODO REGFORM 2 checks 2 parts.
    i = person_svc_regform_pending(cuser.person_id);
    if (i <= 0)
        i = file_find_entry(FN_REQLIST, cuser.userid);

    if (i > 0)
    {
	vs_hdr("註冊認證申請單審核中");
	move(3, 0);
	prints("   您的註冊認證申請單尚在處理中(處理順位: %d)，請耐心等候\n\n", i);
	outs("   * 如果您之前曾通過帳號認證但又看到此訊息，\n"
	     "     代表您的認證已被撤銷 (退註；建立新看板的流程中\n"
	    "      會檢查板主的註冊資料，若您最近有申請開新看板則屬此項)\n\n"
	     "   * 如果您已收到驗證碼卻看到這個畫面，代表您在使用信箱自動認證後\n"
	     "     " ANSI_COLOR(1;31) "又另外申請了站長直接人工審核的註冊認證申請單。"
		ANSI_RESET "\n"
	     "     送出註冊認證申請單後驗證碼自動失效，要等到審核完成\n"
	     "      (會多花很多時間，數天到數週是正常的) ，所以請耐心等候。\n\n");
	vmsg("您的註冊認證申請單尚在處理中");
	return;
    }

    if (IS_ENABLED(CONFIG_MANUAL_NOREGCODE) &&
        !HasUserPerm(PERM_NEED_APPROVAL)) {
	vmsg("註冊認證申請單只開放給需人工審核的帳號，請使用其他認證方式。");
	return;
    }
    manual_reg_form_data_t regdata = {
	.is_living_in_tw = !HasUserFlag(UF_FOREIGN),
    };
    STRLCPY(regdata.rname, cuser.realname);
    STRLCPY(regdata.addr, cuser.address);
    STRLCPY(regdata.career, cuser.career);

    // show REGNOTES_ROOT front page
    if (dashs(REGNOTES_ROOT "front") > 0)
    {
	clear();
	vs_hdr("註冊認證申請單填寫說明");
	show_file(REGNOTES_ROOT "front", 1, t_lines-2, SHOWFILE_ALLOW_ALL);
	vmsg(NULL);
    }

    if (!vform_run_wizard(&manual_reg_form, &regdata, &regdata))
	return;

    int isForeign = regdata.is_living_in_tw ? 0 : 1;
    // copy values to cuser
    pwcuRegisterSetInfo(regdata.rname, regdata.addr, regdata.career, isForeign);

    // Manual verification.
    if (!create_regform_request())
	vmsg("註冊認證申請單建立失敗。請至 " BN_BUGREPORT " 報告。");
}

static reg_method_t manual_reg_method_ops = {
    .disp_name = "註冊認證申請單 (人工審核)",
    .enter = u_manual_verification,
};

////////////////////////////////////////////////////////////////////////////
// Account Verification Menu
////////////////////////////////////////////////////////////////////////////

static int
load_reg_methods(reg_method_t *rms, size_t maxcount)
{
    char line[80], *p;

    FILE *fp = fopen(FN_REG_METHODS, "r");
    if (!fp)
	return 0;

    size_t i = 0;
    while (i < maxcount && fgets(line, sizeof(line), fp) != NULL) {
	// Cut off at comment, new-line or other space-like chars.
	strtok_r(line, "# \t\n", &p);

	if (!strcmp(line, "manual"))
	    rms[i++] = manual_reg_method_ops;
	else if (!strcmp(line, "email"))
	    rms[i++] = email_reg_method_ops;
#ifdef USE_SMS_VERIFICATION
	else if (!strcmp(line, "sms"))
	    rms[i++] = sms_reg_method_ops;
	else if (HasUserPerm(PERM_PRG) && !strcmp(line, "prg_sms"))
	    rms[i++] = prg_sms_reg_method_ops;
#endif
    }

    fclose(fp);
    return i;
}

int
u_register()
{
    char ans[3] = {};
    int pick;
    reg_method_t rms[MAX_REG_METHODS];

    if (HasUserPerm(PERM_ACCEPTED)) {
	vmsg("您的帳號已經通過認證。");
	return FULLUPDATE;
    }

    size_t n = load_reg_methods(rms, MAX_REG_METHODS);
    if (!n) {
	vmsg("目前暫時不開放帳號認證。");
	return FULLUPDATE;
    }

    if (REGISTER_MIN_ACCOUNT_DAYS > 0 &&
        time4_days_elapsed(now, cuser.firstlogin) < REGISTER_MIN_ACCOUNT_DAYS) {
	vmsgf("帳號需註冊滿 %d 天才能進行帳號認證。", REGISTER_MIN_ACCOUNT_DAYS);
	return FULLUPDATE;
    }

    if (!is_valid_email(cuser.email)) {
	vmsg("進行帳號認證前，請先設定並驗證聯絡信箱。");
	if (change_contact_email(0) != 0 || !is_valid_email(cuser.email))
	    return FULLUPDATE;
    }

    clear();
    vs_hdr("選擇帳號認證方式");
    outs("\n");
    outs("  聯絡信箱在自動認證名單內時，設定後會自動通過帳號認證。\n");
    prints("  目前聯絡信箱: " ANSI_COLOR(1;33) "%s" ANSI_RESET "\n", cuser.email);
    outs("  如果這個信箱不正確，請先至 (U) -> (I) -> (M) 重新驗證再開始申請。\n\n");

    int y = 7;

    for (size_t i = 0; i < n; i++) {
	prints("  [%lu] %s\n", i + 1, rms[i].disp_name);
    }
    getdata(y + n, 2, "認證方式 ", ans, sizeof(ans), LCECHO);
    pick = atoi(ans);
    if (pick < 1 || (size_t) pick > n) {
	vmsg("操作取消。");
	return FULLUPDATE;
    }
    rms[pick - 1].enter();
    return FULLUPDATE;
}

////////////////////////////////////////////////////////////////////////////
// Contact Email Functions
////////////////////////////////////////////////////////////////////////////

// change_contact_email
//
// Params:
//   skip_same_email_check:
//     whether to skip checking the input email is the same as the original
//     email.
//     0: not skip checking (to check whether they are the same.)
//     1: skip checking (not to check whether they are the same.)
//
// Return:
//   int: 0: saved (when the account's record cannot be read or saved,
//   the session ends) -1: not done
//   (the user cancelled or the address was refused; check_register() asks
//   again)
int
change_contact_email(bool skip_same_email_check)
{
    char email[EMAILSZ] = {};
    memcpy(email, cuser.email, sizeof(email));

    email_input_t ein = {};
    ein.email = email;
    ein.person = (uint32_t)usernum;
    ein.purpose = "contact";
    ein.allow_untrusted = true;
    if (register_email_verification(&ein, skip_same_email_check) != REGISTER_OK)
	return -1;

    // When the record no longer holds this account (disk_email(), or the
    // save failing in pwcuInitCUser()), end the session rather than go on
    // with it; returning would also let check_register() go on without a
    // contact email, or ask again and again.
    char oldemail[sizeof(cuser.email)];
    if (disk_email(oldemail, sizeof(oldemail)) != 0) {
	u_exit("emailfail");
	exit(0);
    }
    // An email in the auto-approve list approves the account too, as at sign-up.
    if (ein.is_trusted && may_register_by_email())
	register_by_email(email, oldemail);
    if (pwcuSetEmail(email) != 0) {
	log_user_security(cuser.userid,
			  "%s (ContactEmail) saving %s to passwd failed\n",
			  fromhost, email);
	vmsg("聯絡信箱更新失敗，請重新上站。");
	u_exit("emailfail");
	exit(0);
    }
    // Compare with the address on disk, which another session may have
    // set to this one already: then nothing changed to log or tell.
    if (strcmp(oldemail, email) != 0)
	contact_email_changed("ContactEmail", oldemail, email);
    // How it verified itself, for /recover and the sysops.
    if (ein.is_trusted)
	register_record_email((uint32_t)usernum, email);

    vmsg("聯絡信箱更新完成。");

    return 0;
}

////////////////////////////////////////////////////////////////////////////
// Regform Utilities
////////////////////////////////////////////////////////////////////////////

// TODO define and use structure instead, even in reg request file.
typedef struct {
    userec_t	u;	// user record
    char	online;
    uint32_t	app_id;	// person.svc registration form ID (0: legacy file)
    char	realname[64];
    char	career[128];
    char	address[168];
} RegformEntry;

// regform format utilities

static int
print_regform_entry(const RegformEntry *pre, FILE *fp, int close)
{
    fprintf(fp, "uid: %s\n",	pre->u.userid);
    fprintf(fp, "name: %s\n",	pre->realname[0] ? pre->realname : pre->u.realname);
    fprintf(fp, "career: %s\n", pre->career[0] ? pre->career : pre->u.career);
    fprintf(fp, "addr: %s\n",	pre->address[0] ? pre->address : pre->u.address);
    fprintf(fp, "lasthost: %s\n", pre->u.lasthost);
    if (close)
	fprintf(fp, "----\n");
    return 1;
}

// The size to hold concat_regform_entry_localized
#define REGFORM_LOCALIZED_ENTRIES_BUFSIZE   (10 * STRLEN)

static int
concat_regform_entry_localized(const RegformEntry *pre, char *result, int maxlen)
{
    int len = strlen(result);
    snprintf(result + len, maxlen - len, "使用者ID: %s\n", pre->u.userid);
    len = strlen(result);
    snprintf(result + len, maxlen - len, "真實姓名: %s\n", pre->realname[0] ? pre->realname : pre->u.realname);
    len = strlen(result);
    snprintf(result + len, maxlen - len, "職業學校: %s\n", pre->career[0] ? pre->career : pre->u.career);
    len = strlen(result);
    snprintf(result + len, maxlen - len, "目前住址: %s\n", pre->address[0] ? pre->address : pre->u.address);
    len = strlen(result);
    snprintf(result + len, maxlen - len, "上站位置: %s\n", pre->u.lasthost);
    len = strlen(result);
    snprintf(result + len, maxlen - len, "----\n");
    return 1;
}

static int
print_regform_entry_localized(const RegformEntry *pre, FILE *fp)
{
    char buf[REGFORM_LOCALIZED_ENTRIES_BUFSIZE];
    buf[0] = '\0';
    concat_regform_entry_localized(pre, buf, sizeof(buf));
    fputs(buf, fp);
    return 1;
}

int
append_regform(const RegformEntry *pre, const char *logfn, const char *ext)
{
    FILE *fout = fopen(logfn, "at");
    if (!fout)
	return 0;

    print_regform_entry(pre, fout, 0);
    if (ext)
    {
	syncnow();
	fprintf(fout, "Date: %s\n", Cdate4(&now));
	if (*ext)
	    fputs(ext, fout);
    }
    // close it
    fprintf(fout, "----\n");
    fclose(fout);
    return 1;
}

// prototype declare
static void regform_print_reasons(const char *reason, FILE *fp);
static void regform_concat_reasons(const char *reason, char *result, int maxlen);

int regform_estimate_queuesize()
{
    int n = person_svc_regform_count();
    if (n >= 0)
        return n;
    return dashs(FN_REQLIST) / IDLEN;
}

/////////////////////////////////////////////////////////////////////////////
// Administration (SYSOP Validation)
/////////////////////////////////////////////////////////////////////////////

#define REJECT_REASONS	(5)
#define REASON_SIZE	(60)
static const char *reasonstr[REJECT_REASONS] = {
    "請輸入真實姓名",
    "請詳填最高學歷(含入學年度)或服務單位(含單位所在縣市及職稱)",
    "請詳填住址(含鄉鎮市區名, 並請填寫至最小單位)",
    "請詳實填寫註冊申請表, 填寫說明請見: http://goo.gl/pyUejf",
    "請用中文填寫申請單",
};

#define REASON_FIRSTABBREV '0'
#define REASON_IN_ABBREV(x) \
    ((x) >= REASON_FIRSTABBREV && (x) - REASON_FIRSTABBREV < REJECT_REASONS)
#define REASON_EXPANDABBREV(x)	 reasonstr[(x) - REASON_FIRSTABBREV]

void
regform_log2board(const RegformEntry *pre GCC_UNUSED, char accepted GCC_UNUSED,
                  const char *reason GCC_UNUSED, int priority GCC_UNUSED)
{
#ifdef BN_ID_RECORD
    char *title2 = NULL;

    // The message may contain ANSI escape sequences (regform_concat_reasons)
    char msg[ANSILINELEN * REJECT_REASONS + REGFORM_LOCALIZED_ENTRIES_BUFSIZE];

    AUTO_STR(title, "[審核] %s: %s (%s: %s)",
	    accepted ? "○通過":"╳退回", pre->u.userid,
	    priority ? "指定審核" : "審核者",
	    cuser.userid);

    // reduce mail header title
    title2 = strchr(title, ' ');
    if (title2) title2++;


    // construct msg
    STRLCPY(msg, title2 ? title2 : title);
    STRLCAT(msg, "\n");
    if (!accepted) {
	regform_concat_reasons(reason, msg, sizeof(msg));
    }
    STRLCAT(msg, "\n");
    concat_regform_entry_localized(pre, msg, sizeof(msg));

    post_msg(BN_ID_RECORD, title, msg, "[註冊系統]");
#endif  // BN_ID_RECORD
}

void
regform_accept(const char *userid, const char *justify)
{
    char buf[PATHLEN];
    int unum = 0;
    userec_t muser;

    unum = getuser(userid, &muser);
    if (unum == 0)
	return; // invalid user

    muser.userlevel |= (PERM_ACCEPTED | PERM_POST);
    STRLCPY(muser.justify, justify);
    // userec.email is the contact email: a manual accept keeps it.
    bof_bbs_set_registration_t r = {
	.person.bbs_local_user = bof_bbs_local_user(unum, muser.firstlogin),
	.set = BOF_BBS_REG_JUSTIFY,
	.justify = justify, .reason = "registered",
	.perm_set = PERM_ACCEPTED | PERM_POST };
    if (bof_bbs_set_registration(NULL, &r, NULL) != BOF_OK)
	return;

    // handle files
    sethomefile(buf, muser.userid, FN_REJECT_NOTIFY);
    unlink(buf);

    // alert online users?
    if (utmp_person(unum, 1))
    {
	kick_all(muser.userid);
    }

    // According to suggestions by PTT BBS account sysops,
    // it is better to use anonymous here.
#if FOREIGN_REG_DAY > 0
    if(muser.uflag & UF_FOREIGN)
	mail_send_file(muser.userid, "[System] Account Approved ", "etc/foreign_welcome", "[SYSTEM]");
    else
#endif
    // last: send notification mail
    mail_send_file(muser.userid,  "[系統通知] 帳號認證通過 ",  FN_REG_ACCEPTED, 
	    "[系統通知]");
}

void
regform_reject(const char *userid, const char *reason, const RegformEntry *pre)
{
    char buf[PATHLEN];
    FILE *fp = NULL;
    int unum = 0;
    userec_t muser;

    unum = getuser(userid, &muser);
    if (unum == 0)
	return; // invalid user

    muser.userlevel &= ~(PERM_ACCEPTED | PERM_POST);
    bof_bbs_set_perms_t req = {
	.person.bbs_local_user = bof_bbs_local_user(unum, muser.firstlogin),
	.clear = PERM_ACCEPTED | PERM_POST, .reason = "registration rejected" };
    if (bof_bbs_set_perms(NULL, &req, NULL) != BOF_OK)
	return;

    // alert online users?
    if (utmp_person(unum, 1))
    {
	sendalert(muser.userid,  ALERT_PWD_PERM); // force to reload perm
	kick_all(muser.userid);
    }

    // last: send notification
    mkuserdir(muser.userid);
    sethomefile(buf, muser.userid, FN_REJECT_NOTIFY);
    fp = fopen(buf, "wt");
    assert(fp);
    syncnow();

    // log reference for mail-reply.
    fprintf(fp, "#P%010d\n\n", usernum);

    if(pre) print_regform_entry_localized(pre, fp);
    fprintf(fp, "%s 註冊認證申請單被退回。\n", Cdate4(&now));

    // multiple abbrev loop
    regform_print_reasons(reason, fp);
    fprintf(fp, "--\n");
    fclose(fp);

    // if current site has extra notes
    if (dashf(FN_REJECT_NOTES))
	AppendTail(FN_REJECT_NOTES, buf, 0);

    // According to suggestions by PTT BBS account sysops,
    // it is better to use anonymous here.
    //
    // XXX how to handle the notification file better?
    // mail_log2id: do not use move.
    // mail_muser(muser, "[註冊失敗]", buf);

    // use regform2! no need to set 'newmail'.
    mail_send_file(muser.userid,  "[註冊認證申請單退回記錄]",  buf,  "[註冊系統]");
}

static void prompt_regform_ui(void);

static void
regform_concat_reasons(const char *reason, char *result, int maxlen)
{
    int len = strlen(result);
    // multiple abbrev loop
    if (REASON_IN_ABBREV(reason[0]))
    {
	int i = 0;
	for (i = 0; reason[i] && REASON_IN_ABBREV(reason[i]); i++) {
            snprintf(result + len, maxlen - len,
                     ANSI_COLOR(1;33)
                     "[退回原因] %s" ANSI_RESET "\n",
                     REASON_EXPANDABBREV(reason[i]));
            len = strlen(result);
	}
    } else {
        snprintf(result + len, maxlen - len,
                 ANSI_COLOR(1;33) "[退回原因] %s" ANSI_RESET "\n", reason);
    }
}

static void
regform_print_reasons(const char *reason, FILE *fp)
{
    // the messages may contain ANSI escapes
    char msg[ANSILINELEN * REJECT_REASONS];
    msg[0] = '\0';
    regform_concat_reasons(reason, msg, sizeof(msg));
    fputs(msg, fp);
}

static void
resolve_reason(char *s, int y, int force)
{
    // should start with REASON_FIRSTABBREV
    const char *reason_prompt =
	" (0)真實姓名 (1)詳填系級 (2)完整住址"
	" (3)確實填寫 (4)中文填寫";

    s[0] = 0;
    move(y, 0);
    outs(reason_prompt); outs("\n");

    do {
	getdata(y+1, 0, "退回原因: ", s, REASON_SIZE, DOECHO);

	// convert abbrev reasons (format: single digit, or multiple digites)
	if (REASON_IN_ABBREV(s[0]))
	{
	    if (s[1] == 0) // simple replace ment
	    {
		strlcpy(s, REASON_EXPANDABBREV(s[0]),
			REASON_SIZE);
	    } else {
		// strip until all digites
		char *p = s;
		while (*p)
		{
		    if (!REASON_IN_ABBREV(*p))
			*p = ' ';
		    p++;
		}
		strip_blank(s, s);
		strlcat(s, " [多重原因]", REASON_SIZE);
	    }
	}

	if (!force && !*s)
	    return;

	if (strlen(s) < 4)
	{
	    if (vmsg("原因太短。 要取消退回嗎？ (y/N): ") == 'y')
	    {
		*s = 0;
		return;
	    }
	}
    } while (strlen(s) < 4);
}

////////////////////////////////////////////////////////////////////////////
// Regform2 API
////////////////////////////////////////////////////////////////////////////

// registration queue
int
regq_append(const char *userid)
{
    if (file_append_entry(FN_REQLIST, userid) < 0)
	return 0;
    return 1;
}

int
regq_find(const char *userid)
{
    return file_find_entry(FN_REQLIST, userid);
}

int
regq_delete(const char *userid)
{
    return file_delete_entry(FN_REQLIST, userid, 0);
}

// user home regform operation
int
regfrm_exist(const char *userid)
{
    char fn[PATHLEN];
    sethomefile(fn, userid, FN_REGFORM);
    return  dashf(fn) ? 1 : 0;
}

int
regfrm_delete(const char *userid)
{
    char fn[PATHLEN];
    sethomefile(fn, userid, FN_REGFORM);

#ifdef DBG_DRYRUN
    // dry run!
    vmsgf("regfrm_delete (%s)", userid);
    return 1;
#endif

    userec_t u;
    if (getuser(userid, &u) > 0)
        person_svc_regform_delete(u.person_id, cuser.person_id);

    // directly delete.
    unlink(fn);

    // remove from queue
    regq_delete(userid);
    return 1;
}

int
regfrm_load(const char *userid, RegformEntry *pre)
{
    // FILE *fp = NULL;
    char fn[PATHLEN];
    int unum = 0;

    memset(pre, 0, sizeof(RegformEntry));

    // first check if user exists.
    unum = getuser(userid, &(pre->u));

    // valid unum starts at 1.
    if (unum < 1)
	return 0;

    // Load pending form from person.svc first (supports full DB lengths).
    person_regform_t rf;
    if (person_svc_regform_get(pre->u.person_id, &rf) > 0) {
        pre->app_id = rf.app_id;
        STRLCPY(pre->realname, rf.realname);
        STRLCPY(pre->career, rf.career);
        STRLCPY(pre->address, rf.address);
    } else {
        // Fallback to legacy regform file.
        sethomefile(fn, userid, FN_REGFORM);
        if (!dashf(fn))
            return 0;
        STRLCPY(pre->realname, pre->u.realname);
        STRLCPY(pre->career, pre->u.career);
        STRLCPY(pre->address, pre->u.address);
    }

#ifndef DBG_DRYRUN
    // check if user is already registered
    if (pre->u.userlevel & PERM_ACCEPTED)
    {
	regfrm_delete(userid);
	return 0;
    }
#endif

    // load regform
    // (deprecated in current version, we use real user data now)

    // fill RegformEntry data
    pre->online = utmp_person(unum, 1) ? 1 : 0;

    return 1;
}

int
regfrm_save(const char *userid, const RegformEntry *pre)
{
    FILE *fp = NULL;
    char fn[PATHLEN];
    int ret = 0;
    sethomefile(fn, userid, FN_REGFORM);

    fp = fopen(fn, "wt");
    if (!fp)
	return 0;
    ret = print_regform_entry(pre, fp, 1);
    fclose(fp);
    return ret;
}

int
regfrm_trylock(const char *userid)
{
    int fd = 0;
    char fn[PATHLEN];
    sethomefile(fn, userid, FN_REGFORM);
    if (!dashf(fn)) {
        userec_t u;
        if (getuser(userid, &u) > 0 && person_svc_regform_pending(u.person_id) > 0)
            return open("/dev/null", O_RDONLY);
        return 0;
    }
    fd = open(fn, O_RDONLY);
    if (fd < 0) return 0;
    if (flock(fd, LOCK_EX|LOCK_NB) == 0)
	return fd;
    close(fd);
    return 0;
}

int
regfrm_unlock(int lockfd)
{
    int fd = lockfd;
    if (lockfd <= 0)
	return 0;
    lockfd =  flock(fd, LOCK_UN) == 0 ? 1 : 0;
    close(fd);
    return lockfd;
}

// Has bof.svc approve (reason NULL) or reject a form of person.svc: 0 if it
// was not, e.g. as another sysop did meanwhile.
static int
regform_review(const RegformEntry *pre, const char *reason)
{
    char full[STRLEN * REJECT_REASONS] = "";

    size_t n = 0;

    while (reason && REASON_IN_ABBREV(reason[n]))
        n++;
    if (n && (!reason[n] || reason[n] == ' ')) { // not "3F ..."
        for (; n > 0; n--, reason++) {
            if (*full)
                STRLCAT(full, " / ");
            STRLCAT(full, REASON_EXPANDABBREV(*reason));
        }
        reason = full;
    }
    if (bofsvc_review_regform(cuser.userid, fromhost, pre->app_id, !reason,
                              reason) < 0) {
        vmsgf("%s 的申請單未處理: %s", pre->u.userid, bofsvc_last_error());
        return 0;
    }
    if (utmp_person(pre->u.person_id, 1))
        kick_all(pre->u.userid);
    return 1;
}

// regform processors
int
regfrm_accept(RegformEntry *pre, int priority)
{
    char justify[REGLEN+1];
    char fn[PATHLEN], fnlog[PATHLEN];

#ifdef DBG_DRYRUN
    // dry run!
    vmsg("regfrm_accept");
    return 1;
#endif

    sethomefile(fn, pre->u.userid, FN_REGFORM);

    // build justify string
    SNPRINTF(justify, "[%s] %s", cuser.userid, Cdate4(&now));

    // call handler
    if (!pre->app_id)
        regform_accept(pre->u.userid, justify);
    else if (!regform_review(pre, NULL))
        return 0;

    // log to user home
    sethomefile(fnlog, pre->u.userid, FN_REGFORM_LOG);
    append_regform(pre, fnlog, "");

    // log to global history
    append_regform(pre, FN_REGISTER_LOG,
		   TEMPFORMAT(STRLEN * 2, "Approved: %s -> %s\n",
			      cuser.userid, pre->u.userid));

    // log to board
    regform_log2board(pre, 1, NULL, priority);

    // remove from queue
    unlink(fn);
    regq_delete(pre->u.userid);
    return 1;
}

int
regfrm_reject(RegformEntry *pre, const char *reason, int priority)
{
    char fn[PATHLEN];

#ifdef DBG_DRYRUN
    // dry run!
    vmsg("regfrm_reject");
    return 1;
#endif

    sethomefile(fn, pre->u.userid, FN_REGFORM);

    // call handler
    if (!pre->app_id)
        regform_reject(pre->u.userid, reason, pre);
    else if (!regform_review(pre, reason))
        return 0;

    // log to global history
    append_regform(pre, FN_REGISTER_LOG,
		   TEMPFORMAT(STRLEN * 2, "Rejected: %s -> %s [%s]\n",
			      cuser.userid, pre->u.userid, reason));

    // log to board
    regform_log2board(pre, 0, reason, priority);

    // remove from queue
    unlink(fn);
    regq_delete(pre->u.userid);
    return 1;
}

// working queue
FILE *
regq_init_pull()
{
    FILE *fp = tmpfile(), *src = NULL;
    char ids[100][IDLEN + 1];
    char buf[STRLEN];
    int n, i;
    if (!fp) return NULL;
    n = person_svc_regform_list_ids(ids, 100);
    for (i = 0; i < n; i++)
        fprintf(fp, "%s\n", ids[i]);
    if (n <= 0) {
        src = fopen(FN_REQLIST, "rt");
        if (!src) { fclose(fp); return NULL; }
        while (fgets(buf, sizeof(buf), src))
            fputs(buf, fp);
        fclose(src);
    }
    rewind(fp);
    return fp;
}

int
regq_pull(FILE *fp, char *uid)
{
    char buf[STRLEN];
    size_t idlen = 0;
    uid[0] = 0;
    if (fgets(buf, sizeof(buf), fp) == NULL)
	return 0;
    idlen = strcspn(buf, str_space);
    if (idlen < 1) return 0;
    if (idlen > IDLEN) idlen = IDLEN;
    strlcpy(uid, buf, idlen+1);
    return 1;
}

int
regq_end_pull(FILE *fp)
{
    // no need to unlink because fp is a tmpfile.
    if (!fp) return 0;
    fclose(fp);
    return 1;
}

static void
reg_print_wrapped(const char *label, const char *src)
{
    int width = (t_columns > 20 ? t_columns : 80) - 7;
    const char *s = src ? src : "";
    int first = 1;
    do {
        int len = 0, cols = 0;
        while (s[len] && cols < width) {
            if ((unsigned char)s[len] >= 0x80 && s[len + 1]) {
                if (cols + 2 > width)
                    break;
                len += 2;
                cols += 2;
            } else {
                len++;
                cols++;
            }
        }
        if (first) {
            prints("%s: %.*s\n", label, len, s);
            first = 0;
        } else {
            prints("      %.*s\n", len, s);
        }
        s += len;
    } while (*s);
}

// UI part
int
ui_display_regform_single(
	const RegformEntry *pre,
	int tid, char *reason)
{
    int c;
    const userec_t *xuser = &(pre->u);

    while (1)
    {
	move(1, 0);
	user_display(xuser, 1);
	move(14, 0);
	prints(ANSI_COLOR(1;32)
		"--------------- 這是第 %2d 份註冊單 -----------------------"
		ANSI_RESET "\n", tid);
	prints("%s: %s %s\n",	"帳號", pre->u.userid,
		(xuser->userlevel & PERM_NEED_APPROVAL) ?
		ANSI_COLOR(1;31) "  [T:強制人工審核]" ANSI_RESET:
		"");
	{
	    char nbuf[sizeof(pre->realname) + 16];
	    snprintf(nbuf, sizeof(nbuf), "%s%s",
		    pre->realname[0] ? pre->realname : pre->u.realname,
		    (xuser->uflag & UF_FOREIGN) ? " (外籍)" : "");
	    reg_print_wrapped("姓名", nbuf);
	}
	reg_print_wrapped("學職", pre->career[0] ? pre->career : pre->u.career);
	reg_print_wrapped("住址", pre->address[0] ? pre->address : pre->u.address);

	move(b_lines, 0);
	outs("是否核准此申請單(Y/N/Q/Del/Skip)？[S] ");

	// round to ASCII
	while ((c = vkey()) > 0xFF);
	c = tolower(c);

	if (c == 'y' || c == 'q' || c == 'd' || c == 's')
	    return c;
	if (c == 'n')
	{
	    int n = 0;
	    move(3, 0);
	    outs("\n" ANSI_COLOR(1;31)
		    "請輸入退回申請單的原因，按 <Enter> 取消:\n" ANSI_RESET);
	    for (n = 0; n < REJECT_REASONS; n++)
		prints("%d) %s\n", n, reasonstr[n]);
	    outs("\n\n\n"); // preserved for prompt

	    getdata(3+2+REJECT_REASONS+1, 0,"退回原因: ",
		    reason, REASON_SIZE, DOECHO);
	    if (reason[0] == 0)
		continue;
	    // interprete reason
	    return 'n';
	}
	else if (REASON_IN_ABBREV(c))
	{
	    // quick set
	    sprintf(reason, "%c", c);
	    return 'n';
	}
	return 's';
    }
    // shall never reach here
    return 's';
}

void
regform2_validate_single(const char *xuid)
{
    int lfd = 0;
    int tid = 0;
    char uid[IDLEN+1];
    char rsn[REASON_SIZE];
    FILE *fpregq = regq_init_pull();
    RegformEntry re;

    if (xuid && !*xuid)
	xuid = NULL;

    if (!fpregq)
	return;

    while (regq_pull(fpregq, uid))
    {
	int abort = 0;

	// if target assigned, loop until given target.
	if (xuid && strcasecmp(uid, xuid) != 0)
	    continue;

	// try to load regform.
	if (!regfrm_load(uid, &re))
	{
	    regq_delete(uid);
	    continue;
	}

	// try to lock
	lfd = regfrm_trylock(uid);
	if (lfd <= 0)
	    continue;

	tid ++;

	// display regform and process
	switch(ui_display_regform_single(&re, tid, rsn))
	{
	    case 'y': // accept
		regfrm_accept(&re, xuid ? 1 : 0);
		break;

	    case 'd': // delete
		regfrm_delete(uid);
		break;

	    case 'q': // quit
		abort = 1;
		break;

	    case 'n': // reject
		regfrm_reject(&re, rsn, xuid ? 1 : 0);
		break;

	    case 's': // skip
		// do nothing.
		break;

	    default: // shall never reach here
		assert(0);
		break;
	}

	// final processing
	regfrm_unlock(lfd);

	if (abort)
	    break;
    }
    regq_end_pull(fpregq);
    LOG_IF(LOG_CONF_VALIDATE_REG,
           log_filef("log/validate_reg.log",
                     "%s SINGLE finished: %d forms\n",
                     cuser.userid, tid));
    // finishing
    clear(); move(5, 0);
    if (xuid && tid == 0)
	prints("未發現 %s 的註冊單。", xuid);
    else
	prints("您檢視了 %d 份註冊單。", tid);
    pressanykey();
}

// According to the (soft) max terminal size definition.
#define MAX_FORMS_IN_PAGE (100)

typedef struct {
    RegformEntry *forms;
    char *ans;
    char (*rejects)[REASON_SIZE];
    int cforms;
    int *ci;
    int yMsg;
    int *action_ch;
} regform_ctx_t;

static int
reg_cmd_up(cmd_ctx_t *ctx)
{
    regform_ctx_t *cx = (regform_ctx_t *)ctx->priv;
    if (*cx->ci > 0)
        (*cx->ci)--;
    return 0;
}

static int
reg_cmd_down(cmd_ctx_t *ctx)
{
    regform_ctx_t *cx = (regform_ctx_t *)ctx->priv;
    if (*cx->ci + 1 < cx->cforms)
        (*cx->ci)++;
    return 0;
}

static int
reg_cmd_home(cmd_ctx_t *ctx)
{
    regform_ctx_t *cx = (regform_ctx_t *)ctx->priv;
    *cx->ci = 0;
    return 0;
}

static int
reg_cmd_num(cmd_ctx_t *ctx)
{
    regform_ctx_t *cx = (regform_ctx_t *)ctx->priv;
    int target = (ctx->key == '0') ? 9 : (ctx->key - '1');
    if (target >= cx->cforms)
        target = cx->cforms - 1;
    *cx->ci = target;
    return 0;
}

static int
reg_cmd_quit(cmd_ctx_t *ctx)
{
    regform_ctx_t *cx = (regform_ctx_t *)ctx->priv;
    if (vans("確定要離開了嗎？ (本頁變更將不會儲存) [y/N]: ") == 'y') {
        *cx->action_ch = 'q';
        ctx->quit = true;
    } else {
        prompt_regform_ui();
    }
    return 0;
}

static int
reg_cmd_next_page(cmd_ctx_t *ctx)
{
    regform_ctx_t *cx = (regform_ctx_t *)ctx->priv;
    char rsn[REASON_SIZE] = "";
    int blanks = 0;
    int i;

    for (i = 0; i < cx->cforms; i++)
        if (cx->ans[i] == 0)
            blanks++;

    if (blanks > 0) {
        int fill = vans(TEMPFORMAT(STRLEN, "尚未指定的 %d 個項目要: (S跳過/y核准/n退回/e繼續編輯): ", blanks));
        if (fill == 'e') {
            prompt_regform_ui();
            return 0;
        }
        if (fill == 'y') {
            // keep fill = 'y'
        } else if (fill == 'n') {
            resolve_reason(rsn, cx->yMsg, 1);
            if (*rsn == 0)
                fill = 's';
        } else {
            fill = 's';
        }

        for (i = 0; i < cx->cforms; i++) {
            if (cx->ans[i] != 0)
                continue;
            cx->ans[i] = fill;
            if (fill == 'n')
                strlcpy(cx->rejects[i], rsn, REASON_SIZE);
        }
    }

    *cx->action_ch = ' ';
    ctx->quit = true;
    return 0;
}

static int
reg_cmd_mark(cmd_ctx_t *ctx)
{
    regform_ctx_t *cx = (regform_ctx_t *)ctx->priv;
    int ci = *cx->ci;
    char mark = (ctx->key == KEY_DEL || ctx->key == Ctrl('D')) ? 'd' : ctx->key;

#ifdef REGFORM_DISABLE_ONLINE_USER
    if (mark == 'y' && cx->forms[ci].online) {
        vmsg("暫不開放審核在線上使用者。");
        return 0;
    }
#endif
    grayout(ci * 2, ci * 2 + 1, GRAYOUT_DARK);
    move(ci * 2, 4);
    outc(mark);
    cx->ans[ci] = mark;
    if (*cx->ci + 1 < cx->cforms)
        (*cx->ci)++;
    return 0;
}

static int
reg_cmd_undo(cmd_ctx_t *ctx)
{
    regform_ctx_t *cx = (regform_ctx_t *)ctx->priv;
    int ci = *cx->ci;
#ifdef REGFORM_DISABLE_ONLINE_USER
    if (cx->forms[ci].online) {
        vmsg("暫不開放審核在線上使用者。");
        return 0;
    }
#endif
    grayout(ci * 2, ci * 2 + 1, GRAYOUT_NORM);
    move(ci * 2, 4);
    outc('.');
    cx->ans[ci] = 0;
    if (*cx->ci + 1 < cx->cforms)
        (*cx->ci)++;
    return 0;
}

static int
reg_cmd_reject(cmd_ctx_t *ctx)
{
    regform_ctx_t *cx = (regform_ctx_t *)ctx->priv;
    int ci = *cx->ci;
#ifdef REGFORM_DISABLE_ONLINE_USER
    if (cx->forms[ci].online) {
        vmsg("暫不開放審核在線上使用者。");
        return 0;
    }
#endif
    resolve_reason(cx->rejects[ci], cx->yMsg, 0);
    move(cx->yMsg, 0);
    clrtobot();
    prompt_regform_ui();

    if (!cx->rejects[ci][0])
        return 0;

    move(cx->yMsg, 0);
    prints("退回 %s 註冊單原因:\n %s\n",
           cx->forms[ci].u.userid, cx->rejects[ci]);

    grayout(ci * 2, ci * 2 + 1, GRAYOUT_DARK);
    move(ci * 2, 4);
    outc('n');
    cx->ans[ci] = 'n';
    if (*cx->ci + 1 < cx->cforms)
        (*cx->ci)++;
    return 0;
}

static const cmd_t regform_cmds[] = {
    { 'q', "結束", "離開審核(不儲存本頁變更)", reg_cmd_quit, 0, CMD_PRIO_QUIT },
    { KEY_END, NULL, NULL, reg_cmd_quit, 0, CMD_PRIO_NONE },
    { 'y', "核准", "通過此份註冊單", reg_cmd_mark, 0, CMD_PRIO_MAX, true },
    { 'n', "退回", "退回此份註冊單並選擇原因", reg_cmd_reject, 0, CMD_PRIO_MAX, true },
    { 'd', "丟掉", "刪除此份註冊單(不退回)", reg_cmd_mark, 0, CMD_PRIO_HIGH, true },
    { Ctrl('D'), NULL, NULL, reg_cmd_mark, 0, CMD_PRIO_NONE, true },
    { KEY_DEL, NULL, NULL, reg_cmd_mark, 0, CMD_PRIO_NONE, true },
    { 's', "跳過", "暫時跳過此份註冊單", reg_cmd_mark, 0, CMD_PRIO_HIGH, true },
    { 'u', "復原", "取消對此份註冊單的決定", reg_cmd_undo, 0, CMD_PRIO_HIGH, true },
    { ' ', "儲存下頁", "儲存本頁決定並前往下一頁", reg_cmd_next_page, 0, CMD_PRIO_TOP },
    { KEY_PGDN, NULL, NULL, reg_cmd_next_page, 0, CMD_PRIO_NONE },
    { KEY_UP, "上移", "移動至上一份註冊單", reg_cmd_up, 0, CMD_PRIO_NAV, true },
    { 'k', NULL, NULL, reg_cmd_up, 0, CMD_PRIO_NONE, true },
    { KEY_DOWN, "下移", "移動至下一份註冊單", reg_cmd_down, 0, CMD_PRIO_NAV, true },
    { 'j', NULL, NULL, reg_cmd_down, 0, CMD_PRIO_NONE, true },
    { KEY_HOME, NULL, "移動至第一份註冊單", reg_cmd_home, 0, CMD_PRIO_NONE, true },
    { '1', NULL, "跳至指定編號(1-9,0=10)", reg_cmd_num, 0, CMD_PRIO_NONE, true },
    { '2', NULL, NULL, reg_cmd_num, 0, CMD_PRIO_NONE, true },
    { '3', NULL, NULL, reg_cmd_num, 0, CMD_PRIO_NONE, true },
    { '4', NULL, NULL, reg_cmd_num, 0, CMD_PRIO_NONE, true },
    { '5', NULL, NULL, reg_cmd_num, 0, CMD_PRIO_NONE, true },
    { '6', NULL, NULL, reg_cmd_num, 0, CMD_PRIO_NONE, true },
    { '7', NULL, NULL, reg_cmd_num, 0, CMD_PRIO_NONE, true },
    { '8', NULL, NULL, reg_cmd_num, 0, CMD_PRIO_NONE, true },
    { '9', NULL, NULL, reg_cmd_num, 0, CMD_PRIO_NONE, true },
    { '0', NULL, NULL, reg_cmd_num, 0, CMD_PRIO_NONE, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

static void
prompt_regform_ui(void)
{
    const cmd_layer_t layers[] = {
        { regform_cmds, NULL },
        { bbs_global_cmds, NULL },
        { NULL, NULL }
    };
    vs_cmd_bar(VS_FOOTER, "註冊審核", layers);
}

static const char *
regpage_trim(const char *src, char *buf, size_t bufsz, size_t max_cols)
{
    size_t i = 0, cols = 0;
    if (!src) return "";
    if (strlen(src) <= max_cols) return src;
    size_t limit = max_cols > 2 ? max_cols - 2 : max_cols;
    while (src[i] && cols < limit && i + 2 < bufsz) {
        if ((unsigned char)src[i] >= 0x80 && src[i + 1]) {
            if (cols + 2 > limit) break;
            buf[i] = src[i];
            buf[i + 1] = src[i + 1];
            i += 2;
            cols += 2;
        } else {
            buf[i] = src[i];
            i++;
            cols++;
        }
    }
    if (src[i] && i + 2 < bufsz) {
        buf[i++] = '.';
        buf[i++] = '.';
    }
    buf[i] = '\0';
    return buf;
}

static void
regform_draw_page(const RegformEntry forms[], const char ans[],
                  const char rejects[][REASON_SIZE], int cforms,
                  int tid, int dryrun, int ci, int yMsg)
{
    clear();
    for (int i = 0; i < cforms; i++) {
        move(i * 2, 0);
        prints("  %2d%s %s%-12s " ANSI_RESET,
               i + 1,
               ((forms[i].u.userlevel & PERM_ACCEPTED) ?
                ANSI_COLOR(1;33) "Y" :
#ifdef REGFORM_DISABLE_ONLINE_USER
                forms[i].online ? "s" :
#endif
                "."),
               forms[i].online ? ANSI_COLOR(1;35) : ANSI_COLOR(1),
               forms[i].u.userid);

        prints(ANSI_COLOR(1;31) "%19s "
               ANSI_COLOR(1;32) "%-40s" ANSI_RESET "\n",
               regpage_trim(forms[i].realname[0] ? forms[i].realname : forms[i].u.realname, (char[32]){0}, 32, 19), regpage_trim(forms[i].career[0] ? forms[i].career : forms[i].u.career, (char[64]){0}, 64, 39));

        move(i * 2 + 1, 0);
        prints("    %s ", (forms[i].u.userlevel & PERM_NEED_APPROVAL) ?
                          ANSI_COLOR(1;31) "T" ANSI_RESET : " ");
        prints("%-50s" ANSI_COLOR(0;33) "%s" ANSI_RESET "\n",
               regpage_trim(forms[i].address[0] ? forms[i].address : forms[i].u.address, (char[64]){0}, 64, 49), forms[i].u.lasthost);

        if (ans[i] != 0 &&
            !(forms[i].u.userlevel & PERM_ACCEPTED)
#ifdef REGFORM_DISABLE_ONLINE_USER
            && !(forms[i].online && ans[i] == 's')
#endif
            ) {
            grayout(i * 2, i * 2 + 1, GRAYOUT_DARK);
            move(i * 2, 4);
            outc(ans[i]);
        }
    }
    move(cforms * 2, 0);
    vbarlr(ANSI_REVERSE, TEMPFORMAT(STRLEN, "%s 已顯示 %d 份註冊單 ",
          dryrun ? "(測試模式)" : "", tid));
    if (ci >= 0 && ci < cforms && ans[ci] == 'n' && rejects[ci][0]) {
        move(yMsg, 0);
        prints("退回 %s 註冊單原因:\n %s\n",
               forms[ci].u.userid, rejects[ci]);
    }
    prompt_regform_ui();
}

int
regform2_validate_page(int dryrun)
{
    RegformEntry forms [MAX_FORMS_IN_PAGE];
    char ans	[MAX_FORMS_IN_PAGE];
    int  lfds	[MAX_FORMS_IN_PAGE];
    char rejects[MAX_FORMS_IN_PAGE][REASON_SIZE];	// reject reason length
    int cforms = 0,	// current loaded forms
	ci = 0, // cursor index
	ch = 0,	// input key
	i;
    int tid = 0;
    char uid[IDLEN+1];
    FILE *fpregq = regq_init_pull();
    int yMsg = 0;
    int forms_in_page = (t_lines - 3) / 2;

    if (!fpregq)
	return 0;

    if (forms_in_page >= MAX_FORMS_IN_PAGE)
        forms_in_page = MAX_FORMS_IN_PAGE -1;

    yMsg = forms_in_page * 2 + 1;
    while (ch != 'q')
    {
	// initialize and prepare
	memset(ans,	0, sizeof(ans));
	memset(rejects, 0, sizeof(rejects));
	memset(forms,	0, sizeof(forms));
	memset(lfds,	0, sizeof(lfds));
	cforms = 0;
	clear();

	// load forms
	while (cforms < forms_in_page)
	{
	    if (!regq_pull(fpregq, uid))
		break;
	    i = cforms; // align index

	    // check if user exists.
	    if (!regfrm_load(uid, &forms[i]))
	    {
		regq_delete(uid);
		continue;
	    }

	    // try to lock
            lfds[i] = regfrm_trylock(uid);
            if (lfds[i] <= 0)
                continue;

	    // assign default answers
	    if (forms[i].u.userlevel & PERM_ACCEPTED)
		ans[i] = 'd';
#ifdef REGFORM_DISABLE_ONLINE_USER
	    else if (forms[i].online)
		ans[i] = 's';
#endif // REGFORM_DISABLE_ONLINE_USER

	    // display regform
	    move(i*2, 0);
	    prints("  %2d%s %s%-12s " ANSI_RESET,
		    i+1,
		    ( (forms[i].u.userlevel & PERM_ACCEPTED) ?
		      ANSI_COLOR(1;33) "Y" :
#ifdef REGFORM_DISABLE_ONLINE_USER
			  forms[i].online ? "s" :
#endif
			  "."),
		    forms[i].online ?  ANSI_COLOR(1;35) : ANSI_COLOR(1),
		    forms[i].u.userid);

	    prints( ANSI_COLOR(1;31) "%19s "
		    ANSI_COLOR(1;32) "%-40s" ANSI_RESET"\n",
		    regpage_trim(forms[i].realname[0] ? forms[i].realname : forms[i].u.realname, (char[32]){0}, 32, 19), regpage_trim(forms[i].career[0] ? forms[i].career : forms[i].u.career, (char[64]){0}, 64, 39));

	    move(i*2+1, 0);
	    prints("    %s ", (forms[i].u.userlevel & PERM_NEED_APPROVAL) ?
                              ANSI_COLOR(1;31) "T" ANSI_RESET : " ");
            prints("%-50s" ANSI_COLOR(0;33) "%s" ANSI_RESET "\n",
                   regpage_trim(forms[i].address[0] ? forms[i].address : forms[i].u.address, (char[64]){0}, 64, 49), forms[i].u.lasthost);

	    cforms++, tid ++;
	}

	// if no more forms then leave.
	if (cforms < 1)
	    break;

	// adjust cursor if required
	if (ci >= cforms)
	    ci = cforms-1;

	// display page info
	vbarlr(ANSI_REVERSE, TEMPFORMAT(STRLEN, "%s 已顯示 %d 份註冊單 ", // "(%2d%%)  ",
		    dryrun? "(測試模式)" : "",
		    tid));

	// handle user input
	prompt_regform_ui();
	ch = 0;
	while (ch != 'q' && ch != ' ') {
	    int key = cursor_key(ci * 2, 0);
	    int action_ch = 0;
	    regform_ctx_t cx = {
	        .forms = forms,
	        .ans = ans,
	        .rejects = rejects,
	        .cforms = cforms,
	        .ci = &ci,
	        .yMsg = yMsg,
	        .action_ch = &action_ch,
	    };
	    const cmd_layer_t layers[] = {
	        { regform_cmds, &cx },
	        { bbs_global_cmds, NULL },
	        { NULL, NULL }
	    };
	    cmd_ctx_t cctx = {
	        .key = key,
	        .curr = ci,
	        .total = cforms,
	        .priv = &cx,
	    };

	    cmd_dispatch_layers(layers, &cctx, " 註冊單審核 ");
	    if (action_ch != 0) {
	        ch = action_ch;
	        break;
	    }
	    if (cctx.redraw) {
	        regform_draw_page(forms, ans, rejects, cforms, tid, dryrun, ci, yMsg);
	    }
	}

	// if exit, we still need to skip all read forms
	if (ch == 'q')
	{
	    for (i = 0; i < cforms; i++)
		ans[i] = 's';
	}

	// page complete (save).
	assert(ch == ' ' || ch == 'q');

	// save/commit if required.
	if (dryrun)
	{
	    // prmopt for debug
	    clear();
	    vs_hdr("測試模式");
	    outs("您正在執行測試模式，所以剛審的註冊單並不會生效。\n"
		    "下面列出的是剛才您審完的結果:\n\n");

	    for (i = 0; i < cforms; i++)
	    {
		char justify[REGLEN+1];
		if (ans[i] == 'y')
		    SNPRINTF(justify, // build justify string
			    "%s %s", cuser.userid, Cdate4(&now));

		prints("%2d. %-12s - %c %s\n", i+1, forms[i].u.userid, ans[i],
			ans[i] == 'n' ? rejects[i] :
			ans[i] == 'y' ? justify : "");
	    }
	    if (ch != 'q')
		pressanykey();
	}
	else
	{
	    // real functionality
	    for (i = 0; i < cforms; i++)
	    {
		switch(ans[i])
		{
		    case 'y': // accept
			regfrm_accept(&forms[i], 0);
			break;

		    case 'd': // delete
			regfrm_delete(forms[i].u.userid);
			break;

		    case 'n': // reject
			regfrm_reject(&forms[i], rejects[i], 0);
			break;

		    case 's': // skip
			// do nothing.
			break;

		    default:
			assert(0);
			break;
		}
	    }
	} // !dryrun

	// unlock all forms
	for (i = 0; i < cforms; i++)
	    regfrm_unlock(lfds[i]);

    } // while (ch != 'q')

    regq_end_pull(fpregq);
    LOG_IF(LOG_CONF_VALIDATE_REG,
           log_filef("log/validate_reg.log",
                     "%s PAGE finished: %d forms\n",
                     cuser.userid, tid));
    // finishing
    clear(); move(5, 0);
    prints("您檢視了 %d 份註冊單。", tid);
    pressanykey();
    return 0;
}

/////////////////////////////////////////////////////////////////////////////
// Regform UI
// 處理 Register Form
/////////////////////////////////////////////////////////////////////////////

int
m_register(void)
{
    FILE           *fn;
    int             x, y, wid, len;
    char            ans[4];
    char            genbuf[200];

    fn = regq_init_pull();
    if (!fn) {
	vmsg("目前沒有待審核的註冊認證申請單");
	return REDRAW_FOOTER;
    }

    vs_hdr("審核註冊認證申請單");
    y = 2;
    x = wid = 0;

    while (fgets(genbuf, STRLEN, fn) && x < 65) {
	move(y++, x);
	outs(genbuf);
	len = strlen(genbuf);
	if (len > wid)
	    wid = len;
	if (y >= t_lines - 3) {
	    y = 2;
	    x += wid + 2;
	}
    }

    fclose(fn);

    getdata(b_lines - 1, 0,
	    "開始審核嗎 (Y:單筆模式/N:不審/E:整頁模式/U:指定ID)？[N] ",
	    ans, sizeof(ans), LCECHO);

    if (ans[0] == 'y')
	regform2_validate_single(NULL);
    else if (ans[0] == 'e')
	regform2_validate_page(0);
    else if (ans[0] == 'u') {
	vs_hdr("指定審核");
	usercomplete(MSG_UID, genbuf);
	if (genbuf[0])
	    regform2_validate_single(genbuf);
    }

    return 0;
}

// vim:sw=4
