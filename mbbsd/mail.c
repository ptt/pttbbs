#include "bbs.h"
#include "activity.h"
#include "content.h"
#include "ipc.h"
#include "bof_svc.h"

////////////////////////////////////////////////////////////////////////
// Build configuration
#ifndef NEWMAIL_CHECK_RANGE
// Scanning whole .DIR will be too slow - so we only check few mails.
// checking only 1 mail works more like brc style.
// 20 (one page) or 5 may be good choices.
// #define NEWMAIL_CHECK_RANGE (1)
#define NEWMAIL_CHECK_RANGE (5)
#endif

////////////////////////////////////////////////////////////////////////
// Local definition
enum SHOWMAIL_MODES {
    SHOWMAIL_NORM = 0,
    SHOWMAIL_RANGE,
};

struct ReadNewMailArg {
    int idc;
    int *delmsgs;
    int delcnt;
    int mrd;
};

#define STR_MEMO "[備.忘.錄]"
#define STR_INNER "[站內]"

////////////////////////////////////////////////////////////////////////
// Local variables (to speed up)
static int      mailkeep = 0;
static int      mailmaxkeep = 0;
static const char msg_cc[] = ANSI_COLOR(32) "[群組名單]" ANSI_RESET "\n";
static int	showmail_mode = SHOWMAIL_NORM;
static const    cmd_t mail_comms[];

////////////////////////////////////////////////////////////////////////
// Core utility functions

// Checks if given address is a full qualified mail address in user@host.domain
static int bad_email_offset = 0;

int
is_valid_email(const char *full_address)
{
    const char *addr = full_address;
    char c;
    int cAt = 0, cDot = 0;

    bad_email_offset = 0;
    if (!*addr)
	return 0;		/* blank */

    for (; (c = *addr); addr++, bad_email_offset++) {
        if (!isascii(c))
            return 0;
        if (isalnum(c))
           continue;
        switch(c) {
            case '-':
            case '_':
            case '+':
                continue;

            case '.':
                if (cAt)
                    cDot++;
                continue;

            case '@':
                cAt++;
                continue;
        }
        return 0;
    }
    if (cAt == 1 && cDot > 0)
        return 1;

    bad_email_offset = -1;
    return 0;
}

int
invalidaddr(const char *addr) {
    int r = is_valid_email(addr);
    if (r)
        return 0;

    if (IS_ENABLED(CONFIG_DEBUG_FWDADDRERR)) {
        clear();
        mvouts(2, 0,
               "您輸入的 email 位址錯誤 (address error)。 \n\n"
               "由於最近許多人反應打入正確的位址(id或mail)後系統會判斷錯誤\n"
               "但檢查不出原因，所以我們需要正確的錯誤回報。\n\n"
               "如果你確實打錯了，請直接略過下面的說明。\n"
               "如果你認為你輸入的位址確實是對的，請把下面的訊息複製起來\n"
               "並貼到 " BN_BUGREPORT " 板。本站為造成不便深感抱歉。\n\n"
               ANSI_COLOR(1;33));
        prints("原始輸入位址: [%s]\n", addr);


        if (bad_email_offset >= 0) {
            char c = addr[bad_email_offset];
            prints("錯誤位置: 第 %d 字元: 0x%02X [ %c ]",
                   bad_email_offset,  (unsigned char)c,
                   isascii(c) && isprint(c) ? c : ' ');
        } else {
            outs("錯誤原因: email 形式不正確 (非 user@host.domain)");
        }
        outs(ANSI_RESET "\n");

        pressanykey();
        clear();
        }
    return 1;
}

int
load_mailalert(const char *userid)
{
    struct stat     st;
    char            maildir[PATHLEN];
    int             fd;
    register int    num;
    fileheader_t    my_mail;

    sethomedir(maildir, userid);
    if (!HasUserPerm(PERM_BASIC))
	return 0;
    if (stat(maildir, &st) < 0)
	return 0;
    num = st.st_size / sizeof(fileheader_t);
    if (num <= 0)
	return 0;
    if (num > NEWMAIL_CHECK_RANGE)
	num = NEWMAIL_CHECK_RANGE;

    /* 看看有沒有信件還沒讀過？從檔尾回頭檢查，效率較高 */
    if ((fd = open(maildir, O_RDONLY)) >= 0) {
	lseek(fd, st.st_size - sizeof(fileheader_t), SEEK_SET);
	while (num--) {
	    read(fd, &my_mail, sizeof(fileheader_t));
	    if (!(my_mail.filemode & FILE_READ)) {
		close(fd);
		return ALERT_NEW_MAIL;
	    }
	    lseek(fd, -(off_t) 2 * sizeof(fileheader_t), SEEK_CUR);
	}
	close(fd);
    }
    return 0;
}

// -1: not loaded yet (the new-mail alert is looked up on first use).
static int my_alerts = -1;

int
alerts_get(void)
{
    if (my_alerts < 0) {
	if (!cuser.userid[0])
	    return 0;
	my_alerts = load_mailalert(cuser.userid);
    }
    return my_alerts;
}

void
alerts_add(int alert)
{
    my_alerts = alerts_get() | alert;
}

void
alerts_clear(int alert)
{
    my_alerts = alerts_get() & ~alert;
}

// After ipc.svc came back: alerts sent while away may be lost, so look at
// the mailbox again, and at the permissions in the person SHM (no call to
// person.svc: every session does this at once).
void
alerts_resync(void)
{
    person_shm_entry_t e;

    if (my_alerts < 0 || !cuser.userid[0])
	return;
    my_alerts |= load_mailalert(cuser.userid);
    if (person_shm_get(cuser.person_id, &e) && e.bbs_userlevel != cuser.userlevel)
	my_alerts |= ALERT_PWD_PERM;
}

// Alerts every session of userid: this one at once, the others (and those
// on other hosts of the same ipc.svc) through ipc.svc.
int
sendalert(const char *userid, int alert) {
    if (!userid || !*userid)
	return -1;
    if (cuser.userid[0] && strcasecmp(userid, cuser.userid) == 0)
	alerts_add(alert);
    return ipc_alert_send(userid, alert, currpid);
}

int
sendalert_person(uint32_t person, int alert) {
    char userid[IDLEN + 1];

    if (!person || person_userid(person, userid, sizeof(userid)) != 0)
	return -1;
    return sendalert(userid, alert);
}

// The current user, as BoF takes them for the mailbox.
static const bof_actor_t *
bof_me_mail(void)
{
    static bof_actor_t me;
    me = (bof_actor_t){ .name = cuser.userid, .from = fromhost };
    return &me;
}

// A mail of the current user's mailbox as listed at ent.
static bof_private_message_ref_t
mail_ref(const fileheader_t *fh, int ent)
{
    return (bof_private_message_ref_t){ .bbs_mailbox = cuser.userid,
                                        .bbs_filename = fh->filename,
                                        .bbs_index = ent };
}

int
mail_file(const char *direct, const fileheader_t *fhdr, char *buf, size_t sz)
{
    char box[IDLEN + 1];
    const char *id = cuser.userid;
    int shared;

    // home/<c>/<id>[/...]: that mailbox; anything else is not a mailbox.
    if (direct && strncmp(direct, "home/", 5) == 0 && direct[5] &&
        direct[6] == '/') {
        const char *p = direct + 7, *e = strchrnul(p, '/');
        if (e == p || e - p > IDLEN)
            return -1;
        snprintf(box, sizeof(box), "%.*s", (int)(e - p), p);
        id = box;
    } else if (direct) {
        setdirpath(buf, direct, fhdr->filename);
        return 0;
    }
    bof_private_message_ref_t ref = { .bbs_mailbox = id,
                                      .bbs_filename = fhdr->filename };
    return bof_bbs_private_message_path(&ref, buf, sz, &shared) == BOF_OK ? 0
                                                                          : -1;
}

void setmailalert()
{
    if(load_mailalert(cuser.userid))
           alerts_add(ALERT_NEW_MAIL);
    else
           alerts_clear(ALERT_NEW_MAIL);
}

int
mail_send_file(const char *recipient, const char *title, const char *src_file, const char *sender)
{
    return save_mailbox(sender, recipient, title, NULL, src_file, 0, MAILSEND_FLAG_NONE, NULL) == MAILSEND_OK ? 0 : -1;
}

int
mail_send_text(const char *recipient, const char *title, const char *message, const char *sender)
{
    return save_mailbox(sender, recipient, title, message, NULL, 0, MAILSEND_FLAG_NONE, NULL) == MAILSEND_OK ? 0 : -1;
}

// The mails in the mailbox of userid, as its limit counts them (through
// BoF: mailbox.svc, or the records of .DIR).
static int
count_mails(const char *userid)
{
    int n = 0;
    bof_bbs_get_mailbox_counts(userid, &n, NULL, NULL);
    return n;
}

static void
loadmailusage(void)
{
    mailkeep = count_mails(cuser.userid);
}

static int
get_max_keepmail(const userec_t *u) {
    return mail_max_keep(u->userlevel, u->exmailbox);
}

void
setupmailusage(void)
{
    mailmaxkeep = get_max_keepmail(&cuser);
    loadmailusage();
}

static int
get_user_mailbox_usage(const char *userid)
{
    return count_mails(userid);
}

static int
get_user_mailbox_limit(const char *userid)
{
    int limit = -1;
    userec_t u = {};
    if (passwd_load_user(userid, &u) > 0)
	limit = get_max_keepmail(&u);
    memset(&u, 0, sizeof(u));
    return limit;
}

// Mailbox states by the number of mails kept, relative to its limit
// (get_max_keepmail). See MAILBOX_TIDY_FACTOR in config.h.
#define MAILBOX_LIMIT_OK   0
#define MAILBOX_LIMIT_WARN 1    // Over the limit: reminded to clean up
#define MAILBOX_LIMIT_TIDY 2    // Over MAILBOX_TIDY_FACTOR times: must clean up
#define MAILBOX_LIMIT_RECV 3    // Over MAILBOX_RECV_FACTOR times: receives no mail

static int
mailbox_limit_state(int keep, int limit, int is_admin)
{
    if (limit <= 0 || keep <= limit)
        return MAILBOX_LIMIT_OK;
    if (is_admin)
        return MAILBOX_LIMIT_WARN;
    if (keep > limit * MAILBOX_RECV_FACTOR)
        return MAILBOX_LIMIT_RECV;
    if (keep > limit * MAILBOX_TIDY_FACTOR)
        return MAILBOX_LIMIT_TIDY;
    return MAILBOX_LIMIT_WARN;
}

static int
user_mailbox_limit_state(const userec_t *u)
{
    return mailbox_limit_state(get_user_mailbox_usage(u->userid), get_max_keepmail(u),
                         u->userlevel & PERM_ADMIN);
}

// Returns 1 if userid's mailbox is over MAILBOX_LIMIT_RECV.
static int
mailbox_over_recv_limit(const char *userid)
{
    userec_t u = {};
    int r = passwd_load_user(userid, &u) > 0 &&
            user_mailbox_limit_state(&u) >= MAILBOX_LIMIT_RECV;
    memset(&u, 0, sizeof(u));
    return r;
}

// Returns MAILSEND_OK if userid can receive a mail from cuser now, else
// MAILSEND_ERR_NOUSER, MAILSEND_ERR_NOPERM (cannot read mail) or
// MAILSEND_ERR_QUOTA (mailbox over MAILBOX_LIMIT_RECV). Check this before the
// user writes the mail, not when sending it.
int
mail_check_recipient(const char *userid)
{
    userec_t u;

    if (!getuser(userid, &u))
	return MAILSEND_ERR_NOUSER;
    if (!(u.userlevel & PERM_READMAIL))
	return MAILSEND_ERR_NOPERM;
    if (strcasecmp(u.userid, cuser.userid) == 0)
	return MAILSEND_OK;
    if (user_mailbox_limit_state(&u) >= MAILBOX_LIMIT_RECV)
	return MAILSEND_ERR_QUOTA;
    return MAILSEND_OK;
}

static int
chk_cuser_mailbox_limit(void)
{
    if (HasUserPerm(PERM_SYSOP) || HasUserPerm(PERM_MAILLIMIT))
	return MAILBOX_LIMIT_OK;

    if (!mailkeep)
	setupmailusage();

    return mailbox_limit_state(mailkeep, mailmaxkeep, HasUserPerm(PERM_ADMIN));
}

static void
mail_save_memo(const char *fpath, const char *receiver, const char *holder,
             const char *save_title)
{
    char title[STRLEN];
    if (receiver && *receiver) {
        SNPRINTF(title, "(%s) %s", receiver, save_title);
    } else {
        STRLCPY(title, save_title ? save_title : "");
    }

    save_mailbox(STR_MEMO, holder, title, NULL, fpath, FILE_READ, MAILSEND_FLAG_ALLOW_FORWARD, NULL);
}

/*
 * parse_mail_address: Parses a recipient mail address.
 * Returns true if the address is a local BBS account, and extracts out_userid.
 * Returns false if it is an external internet mail address.
 */
bool
parse_mail_address(const char *addr, char *out_userid, size_t out_userid_len)
{
    if (!addr || !*addr)
        return false;

    char buf[PATHLEN];
    strlcpy(buf, addr, sizeof(buf));

    const char *at = strchr(buf, '@');
    bool is_local = false;

    if (!at) {
        is_local = true;
    } else {
        char *dot_bbs = strcasestr(buf, ".bbs@");
        if (dot_bbs) {
            // Local only when the host after ".bbs@" is exactly MYHOSTNAME.
            // A look-alike host such as "<id>.bbs@MYHOSTNAME.evil" must be
            // treated as external, not delivered to local user <id>.
            if (strcasecmp(dot_bbs + 5, MYHOSTNAME) == 0) {
                *dot_bbs = '\0';
                is_local = true;
            }
        } else if (strcasestr(addr, str_mail_address)) {
            char *p = strchr(buf, '.');
            if (p) *p = '\0';
            is_local = true;
        }
    }

    if (is_local) {
        if (out_userid && out_userid_len > 0) {
            strlcpy(out_userid, buf, out_userid_len);
        }
        return true;
    }

    return false;
}

