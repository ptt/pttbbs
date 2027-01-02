// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// Getting an account back (/recover), as Lemmy's PasswordReset: a code
// mailed to an email the account verified, then the client sets the new
// password (PasswordChangeAfterReset). BBS: "forgot_id" mails the IDs of
// the accounts whose contact email it is. Neither tells whether the
// account or the email exist: the reply and its time are the same.
//
//	RECOVER_SEND  ip person_name email -> ticket
//	FORGOT_ID     ip email             -> (nothing)

import (
	"crypto/rand"
	"log"
	"math/big"
	"strings"
	"time"
)

// Account is one that verified an email.
type Account struct {
	ID      uint32
	Name    string
	Current bool // still its contact email
	Deleted bool
}

// recoverTries are the wrong codes allowed for /recover, fewer as it
// leads to a new password.
const recoverTries = 3

func (s *Server) tries(purpose string) int {
	if purpose == "recover" {
		return min(s.Tries, recoverTries)
	}
	return s.Tries
}

// delay waits 5 to 10 seconds (Delay), so that the time does not tell.
func (s *Server) delay() {
	if s.Delay != nil {
		s.Delay()
		return
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(5000))
	time.Sleep(5*time.Second + time.Duration(n.Int64())*time.Millisecond)
}

// Recover makes a ticket for a new password of userid, mailing its code
// to email if the account verified it (and is not deleted); else the
// ticket is never right.
func (s *Server) Recover(ip, userid, email string) (string, error) {
	email = strings.TrimSpace(email)
	if userid == "" || !validEmail(email) || s.Accounts == nil {
		return "", ErrBadRequest
	}
	if err := s.checkText("recover"); err != nil {
		return "", err
	}
	defer s.delay()
	now := s.Now()
	s.mu.Lock()
	s.prune(now)
	if !s.rateOK(email, ip, now) {
		s.stats["rate_limited"]++
		s.mu.Unlock()
		return "", ErrRateLimited
	}
	s.mu.Unlock()
	var person uint32
	accts, err := s.Accounts(email)
	if err != nil {
		log.Printf("[register.svc] RECOVER_SEND %s: %v", userid, err)
		return "", err
	}
	for _, a := range accts {
		if !a.Deleted && strings.EqualFold(a.Name, userid) {
			person = a.ID
		}
	}
	t := &ticket{purpose: "recover", person: person, email: email, ip: ip,
		code: NewCode(), expires: now.Add(s.CodeTTL), sends: 1, fake: person == 0}
	id := newTicketID()
	s.mu.Lock()
	s.tickets[id] = t
	s.stats["send_recover"]++
	s.mu.Unlock()
	if t.fake {
		log.Printf("[register.svc] RECOVER_SEND %s %s from %s: no match", userid, email, ip)
		return id, nil
	}
	if err := s.Mail(Mail{Purpose: "recover", Email: email, Code: t.code, IP: ip, TTL: s.CodeTTL}); err != nil {
		log.Printf("[register.svc] RECOVER_SEND %s %s: %v", userid, email, err)
		return id, nil // still the same reply
	}
	log.Printf("[register.svc] RECOVER_SEND %s #%d %s from %s", userid, person, email, ip)
	return id, nil
}

// ForgotID mails email the IDs of the accounts whose contact email it is.
func (s *Server) ForgotID(ip, email string) error {
	email = strings.TrimSpace(email)
	if !validEmail(email) || s.Accounts == nil {
		return ErrBadRequest
	}
	if err := s.checkText("forgot_id"); err != nil {
		return err
	}
	defer s.delay()
	now := s.Now()
	s.mu.Lock()
	ok := s.rateOK(email, ip, now)
	if !ok {
		s.stats["rate_limited"]++
	} else {
		s.stats["forgot_id"]++
	}
	s.mu.Unlock()
	if !ok {
		return ErrRateLimited
	}
	accts, err := s.Accounts(email)
	if err != nil {
		log.Printf("[register.svc] FORGOT_ID %s: %v", email, err)
		return err
	}
	var names []string
	for _, a := range accts {
		if a.Current && !a.Deleted {
			names = append(names, a.Name)
		}
	}
	log.Printf("[register.svc] FORGOT_ID %s from %s: %d accounts", email, ip, len(names))
	if len(names) == 0 {
		return nil
	}
	if err := s.Mail(Mail{Purpose: "forgot_id", Email: email, IP: ip, Names: names}); err != nil {
		log.Printf("[register.svc] FORGOT_ID %s: %v", email, err)
	}
	return nil
}
