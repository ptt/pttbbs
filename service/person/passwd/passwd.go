// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package passwd keeps the records of the accounts (userec_t) for
// person.svc, writes the person SHM of the BBS through libcmbbs, and reads
// .PASSWDS of older sites to import their accounts.
package passwd

/*
#include <fcntl.h>
#include <sys/stat.h>
#include <stddef.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include "cmbbs.h"
#include "common.h"
#include "perm.h"
#include "person_shm.h"

static int p_max_users(void) { return MAX_USERS; }
static int p_rec_size(void) { return (int)sizeof(userec_t); }
static int p_off_userid(void) { return (int)offsetof(userec_t, userid); }
static int p_off_firstlogin(void) { return (int)offsetof(userec_t, firstlogin); }
static int p_off_person_id(void) { return (int)offsetof(userec_t, person_id); }
static int p_idlen(void) { return IDLEN; }
static int p_off_userlevel(void) { return (int)offsetof(userec_t, userlevel); }
static int p_off_u_2fa(void) { return (int)offsetof(userec_t, u_2fa); }
static int p_off_money(void) { return (int)offsetof(userec_t, money); }

// Puts the counters person.svc keeps into the record dst.
static void p_copy_counters(void *dst, unsigned int logindays, unsigned int posts,
                            int badpost, int vl_count, unsigned int tvl,
                            unsigned int trb, unsigned int lastlogin,
                            unsigned int lastseen, const char *lasthost, int money) {
    userec_t u;
    memset(&u, 0, sizeof(u));
    u.numlogindays = logindays;
    u.numposts = posts;
    u.badpost = (uint8_t)badpost;
    u.vl_count = (uint16_t)vl_count;
    u.timeviolatelaw = (time4_t)tvl;
    u.timeremovebadpost = (time4_t)trb;
    u.lastlogin = (time4_t)lastlogin;
    u.lastseen = (time4_t)lastseen;
    strlcpy(u.lasthost, lasthost, sizeof(u.lasthost));
    u.money = money;
    userec_copy_counters((userec_t *)dst, &u);
}

#define P_OFF(f) static int p_off_##f(void) { return (int)offsetof(userec_t, f); }
P_OFF(numlogindays) P_OFF(numposts) P_OFF(badpost) P_OFF(vl_count)
P_OFF(timeviolatelaw) P_OFF(timeremovebadpost) P_OFF(lastlogin) P_OFF(lastseen)
static int p_off_lasthost(void) { return (int)offsetof(userec_t, lasthost); }
static int p_len_lasthost(void) { return (int)sizeof(((userec_t *)0)->lasthost); }
#define P_FIELD(f) P_OFF(f) \
    static int p_len_##f(void) { return (int)sizeof(((userec_t *)0)->f); }
P_FIELD(email) P_FIELD(justify) P_FIELD(realname) P_FIELD(address)
P_FIELD(career) P_OFF(over_18) P_OFF(ua_version)
P_FIELD(nickname) P_FIELD(myangel)
P_OFF(uflag) P_OFF(loginview) P_OFF(signature) P_OFF(comment_theme) P_OFF(chatmsg)
P_OFF(invisible) P_OFF(timesetangel) P_OFF(timeplayangel) P_OFF(exmailbox)
P_OFF(five_win) P_OFF(five_lose) P_OFF(five_tie) P_OFF(chc_win) P_OFF(chc_lose)
P_OFF(chc_tie) P_OFF(chess_elo_rating) P_OFF(role)
extern SHM_t *SHM;

// The entry of the person SHM of the record rec (named to if not NULL).
static int p_shm_put(const void *rec, const char *to) {
    const userec_t *u = rec;
    person_shm_entry_t e;
    if (!u->userid[0] || !u->person_id)
        return -1;
    memset(&e, 0, sizeof(e));
    e.person_id = u->person_id;
    e.published = time4_to_time(u->firstlogin);
    strlcpy(e.userid, to ? to : u->userid, sizeof(e.userid));
    e.bbs_userlevel = u->userlevel;
    e.bbs_role = u->role;
    return person_shm_put(&e);
}
static void p_copy_settings(void *dst, const void *src) {
    userec_copy_settings((userec_t *)dst, (const userec_t *)src);
}
static void p_copy_registration(void *dst, const void *src) {
    userec_copy_registration((userec_t *)dst, (const userec_t *)src);
}
static void p_to_storage(void *u) { userec_mem_to_storage((userec_t *)u); }
static int p_off_pw_fhash(void) { return (int)offsetof(userec_t, pw_fhash); }
static int p_len_pw_fhash(void) { return (int)sizeof(((userec_t *)0)->pw_fhash); }
static int p_off_pw_bhash(void) { return (int)offsetof(userec_t, pw_bhash); }
static int p_len_pw_bhash(void) { return (int)sizeof(((userec_t *)0)->pw_bhash); }

// checkuser_passwd() wipes plain.
static int p_check_passwd(const void *rec, char *plain) {
    return checkuser_passwd((const userec_t *)rec, plain);
}

// Who must have 2FA to log in on the web: the staff of the whole site.
static unsigned int p_totp_perms(void) {
    return PERM_SYSOP | PERM_ACCOUNTS | PERM_BOARDS | PERM_BBSADM |
           PERM_POLICE_MAN | PERM_ACCTREG;
}
static unsigned int p_perm_site_admin(void) { return PERM_SITE_ADMIN; }
static unsigned int p_perm_admin_only(void) { return PERM_ADMIN_ONLY; }
static unsigned int p_perm_accept_set(void) {
    return PERM_DEFAULT | PERM_ACCEPTED | PERM_POST;
}
static unsigned int p_perm_need_approval(void) { return PERM_NEED_APPROVAL; }

// The .otpauth of userid, field by field (p_totp_*), and written back.
static int p_load_totp(const char *userid, user_2fa_t *t) {
    return user_load_2fa(userid, t) && t->enabled;
}
static const char *p_totp_code(const user_2fa_t *t, int i) { return t->backup_codes[i]; }
static int p_totp_used(const user_2fa_t *t, int i) { return t->backup_used[i]; }
static void p_totp_set(user_2fa_t *t, int i, const char *code, int used) {
    strlcpy(t->backup_codes[i], code, sizeof(t->backup_codes[i]));
    t->backup_used[i] = (short)used;
}
static int p_max_backup(void) { return MAX_BACKUP_CODES; }
// The home may not be made yet (a new account): .otpauth goes in it.
static int p_save_totp(const char *userid, const user_2fa_t *t) {
    char home[PATHLEN];
    sethomepath(home, userid);
    mkdir(home, 0755);
    return user_save_2fa(userid, t);
}
static const char *p_fn_passwd(void) { return FN_PASSWD; }
*/
import "C"

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unsafe"

	"bof-site/cbbs"
	"bof-site/big5uao"
	"bof/service/person/store"
)

