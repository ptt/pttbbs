// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"bof/service/person/store"
)

// Logins of telnet (logind and mbbsd), sharing the failures and the lock
// of an account with the web, but no JWT; the caller logs the attempts:
//
//	CHECK_LOGIN <n>\n + userid NUL password NUL ip
//	                      -> OK <n>\n + "ok <id>", or "2fa <nonce>"
//	                         when a 2FA code is to be asked
//	CHECK_TOTP <nonce> <n>\n + code
//	                      -> OK <n>\n + "ok <id>"
//
// Errors: incorrect_login, incorrect_totp_token, bbs_account_locked, and
// not_logged_in for a nonce unknown or expired. Telnet keeps U_2FA_NEWIP
// (no code from the last host) and does not force 2FA on the staff.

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
	p, rec, f, err := s.accountWithRec(id)
	if err != nil {
		if isMissingAccount(err) {
			return 0, "", errIncorrectLogin
		}
		return 0, "", err
	}
	if err := s.attempt(p.ID, now); err != nil {
		return 0, "", err
	}
	if !s.accts.CheckPassword(rec, []byte(password)) {
		return 0, "", errIncorrectLogin
	}
	if !s.DevSite && f.TwoFA != 0 && s.has2FA(p.ID, f.UserID) &&
		!(f.TwoFA == u2faNewIP && f.LastHost != "" && f.LastHost == ip) {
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
		s.challenges[nonce] = &challenge{id: p.ID, userid: f.UserID, expires: now.Add(nonceTTL)}
		s.mu.Unlock()
		return 0, nonce, nil
	}
	s.sess.SetFailures(p.ID, store.Failures{})
	return p.ID, "", nil
}

// CheckTOTP checks the 2FA code of a login that CheckLogin let through.
func (s *Server) CheckTOTP(nonce, code string) (uint32, error) {
	now := s.clock()
	// A try is counted before the code is checked, as by attempt.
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

// handleTelnet serves CHECK_LOGIN and CHECK_TOTP; false if f is not one.
func (s *Server) handleTelnet(f []string, r *bufio.Reader, w io.Writer) bool {
	switch f[0] {
	case "CHECK_LOGIN":
		if len(f) != 2 {
			replyErr(w, "bad_request")
			return true
		}
		b, ok := readPayload(r, f[1])
		parts := bytes.Split(b, []byte{0})
		if !ok || len(parts) != 3 || len(parts[0]) == 0 || bytes.ContainsAny(parts[0], " \t\r\n") {
			clear(b)
			replyErr(w, "bad_request")
			return true
		}
		userid, password, ip := string(parts[0]), string(parts[1]), string(parts[2])
		clear(b)
		id, nonce, err := s.CheckLogin(userid, password, ip)
		if err != nil {
			replyErr(w, loginReason(err))
			return true
		}
		if nonce != "" {
			reply(w, []byte("2fa "+nonce))
			return true
		}
		reply(w, []byte(fmt.Sprintf("ok %d", id)))
	case "CHECK_TOTP":
		if len(f) != 3 {
			replyErr(w, "bad_request")
			return true
		}
		code, ok := readPayload(r, f[2])
		if !ok {
			replyErr(w, "bad_request")
			return true
		}
		id, err := s.CheckTOTP(f[1], strings.TrimSpace(string(code)))
		clear(code)
		if err != nil {
			replyErr(w, loginReason(err))
			return true
		}
		reply(w, []byte(fmt.Sprintf("ok %d", id)))
	default:
		return false
	}
	if s.Verbose {
		log.Printf("[person.svc] %s", f[0])
	}
	return true
}
