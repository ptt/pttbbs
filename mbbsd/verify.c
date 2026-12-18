/*
 * verify.c - how accounts verified themselves (an email, a phone by SMS),
 * as person.svc keeps them: the sysop views of an account and the search
 * by email. (Before, regmaild kept them as verifydb.)
 */
#include "bbs.h"
#include "psb.h"

#define MAX_VERIFY 16

// Writes how method/key is shown into buf (a phone partly hidden).
static void
format_verify(char *buf, size_t sz, int32_t method, const char *key,
	      bool color)
{
    char k[PERSON_VERIFY_KEY_MAX + 1];
    const char *on = color ? ANSI_COLOR(1) : "", *off = color ? ANSI_RESET : "";

    STRLCPY(k, key ? key : "?");
    switch (method) {
    case VMETHOD_EMAIL:
	snprintf(buf, sz, "(電子信箱) %s%s%s", on, k, off);
	return;
    case VMETHOD_SMS:
	for (size_t i = 6; i + 2 < strlen(k); i++)
	    k[i] = 'x';
	snprintf(buf, sz, "(手機認證) %s%s%s (部分隱藏)", on, k, off);
	return;
    }
    snprintf(buf, sz, "(未知的認證方式)");
}

static void
verify_display(const userec_t *u, const person_verification_t *v, int n)
{
    char buf[256];
    int i = 2;

    vs_hdr("認證資料");
    move(2, 0);
    clrtobot();
    mvprints(i++, 0, "使用者代號: %s", u->userid);
    i++;
    if (n == 0)
	mvprints(i++, 0, "查無認證資料");
    for (int j = 0; j < n; j++) {
	format_verify(buf, sizeof(buf), v[j].method, v[j].key, true);
	mvprints(i++, 0, "[%d] %s", j + 1, buf);
	if (v[j].time)
	    mvprints(i++, 4 + 11, "%s", Cdate(v[j].time));
    }
}

static void
verify_email_edit(uint32_t person, const person_verification_t *e)
{
    int y = b_lines - 6;
    char email[EMAILSZ] = {}, ans[2] = {};

    move(y, 0);
    clrtobot();
    for (;;) {
	const char *errmsg, *at;

	getdata_buf(y, 2, "  (新信箱) ", email, sizeof(email), DOECHO);
	strip_blank(email, email);
	str_lower(email, email);
	if (!*email)
	    return;
	if (!(at = strchr(email, '@')) || at != strrchr(email, '@')) {
	    move(y + 1, 2 + 11);
	    outs(ANSI_COLOR(1;31) "錯誤: 信箱的格式不正確" ANSI_RESET);
	    email[0] = '\0';
	    continue;
	}
	if (!check_email_allow_reject_lists(email, &errmsg, NULL, NULL)) {
	    move(y + 1, 2 + 11);
	    outs(ANSI_COLOR(1;31) "系統目前不允許以此信箱註冊, 錯誤訊息為:"
		 ANSI_RESET);
	    move(y + 2, 2 + 11);
	    prints(ANSI_COLOR(1) "%s" ANSI_RESET, errmsg ? errmsg : "");
	    ans[0] = '\0';
	    getdata_buf(y + 4, 2 + 11, "仍要使用此信箱? [y/N]", ans,
			sizeof(ans), DOECHO);
	    move(y + 1, 0);
	    clrtobot();
	    if (tolower(ans[0]) != 'y')
		continue;
	}
	break;
    }
    y++;
    mvprints(y++, 2, "  (系統值) %s", email);
    clrtoeol();

    char setts[2] = {'y'};
    getdata_buf(y++, 2 + 11, "將認證時間設為現在? [Y/n]", setts,
		sizeof(setts), DOECHO);
    move(y++, 2 + 11);
    outs(ANSI_COLOR(1;33) "注意: 修改認證資料 不會 更動使用者的認證狀態."
	 ANSI_RESET);
    move(y++, 2 + 11);
    outs(ANSI_COLOR(1;33) "      如需修改認證狀態, 請使用權限變更選項."
	 ANSI_RESET);
    ans[0] = '\0';
    getdata_buf(y++, 2 + 11, "確認寫入? [y/N]", ans, sizeof(ans), DOECHO);
    if (tolower(ans[0]) != 'y')
	return;
    if (person_svc_verify_set(person, VMETHOD_EMAIL, email,
			      tolower(setts[0]) != 'n' || !e ? 0 : e->time) < 0)
	vmsg("寫入失敗，請稍候再試。");
}

static void
verify_delete(uint32_t person, const person_verification_t *e)
{
    if (vans("確認刪除此筆記錄? [y/N]") != 'y')
	return;
    if (person_svc_verify_set(person, e->method, "", 0) < 0)
	vmsg("認證系統無法使用，請稍候再試。");
}

static void
verify_edit_popup(uint32_t person, const person_verification_t *e)
{
    char buf[256];
    int y = b_lines - 10;

    grayout(0, y, GRAYOUT_DARK);
    move(y++, 0);
    vbar(ANSI_REVERSE " 認證資料設定");
    y++;
    format_verify(buf, sizeof(buf), e->method, e->key, true);
    mvprints(y++, 2, "%s", buf);
    if (e->time)
	mvprints(y++, 2 + 11, "%s", Cdate(e->time));

    switch (e->method) {
    case VMETHOD_EMAIL:
	switch (vans("(E)修改 (D)刪除 (Q)結束 : [Q]")) {
	case 'e':
	    verify_email_edit(person, e);
	    break;
	case 'd':
	    verify_delete(person, e);
	    break;
	}
	break;
    case VMETHOD_SMS:
	if (vans("(D)刪除 (Q)結束 : [Q]") == 'd')
	    verify_delete(person, e);
	break;
    default:
	vans("(Q)結束 : [Q]");
    }
}