var (
	RecordSize    = int(C.p_rec_size())
	MaxUsers      = int(C.p_max_users())
	offUserID     = int(C.p_off_userid())
	offFirstlogin = int(C.p_off_firstlogin())
	offPersonID   = int(C.p_off_person_id())
	idLen         = int(C.p_idlen())
	offUserlevel  = int(C.p_off_userlevel())
	offU2FA       = int(C.p_off_u_2fa())
	offMoney      = int(C.p_off_money())
	offLoginDays  = int(C.p_off_numlogindays())
	offPosts      = int(C.p_off_numposts())
	offBadpost    = int(C.p_off_badpost())
	offVLCount    = int(C.p_off_vl_count())
	offTVL        = int(C.p_off_timeviolatelaw())
	offTRB        = int(C.p_off_timeremovebadpost())
	offLastLogin  = int(C.p_off_lastlogin())
	offLastSeen   = int(C.p_off_lastseen())
	offLastHost   = int(C.p_off_lasthost())
	lenLastHost   = int(C.p_len_lasthost())
	offPwFhash    = int(C.p_off_pw_fhash())
	lenPwFhash    = int(C.p_len_pw_fhash())
	offPwBhash    = int(C.p_off_pw_bhash())
	lenPwBhash    = int(C.p_len_pw_bhash())
	regText       = [...][2]int{
		{int(C.p_off_email()), int(C.p_len_email())},
		{int(C.p_off_justify()), int(C.p_len_justify())},
		{int(C.p_off_realname()), int(C.p_len_realname())},
		{int(C.p_off_address()), int(C.p_len_address())},
		{int(C.p_off_career()), int(C.p_len_career())},
	}
	offNickname  = [2]int{int(C.p_off_nickname()), int(C.p_len_nickname())}
	offMyAngel   = [2]int{int(C.p_off_myangel()), int(C.p_len_myangel())}
	offUFlag     = int(C.p_off_uflag())
	offLoginView = int(C.p_off_loginview())
	offSignature = int(C.p_off_signature())
	offTheme     = int(C.p_off_comment_theme())
	offChatmsg   = int(C.p_off_chatmsg())
	offInvisible = int(C.p_off_invisible())
	offSetAngel  = int(C.p_off_timesetangel())
	offPlayAngel = int(C.p_off_timeplayangel())
	offExMailbox = int(C.p_off_exmailbox())
	offFive      = [3]int{int(C.p_off_five_win()), int(C.p_off_five_lose()), int(C.p_off_five_tie())}
	offChc       = [3]int{int(C.p_off_chc_win()), int(C.p_off_chc_lose()), int(C.p_off_chc_tie())}
	offElo       = int(C.p_off_chess_elo_rating())
	offRole      = int(C.p_off_role())
	offOver18    = int(C.p_off_over_18())
	offUAVersion = int(C.p_off_ua_version())
	// TOTPPerms are the userlevels that must have 2FA to log in on the web.
	TOTPPerms        = uint32(C.p_totp_perms())
	PermSiteAdmin    = uint32(C.p_perm_site_admin())
	PermAdminOnly    = uint32(C.p_perm_admin_only())
	PermAcceptSet    = uint32(C.p_perm_accept_set())
	PermNeedApproval = uint32(C.p_perm_need_approval())
	ErrNoSHM       = errors.New("no SHM of the BBS")
	ErrRecordSize  = errors.New("bad userec_t size")
	ErrOtpauth     = errors.New("cannot write .otpauth")
	ErrUnavailable = errors.New("no records")
)

