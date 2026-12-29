// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/stat.h>
#include <time.h>
#include <string.h>
#include <unistd.h>
#include "cmbbs.h"
#include "common.h"
#include "ipc.h"

// The nickname of the account of person id, as stored; -1 if none.
static int person_nickname(uint32_t id, char *nick, int nicksz) {
    userec_t u;
    if (person_svc_account(id, &u) != 0 || !u.userid[0])
        return -1;
    strlcpy(nick, u.nickname, nicksz);
    return 0;
}

static int mailbox_enabled(void) { return IS_ENABLED(CONFIG_MAILBOX); }
static const char *allpost_board(void) { return BN_ALLPOST; }

// Stamps a new empty mail file in the home of userid (made if needed).
static int home_mail_stamp(const char *userid, char *path, fileheader_t *fh) {
    struct stat st;
    sethomepath(path, userid);
    if (stat(path, &st) == -1) {
        if (Mkdir(path) == -1)
            return -1;
    } else if (!S_ISDIR(st.st_mode)) {
        return -1;
    }
    if (stampfile(path, fh) < 0)
        return -1;
    fh->modified = (time4_t)time(NULL);
    return 0;
}

// Writes the whole .DIR of userid through a temporary file.
static int home_dir_write(const char *userid, const fileheader_t *fhs, int n) {
    char dir[PATHLEN], tmp[PATHLEN + 32];
    int fd, i, err = 0;
    sethomedir(dir, userid);
    snprintf(tmp, sizeof(tmp), "%s.mailsvc.%d", dir, (int)getpid());
    if ((fd = open(tmp, O_WRONLY | O_CREAT | O_TRUNC, 0644)) < 0)
        return -1;
    for (i = 0; i < n && !err; i++)
        if (write_fileheader(fd, &fhs[i]) < 0)
            err = 1;
    if (close(fd) < 0)
        err = 1;
    if (err || rename(tmp, dir) < 0) {
        unlink(tmp);
        return -1;
    }
    return 0;
}

// Alerts all the sessions of userid of a new mail, as home_mail_end().
static void home_mail_alert(const char *userid) {
    ipc_alert_send(userid, ALERT_NEW_MAIL, 0);
}
*/
import "C"

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"bof-site/big5uao"
	"bof-site/fhdr"
	"bof-site/service/person/legacyslots"
)

// BBSHome returns the BBSHOME path, respecting the BBSHOME environment variable
// if set, or falling back to the default path defined in the C build environment.
func BBSHome() string {
	if h := os.Getenv("BBSHOME"); h != "" {
		return h
	}
	return C.GoString(C.get_bbshome())
}

// UTF8ToBig5 converts a UTF-8 string to native Big5 (UAO 2.50) byte slice using pure Go UAO 2.50
func UTF8ToBig5(s string) ([]byte, error) {
	return big5uao.Encode(s), nil
}

// Big5ToUTF8 converts a Big5 byte slice (UAO 2.50) to a Go UTF-8 string using pure Go UAO 2.50
func Big5ToUTF8(b []byte) string {
	return big5uao.Decode(b)
}

type SHMClient struct{}

// AttachSHM attaches to the PTT BBS Shared Memory directly via libcmbbs.a attach_check_SHM()
func AttachSHM() (*SHMClient, error) {
	ptr := C.attach_check_SHM()
	if ptr == nil {
		return nil, errors.New("failed to attach to PTT BBS SHM")
	}
	return &SHMClient{}, nil
}

// MakeUtmpSHM makes the utmp SHM (include/utmp_shm.h) again, retiring the
// one there and so ending its sessions; for utmp.svc alone.
func MakeUtmpSHM() error {
	if C.utmp_shm_make() != 0 {
		return errors.New("cannot make the utmp SHM")
	}
	return nil
}

// Person is an account in the person SHM (include/person_shm.h).
type Person struct {
	ID         uint32
	UserID     string
	Firstlogin uint32
}

// PersonSHMReady reports whether the person SHM (include/person_shm.h) is
// mapped and marked ready by person.svc.
func PersonSHMReady() bool {
	return C.person_shm_ready() != 0
}