static void
verify_add_popup(uint32_t person, const person_verification_t *v, int n)
{
    char method[2] = {};
    int y = b_lines - 10;

    grayout(0, y, GRAYOUT_DARK);
    move(y++, 0);
    vbar(ANSI_REVERSE " 新增認證資料");
    clrtobot();
    y++;
    mvprints(y++, 2, "(1)電子信箱");
    getdata_buf(y++, 2, "選擇認證方式: ", method, sizeof(method), DOECHO);
    if (method[0] != '1')
	return;
    for (int i = 0; i < n; i++) {
	if (v[i].method == VMETHOD_EMAIL) {
	    vmsg("已有此認證方式之資料，請使用修改功能。");
	    return;
	}
    }
    verify_email_edit(person, NULL);
}

void
verify_info(const userec_t *u, int adminmode)
{
    person_verification_t v[MAX_VERIFY];
    uint32_t person = u->person_id;

    for (;;) {
	char msg[64];
	int n = person_svc_verifications(person, v, MAX_VERIFY), c;

	if (n < 0) {
	    vmsg("認證系統無法使用，請稍候再試。");
	    return;
	}
	verify_display(u, v, n);
	if (!adminmode) {
	    pressanykey();
	    return;
	}
	msg[0] = '\0';
	if (n == 1)
	    STRLCPY(msg, "(1)修改 ");
	else if (n > 1)
	    snprintf(msg, sizeof(msg), "(1-%d)修改 ", n < 9 ? n : 9);
	STRLCAT(msg, "(A)新增 (Q)離開 : [Q]");
	c = vans(msg);
	if (c == 'a')
	    verify_add_popup(person, v, n);
	else if (c >= '1' && c <= '9' && c - '1' < n)
	    verify_edit_popup(person, &v[c - '1']);
	else
	    return;
    }
}

// The search by email: every account that ever verified it, even if it
// changed its email since or was deleted.
typedef struct {
    char title[256];
    int n, blocked;
    person_email_user_t u[64];
} verify_search_t;

static int
search_header(PSB_CTX *ctx)
{
    verify_search_t *s = ctx->cmd.priv;

    vs_draw_hdr2("搜尋認證資料庫", s->title);
    move(1, 0);
    vbar(ANSI_COLOR(30;47)
	 "   使用者代號   狀態                         首次驗證時間");
    outs(ANSI_RESET);
    return 0;
}

static int
search_footer(PSB_CTX *ctx)
{
    verify_search_t *s = ctx->cmd.priv;

    vs_footer(s->blocked ? "已禁用" : "瀏覽資料",
	      " (↑↓)移動 (Enter/r/→)使用者資料 \t(q/←)跳出");
    move(b_lines - 1, 0);
    return 0;
}

static int
search_renderer(int i, PSB_CTX *ctx)
{
    verify_search_t *s = ctx->cmd.priv;
    const person_email_user_t *u;

    if (i >= s->n) {
	outs("   查無資料");
	return 0;
    }
    u = &s->u[i];
    outs("   ");
    if (i == ctx->cmd.curr)
	outs(ANSI_COLOR(1;41;37));
    prints("%-12s%s %-28s %s", u->userid, ANSI_RESET,
	   u->deleted ? "(已刪除)" :
	   u->current ? "目前的聯絡信箱" : "(已改用其他信箱)",
	   u->time ? Cdate(u->time) : "(無時間紀錄)");
    return 0;
}

static int
search_on_key(PSB_CTX *ctx)
{
    verify_search_t *s = ctx->cmd.priv;

    if (ctx->cmd.curr >= s->n)
	return PSB_NA;
    switch (ctx->cmd.key) {
    case KEY_ENTER:
    case KEY_RIGHT:
    case 'r':
	if (s->u[ctx->cmd.curr].deleted ||
	    user_info_admin(s->u[ctx->cmd.curr].userid) < 0)
	    vmsg("找不到此使用者");
	ctx->cmd.redraw = true;
	return 0;
    }
    return PSB_NA;
}

int
verifydb_admin_search_display(void)
{
    char email[EMAILSZ] = {};
    verify_search_t *s;

    vs_hdr("搜尋認證資料庫");
    getdata_buf(2, 0, "認證信箱：", email, sizeof(email), DOECHO);
    strip_blank(email, email);
    str_lower(email, email);
    if (!*email)
	return 0;

    s = calloc(1, sizeof(*s));
    if (!s)
	return -1;
    s->n = person_svc_email_users(email, s->u, ARRAY_SIZE(s->u), &s->blocked);
    if (s->n < 0) {
	free(s);
	vmsg("認證系統無法使用，請稍候再試。");
	return -1;
    }
    format_verify(s->title, sizeof(s->title), VMETHOD_EMAIL, email, false);

    PSB_CTX ctx = {
	.cmd = { .curr = 0, .total = s->n ? s->n : 1, .priv = s },
	.header_lines = 2,
	.footer_lines = 2,
	.allow_pbs_version_message = 1,
	.header = search_header,
	.footer = search_footer,
	.renderer = search_renderer,
	.on_key = search_on_key,
    };
    psb_main(&ctx);
    free(s);
    return 0;
}
