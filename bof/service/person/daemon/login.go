// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/hex"
	"errors"
	"log"
	"sort"
	"time"

	"bof/lib/flags"
	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/person/jwt"
	"bof/service/person/protocol"
	"bof/service/person/store"
)

const (
	MaxFailures = 10
	LockFor     = 15 * time.Minute
	TokenIdle   = 90 * 24 * time.Hour
	touchEvery  = time.Hour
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

func isMissingAccount(err error) bool {
	return errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrDeleted) || errors.Is(err, errNotSame)
}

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
	info, err := s.store.GetAuthInfo(id, false)
	if err != nil {
		if isMissingAccount(err) {
			return "", errIncorrectLogin
		}
		return "", err
	}
	p := info.Person
	if err := s.attempt(p.ID, now); err != nil {
		return "", err
	}
	if !s.checkPassword(string(info.Auth.FHash), string(info.Auth.BHash), []byte(l.Password)) {
		s.logAttempt(p.Name, false, l.IP)
		return "", errIncorrectLogin
	}
	if info.Perms.Userlevel&flags.PersonNotBanned == 0 {
		return "", errSiteBan
	}
	if !s.DevSkip2FA {
		if info.Perms.TwoFA != 0 && s.has2FA(p.ID, p.Name) {
			if l.TOTP == "" {
				return "", errMissingTOTP
			}
			if !s.verify2FA(p.ID, p.Name, []byte(l.TOTP)) {
				s.logAttempt(p.Name, false, l.IP)
				return "", errIncorrectTOTP
			}
		} else if info.Perms.Userlevel&s.TOTPPerms != 0 {
			return "", errTOTPRequired
		}
	}
	s.sess.SetFailures(p.ID, store.Failures{})
	if s.Inactivity != (Inactivity{}) {
		if _, a, err := s.store.GetAccount(p.ID); err != nil {
			return "", err
		} else if in, err := s.inactive(p.ID, a); err != nil {
			return "", err
		} else if in {
			return "", errInactive
		}
	}
	token, err := jwt.Sign(s.JWTKey, p.ID, s.Issuer, now.Unix())
	if err != nil {
		return "", err
	}
	t := &store.Token{PersonID: p.ID, Published: now.Unix(), LastUsed: now.Unix(),
		IP: l.IP, UserAgent: l.UserAgent, PasswordFP: info.Auth.Fingerprint()}
	if err := s.sess.PutToken(jwt.Hash(token), t); err != nil {
		return "", err
	}
	s.logAttempt(p.Name, true, l.IP)
	log.Printf("[person.svc] LOGIN %s #%d from %s", p.Name, p.ID, l.IP)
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
	info, err := s.store.GetAuthInfo(id, false)
	if err != nil || info.Auth.Fingerprint() != t.PasswordFP || info.Perms.Userlevel&flags.PersonNotBanned == 0 ||
		now.Unix()-t.LastUsed > int64(TokenIdle/time.Second) {
		s.sess.DeleteToken(hash)
		return nil, errNotLoggedIn
	}
	if now.Unix()-t.LastUsed > int64(touchEvery/time.Second) {
		t.LastUsed = now.Unix()
		s.sess.TouchToken(hash, t)
	}
	return &Who{PersonID: id, Name: info.Person.Name, Firstlogin: info.Person.Firstlogin,
		Userlevel: info.Perms.Userlevel}, nil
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

func init() {
	register(map[string]command{
		protocol.CmdLogin: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			l := Login{UserID: r.Word("name"), Password: r.Raw("password"), TOTP: r.Raw("totp_2fa_token"),
				IP: r.Raw("ip"), UserAgent: r.Raw("user_agent")}
			return checked(r, func() (svcmsg.Msg, error) {
				token, err := s.Login(l)
				return one("jwt", token), err
			})
		}},
		protocol.CmdAuth: {run: func(s *Server, r *request) (svcmsg.Msg, error) { return fields(s.Auth(r.Raw("jwt"))) }},
		protocol.CmdLogout: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			return nil, s.Logout(r.Raw("jwt"))
		}},
		protocol.CmdListLogins: ofID(func(s *Server, id uint32) (m svcmsg.Msg, err error) {
			ls, err := s.ListLogins(id)
			for _, l := range ls {
				wire.Add(&m, l)
			}
			return m, err
		}),
		protocol.CmdRevokeAll: ofID(func(s *Server, id uint32) (svcmsg.Msg, error) {
			n, err := s.sess.DeleteTokens(id)
			if err != nil {
				return nil, err
			}
			log.Printf("[person.svc] REVOKE_ALL #%d: %d logins", id, n)
			s.notifyAuthChanged(id, "revoke_all")
			return number("count", int64(n)), nil
		}),
		protocol.CmdRevokeLogin: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			id := r.ID("id")
			hash, err := hex.DecodeString(r.Raw("login_id"))
			if err != nil || len(hash) == 0 {
				r.Bad("login_id")
			}
			return checked(r, func() (svcmsg.Msg, error) {
				t, err := s.sess.GetToken(hash)
				if err != nil {
					return nil, err
				}
				if t == nil || t.PersonID != id {
					return nil, errNotLoggedIn
				}
				return nil, s.sess.DeleteToken(hash)
			})
		}},
	})
}