// Fields are what person.svc reads of a userec_t.
type Fields struct {
	UserID     string
	Firstlogin uint32
	PersonID   uint32
	Userlevel  uint32
	Role       uint32
	TwoFA      uint8 // u_2fa: U_2FA_OFF, _ALWAYS, _NEWIP
	// PasswordFP tells the password apart (a hash of its hashes).
	PasswordFP string
	LastHost   string
	Money      int32
	// The counters, as person.svc keeps them (times widened, unsigned).
	Counters     store.Counters
	Registration store.Registration
	Settings     store.Settings
	Extra        store.Extra
}

// regFields are the text fields of a registration, as regText has them.
func regFields(r *store.Registration) [5]*store.Text {
	return [5]*store.Text{&r.Email, &r.Justify, &r.Realname, &r.Address, &r.Career}
}

// MatchID reports whether rec is a live userec_t belonging to id, without
// hashing passwords or allocating the rest of Fields.
func MatchID(rec []byte, id uint32) bool {
	return len(rec) == RecordSize && rec[offUserID] != 0 &&
		binary.LittleEndian.Uint32(rec[offPersonID:]) == id
}

// UserSpec describes a new account to encode into a userec_t record.
type UserSpec struct {
	UserID       string `json:"userid"`
	Email        string `json:"email"`
	Nickname     string `json:"nickname"`
	Realname     string `json:"realname"`
	Address      string `json:"address"`
	Career       string `json:"career"`
	Justify      string `json:"justify"`
	Userlevel    uint32 `json:"userlevel"`
	Role         uint32 `json:"role"`
	PasswordHash string `json:"password_hash"`
	FirstLogin   int64  `json:"first_login"`
	Over18       uint8  `json:"over_18"`
	Money        int32  `json:"money"`
}

// BuildRecord encodes spec into a userec_t record (memory encoding) for REGISTER.
func BuildRecord(spec UserSpec) ([]byte, error) {
	if spec.UserID == "" || len(spec.UserID) > idLen || strings.IndexByte(spec.UserID, 0) >= 0 {
		return nil, fmt.Errorf("invalid userid %q", spec.UserID)
	}
	if spec.FirstLogin < 0 || spec.FirstLogin > 0xffffffff {
		return nil, fmt.Errorf("invalid first_login %d", spec.FirstLogin)
	}
	first := spec.FirstLogin
	if first == 0 {
		first = time.Now().Unix()
	}
	rec := make([]byte, RecordSize)
	le := binary.LittleEndian
	copy(rec[offUserID:offUserID+idLen], spec.UserID)
	le.PutUint32(rec[offFirstlogin:], uint32(first))
	le.PutUint32(rec[offUserlevel:], spec.Userlevel)
	le.PutUint32(rec[offRole:], spec.Role)
	le.PutUint32(rec[offMoney:], uint32(spec.Money))
	rec[offOver18] = spec.Over18

	putText := func(off, n int, s string) {
		if s == "" {
			return
		}
		copy(rec[off:off+n-1], cutBig5(big5uao.Encode(s), n-1))
	}
	putRaw := func(off, n int, s string) {
		if s == "" {
			return
		}
		copy(rec[off:off+n-1], s)
	}
	putRaw(regText[0][0], regText[0][1], spec.Email)
	putText(regText[1][0], regText[1][1], spec.Justify)
	putText(regText[2][0], regText[2][1], spec.Realname)
	putText(regText[3][0], regText[3][1], spec.Address)
	putText(regText[4][0], regText[4][1], spec.Career)
	putText(offNickname[0], offNickname[1], spec.Nickname)
	if spec.PasswordHash != "" {
		putRaw(offPwFhash, lenPwFhash, spec.PasswordHash)
		putRaw(offPwBhash, lenPwBhash, spec.PasswordHash)
	}
	return rec, nil
}

