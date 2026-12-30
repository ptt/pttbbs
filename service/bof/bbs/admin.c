/*
 * admin.c - what admins do to accounts and boards, and what is told of it in
 * BN_SECURITY and the logs, as mbbsd does. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"
#include "poll_svc.h"

// How long a session gets to save and leave.
#define KICK_WAIT_MS (3000)
// The police may remove only new accounts, as violate_law() of mbbsd.
#define POLICE_KILL_MAX_LOGINDAYS (60)

void
shim_log_admin(const char *what, const char *user, const char *mesg)
{
    file_appendf(FN_USIES, "%s %s %-12s %s\n", Cdate(time(NULL)), what, user,
                 mesg);
}

static void
post_security(const char *user, const char *from, const char *title,
              const char *body)
{
    char file[BOF_POST_FILE_MAX];
    shim_ctx_t x;

    if (shim_enter_any(&x, user, from, BN_SECURITY) == BOF_OK)
        shim_system_post(&x, site_str_security, 0, title, body, file,
                         sizeof(file));
}

// user as an admin of accounts, and the account of person.
static int
enter_accounts(const char *user, const char *from, const char *person,
               bof_person_t *p, bof_actor_t *actor, bof_bbs_account_t *u, int *id)
{
    int err;

    if (!*user)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if ((err = shim_get_person(user, p)) != BOF_OK)
        return err;
    if ((err = bof_person_can(p, BOF_CAN_ADMINISTER_PERSON, NULL, NULL)) !=
        BOF_OK)
        return err;
    *actor = (bof_actor_t){
        .person_id = p->id, .name = p->name, .from = from,
        .bbs_local_user = p->bbs_local_user, .bbs_person = p,
    };
    if ((*id = bof_site_find_account(person, u)) <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    return BOF_OK;
}

int
shim_set_perms(const char *user, const char *from, const char *person,
               uint32_t set, uint32_t clear, const char *reason,
               uint64_t *id, uint32_t *after)
{
    char why[BOF_TEXT_SIZE * 2], title[128], body[(NUMPERMS + 2) * BOF_TEXT_SIZE * 2] = "";
    bof_person_t p;
    bof_actor_t actor;
    bof_bbs_account_t u;
    size_t n = 0;
    int err, uid;

    if ((err = enter_accounts(user, from, person, &p, &actor, &u, &uid)) !=
        BOF_OK)
        return err;
    snprintf(why, sizeof(why), "%s: %s", p.name, reason);
    bof_bbs_set_perms_t req = {
        .person.bbs_local_user = bof_bbs_local_person(uid, (uint32_t)u.published_at),
        .set = set, .clear = clear, .reason = why,
    };
    if ((err = bof_site_set_perms(&actor, &req, after)) != BOF_OK)
        return err;
    *id = (uint64_t)uid;
    if (*after == u.bbs_perms)
        return BOF_OK;

    site_notify_person(u.name, SITE_NOTICE_ACCOUNT_CHANGED);
    shim_log_admin("SetUser", p.name, u.name);
    for (int i = 0; i < NUMPERMS && n < sizeof(body); i++) {
        if (!(((*after ^ u.bbs_perms) >> i) & 1))
            continue;
        n += snprintf(body + n, sizeof(body) - n,
                      "   站長" ANSI_COLOR(1;32) "%s" ANSI_COLOR(1;33)
                      "%s%s%s" ANSI_RESET "的權限\n", p.name,
                      (*after >> i) & 1 ? "開啟" : "關閉", u.name,
                      str_permid[i]);
    }
    if (n < sizeof(body))
        snprintf(body + n, sizeof(body) - n, "\n   " ANSI_COLOR(1;37)
                 "站長%s修改權限理由是：%s\n" ANSI_RESET, p.name, reason);
    snprintf(title, sizeof(title), "[安全報告] 站長%s修改%s權限報告", p.name,
             u.name);
    post_security(user, from, title, body);
    return BOF_OK;
}

// Ends the sessions of a person in mbbsd, which would go on with an account
// that is no more.
static void
kick_sessions(const char *user, uint32_t person, const char *name)
{
    pid_t pid;

    for (int i = 0; i < 16 && (pid = bof_site_session_pid(person)); i++) {
        shim_log_admin("KICK ALL", user, name);
        if (kill(pid, SIGHUP) != 0)
            break;
        for (int ms = 0; ms < KICK_WAIT_MS &&
             bof_site_session_pid(person) == pid && kill(pid, 0) == 0; ms += 50)
            usleep(50 * 1000);
    }
}

// To free(). how: posted, or mailed.
static char *
verdict(const char *police, const char *person, const char *reason,
        const char *result, const char *how)
{
    char *text = NULL;

    return asprintf(&text, ANSI_COLOR(1;32) "%s" ANSI_RESET "判決：\n     "
                    ANSI_COLOR(1;32) "%s" ANSI_RESET "因" ANSI_COLOR(1;35) "%s"
                    ANSI_RESET "行為，\n違反本站站規，處以" ANSI_COLOR(1;35)
                    "%s" ANSI_RESET "，特此%s\n\n", police, person, reason,
                    result, how) < 0 ? NULL : text;
}

static void
post_verdict(const char *user, const char *from, const char *board,
             const char *police, const char *person, const char *reason,
             const char *result, const char *memo)
{
    char title[128], file[BOF_POST_FILE_MAX], *body = NULL;
    char *text = verdict(police, person, reason, result, "公告");
    shim_ctx_t x;

    snprintf(title, sizeof(title), "[報告] %s:%s 判決", person, reason);
    if (text && asprintf(&body, "%s\n%s\n", text, memo) >= 0) {
        if (shim_enter_any(&x, user, from, board) == BOF_OK)
            shim_system_post(&x, site_str_owner_court, 0, title, body, file,
                             sizeof(file));
        free(body);
    }
    free(text);
}

// As violatelaw_post() of mbbsd for what police did: only BN_POLICELOG tells
// who it was.
static void
post_police_verdict(const bof_person_t *police, const char *from,
                    const char *person, const char *reason, const char *result)
{
    post_verdict(police->name, from, BN_POLICELOG, police->name, person, reason,
                 result, "");
    post_verdict(police->name, from, BN_VIOLATELAW, site_str_police, person,
                 reason, result, "");
}

static const char TICKET[] = "罰單處分";

// As violatelaw_ticket() of mbbsd, but for the posts. By the BBS: the police
// may not set permissions otherwise.
static int
give_ticket(int uid, const bof_bbs_account_t *u, const char *by,
            const char *police, const char *reason, const char *memo)
{
    char *text, *body = NULL;
    int err;

    // The counters first: the perm alone would let the ticket be paid at once.
    bof_bbs_adjust_t a = {
        .person.bbs_local_user = bof_bbs_local_person(uid, (uint32_t)u->published_at),
        .vl_count = 1, .set = BOF_BBS_SET_TIMEVIOLATELAW,
        .timeviolatelaw = time(NULL),
    };
    const bof_bbs_set_perms_t perms = {
        .person = a.person, .set = PERM_VIOLATELAW, .reason = by,
    };
    if ((err = bof_bbs_adjust(NULL, &a, NULL)) != BOF_OK ||
        (err = bof_site_set_perms(NULL, &perms, NULL)) != BOF_OK)
        return err;
    kick_sessions(by, (uint32_t)uid, u->name);
    site_notify_person(u->name, SITE_NOTICE_ACCOUNT_CHANGED);

    text = verdict(police, u->name, reason, TICKET, "通知");
    if (text && asprintf(&body, "%s%s\n\n%s", text, memo,
                         site_str_pay_ticket) >= 0) {
        shim_mail_file(u->name, "[報告] 違法判決報告", body, NULL, 0);
        free(body);
    }
    free(text);
    return BOF_OK;
}

int
shim_give_ticket(const char *user, const char *from, const char *reason,
                 const char *memo)
{
    const char *const police = site_str_system_police;
    bof_bbs_account_t u;
    const int uid = bof_site_find_account(user, &u);
    int err;

    if (uid <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if ((err = give_ticket(uid, &u, police, police, reason, memo)) != BOF_OK)
        return err;
    post_verdict(u.name, from, BN_VIOLATELAW, police, u.name, reason, TICKET,
                 memo);
    return BOF_OK;
}

int
shim_purge_person(const char *user, const char *from, const char *person,
                  const char *reason)
{
    char title[128], body[BOF_TEXT_SIZE * 12];
    bof_person_t p;
    bof_actor_t actor;
    bof_bbs_account_t u;
    int err, uid = 0;

    if (!*user || !person || !*person)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if ((err = shim_get_person(user, &p)) != BOF_OK)
        return err;
    if ((err = bof_person_can(&p, BOF_CAN_PURGE_PERSON, NULL, NULL)) != BOF_OK)
        return err;
    actor = (bof_actor_t){
        .person_id = p.id, .name = p.name, .from = from,
        .bbs_local_user = p.bbs_local_user, .bbs_person = &p,
    };
    memset(&u, 0, sizeof(u));
    if ((uid = bof_site_find_account(person, &u)) <= 0) {
        // Also allow purging a previously removed (reversible) account.
        int state = PERSON_STATE_NONE;
        uint32_t pid = 0;
        if (person_svc_account_state(0, person, &state, &pid, NULL) != 0 ||
            state != PERSON_STATE_REMOVED || pid == 0)
            return BOF_ERR_COULDNT_FIND_PERSON;
        uid = (int)pid;
        strlcpy(u.name, person, sizeof(u.name));
    }
    snprintf(title, sizeof(title), "刪除ID: %s (站長: %s)", u.name, p.name);
    snprintf(body, sizeof(body),
             "帳號 %s 由站長 %s 執行刪除，理由:\n %s\n\n"
             "真實姓名:%s\n住址:%s\n認證紀錄:%s\nEmail:%s\n",
             u.name, p.name, reason, u.bbs_realname, u.bbs_address, u.bbs_justify,
             u.email);

    kick_sessions(p.name, (uint32_t)uid, u.name);
    if (purge_user_account(uid, u.name, "KILL", p.id,
                           *reason ? reason : NULL) != 0)
        return BOF_ERR_COULDNT_UPDATE_USER;
    post_security(user, from, title, body);
    // By the BBS: libbof lets only admins of boards do it.
    actor.bbs_person = NULL;
    bof_purge_person_t req = { .name = u.name, .bbs_person = uid };
    return bof_purge_person(&actor, &req);
}

int
shim_remove_person(const char *user, const char *from, const char *person,
                   const char *reason)
{
    char title[128], body[BOF_TEXT_SIZE * 12];
    bof_person_t p;
    bof_actor_t actor;
    bof_bbs_account_t u;
    int err, uid;

    if ((err = enter_accounts(user, from, person, &p, &actor, &u, &uid)) !=
        BOF_OK)
        return err;
    if ((err = bof_person_can(&p, BOF_CAN_PURGE_PERSON, NULL, NULL)) != BOF_OK)
        return err;
    snprintf(title, sizeof(title), "移除ID: %s (站長: %s)", u.name, p.name);
    snprintf(body, sizeof(body),
             "帳號 %s 由站長 %s 執行移除(可復原)，理由:\n %s\n",
             u.name, p.name, reason);

    kick_sessions(p.name, (uint32_t)uid, u.name);
    if (remove_user_account(uid, u.name, "REMOVE", p.id,
                            *reason ? reason : NULL) != 0)
        return BOF_ERR_COULDNT_UPDATE_USER;
    post_security(user, from, title, body);
    return BOF_OK;
}

int
shim_restore_person(const char *user, const char *from, const char *person)
{
    char title[128], body[BOF_TEXT_SIZE * 4];
    bof_person_t p;
    int err;

    if (!*user || !person || !*person)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if ((err = shim_get_person(user, &p)) != BOF_OK)
        return err;
    if ((err = bof_person_can(&p, BOF_CAN_PURGE_PERSON, NULL, NULL)) != BOF_OK)
        return err;
    if (restore_user_account(0, person, p.id) != 0)
        return BOF_ERR_COULDNT_UPDATE_USER;
    snprintf(title, sizeof(title), "復原ID: %s (站長: %s)", person, p.name);
    snprintf(body, sizeof(body), "帳號 %s 由站長 %s 執行復原。\n", person, p.name);
    post_security(user, from, title, body);
    return BOF_OK;
}

int
shim_remove_board(const char *user, const char *from, const char *board,
                  const char *reason)
{
    char title[128], body[BOF_TEXT_SIZE * 6];
    bof_community_t c;
    shim_ctx_t x;
    int err, bid, links = 0;

    if ((err = shim_enter_any(&x, user, from, board)) != BOF_OK)
        return err;
    if ((err = shim_can(&x, BOF_CAN_REMOVE_COMMUNITY)) != BOF_OK)
        return err;
    bid = x.board.bbs_board_id;
    // Boards still in it would be in no group.
    if (x.board.bbs_attr & BRD_GROUPBOARD)
        for (int i = 1, n = bof_site_communities(); i <= n; i++)
            if (i != bid && bof_site_get_community(i, &c, 1) &&
                c.bbs_group_id == bid)
                return BOF_ERR_BBS_NOT_ALLOWED;

    bof_remove_community_t req = { .community = x.board.name, .removed = 1,
                                   .reason = *reason ? reason : NULL };
    bof_remove_community_response_t res = { 0 };
    if ((err = bof_remove_community(&x.actor, &req, &res)) != BOF_OK)
        return err;
    // Its files are gone: go on whatever fails.
    pollsvc_remove_community(bid);
    x.actor.bbs_person = NULL;
    bof_bbs_remove_community_links(&x.actor, bid, &links);
    memset(&c, 0, sizeof(c));
    snprintf(title, sizeof(title), "%s 看板 %s 刪除", x.board.name,
             x.person.name);
    strlcpy(c.title, title, sizeof(c.title));
    bof_edit_community_t ed = { .bbs_board_id = bid, .community = &c,
                                .set = BOF_COMMUNITY_ALL };
    err = bof_edit_community(&x.actor, &ed);
    sort_bcache();
    shim_log_admin("DelBoard", x.person.name, x.board.name);
    snprintf(body, sizeof(body), "請注意刪除的合法性\n理由: %s\n"
             "一併刪除相關看板連結 %d 個。\n%s", reason, links,
             res.bbs_posts_kept ? "系統仍保留文章紀錄。\n" : "");
    post_security(user, from, title, body);
    return err;
}

static void
mail_password_changed(const char *name, const char *from, const char *email)
{
    char title[BOF_TEXT_SIZE * 2];

    snprintf(title, sizeof(title), " %s - %s (%s) - 密碼已變更", bof_str_site_name, name,
             from);
    mail_internet("etc/passwdchanged", title, email, "non-exist");
}

int
shim_password_changed(const char *user, const char *from, const char *by_email)
{
    char title[128], body[BOF_TEXT_SIZE * 6], home[PATHLEN];
    bof_bbs_account_t u;
    int uid = bof_site_find_account(user, &u);

    if (uid <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    // Who never logged in to mbbsd may have no home.
    sethomepath(home, u.name);
    mkdir(home, 0755);
    if (!*by_email) {
        log_user_security(u.name, "%s (Passwd)\n", from);
    } else {
        log_user_security(u.name, "%s (ResetPasswd) Email: %s\n", from,
                          by_email);
        snprintf(title, sizeof(title), "重設密碼: %s (以信箱驗證身分)",
                 u.name);
        snprintf(body, sizeof(body),
                 "userid: %s\nperson: %d\nemail: %s\nip: %s\n", u.name, uid,
                 by_email, from);
        post_security(u.name, from, title, body);
        mail_password_changed(u.name, from, by_email);
    }
    if (strchr(u.email, '@') && strcasecmp(u.email, by_email) != 0)
        mail_password_changed(u.name, from, u.email);
    return BOF_OK;
}

int
shim_admin_set_email(const char *user, const char *from, const char *person,
                     const char *email, const char *reason)
{
    char title[128], body[BOF_TEXT_SIZE * 6];
    bof_person_t p;
    bof_actor_t actor;
    bof_bbs_account_t u;
    int err, uid;

    if ((err = enter_accounts(user, from, person, &p, &actor, &u, &uid)) !=
        BOF_OK)
        return err;
    if (strcmp(u.email, email) == 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (person_svc_email_available(email, (uint32_t)uid) != 0)
        return BOF_ERR_BBS_NOT_ALLOWED;

    bof_bbs_set_registration_t req = {
        .person.bbs_local_user = bof_bbs_local_person(uid, (uint32_t)u.published_at),
        .set = BOF_BBS_REG_EMAIL | BOF_BBS_REG_EMAIL_VERIFIED,
        .email = email,
        .reason = p.name,
    };
    if ((err = bof_bbs_set_registration(&actor, &req, NULL)) != BOF_OK)
        return err;

    shim_log_admin("SetUser", p.name, u.name);
    log_user_security(u.name, "[Admin] (ContactEmail) %s -> %s\n", u.email, email);
    site_notify_person(u.name, SITE_NOTICE_ACCOUNT_CHANGED);
    snprintf(title, sizeof(title), "%s 的聯絡信箱變更通知 (by %s)", u.name, p.name);
    snprintf(body, sizeof(body),
             "站長 %s 修改 %s 的聯絡信箱 %s -> %s\n理由：%s\n",
             p.name, u.name, u.email, email, reason);
    post_security(user, from, title, body);
    snprintf(body, sizeof(body), "您的聯絡信箱已變更為 %s\n", email);
    shim_notify(u.name, "聯絡信箱變更通知", body);
    return BOF_OK;
}

int
shim_admin_adjust(const char *user, const char *from, const char *person,
                  int set_days, int num_login_days, int set_posts,
                  int num_posts, const char *reason)
{
    char title[128], body[BOF_TEXT_SIZE * 6];
    bof_person_t p;
    bof_actor_t actor;
    bof_bbs_account_t u;
    int err, uid, n = 0;

    if ((err = enter_accounts(user, from, person, &p, &actor, &u, &uid)) !=
        BOF_OK)
        return err;
    bof_bbs_adjust_t req = {
        .person.bbs_local_user = bof_bbs_local_person(uid, (uint32_t)u.published_at),
        .reason = reason,
    };
    if (set_days) {
        // No more than the days from the first login to the last.
        const int64_t days =
            (u.bbs_counters.lastlogin - u.published_at) / 86400;
        const int max_days = days > 0 ? (int)days : 0;
        if (num_login_days > max_days)
            num_login_days = max_days;
        req.set |= BOF_BBS_SET_NUMLOGINDAYS;
        req.numlogindays_v = num_login_days;
        n += snprintf(body + n, sizeof(body) - (size_t)n,
                      "登入天數: %lld -> %d\n",
                      (long long)u.bbs_counters.numlogindays, num_login_days);
    }
    if (set_posts) {
        req.set |= BOF_BBS_SET_NUMPOSTS;
        req.numposts_v = num_posts;
        n += snprintf(body + n, sizeof(body) - (size_t)n,
                      "文章數: %lld -> %d\n",
                      (long long)u.bbs_counters.numposts, num_posts);
    }
    if (!req.set)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((err = bof_bbs_adjust(&actor, &req, NULL)) != BOF_OK)
        return err;
    shim_log_admin("SetUser", p.name, u.name);
    site_notify_person(u.name, SITE_NOTICE_ACCOUNT_CHANGED);
    snprintf(title, sizeof(title), "[安全報告] 站長%s修改%s計數", p.name, u.name);
    snprintf(body + n, sizeof(body) - (size_t)n, "理由：%s\n", reason);
    post_security(user, from, title, body);
    return BOF_OK;
}

int
shim_admin_disable_2fa(const char *user, const char *from, const char *person,
                       const char *reason)
{
    char title[128], body[BOF_TEXT_SIZE * 4];
    bof_person_t p;
    bof_actor_t actor;
    bof_bbs_account_t u;
    int err, uid;

    if ((err = enter_accounts(user, from, person, &p, &actor, &u, &uid)) !=
        BOF_OK)
        return err;
    if (!u.bbs_2fa)
        return BOF_ERR_BBS_NO_2FA;
    bof_person_ref_t tref = {
        .bbs_local_user = bof_bbs_local_person(uid, (uint32_t)u.published_at),
    };
    if ((err = bof_bbs_set_2fa(NULL, &tref, 0)) != BOF_OK)
        return err;
    shim_log_admin("Remove2FA", p.name, u.name);
    log_user_security(u.name, "2FA Disabled by Admin (%s).\n", p.name);
    snprintf(title, sizeof(title), "解除2FA: %s (站長: %s)", u.name, p.name);
    snprintf(body, sizeof(body), "帳號 %s 的 2FA 由站長 %s 解除，理由:\n %s\n",
             u.name, p.name, reason);
    post_security(user, from, title, body);
    return BOF_OK;
}

int
shim_admin_reset_password(const char *user, const char *from,
                          const char *person, const char *fhash,
                          const char *bhash, const char *w0, const char *w1,
                          const char *w2)
{
    const char *ws[3] = { w0, w1, w2 };
    char canon[3][BOF_PERSON_NAME_SIZE];
    char title[128], body[BOF_TEXT_SIZE * 4];
    bof_person_t p;
    bof_actor_t actor;
    bof_bbs_account_t u, wu;
    int err, uid;

    if ((err = enter_accounts(user, from, person, &p, &actor, &u, &uid)) !=
        BOF_OK)
        return err;
    for (int i = 0; i < 3; i++) {
        if (bof_site_find_account(ws[i], &wu) <= 0)
            return BOF_ERR_COULDNT_FIND_PERSON;
        if (!(wu.bbs_perms & PERM_ACCEPTED) || wu.bbs_counters.numlogindays < 180)
            return BOF_ERR_BBS_NOT_ALLOWED;
        strlcpy(canon[i], wu.name, sizeof(canon[i]));
    }
    bof_bbs_set_password_t req = {
        .person.bbs_local_user = bof_bbs_local_person(uid, (uint32_t)u.published_at),
        .bbs_fhash = fhash,
        .bbs_bhash = bhash,
    };
    if ((err = bof_bbs_set_password(&actor, &req)) != BOF_OK)
        return err;
    shim_log_admin("SetUser", p.name, u.name);
    log_user_security(u.name, "[Admin] (Passwd by %s)\n", p.name);
    // Who knew the old one may be on; person.svc ended the logins of the web.
    kick_sessions(p.name, (uint32_t)uid, u.name);
    snprintf(title, sizeof(title), "%s 的密碼重設通知 (by %s)", u.name, p.name);
    snprintf(body, sizeof(body), "%s 要求密碼重設:\n見證人為 %s, %s, %s\n",
             u.name, canon[0], canon[1], canon[2]);
    post_security(user, from, title, body);
    shim_notify(u.name, title, body);
    for (int i = 0; i < 3; i++)
        shim_notify(canon[i], title, body);
    return BOF_OK;
}

int
shim_violate_law(const char *user, const char *from, const char *person,
                 const char *reason, int kill_account)
{
    bof_person_t p;
    bof_bbs_account_t u;
    int err, uid;

    if ((err = shim_get_person(user, &p)) != BOF_OK ||
        (err = bof_person_can(&p, BOF_CAN_BBS_VIOLATE_LAW, NULL, NULL)) !=
        BOF_OK)
        return err;
    if ((uid = bof_site_find_account(person, &u)) <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if (!kill_account) {
        if ((err = give_ticket(uid, &u, p.name, site_str_police, reason, "")) !=
            BOF_OK)
            return err;
        post_police_verdict(&p, from, u.name, reason, TICKET);
        return BOF_OK;
    }
    if (u.bbs_counters.numlogindays > POLICE_KILL_MAX_LOGINDAYS &&
        bof_person_can(&p, BOF_CAN_PURGE_PERSON, NULL, NULL) != BOF_OK)
        return BOF_ERR_BBS_NOT_ALLOWED;
    kick_sessions(p.name, (uint32_t)uid, u.name);
    if (remove_user_account(uid, u.name, "REMOVE", p.id, reason) != 0)
        return BOF_ERR_COULDNT_UPDATE_USER;
    post_police_verdict(&p, from, u.name, reason, "砍除 ID");
    return BOF_OK;
}

int
shim_verify_search(const char *user, const char *email,
                   shim_verify_user_t *out, int max, int *count, int *blocked)
{
    person_email_user_t list[SHIM_MAX_VERIFY_USERS];
    bof_person_t p;
    int err, n;

    *count = *blocked = 0;
    if ((err = shim_get_person(user, &p)) != BOF_OK ||
        (err = bof_person_can(&p, BOF_CAN_BBS_VERIFY_SEARCH, NULL, NULL)) !=
        BOF_OK)
        return err;
    if (max > SHIM_MAX_VERIFY_USERS)
        max = SHIM_MAX_VERIFY_USERS;
    if ((n = person_svc_email_users(email, list, max, blocked)) < 0)
        return BOF_ERR_BBS_PERSON_UNAVAILABLE;
    for (int i = 0; i < n; i++) {
        out[i] = (shim_verify_user_t){
            .person_id = list[i].person, .time = list[i].time,
            .current = list[i].current, .deleted = list[i].deleted,
        };
        strlcpy(out[i].userid, list[i].userid, sizeof(out[i].userid));
    }
    *count = n;
    return BOF_OK;
}

static int
account_has(const bof_bbs_account_t *u, const char *query)
{
    const char *const texts[] = {
        u->name, u->display_name, u->bbs_realname, u->email, u->bbs_address,
        u->bbs_career, u->bbs_justify, u->bbs_counters.lasthost,
    };

    for (size_t i = 0; i < sizeof(texts) / sizeof(texts[0]); i++)
        if (strcasestr(texts[i], query))
            return 1;
    return 0;
}

int
shim_search_users(const char *user, const char *query, int need_approval,
                  uint32_t *from_id, shim_user_search_t *out, int max,
                  int *count)
{
    enum { PAGE = 1000 };
    static bof_bbs_account_t page[PAGE];
    bof_person_t p;
    int err, n;

    *count = 0;
    if ((err = shim_get_person(user, &p)) != BOF_OK ||
        (err = bof_person_can(&p, BOF_CAN_BBS_SEARCH_USERS, NULL, NULL)) !=
        BOF_OK)
        return err;
    if ((n = person_svc_list_accounts(*from_id, PAGE, page)) < 0)
        return BOF_ERR_BBS_PERSON_UNAVAILABLE;
    *from_id = n ? (uint32_t)page[n - 1].id + 1 : 0;
    for (int i = 0; i < n && *count < max; i++) {
        const bof_bbs_account_t *u = &page[i];
        if (!u->name[0] || (need_approval && !(u->bbs_perms & PERM_NEED_APPROVAL)) ||
            !account_has(u, query))
            continue;
        shim_user_search_t *o = &out[(*count)++];
        *o = (shim_user_search_t){
            .person_id = (uint32_t)u->id, .perms = u->bbs_perms,
            .num_login_days = (int)u->bbs_counters.numlogindays,
            .num_posts = (int)u->bbs_counters.numposts,
        };
        strlcpy(o->userid, u->name, sizeof(o->userid));
        strlcpy(o->nickname, u->display_name, sizeof(o->nickname));
        strlcpy(o->realname, u->bbs_realname, sizeof(o->realname));
        strlcpy(o->email, u->email, sizeof(o->email));
        strlcpy(o->lasthost, u->bbs_counters.lasthost, sizeof(o->lasthost));
    }
    return BOF_OK;
}
