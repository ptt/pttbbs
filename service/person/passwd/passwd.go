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

static unsigned int p_passwd_version(void) { return PASSWD_VERSION; }
static int p_off_version(void) { return (int)offsetof(userec_t, version); }
static int p_max_users(void) { return MAX_USERS; }
static int p_rec_size(void) { return (int)sizeof(userec_t); }
static int p_off_userid(void) { return (int)offsetof(userec_t, userid); }
static int p_off_firstlogin(void) { return (int)offsetof(userec_t, firstlogin); }
static int p_off_person_id(void) { return (int)offsetof(userec_t, person_id); }
static int p_idlen(void) { return IDLEN; }
static int p_off_userlevel(void) { return (int)offsetof(userec_t, userlevel); }
static int p_off_u_2fa(void) { return (int)offsetof(userec_t, u_2fa); }
static int p_off_money(void) { return (int)offsetof(userec_t, money); }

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

// The entry of the person SHM from individual fields (no userec_t needed).
static int p_shm_put_entry(uint32_t person_id, int64_t published, const char *userid,
                           uint32_t userlevel, uint32_t role, uint8_t show_nsfw,
                           uint8_t badpost, uint32_t numlogindays) {
    person_shm_entry_t e;
    if (!userid || !userid[0] || !person_id)
        return -1;
    memset(&e, 0, sizeof(e));
    e.person_id = person_id;
    e.published = published;
    strlcpy(e.userid, userid, sizeof(e.userid));
    e.bbs_userlevel = userlevel;
    e.bbs_role = role;
    e.show_nsfw = show_nsfw != 0;
    e.bbs_badpost = badpost;
    e.bbs_numlogindays = numlogindays;
    return person_shm_put(&e);
}

static int p_off_pw_fhash(void) { return (int)offsetof(userec_t, pw_fhash); }
static int p_len_pw_fhash(void) { return (int)sizeof(((userec_t *)0)->pw_fhash); }
static int p_off_pw_bhash(void) { return (int)offsetof(userec_t, pw_bhash); }
static int p_len_pw_bhash(void) { return (int)sizeof(((userec_t *)0)->pw_bhash); }

// checkuser_passwd() wipes plain.
static int p_check_passwd(const void *rec, char *plain) {
    return checkuser_passwd((const userec_t *)rec, plain);
}

static int p_check_hashes(const char *fhash, const char *bhash, char *plain) {
    userec_t u;
    memset(&u, 0, sizeof(u));
    if (fhash)
        strlcpy(u.pw_fhash, fhash, sizeof(u.pw_fhash));
    if (bhash)
        strlcpy(u.pw_bhash, bhash, sizeof(u.pw_bhash));
    int ok = checkuser_passwd(&u, plain);
    explicit_bzero(&u, sizeof(u));
    return ok;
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
	"bof-site/fhdr"
	"bof/service/person/store"
)

