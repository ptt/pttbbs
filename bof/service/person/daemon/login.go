// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"bof/service/person/jwt"
	"bof/service/person/store"
)

// Logins (Lemmy's Login and login_token), for the web:
//
//	LOGIN <n>\n + userid NUL password NUL totp NUL ip NUL user_agent
//	                         -> OK <n>\n + the JWT
//	AUTH <n>\n + jwt         -> OK <n>\n + who (JSON: person_id, name,
//	                            bbs_firstlogin, bbs_userlevel)
//	LOGOUT <n>\n + jwt       -> OK 0\n
//	LIST_LOGINS <id>\n       -> OK <n>\n + the logins (JSON)
//	REVOKE_ALL <id>\n        -> OK <n>\n + how many were dropped
//
// Errors: incorrect_login, missing_totp_token, incorrect_totp_token,
// site_ban (an account without userlevel), not_logged_in, and BBS-only
// bbs_account_locked (too many failures) and bbs_totp_required (an admin
// without 2FA). The web has no U_2FA_NEWIP: any 2FA is asked at login.

const (
	// MaxFailures in a row lock the account for LockFor.
	MaxFailures = 10
	LockFor     = 15 * time.Minute
	// TokenIdle drops logins not used for that long (Lemmy keeps them).
	TokenIdle = 90 * 24 * time.Hour
	// touchEvery limits the writes of when a login was used.
	touchEvery = time.Hour
)

var (
	errIncorrectLogin = errors.New("incorrect_login")
	errMissingTOTP    = errors.New("missing_totp_token")
	errIncorrectTOTP  = errors.New("incorrect_totp_token")
	errSiteBan        = errors.New("site_ban")
	errLocked         = errors.New("bbs_account_locked")
	errTOTPRequired   = errors.New("bbs_totp_required")
	errNotLoggedIn    = errors.New("not_logged_in")
)

// Login is what LOGIN gets.
type Login struct {
	UserID, Password, TOTP, IP, UserAgent string
}

// Who is the person behind a login.
type Who struct {
	PersonID   uint32 `json:"person_id"`
	Name       string `json:"name"`
	Firstlogin uint32 `json:"bbs_firstlogin"`
	Userlevel  uint32 `json:"bbs_userlevel"`
}

// LoginView is a login as LIST_LOGINS shows it (Lemmy's LoginToken).
type LoginView struct {
	ID        string `json:"id,omitempty"`
	Published int64  `json:"published"`
	LastUsed  int64  `json:"last_used"`
	IP        string `json:"ip,omitempty"`
	UserAgent string `json:"user_agent,omitempty"`
}

func (s *Server) clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// account finds the live account of person id, with its parsed record.
func (s *Server) account(id uint32) (*store.Person, Fields, error) {
	p, _, f, err := s.accountWithRec(id)
	return p, f, err
}

func (s *Server) accountWithRec(id uint32) (*store.Person, []byte, Fields, error) {
	p, err := s.store.Get(id)
	if err != nil {
		return nil, nil, Fields{}, err
	}
	if p.Kind != store.KindAccount || p.Deleted != 0 {
		return nil, nil, Fields{}, store.ErrDeleted
	}
	rec, err := s.accts.Read(id)
	if err != nil {
		return nil, nil, Fields{}, err
	}
	f := s.parse(rec)
	if f.PersonID != id {
		return nil, nil, Fields{}, errNotSame
	}
	return p, rec, f, nil
}

func isMissingAccount(err error) bool {
	return errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrDeleted) || errors.Is(err, errNotSame)
}

// attempt counts a try at account id before it is checked, so that tries
// at once cannot pass MaxFailures; a good one clears them (SetFailures).
func (s *Server) attempt(id uint32, now time.Time) error {
	fl, ok, err := s.sess.Attempt(id, now.Unix(), MaxFailures, int64(LockFor/time.Second))
	if err != nil {
		return err
	}
	if !ok {
		return errLocked
	}
	if fl.Until > now.Unix() {
		log.Printf("[person.svc] #%d locked for %s", id, LockFor)
	}
	return nil
}