// Parse reads the fields of rec, a userec_t.
func Parse(rec []byte) Fields {
	if len(rec) != RecordSize {
		return Fields{}
	}
	id := cstring(rec[offUserID : offUserID+idLen+1])
	le := binary.LittleEndian
	h := sha256.New()
	h.Write(rec[offPwFhash : offPwFhash+lenPwFhash])
	h.Write(rec[offPwBhash : offPwBhash+lenPwBhash])
	var reg store.Registration
	for i, t := range regFields(&reg) {
		*t = append(store.Text{}, cstring(rec[regText[i][0]:regText[i][0]+regText[i][1]])...)
	}
	reg.UAVersion = rec[offUAVersion]
	text := func(o [2]int) store.Text {
		return append(store.Text{}, cstring(rec[o[0]:o[0]+o[1]])...)
	}
	chess := func(o [3]int) store.Chess {
		return store.Chess{Win: int(le.Uint16(rec[o[0]:])), Lose: int(le.Uint16(rec[o[1]:])),
			Tie: int(le.Uint16(rec[o[2]:]))}
	}
	return Fields{
		Settings: store.Settings{
			DisplayName:  text(offNickname),
			ShowNSFW:     rec[offOver18],
			UFlag:        le.Uint32(rec[offUFlag:]),
			LoginView:    le.Uint32(rec[offLoginView:]),
			Signature:    rec[offSignature],
			CommentTheme: rec[offTheme],
			Pager:        rec[offChatmsg],
			Invisible:    rec[offInvisible],
		},
		Extra: store.Extra{
			MyAngel:        text(offMyAngel),
			TimeSetAngel:   int64(le.Uint32(rec[offSetAngel:])),
			TimePlayAngel:  int64(le.Uint32(rec[offPlayAngel:])),
			ExMailbox:      int64(le.Uint32(rec[offExMailbox:])),
			Five:           chess(offFive),
			Chc:            chess(offChc),
			ChessEloRating: int(le.Uint16(rec[offElo:])),
		},
		Registration: reg,
		UserID:       string(id),
		Firstlogin:   le.Uint32(rec[offFirstlogin:]),
		PersonID:     le.Uint32(rec[offPersonID:]),
		Userlevel:    le.Uint32(rec[offUserlevel:]),
		Role:         le.Uint32(rec[offRole:]),
		TwoFA:        rec[offU2FA],
		PasswordFP:   hex.EncodeToString(h.Sum(nil)[:8]),
		LastHost:     string(cstring(rec[offLastHost : offLastHost+lenLastHost])),
		Money:        int32(le.Uint32(rec[offMoney:])),
		Counters: store.Counters{
			Money: int64(int32(le.Uint32(rec[offMoney:]))),
			Moderation: store.Moderation{
				Badpost:           int(rec[offBadpost]),
				VLCount:           int(le.Uint16(rec[offVLCount:])),
				TimeViolateLaw:    int64(le.Uint32(rec[offTVL:])),
				TimeRemoveBadpost: int64(le.Uint32(rec[offTRB:])),
			},
			Activity: store.Activity{
				NumLoginDays: int64(le.Uint32(rec[offLoginDays:])),
				NumPosts:     int64(le.Uint32(rec[offPosts:])),
				LastLogin:    int64(le.Uint32(rec[offLastLogin:])),
				LastSeen:     int64(le.Uint32(rec[offLastSeen:])),
				LastHost:     string(cstring(rec[offLastHost : offLastHost+lenLastHost])),
			},
		},
	}
}

// cutBig5 cuts b to at most n bytes, not inside a Big5 character.
func cutBig5(b []byte, n int) []byte {
	i := 0
	for i < len(b) {
		w := 1
		if b[i] >= 0x80 {
			w = 2
		}
		if i+w > n {
			break
		}
		i += w
	}
	return b[:min(i, len(b))]
}