bool
is_local_mail_address(const char *addr)
{
    return parse_mail_address(addr, NULL, 0);
}

// Starts a mail to recipient for save_mailbox_end(), after the checks of
// send_flags: the content is written to hm->fp (a file of tmp/ until BoF
// takes it). For content written as it is made; save_mailbox() takes a
// message or a file.
MailSendResult
save_mailbox_begin(home_mail_t *hm, const char *recipient, int send_flags)
{
    char rightid[IDLEN + 1];
    static unsigned serial;

    if (!recipient || !*recipient)
        return MAILSEND_ERR_PARAM;

    char user_id[IDLEN + 1];
    if (parse_mail_address(recipient, user_id, sizeof(user_id))) {
        if (!searchuser(user_id, rightid))
            return MAILSEND_ERR_NOUSER;
    } else {
        STRLCPY(rightid, recipient);
    }

    /* Mailbox quota limit check (only if MAILSEND_FLAG_CHECK_QUOTA is set) */
    if (send_flags & MAILSEND_FLAG_CHECK_QUOTA) {
        if (strcmp(rightid, cuser.userid) == 0) {
            if (chk_cuser_mailbox_limit())
                return MAILSEND_ERR_QUOTA;
        } else {
            int limit = get_user_mailbox_limit(rightid);
            if (limit > 0 && get_user_mailbox_usage(rightid) >= limit)
                return MAILSEND_ERR_QUOTA;
        }
    }
    if ((send_flags & MAILSEND_FLAG_CHECK_RECV_LIMIT) &&
        strcmp(rightid, cuser.userid) != 0 && mailbox_over_recv_limit(rightid))
        return MAILSEND_ERR_QUOTA;

    memset(hm, 0, sizeof(*hm));
    STRLCPY(hm->userid, rightid);
    char name[32];
    snprintf(name, sizeof(name), "mail.%u", serial++);
    scratch_path(hm->fpath, sizeof(hm->fpath), name);
    if (!(hm->fp = fopen(hm->fpath, "w")))
        return MAILSEND_ERR_PARAM;
    return MAILSEND_OK;
}

// Creates the mail of hm (its content in hm->fpath, or copy_of) through
// BoF: lists it (maybe forwarded), tracks it and alerts the recipient.
static MailSendResult
save_mailbox_create(home_mail_t *hm, const char *sender, const char *title,
                    int filemode, int send_flags, char *out_dst_fpath,
                    const bof_private_message_ref_t *copy_of)
{
    const char *rightid = hm->userid;
    const char *effective_sender = (sender && *sender) ? sender : cuser.userid;
    char owner[IDLEN + 2], tmp[PATHLEN];
    bof_post_t post;
    bof_private_message_t pm = { .bbs_header = &post };
    bof_actor_t me = { .name = cuser.userid, .from = fromhost };

    STRLCPY(tmp, hm->fpath);
    if (!(send_flags & MAILSEND_FLAG_USER_CONTENT) &&
        strcasecmp(rightid, effective_sender) == 0) {
        // Self-mail / memo (only for non-user-generated content)
        STRLCPY(owner, STR_INNER);
        filemode |= FILE_READ;
    } else {
        STRLCPY(owner, effective_sender);
    }

    bof_create_private_message_t req = {
        .recipient = rightid,
        .bbs_file = copy_of ? NULL : tmp,
        .bbs_copy_of = copy_of,
        .bbs_title = title ? title : "",
        .bbs_owner = owner,
        // A person wrote it only if it is theirs (not of the system).
        .bbs_creator = is_validuserid(effective_sender) ? effective_sender : "",
        .bbs_filemode = (uint16_t)filemode,
    };
    bof_error_t err = bbs_create_private_message(&me, &req, &pm);
    if (!copy_of)
        unlink(tmp);
    if (err != BOF_OK)
        return MAILSEND_ERR_PARAM;
    STRLCPY(hm->fpath, pm.bbs_path);
    bof_post_export(&hm->fh, &post);

    if (send_flags & MAILSEND_FLAG_ALLOW_FORWARD) {
        char dir_fpath[PATHLEN];
        sethomedir(dir_fpath, rightid);
        mail_auto_forward(dir_fpath, &hm->fh, rightid,
                          send_flags & MAILSEND_FLAG_FORWARD_CHECKED);
    }

    if (!(hm->fh.filemode & FILE_READ))
        sendalert(rightid, ALERT_NEW_MAIL);

    if (out_dst_fpath)
        strlcpy(out_dst_fpath, hm->fpath, PATHLEN);
    return MAILSEND_OK;
}

// Finishes the mail started by save_mailbox_begin(), from sender (the
// current user if NULL) with title.
MailSendResult
save_mailbox_end(home_mail_t *hm, const char *sender, const char *title,
                 int filemode, int send_flags, char *out_dst_fpath)
{
    int bad = ferror(hm->fp);

    if (fclose(hm->fp) != 0)
        bad = 1;
    hm->fp = NULL;
    if (bad) {
        unlink(hm->fpath);
        return MAILSEND_ERR_PARAM;
    }
    return save_mailbox_create(hm, sender, title, filemode, send_flags,
                               out_dst_fpath, NULL);
}

// Appends the file src to fp. Returns 0, or -1 if it failed.
static int
mail_append_file(FILE *fp, const char *src)
{
    char buf[8192];
    size_t n;
    FILE *in = fopen(src, "r");

    if (!in)
        return -1;
    while ((n = fread(buf, 1, sizeof(buf), in)) > 0)
        if (fwrite(buf, 1, n, fp) != n)
            break;
    if (ferror(in) || n > 0) {
        fclose(in);
        return -1;
    }
    fclose(in);
    return 0;
}

// Whether path is a mail of a mailbox (home/<c>/<id>/M.*): its mailbox
// and file name in ref (pointing into the buffers).
static int
mailbox_file_ref(const char *path, char *id, size_t idsz, char *fn,
                 size_t fnsz, bof_private_message_ref_t *ref)
{
    const char *p, *slash;
    char expect[PATHLEN];

    if (!path || strncmp(path, "home/", 5) != 0)
        return 0;
    p = path + 5;
    if (!*p || p[1] != '/')
        return 0;
    p += 2;
    if (!(slash = strchr(p, '/')) || (size_t)(slash - p) >= idsz ||
        strchr(slash + 1, '/') || strncmp(slash + 1, "M.", 2) != 0)
        return 0;
    memcpy(id, p, slash - p);
    id[slash - p] = '\0';
    strlcpy(fn, slash + 1, fnsz);
    if (!is_validuserid(id))
        return 0;
    sethomefile(expect, id, fn);
    if (strcmp(expect, path) != 0)
        return 0;
    *ref = (bof_private_message_ref_t){ .bbs_mailbox = id, .bbs_filename = fn };
    return 1;
}

/*
 * save_mailbox: Single unified internal mail delivery function.
 * All internal mail sending, forwarding, syspost, and group mail delivery paths
 * in mbbsd MUST call this function. A file of a mailbox (the saved copy of
 * a mail sent) is shared with it, not copied.
 *
 * Returns MAILSEND_OK on success, otherwise error status.
 */
MailSendResult
save_mailbox(const char *sender, const char *recipient, const char *title,
             const char *message, const char *src_file, int filemode,
             int send_flags, char *out_dst_fpath)
{
    home_mail_t hm;
    MailSendResult r;
    char id[IDLEN + 1], fn[FNLEN + 1];
    bof_private_message_ref_t copy_of;

    if ((!message || !*message) && (!src_file || !*src_file))
        return MAILSEND_ERR_PARAM;
    if ((r = save_mailbox_begin(&hm, recipient, send_flags)) != MAILSEND_OK)
        return r;
    if ((!message || !*message) &&
        mailbox_file_ref(src_file, id, sizeof(id), fn, sizeof(fn), &copy_of)) {
        fclose(hm.fp);
        hm.fp = NULL;
        unlink(hm.fpath);
        return save_mailbox_create(&hm, sender, title, filemode, send_flags,
                                   out_dst_fpath, &copy_of);
    }
    if ((message && *message && fputs(message, hm.fp) == EOF) ||
        (src_file && *src_file && mail_append_file(hm.fp, src_file) < 0)) {
        fclose(hm.fp);
        unlink(hm.fpath);
        return MAILSEND_ERR_PARAM;
    }
    return save_mailbox_end(&hm, sender, title, filemode, send_flags,
                            out_dst_fpath);
}

int
user_is_mail_quota_exempt(const userec_t *u)
{
    return mail_quota_exempt(u->userid, u->userlevel);
}

int
user_get_daily_free_mail_limit(const userec_t *u)
{
    return mail_daily_free_limit(u->numlogindays);
}

static int
is_mail_quota_exempt(void)
{
    return user_is_mail_quota_exempt(&cuser);
}

static int
get_daily_free_mail_limit(void)
{
    return user_get_daily_free_mail_limit(&cuser);
}

/* Before count mails go out: asks when some are past the day's free quota
 * and checks the money. Returns 0 to stop. *quoted gets the fee asked for
 * and *quoted_n how many mails it covers, both 0 when nothing was asked;
 * either may be NULL. */
static int
mail_precheck_quota(int count, int *quoted, int *quoted_n)
{
    if (quoted)
        *quoted = 0;
    if (quoted_n)
        *quoted_n = 0;
    if (count <= 0 || is_mail_quota_exempt())
        return 1;

    int free_limit = get_daily_free_mail_limit();
    int sent_today = StatGetDailyMail();
    int free_left = (sent_today < free_limit) ? (free_limit - sent_today) : 0;
    if (count <= free_left)
        return 1;

    int chargeable = count - free_left;
    int cost = chargeable * mail_extra_cost();

    reload_money();
    if (cuser.money < cost) {
        if (count == 1) {
            vmsgf("今日免費寄信額度(%d封)已滿，寄信需 %d Ptt幣，您的現金不足！",
                  free_limit, cost);
        } else {
            vmsgf("今日免費額度剩 %d 封，寄 %d 人(超額 %d 封)需 %d Ptt幣，現金不足！",
                  free_left, count, chargeable, cost);
        }
        return 0;
    }

    char ans[4];
    char prompt[128];
    if (count == 1) {
        snprintf(prompt, sizeof(prompt),
                 "今日免費額度(%d封)已滿，寄此封信需 %d Ptt幣，確定繼續？[y/N] ",
                 free_limit, cost);
    } else {
        snprintf(prompt, sizeof(prompt),
                 "今日免費剩 %d 封，寄 %d 人(超額 %d 封)需 %d Ptt幣，確定繼續？[y/N] ",
                 free_left, count, chargeable, cost);
    }
    getdata(b_lines - 1, 0, prompt, ans, sizeof(ans), LCECHO);
    if (ans[0] != 'y')
        return 0;

    // Again after the prompt, as the money may have gone while it waited. (A
    // forward is charged the fee quoted here after delivery, with
    // mail_take_quota(), which then takes what is left.)
    reload_money();
    if (cuser.money < cost) {
        vmsgf("現金不足 (需 %d Ptt幣)，無法寄出信件！", cost);
        return 0;
    }
    if (quoted)
        *quoted = cost;
    if (quoted_n)
        *quoted_n = chargeable;
    return 1;
}

/* What count more mails today cost; *chargeable gets how many of them are
 * past the day's free quota. */
static int
mail_quota_cost(int count, int *chargeable)
{
    *chargeable = 0;
    if (is_mail_quota_exempt())
        return 0;
    int free_limit = get_daily_free_mail_limit();
    int sent_today = StatGetDailyMail();
    int free_left = (sent_today < free_limit) ? (free_limit - sent_today) : 0;
    *chargeable = (count > free_left) ? (count - free_left) : 0;
    return *chargeable * mail_extra_cost();
}

/* Takes cost for count mails, chargeable of them past the day's free quota,
 * and adds them to the day's count, together under block_abort_signals() so
 * a kick can't split them. With require_funds the fee is taken only if it
 * is all there (pay_if_enough()), returning -1 and taking nothing
 * otherwise; without, pay() takes what is left should the money have gone
 * meanwhile. */
static int
mail_take_quota(int count, int cost, int chargeable, const char *desc,
                bool require_funds)
{
    sigset_t old_set;
    block_abort_signals(&old_set);
    int r = 0;
    if (cost > 0) {
        if (require_funds)
            r = pay_if_enough(cost, "%s (超額 %d 封)", desc, chargeable);
        else
            pay(cost, "%s (超額 %d 封)", desc, chargeable);
    }
    if (r >= 0)
        StatAddDailyMail(count);
    restore_abort_signals(&old_set);
    return r < 0 ? -1 : 0;
}

static int
mail_charge_quota(int count, const char *desc)
{
    if (count <= 0)
        return 0;

    int chargeable, cost = mail_quota_cost(count, &chargeable);
    // Only if it is all there, checked and taken in one atomic step: with
    // a check and then pay(), racing sessions could both pass on one
    // balance and send for a single fee.
    if (mail_take_quota(count, cost, chargeable, desc, true) < 0) {
        vmsgf("現金不足 (需 %d Ptt幣)，無法寄出信件！", cost);
        return -1;
    }
    return 0;
}

