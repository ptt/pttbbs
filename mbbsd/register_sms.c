// Registering by a mobile phone (SMS): the screens; register.svc keeps
// the tries, gives the code to the SMS service and records the phone.

#include "bbs.h"

#ifdef USE_SMS_VERIFICATION

#define FN_SMS_AGREEMENT "etc/reg.sms.notes"
#define SMS_PHONE_LEN    (10)   // 09 and 8 digits
#define SMS_TRIES        (10)

static void
sms_error(void)
{
    vmsg("系統錯誤，請至 " BN_BUGREPORT " 看板回報");
}

// Asks for a phone until register.svc takes it; false to stop.
static bool
input_phone(char *session, size_t size)
{
    char phone[SMS_PHONE_LEN + 1];

    while (1) {
	phone[0] = '\0';
	move(4, 0);
	outs("目前僅接受台灣當地之手機號碼，以 09 開頭共十碼。");
	getdata(3, 0, "請輸入手機號碼: ", phone, sizeof(phone), LCECHO);
	if (!phone[0])
	    return false;
	if (register_svc_sms_send((uint32_t)usernum, fromhost, phone, session,
				  size) == 0)
	    return true;
	const char *err = register_svc_last_error();
	if (!strcmp(err, "bbs_bad_phone")) {
	    vmsg("手機號碼不正確。");
	} else if (!strcmp(err, "bbs_phone_used")) {
	    vmsg("此號碼已被使用過了！");
	} else if (!strcmp(err, "bbs_sms_pending")) {
	    vmsgf("每 %d 天可以嘗試認證一次。", SMS_COOLDOWN_DAYS);
	    return false;
	} else {
	    sms_error();
	    return false;
	}
    }
}

// Asks for the code; true once register.svc recorded the phone.
static bool
input_code(void)
{
    char code[16];

    for (int tries = SMS_TRIES; tries > 0; ) {
	move(10, 0);
	clrtobot();
	outs(ANSI_COLOR(1;33) "注意: " ANSI_RESET "驗證碼應為 ptt 開頭, 其後應有 8 位數字。\n");
	outs("      並確認驗證碼開頭無複製到多餘空白字元。\n");
	outs("      輸入 " ANSI_COLOR(1) "x" ANSI_RESET " 取消操作。\n");
	code[0] = '\0';
	getdata(9, 0, "請輸入驗證碼: ", code, sizeof(code), LCECHO);
	if (!strcmp(code, "x")) {
	    vmsg("操作取消");
	    return false;
	}
	// A wrong code costs a few seconds in register.svc.
	move(9, 0);
	clrtobot();
	outs("請稍候...");
	doupdate();
	if (register_svc_sms_check((uint32_t)usernum, code) == 0)
	    return true;
	const char *err = register_svc_last_error();
	if (!strcmp(err, "bbs_wrong_code") && --tries > 0) {
	    vmsgf("驗證碼錯誤! 還有 %d 次機會.", tries);
	} else if (!strcmp(err, "bbs_wrong_code") ||
		   !strcmp(err, "bbs_too_many_tries")) {
	    vmsg("驗證碼錯誤次數過多, 操作取消.");
	    return false;
	} else if (!strcmp(err, "bbs_code_expired")) {
	    vmsgf("您的驗證碼已經過期, 每 %d 天僅能嘗試一次", SMS_COOLDOWN_DAYS);
	    return false;
	} else if (!strcmp(err, "bbs_phone_used")) {
	    vmsg("一個號碼只能認證一個帳號喔！");
	    return false;
	} else {
	    vmsg("系統暫時無法使用，請稍候再試。");
	    return false;
	}
    }
    return false;
}

void
u_sms_verification(void)
{
    char status[96], session[80] = "";
    bool resume = false;

    if (!verifydb_check_vmethod_unused((uint32_t)usernum, VMETHOD_SMS))
	return;
    if (cuser.userlevel & PERM_NEED_APPROVAL) {
	vmsg("此帳號需經人工審核，請改填註冊認證申請單。");
	return;
    }
    if (register_svc_sms_status((uint32_t)usernum, status, sizeof(status)) < 0) {
	vmsg("系統暫時無法使用，請稍候再試。");
	return;
    }
    if (!strncmp(status, "expired ", 8)) {
	vmsgf("您稍早的驗證碼已經過期, 每 %d 天僅能嘗試一次", SMS_COOLDOWN_DAYS);
	return;
    }
    if (!strncmp(status, "pending ", 8)) {
	if (vans("您稍早已嘗試過認證, 您是否已有驗證碼? [y/N] ") != 'y') {
	    vmsgf("每 %d 天可以嘗試認證一次。", SMS_COOLDOWN_DAYS);
	    return;
	}
	strlcpy(session, status + 8, sizeof(session));
	resume = true;
    }
    if (site_is_near_maintenance()) {
	vmsg("目前接近例行系統維護, 暫時無法開始新的認證");
	return;
    }
    if (!resume) {
	if (more(FN_SMS_AGREEMENT, YEA) < 0) {
	    sms_error();  // an agreement is a must for SMS
	    return;
	}
	if (vans("請問您接受使用條款嗎? (y/N) ") != 'y') {
	    vmsg("操作取消");
	    return;
	}
    }

    vs_hdr("手機認證");
    if (!resume) {
	if (!input_phone(session, sizeof(session)))
	    return;
#ifdef SMS_URL
	move(6, 0);
	prints("請至以下連結進行認證操作:\n%s?id=%s\n", SMS_URL, session);
#endif
    }
    if (!input_code())
	return;

    if (cuser.userlevel & PERM_ACCEPTED) {
	vmsg("手機認證完成！");
    } else {
	char justify[sizeof(cuser.justify)];
	snprintf(justify, sizeof(justify), "<SMS>: %s", Cdate4(&now));
	pwcuRegCompleteJustify(justify);
	register_mail_complete_and_exit();
    }
}

#endif // USE_SMS_VERIFICATION