// LookupPerson finds the account userid in the person SHM, which
// person.svc keeps; false if none, or the SHM is not there.
func LookupPerson(userid string) (Person, bool) {
	if userid == "" {
		return Person{}, false
	}
	cs := C.CString(userid)
	defer C.free(unsafe.Pointer(cs))
	var e C.person_shm_entry_t
	if C.person_shm_find_name(cs, &e) == 0 {
		return Person{}, false
	}
	return personOf(&e), true
}

// LookupPersonID finds the account of person ID id in the person SHM.
func LookupPersonID(id uint32) (Person, bool) {
	var e C.person_shm_entry_t
	if id == 0 || C.person_shm_get(C.uint32_t(id), &e) == 0 {
		return Person{}, false
	}
	return personOf(&e), true
}

func personOf(e *C.person_shm_entry_t) Person {
	return Person{ID: uint32(e.person_id), UserID: C.GoString(&e.userid[0]),
		Firstlogin: uint32(e.published)}
}

// EachPerson calls fn with every account in the person SHM, in no order,
// until fn returns false.
func EachPerson(fn func(Person) bool) {
	var pos C.uint32_t
	var e C.person_shm_entry_t
	for C.person_shm_next(&pos, &e) != 0 {
		if !fn(personOf(&e)) {
			return
		}
	}
}

// GetPersonKey resolves a userid to its person ID, or 0 if not found.
func (c *SHMClient) GetPersonKey(userid string) int {
	if c == nil || userid == "" {
		return 0
	}
	cStr := C.CString(userid)
	defer C.free(unsafe.Pointer(cStr))
	return int(C.get_person_by_userid(cStr))
}

// UserIDOfPerson resolves a person key to its userid.
func (c *SHMClient) UserIDOfPerson(person int) (string, error) {
	var buf [C.IDLEN + 1]C.char
	if person <= 0 || person > 0xFFFFFFFF ||
		C.get_userid_by_person(C.uint(person), &buf[0], C.int(len(buf))) != 0 {
		return "", errors.New("no such person")
	}
	return C.GoString(&buf[0]), nil
}

// SetSessionFriends updates UTMP->uinfo[sid].friend_online[] and friendtotal as the single writer
func (c *SHMClient) SetSessionFriends(sid int, expectedPID int, expectedPerson int, entries []uint32) bool {
	if c == nil || sid < 0 {
		return false
	}
	var ptr *C.uint
	if len(entries) > 0 {
		ptr = (*C.uint)(unsafe.Pointer(&entries[0]))
	}
	res := C.set_online_session_friends(
		C.int(sid),
		C.int(expectedPID),
		C.uint(expectedPerson),
		ptr,
		C.int(len(entries)),
	)
	return res != 0
}

type SessionDetail struct {
	SID          int
	PID          int
	Person       int
	UserID       string
	FriendTotal  int
	FriendOnline []uint32
}

// GetSessionDetail reads live session details and friend_online from UTMP->uinfo[sid]
func (c *SHMClient) GetSessionDetail(sid int) (SessionDetail, bool) {
	if c == nil || sid < 0 {
		return SessionDetail{}, false
	}
	var cPID, cFriendTotal C.int
	var cPerson C.uint
	var cUserID [128]C.char
	var cOnline [512]C.uint

	res := C.get_online_session_detail(
		C.int(sid),
		&cPID,
		&cPerson,
		&cUserID[0],
		&cFriendTotal,
		&cOnline[0],
		C.int(len(cOnline)),
	)
	if res == 0 {
		return SessionDetail{}, false
	}
	ft := int(cFriendTotal)
	if ft > len(cOnline) {
		ft = len(cOnline)
	}
	var online []uint32
	if ft > 0 {
		online = make([]uint32, ft)
		for i := 0; i < ft; i++ {
			online[i] = uint32(cOnline[i])
		}
	}
	return SessionDetail{
		SID:          sid,
		PID:          int(cPID),
		Person:       int(cPerson),
		UserID:       C.GoString(&cUserID[0]),
		FriendTotal:  int(cFriendTotal),
		FriendOnline: online,
	}, true
}

// IsAlohaSvcEnabled reports whether the Aloha service is enabled.
func (c *SHMClient) IsAlohaSvcEnabled() bool {
	if c == nil {
		return false
	}
	return C.is_aloha_svc_enabled() != 0
}

// SendAlohaMessage sends an Aloha notification chatmsg to a target online session in SHM
var alohaMu sync.Mutex