int
do_innersend(const char *userid, char *mfpath, const char *title, char *newtitle,
             const edit_quote_t *quote)
{
    char            _mfpath[PATHLEN];
    char            tmp_fpath[PATHLEN];
    int             oldstat = currstat;
    char            save_title[STRLEN];

    if (is_rejected(userid)) {
        vmsg("對方拒收");
        return MAILSEND_ERR_CANCEL;
    }

    if (!mfpath)
        mfpath = _mfpath;

    setutmpmode(SMAIL);

    // Not in the home: save_mailbox() takes home M.* files as mails to copy.
    STRLCPY(tmp_fpath, scratch_dir());
    if (stampfile(tmp_fpath, NULL) < 0) {
        verror(errno, MSG_WRITEFILE);
        setutmpmode(oldstat);
        return MAILSEND_ERR_CANCEL;
    }
    STRLCPY(save_title, title ? title : "");

    if (content_precheck(CONTENT_KIND_MAIL, userid)) {
        unlink(tmp_fpath);
        setutmpmode(oldstat);
        return MAILSEND_ERR_CANCEL;
    }
    if (quote)
        edit_quote_into(tmp_fpath, quote, EDITFLAG_ALLOWTITLE | EDITFLAG_KIND_SENDMAIL);
    content_set_context(CONTENT_KIND_MAIL, userid, 0, 1);
    int edit_ret = vedit2(tmp_fpath, YEA, save_title,
                          EDITFLAG_ALLOWTITLE | EDITFLAG_KIND_SENDMAIL);
    content_set_context(0, NULL, 0, 0);
    if (edit_ret == EDIT_ABORTED) {
        unlink(tmp_fpath);
        setutmpmode(oldstat);
        return MAILSEND_ERR_CANCEL;
    }

    if (strcasecmp(userid, cuser.userid) != 0) {
        if (mail_charge_quota(1, "超額寄信手續費") < 0) {
            unlink(tmp_fpath);
            setutmpmode(oldstat);
            return MAILSEND_ERR_CANCEL;
        }
    }

    if (newtitle) strlcpy(newtitle, save_title, STRLEN);

    MailSendResult ret = save_mailbox(cuser.userid, userid, save_title, NULL, tmp_fpath, 0, MAILSEND_FLAG_USER_CONTENT | MAILSEND_FLAG_ALLOW_FORWARD | MAILSEND_FLAG_CHECK_RECV_LIMIT, mfpath);
    unlink(tmp_fpath);
    setutmpmode(oldstat);
    return ret;
}

static char *
gen_auth_code(const char *prefix, char *buf, int length) {
    // prevent ambigious characters: oOlI
    const char *alphabets = "abcdefghjkmnpqrstuvwxyz";
    int i;

    if (!prefix)
        prefix = "";

    strlcpy(buf, prefix, length);
    buf[length-1] = 0;
    for (i = strlen(prefix); i < length - 1; i++)
        buf[i] = alphabets[arc4random_uniform(strlen(alphabets))];
    return buf;
}

////////////////////////////////////////////////////////////////////////
// User-interface procedures
int
setforward(void) {
    char            buf[PATHLEN], ip[50] = "", yn[4];
    FILE           *fp;
    const char *fn_forward_auth = ".secure/forward_auth",
               *fn_forward_auth_dir = ".secure";
    char auth_code[16] = "";
    time4_t auth_time = 0;
    const char *prefix = "va";

    if (!HasSendMailUserPerm())
	return DONOTHING;

    // There may be race condition but that's probably ok.
    setuserfile(buf, fn_forward_auth);
    if (dashs(buf) > 0) {
        // load forward auth
        fp = fopen(buf, "rt");
        auth_time = dasht4(buf);
        if (fp) {
            fgets(ip, sizeof(ip), fp);
            fgets(auth_code, sizeof(auth_code), fp);
            fclose(fp);
            chomp(ip);
            chomp(auth_code);
        } else {
            unlink(buf);
        }
    }

    // verify auth
    if (*ip && *auth_code) {
        char input[sizeof(auth_code)] = "";
        int hours = (int)(time4_diff(now, auth_time) / 3600);
        int min_hours = 24;

        if (hours < 0)
            hours = min_hours;

        vs_hdr("驗證自動轉寄");
        prints("\n轉寄信箱: %s\n", ip);


        if (hours < min_hours) {
            prints("離下次可重寄/更換信箱尚有 %d 小時\n", min_hours - hours);
        } else {
            outs("若想重寄/更換信箱請直接按 Enter\n");
        }

        if (getdata(5, 0, "請輸入上面轉寄信箱收到的的驗證碼: ", input,
                    sizeof(input), LCECHO) &&
            strcmp(auth_code, input) == 0) {
            outs(ANSI_COLOR(1;32) "確認驗證成功 " ANSI_RESET "\n");
            unlink(buf);
            // write auth!
            setuserfile(buf, FN_FORWARD);
            fp = fopen(buf, "wt");
            if (fp) {
                fputs(ip, fp);
                fclose(fp);
                prints("轉寄信箱已設定為 %s", ip);
            } else {
                outs(ANSI_COLOR(1;31) "系統異常 - 轉寄信箱設定失敗。" ANSI_RESET);
            }
            pressanykey();
            return FULLUPDATE;
        }

        // incorrect code.
        outs("驗證碼錯誤。\n");
        if (*input && !str_starts_with(input, prefix))
            prints("驗證碼應為 %s 開頭的字串。\n", prefix);

        // valid for at least one day.
        if (hours >= min_hours) {
            if (getdata(10, 0, "要重寄信箱或換信箱嗎? [y/N]", yn, sizeof(yn),
                        LCECHO) && yn[0] == 'y') {
                unlink(buf);
            } else {
                return FULLUPDATE;
            }
        } else {
            prints("請確認收到信件後再輸入驗證碼。\n"
                   "若超過 %d 小時仍未收到，"
                   "可於再次輸入錯誤驗證碼後選擇換信箱或重發。\n", min_hours);
            pressanykey();
            return FULLUPDATE;
        }
    }

    // create new one.
    vs_hdr("設定自動轉寄");
    outs(ANSI_COLOR(1;36) "\n\n"
	"由於許多使用者有意或無意的設定錯誤間接造成自動轉寄被惡意使用，\n"
	"本站基於安全性及防止廣告信的考量，自動轉寄有以下設定:\n"
        " - 寄件者一律改為設定自動轉寄者的 ID\n"
        " - 要先經過 Email 驗證\n"
        " - 不能設定為同站的其它使用者\n"
        "\n"
	"不便之處請多見諒\n"
	ANSI_RESET "\n");

    setuserfile(buf, FN_FORWARD);
    if ((fp = fopen(buf, "r"))) {
	_Static_assert(sizeof(ip) == 50, "the width below is sizeof(ip) - 1");
	fscanf(fp, "%49s", ip);
	fclose(fp);

    }
    chomp(ip);
    bool enabled = dashf(buf);
    prints("目前設定自動轉寄為: %s",
           enabled ? ip : ANSI_COLOR(1;31)"(關閉)" ANSI_RESET);
    getdata_buf(b_lines - 1, 0, "請輸入自動轉寄的Email (清空為停用): ",
		ip, sizeof(ip), DOECHO);
    strip_blank(ip, ip);

    if (!*ip) {
        if (!enabled) {
            vmsg("設定未變更!");
            return FULLUPDATE;
        }
        getdata(b_lines, 0, "確定要停用自動轉寄嗎? [y/N]: ",
                yn, sizeof(yn), LCECHO);
        if (*yn != 'y') {
            vmsg("設定未變更!");
            return FULLUPDATE;
        }
        unlink(buf);
        vmsg("已停用自動轉寄!");
        return FULLUPDATE;
    }

    if (strcasestr(ip, str_mail_address) ||
        strchr(ip, '@') == NULL) {
        vmsg("禁止自動轉寄給站內其它使用者");
        return FULLUPDATE;
    }

    if (invalidaddr(ip)) {
        vmsg("Email 輸入錯誤");
        return FULLUPDATE;
    }

    getdata(b_lines, 0, "要寄出驗證信到此信箱嗎? [y/N]: ",
            yn, sizeof(yn), LCECHO);
    if (*yn != 'y') {
        vmsg("設定未變更!");
        return FULLUPDATE;
    }

    // The current setting is kept until the new address is verified.
    char authtemp[PATHLEN];
    setuserfile(buf, fn_forward_auth_dir);
    Mkdir(buf);
    setuserfile(buf, fn_forward_auth);
    fp = fopen(buf, "wt");
    if (!fp) {
        vmsg("系統錯誤 - 無法設定自動轉信。");
        return FULLUPDATE;
    }
    gen_auth_code(prefix, auth_code, sizeof(auth_code));
    STRLCPY(authtemp, buf);
    STRLCAT(authtemp, ".tmp");
    fprintf(fp, "%s\n%s\n", ip, auth_code);
    fclose(fp);
    fp = fopen(authtemp, "wt");
    if (!fp) {
        unlink(buf);
        vmsg("系統錯誤 - 無法送出確認信。");
        return FULLUPDATE;
    }
    SNPRINTF(buf, BBSNAME " 自動轉寄確認 (%s)",
             cuser.userid);
    fprintf(fp,
            BBSNAME " 自動轉寄確認\n\n"
            "使用者 %s 要求自動轉寄至此信箱 %s\n"
            "若這不是您的帳號，請直接刪除此信件。\n"
            "若確定要開啟自動轉寄，"
            "請輸入下行 %s 開頭的驗證碼到自動轉寄設定:\n"
            " %s\n", cuser.userid, ip, prefix, auth_code);
    fclose(fp);
    if (bsmtp(authtemp, buf, ip, cuser.userid) < 0) {
        unlink(authtemp);
        // Not sent, so there is nothing to verify.
        setuserfile(authtemp, fn_forward_auth);
        unlink(authtemp);
        vmsg("系統錯誤 - 無法送出確認信。");
        return FULLUPDATE;
    }
    unlink(authtemp);
    vs_hdr("確認信件已寄出");
    prints("\n\n"
         ANSI_COLOR(1;33)
         "為確認 Email 的正確性，系統已寄出一份含驗證碼的確認信，\n"
         "標題為: %s\n"
         "新的轉寄信箱在完成確認前不會啟用%s。\n" ANSI_RESET
         "請在收到該信件後再次進入設定轉寄信箱並輸入驗證碼。\n", buf,
         enabled ? "，目前的設定維持不變" : "");
    pressanykey();
    return FULLUPDATE;
}

int
toggle_showmail_mode(void)
{
    showmail_mode ++;
    showmail_mode %= SHOWMAIL_RANGE;
    return FULLUPDATE;
}

int
built_mail_index(void)
{
    char            genbuf[128];

    move(b_lines - 4, 0); clrtobot();
    outs("本功能只在信箱檔毀損時使用，" ANSI_COLOR(1;33) "無法" ANSI_RESET "救回被刪除的信件。\n"
	 "除非您清楚這個功能的作用，否則" ANSI_COLOR(1;33) "請不要使用" ANSI_RESET "。\n"
	 "警告：任意的使用將導致" ANSI_COLOR(1;33) "不可預期的結果" ANSI_RESET "！\n");
    getdata(b_lines - 1, 0,
	    "確定重建信箱?(y/N)", genbuf, 3,
	    LCECHO);
    if (genbuf[0] != 'y')
	return FULLUPDATE;

    move(b_lines - 1, 0); clrtobot();
    outs("重建中，請稍後...");
    refresh();
    bof_bbs_rebuild_mailbox(bof_me_mail(), cuser.userid);
    vmsg("處理完畢");
    return FULLUPDATE;
}

int
mail_muser(userec_t muser, const char *title, const char *filename)
{
    return save_mailbox(cuser.userid, muser.userid, title, NULL, filename, 0, MAILSEND_FLAG_ALLOW_FORWARD, NULL);
}

bool
HasSendMailUserPerm(void)
{
    return user_can_now(BOF_CAN_CREATE_PRIVATE_MESSAGE, 0, NULL);
}

static bool
HasSendGroupMailUserPerm(void)
{
    return user_can_now(BOF_CAN_CREATE_GROUP_PRIVATE_MESSAGE, 0, NULL);
}

int
chkmailbox(void)
{
    switch (chk_cuser_mailbox_limit()) {
	case MAILBOX_LIMIT_RECV:
	case MAILBOX_LIMIT_TIDY:
	    bell();
	case MAILBOX_LIMIT_WARN:
	    bell();
	    vmsgf("您保存信件數目 %d 超出上限 %d, 請整理", mailkeep, mailmaxkeep);
	    return mailkeep;

	default:
	    return 0;
    }
}

int
chkmailbox_tidy_limit() {
    if (chk_cuser_mailbox_limit() >= MAILBOX_LIMIT_TIDY) {
        vmsgf("您保存信件數目 %d 遠超出上限 %d, 請整理", mailkeep, mailmaxkeep);
        return 1;
    }
    return 0;
}

// Asks whether to keep a copy of the mail sent, telling first how it was
// sent.
static int EXCLUDES_ABORT_BLOCK
hold_mail_prompt(const char *fpath, const char *receiver, const char *title,
                 const char *sent)
{
    char            buf[4];

    getdata(b_lines - 1, 0, TEMPFORMAT(STRLEN, "%s，是否自存底稿(Y/N)？[%c] ",
	    sent, HasUserFlag(UF_DEFBACKUP) ? 'Y' : 'N'),
	    buf, sizeof(buf), LCECHO);

    if (TOBACKUP(buf[0])) {
	mail_save_memo(fpath, receiver, cuser.userid, title);
	return 1;
    }
    return 0;
}

int
hold_mail(const char *fpath, const char *receiver, const char *title)
{
    return hold_mail_prompt(fpath, receiver, title, "已順利寄出");
}

