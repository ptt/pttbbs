// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// What regmaild kept, taken over: the verifications (verifydb) and the
// emails verified for registration (emaildb), imported once by
// person.ctl import-regmaild.

import (
	"bufio"
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"bof/service/person/store"
)

// importOwner is the account that had userid (and, if gen is not 0, the
// firstlogin gen) when regmaild wrote it, or 0 if that cannot be told.
func (s *Server) importOwner(userid string, gen int64) (uint32, error) {
	uses, err := s.store.NameHistory(userid)
	if err != nil {
		return 0, err
	}
	var found uint32
	for _, u := range uses {
		if gen != 0 {
			p, err := s.store.Get(u.ID)
			if err != nil || int64(p.Firstlogin) != gen {
				continue
			}
		}
		if found != 0 && found != u.ID {
			return 0, nil
		}
		found = u.ID
	}
	return found, nil
}

// ImportRegmaild takes lines "E userid email" (emaildb) and "V userid
// generation method time key" (verifydb). Rows of accounts that cannot be
// told (gone before the upgrade, as regmaild ignored them) are dropped.
func (s *Server) ImportRegmaild(body []byte) (string, error) {
	var emails, vers, existing, unknown, bad int
	sc := bufio.NewScanner(bytes.NewReader(body))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		switch {
		case len(f) == 3 && f[0] == "E":
			id, err := s.importOwner(f[1], 0)
			if err != nil {
				return "", err
			}
			if id == 0 {
				unknown++
				continue
			}
			if n, err := s.store.ImportEmail(f[2], id); err != nil {
				return "", err
			} else if n {
				emails++
			} else if store.NormalizeEmail(f[2]) != "" {
				existing++
			}
		case len(f) == 6 && f[0] == "V":
			gen, err1 := strconv.ParseInt(f[2], 10, 64)
			method, err2 := strconv.ParseUint(f[3], 10, 32)
			t, err3 := strconv.ParseInt(f[4], 10, 64)
			if err1 != nil || err2 != nil || err3 != nil || method == 0 {
				bad++
				continue
			}
			id, err := s.importOwner(f[1], gen)
			if err != nil {
				return "", err
			}
			if id == 0 {
				unknown++
				continue
			}
			if method == store.MethodEmail {
				if _, err := s.store.ImportEmail(f[5], id); err != nil {
					return "", err
				}
			}
			if n, err := s.store.ImportVerification(id, uint32(method), f[5], t); err != nil {
				bad++
			} else if n {
				vers++
			} else {
				existing++
			}
		default:
			bad++
		}
	}
	if err := s.store.Flush(); err != nil {
		return "", err
	}
	return fmt.Sprintf("emails %d verifications %d existing %d unknown %d bad %d\n", emails, vers, existing, unknown, bad), nil
}

// verificationLines are "method time key" or, by key, "person deleted time".
func verificationLines(vs []store.Verification, byKey bool) []byte {
	var b bytes.Buffer
	for _, v := range vs {
		if byKey {
			d := 0
			if v.Deleted {
				d = 1
			}
			fmt.Fprintf(&b, "%d %d %d\n", v.Person, d, v.Time)
		} else {
			fmt.Fprintf(&b, "%d %d %s\n", v.Method, v.Time, v.Key)
		}
	}
	return b.Bytes()
}

// NoEmail lists the live accounts without a contact email, as lines "id
// userid firstlogin".
func (s *Server) NoEmail() ([]byte, error) {
	var b bytes.Buffer
	err := s.accts.Scan(func(id uint32, rec []byte) error {
		if f := s.parse(rec); f.UserID != "" && f.PersonID == id &&
			store.NormalizeEmail(string(f.Registration.Email)) == "" {
			fmt.Fprintf(&b, "%d %s %d\n", id, f.UserID, f.Firstlogin)
		}
		return nil
	})
	return b.Bytes(), err
}

// ownEmail is an email account id verified: by its verifications, else
// as kept for it (normalized).
func (s *Server) ownEmail(id uint32) string {
	if vs, err := s.store.Verifications(id); err == nil {
		for _, v := range vs {
			if v.Method == store.MethodEmail && s.usableEmail(v.Key) {
				return v.Key
			}
		}
	}
	if es, err := s.store.Emails(id); err == nil {
		for _, e := range es {
			if s.usableEmail(e) {
				return e
			}
		}
	}
	return ""
}

// usableEmail tells whether e may be a contact email: no disposable one.
func (s *Server) usableEmail(e string) bool {
	return store.NormalizeEmail(e) != "" && (s.Disposable == nil || !s.Disposable(e))
}

// RestoreEmails gives back a contact email to accounts that lost theirs
// (mbbsd set it to "x" for registration forms), from lines "id email":
// email "-" is one the account verified (ownEmail); others come from old
// records. Accounts with an email, and emails of others, are skipped.
func (s *Server) RestoreEmails(body []byte, dry bool) (string, error) {
	var restored, none, taken, skipped int
	sc := bufio.NewScanner(bytes.NewReader(body))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		id, ok := uint32(0), len(f) == 2
		if ok {
			id, ok = parseU32(f[0])
		}
		if !ok {
			skipped++
			continue
		}
		rec, err := s.accountRec(id)
		if err != nil || store.NormalizeEmail(string(rec.Registration.Email)) != "" ||
			rec.Userlevel&(permAccepted|permNoRegCode) == permNoRegCode {
			skipped++ // unregistered: its old emails are not trusted either
			continue
		}
		email := f[1]
		if email == "-" {
			email = s.ownEmail(id)
		}
		if !s.usableEmail(email) {
			none++
			continue
		}
		if err := s.store.EmailAvailable(email, id); err != nil {
			taken++
			continue
		}
		if !dry {
			if err := s.store.UseEmail(email, id); err != nil {
				taken++
				continue
			}
			t := store.Text(email)
			if _, _, err := s.ChangeRegistration(id, &store.RegistrationChange{Email: &t}, "restore-emails"); err != nil {
				return "", err
			}
		}
		restored++
	}
	return fmt.Sprintf("restored %d none %d taken %d skipped %d\n", restored, none, taken, skipped), nil
}