func (c *SHMClient) SendAlohaMessage(sid int, toPID int, fromPID int, fromID string) error {
	if c == nil {
		return errors.New("null SHM client")
	}

	cFrom := C.CString(fromID)
	defer C.free(unsafe.Pointer(cFrom))

	// The IPC link of libcmbbs is one per process, not for many goroutines.
	alohaMu.Lock()
	res := C.send_aloha_message(C.int(sid), C.pid_t(toPID), C.pid_t(fromPID), cFrom)
	alohaMu.Unlock()
	if res != 0 {
		var reason string
		switch res {
		case -1:
			reason = fmt.Sprintf("invalid sid %d", sid)
		case -2:
			reason = fmt.Sprintf("sid %d is inactive", sid)
		case -3:
			reason = fmt.Sprintf("sid %d message queue full", sid)
		case -4:
			reason = fmt.Sprintf("sid %d pid mismatch (expected %d)", sid, toPID)
		default:
			reason = fmt.Sprintf("ipc.svc did not deliver it (code %d)", res)
		}
		return fmt.Errorf("failed to send aloha message to sid %d: %s", sid, reason)
	}
	return nil
}

// GetOnlineSessions returns active online session details from SHM
type OnlineSession struct {
	SID    int
	PID    int
	Person int
	UserID string
}

func (c *SHMClient) GetOnlineSessions() []OnlineSession {
	var sessions []OnlineSession
	if c == nil {
		return sessions
	}

	total := int(C.get_ushm_size())
	for i := 0; i < total; i++ {
		var pid C.int
		var person C.uint
		var cBuf [128]C.char
		if C.get_online_session(C.int(i), &pid, &person, &cBuf[0]) != 0 {
			userID := C.GoString(&cBuf[0])
			sessions = append(sessions, OnlineSession{
				SID:    i,
				PID:    int(pid),
				Person: int(person),
				UserID: userID,
			})
		}
	}
	return sessions
}

type BoardInfo struct {
	BID     int
	BrdName string
	BrdAttr uint32
}

// GetBoardByBID returns board metadata for a 1-indexed bid from SHM->bcache
func (c *SHMClient) GetBoardByBID(bid int) (BoardInfo, bool) {
	if c == nil || bid <= 0 {
		return BoardInfo{}, false
	}
	var cName [128]C.char
	var cAttr C.uint
	if C.get_board_info(C.int(bid), &cName[0], &cAttr) == 0 {
		return BoardInfo{}, false
	}
	return BoardInfo{
		BID:     bid,
		BrdName: C.GoString(&cName[0]),
		BrdAttr: uint32(cAttr),
	}, true
}

// GetBoardNUser returns the active online user count for a 1-indexed bid from SHM->bcache
func (c *SHMClient) GetBoardNUser(bid int) int {
	if c == nil || bid <= 0 {
		return 0
	}
	return int(C.get_board_nuser(C.int(bid)))
}

// GetBoardByName resolves a board name to its 1-indexed BoardInfo from SHM->bcache
func (c *SHMClient) GetBoardByName(brdName string) (BoardInfo, bool) {
	if c == nil || brdName == "" {
		return BoardInfo{}, false
	}
	cStr := C.CString(brdName)
	defer C.free(unsafe.Pointer(cStr))
	bid := int(C.get_board_bid(cStr))
	if bid <= 0 {
		return BoardInfo{}, false
	}
	return c.GetBoardByBID(bid)
}

// GetBoards returns all valid boards from SHM->bcache
func (c *SHMClient) GetBoards() []BoardInfo {
	if c == nil {
		return nil
	}
	maxB := int(C.get_max_board())
	numB := int(C.get_num_boards())
	if numB > 0 && numB < maxB {
		maxB = numB
	}
	var boards []BoardInfo
	for bid := 1; bid <= maxB; bid++ {
		if b, ok := c.GetBoardByBID(bid); ok {
			boards = append(boards, b)
		}
	}
	return boards
}

// SvcTmpPath is DIR_SVC_TMP/name, relative to BBSHOME: memory (tmp/ is
// best a tmpfs) for what service name wants fast and may lose to a reboot.
func SvcTmpPath(name string) string {
	return C.GoString(C.get_dir_svc_tmp()) + "/" + name
}

