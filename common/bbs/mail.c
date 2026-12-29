// Sends mail to the internet, and puts mails in the mailboxes for the
// programs outside mbbsd.
#include "perm.h"
#include "cmbbs.h"
#include "common.h"
#include "ipc.h"
#include "uflags.h"
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <unistd.h>

/* Copying the content into the spool takes a while for a large mail */
#define MAILER_TIMEOUT_MS   5000
/* Same as the limit of mailer.svc */
#define MAILER_MAX_SIZE     (32 << 20)

#ifndef MAX_DAILY_FREE_MAILS
#define MAX_DAILY_FREE_MAILS    (225)
#endif

#ifndef NEWUSER_DAILY_FREE_MAILS
#define NEWUSER_DAILY_FREE_MAILS (50)
#endif

#ifndef EXTRA_MAIL_COST
#define EXTRA_MAIL_COST         (5)
#endif

int
mail_extra_cost(void)
{
    return EXTRA_MAIL_COST;
}

int
mail_max_keep(uint32_t perms, uint32_t exmailbox)
{
    int keep = MAX_KEEPMAIL;

    if (perms & (PERM_SYSOP | PERM_MAILLIMIT))
        return 0;
    if (perms & PERM_GROUP_LEAD) {
        keep = MAX_KEEPMAIL * SITE_MAIL_FACTOR * 10.0;
    } else if (perms & (PERM_MANAGER | PERM_PRG | PERM_GROUP_OP)) {
        keep = MAX_KEEPMAIL * SITE_MAIL_FACTOR * 5.0;
    } else if (perms & PERM_BM) {
        keep = MAX_KEEPMAIL * SITE_MAIL_FACTOR * 2.5;
    } else if (IS_ENABLED(CONFIG_ANGEL) && (perms & PERM_ANGEL)) {
        keep = MAX_KEEPMAIL * 3.5;
    } else if (!(perms & PERM_ACCEPTED)) {
        keep = MAX_KEEPMAIL * 0.5;
    }
    return keep + (int)exmailbox;
}

int
mail_quota_exempt(const char *userid, uint32_t perms)
{
    char fpath[PATHLEN];

    if (perms & (PERM_BM | PERM_ADMIN | PERM_MAILLIMIT))
        return 1;
    sethomefile(fpath, userid, FN_MAIL_QUOTA_EXEMPT);
    return dashf(fpath);
}

int
mail_daily_free_limit(uint32_t numlogindays)
{
    if (numlogindays < NEW_ACCOUNT_LOGINDAYS &&
        NEWUSER_DAILY_FREE_MAILS < MAX_DAILY_FREE_MAILS)
        return NEWUSER_DAILY_FREE_MAILS;
    return MAX_DAILY_FREE_MAILS;
}

// Turn CR and LF into spaces.
static const char *
one_line(char *buf, size_t size, const char *s)
{
    char *p;

    strlcpy(buf, s ? s : "", size);
    for (p = buf; *p; p++)
        if (*p == '\r' || *p == '\n')
            *p = ' ';
    return buf;
}

static int
mailsvc_request(const char *header, int fd, off_t len)
{
    char buf[8192];
    int sfd, n;
    off_t left = len;

    if ((sfd = svc_connect(MAILER_OUT_PATH)) < 0)
        return -1;
    n = (int)strlen(header);
    if (svc_write(sfd, header, n) != n)
        goto fail;
    while (fd >= 0 && left > 0) {
        ssize_t r = read(fd, buf, left < (off_t)sizeof(buf) ? (size_t)left : sizeof(buf));
        if (r < 0 && errno == EINTR)
            continue;
        if (r <= 0 || svc_write(sfd, buf, (size_t)r) != r)
            goto fail;
        left -= r;
    }
    shutdown(sfd, SHUT_WR);

    n = svc_read(sfd, buf, sizeof(buf) - 1, MAILER_TIMEOUT_MS);
    close(sfd);
    if (n <= 0)
        return -1;
    buf[n] = '\0';
    return (strncmp(buf, "OK", 2) == 0 &&
            (buf[2] == '\n' || buf[2] == ' ' || buf[2] == '\0')) ? 0 : -1;

fail:
    close(sfd);
    return -1;
}

// Opens fpath to send as the content of a request; its size goes to *size.
static int
open_content(const char *fpath, off_t *size)
{
    struct stat st;
    int fd;

    if ((fd = open(fpath, O_RDONLY)) < 0)
        return -1;
    if (fstat(fd, &st) < 0 || !S_ISREG(st.st_mode) ||
        st.st_size > MAILER_MAX_SIZE) {
        close(fd);
        return -1;
    }
    *size = st.st_size;
    return fd;
}

int
mail_internet(const char *fpath, const char *title, const char *rcpt,
              const char *from)
{
    char header[1024], t[STRLEN * 3], r[STRLEN * 2], f[STRLEN];
    off_t size;
    int fd, ret;

    if ((fd = open_content(fpath, &size)) < 0)
        return -1;
    if (snprintf(header, sizeof(header),
                 "SEND\nRcpt: %s\nFrom: %s\nSubject: %s\nLength: %lld\n\n",
                 one_line(r, sizeof(r), rcpt), one_line(f, sizeof(f), from),
                 one_line(t, sizeof(t), title), (long long)size) >=
        (int)sizeof(header)) {
        close(fd);
        return -1;
    }
    ret = mailsvc_request(header, fd, size);
    close(fd);
    return ret;
}

int
mail_ziphome(const char *userid, const char *rcpt)
{
    char header[512], r[STRLEN * 2], u[IDLEN + 1];

    if (snprintf(header, sizeof(header), "ZIPHOME\nUser: %s\nRcpt: %s\n\n",
                 one_line(u, sizeof(u), userid),
                 one_line(r, sizeof(r), rcpt)) >= (int)sizeof(header))
        return -1;
    return mailsvc_request(header, -1, 0);
}

