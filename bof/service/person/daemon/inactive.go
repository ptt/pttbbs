// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// Inactive accounts: accounts no longer expire, but one not used for long
// must prove it still holds its contact email (register.svc) or ask a
// sysop before it is used again, so that an old password alone is not
// enough. BBS-only: Lemmy has no such state.

import (
	"errors"
	"log"
	"strings"
	"time"

	"bof/lib/flags"
)

var errInactive = errors.New("bbs_account_inactive")

// Inactivity tells when accounts become inactive (zero: never).
type Inactivity struct {
	UnregDays int64 // unregistered accounts, since their last login
	// Registered ones: MinDays, a day more for each PerLoginDays login
	// days past FromLoginDays, at most MaxDays.
	MinDays, MaxDays, FromLoginDays, PerLoginDays int64
	Day                                           time.Duration // 0: 24h (shorter for tests)
}

// DefaultInactivity: 30 days unregistered; registered 180 days, up to a
// year at 2215 login days.
var DefaultInactivity = Inactivity{UnregDays: 30, MinDays: 180, MaxDays: 365,
	FromLoginDays: 365, PerLoginDays: 10}

// Days are how long account f may go unused.
func (in Inactivity) Days(f Fields) int64 {
	if f.Userlevel&flags.PersonAcceptedApplication == 0 {
		return in.UnregDays
	}
	d := in.MinDays
	if in.PerLoginDays > 0 && f.Counters.NumLoginDays > in.FromLoginDays {
		d += (f.Counters.NumLoginDays - in.FromLoginDays) / in.PerLoginDays
	}
	return min(d, in.MaxDays)
}

// Inactive tells whether account id is inactive now. Exempt (never expiring)
// and guest never are; nor accounts without an email not used since the
// upgrade, which set one at their next login.
func (s *Server) Inactive(id uint32) (bool, error) {
	_, f, err := s.account(id)
	if err != nil {
		return false, err
	}
	return s.inactive(id, f)
}

func (s *Server) inactive(id uint32, f Fields) (bool, error) {
	if s.Inactivity == (Inactivity{}) || f.Userlevel&flags.PersonBBSNeverExpires != 0 ||
		strings.EqualFold(f.UserID, "guest") {
		return false, nil
	}
	c, err := s.store.Counters(id, &f.Counters)
	if err != nil {
		return false, err
	}
	f.Counters = *c
	last := max(f.Counters.LastLogin, int64(f.Firstlogin))
	unlocked, err := s.store.Unlocked(id)
	if err != nil {
		return false, err
	}
	// The web does not write lastlogin.
	web, err := s.sess.LastUsed(id)
	if err != nil {
		return false, err
	}
	last = max(last, unlocked, web)
	if s.everRegistered(id, f) {
		f.Userlevel |= flags.PersonAcceptedApplication // unregistered later: as registered
	}
	days, day := s.Inactivity.Days(f), int64(s.Inactivity.Day/time.Second)
	if day <= 0 {
		day = 86400
	}
	if days <= 0 || s.clock().Unix()-last <= days*day {
		return false, nil
	}
	r, err := s.store.Registration(id, &f.Registration)
	if err != nil {
		return false, err
	}
	if !HasEmail(string(r.Email)) {
		imported, err := s.store.ImportedAt()
		if err != nil {
			return false, err
		}
		if last < imported {
			return false, nil
		}
	}
	return true, nil
}

// Unlock makes account id active again (by its email, or a sysop).
func (s *Server) Unlock(id uint32, by string) error {
	_, f, err := s.account(id)
	if err != nil {
		return err
	}
	if err := s.store.SetUnlocked(id, s.clock().Unix()); err != nil {
		return err
	}
	if err := s.store.RecordEmailEvent(id, string(f.Registration.Email), "unlock:"+by); err != nil {
		log.Printf("[person.svc] email event of unlock #%d: %v", id, err)
	}
	log.Printf("[person.svc] UNLOCK #%d by %s", id, by)
	return nil
}