// Login checks a login and returns its JWT.
func (s *Server) Login(l Login) (string, error) {
	now := s.clock()
	id, err := s.store.ByName(l.UserID)
	if err != nil || id == 0 {
		return "", errIncorrectLogin
	}
	p, rec, f, err := s.accountWithRec(id)
	if err != nil {
		if isMissingAccount(err) {
			return "", errIncorrectLogin
		}
		return "", err
	}
	if err := s.attempt(p.ID, now); err != nil {
		return "", err
	}
	if !s.accts.CheckPassword(rec, []byte(l.Password)) {
		s.accts.LogAttempt(f.UserID, false, l.IP)
		return "", errIncorrectLogin
	}
	if f.Userlevel&1 == 0 {
		return "", errSiteBan
	}
	if !s.DevSite {
		if f.TwoFA != 0 && s.has2FA(p.ID, f.UserID) {
			if l.TOTP == "" {
				return "", errMissingTOTP
			}
			if !s.verify2FA(p.ID, f.UserID, []byte(l.TOTP)) {
				s.accts.LogAttempt(f.UserID, false, l.IP)
				return "", errIncorrectTOTP
			}
		} else if f.Userlevel&s.TOTPPerms != 0 {
			return "", errTOTPRequired
		}
	}
	s.sess.SetFailures(p.ID, store.Failures{})
	// The web cannot unlock yet: the BBS asks for a code to the email.
	if in, err := s.inactive(p.ID, f); err != nil {
		return "", err
	} else if in {
		return "", errInactive
	}
	token, err := jwt.Sign(s.JWTKey, p.ID, s.Issuer, now.Unix())
	if err != nil {
		return "", err
	}
	t := &store.Token{PersonID: p.ID, Published: now.Unix(), LastUsed: now.Unix(),
		IP: l.IP, UserAgent: l.UserAgent, PasswordFP: f.PasswordFP}
	if err := s.sess.PutToken(jwt.Hash(token), t); err != nil {
		return "", err
	}
	s.accts.LogAttempt(f.UserID, true, l.IP)
	log.Printf("[person.svc] LOGIN %s #%d from %s", f.UserID, p.ID, l.IP)
	return token, nil
}

// Auth tells who token is of, if it is still good.
func (s *Server) Auth(token string) (*Who, error) {
	id, _, err := jwt.Verify(s.JWTKey, token)
	if err != nil {
		return nil, errNotLoggedIn
	}
	hash := jwt.Hash(token)
	t, err := s.sess.GetToken(hash)
	if err != nil {
		return nil, err
	}
	if t == nil || t.PersonID != id {
		return nil, errNotLoggedIn
	}
	now := s.clock()
	p, f, err := s.account(id)
	if err != nil || f.PasswordFP != t.PasswordFP || f.Userlevel&1 == 0 ||
		now.Unix()-t.LastUsed > int64(TokenIdle/time.Second) {
		// Gone, renumbered, password changed, banned or idle: never good again.
		s.sess.DeleteToken(hash)
		return nil, errNotLoggedIn
	}
	if now.Unix()-t.LastUsed > int64(touchEvery/time.Second) {
		t.LastUsed = now.Unix()
		s.sess.TouchToken(hash, t)
	}
	return &Who{PersonID: id, Name: p.Name, Firstlogin: p.Firstlogin,
		Userlevel: f.Userlevel}, nil
}

// Logout drops the login of token.
func (s *Server) Logout(token string) error {
	if _, _, err := jwt.Verify(s.JWTKey, token); err != nil {
		return errNotLoggedIn
	}
	return s.sess.DeleteToken(jwt.Hash(token))
}

// ListLogins returns the logins of person id, newest first.
func (s *Server) ListLogins(id uint32) ([]LoginView, error) {
	ts, err := s.sess.Tokens(id)
	if err != nil {
		return nil, err
	}
	out := make([]LoginView, 0, len(ts))
	for h, t := range ts {
		out = append(out, LoginView{ID: hex.EncodeToString([]byte(h)), Published: t.Published, LastUsed: t.LastUsed, IP: t.IP, UserAgent: t.UserAgent})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Published > out[j].Published })
	return out, nil
}

