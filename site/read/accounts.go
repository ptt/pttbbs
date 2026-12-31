// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bof-site/siteconst"
	"bof-site/big5uao"
	"bof/siteapi"
)

const maxBio = 64 << 10

// Bio is what a person tells of oneself (the "plans" of mbbsd).
func (s *Reader) Bio(user string) (string, error) {
	if !validUserID(user) {
		return "", errInvalid
	}
	data, err := os.ReadFile(s.homePath(user, "plans"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if len(data) > maxBio {
		return "", errInvalid
	}
	return big5uao.DecodeSGR66(data), err
}

// HasContactEmail tells whether an account has what looks like an email.
func (p *Person) HasContactEmail() bool {
	local, domain, _ := strings.Cut(p.Email, "@")
	return local != "" && strings.Contains(domain, ".") && !strings.Contains(p.Email, " ")
}

// AcceptMethods tells how the account may be accepted now: by a form, by an
// email, by a phone (etc/reg.methods, as u_register() of mbbsd).
func (s *Reader) AcceptMethods(p *Person) (manual, email, sms bool) {
	age := (time.Now().Unix() - p.Published) / 86400
	if p.Perms&siteconst.PERM_ACCEPTED != 0 || age < siteconst.REGISTER_MIN_ACCOUNT_DAYS {
		return false, false, false
	}
	data, _ := os.ReadFile(filepath.Join(s.home, "etc", "reg.methods"))
	review := p.Perms&siteconst.PERM_NEED_APPROVAL != 0
	pp := p.policy()
	for _, line := range strings.Split(string(data), "\n") {
		w := strings.FieldsFunc(line, func(r rune) bool { return strings.ContainsRune("# \t\r", r) })
		switch {
		case len(w) == 0:
		case w[0] == "manual":
			manual = !siteconst.CONFIG_MANUAL_NOREGCODE || review
		case w[0] == "email":
			email = s.can(&pp, siteapi.CanBBSRegisterByEmail, nil).OK()
		case w[0] == "sms":
			// The same accounts as by email.
			sms = s.can(&pp, siteapi.CanBBSRegisterByEmail, nil).OK()
		}
	}
	return manual, email, sms
}

// CheckEmail tells what is wrong with email as the contact of the account
// id (0: a new one).
func (s *Reader) CheckEmail(email string, id uint32) error {
	// A longer one would be cut, and be the address of someone else.
	if email == "" || len(email) >= siteconst.EMAILSZ {
		return errInvalid
	}
	return s.person.EmailAvailable(email, int64(id))
}

// Account gives an account to an admin of accounts.
func (s *Reader) Account(admin, user string) (Person, error) {
	p, err := s.Person(admin)
	if err != nil {
		return Person{}, err
	}
	pp := p.policy()
	if v := s.can(&pp, siteapi.CanAdministerPerson, nil); !v.OK() {
		return Person{}, v.Err
	}
	return s.Person(user)
}
