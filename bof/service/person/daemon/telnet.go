// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"bof/lib/svcmsg"
	"bof/service/person/protocol"
	"bof/service/person/store"
)

const (
	u2faNewIP    = 2 // U_2FA_NEWIP
	nonceTTL     = 5 * time.Minute
	maxTOTPTries = 5
)

type challenge struct {
	id      uint32
	userid  string
	expires time.Time
	tries   int
}

// CheckLogin checks the password of a telnet login. It returns the person,
// or a nonce for CheckTOTP when a 2FA code is to be asked.
func (s *Server) CheckLogin(userid, password, ip string) (uint32, string, error) {
	now := s.clock()
	id, err := s.store.ByName(userid)
	if err != nil || id == 0 {
		return 0, "", errIncorrectLogin
	}
	info, err := s.store.GetAuthInfo(id, true)
	if err != nil {
		if isMissingAccount(err) {
			return 0, "", errIncorrectLogin
		}
		return 0, "", err
	}
	p := info.Person
	if err := s.attempt(p.ID, now); err != nil {
		return 0, "", err
	}
	if !s.checkPassword(string(info.Auth.FHash), string(info.Auth.BHash), []byte(password)) {
		return 0, "", errIncorrectLogin
	}
	if !s.DevSkip2FA && info.Perms.TwoFA != 0 && s.has2FA(p.ID, p.Name) &&
		!(info.Perms.TwoFA == u2faNewIP && info.LastHost != "" && info.LastHost == ip) {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return 0, "", err
		}
		nonce := hex.EncodeToString(b)
		s.mu.Lock()
		if s.challenges == nil {
			s.challenges = map[string]*challenge{}
		}
		for k, c := range s.challenges {
			if now.After(c.expires) {
				delete(s.challenges, k)
			}
		}
		s.challenges[nonce] = &challenge{id: p.ID, userid: p.Name, expires: now.Add(nonceTTL)}
		s.mu.Unlock()
		return 0, nonce, nil
	}
	s.sess.SetFailures(p.ID, store.Failures{})
	return p.ID, "", nil
}

// CheckTOTP checks the 2FA code of a login that CheckLogin let through.
func (s *Server) CheckTOTP(nonce, code string) (uint32, error) {
	now := s.clock()
	s.mu.Lock()
	c := s.challenges[nonce]
	if c != nil && (now.After(c.expires) || c.tries >= maxTOTPTries) {
		delete(s.challenges, nonce)
		c = nil
	}
	if c != nil {
		c.tries++
	}
	s.mu.Unlock()
	if c == nil {
		return 0, errNotLoggedIn
	}
	if err := s.attempt(c.id, now); err != nil {
		return 0, err
	}
	if !s.verify2FA(c.id, c.userid, []byte(code)) {
		return 0, errIncorrectTOTP
	}
	s.mu.Lock()
	delete(s.challenges, nonce)
	s.mu.Unlock()
	s.sess.SetFailures(c.id, store.Failures{})
	return c.id, nil
}

func init() {
	register(map[string]command{
		protocol.CmdCheckLogin: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			name := r.Word("name")
			return checked(r, func() (svcmsg.Msg, error) {
				id, nonce, err := s.CheckLogin(name, r.Raw("password"), r.Raw("ip"))
				if nonce != "" {
					return one("nonce", nonce), err
				}
				return number("person_id", int64(id)), err
			})
		}},
		protocol.CmdCheckTOTP: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			id, err := s.CheckTOTP(r.Raw("nonce"), strings.TrimSpace(r.Raw("code")))
			return number("person_id", int64(id)), err
		}},
	})
}
