/*
 * admin.c - what admins do to accounts and boards, and what is told of it in
 * BN_SECURITY and the logs, as mbbsd does. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"
#include "poll_svc.h"

#define SECURITY_OWNER "系統安全局"

// How long a session gets to save and leave.
#define KICK_WAIT_MS (3000)

static void
log_admin(const char *what, const char *user, const char *mesg)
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
        shim_system_post(&x, SECURITY_OWNER, 0, title, body, file,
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
    log_admin("SetUser", p.name, u.name);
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
        log_admin("KICK ALL", user, name);
        if (kill(pid, SIGHUP) != 0)
            break;
        for (int ms = 0; ms < KICK_WAIT_MS &&
             bof_site_session_pid(person) == pid && kill(pid, 0) == 0; ms += 50)
            usleep(50 * 1000);
    }
}

// As violatelaw_ticket() of mbbsd.
int
shim_give_ticket(const char *user, const char *from, const char *reason,
                 const char *memo)
{
    static const char police[] = BBSMNAME " 系統警察";
    char title[128], file[BOF_POST_FILE_MAX], *body = NULL;
    bof_bbs_account_t u;
    shim_ctx_t x;
    const int uid = bof_site_find_account(user, &u);
    int err;

    if (uid <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    // The counters first: the perm alone would let the ticket be paid at once.
    bof_bbs_adjust_t a = {
        .person.bbs_local_user = bof_bbs_local_person(uid, (uint32_t)u.published_at),
        .vl_count = 1, .set = BOF_BBS_SET_TIMEVIOLATELAW,
        .timeviolatelaw = time(NULL),
    };
    const bof_bbs_set_perms_t perms = {
        .person = a.person, .set = PERM_VIOLATELAW, .reason = police,
    };
    if ((err = bof_bbs_adjust(NULL, &a, NULL)) != BOF_OK ||
        (err = bof_site_set_perms(NULL, &perms, NULL)) != BOF_OK)
        return err;
    kick_sessions(police, (uint32_t)uid, u.name);
    site_notify_person(u.name, SITE_NOTICE_ACCOUNT_CHANGED);

    snprintf(title, sizeof(title), "[報告] %s:%s 判決", u.name, reason);
    if (asprintf(&body, ANSI_COLOR(1;32) "%s" ANSI_RESET "判決：\n     "
                 ANSI_COLOR(1;32) "%s" ANSI_RESET "因" ANSI_COLOR(1;35) "%s"
                 ANSI_RESET "行為，\n違反本站站規，處以" ANSI_COLOR(1;35)
                 "罰單處分" ANSI_RESET "，特此公告\n\n\n%s\n",
                 police, u.name, reason, memo) < 0)
        return BOF_OK;
    if (shim_enter_any(&x, u.name, from, STR_BAN_NOTICE_BOARDS) == BOF_OK)
        shim_system_post(&x, "[" BBSMNAME "法院]", 0, title, body, file,
                         sizeof(file));
    free(body);
    if (asprintf(&body, ANSI_COLOR(1;32) "%s" ANSI_RESET "判決：\n     "
                 ANSI_COLOR(1;32) "%s" ANSI_RESET "因" ANSI_COLOR(1;35) "%s"
                 ANSI_RESET "行為，\n違反本站站規，處以" ANSI_COLOR(1;35)
                 "罰單處分" ANSI_RESET "，特此通知\n\n%s\n\n"
                 "請到 " BN_LAW " 查詢相關法規資訊，並從主選單進入:\n"
                 "(P)lay【娛樂與休閒】=>(P)ay【量販店】=> (1)ViolateLaw 繳罰單\n"
                 "以繳交罰單。\n", police, u.name, reason, memo) >= 0) {
        shim_mail_file(u.name, "[報告] 違法判決報告", body, NULL, 0);
        free(body);
    }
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
    log_admin("DelBoard", x.person.name, x.board.name);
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