// LastPostTimes returns the time of the last post of each board, bid 1
// first (as the board list shows unread boards).
func (c *SHMClient) LastPostTimes() []uint32 {
	if c == nil {
		return nil
	}
	out := make([]uint32, int(C.get_max_board()))
	if len(out) == 0 {
		return nil
	}
	n := int(C.get_last_post_times((*C.uint32_t)(unsafe.Pointer(&out[0])), C.int(len(out))))
	return out[:n]
}

// GetHBFLGeneration returns the current HBFL generation counter in SHM
func (c *SHMClient) GetHBFLGeneration() int {
	if c == nil {
		return 0
	}
	return int(C.get_hbfl_generation())
}

// BumpHBFLGeneration atomically increments and returns the HBFL generation counter in SHM
func (c *SHMClient) BumpHBFLGeneration() int {
	if c == nil {
		return 0
	}
	return int(C.bump_hbfl_generation())
}

// SetHBFLGeneration monotonically sets the HBFL generation counter in SHM
func (c *SHMClient) SetHBFLGeneration(gen int) {
	if c == nil {
		return
	}
	C.set_hbfl_generation(C.int(gen))
}

// UtmpUpdate recalculates online users, board online counts, and hotboards in SHM
func (c *SHMClient) UtmpUpdate() {
	if c == nil {
		return
	}
	C.utmp_update()
}

// ResetUtmpBusystate sets UTMP->UTMPbusystate = 0
func (c *SHMClient) ResetUtmpBusystate() {
	if c == nil {
		return
	}
	C.reset_utmp_busystate()
}

// GetUtmpBusystate returns UTMP->UTMPbusystate
func (c *SHMClient) GetUtmpBusystate() int {
	if c == nil {
		return 0
	}
	return int(C.get_utmp_busystate())
}

// SetUtmpBusystate sets UTMP->UTMPbusystate
func (c *SHMClient) SetUtmpBusystate(val int) {
	if c == nil {
		return
	}
	C.set_utmp_busystate(C.int(val))
}

// GetUtmpNeedUpdate returns UTMP->UTMPneedupdate
func (c *SHMClient) GetUtmpNeedUpdate() int {
	if c == nil {
		return 0
	}
	return int(C.get_utmp_needupdate())
}

// SetUtmpNeedUpdate sets UTMP->UTMPneedupdate
func (c *SHMClient) SetUtmpNeedUpdate(val int) {
	if c == nil {
		return
	}
	C.set_utmp_needupdate(C.int(val))
}

// GetUtmpNumber returns UTMP->UTMPnumber
func (c *SHMClient) GetUtmpNumber() int {
	if c == nil {
		return 0
	}
	return int(C.get_utmp_number())
}

type UtmpStatus struct {
	Uptime     time.Time
	Number     int
	Busystate  int
	NeedUpdate int
}

// GetUtmpStatus returns status of UTMP
func (c *SHMClient) GetUtmpStatus() UtmpStatus {
	if c == nil {
		return UtmpStatus{}
	}
	var cUptime C.time_t
	var cNumber, cBusystate, cNeedupdate C.int
	C.get_utmp_status(&cUptime, &cNumber, &cBusystate, &cNeedupdate)
	return UtmpStatus{
		Uptime:     time.Unix(int64(cUptime), 0),
		Number:     int(cNumber),
		Busystate:  int(cBusystate),
		NeedUpdate: int(cNeedupdate),
	}
}

// PurgeUtmpSlot purges an online session in SHM slot atomically
func (c *SHMClient) PurgeUtmpSlot(slot int) {
	if c == nil || slot < 0 {
		return
	}
	C.purge_utmp_slot(C.int(slot))
}

// FixUtmpUserTable fixes circular or invalid references in SHM utmp_user table
func (c *SHMClient) FixUtmpUserTable() int {
	if c == nil {
		return 0
	}
	return int(C.fix_utmp_user_table())
}

// RebuildUtmpUser rebuilds the utmp_user table from active sessions
func (c *SHMClient) RebuildUtmpUser() {
	if c == nil {
		return
	}
	C.rebuild_utmp_user()
}

