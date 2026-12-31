// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"errors"
	"io/fs"
	"os"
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

// MayAccept tells what may accept the account now, of the methods that the
// site opens (register.svc): a form, or the person alone, by an email or a
// phone.
func (s *Reader) MayAccept(p *Person) (form, alone bool) {
	age := (time.Now().Unix() - p.Published) / 86400
	if p.Perms&siteconst.PERM_ACCEPTED != 0 || age < siteconst.REGISTER_MIN_ACCOUNT_DAYS {
		return false, false
	}
	pp := p.policy()
	return !siteconst.CONFIG_MANUAL_NOREGCODE || p.Perms&siteconst.PERM_NEED_APPROVAL != 0,
		s.can(&pp, siteapi.CanBBSRegisterByEmail, nil).OK()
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