func cstring(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

// Local is where person.svc keeps the records, by person ID: nil (and no
// error) if it has none of account id.
type Local interface {
	Get(id uint32) ([]byte, error)
	Put(id uint32, rec []byte) error
	// Each calls fn with every record from from on, in order of ID.
	Each(from uint32, fn func(id uint32, rec []byte) bool) error
}

// Passwd is the records of the accounts (Local), the person SHM made from
// them, and .PASSWDS, read only to import the accounts of older sites.
type Passwd struct {
	path  string
	shmMu sync.Mutex // the person SHM has one writer at a time
	shmOn bool
	local Local
	recMu sync.Mutex // a change reads and writes a whole record
	// While the SHM is made again (ShmMake to ShmPrune): the IDs put or
	// removed since, which the scan must not overwrite and prune keeps.
	building bool
	seen     []byte
}

// mark notes id as seen by the build; p.shmMu is held.
func (p *Passwd) mark(id uint32) {
	if !p.building {
		return
	}
	if i := int(id >> 3); i >= len(p.seen) {
		p.seen = append(p.seen, make([]byte, max(i+1-len(p.seen), len(p.seen)))...)
	}
	p.seen[id>>3] |= 1 << (id & 7)
}

func (p *Passwd) isSeen(id uint32) bool {
	return int(id>>3) < len(p.seen) && p.seen[id>>3]&(1<<(id&7)) != 0
}

// SetLocal makes l the records.
func (p *Passwd) SetLocal(l Local) { p.local = l }

// StoreLocal keeps the records in person.db.
func StoreLocal(st *store.Store) Local { return storeLocal{st} }

type storeLocal struct{ st *store.Store }

func (l storeLocal) Get(id uint32) ([]byte, error) { return l.st.Local(id) }

func (l storeLocal) Put(id uint32, rec []byte) error { return l.st.PutLocalSync(id, rec) }

// PutNoSync is Put left unsynced, for imports that flush once at the end.
func (l storeLocal) PutNoSync(id uint32, rec []byte) error { return l.st.PutLocal(id, rec) }

func (l storeLocal) Each(from uint32, fn func(id uint32, rec []byte) bool) error {
	return l.st.Locals(from, fn)
}

// SetUserID writes the userid of account id (a rename).
func (p *Passwd) SetUserID(id uint32, userid string) error {
	if len(userid) > idLen {
		return ErrRecordSize
	}
	return p.modify(id, func(rec []byte) {
		f := rec[offUserID : offUserID+idLen+1]
		clear(f)
		copy(f, userid)
	})
}

// ShmMake makes the person SHM again for capacity accounts (not ready).
func (p *Passwd) ShmMake(capacity int) error {
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	p.building, p.seen = false, nil
	if C.person_shm_make(C.uint32_t(capacity)) != 0 {
		p.shmOn = false
		return errors.New("cannot make the person SHM")
	}
	p.shmOn, p.building = true, true
	return nil
}

// ShmPut puts the account of rec into the person SHM.
func (p *Passwd) ShmPut(rec []byte) error {
	if len(rec) != RecordSize {
		return ErrRecordSize
	}
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	if !p.shmOn {
		return nil
	}
	p.mark(binary.LittleEndian.Uint32(rec[offPersonID:]))
	return p.shmPut(rec)
}

// ShmFill puts rec, read by the scan of a build, unless its account was
// put or removed since the build began (then that is newer).
func (p *Passwd) ShmFill(rec []byte) error {
	if len(rec) != RecordSize {
		return ErrRecordSize
	}
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	id := binary.LittleEndian.Uint32(rec[offPersonID:])
	if !p.shmOn || p.isSeen(id) {
		return nil
	}
	p.mark(id)
	return p.shmPut(rec)
}

func (p *Passwd) shmPut(rec []byte) error {
	if C.p_shm_put(unsafe.Pointer(&rec[0]), nil) != 0 {
		return errors.New("person SHM full")
	}
	return nil
}

// ShmReady lets readers use the person SHM.
func (p *Passwd) ShmReady() {
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	if p.shmOn {
		C.person_shm_set_ready(1)
	}
}

// ShmRetire drops the person SHM (person.svc no longer keeps the accounts).
func (p *Passwd) ShmRetire() {
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	C.person_shm_retire()
	p.shmOn, p.building, p.seen = false, false, nil
}

// ShmRemove takes person id out of the person SHM (purged).
func (p *Passwd) ShmRemove(id uint32) {
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	if p.shmOn {
		p.mark(id)
		C.person_shm_remove(C.uint32_t(id))
	}
}

// ShmPrune ends a build: it removes the entries of the person SHM not put
// (or removed) since ShmMake.
func (p *Passwd) ShmPrune() int {
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	seen, building := p.seen, p.building
	p.building, p.seen = false, nil
	if !p.shmOn || !building {
		return 0
	}
	var ptr *C.uint8_t
	if len(seen) > 0 {
		ptr = (*C.uint8_t)(unsafe.Pointer(&seen[0]))
	}
	return int(C.person_shm_prune(ptr, C.size_t(len(seen))))
}

// ShmRename names account id to in the person SHM.
func (p *Passwd) ShmRename(id uint32, to string) {
	rec, err := p.Read(id)
	if err != nil {
		return
	}
	cs := C.CString(to)
	defer C.free(unsafe.Pointer(cs))
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	if p.shmOn {
		p.mark(id)
		C.p_shm_put(unsafe.Pointer(&rec[0]), cs)
	}
}

// Open attaches the SHM.
func Open() (*Passwd, error) {
	if _, err := bbs.AttachSHM(); err != nil {
		return nil, ErrNoSHM
	}
	return &Passwd{path: C.GoString(C.p_fn_passwd())}, nil
}

// Capacity is the most accounts there may be (MAX_USERS).
func (p *Passwd) Capacity() int { return MaxUsers }

// Count is the number of accounts in the person SHM.
func (p *Passwd) Count() int { return int(C.person_shm_count()) }

// Register keeps the new account rec (a userec_t in memory encoding) as
// account personID.
func (p *Passwd) Register(personID uint32, rec []byte) error {
	if len(rec) != RecordSize {
		return ErrRecordSize
	}
	buf := C.malloc(C.size_t(RecordSize))
	defer C.free(buf)
	stored := unsafe.Slice((*byte)(buf), RecordSize)
	copy(stored, rec)
	C.p_to_storage(buf)
	binary.LittleEndian.PutUint32(stored[offPersonID:], personID)
	p.recMu.Lock()
	defer p.recMu.Unlock()
	return p.write(personID, append([]byte(nil), stored...))
}

// Import keeps rec, a record of .PASSWDS (storage encoding), as the record
// of account id.
func (p *Passwd) Import(id uint32, rec []byte) error {
	if len(rec) != RecordSize {
		return ErrRecordSize
	}
	rec = append([]byte(nil), rec...)
	binary.LittleEndian.PutUint32(rec[offPersonID:], id)
	p.recMu.Lock()
	defer p.recMu.Unlock()
	// Unsynced when it can be: the caller flushes after a batch.
	if ns, ok := p.local.(interface{ PutNoSync(uint32, []byte) error }); ok {
		if err := ns.PutNoSync(id, rec); err != nil {
			return err
		}
		p.ShmPut(rec)
		return nil
	}
	return p.write(id, rec)
}

// modify changes the record of account id with fn and writes it back.
func (p *Passwd) modify(id uint32, fn func(rec []byte)) error {
	p.recMu.Lock()
	defer p.recMu.Unlock()
	rec, err := p.Read(id)
	if err != nil {
		return err
	}
	fn(rec)
	return p.write(id, rec)
}

// write keeps rec as the record of account id, and puts it into the person
// SHM; p.recMu is held.
func (p *Passwd) write(id uint32, rec []byte) error {
	if p.local == nil {
		return ErrUnavailable
	}
	if err := p.local.Put(id, rec); err != nil {
		return err
	}
	p.ShmPut(rec)
	return nil
}

// SetPassword writes pw_fhash and pw_bhash of account id, given as userec_t
// has them one after the other.
func (p *Passwd) SetPassword(id uint32, hashes []byte) error {
	if len(hashes) != lenPwFhash+lenPwBhash {
		return ErrRecordSize
	}
	return p.modify(id, func(rec []byte) {
		copy(rec[offPwFhash:offPwFhash+lenPwFhash], hashes[:lenPwFhash])
		copy(rec[offPwBhash:offPwBhash+lenPwBhash], hashes[lenPwFhash:])
	})
}

// SetCounters writes the copy of the counters (and the balance) of account id.
func (p *Passwd) SetCounters(id uint32, c *store.Counters) error {
	host := C.CString(c.LastHost)
	defer C.free(unsafe.Pointer(host))
	u32 := func(v int64) C.uint { return C.uint(uint32(min(max(v, 0), 1<<32-1))) }
	m := C.int(int32(min(max(c.Money, -1<<31), 1<<31-1)))
	return p.modify(id, func(rec []byte) {
		C.p_copy_counters(unsafe.Pointer(&rec[0]), u32(c.NumLoginDays), u32(c.NumPosts),
			C.int(c.Badpost), C.int(c.VLCount), u32(c.TimeViolateLaw), u32(c.TimeRemoveBadpost),
			u32(c.LastLogin), u32(c.LastSeen), host, m)
	})
}

// SetUserlevel writes the copy of the permissions of account id.
func (p *Passwd) SetUserlevel(id uint32, level uint32) error {
	return p.modify(id, func(rec []byte) {
		binary.LittleEndian.PutUint32(rec[offUserlevel:], level)
	})
}

// SetRegistration writes the copy of the registration of account id; text
// too long is cut where a Big5 character starts.
func (p *Passwd) SetRegistration(id uint32, r *store.Registration) error {
	buf := make([]byte, RecordSize)
	for i, t := range regFields(r) {
		off, n := regText[i][0], regText[i][1]
		copy(buf[off:off+n-1], cutBig5(*t, n-1))
	}
	buf[offUAVersion] = r.UAVersion
	return p.modify(id, func(rec []byte) {
		C.p_copy_registration(unsafe.Pointer(&rec[0]), unsafe.Pointer(&buf[0]))
	})
}

// SetSettings writes the copy of the settings and extra of account id.
func (p *Passwd) SetSettings(id uint32, st *store.Settings, x *store.Extra) error {
	buf := make([]byte, RecordSize)
	le := binary.LittleEndian
	text := func(o [2]int, t store.Text) { copy(buf[o[0]:o[0]+o[1]-1], cutBig5(t, o[1]-1)) }
	u16 := func(v int) uint16 { return uint16(min(max(v, 0), 1<<16-1)) }
	u32 := func(v int64) uint32 { return uint32(min(max(v, 0), 1<<32-1)) }
	chess := func(o [3]int, g store.Chess) {
		le.PutUint16(buf[o[0]:], u16(g.Win))
		le.PutUint16(buf[o[1]:], u16(g.Lose))
		le.PutUint16(buf[o[2]:], u16(g.Tie))
	}
	text(offNickname, st.DisplayName)
	le.PutUint32(buf[offUFlag:], st.UFlag)
	le.PutUint32(buf[offLoginView:], st.LoginView)
	buf[offSignature], buf[offTheme] = st.Signature, st.CommentTheme
	buf[offChatmsg], buf[offInvisible] = st.Pager, st.Invisible
	buf[offOver18] = st.ShowNSFW
	text(offMyAngel, x.MyAngel)
	le.PutUint32(buf[offSetAngel:], u32(x.TimeSetAngel))
	le.PutUint32(buf[offPlayAngel:], u32(x.TimePlayAngel))
	le.PutUint32(buf[offExMailbox:], u32(x.ExMailbox))
	chess(offFive, x.Five)
	chess(offChc, x.Chc)
	le.PutUint16(buf[offElo:], u16(x.ChessEloRating))
	return p.modify(id, func(rec []byte) {
		C.p_copy_settings(unsafe.Pointer(&rec[0]), unsafe.Pointer(&buf[0]))
	})
}

// SetRole writes the copy of the role of account id.
func (p *Passwd) SetRole(id uint32, role uint32) error {
	return p.modify(id, func(rec []byte) {
		binary.LittleEndian.PutUint32(rec[offRole:], role)
	})
}

// SetTwoFA writes the copy of the 2FA mode (u_2fa) of account id.
func (p *Passwd) SetTwoFA(id uint32, mode uint8) error {
	return p.modify(id, func(rec []byte) { rec[offU2FA] = mode })
}

// SetMoney writes the balance in the record of account id.
func (p *Passwd) SetMoney(id uint32, money int32) error {
	return p.modify(id, func(rec []byte) {
		binary.LittleEndian.PutUint32(rec[offMoney:], uint32(money))
	})
}

// Read returns the record of account id; store.ErrNotFound if none.
func (p *Passwd) Read(id uint32) ([]byte, error) {
	if p.local == nil {
		return nil, ErrUnavailable
	}
	rec, err := p.local.Get(id)
	if err == nil && rec == nil {
		err = store.ErrNotFound
	}
	return rec, err
}

// Scan calls fn with each record kept, in order of person ID.
func (p *Passwd) Scan(fn func(id uint32, rec []byte) error) error {
	if p.local == nil {
		return ErrUnavailable
	}
	var ferr error
	err := p.local.Each(0, func(id uint32, rec []byte) bool {
		ferr = fn(id, rec)
		return ferr == nil
	})
	return cmpOr(err, ferr)
}

// List calls fn with each record from person from on, in order of ID,
// until fn returns false.
func (p *Passwd) List(from uint32, fn func(id uint32, rec []byte) bool) error {
	if p.local == nil {
		return ErrUnavailable
	}
	return p.local.Each(from, fn)
}

// ScanDisk calls fn with each slot (1-based) of .PASSWDS that has an
// account, to import the accounts of an older site; an error wrapping
// os.ErrNotExist if no file.
func (p *Passwd) ScanDisk(fn func(uid int, rec []byte) error) error {
	f, err := os.Open(p.path)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, RecordSize)
	for uid := 1; uid <= MaxUsers; uid++ {
		if _, err := io.ReadFull(f, buf); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return fmt.Errorf("slot %d: %w", uid, err)
		}
		if buf[offUserID] == 0 {
			continue
		}
		if err := fn(uid, buf); err != nil {
			return err
		}
	}
	return nil
}