// GetHotBoardBIDs returns list of hotboard bids from SHM->HBcache
func (c *SHMClient) GetHotBoardBIDs(max int) []int {
	if c == nil || max <= 0 {
		return nil
	}
	buf := make([]C.int, max)
	n := int(C.get_hotboards(&buf[0], C.int(max)))
	if n <= 0 {
		return nil
	}
	res := make([]int, n)
	for i := 0; i < n; i++ {
		res[i] = int(buf[i])
	}
	return res
}

type UtmpCandidate struct {
	Slot          int
	PID           int
	Person        int
	UserID        string
	LastAct       time.Time
	IdleSec       int
	FriendTotal   int
	Mode          int
	BrcID         int
	IsValidUserID bool
	UserExists    bool
}

// GetUtmpCandidates fetches candidate session information from SHM for utmpfix
func (c *SHMClient) GetUtmpCandidates() []UtmpCandidate {
	if c == nil {
		return nil
	}
	total := int(C.get_ushm_size())
	if total <= 0 {
		return nil
	}
	cCandidates := make([]C.cgo_utmp_candidate_t, total)
	var count C.int
	if C.get_utmp_candidates(&cCandidates[0], C.int(total), &count) == 0 || count <= 0 {
		return nil
	}
	n := int(count)
	res := make([]UtmpCandidate, n)
	for i := 0; i < n; i++ {
		cand := &cCandidates[i]
		res[i] = UtmpCandidate{
			Slot:          int(cand.slot),
			PID:           int(cand.pid),
			Person:        int(cand.person),
			UserID:        C.GoString(&cand.userid[0]),
			LastAct:       time.Unix(int64(cand.lastact), 0),
			IdleSec:       int(cand.idle_sec),
			FriendTotal:   int(cand.friendtotal),
			Mode:          int(cand.mode),
			BrcID:         int(cand.brc_id),
			IsValidUserID: cand.is_userid_valid != 0,
			UserExists:    cand.user_exists != 0,
		}
	}
	return res
}

// Fn2Aidu converts a post filename (e.g. "M.1792562949.A.8CB") to uint64 aidu_t
func Fn2Aidu(fn string) uint64 {
	cStr := C.CString(fn)
	defer C.free(unsafe.Pointer(cStr))
	return uint64(C.fn2aidu(cStr))
}

// Aidu2Fn converts a uint64 aidu_t to post filename (e.g. "M.1792562949.A.8CB")
func Aidu2Fn(aid uint64) string {
	var buf [64]C.char
	C.aidu2fn(&buf[0], C.aidu_t(aid))
	return C.GoString(&buf[0])
}

// UserResolver looks up accounts by user ID or person ID (in the person
// SHM), and those old records name by slot (Slots, the table of legacy
// slots, nil once none are kept), for the users named in legacy records.
type UserResolver struct {
	shm   *SHMClient
	Slots *legacyslots.Table
}

// NewUserResolver returns a UserResolver using the attached SHM.
func NewUserResolver(c *SHMClient) *UserResolver {
	return &UserResolver{shm: c}
}

// LookupAccount returns the userid and nickname (in UTF-8) of the live
// account of person id.
func (r *UserResolver) LookupAccount(id uint32) (string, string, bool) {
	p, ok := LookupPersonID(id)
	if !ok {
		return "", "", false
	}
	var nick [64]C.char
	if C.person_nickname(C.uint32_t(id), &nick[0], C.int(len(nick))) != 0 {
		return p.UserID, "", true
	}
	nickname := C.GoString(&nick[0])
	if StorageIsBig5() {
		nickname = Big5ToUTF8([]byte(nickname))
	}
	return p.UserID, nickname, true
}

// PersonOfAccount returns the person ID of the account made in old slot
// usernum at firstlogin, deleted accounts too.
func (r *UserResolver) PersonOfAccount(usernum int, firstlogin uint32) (uint32, bool) {
	if firstlogin == 0 {
		return 0, false
	}
	return r.Slots.Person(usernum, firstlogin)
}

// PersonAt returns the person who had old slot usernum at time t.
func (r *UserResolver) PersonAt(usernum int, t int64) (uint32, bool) {
	return r.Slots.PersonAt(usernum, t)
}

// LookupPersonName returns the userid of the account of person id.
func (r *UserResolver) LookupPersonName(id uint32) (string, bool) {
	p, ok := LookupPersonID(id)
	return p.UserID, ok
}