/* Returns the person ID (> 0) of userid, or < 1 if there is no such user. The
 * userid as registered goes to out_userid (IDLEN + 1 bytes), and whether
 * the user rejects mails from outside to out_rejects. */
int
get_mail_user(const char *userid, char *out_userid, int *out_rejects)
{
    userec_t xuser;
    int uid = passwd_load_user(userid, &xuser);

    if (uid < 1)
        return uid;
    strlcpy(out_userid, xuser.userid, IDLEN + 1);
    *out_rejects = REJECT_OUTTAMAIL(xuser) ? 1 : 0;
    return uid;
}

/* Finds the firstlogin of the account of userid, which tells it from the
 * accounts of that userid before; returns as get_mail_user(). */
int
get_user_firstlogin(const char *userid, uint32_t *out_firstlogin)
{
    userec_t xuser;
    person_shm_entry_t e;
    int uid;

    // published is firstlogin: no person.svc call when the SHM has it.
    if ((uid = (int)person_shm_find_name(userid, &e)) > 0) {
        *out_firstlogin = (uint32_t)e.published;
        return uid;
    }
    if (person_shm_ready())
        return 0;
    uid = passwd_load_user(userid, &xuser);

    if (uid < 1)
        return uid;
    *out_firstlogin = (uint32_t)xuser.firstlogin;
    return uid;
}

/* Starts a mail to the mailbox of userid (as registered), for the programs
 * outside mbbsd (which uses save_mailbox()): returns the file to write the
 * content to, in the storage encoding, or NULL if it failed. Finish it with
 * home_mail_end(). Paths are relative to BBSHOME. */
FILE *
home_mail_begin(home_mail_t *hm, const char *userid)
{
    struct stat st;

    memset(hm, 0, sizeof(*hm));
    strlcpy(hm->userid, userid, sizeof(hm->userid));
    sethomepath(hm->fpath, userid);
    if (stat(hm->fpath, &st) == -1) {
        if (Mkdir(hm->fpath) == -1)
            return NULL;
    } else if (!S_ISDIR(st.st_mode)) {
        return NULL;
    }

    if (stampfile(hm->fpath, &hm->fh) < 0)
        return NULL;
    if (!(hm->fp = fopen(hm->fpath, "w"))) {
        unlink(hm->fpath);
        return NULL;
    }
    return hm->fp;
}

/* Closes the file of the mail started by home_mail_begin(), to list it
 * (as home_mail_end() does). Returns 0, or -1 if writing it failed (and
 * the mail is removed). */
int
home_mail_close(home_mail_t *hm)
{
    int err = ferror(hm->fp);

    if (fclose(hm->fp) != 0)
        err = 1;
    hm->fp = NULL;
    if (err) {
        unlink(hm->fpath);
        return -1;
    }
    return 0;
}

/* Finishes the mail started by home_mail_begin(): lists it with owner and
 * title, in the memory encoding, and filemode (e.g. FILE_READ), and alerts
 * the user if online and it is unread. Returns 0, or -1 if it failed (and
 * the mail is removed). */
int
home_mail_end(home_mail_t *hm, const char *owner, const char *title,
              int filemode)
{
    char dir[PATHLEN];

    if (home_mail_close(hm) < 0)
        return -1;

    strlcpy(hm->fh.owner, owner, sizeof(hm->fh.owner));
    strlcpy(hm->fh.title, title, sizeof(hm->fh.title));
    hm->fh.filemode |= filemode;
    sethomedir(dir, hm->userid);
    if (append_fileheader(dir, &hm->fh) < 0) {
        unlink(hm->fpath);
        return -1;
    }

    // All the sessions, as sendalert() of mbbsd does; a read mail (e.g. a
    // copy kept by the sender) is not new.
    if (!(hm->fh.filemode & FILE_READ))
        ipc_alert_send(hm->userid, ALERT_NEW_MAIL, 0);
    return 0;
}

static void
fsync_path(const char *path)
{
    int fd = open(path, O_RDONLY);

    if (fd >= 0) {
        fsync(fd);
        close(fd);
    }
}

/* home_mail_end(), on disk when it returns: the services delivering mails
 * acknowledge them (e.g. mailer.svc to the MTA, which then drops its copy). */
static int
deliver_end(home_mail_t *hm, const char *owner, const char *title,
            int filemode)
{
    char path[PATHLEN];

    if (fflush(hm->fp) != 0 || fsync(fileno(hm->fp)) != 0) {
        fclose(hm->fp);
        unlink(hm->fpath);
        return -1;
    }
    if (home_mail_end(hm, owner, title, filemode) < 0)
        return -1;
    sethomedir(path, hm->userid);
    fsync_path(path);
    sethomepath(path, hm->userid);  // the entry of the new file
    fsync_path(path);
    return 0;
}

/* Puts a mail in the files of the mailbox of userid and alerts the user if
 * online, without mailbox.svc (BoF's bof_create_private_message() asks it).
 * owner and title are in the memory encoding, content in the storage one.
 * Paths are relative to BBSHOME. Returns 0, or -1 if it failed. */
int
deliver_home_mail(const char *userid, const char *owner, const char *title,
                  const char *content, size_t len)
{
    home_mail_t hm;
    FILE *fp;

    if (!(fp = home_mail_begin(&hm, userid)))
        return -1;
    if (len && fwrite(content, 1, len, fp) != len) {
        fclose(fp);
        unlink(hm.fpath);
        return -1;
    }
    return deliver_end(&hm, owner, title, 0);
}