func cmpOr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// cstr copies b into C memory, NUL-terminated; free with wipe.
func cstr(b []byte) *C.char {
	p := (*C.char)(C.malloc(C.size_t(len(b) + 1)))
	buf := unsafe.Slice((*byte)(unsafe.Pointer(p)), len(b)+1)
	copy(buf, b)
	buf[len(b)] = 0
	return p
}

func wipe(p *C.char, n int) {
	clear(unsafe.Slice((*byte)(unsafe.Pointer(p)), n+1))
	C.free(unsafe.Pointer(p))
}

// CheckPassword tells whether password is that of rec (a userec_t), as the
// BBS checks it.
func (p *Passwd) CheckPassword(rec, password []byte) bool {
	if len(rec) != RecordSize || len(password) == 0 || bytes.IndexByte(password, 0) >= 0 {
		return false
	}
	r := C.CBytes(rec)
	defer C.free(r)
	pw := cstr(password)
	defer wipe(pw, len(password))
	return C.p_check_passwd(r, pw) != 0
}

// LoadTOTP reads the .otpauth of userid.
func (p *Passwd) LoadTOTP(userid string) (*store.TOTP, bool) {
	cs := C.CString(userid)
	defer C.free(unsafe.Pointer(cs))
	var t C.user_2fa_t
	defer C.explicit_bzero(unsafe.Pointer(&t), C.size_t(unsafe.Sizeof(t)))
	if C.p_load_totp(cs, &t) == 0 {
		return nil, false
	}
	out := &store.TOTP{Secret: C.GoString(&t.secret[0])}
	for i := 0; i < int(C.p_max_backup()); i++ {
		if c := C.GoString(C.p_totp_code(&t, C.int(i))); c != "" {
			out.Backup = append(out.Backup, store.BackupCode{Code: c, Used: C.p_totp_used(&t, C.int(i)) != 0})
		}
	}
	return out, true
}

