// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"fmt"
	"log"

	"bof/service/person/store"
	"bof/service/register/disposable"
)

// ClearEmails clears the contact emails in the domains given (e.g. the
// disposable ones), as no email: the account sets one at its next login,
// and restore-emails may give an older one back. With dry, it only tells.
// It returns lines "id userid email".
func (s *Server) ClearEmails(domains []string, dry bool) ([]byte, error) {
	list := disposable.List{}
	for _, d := range domains {
		list[d] = true
	}
	type hit struct {
		id    uint32
		name  string
		email string
	}
	var hits []hit
	err := s.accts.Scan(func(id uint32, rec []byte) error {
		f := s.parse(rec)
		if e := string(f.Registration.Email); f.UserID != "" && f.PersonID == id &&
			store.NormalizeEmail(e) != "" && list.Has(e) {
			hits = append(hits, hit{id, f.UserID, e})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	empty := store.Text("")
	for _, h := range hits {
		if !dry {
			if _, _, err := s.ChangeRegistration(h.id, &store.RegistrationChange{Email: &empty},
				"a disposable email"); err != nil {
				return b.Bytes(), err
			}
		}
		fmt.Fprintf(&b, "%d %s %s\n", h.id, h.name, h.email)
	}
	if !dry && len(hits) > 0 {
		log.Printf("[person.svc] CLEAR_EMAILS: %d accounts", len(hits))
	}
	return b.Bytes(), nil
}