int
mail_ui_send(const char *userid, const char *title, const edit_quote_t *quote)
{
    char            fpath[PATHLEN];
    int             ret;
    char            save_title[STRLEN];

    STATINC(STAT_DOSEND);
    // Before editing: refuse recipients that cannot receive it.
    int r = mail_check_recipient(userid);
    switch (r) {
    case MAILSEND_OK:
	break;
    case MAILSEND_ERR_NOUSER:
    case MAILSEND_ERR_QUOTA:
	return r;
    default:
	return MAILSEND_ERR_NOPERM;
    }
    // Before paying and the title: the recipient may reject the sender.
    if (is_rejected(userid))
	return MAILSEND_ERR_REJECTED;
    if (strcasecmp(userid, cuser.userid) != 0 && !mail_precheck_quota(1, NULL, NULL))
	return MAILSEND_ERR_CANCEL;

    /* process title */
    if (title)
	STRLCPY(save_title, title);
    else {
	char tmp_title[STRLEN-20];
	getdata(2, 0, "主題：", tmp_title, sizeof(tmp_title), DOECHO);
	STRLCPY(save_title, tmp_title);
    }

    ret = do_innersend(userid, fpath, save_title, save_title, quote);
    if (ret == 0) { // success
	if (hold_mail(fpath, userid, save_title))
	    ret = 1;
    }

    clear();
    return ret;
}

// mail_ui_send() for an address out of the site (a reply to a mail from the
// Internet): edited in tmp/, confirmed, then given to mailer.svc.
static int
mail_ui_send_internet(const char *address, const char *title,
		      const edit_quote_t *quote)
{
    char            fpath[PATHLEN];
    char            save_title[STRLEN];
    int             ret;

    STATINC(STAT_DOSEND);
    if (!site_can_forward_to(address))
	return MAILSEND_ERR_NOPERM;
    if (content_precheck(CONTENT_KIND_MAIL, NULL))
	return MAILSEND_ERR_CANCEL;

    STRLCPY(save_title, title ? title : "");
    setutmpmode(SMAIL);
    STRLCPY(fpath, scratch_dir());
    if (stampfile(fpath, NULL) < 0) {
	verror(errno, MSG_WRITEFILE);
	return MAILSEND_ERR_CANCEL;
    }
    if (quote)
	edit_quote_into(fpath, quote, EDITFLAG_ALLOWTITLE | EDITFLAG_KIND_SENDMAIL);
    if (vedit2(fpath, NA, save_title,
	       EDITFLAG_ALLOWTITLE | EDITFLAG_KIND_SENDMAIL) == EDIT_ABORTED) {
	unlink(fpath);
	clear();
	return MAILSEND_ERR_CANCEL;
    }
    clear();
    prints("信件即將寄給 %s\n標題為：%s\n確定要寄出嗎? (Y/N) [Y]",
	   address, save_title);
    switch (vkey()) {
    case 'N':
    case 'n':
	ret = MAILSEND_ERR_CANCEL;
	break;
    default:
	outs("Y\n請稍候, 信件傳遞中...\n");
	LOG_IF(LOG_CONF_INTERNETMAIL,
	       log_filef("log/internet_mail.log", "[%s] %s -> %s: %s\n",
			 __FUNCTION__, cuser.userid, address, save_title));
	ret = bsmtp(fpath, save_title, address, NULL);
	if (ret == MAILSEND_OK && hold_mail(fpath, address, save_title))
	    ret = 1;
	break;
    }
    unlink(fpath);
    clear();
    return ret;
}

// Shows the result of mail_ui_send() to userid at the bottom, where it is
// not overwritten by the prompt to continue.
static void
mail_ui_send_result(int ret, const char *userid)
{
    switch (ret) {
    case 0:
    case 1:
	vmsg("信件已寄出");
	break;
    case MAILSEND_ERR_NOUSER:
	vmsg(ERR_UID);
	break;
    case MAILSEND_ERR_CANCEL:
	vmsg(MSG_CANCEL);
	break;
    default:
	if (mailsend_strerror(ret))
	    vmsgf("使用者 [%s] %s", userid, mailsend_strerror(ret));
	else
	    pressanykey();
	break;
    }
}

void
my_send(const char *uident)
{
    mail_ui_send_result(mail_ui_send(uident, NULL, NULL), uident);
}

int
m_send(void)
{
    // in-site mail
    char uident[IDLEN+1];

    vs_hdr("站內寄信");
    usercomplete(MSG_UID, uident);
    showplans(uident);
    if (uident[0])
    {
	int ret = mail_ui_send(uident, NULL, NULL);
	mail_ui_send_result(ret, uident);
	if (ret == 1 || strcasecmp(uident, cuser.userid) == 0)
	    return DIRCHANGED;
	return FULLUPDATE;
    }
    return DIRCHANGED;
}

// Why someone gets no group mail, by the name of the error.
static const char *
group_mail_problem(const char *error)
{
    if (strcmp(error, "couldnt_find_person") == 0)
        return "無效";
    if (strcmp(error, "bbs_recipient_rejected") == 0)
        return "拒收";
    if (strcmp(error, "bbs_mailbox_full") == 0)
        return MSG_MAILBOX_FULL;
    return "無法收信";
}

// The recipients that bof.svc has something against, to free(); NULL if it
// cannot tell.
static bofsvc_bad_recipient_t *
check_group_mail(const struct Vector *names, bofsvc_group_mail_check_t *c)
{
    const int n = Vector_length(names);
    const char **ids = calloc(n, sizeof(*ids));
    bofsvc_bad_recipient_t *bad = calloc(n, sizeof(*bad));

    if (!ids || !bad)
        goto fail;
    for (int i = 0; i < n; i++)
        ids[i] = Vector_get(names, i);
    if (bofsvc_check_group_mail(cuser.userid, fromhost, ids, n, c, bad) < 0)
        goto fail;
    free(ids);
    return bad;
fail:
    free(ids);
    free(bad);
    return NULL;
}

static const char *
group_mail_check_one(const char *uid)
{
    bofsvc_group_mail_check_t c;
    bofsvc_bad_recipient_t bad;

    if (bofsvc_check_group_mail(cuser.userid, fromhost, &uid, 1, &c, &bad) < 0)
        return "暫時無法檢查";
    return c.nbad ? group_mail_problem(bad.error) : NULL;
}

// Takes those who cannot get it off the list, and tells. Returns whether the
// list was good, with its price in ctx.
static bool
group_mail_check_all(struct Vector *names, void *ctx)
{
    bofsvc_group_mail_check_t *c = ctx;
    bofsvc_bad_recipient_t *bad;
    int col = 0;

    if (!Vector_length(names))
        return true;
    if (!(bad = check_group_mail(names, c))) {
        vmsg(MSG_ACCESS_DOWN);
        return false;
    }
    if (c->nbad)
        outs("下列 ID 無法加入，已自名單移除；請重新確認名單。\n\n");
    for (int i = 0; i < c->nbad; i++) {
        char buf[STRLEN];
        SNPRINTF(buf, "%s(%s) ", bad[i].name, group_mail_problem(bad[i].error));
        if (col + (int)strlen(buf) >= t_columns) {
            outs("\n");
            col = 0;
        }
        outs(buf);
        col += strlen(buf);
        Vector_remove(names, bad[i].name);
    }
    free(bad);
    if (c->nbad)
        pressanykey();
    return !c->nbad;
}

static bool
confirm_group_mail_cost(const bofsvc_group_mail_check_t *c, int count)
{
    char ans[4], prompt[128];

    if (!c->cost)
        return true;
    if (!c->can_afford) {
        vmsgf("今日免費額度剩 %d 封，寄 %d 人(超額 %d 封)需 %d Ptt幣，現金不足！",
              c->free, count, c->chargeable, c->cost);
        return false;
    }
    SNPRINTF(prompt, "今日免費剩 %d 封，寄 %d 人(超額 %d 封)需 %d Ptt幣，確定繼續？[y/N] ",
             c->free, count, c->chargeable, c->cost);
    getdata(b_lines - 1, 0, prompt, ans, sizeof(ans), LCECHO);
    return ans[0] == 'y';
}

// Lists the failures that are (or are not) in doubt; how many they are.
static int
show_group_mail_failures(const bofsvc_bad_recipient_t *failed, int n,
                         bool in_doubt, const char *what)
{
    struct Vector names;
    char msg[STRLEN];
    int count;

    Vector_init(&names, IDLEN + 1);
    for (int i = 0; i < n; i++)
        if ((strcmp(failed[i].error, BOFSVC_ERR_UNAVAILABLE) == 0) == in_doubt)
            Vector_add(&names, failed[i].name);
    if ((count = Vector_length(&names))) {
        SNPRINTF(msg, "下列 %d 人%s：", count, what);
        clear();
        ShowVector(&names, 1, 0, msg, 0);
        pressanykey();
    }
    Vector_delete(&names);
    return count;
}

// Sends the file fpath to names, and asks whether to keep a copy.
static void
send_group_mail(const struct Vector *names, const char *title, const char *fpath)
{
    const int n = Vector_length(names);
    const char **ids = calloc(n, sizeof(*ids));
    bofsvc_bad_recipient_t *failed = calloc(n, sizeof(*failed));
    size_t len = 0;
    // A request of bof.svc has at most 4 MiB, in UTF-8.
    char *body = read_text_file(fpath, 2 << 20, &len);
    int sent = 0, nfailed = 0, doubt = 0;
    sigset_t old_set;

    if (!ids || !failed || !body) {
        vmsg("無法讀取信件內容，未寄出。");
        goto done;
    }
    for (int i = 0; i < n; i++)
        ids[i] = Vector_get(names, i);
    outmsg("寄送中，請稍候...");
    refresh();
    // A kick must not stop it halfway.
    block_abort_signals(&old_set);
    sent = bofsvc_send_group_mail(cuser.userid, fromhost, ids, n, title, body,
                                  len, failed, &nfailed);
    restore_abort_signals(&old_set);
    reload_money();

    if (strcmp(bofsvc_last_error(), "bbs_insufficient_money") == 0)
        vmsg("現金不足，未能全部寄出！");
    show_group_mail_failures(failed, nfailed, false, "未寄出");
    doubt = show_group_mail_failures(failed, nfailed, true,
        "不確定是否寄出 (系統沒有回應)，請勿直接重寄");
    if (!nfailed)
        hold_mail(fpath, NULL, title);
    else if (sent || doubt)
        hold_mail_prompt(fpath, NULL, title, sent ? "已寄出 (部分失敗)" :
                         "不確定是否寄出");
    else
        vmsg("信件全部未寄出");
done:
    free(ids);
    free(failed);
    free(body);
}

/* 群組寄信、回信 : multi_send, (multi_)reply */
static void
multi_send(const char *title, const edit_quote_t *quote)
{
    FILE           *fp;
    char            fpath[TTLEN], *ptr;
    int             recipient, listing;
    char            genbuf[PATHLEN];
    struct Vector   namelist;
    int             i;

    Vector_init(&namelist, IDLEN+1);
    listing = recipient = 0;
    if (quote) {
	Vector_add(&namelist, quote->author);
	recipient = 1;
	fp = fopen(quote->file, "r");
	assert(fp);
	while (fgets(genbuf, sizeof(genbuf), fp)) {
	    if (!IS_POST_MARK(genbuf)) {
		if (listing)
		    break;
	    } else {
		if (listing) {
		    char *strtok_pos;
		    ptr = genbuf + LEN_POST_MARK;
		    for (ptr = strtok_r(ptr, " \n\r", &strtok_pos);
			    ptr;
			    ptr = strtok_r(NULL, " \n\r", &strtok_pos)) {
			if (Vector_length(&namelist) < MAX_MULTILIST &&
			    searchuser(ptr, ptr) && Vector_search(&namelist, ptr) < 0 &&
			    strcmp(cuser.userid, ptr)) {
			    Vector_add(&namelist, ptr);
			    recipient++;
			}
		    }
		} else if (!strncmp(genbuf + 3, "[通告]", 6))
		    listing = 1;
	    }
	}
	fclose(fp);
	ShowVector(&namelist, 3, 0, msg_cc, 0);
        if (!listing) {
            vs_hdr2("群組回信", "信件格式錯誤");
            outs("\n注意，由於發信人的不當編輯，"
                 "此封信件格式有誤，已遺失原通告名單資訊。\n"
                 "你只能手動建立回信名單。");
            pressanykey();
        }
    }
    bofsvc_group_mail_check_t check = { 0 };
    const multi_user_check_t by_svc = { group_mail_check_one,
                                        group_mail_check_all, &check };
    multi_user_list(&namelist, &recipient, "群組寄信名單", msg_cc, 0, &by_svc);
    move(1, 0);
    clrtobot();

    if (recipient) {
	if (!confirm_group_mail_cost(&check, Vector_length(&namelist))) {
	    Vector_delete(&namelist);
	    vmsg(MSG_CANCEL);
	    return;
	}
	char save_title[STRLEN];
	setutmpmode(SMAIL);
	if (title)
	    do_reply_title(2, title, str_reply, save_title, sizeof(save_title));
	else {
	    getdata(2, 0, "主題：", fpath, sizeof(fpath), DOECHO);
	    SNPRINTF(save_title, "[通告] %s", fpath);
	}

	setuserfile(fpath, fn_notes);

        // TODO we should not let user edit this stupid list.
	if ((fp = fopen(fpath, "w"))) {
	    fprintf(fp, STR_POST_MARK "[通告] 共 %d 人收件", recipient);
	    listing = 80;

	    for (i = 0; i < Vector_length(&namelist); i++) {
		const char *p = Vector_get(&namelist, i);
		recipient = strlen(p) + 1;
		if (listing + recipient > 75) {
		    listing = recipient;
		    fprintf(fp, "\n" STR_REF_MARK);
		} else
		    listing += recipient;

		fprintf(fp, " %s", p);
	    }
	    memset(genbuf, '-', 75);
	    genbuf[75] = '\0';
	    fprintf(fp, "\n%s\n\n", genbuf);
	    fclose(fp);
	}

	if (content_precheck(CONTENT_KIND_MAIL, NULL)) {
	    unlink(fpath);
	    Vector_delete(&namelist);
	    return;
	}
	if (quote)
	    edit_quote_into(fpath, quote, EDITFLAG_ALLOWTITLE | EDITFLAG_KIND_SENDMAIL);
	content_set_context(CONTENT_KIND_MAIL,
			    Vector_length(&namelist) ?
			    Vector_get(&namelist, 0) : NULL,
			    CONTENT_F_MULTI, Vector_length(&namelist));
	int edit_ret = vedit2(fpath, YEA, save_title,
			      EDITFLAG_ALLOWTITLE | EDITFLAG_KIND_SENDMAIL);
	content_set_context(0, NULL, 0, 0);
	if (edit_ret == EDIT_ABORTED) {
	    unlink(fpath);
	    Vector_delete(&namelist);
	    vmsg(MSG_CANCEL);
	    return;
	}

	send_group_mail(&namelist, save_title, fpath);
	unlink(fpath);
	Vector_delete(&namelist);
    } else {
	Vector_delete(&namelist);
	vmsg(MSG_CANCEL);
    }
}