var (
	RecordSize    = int(C.p_rec_size())
	MaxUsers      = int(C.p_max_users())
	passwdVersion = uint32(C.p_passwd_version())
	offVersion    = int(C.p_off_version())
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
	ErrNoSHM         = errors.New("no SHM of the BBS")
	ErrRecordSize    = errors.New("bad userec_t size")
	ErrOtpauth       = errors.New("cannot write .otpauth")
	ErrUnavailable   = errors.New("no records")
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

// Account is the account spec tells of, for REGISTER.
func (spec *UserSpec) Account() (*store.Account, error) {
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
	a := &store.Account{Name: spec.UserID, Published: first, Userlevel: spec.Userlevel, Role: spec.Role,
		FHash: store.Text(spec.PasswordHash), BHash: store.Text(spec.PasswordHash)}
	a.Money = int64(spec.Money)
	a.ShowNSFW = spec.Over18
	a.Email = store.Text(spec.Email)
	a.Justify = store.Text(spec.Justify)
	a.Realname = store.Text(spec.Realname)
	a.Address = store.Text(spec.Address)
	a.Career = store.Text(spec.Career)
	a.DisplayName = store.Text(spec.Nickname)
	return a, nil
}

// Account is what rec, a userec_t, says of its account.
func (p *Passwd) Account(rec []byte) *store.Account { return AccountOf(rec) }

func AccountOf(rec []byte) *store.Account {
	if len(rec) != RecordSize {
		return &store.Account{}
	}
	f := parse(rec)
	return &store.Account{ID: f.PersonID, Name: f.UserID, Published: int64(f.Firstlogin),
		Userlevel: f.Userlevel, Role: f.Role, TwoFA: f.TwoFA,
		FHash:        text(rec, [2]int{offPwFhash, lenPwFhash}),
		BHash:        text(rec, [2]int{offPwBhash, lenPwBhash}),
		Registration: f.Registration, Settings: f.Settings, Extra: f.Extra, Counters: f.Counters}
}

// EncodeUserec builds a 512-byte userec_t from a (for archives and verification).
func EncodeUserec(a *store.Account) []byte {
	rec := make([]byte, RecordSize)
	binary.LittleEndian.PutUint32(rec[offVersion:], passwdVersion)
	PutAccount(rec, a)
	return rec
}

// ValidatePasswordHashes checks that DES/bcrypt hash lengths fit userec_t.
func ValidatePasswordHashes(fhash, bhash string) error {
	if len(fhash) >= lenPwFhash || len(bhash) >= lenPwBhash {
		return ErrRecordSize
	}
	return nil
}

// VerifyV7 compares a reconstructed Account's userec_t against the legacy 'l'
// record byte-by-byte. Password hashes, userlevel, role, u_2fa, and money must
// match unless 'l' was stale relative to an existing layout-6 row.
func VerifyV7(id uint32, oldRec []byte, a *store.Account, hadRow map[byte]bool) ([]string, error) {
	if len(oldRec) != RecordSize {
		return nil, fmt.Errorf("old record length %d != %d", len(oldRec), RecordSize)
	}
	newRec := EncodeUserec(a)
	if bytes.Equal(oldRec, newRec) {
		return nil, nil
	}
	seen := map[string]bool{}
	var diffs []string
	addDiff := func(cat string) {
		if !seen[cat] {
			seen[cat] = true
			diffs = append(diffs, cat)
		}
	}

	// 1. Strict checks: password hashes must match 100% (cstring equality).
	if !bytes.Equal(cstring(oldRec[offPwFhash:offPwFhash+lenPwFhash]), cstring(newRec[offPwFhash:offPwFhash+lenPwFhash])) {
		return nil, fmt.Errorf("pw_fhash mismatch")
	}
	if !bytes.Equal(cstring(oldRec[offPwBhash:offPwBhash+lenPwBhash]), cstring(newRec[offPwBhash:offPwBhash+lenPwBhash])) {
		return nil, fmt.Errorf("pw_bhash mismatch")
	}

	// 2. Compare byte-by-byte, classifying every differing offset.
	le := binary.LittleEndian
	inRange := func(i, off, n int) bool { return i >= off && i < off+n }
	inCStringTail := func(i, off, n int) bool {
		if !inRange(i, off, n) {
			return false
		}
		nul := bytes.IndexByte(oldRec[off:off+n], 0)
		return nul >= 0 && i >= off+nul
	}
	for i := 0; i < RecordSize; i++ {
		if oldRec[i] == newRec[i] {
			continue
		}
		switch {
		case inRange(i, offVersion, 4):
			addDiff("version")
		case inRange(i, offUserID, idLen+1):
			if inCStringTail(i, offUserID, idLen+1) {
				addDiff("pad_or_unused")
			} else {
				return nil, fmt.Errorf("userid mismatch at byte %d", i)
			}
		case inRange(i, offPersonID, 4):
			return nil, fmt.Errorf("person_id mismatch at byte %d", i)
		case inRange(i, offFirstlogin, 4):
			if le.Uint32(oldRec[offFirstlogin:]) == 0 {
				addDiff("firstlogin_zero")
			} else {
				return nil, fmt.Errorf("firstlogin mismatch at byte %d", i)
			}
		case inRange(i, offPwFhash, lenPwFhash), inRange(i, offPwBhash, lenPwBhash):
			// cstrings already verified equal; only garbage bytes after NUL differ.
			addDiff("pad_or_unused")
		case inRange(i, offUserlevel, 4), inRange(i, offRole, 4), i == offU2FA:
			if hadRow['w'] {
				addDiff("stale_l:w")
			} else {
				return nil, fmt.Errorf("perms/role/2fa mismatch without 'w' row at byte %d", i)
			}
		case inRange(i, offMoney, 4):
			if hadRow['$'] {
				addDiff("stale_l:$")
			} else {
				return nil, fmt.Errorf("money mismatch without '$' row at byte %d", i)
			}
		case i == offBadpost, inRange(i, offVLCount, 2), inRange(i, offTVL, 4), inRange(i, offTRB, 4):
			if hadRow['b'] {
				addDiff("stale_l:b")
			} else {
				return nil, fmt.Errorf("moderation mismatch without 'b' row at byte %d", i)
			}
		case inRange(i, offLoginDays, 4), inRange(i, offPosts, 4), inRange(i, offLastLogin, 4),
			inRange(i, offLastSeen, 4), inRange(i, offLastHost, lenLastHost):
			if inCStringTail(i, offLastHost, lenLastHost) {
				addDiff("pad_or_unused")
			} else if hadRow['c'] {
				addDiff("stale_l:c")
			} else {
				return nil, fmt.Errorf("activity mismatch without 'c' row at byte %d", i)
			}
		case inRange(i, regText[0][0], regText[0][1]), inRange(i, regText[1][0], regText[1][1]),
			inRange(i, regText[2][0], regText[2][1]), inRange(i, regText[3][0], regText[3][1]),
			inRange(i, regText[4][0], regText[4][1]), i == offUAVersion:
			if hadRow['r'] {
				addDiff("stale_l:r")
			} else {
				addDiff("text_norm_or_pad")
			}
		case inRange(i, offNickname[0], offNickname[1]), inRange(i, offUFlag, 4),
			inRange(i, offLoginView, 4), i == offSignature, i == offTheme,
			i == offChatmsg, i == offInvisible, i == offOver18:
			if hadRow['o'] {
				addDiff("stale_l:o")
			} else {
				addDiff("text_norm_or_pad")
			}
		case inRange(i, offMyAngel[0], offMyAngel[1]), inRange(i, offSetAngel, 4),
			inRange(i, offPlayAngel, 4), inRange(i, offExMailbox, 4),
			inRange(i, offFive[0], 2), inRange(i, offFive[1], 2), inRange(i, offFive[2], 2),
			inRange(i, offChc[0], 2), inRange(i, offChc[1], 2), inRange(i, offChc[2], 2),
			inRange(i, offElo, 2):
			if hadRow['x'] {
				addDiff("stale_l:x")
			} else if inCStringTail(i, offMyAngel[0], offMyAngel[1]) {
				addDiff("pad_or_unused")
			} else {
				addDiff("text_norm_or_pad")
			}
		default:
			addDiff("pad_or_unused")
		}
	}
	return diffs, nil
}
// PutAccount writes what a says into rec, a userec_t; the rest of it stays.
// Texts too long are cut where a Big5 character starts.
func PutAccount(rec []byte, a *store.Account) {
	le := binary.LittleEndian
	putText(rec, [2]int{offUserID, idLen + 1}, store.Text(a.Name))
	le.PutUint32(rec[offPersonID:], a.ID)
	le.PutUint32(rec[offFirstlogin:], u32(a.Published))
	le.PutUint32(rec[offUserlevel:], a.Userlevel)
	le.PutUint32(rec[offRole:], a.Role)
	rec[offU2FA] = a.TwoFA
	putHashes(rec, a.FHash, a.BHash)
	putRegistration(rec, &a.Registration)
	putSettings(rec, &a.Settings, &a.Extra)
	putCounters(rec, &a.Counters)
}

// texts is the encoding of userec_t. Of the codes that Big5-UAO has twice for
// a character, EncodeContent gives one.
var texts fhdr.Codec

func text(rec []byte, o [2]int) store.Text {
	t, _ := texts.EscapeContent(cstring(rec[o[0] : o[0]+o[1]]))
	return t
}

func putText(rec []byte, o [2]int, t store.Text) {
	f := rec[o[0] : o[0]+o[1]]
	clear(f)
	copy(f, cutBig5(texts.EncodeContent(t), o[1]-1))
}

func putHashes(rec []byte, fhash, bhash store.Text) {
	putText(rec, [2]int{offPwFhash, lenPwFhash}, fhash)
	putText(rec, [2]int{offPwBhash, lenPwBhash}, bhash)
}

func u16(v int) uint16   { return uint16(min(max(v, 0), 1<<16-1)) }
func u32(v int64) uint32 { return uint32(min(max(v, 0), 1<<32-1)) }

func putRegistration(rec []byte, r *store.Registration) {
	for i, t := range regFields(r) {
		putText(rec, regText[i], *t)
	}
	rec[offUAVersion] = r.UAVersion
}

func putSettings(rec []byte, st *store.Settings, x *store.Extra) {
	le := binary.LittleEndian
	chess := func(o [3]int, g store.Chess) {
		le.PutUint16(rec[o[0]:], u16(g.Win))
		le.PutUint16(rec[o[1]:], u16(g.Lose))
		le.PutUint16(rec[o[2]:], u16(g.Tie))
	}
	putText(rec, offNickname, st.DisplayName)
	le.PutUint32(rec[offUFlag:], st.UFlag)
	le.PutUint32(rec[offLoginView:], st.LoginView)
	rec[offSignature], rec[offTheme] = st.Signature, st.CommentTheme
	rec[offChatmsg], rec[offInvisible] = st.Pager, st.Invisible
	rec[offOver18] = st.ShowNSFW
	putText(rec, offMyAngel, x.MyAngel)
	le.PutUint32(rec[offSetAngel:], u32(x.TimeSetAngel))
	le.PutUint32(rec[offPlayAngel:], u32(x.TimePlayAngel))
	le.PutUint32(rec[offExMailbox:], u32(x.ExMailbox))
	chess(offFive, x.Five)
	chess(offChc, x.Chc)
	le.PutUint16(rec[offElo:], u16(x.ChessEloRating))
}

func putCounters(rec []byte, c *store.Counters) {
	le := binary.LittleEndian
	le.PutUint32(rec[offLoginDays:], u32(c.NumLoginDays))
	le.PutUint32(rec[offPosts:], u32(c.NumPosts))
	rec[offBadpost] = uint8(min(max(c.Badpost, 0), 255))
	le.PutUint16(rec[offVLCount:], u16(c.VLCount))
	le.PutUint32(rec[offTVL:], u32(c.TimeViolateLaw))
	le.PutUint32(rec[offTRB:], u32(c.TimeRemoveBadpost))
	le.PutUint32(rec[offLastLogin:], u32(c.LastLogin))
	le.PutUint32(rec[offLastSeen:], u32(c.LastSeen))
	putText(rec, [2]int{offLastHost, lenLastHost}, store.Text(c.LastHost))
	le.PutUint32(rec[offMoney:], uint32(int32(min(max(c.Money, -1<<31), 1<<31-1))))
}

// Parse reads the fields of rec, a userec_t.
func Parse(rec []byte) Fields {
	if len(rec) != RecordSize {
		return Fields{}
	}
	f := parse(rec)
	h := sha256.New()
	h.Write(rec[offPwFhash : offPwFhash+lenPwFhash])
	h.Write(rec[offPwBhash : offPwBhash+lenPwBhash])
	f.PasswordFP = hex.EncodeToString(h.Sum(nil)[:8])
	return f
}

// parse is Parse without PasswordFP.
func parse(rec []byte) Fields {
	id := cstring(rec[offUserID : offUserID+idLen+1])
	le := binary.LittleEndian
	var reg store.Registration
	for i, t := range regFields(&reg) {
		*t = text(rec, regText[i])
	}
	reg.UAVersion = rec[offUAVersion]
	chess := func(o [3]int) store.Chess {
		return store.Chess{Win: int(le.Uint16(rec[o[0]:])), Lose: int(le.Uint16(rec[o[1]:])),
			Tie: int(le.Uint16(rec[o[2]:]))}
	}
	return Fields{
		Settings: store.Settings{
			DisplayName:  text(rec, offNickname),
			ShowNSFW:     rec[offOver18],
			UFlag:        le.Uint32(rec[offUFlag:]),
			LoginView:    le.Uint32(rec[offLoginView:]),
			Signature:    rec[offSignature],
			CommentTheme: rec[offTheme],
			Pager:        rec[offChatmsg],
			Invisible:    rec[offInvisible],
		},
		Extra: store.Extra{
			MyAngel:        text(rec, offMyAngel),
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

// Passwd manages the person SHM, legacy password verification, .otpauth sync,
// and one-time .PASSWDS import for a BBS site.
type Passwd struct {
	path     string
	st       *store.Store
	shmMu    sync.Mutex
	shmOn    bool
	building bool
	seen     []byte
}

// SetStore attaches st so Rename can refresh the person SHM entry.
func (p *Passwd) SetStore(st *store.Store) { p.st = st }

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

// Make makes the person SHM again for capacity accounts (not ready).
func (p *Passwd) Make(capacity int) error {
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

// Put puts e into the person SHM.
func (p *Passwd) Put(e store.ShmEntry) error {
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	if !p.shmOn {
		return nil
	}
	p.mark(e.PersonID)
	return p.shmPutEntry(e)
}

// Fill puts e, read by the scan of a build, unless its account was changed
// since Make.
func (p *Passwd) Fill(e store.ShmEntry) error {
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	if !p.shmOn || p.isSeen(e.PersonID) {
		return nil
	}
	p.mark(e.PersonID)
	return p.shmPutEntry(e)
}

func (p *Passwd) shmPutEntry(e store.ShmEntry) error {
	cs := C.CString(e.UserID)
	defer C.free(unsafe.Pointer(cs))
	nsfw := C.uint8_t(0)
	if e.ShowNSFW {
		nsfw = 1
	}
	if C.p_shm_put_entry(C.uint32_t(e.PersonID), C.int64_t(e.Published), cs,
		C.uint32_t(e.Userlevel), C.uint32_t(e.Role), nsfw,
		C.uint8_t(e.Badpost), C.uint32_t(e.NumLoginDays)) != 0 {
		return errors.New("person SHM full")
	}
	return nil
}

// Ready lets readers use the person SHM.
func (p *Passwd) Ready() {
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	if p.shmOn {
		C.person_shm_set_ready(1)
	}
}

// Retire drops the person SHM.
func (p *Passwd) Retire() {
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	C.person_shm_retire()
	p.shmOn, p.building, p.seen = false, false, nil
}

// Remove takes person id out of the person SHM.
func (p *Passwd) Remove(id uint32) {
	p.shmMu.Lock()
	defer p.shmMu.Unlock()
	if p.shmOn {
		p.mark(id)
		C.person_shm_remove(C.uint32_t(id))
	}
}

// Prune ends a build: it removes entries not seen since Make.
func (p *Passwd) Prune() int {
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

// Rename updates account id's userid to to in the person SHM.
func (p *Passwd) Rename(id uint32, to string) {
	if p.st == nil {
		return
	}
	e, err := p.st.ShmEntryOf(id)
	if err != nil {
		return
	}
	e.UserID = to
	_ = p.Put(e)
}

// Open attaches the SHM.
func Open() (*Passwd, error) {
	if _, err := cbbs.AttachSHM(); err != nil {
		return nil, ErrNoSHM
	}
	return &Passwd{path: C.GoString(C.p_fn_passwd())}, nil
}

// Capacity is the most accounts there may be (MAX_USERS).
func (p *Passwd) Capacity() int { return MaxUsers }

// Count is the number of accounts in the person SHM.
func (p *Passwd) Count() int { return int(C.person_shm_count()) }

// ScanDiskAccounts reads .PASSWDS and yields each non-empty slot as a store.Account.
func (p *Passwd) ScanDiskAccounts(fn func(uid int, a *store.Account) error) error {
	return p.ScanDisk(func(uid int, rec []byte) error {
		return fn(uid, AccountOf(rec))
	})
}

// ScanDisk calls fn with each slot (1-based) of .PASSWDS that has an account.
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

// CheckPasswordHashes checks plain against DES/bcrypt hashes using libcmbbs.
func (p *Passwd) CheckPasswordHashes(fhash, bhash string, password []byte) bool {
	if len(password) == 0 || bytes.IndexByte(password, 0) >= 0 {
		return false
	}
	var cf, cb *C.char
	if fhash != "" {
		cf = C.CString(fhash)
		defer wipe(cf, len(fhash))
	}
	if bhash != "" {
		cb = C.CString(bhash)
		defer wipe(cb, len(bhash))
	}
	pw := cstr(password)
	defer wipe(pw, len(password))
	return C.p_check_hashes(cf, cb, pw) != 0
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