// LookupUserid returns the person ID and firstlogin of the account userid.
func (r *UserResolver) LookupUserid(userid string) (uint32, uint32, bool) {
	if p, ok := LookupPerson(userid); ok {
		return p.ID, p.Firstlogin, true
	}
	return 0, 0, false
}

// StorageIsBig5 tells if files on disk are in Big5 (UAO); otherwise UTF-8.
func StorageIsBig5() bool {
	return C.get_storage_is_big5() != 0
}

// MBIsBig5 tells if strings in memory (e.g. fileheader_t) are in Big5
// (UAO); otherwise UTF-8.
func MBIsBig5() bool {
	return C.get_mb_is_big5() != 0
}

// MyHostname returns MYHOSTNAME.
func MyHostname() string {
	return C.GoString(C.get_myhostname())
}

// RelayServer returns RELAY_SERVER_IP, the default SMTP relay.
func RelayServer() string {
	return C.GoString(C.get_relay_server())
}

// BBSName returns BBSNAME, in the memory encoding.
func BBSName() []byte {
	return []byte(C.GoString(C.get_bbsname()))
}

// BBSEName returns BBSENAME, the ASCII name of the site.
func BBSEName() string {
	return C.GoString(C.get_bbsename())
}

// LoadMailUser finds userid (case insensitive). It returns the person ID (0 if
// there is no such user), the userid as registered, and if the user
// rejects mails from outside. SHM must be attached.
func LoadMailUser(userid string) (int, string, bool) {
	cid := C.CString(userid)
	defer C.free(unsafe.Pointer(cid))
	var out [C.IDLEN + 1]C.char
	var rejects C.int
	uid := int(C.get_mail_user(cid, &out[0], &rejects))
	if uid < 1 {
		return 0, "", false
	}
	return uid, C.GoString(&out[0]), rejects != 0
}

// UserPublished is the firstlogin of the account of userid (Lemmy's
// person.published), and false if there is no such user.
func UserPublished(userid string) (uint32, bool) {
	cid := C.CString(userid)
	defer C.free(unsafe.Pointer(cid))
	var out C.uint32_t
	if C.get_user_firstlogin(cid, &out) < 1 {
		return 0, false
	}
	return uint32(out), true
}

// DeliverHomeMail puts a mail in the mailbox of userid (as registered) and
// alerts the user if online: through mailbox.svc with CONFIG_MAILBOX. owner
// and title are in the memory encoding, content in the storage encoding.
// The working directory must be BBSHOME.
func DeliverHomeMail(userid string, owner, title, content []byte) error {
	if MailboxEnabled() {
		c := fhdr.Codec{StorageUTF8: !StorageIsBig5(), MBUTF8: !MBIsBig5()}
		return DeliverMailboxUTF8(userid, c.ImportText(owner), c.ImportText(title),
			string(c.ImportContent(content)))
	}
	cid := C.CString(userid)
	defer C.free(unsafe.Pointer(cid))
	cowner := C.CString(string(owner))
	defer C.free(unsafe.Pointer(cowner))
	ctitle := C.CString(string(title))
	defer C.free(unsafe.Pointer(ctitle))
	var ccontent *C.char
	if len(content) > 0 {
		ccontent = (*C.char)(C.CBytes(content))
		defer C.free(unsafe.Pointer(ccontent))
	}
	if C.deliver_home_mail(cid, cowner, ctitle, ccontent, C.size_t(len(content))) != 0 {
		return fmt.Errorf("cannot deliver the mail to %s", userid)
	}
	return nil
}

// MailboxEnabled tells if mailbox.svc keeps the mailboxes (CONFIG_MAILBOX).
func MailboxEnabled() bool { return C.mailbox_enabled() != 0 }

// AllPostBoard is the board that lists the posts of all boards (BN_ALLPOST).
func AllPostBoard() string { return C.GoString(C.allpost_board()) }

// FileHeader is a fileheader_t in the memory encoding.
type FileHeader [C.sizeof_fileheader_t]byte

func (h *FileHeader) c() *C.fileheader_t { return (*C.fileheader_t)(unsafe.Pointer(&h[0])) }