static int
mailbox_reply(int ent, fileheader_t * fhdr, const char *direct)
{
    int use_multi = 0;

    if (!fhdr || !fhdr->filename[0])
	return DONOTHING;

    // Use group-reply or single-reply?
    // Group reply needs the same permission as mail_list.
    if ((fhdr->filemode & FILE_MULTI) && HasSendGroupMailUserPerm()) {
        char ans[3] = "";
        vs_hdr("群組信件");
        do {
            getdata(2, 0, "請問要回信給原發信者(r)"
                    "還是全部的人(a)，或離開(q) [r/a/q]? ",
                    ans, sizeof(ans), LCECHO);
        } while (ans[0] != 'r' && ans[0] != 'a' && ans[0] != 'q');

        switch(ans[0]) {
            case 'r':
                use_multi = 0;
                break;
            case 'a':
                use_multi = 1;
                break;
            default:
                return FULLUPDATE;
        }
    }

    if (!use_multi)
	return mail_reply(ent, fhdr, direct);

    char qfile[PATHLEN];
    if (mail_file(NULL, fhdr, qfile, sizeof(qfile)) < 0 || !dashf(qfile)) {
	vmsg("原信件已消失。");
    } else {
	const edit_quote_t q = { qfile, fhdr->owner };
	multi_send(fhdr->title, &q);
    }
    return FULLUPDATE;
}

int
mail_list(void)
{
    if (!HasSendGroupMailUserPerm())
        return DONOTHING;

    vs_hdr("群組作業");
    multi_send(NULL, NULL);
    return 0;
}

static int
get_account_sysop(struct Vector *namelist)
{
    FILE *fp;
    if ( (fp = fopen(FN_MAIL_ACCOUNT_SYSOP, "r")) != NULL) {
        char line[STRLEN+1];
        while(fgets(line, sizeof(line), fp)) {
            char userid[IDLEN+1];

            chomp(line);
            if (is_validuserid(line) && searchuser(line, userid))
                Vector_add(namelist, line);
        }
        fclose(fp);
        return 0;
    } else
        return -1;
}

static int
show_mail_account_sysop_desc(void)
{
    if (more(FN_MAIL_ACCOUNT_SYSOP_DESC, YEA) < 0)
	return 0;

    char yn[2];
    getdata(b_lines, 0, "請問您是否閱讀以上說明? [y/N]: ", yn, sizeof(yn),
	    LCECHO);
    if (yn[0] == 'y')
	return 0;
    return -1;
}

int
mail_account_sysop(void)
{
    // send mail to account sysop
    int             i;
    char            fpath[TTLEN];
    int             oldstat = currstat;
    char            save_title[STRLEN];
    char            tmp_title[STRLEN-20];
    struct          Vector namelist;

    Vector_init(&namelist, IDLEN+1);

    if (get_account_sysop(&namelist) == -1)
    {
        vmsg("讀取收件人名單失敗，請向 " BN_BUGREPORT " 回報");
        Vector_delete(&namelist);
        return DIRCHANGED;
    }

    if (Vector_length(&namelist) == 0)
    {
        vmsg("無有效收件人名單，請向 " BN_BUGREPORT " 回報");
        Vector_delete(&namelist);
        return DIRCHANGED;
    }

    if (show_mail_account_sysop_desc() < 0)
	return DIRCHANGED;
    clear();
    vs_hdr("寄信給帳號站長");
    getdata(2, 0, "主題:", tmp_title, sizeof(tmp_title), DOECHO);
    STRLCPY(save_title, tmp_title);
    if (!save_title[0])
    {
	vmsg("取消。");
	return DIRCHANGED;
    }

    setutmpmode(SMAIL);

    setuserfile(fpath, fn_notes);
    // multi_send() leaves its copy of the same file behind if the session
    // ends at its prompts; start from an empty one.
    unlink(fpath);

    if (vedit2(fpath, YEA, save_title,
                EDITFLAG_ALLOWTITLE | EDITFLAG_KIND_SENDMAIL) == EDIT_ABORTED)
    {
        unlink(fpath);
        setutmpmode(oldstat);
        vmsg(MSG_CANCEL);
        Vector_delete(&namelist);
        return DIRCHANGED;
    }

    int nfailed = 0, nsent;
    for (i = 0; i < Vector_length(&namelist); i++) {
        const char *userid = Vector_get(&namelist, i);
        if (save_mailbox(cuser.userid, userid, save_title, NULL, fpath, FILE_MULTI, MAILSEND_FLAG_ALLOW_FORWARD, NULL) != MAILSEND_OK)
            nfailed++;
    }
    nsent = Vector_length(&namelist) - nfailed;
    Vector_delete(&namelist);

    // One message for all failures, not one key press each.
    int memo_saved = 0;
    if (!nsent) {
        vmsg("信件無法寄出，請向 " BN_BUGREPORT " 回報");
    } else {
        if (nfailed)
            vmsgf("有 %d 位帳號站長無法收信，已寄給其他 %d 位",
                  nfailed, nsent);
        memo_saved = hold_mail_prompt(fpath, NULL, save_title,
                                      nfailed ? "已寄出 (部分失敗)" :
                                      "已順利寄出");
    }
    unlink(fpath);

    setutmpmode(oldstat);

    if (memo_saved)
        return DIRCHANGED;
    return FULLUPDATE;
}


// The weekly limit of home backups, kept in .zipped_home. Returns 0 when a
// backup is allowed now; otherwise says when the next one is and returns -1.
static int
zipped_home_check(void)
{
    char tagname[PATHLEN];
    time4_t last_tag;

    setuserfile(tagname, ".zipped_home");
    last_tag = dasht4(tagname);
    if (time4_is_valid(last_tag) && time4_days_elapsed(now, last_tag) < 7 &&
        !HasUserPerm(PERM_SYSOP)) {
        vmsgf("每週僅可備份一次，離下次還有 %d 天。",
              7 - time4_days_elapsed(now, last_tag));
        return -1;
    }
    return 0;
}

// Records a backup in .zipped_home before it goes to mailer.svc, which packs
// it even if this session is killed once it is sent. Returns the mtime the
// record had before, for zipped_home_unmark().
static time4_t
zipped_home_mark(const char *rcpt)
{
    char tagname[PATHLEN];
    time4_t last;

    setuserfile(tagname, ".zipped_home");
    last = dasht4(tagname);
    log_filef(tagname, "%s %s\n", Cdatelite4(&now), rcpt);
    rotate_text_logfile(tagname, SZ_RECENTLOGIN, 0.2);
    return last;
}

// Gives the week back when mailer.svc did not take the backup: the limit goes
// by the mtime of .zipped_home, so put back the one it had before the mark
// (0, which the check takes as no backup, if there was no file).
static void
zipped_home_unmark(time4_t last)
{
    char tagname[PATHLEN];
    struct timespec ts[2] = {
        { 0, UTIME_OMIT },
        { time4_to_time(last), 0 },
    };

    setuserfile(tagname, ".zipped_home");
    utimensat(AT_FDCWD, tagname, ts, 0);
}

int
mail_mbox(void)
{
    fileheader_t fhdr;
    char hpath[PATHLEN];

    if (zipped_home_check() < 0)
        return 0;

    sethomepath(hpath, cuser.userid);
    SNPRINTF(fhdr.title, "%s 私人資料", cuser.userid);
    int r = doforward(hpath, &fhdr, 'Z');
    if (r == 0)
        vmsg("已排入打包，完成後會寄給您；若無法寄出會以站內信通知。");
    else if (forward_result_msg(r))
        vmsg(forward_result_msg(r));
    return 0;
}

static int
m_internet_forward(int ent GCC_UNUSED, fileheader_t * fhdr, const char *direct)
{
    forward_file(fhdr, direct);
    return FULLUPDATE;
}

static int
m_forward(int ent GCC_UNUSED, fileheader_t * fhdr, const char *direct GCC_UNUSED)
{
    char            uid[STRLEN];
    char save_title[STRLEN];
    char qfile[PATHLEN];
    const edit_quote_t q = { qfile, fhdr->owner };

    vs_hdr("轉達信件");
    usercomplete(MSG_UID, uid);
    if (uid[0] == '\0')
	return FULLUPDATE;

    if (mail_file(NULL, fhdr, qfile, sizeof(qfile)) < 0) {
	vmsg("原信件已消失。");
	return FULLUPDATE;
    }
    SNPRINTF(save_title, "%.64s (fwd)", fhdr->title);
    move(1, 0);
    clrtobot();
    prints("轉信給: %s\n標  題: %s\n", uid, save_title);
    showplans(uid);

    int mail_ret = mail_ui_send(uid, save_title, &q);
    mail_ui_send_result(mail_ret, uid);
    if (mail_ret == 1 || strcasecmp(uid, cuser.userid) == 0)
	return DIRCHANGED;
    return FULLUPDATE;
}

// The file of fh in direct (a directory) to forward into path: a post of
// the board being read through bof (its backend may keep it elsewhere),
// anything else (a mail, the digest) as it is. "" if bof cannot give it.
static void
forward_source(const char *direct, const fileheader_t *fh, char *path,
               size_t sz)
{
    char bpath[PATHLEN], dirfile[PATHLEN];

    if (currstat != RMAIL && currboard[0]) {
        setbpath(bpath, currboard);
        if (strcmp(direct, bpath) == 0) {
            snprintf(dirfile, sizeof(dirfile), "%s/%s", direct, FN_DIR);
            bof_post_ref_t ref = {
                .community = currboard, .bbs_dir = dirfile, .bbs_header = BOF_POST(fh),
            };
            if (bof_bbs_get_post_file(&ref, path, sz) != BOF_OK)
                *path = '\0';
            return;
        }
    }
    if (currstat == RMAIL) {
        if (mail_file(direct, fh, path, sz) < 0)
            *path = '\0';
        return;
    }
    snprintf(path, sz, "%s/%s", direct, fh->filename);
}

// Reports a forward of fh to address to the activity service. A local
// mailbox that auto-forwards (FN_FORWARD) is reported with its forward address
// (ACTIVITY_FWD_OWN or ACTIVITY_FWD_OTHER), so forwarding to a mailbox does
// not get around the limits. Returns 0 if the forward is denied, with why in
// `msg` ("" if not told).
static int
report_forward(const char *direct, const fileheader_t *fh,
               const char *address, char *msg, size_t msgsz)
{
    char uid[IDLEN + 1] = "", fwd[64] = "", fpath[PATHLEN];
    const char *rcpt = address, *via = NULL;
    int kind = ACTIVITY_FWD_INTERNET;
    int bid = (currstat != RMAIL && currboard[0] && currbid > 0) ? currbid : 0;

    if (parse_mail_address(address, uid, sizeof(uid))) {
	FILE *fp;

	kind = ACTIVITY_FWD_LOCAL;
	rcpt = uid;
	if (is_validuserid(uid) && searchuser(uid, uid) > 0) {
	    sethomefile(fpath, uid, FN_FORWARD);
	    if ((fp = fopen(fpath, "r")) != NULL) {
		if (fscanf(fp, "%63s", fwd) != 1)
		    fwd[0] = '\0';
		fclose(fp);
	    }
	    if (strchr(fwd, '@') && !is_local_mail_address(fwd)) {
		kind = strcasecmp(uid, cuser.userid) == 0 ? ACTIVITY_FWD_OWN :
		       ACTIVITY_FWD_OTHER;
		rcpt = fwd;
		via = uid;
	    }
	}
    }
    forward_source(direct, fh, fpath, sizeof(fpath));
    return !activity_forward(cuser.userid, cuser.firstlogin, fromhost,
                             get_client_code(),
                             HasUserPerm(ACTIVITY_EXEMPT_PERMS), bid,
                             fh->filename, kind, rcpt, via,
                             dasht(fpath), msg, msgsz);
}

// Messages of MailSendResult errors, indexed by -result.
static const char * const mailsend_err_msg[] = {
    [-MAILSEND_ERR_PARAM]    = "系統錯誤",
    [-MAILSEND_ERR_NOUSER]   = "沒有這個使用者",
    [-MAILSEND_ERR_NOPERM]   = "無法收信",
    [-MAILSEND_ERR_QUOTA]    = MSG_MAILBOX_FULL "，無法收信",
    [-MAILSEND_ERR_REJECTED] = "拒收您的信件",
    [-MAILSEND_ERR_CANCEL]   = MSG_CANCEL,
};

const char *
mailsend_strerror(int result)
{
    if (result >= 0 || -result >= (int)ARRAY_SIZE(mailsend_err_msg))
        return NULL;
    return mailsend_err_msg[-result];
}

const char *
forward_result_msg(int result)
{
    switch (result) {
    case MAILSEND_OK:
        return MSG_FWD_OK;
    case MAILSEND_ERR_PARAM:
        return MSG_FWD_ERR1;
    case MAILSEND_ERR_NOUSER:   // also a bad address
        return IS_ENABLED(CONFIG_DEBUG_FWDADDRERR) ? NULL : MSG_FWD_ERR2;
    case MAILSEND_ERR_QUOTA:
        return MSG_FWD_ERR4;
    default:                    // cancelled; the reason was shown
        return NULL;
    }
}

