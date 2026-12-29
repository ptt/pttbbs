#include <assert.h>
#include "cmbbs.h"
#include "bbs.h"

/* Like UNIX 'write' command, directly write on the target user's screen. */
int chatmsg_send(int uslot, pid_t to_pid, pid_t from_pid, const char *from_id,
                 const char *text, int msgmode)
{
    return chatmsg_send_full(uslot, to_pid, from_pid, -1, from_id, text, msgmode);
}

/*
 * Sends a water ball to the session in uslot (pid to_pid, if > 0) through
 * ipc.svc. ipc.svc ACKs immediately once enqueued to the target session.
 * Returns 0 on success, or -1 bad slot, -2 not online, -3 queue full,
 * -4 another pid, -5 not delivered.
 */
int chatmsg_send_full(int uslot, pid_t to_pid, pid_t from_pid, int from_uslot,
                      const char *from_id, const char *text, int msgmode) {
    assert(SHM);
    if (!VALID_USHM_ENTRY(uslot))
        return -1;

    userinfo_t *uentp = &(UTMP->uinfo[uslot]);
    pid_t pid = uentp->pid;
    if (!pid)
        return -2;
    if (to_pid > 0 && pid != to_pid)
        return -4;

    char to_id[IDLEN + 1];
    STRLCPY(to_id, uentp->userid);
    if (!*to_id)
        return -2;
    int r = ipc_chatmsg_send(to_id, pid, uentp->person_id, 0, from_id,
                          from_pid > 0 ? from_pid : pid, from_uslot, msgmode,
                          text ? text : "");
    if (r >= 0)
        return 0;
    return (r == IPC_CHATMSG_OFFLINE || r == IPC_CHATMSG_FULL) ? r : -5;
}

int is_aloha_svc_enabled(void) {
    assert(SHM);
    return true;
}

int send_aloha_message(int sid, pid_t to_pid, pid_t from_pid, const char *from_id) {
    time4_t now = time4(NULL);
    AUTO_STR(msg, "<<上站通知>> -- 我來啦! [%s]", Cdatelite4(&now));
    return chatmsg_send(sid, to_pid, from_pid, from_id, msg, MSGMODE_ALOHA);
}

/* Deregister the session from friend.svc. Peers' friend_online[] entries are
 * owned by friend.svc (it removes them, or rescans on restart), so never touch
 * them here; only our own array is cleared. */
int logout_friend_online(userinfo_t *utmp) {
    if (!utmp || !SHM) {
        return 0;
    }
    if (utmp->pid > 0 && utmp->userid[0])
        friend_svc_logout(utmp->userid, utmp->pid);
    memset(utmp->friend_online, 0, sizeof(utmp->friend_online));
    utmp->friendtotal = 0;
    return 0;
}