// validHome guards the asserts of sethome*().
func validHome(userid string) error {
	cid := C.CString(userid)
	defer C.free(unsafe.Pointer(cid))
	if C.is_validuserid(cid) == 0 {
		return fmt.Errorf("invalid userid %q", userid)
	}
	return nil
}

// StampHomeMail makes a new empty M.* file in the home of userid (as
// registered) and returns its path and the header with its file name,
// date and modified time. The working directory must be BBSHOME.
func StampHomeMail(userid string) (string, FileHeader, error) {
	var fh FileHeader
	if err := validHome(userid); err != nil {
		return "", fh, err
	}
	cid := C.CString(userid)
	defer C.free(unsafe.Pointer(cid))
	var buf [C.PATHLEN]C.char
	if C.home_mail_stamp(cid, &buf[0], fh.c()) != 0 {
		return "", fh, fmt.Errorf("cannot stamp a mail in the home of %s", userid)
	}
	return C.GoString(&buf[0]), fh, nil
}

// HomeFile is the path of fname in the home of userid.
func HomeFile(userid, fname string) string {
	if validHome(userid) != nil || fname == "" || strings.ContainsAny(fname, "/") {
		return ""
	}
	cid := C.CString(userid)
	defer C.free(unsafe.Pointer(cid))
	cf := C.CString(fname)
	defer C.free(unsafe.Pointer(cf))
	var buf [C.PATHLEN]C.char
	C.sethomefile(&buf[0], cid, cf)
	return C.GoString(&buf[0])
}

func homeDir(userid string) (*C.char, error) {
	if err := validHome(userid); err != nil {
		return nil, err
	}
	cid := C.CString(userid)
	defer C.free(unsafe.Pointer(cid))
	buf := (*C.char)(C.malloc(C.PATHLEN))
	C.sethomedir(buf, cid)
	return buf, nil
}

// AppendHomeDir appends fh to the .DIR of userid.
func AppendHomeDir(userid string, fh *FileHeader) error {
	dir, err := homeDir(userid)
	if err != nil {
		return err
	}
	defer C.free(unsafe.Pointer(dir))
	if C.append_fileheader(dir, fh.c()) < 0 {
		return fmt.Errorf("cannot append to %s", C.GoString(dir))
	}
	return nil
}

// ReadHomeDir reads the whole .DIR of userid (none if missing).
func ReadHomeDir(userid string) ([]FileHeader, error) {
	dir, err := homeDir(userid)
	if err != nil {
		return nil, err
	}
	defer C.free(unsafe.Pointer(dir))
	n := int(C.get_num_records(dir, C.sizeof_fileheader_t))
	if n <= 0 {
		return nil, nil
	}
	fhs := make([]FileHeader, n)
	got := int(C.get_fileheaders(dir, fhs[0].c(), 1, C.size_t(n)))
	if got < 0 {
		return nil, fmt.Errorf("cannot read %s", C.GoString(dir))
	}
	return fhs[:got], nil
}

// PostTime is a post of a board: the time in its file name and when it was
// last changed.
type PostTime struct{ Create, Modified uint32 }

// BoardPostTimes reads the posts of board bname from its .DIR, newest
// first (none if missing). The working directory must be BBSHOME.
func BoardPostTimes(bname string) ([]PostTime, error) {
	if bname == "" || strings.ContainsAny(bname, "/.") {
		return nil, fmt.Errorf("bad board name %q", bname)
	}
	cb := C.CString(bname)
	defer C.free(unsafe.Pointer(cb))
	cf := C.CString(C.FN_DIR)
	defer C.free(unsafe.Pointer(cf))
	var dir [C.PATHLEN]C.char
	C.setbfile(&dir[0], cb, cf)
	n := int(C.get_num_records(&dir[0], C.sizeof_fileheader_t))
	if n <= 0 {
		return nil, nil
	}
	fhs := make([]FileHeader, n)
	got := int(C.get_fileheaders(&dir[0], fhs[0].c(), 1, C.size_t(n)))
	if got < 0 {
		return nil, fmt.Errorf("cannot read %s", C.GoString(&dir[0]))
	}
	out := make([]PostTime, 0, got)
	for i := got - 1; i >= 0; i-- {
		h := fhs[i].c()
		out = append(out, PostTime{uint32(C.get_fhdr_stamp_ts(&h.filename[0])), uint32(h.modified)})
	}
	return out, nil
}