int
doforward(const char *direct, const fileheader_t * fh, int mode)
{
    static char     address[STRLEN] = "";
    char            fname[PATHLEN];
    int             return_no;
    const char      *hostaddr;

    if (!address[0] && strcasecmp(cuser.email, "x") != 0)
     	STRLCPY(address, cuser.email);

    trim(address);

    // if user has address and not the default 'x' (no-email)...
    if (address[0]) {
	// Only the registered address is the default: the one used last time
	// may be someone else's.
	bool is_own = strcasecmp(address, cuser.email) == 0;
	getdata(b_lines, 0, TEMPFORMAT(STRLEN, is_own ?
		    "確定轉寄給 [%s] 嗎(Y/N/Q)？[Y] " :
		    "確定轉寄給 [%s] 嗎(y/N/q)？[N] ", address),
		fname, 3, LCECHO);

	if (fname[0] == 'q') {
	    vmsg("取消轉寄");
	    return 1;
	}
	if (fname[0] == 'n' || (!is_own && fname[0] != 'y')) {
	    address[0] = '\0';
	    move(b_lines, 0); clrtoeol();
	}
    }
    if (!address[0]) {
	for (;;) {
	    getdata(b_lines - 1, 0, "請輸入轉寄地址：", fname, 60, DOECHO);
	    if (fname[0]) {
		if (strchr(fname, '.'))
		    STRLCPY(address, fname);
		else
		    SNPRINTF(address, "%s.bbs@%s", fname, MYHOSTNAME);
	    } else {
		vmsg("取消轉寄");
		return 1;
	    }
	    if (mode != 'Z' || !strstr(address, MYHOSTNAME))
		break;
	    vmsg("不可使用 BBS 信箱，請重新輸入");
	}
    }
    if (mode == 'Z') {
        if (strstr(address, MYHOSTNAME) ||
            strstr(address, ".brd@")  ||
            strstr(address, "@bs2.to")  ||
            strstr(address, ".bbs@")) {
            vmsg("不可使用 BBS 信箱。");
            return 1;
        }
    }
    // XXX bug: if user has already provided mail address...
    /* according to our experiment, many users leave blanks */
    trim(address);
    if (invalidaddr(address))
	return -2;

    // decide if address is internet mail
    hostaddr = strchr(address, '@');
    if (hostaddr && strcasecmp(hostaddr + 1, MYHOSTNAME) == 0)
        hostaddr = NULL;

    if (hostaddr && !site_can_forward_to(address))
	return 0;

    /* 追蹤使用者 */
    if (HasUserPerm(PERM_LOGUSER))
	log_user("mailforward to %s ",address);

    // 處理站內黑名單
    do {
	char xid[IDLEN+1], *dot;

	STRLCPY(xid, address);
	dot = strchr(xid, '.');
	if (dot) *dot = 0;
	dot = strcasestr(address, ".bbs@");

	if (dot) {
	    if (strcasecmp(strchr(dot, '@')+1, MYHOSTNAME) != 0)
		break;
	} else {
	    // accept only local name
	    if (strchr(address, '@'))
		break;
	}

	// now the xid holds local name
	if (!is_validuserid(xid) ||
	    searchuser(xid, xid) <= 0)
	{
	    vmsg("找不到此使用者 ID。");
	    return 1;
	}

	// some stupid users set self as rejects.
	if (strcasecmp(xid, cuser.userid) == 0)
	    break;

        if (is_rejected(xid)) {
            // We used to simply ignore here, and then people (especially those
            // in BuyTogether and similiars) say "my mail is lost".
            // After notifying SYSOPs, we believe it will be better to let all
            // users know what's going on.
            vmsg("無法寄信給此使用者");
	    return 1;
        }
    } while (0);

    // Report the forward to the activity service ('Z' has its own weekly
    // limit). Denied explicitly: dropping silently only makes scripts send
    // everything again.
    if (mode != 'Z') {
	char msg[ACTIVITY_DENY_MSG_MAX];
	if (!report_forward(direct, fh, address, msg, sizeof(msg))) {
	    LOG_IF(LOG_CONF_INTERNETMAIL,
		   log_filef("log/internet_mail.log",
			     "[%s] %s -> %s: denied by activity: %s - %s\n",
			     __FUNCTION__,
			     cuser.userid, address, direct, fh->title));
	    // Denied: why and until when (or how long to wait).
	    if (*msg)
		activity_alert(msg, " 未寄出 ");
	    else    // An older service: not told
		vmsg("轉寄太頻繁，請稍後再試。");
	    return 1;
	}
    }

    int charge, fee = 0, fee_n = 0;
    {
	char xid[IDLEN+1], *dot;
	STRLCPY(xid, address);
	dot = strchr(xid, '.');
	if (dot) *dot = 0;
	charge = !(hostaddr == NULL && strcasecmp(xid, cuser.userid) == 0);
	if (charge && !mail_precheck_quota(1, &fee, &fee_n)) {
	    vmsg("取消轉寄");
	    return 1;
	}
	// Say it is under way before anything is queued: refresh() is the
	// first flush since the prompts, and on a dead socket it ends the
	// session here. (The 'Z' weekly limit below can still refuse.)
	outmsg("轉寄中請稍候...");
	refresh();
	// Check the weekly limit again (another session may have passed the
	// checks too), and record the backup before mailer.svc gets it.
	if (mode == 'Z') {
	    time4_t last;

	    if (zipped_home_check() < 0)
		return 1;
	    last = zipped_home_mark(address);
	    if (mail_ziphome(cuser.userid, address) < 0) {
		zipped_home_unmark(last);
		vmsg("打包服務暫時無法使用，請稍後再試。");
		return 1;
	    }
	}
    }

    // Charge only once the mail has left our hands -- delivered, or for 'Z'
    // queued with mailer.svc -- so a disconnect or a failed delivery here costs
    // the sender nothing. Gone out, it can't be refused: pay() takes what
    // is left should a racing session have spent the money (false below).
    if (mode == 'Z') {
	// mailer.svc packs and mails it later; the backup is queued.
	if (charge)
	    mail_take_quota(1, fee, fee_n, "超額轉寄手續費", false);
	return 0;
    } else if (mode == 'F') {
	scratch_path(fname, sizeof(fname), "forward");
	char tmp_buf[PATHLEN];
	forward_source(direct, fh, tmp_buf, sizeof(tmp_buf));
        if (!*tmp_buf || !dashf(tmp_buf)) {
            unlink(fname);
            return -1;
        }
        // TODO append article reference, if available.
	Copy(tmp_buf, fname);
    } else
	return -1;

    if (hostaddr) {
        LOG_IF(LOG_CONF_INTERNETMAIL,
               log_filef("log/internet_mail.log",
                         "[%s] %s -> %s: %s - %s\n",
                         __FUNCTION__,
                         cuser.userid, address, direct, fh->title));
    }

    if (is_local_mail_address(address)) {
        return_no = save_mailbox(cuser.userid, address, fh->title, NULL, fname, 0, MAILSEND_FLAG_CHECK_QUOTA | MAILSEND_FLAG_ALLOW_FORWARD | MAILSEND_FLAG_FORWARD_CHECKED, NULL);
    } else {
        return_no = bsmtp(fname, fh->title, address, NULL);
    }
    unlink(fname);
    if (charge && return_no >= 0)
	mail_take_quota(1, fee, fee_n, "超額轉寄手續費", false);
    return (return_no);
}

// Kept const to stay in .rodata / .data.rel.ro and avoid dirtying .data RSS.
static const VCOL mail_coldefs[] = {
    {"", 1, 1, 100},
    {" 編號   ", 8, 8, 20},
    {"日 期 ", 6, 6, 70},
    {"作 者          ", 15, 15, 80},
    {"信  件  標  題", 16, TTLEN + 1, 100},
    {0},
};
#define MAIL_COLS (ARRAY_SIZE(mail_coldefs) - 1)

static void
mailtitle(PSB_CTX *ctx)
{
    const char *outmail_stat = REJECT_OUTTAMAIL(cuser) ? "[外信:關] " : "[外信:開] ";
    redraw_title("郵件選單", BBSNAME);
    if (ctx) {
        ctx->cols = MAIL_COLS;
        ctx->vcols = mail_coldefs;
        ctx->col_paddings = 1;
        if (mailmaxkeep)
            SNPRINTF(ctx->col_header_right, "%s" ANSI_COLOR(32) "(容量:%d/%d篇) ", outmail_stat, mailkeep, mailmaxkeep);
        else
            SNPRINTF(ctx->col_header_right, "%s" ANSI_COLOR(32) "(大小:%d篇) ", outmail_stat, mailkeep);
    }
}

static void
maildoent(int num, fileheader_t *ent, PSB_CTX *ctx)
{
    const char *title, *mark, *color = NULL;
    char isonline = 0, datepart[6], type = ' ';
    int title_type = SUBJECT_NORMAL;

    if (ent->filemode & FILE_MARKED)
    {
	type = (ent->filemode & FILE_READ) ?
	    'm' : 'M';
    }
    else if (ent->filemode & FILE_REPLIED)
    {
	type = (ent->filemode & FILE_READ) ?
	    'r' : 'R';
    }
    else
    {
	type = (ent->filemode & FILE_READ) ?
	    ' ' : '+';
    }

    if (FindTaggedItem(ent))
	type = 'D';

    title = subject_ex(ent->title, &title_type);
    switch (title_type) {
        case SUBJECT_FORWARD:
            mark = "轉";
            color = ANSI_COLOR(1;36);
            break;
        case SUBJECT_REPLY:
            mark = "R:";
            color = ANSI_COLOR(1;33);
            break;
        default:
        case SUBJECT_NORMAL:
            mark = "◇";
            color = ANSI_COLOR(1;31);
            break;
    }

    STRLCPY(datepart, ent->date);
    isonline = query_online(ent->owner);

    /* print out */
    if (strncmp(currtitle, title, TTLEN) != 0)
    {
	/* is title. */
	color = "";
    }

    char col_num[16];
    SNPRINTF(col_num, "%5d %c ", num, type);

    char col_date[16];
    SNPRINTF(col_date, "%-6s", datepart);

    char col_owner[64];
    SNPRINTF(col_owner, "%s%s%s",
             isonline ? ANSI_COLOR(1) : "",
             ent->owner,
             isonline ? ANSI_RESET : "");

    char col_title[256];
    SNPRINTF(col_title, "%s%s %s%s",
             mark, color, title,
             *color ? ANSI_RESET : "");

    render_columns(ctx, "", col_num, col_date, col_owner, col_title);
}


static int
mail_del(int ent, const fileheader_t * fhdr, const char *direct)
{
    if (fhdr->filemode & FILE_MARKED)
	return DONOTHING;

    if (currmode & MODE_SELECT) {
        vmsg("請先回到正常模式後再進行刪除...");
        return READ_REDRAW;
    }

    if (vans(MSG_DEL_NY) == 'y') {
	bof_private_message_ref_t ref = mail_ref(fhdr, ent);
	(void)direct;
	if (bof_delete_private_message(bof_me_mail(), &ref, 1) == BOF_OK) {
            setupmailusage();
	    loadmailusage();
	    return DIRCHANGED;
	} else {
            vmsg("刪除失敗，請確定未多重登入後再重試。");
            return DIRCHANGED;
        }
    }
    return READ_REDRAW;
}

int b_call_in(int ent, const fileheader_t * fhdr, const char *direct);

/* Key bindings of the mail reader; mail_read() does the work after leaving. */
enum {
    MR_REPLY = RET_PRIVATE_MIN,
};

static int
mail_read_cmd_reply(cmd_ctx_t *ctx)
{
    more_leave(ctx, MR_REPLY);
    return 0;
}

