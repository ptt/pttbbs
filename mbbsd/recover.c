// /recover at the login prompt: a new password by a code mailed to an
// email the account verified, or its ID mailed to its contact email.
// register.svc checks the email and the code; the screens are here.

#include "bbs.h"

#define RECOVER_MAX_ERR (3)

static void
user_error_exit(void)
{
    vmsg("錯誤次數過多，請重新操作。");
    exit(0);
}

static void
service_error_exit(void)
{
    if (!strcmp(register_svc_last_error(), "bbs_rate_limited"))
	vmsg("寄送次數過多，請稍後再試。");
    else
	vmsg("系統錯誤，請稍候再試。");
    exit(0);
}

// Asks for an email at line y.
static void
input_email(int y, const char *prompt, char *email, size_t size)
{
    int err = 0;

    while (1) {
	getdata_buf(y, 0, prompt, email, size, DOECHO);
	strip_blank(email, email);
	str_lower(email, email);
	if (*email && strchr(email, '@'))
	    break;
	if (++err >= RECOVER_MAX_ERR)
	    user_error_exit();
	mvouts(y + 1, 0, "請重新輸入。");
	email[0] = '\0';
    }
    move(y + 1, 0);
    clrtoeol();
}

// Sets the password of account person (still named userid).
static bool
set_password(uint32_t person, const char *userid, const char *pass)
{
    userec_t u = {};
    int unum = getuser(userid, &u);
    bof_bbs_set_password_t pw = {};

    if (unum <= 0 || (uint32_t)unum != person)
	return false;
    setuser_passwd(&u, pass);
    // person.svc keeps it (and ends the web logins of the account).
    pw.person.bbs_local_user = bof_bbs_local_person(unum, u.firstlogin);
    pw.bbs_fhash = u.pw_fhash;
    pw.bbs_bhash = u.pw_bhash;
    return bof_bbs_set_password(NULL, &pw) == BOF_OK;
}

static void
recover_password(void)
{
    char userid[IDLEN + 1] = "", email[EMAILSZ] = "", code[16] = "";
    char ticket[REGISTER_TICKET_SIZE], pass[PW_PLAIN_SIZE] = "";
    uint32_t person = 0;
    userec_t u = {};
    int y = 4, err = 0;

    while (1) {
	getdata_buf(y, 0, "欲取回帳號ID：", userid, sizeof(userid), DOECHO);
	if (is_validuserid(userid) && getuser(userid, &u) > 0)
	    break;
	if (++err >= RECOVER_MAX_ERR)
	    user_error_exit();
	mvouts(y + 1, 0, "無此 ID，請重新輸入。");
	userid[0] = '\0';
    }
    strlcpy(userid, u.userid, sizeof(userid));
    move(y + 1, 0);
    clrtoeol();
    input_email(++y, "驗證過的信箱：", email, sizeof(email));

    y += 2;
    mvouts(y, 0, "系統處理中...");
    doupdate();
    if (register_svc_recover_send(userid, email, fromhost, ticket,
				  sizeof(ticket)) < 0)
	service_error_exit();
    move(y, 0);
    clrtoeol();
    mvouts(y++, 0, "若您輸入的資料正確，系統已將驗證碼寄送至您的信箱。");

    err = 0;
    while (1) {
	getdata_buf(y, 0, "請收信後輸入驗證碼：", code, sizeof(code), DOECHO);
	if (register_svc_email_check(ticket, code, &person) == 0 && person)
	    break;
	if (strcmp(register_svc_last_error(), "bbs_wrong_code") != 0 ||
	    ++err >= RECOVER_MAX_ERR)
	    user_error_exit();
	mvouts(y + 1, 0, "驗證碼錯誤！驗證碼共有 13 字元。");
	code[0] = '\0';
    }
    move(y + 1, 0);
    clrtoeol();

    y += 2;
    for (err = 0; ; err++) {
	if (err >= RECOVER_MAX_ERR * 2)
	    user_error_exit();
	move(y, 0);
	clrtobot();
	if (get_new_passwd(y, userid, pass, sizeof(pass)))
	    break;
    }
    bool ok = *pass && set_password(person, userid, pass);
    explicit_bzero(pass, sizeof(pass));
    if (!ok) {
	vmsg("密碼重設失敗，請稍候再試。");
	return;
    }

    AUTO_STR(title, "重設密碼: %s (以信箱驗證身分)", userid);
    AUTO_STR(msg, "userid: %s\nperson: %u\nemail: %s\nip: %s\n", userid,
	     person, email, fromhost);
    post_msg(BN_SECURITY, title, msg, OWNER_SECURITY);
    notify_password_change(userid, email);
    if (is_valid_email(u.email) && strcasecmp(u.email, email) != 0)
	notify_password_change(userid, u.email);
    log_user_security(userid, "%s (ResetPasswd) Email: %s\n", fromhost, email);
    vmsg("密碼重設完成，請以新密碼登入。");
}

static void
recover_userid(void)
{
    char email[EMAILSZ] = "";

    input_email(4, "聯絡信箱：", email, sizeof(email));
    mvouts(6, 0, "系統處理中...");
    doupdate();
    if (register_svc_forgot_id(email, fromhost) < 0)
	service_error_exit();
    move(6, 0);
    clrtoeol();
    mvouts(6, 0, "若有帳號以此信箱為聯絡信箱，系統已將 ID 寄到這個信箱。");
    pressanykey();
}

void
recover_account(void)
{
#ifdef USE_REMOTE_CAPTCHA
    const char *errmsg = remote_captcha();
    if (errmsg) {
	vmsg(errmsg);
	exit(1);
    }
#endif
    vs_hdr("取回帳號");
    mvouts(2, 0, "(1) 忘記密碼  (2) 忘記帳號 ID");
    switch (vans("請選擇 [1/2/Q]: ")) {
    case '1':
	recover_password();
	break;
    case '2':
	recover_userid();
	break;
    }
    exit(0);
}