// ExpireLogins drops the logins idle for TokenIdle.
func (s *Server) ExpireLogins() (int, error) {
	return s.sess.ExpireTokens(s.clock().Add(-TokenIdle).Unix())
}

func parseLogin(b []byte) (Login, bool) {
	f := bytes.Split(b, []byte{0})
	if len(f) != 5 {
		return Login{}, false
	}
	return Login{UserID: string(f[0]), Password: string(f[1]), TOTP: string(f[2]),
		IP: string(f[3]), UserAgent: string(f[4])}, true
}

// handleLogin serves the commands of logins; false if cmd is not one.
func (s *Server) handleLogin(f []string, r *bufio.Reader, w io.Writer) bool {
	bad := func() { replyErr(w, "bad_request") }
	switch f[0] {
	case "LOGIN":
		if len(f) != 2 {
			bad()
			return true
		}
		b, ok := readPayload(r, f[1])
		if !ok {
			bad()
			return true
		}
		l, ok := parseLogin(b)
		clear(b)
		if !ok || l.UserID == "" || strings.ContainsAny(l.UserID, " \t\r\n") {
			bad()
			return true
		}
		token, err := s.Login(l)
		if err != nil {
			replyErr(w, loginReason(err))
			return true
		}
		reply(w, []byte(token))
	case "AUTH", "LOGOUT":
		if len(f) != 2 {
			bad()
			return true
		}
		b, ok := readPayload(r, f[1])
		if !ok {
			bad()
			return true
		}
		if f[0] == "LOGOUT" {
			if err := s.Logout(string(b)); err != nil {
				replyErr(w, loginReason(err))
				return true
			}
			reply(w, nil)
			return true
		}
		who, err := s.Auth(string(b))
		if err != nil {
			replyErr(w, loginReason(err))
			return true
		}
		v, _ := json.Marshal(who)
		reply(w, v)
	case "LIST_LOGINS", "REVOKE_ALL":
		id, ok := uint32(0), len(f) == 2
		if ok {
			id, ok = parseU32(f[1])
		}
		if !ok || id == 0 {
			bad()
			return true
		}
		if f[0] == "REVOKE_ALL" {
			n, err := s.sess.DeleteTokens(id)
			if err != nil {
				replyErr(w, reason(err))
				return true
			}
			log.Printf("[person.svc] REVOKE_ALL #%d: %d logins", id, n)
			s.notifyAuthChanged(id, "revoke_all")
			reply(w, []byte(strconv.Itoa(n)))
			return true
		}
		ls, err := s.ListLogins(id)
		if err != nil {
			replyErr(w, reason(err))
			return true
		}
		v, _ := json.Marshal(ls)
		reply(w, v)
	case "REVOKE_LOGIN":
		if len(f) != 3 {
			bad()
			return true
		}
		id, ok := parseU32(f[1])
		hash, herr := hex.DecodeString(f[2])
		if !ok || id == 0 || herr != nil || len(hash) == 0 {
			bad()
			return true
		}
		t, err := s.sess.GetToken(hash)
		if err != nil {
			replyErr(w, reason(err))
			return true
		}
		if t == nil || t.PersonID != id {
			replyErr(w, loginReason(errNotLoggedIn))
			return true
		}
		if err := s.sess.DeleteToken(hash); err != nil {
			replyErr(w, reason(err))
			return true
		}
		reply(w, []byte("ok"))
	default:
		return false
	}
	return true
}

func loginReason(err error) string {
	for _, e := range []error{errIncorrectLogin, errMissingTOTP, errIncorrectTOTP, errSiteBan,
		errLocked, errTOTPRequired, errNotLoggedIn, errInactive} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	if err != nil && strings.HasPrefix(err.Error(), "bbs_") {
		return err.Error()
	}
	log.Printf("[person.svc] login: %v", err)
	return "bbs_person_unavailable"
}