// findHomeDir is the index (1-based) of filename in fhs, or 0.
func findHomeDir(fhs []FileHeader, filename string) int {
	for i := range fhs {
		if C.GoString((*C.char)(unsafe.Pointer(&fhs[i][0]))) == filename {
			return i + 1
		}
	}
	return 0
}

// ReplaceHomeDir replaces the record of the .DIR of userid with the file
// name of fh.
func ReplaceHomeDir(userid string, fh *FileHeader) error {
	fhs, err := ReadHomeDir(userid)
	if err != nil {
		return err
	}
	name := C.GoString((*C.char)(unsafe.Pointer(&fh[0])))
	i := findHomeDir(fhs, name)
	if i == 0 {
		return fmt.Errorf("no %s in the .DIR of %s", name, userid)
	}
	dir, err := homeDir(userid)
	if err != nil {
		return err
	}
	defer C.free(unsafe.Pointer(dir))
	if C.substitute_fileheader(dir, unsafe.Pointer(fh.c()), unsafe.Pointer(fh.c()), C.int(i)) != 0 {
		return fmt.Errorf("cannot replace %s in the .DIR of %s", name, userid)
	}
	return nil
}

// RemoveHomeDir removes the records of the .DIR of userid with these file
// names.
func RemoveHomeDir(userid string, filenames []string) error {
	fhs, err := ReadHomeDir(userid)
	if err != nil {
		return err
	}
	drop := map[string]bool{}
	for _, f := range filenames {
		drop[f] = true
	}
	dir, err := homeDir(userid)
	if err != nil {
		return err
	}
	defer C.free(unsafe.Pointer(dir))
	// From the end, so the indexes before stay.
	for i := len(fhs) - 1; i >= 0; i-- {
		if !drop[C.GoString((*C.char)(unsafe.Pointer(&fhs[i][0])))] {
			continue
		}
		if C.delete_fileheader(dir, unsafe.Pointer(fhs[i].c()), C.int(i+1)) != 0 {
			return fmt.Errorf("cannot remove a record from the .DIR of %s", userid)
		}
	}
	return nil
}

// WriteHomeDir writes the whole .DIR of userid at once.
func WriteHomeDir(userid string, fhs []FileHeader) error {
	if err := validHome(userid); err != nil {
		return err
	}
	cid := C.CString(userid)
	defer C.free(unsafe.Pointer(cid))
	var p *C.fileheader_t
	if len(fhs) > 0 {
		p = fhs[0].c()
	}
	if C.home_dir_write(cid, p, C.int(len(fhs))) != 0 {
		return fmt.Errorf("cannot write the .DIR of %s", userid)
	}
	return nil
}

// AlertNewMail tells the sessions of userid of a new mail. SHM must be
// attached.
func AlertNewMail(userid string) {
	cid := C.CString(userid)
	defer C.free(unsafe.Pointer(cid))
	C.home_mail_alert(cid)
}

// DeliverMailboxUTF8 puts a mail given in UTF-8 in the mailbox of userid
// (as registered) kept by mailbox.svc (CONFIG_MAILBOX only), which keeps it
// in UTF-8 and alerts the user if online.
func DeliverMailboxUTF8(userid, owner, title, content string) error {
	sock := filepath.Join(BBSHome(), "run", "mailbox.svc.sock")
	conn, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return fmt.Errorf("mailbox.svc: %v", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	w := bufio.NewWriter(conn)
	// service/mailbox/README.md; pttbbs/mailbox/client is not used, so this
	// package does not pull in its database.
	fmt.Fprintf(w, "CREATE_PRIVATE_MESSAGE %s - %s 0 0 %d %d %d\n", userid, userid,
		len(owner), len(title), len(content))
	w.WriteString(owner)
	w.WriteString(title)
	w.WriteString(content)
	if err := w.Flush(); err != nil {
		return fmt.Errorf("mailbox.svc: %v", err)
	}
	if uc, ok := conn.(*net.UnixConn); ok {
		uc.CloseWrite()
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return fmt.Errorf("mailbox.svc: %v", err)
	}
	if line = strings.TrimRight(line, "\n"); line != "OK" && !strings.HasPrefix(line, "OK ") {
		return fmt.Errorf("mailbox.svc: %s", line)
	}
	return nil
}