static const cmd_t mail_read_cmds[] = {
    { 'y', "回信", "回覆信件至信箱", mail_read_cmd_reply, 0, CMD_PRIO_HIGH },
    { 'Y', NULL, NULL, mail_read_cmd_reply, 0, CMD_PRIO_NONE },
    { 'r', NULL, NULL, mail_read_cmd_reply, 0, CMD_PRIO_NONE },
    { 'R', NULL, NULL, mail_read_cmd_reply, 0, CMD_PRIO_NONE },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

static const cmd_layer_t mail_read_layers[] = {
    { mail_read_cmds, NULL },
    { more_thread_nav_cmds, NULL },
    { more_list_nav_cmds, NULL },
    { more_reader_cmds, NULL },
    { NULL, NULL }
};

static int
mail_read(int ent, fileheader_t * fhdr, const char *direct)
{
    static const more_hooks_t hooks = { .layers = mail_read_layers,
                                        .title = "信件閱讀" };
    char buf[PATHLEN];
    int done;

    // in current design, mail_read is ok for single entry.
    if (mail_file(direct, fhdr, buf, sizeof(buf)) < 0)
	setdirpath(buf, direct, fhdr->filename);
    STRLCPY(currtitle, subject(fhdr->title));

    /* whether success or not, update flag.
     * or users may bug about "black-hole" mails
     * and blinking notification */
    if( !(fhdr->filemode & FILE_READ))
    {
	bof_private_message_ref_t ref = mail_ref(fhdr, ent);
	fhdr->filemode |= FILE_READ;
	bof_mark_private_message_as_read(bof_me_mail(), &ref, 1);
    }
    done = more_ex(buf, YEA, &hooks);
    // quick control
    switch (done) {
	case -1:
	    /* no such file */
	    clear();
	    vmsg("此封信無內容。");
	    return FULLUPDATE;
	case MR_REPLY:
	    mailbox_reply(ent, fhdr, direct);
	    return FULLUPDATE;
    }
    return done;
}

static int
mail_read_all(int ent GCC_UNUSED, fileheader_t * fhdr GCC_UNUSED,
              const char *direct GCC_UNUSED)
{
    alerts_clear(ALERT_NEW_MAIL);
    bof_bbs_mark_all_private_messages_as_read(bof_me_mail(), cuser.userid);
    return DIRCHANGED;
}

/* in boards/mail 回信給原作者，轉信站亦可 */
int
mail_reply(int ent, fileheader_t * fhdr, const char *direct)
{
    char            uid[STRLEN];
    FILE           *fp;
    char            genbuf[512];
    int		    oent = ent;
    char save_title[STRLEN];
    char qfile[PATHLEN];
    const edit_quote_t q = { qfile, fhdr ? fhdr->owner : "" };
    bool internet = false;

    // do not allow users without basic permission to use this
    if (!HasUserPerm(PERM_BASIC))
	return DONOTHING;

    if (!fhdr || !fhdr->filename[0])
	return DONOTHING;

    if (fhdr->owner[0] == '[' || fhdr->owner[0] == '-')
    {
	// system mail. reject.
	vmsg("無法回信。");
	return FULLUPDATE;
    }

    vs_hdr("回  信");

    /* Trick: mail 回信時 ent/direct=0, currstat = RMAIL. */
    if (currstat == RMAIL) {
	if (mail_file(NULL, fhdr, qfile, sizeof(qfile)) < 0)
	    setuserfile(qfile, fhdr->filename);
    } else
	post_file_of(currboard, fhdr, qfile, sizeof(qfile));

    /* find the author */
    if (strchr(fhdr->owner, '.')) {
	char           *t;
	char *strtok_pos;
	genbuf[0] = '\0';
	if ((fp = fopen(qfile, "r"))) {
	    fgets(genbuf, sizeof(genbuf), fp);
	    fclose(fp);
	}
	t = strtok_r(genbuf, str_space, &strtok_pos);
	if (t && (strcmp(t, STR_AUTHOR1)==0 || strcmp(t, STR_AUTHOR2)==0)
		&& (t=strtok_r(NULL, str_space, &strtok_pos)) != NULL) {
	    char local[IDLEN + 1];
	    // From the Internet (mailer.svc), unless it is our own address.
	    if (parse_mail_address(t, local, sizeof(local)))
		STRLCPY(uid, local);
	    else {
		STRLCPY(uid, t);
		internet = true;
	    }
	} else {
	    vmsg("錯誤: 找不到作者。");
	    return FULLUPDATE;
	}
    } else {
        int abort = 0;
	STRLCPY(uid, fhdr->owner);
        if (searchuser(uid, NULL) <= 0) {
            mvouts(2, 0, "已找不到此使用者。\n");
            abort = 1;
        } else if (!is_file_owner_id(fhdr, uid)) {
            char ans[3];
            mvouts(2, 0, ANSI_COLOR(1;31)
                   "警告: 此篇文章的原作者帳號已被重新註冊，"
                   "您的信可能被無關的新使用者收到\n" ANSI_RESET);
            outs(  "      由於 BBS 的帳號過期後可被重新註冊，"
                   "所以有時收信人可能早已換人了，\n"
                   "      但也有可能是同一人忘了密碼後重註。\n");
            outs(  "      為避免您不小心寄出個資或是私人訊息，"
                   "建議您先再次確定對方身份後再寄信。\n");
            getdata(7, 0, "確定仍然要寄信給對方嗎[y/N]? ", ans, sizeof(ans),
                    LCECHO);
            if (ans[0] != 'y') {
                abort = 1;
            } else {
                move(3, 0); clrtobot();
            }
        }
        if (abort) {
            vmsg("放棄寄信。");
            return FULLUPDATE;
        }
    }

    /* make the title */
    do_reply_title(3, fhdr->title, str_reply, save_title, sizeof(save_title));
    prints("\n收信人: %s\n標  題: %s\n", uid, save_title);

    /* edit, then send the mail */
    int mail_ret = internet ? mail_ui_send_internet(uid, save_title, &q) :
			      mail_ui_send(uid, save_title, &q);
    if ((mail_ret == 0 || mail_ret == 1) &&
	direct &&	/* for board, no direct */
	!(fhdr->filemode & FILE_REPLIED))
    {
	bof_private_message_ref_t ref = { .bbs_mailbox = cuser.userid,
	    .bbs_filename = fhdr->filename, .bbs_index = oent };
	bof_bbs_set_private_message_modes(bof_me_mail(), &ref, FILE_REPLIED, 0,
	                                  NULL);
	fhdr->filemode |= FILE_REPLIED;
    }
    mail_ui_send_result(mail_ret, uid);
    if (mail_ret == 1 || strcasecmp(uid, cuser.userid) == 0)
	return DIRCHANGED;
    return FULLUPDATE;
}

static int
mail_nooutmail(void)
{

    pwcuToggleOutMail();
    return FULLUPDATE;
}

static int
mail_mark(int ent, fileheader_t * fhdr, const char *direct)
{
    bof_private_message_ref_t ref = mail_ref(fhdr, ent);
    int marked = (fhdr->filemode & FILE_MARKED) ? 1 : 0;

    (void)direct;
    // If user does not have proper permission, he can only unmark iems.
    if (!marked && !HasBasicUserPerm(PERM_ACCEPTED))
        return PART_REDRAW;
    if (bof_bbs_set_private_message_modes(bof_me_mail(), &ref,
                                          marked ? 0 : FILE_MARKED,
                                          marked ? FILE_MARKED : 0,
                                          NULL) == BOF_OK)
        fhdr->filemode ^= FILE_MARKED;
    return PART_REDRAW;
}

static int
mail_cross_post(int unused_arg GCC_UNUSED, fileheader_t * fhdr,
                const char *direct GCC_UNUSED)
{
    char            xboard[20], fname[PATHLEN], xfpath[80], xtitle[80];
    fileheader_t    xfile;
    FILE           *xptr;
    char            genbuf[200];
    int		    xbid;

    // XXX TODO 為避免違法使用者大量對申訴板轉文，限定每次發文量。
    if (HasUserPerm(PERM_VIOLATELAW))
    {
	static int violatecp = 0;
	if (violatecp++ >= MAX_CROSSNUM)
	    return DONOTHING;
    }
    if (!site_can_forward(fhdr->title))
	return DONOTHING;

    move(1, 0);
    clrtobot();
    move(2, 0);

    if (1)
    {
	outs(ANSI_COLOR(1;31)
	"請注意: 若過量重複轉錄將視為洗板，導致被開罰單停權。\n" ANSI_RESET
	"若有特別需求請洽各板主，請他們「幫你轉文」(不是自己轉)。\n\n");
    }

    move(1, 0);
    CompleteBoard("轉錄本文章於看板：", xboard);

    if (*xboard == '\0' || !haspostperm(xboard))
    {
	vmsg("無法轉錄");
	return FULLUPDATE;
    }

    xbid = getbnum(xboard);
    if (xbid <= 0) {
	vmsg("看板不存在，請稍候再試。");
	return FULLUPDATE;
    }

    if (!CheckPostRestriction(xbid))
    {
	vmsg("未達該看板發文條件限制 (可在該看板內按 i 查看限制)");
	return FULLUPDATE;
    }

    do_reply_title(2, fhdr->title, str_forward, xtitle, sizeof(xtitle));
    strip_control_sequence(xtitle, xtitle);

    // What is going to be posted, with the confirmation.
    move(2, 0); clrtobot();
    prints("轉錄到: %s\n標  題: %s\n", xboard, xtitle);
    getdata(4, 0, "(S/L)發文 (Q)取消？[Q] ", genbuf, 3, LCECHO);
    if (genbuf[0] == 'l' || genbuf[0] == 's') {
	int             currmode0 = currmode;

	if (!crosspost_target_ok(xbid, xboard)) {
	    vmsg("看板已不存在，文章未轉錄。");
	    return FULLUPDATE;
	}
	if (crosspost_denied(0, fhdr->filename, xbid))
	    return FULLUPDATE;
	// Written aside, created through bof.
	post_draft_path(xfpath, sizeof(xfpath));
	memset(&xfile, 0, sizeof(xfile));
        STRLCPY(xfile.owner, cuser.userid);
	STRLCPY(xfile.title, xtitle);
	if (genbuf[0] == 'l') {
	    xfile.filemode = FILE_LOCAL;
	}
	if (mail_file(NULL, fhdr, fname, sizeof(fname)) < 0) {
	    vmsg("原信件已消失。");
	    return FULLUPDATE;
	}
	{
	    const char *save_currboard;
	    xptr = fopen(xfpath, "w");
	    if (!xptr) {
		unlink(xfpath);
		vmsg("系統錯誤: 無法寫入檔案");
		return FULLUPDATE;
	    }

	    // Drop the board modes while writing to the board, but keep
	    // MODE_STARTED: abort_bbs() skips u_exit() without it.
	    currmode &= MODE_STARTED;

	    save_currboard = currboard;
	    currboard = xboard;
	    write_header(xptr, xfile.title, false);
	    currboard = save_currboard;

	    fprintf(xptr, STR_POST_MARK "[本文轉錄自 %s 信箱]\n\n", cuser.userid);

	    b_suckinfile(xptr, fname);
            addforwardsignature(xptr, NULL);
	    fclose(xptr);
	}

	// Check again, now that the file is written, so that the post does
	// not go into a board deleted or renamed meanwhile.
	if (!crosspost_target_ok(xbid, xboard)) {
	    unlink(xfpath);
	    currmode = currmode0;
	    vmsg("看板已不存在，文章未轉錄。");
	    return FULLUPDATE;
	}
	if (PostAddRecord(xboard, &xfile, xfpath) == -1) {
	    unlink(xfpath);
	    currmode = currmode0;
	    vmsg(bof_fail_msg("系統錯誤: 無法寫入檔案"));
	    return FULLUPDATE;
	}
	unlink(xfpath);
	setbtotal(xbid);

        log_crosspost_in_allpost(xboard, &xfile);

	vmsg("文章轉錄完成");
	currmode = currmode0;
    }
    return FULLUPDATE;
}

int
mail_man(void)
{
    char            buf[PATHLEN], title[64], backup_path[PATHLEN];
    int             mode0 = currutmp->mode;
    int             stat0 = currstat;

    // TODO if someday we put things in user man...?
    sethomeman(buf, cuser.userid);
    sethomedir(backup_path, cuser.userid);

    // if user already has man directory or permission,
    // allow entering mail-man folder.

    if (!gem_user_folder_exists(cuser.userid) && !HasUserPerm(PERM_MAILLIMIT))
	return DONOTHING;

    SNPRINTF(title, "%s 的信件夾", cuser.userid);
    a_menu(title, buf, HasUserPerm(PERM_MAILLIMIT) ? 1 : 0, 0, NULL, backup_path);
    currutmp->mode = mode0;
    currstat = stat0;
    return FULLUPDATE;
}

// XXX BUG mail_cite 有可能會跳進 a_menu, 而 a_menu 會 check
// currbid。 一整個糟糕的邏輯錯誤...
static int
mail_cite(int ent GCC_UNUSED, fileheader_t * fhdr, const char *direct GCC_UNUSED)
{
    char            fpath[PATHLEN];
    char            title[TTLEN + 1];
    static char     xboard[BRDNAME_SIZE] = "";
    char            buf[BRDNAME_SIZE];
    int             bid;

    if (mail_file(NULL, fhdr, fpath, sizeof(fpath)) < 0)
	setuserfile(fpath, fhdr->filename);
    SNPRINTF(title, "◇ %s", fhdr->title);
    a_copyitem(fpath, title, 0, 1);

    if (HasUserPerm(PERM_BM | PERM_BOARDS)) {
	move(2, 0);
	clrtoeol();
	move(3, 0);
	clrtoeol();
	move(1, 0);

	CompleteBoard(
		HasUserPerm(PERM_MAILLIMIT) ?
		"輸入看板名稱 (直接Enter進入私人信件夾)：" :
		"輸入看板名稱：",
		buf);
	if (*buf)
	    STRLCPY(xboard, buf);
	else if (HasUserPerm(PERM_MAILLIMIT))
	    xboard[0] = '\0';	// Enter is for the mail folder, as told.
	if (*xboard && ((bid = getbnum(xboard)) > 0) &&
	    HasBoardPerm(getbcache(bid))){ /* XXXbid */
            char backup_path[PATHLEN];
	    setapath(fpath, xboard);
            setbdir(backup_path, xboard);
	    setutmpmode(ANNOUNCE);
            // TODO what's the backup_path here?
	    a_menu(xboard, fpath,
		   IS_BOARD_ADMIN() ? 2 :
		   user_can_now(BOF_CAN_MODERATE_COMMUNITY, bid, NULL) ? 1 : 0,
		   bid, NULL, backup_path);
	} else {
	    mail_man();
	}
	return FULLUPDATE;
    } else {
	mail_man();
	return FULLUPDATE;
    }
}

static int
mail_save(int ent GCC_UNUSED, fileheader_t * fhdr GCC_UNUSED, const char *direct GCC_UNUSED)
{
    char            fpath[PATHLEN], backup_path[PATHLEN];
    char            title[TTLEN + 1];
    if (mail_file(NULL, fhdr, fpath, sizeof(fpath)) < 0)
	setuserfile(fpath, fhdr->filename);
    SNPRINTF(title, "◇ %s", fhdr->title);
    a_copyitem(fpath, title, fhdr->owner, 1);
    sethomeman(fpath, cuser.userid);
    sethomedir(backup_path, cuser.userid);
    a_menu(cuser.userid, fpath, 1, 0, NULL, backup_path);
    return FULLUPDATE;
}

static int
mail_tag_selected(const bof_post_t *post, int index GCC_UNUSED,
                  void *ctx GCC_UNUSED)
{
    fileheader_t fh = { {0} };

    bof_post_export(&fh, post);
    return FindTaggedItem(&fh) != NULL;
}

// The tagged mails to the trash, through bof.
static int
mail_prune_tags(void)
{
    char ans[3];
    int nremoved = 0;

    if (IsEmptyTagList())
        return DONOTHING;
    getdata(b_lines, 0, "刪除所有標記[N]?", ans, sizeof(ans), LCECHO);
    if (ans[0] != 'y')
        return READ_REDRAW;
    outmsg("處理中,請稍後...");
    refresh();
    bof_actor_t me = { .name = cuser.userid, .from = fromhost };
    bof_bbs_delete_private_messages(&me, cuser.userid, FILE_MARKED,
                                    mail_tag_selected, NULL, NULL, &nremoved);
    ClearTagList();
    setupmailusage();
    return NEWDIRECT;
}

// The list of the mailbox, for i_read(): through bof (GetPrivateMessages),
// as Lemmy clients read it.
static int
mail_read_count(const char *direct GCC_UNUSED, bool fresh GCC_UNUSED)
{
    int mails = 0;
    bof_bbs_get_mailbox_counts(cuser.userid, &mails, NULL, NULL);
    return mails;
}

// Up to n records of the mailbox from start (1-based) into buf.
static int
mail_read_list(int start, int n, fileheader_t *buf)
{
    bof_private_message_t *pm;
    bof_post_t *posts;
    int count = 0;

    if (n <= 0)
        return 0;
    pm = calloc(n, sizeof(*pm));
    posts = calloc(n, sizeof(*posts));
    if (!pm || !posts) {
        free(pm);
        free(posts);
        return 0;
    }
    for (int i = 0; i < n; i++)
        pm[i].bbs_header = &posts[i];
    bof_get_private_messages_t req = {
        .bbs_mailbox = cuser.userid, .offset = start - 1, .limit = n,
    };
    if (bof_get_private_messages(&req, pm, &count, NULL) != BOF_OK)
        count = 0;
    for (int i = 0; i < count; i++) {
        memset(&buf[i], 0, sizeof(buf[i]));
        bof_post_export(&buf[i], &posts[i]);
    }
    free(pm);
    free(posts);
    return count;
}

static int
mail_read_load(const char *direct GCC_UNUSED, int start, int n, int total,
               const int32_t *featured GCC_UNUSED, int nfeatured GCC_UNUSED,
               fileheader_t *buf)
{
    // As many as fit, up to the last line seen of the mailbox.
    if (n > total - start + 1)
        n = total - start + 1;
    return mail_read_list(start, n, buf);
}

static int
mail_read_get(const char *direct GCC_UNUSED, int recno, fileheader_t *fh,
              int *pfd GCC_UNUSED)
{
    return recno > 0 && mail_read_list(recno, 1, fh) == 1;
}

const read_source_t mail_read_source = {
    .caption = "信件列表",
    .count = mail_read_count,
    .load = mail_read_load,
    .get = mail_read_get,
    .prune_tags = mail_prune_tags,
};

// The range of the mailbox to delete, as it was shown.
typedef struct {
    int from, n;
    const fileheader_t *recs;
} mail_range_t;

// A mail of the range, unless it moved meanwhile.
static int
mail_range_selected(const bof_post_t *post, int index, void *ctx)
{
    const mail_range_t *r = ctx;
    return index >= r->from && index < r->from + r->n &&
           strcmp(post->bbs_post_file, r->recs[index - r->from].filename) == 0;
}

// A range of mails to the trash (but those marked m), through bof.
static int
del_range_mail(int ent GCC_UNUSED, fileheader_t *fhdr GCC_UNUSED,
               char *direct)
{
    char numstr[8];
    int num1, num2, num, deleted = 0;
    fileheader_t *recs;

    if (currmode & MODE_SELECT) {
	vmsg("請先回到正常模式後再進行刪除...");
	return FULLUPDATE;
    }
    clear();
    vs_hdr("刪除範圍");
    getdata(2, 0, "起點: ", numstr, 7, DOECHO);
    if ((num1 = atoi(numstr)) <= 0) {
        vmsg("起點有誤");
        return FULLUPDATE;
    }
    getdata(3, 0, "終點: ", numstr, 7, DOECHO);
    if ((num2 = atoi(numstr)) < num1) {
        vmsg("終點有誤");
        return FULLUPDATE;
    }
    if ((num = num2 - num1 + 1) > 1000) {
        vmsg("請勿一次刪除超過 1000 篇。");
        return FULLUPDATE;
    }
    recs = malloc(num * sizeof(fileheader_t));
    if (!recs || mail_read_list(num1, num, recs) != num) {
        free(recs);
        vmsg("無法取得指定範圍的資訊，請退出後稍候再試");
        return FULLUPDATE;
    }
    mvprints(5, 0, "#%06d %-*s %s\n"
                   " . . .\n"
                   "#%06d %-*s %s\n"
                   "(標記為 m 的信件不會刪除)\n",
                   num1, IDLEN, recs[0].owner, recs[0].title,
                   num2, IDLEN, recs[num - 1].owner, recs[num - 1].title);
    getdata(10, 0, MSG_SURE_NY, numstr, 3, LCECHO);
    if (*numstr != 'y') {
        free(recs);
        return FULLUPDATE;
    }
    outmsg("處理中,請稍後...");
    refresh();
    LOG_IF((LOG_CONF_MASS_DELETE && (num >= 50)),
           log_filef("log/del_range.log", "%s range %d->%d [%s]\n",
                     cuser.userid, num1, num2, direct));
    bof_actor_t me = { .name = cuser.userid, .from = fromhost };
    mail_range_t range = { num1, num, recs };
    bof_error_t err = bof_bbs_delete_private_messages(
        &me, cuser.userid, FILE_MARKED, mail_range_selected, NULL, &range,
        &deleted);
    free(recs);
    fixkeep(direct, num1);
    if (err != BOF_OK)
        vmsg(bof_fail_msg("無法刪除。可能有其它人正在同時刪除。"));
    if (err != BOF_OK || deleted > 0) {
        setupmailusage();
        return DIRCHANGED;
    }
    return FULLUPDATE;
}

int
m_read(void)
{
    int back_bid;
    static int cReEntrance = 0;


    if (!HasUserPerm(PERM_READMAIL))
        return DONOTHING;

    if (cReEntrance > 0) {
        vmsg("抱歉，您之前已在信箱中。");
        return FULLUPDATE;
    }

    char currmaildir[PATHLEN];
    int mails = 0;
    sethomedir(currmaildir, cuser.userid);
    bof_bbs_get_mailbox_counts(cuser.userid, &mails, NULL, NULL);
    if (mails > 0) {
	back_bid = currbid;
	currbid = 0;
        cReEntrance++;
	i_read(RMAIL, currmaildir, mailtitle, maildoent, mail_comms,
	       &mail_read_source);
	currbid = back_bid;
	setmailalert();
        cReEntrance--;
	return 0;
    } else {
	vmsg("您沒有來信");
	return REDRAW_FOOTER;
    }
}

////////////////////////////////////////////////////////////////////////
// Optional Features

static int
mail_recycle_bin(void) {
    return psb_mail_trash(cuser.userid);
}

////////////////////////////////////////////////////////////////////////
// Command List

// CAUTION: Every commands here should check permission.

DEFINE_READ_NOITEM_CMD(mail_cmd_built_index, built_mail_index)
DEFINE_READ_NOITEM_CMD(mail_cmd_toggle_mode, toggle_showmail_mode)
DEFINE_READ_NOITEM_CMD(mail_cmd_send, m_send)
DEFINE_READ_ITEM_CMD(mail_cmd_cross_post, mail_cross_post)
DEFINE_READ_ITEM_CMD(mail_cmd_del_range, del_range_mail)
DEFINE_READ_ITEM_CMD(mail_cmd_internet_forward, m_internet_forward)
DEFINE_READ_NOITEM_CMD(mail_cmd_nooutmail, mail_nooutmail)
DEFINE_READ_ITEM_CMD(mail_cmd_reply, mailbox_reply)
DEFINE_READ_ITEM_CMD(mail_cmd_cite, mail_cite)
DEFINE_READ_ITEM_CMD(mail_cmd_del, mail_del)
DEFINE_READ_ITEM_CMD(mail_cmd_mark, mail_mark)
DEFINE_READ_ITEM_CMD(mail_cmd_read, mail_read)
DEFINE_READ_ITEM_CMD(mail_cmd_save, mail_save)
DEFINE_READ_NOITEM_CMD(mail_cmd_read_all, mail_read_all)
DEFINE_READ_ITEM_CMD(mail_cmd_call_in, b_call_in)
DEFINE_READ_ITEM_CMD(mail_cmd_forward, m_forward)
DEFINE_READ_NOITEM_CMD(mail_cmd_man, mail_man)
DEFINE_READ_NOITEM_CMD(mail_cmd_recycle_bin, mail_recycle_bin)

static const cmd_t mail_comms[] = {
    { KEY_RIGHT, "讀信", "閱讀選取的信件", mail_cmd_read, 0, CMD_PRIO_NORM, true },
    { KEY_ENTER, NULL, NULL, mail_cmd_read, 0, CMD_PRIO_NONE, true },
    { 'r', NULL, NULL, mail_cmd_read, 0, CMD_PRIO_NONE, true },
    { 'l', NULL, NULL, mail_cmd_read, 0, CMD_PRIO_NONE, true },
    { 'L', NULL, NULL, mail_cmd_read, 0, CMD_PRIO_NONE, true },
    { 'z', "信件夾", "瀏覽私人信件夾", mail_cmd_man, 0, CMD_PRIO_NORM },
    { '~', RECYCLE_BIN_NAME, "瀏覽資源回收筒", mail_cmd_recycle_bin, PERM_BASIC, CMD_PRIO_NORM },
    { Ctrl('P'), "寄信", "寄發新信件", mail_cmd_send, PERM_ACCEPTED, CMD_PRIO_HIGH },
    { 'y', "回信", "回覆信件", mail_cmd_reply, PERM_BASIC, CMD_PRIO_HIGH, true },
    { 'Y', NULL, NULL, mail_cmd_reply, PERM_BASIC, CMD_PRIO_NONE, true },
    { 'R', NULL, NULL, mail_cmd_reply, PERM_BASIC, CMD_PRIO_NONE, true },
    { 'x', "轉寄", "站內轉寄信件", mail_cmd_forward, PERM_ACCEPTED, CMD_PRIO_HIGH, true },
    { 'X', NULL, NULL, mail_cmd_forward, PERM_ACCEPTED, CMD_PRIO_NONE, true },
    { 'd', "刪信", "刪除選取的信件", mail_cmd_del, 0, CMD_PRIO_HIGH, true },
    { 'O', "站外信", "設定是否接受站外信", mail_cmd_nooutmail, PERM_ACCEPTED, CMD_PRIO_LOW },
    { 'v', "全部已讀", "將所有信件標記為已讀", mail_cmd_read_all, 0, CMD_PRIO_HIGH, true },
    { 'V', NULL, NULL, mail_cmd_read_all, 0, CMD_PRIO_NONE, true },
    { 'w', "傳送訊息", "傳送訊息給寄件者", mail_cmd_call_in, PERM_ACCEPTED, CMD_PRIO_LOW, true },
    { 'W', NULL, NULL, mail_cmd_call_in, PERM_ACCEPTED, CMD_PRIO_NONE, true },
    { 'F', NULL, "轉寄信件至站外信箱", mail_cmd_internet_forward, PERM_FORWARD, CMD_PRIO_NONE, true },
    { Ctrl('X'), NULL, "轉錄信件至看板", mail_cmd_cross_post, PERM_ACCEPTED, CMD_PRIO_NONE, true },
    { 'm', NULL, "標記/取消 m 重要信件(避免誤刪)", mail_cmd_mark, 0, CMD_PRIO_NONE, true },
    { 'M', NULL, NULL, mail_cmd_mark, 0, CMD_PRIO_NONE, true },
    { 'c', NULL, "收入信件至私人信件夾", mail_cmd_cite, PERM_BASIC, CMD_PRIO_NONE, true },
    { 'C', NULL, NULL, mail_cmd_cite, PERM_BASIC, CMD_PRIO_NONE, true },
    { 's', NULL, "儲存信件", mail_cmd_save, PERM_MAILLIMIT, CMD_PRIO_NONE, true },
    { 'D', NULL, "指定範圍刪除信件", mail_cmd_del_range, 0, CMD_PRIO_NONE, true },
    { KEY_TAB, NULL, "切換信箱顯示模式", mail_cmd_toggle_mode, 0, CMD_PRIO_NONE },
    { Ctrl('G'), NULL, "重建信箱索引(毀損時才用)", mail_cmd_built_index, PERM_BASIC, CMD_PRIO_NONE },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

////////////////////////////////////////////////////////////////////////
// Mailer backend

#include <netdb.h>
#include <pwd.h>
#include <time.h>

int
bsmtp(const char *fpath, const char *title, const char *rcpt, const char *from)
{
    if (!from)
	from = cuser.userid;

    /* bsmtp strictly handles 100% external internet email. Reject local addresses. */
    if (strcasestr(rcpt, str_mail_address) || !strchr(rcpt, '@')) {
        return MAILSEND_ERR_PARAM;
    }

    /* mailer.svc copies the file before it replies, so the caller may remove
     * it right after. Subject is UTF-8 on the protocol. */
    char title_utf8[STRLEN * 3];
    bbs_text_to_bof(title ? title : "", title_utf8, sizeof(title_utf8));
    if (mail_internet(fpath, title_utf8, rcpt, from) < 0)
	return MAILSEND_ERR_PARAM;
    return MAILSEND_OK;
}

/*
 * Simple wrapper to send password changed notification letter to
 * designated email address.
 */
int notify_password_change(const char *userid, const char *email)
{
    char subject[128];
    int ret;

    SNPRINTF(subject, " %s - %s (%s) - 密碼已變更",
	     BBSNAME, userid, fromhost);

    ret = bsmtp("etc/passwdchanged", subject, email, "non-exist");

    return ret < 0 ? -1 : 0;
}
