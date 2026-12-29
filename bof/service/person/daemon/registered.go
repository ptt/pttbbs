// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// Whether an account ever completed a registration, told at the import
// of .PASSWDS from what the old site kept: sysops often unregister an
// account (to make it send a form), and such an account is a registered
// one for the clean up and for becoming inactive, not a new one.

import (
	"bufio"
	"bytes"
	"log"
	"os"
	"strings"
	"time"

	"bof/lib/flags"
	"bof/service/person/store"
)

// Evidence tells how an account (the fields of its record) is known to
// have registered, or "". Extra adds what the site's other files tell
// (register.log, regmaild's verifications); it may be nil.
type Evidence struct {
	Extra func(userid string, firstlogin uint32) string
}

var reservedMark = []byte("保留")

// Reserved tells a justify sysops wrote to hold an account ("[...reserved]").
func Reserved(justify []byte) bool {
	return bytes.HasPrefix(justify, []byte("[")) && bytes.Contains(justify, reservedMark)
}

// justifyDone tells a justify written when a registration completed:
// "<E-Mail>: date", "<SMS>: date", "[sysop] date", or the older forms
// (a sysop's ID, "auto"); not "<Manual>" or "<Email>" (a form or a code
// waiting) and not empty.
func justifyDone(j []byte) bool {
	j = bytes.TrimSpace(j)
	switch {
	case len(j) == 0, Reserved(j):
		return false
	case bytes.HasPrefix(j, []byte("<E-Mail>:")), bytes.HasPrefix(j, []byte("<SMS>:")):
		return true
	case j[0] == '<':
		return false
	}
	return true
}

// UnregisteredEmail tells an email of a not to trust.
func UnregisteredEmail(a *store.Account) bool {
	return unregistered(a) && HasEmail(string(a.Registration.Email))
}

func unregistered(a *store.Account) bool {
	return a.Userlevel&flags.PersonAcceptedApplication == 0 && a.Userlevel&flags.PersonBBSNeedsApproval != 0
}

// Of tells the evidence of a, or "".
func (e *Evidence) Of(a *store.Account) string {
	switch {
	case a.Userlevel&flags.PersonAcceptedApplication != 0:
		return "registered"
	case justifyDone(a.Registration.Justify):
		return "justify " + string(bytes.TrimSpace(a.Registration.Justify))
	case a.Userlevel&flags.PersonBBSNeedsApproval != 0:
		return "no registration codes (set when unregistered)"
	}
	if e != nil && e.Extra != nil {
		return e.Extra(a.Name, uint32(a.Published))
	}
	return ""
}

func (s *Server) everRegistered(id uint32, a *store.Account) bool {
	if a.Userlevel&flags.PersonAcceptedApplication != 0 {
		return true
	}
	ever, err := s.store.EverRegistered(id)
	if err != nil {
		log.Printf("[person.svc] registration history of #%d: %v", id, err)
	}
	return ever
}

func (s *Server) markImported(id uint32, a *store.Account) {
	if how := s.Evidence.Of(a); how != "" {
		if err := s.store.MarkRegistered(id, how); err != nil {
			log.Printf("[person.svc] IMPORT: registration of #%d: %v", id, err)
		}
	}
}

func (s *Server) noteRegistration(id uint32, before, after uint32, justify store.Text, why string) {
	if err := s.store.NoteRegistration(id, before, after, string(justify), why); err != nil {
		log.Printf("[person.svc] registration history of #%d: %v", id, err)
	}
}

// RegState is the registration of an account, as Lemmy's local_user has
// it (private: the person, admins), with the BBS's history.
type RegState struct {
	EmailVerified bool             `json:"email_verified"`
	Accepted      bool             `json:"accepted_application"`
	FirstAccepted int64            `json:"bbs_first_accepted"`
	Events        []store.RegEvent `json:"bbs_events"`
}

// RegHistory is the RegState of account id.
func (s *Server) RegHistory(id uint32) (*RegState, error) {
	a, err := s.Account(id)
	if err != nil {
		return nil, err
	}
	st := RegState{Accepted: a.Userlevel&flags.PersonAcceptedApplication != 0}
	if st.Events, err = s.store.RegEvents(id); err != nil {
		return nil, err
	}
	t, ever, err := s.store.FirstAccepted(id)
	if err != nil {
		return nil, err
	}
	if ever || st.Accepted {
		st.FirstAccepted = max(t, 0)
		if st.FirstAccepted == 0 {
			st.FirstAccepted = max(a.Published, 1)
		}
	}
	if e := string(a.Registration.Email); store.NormalizeEmail(e) != "" {
		users, err := s.store.EmailUsers(e)
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			st.EmailVerified = st.EmailVerified || u.ID == id
		}
	}
	return &st, nil
}

// ReadApprovals reads the log of the registration forms reviewed
// (FN_REGISTER_LOG: "uid:", "Date:" and "Approved:" lines): the latest
// approval of each lower-cased userid (none if no file).
func ReadApprovals(path string) (map[string]int64, error) {
	out := map[string]int64{}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var uid string
	var date int64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := sc.Bytes()
		switch {
		case bytes.HasPrefix(l, []byte("uid: ")):
			uid, date = strings.ToLower(string(bytes.TrimSpace(l[5:]))), 0
		case bytes.HasPrefix(l, []byte("Date: ")) && len(l) >= 25:
			if t, err := time.ParseInLocation("01/02/2006 15:04:05", string(l[6:25]), time.Local); err == nil {
				date = t.Unix()
			}
		case bytes.HasPrefix(l, []byte("Approved:")) && uid != "" && date > out[uid]:
			out[uid] = date
		}
	}
	return out, sc.Err()
}