// SaveTOTP writes the .otpauth of userid as the copy of t; nil removes it.
func (p *Passwd) SaveTOTP(userid string, t *store.TOTP) error {
	cs := C.CString(userid)
	defer C.free(unsafe.Pointer(cs))
	if t == nil {
		C.user_delete_2fa(cs)
		return nil
	}
	var u C.user_2fa_t
	defer C.explicit_bzero(unsafe.Pointer(&u), C.size_t(unsafe.Sizeof(u)))
	sec := C.CString(t.Secret)
	defer C.free(unsafe.Pointer(sec))
	C.strlcpy(&u.secret[0], sec, C.size_t(len(u.secret)))
	u.enabled = true
	for i, b := range t.Backup {
		if i >= int(C.p_max_backup()) {
			break
		}
		c := C.CString(b.Code)
		used := 0
		if b.Used {
			used = 1
		}
		C.p_totp_set(&u, C.int(i), c, C.int(used))
		C.free(unsafe.Pointer(c))
	}
	if C.p_save_totp(cs, &u) == 0 {
		return ErrOtpauth
	}
	return nil
}

// CheckTOTP tells whether code is the TOTP code of secret now.
func (p *Passwd) CheckTOTP(secret string, code []byte) bool {
	if len(code) == 0 || bytes.IndexByte(code, 0) >= 0 {
		return false
	}
	sec := C.CString(secret)
	defer wipe(sec, len(secret))
	cc := cstr(code)
	defer wipe(cc, len(code))
	return C.verify_2fa(sec, cc, 1) != 0
}

// LogAttempt logs a web login of userid from host as the BBS does (logins.bad,
// and the account's own on failures).
func (p *Passwd) LogAttempt(userid string, ok bool, host string) {
	cu, ch := C.CString(userid), C.CString(host)
	defer C.free(unsafe.Pointer(cu))
	defer C.free(unsafe.Pointer(ch))
	t, now := byte(' '), C.time4_t(time.Now().Unix())
	if !ok {
		t = '-'
	}
	C.logattempt(cu, C.char(t), now, ch)
	if ok {
		C.log_web_login(cu, now, ch)
	}
}
