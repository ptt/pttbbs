// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"strings"

	"bof-site/siteconst"
	"bof-site/policy"
	"bof-site/shm"
	"bof/lib/svctext"
	"bof/service/person/client"
	"bof/service/person/protocol"
)

const (
	errNoPerson = policy.Error("couldnt_find_person")
	errNoPost   = policy.Error("couldnt_find_post")
	errInvalid  = policy.Error("invalid_body_field")
)

// Person is an account.
type Person struct {
	ID           uint32
	Name         string
	DisplayName  string
	Published    int64
	Perms        uint32
	ShowNSFW     bool
	NumLoginDays int
	NumPosts     int
	Badpost      int
	Email        string
	Agreement    int  // the version of the user agreement last agreed to
	TOTPEnabled  bool // 2FA is on
}

func (p *Person) Admin() bool { return p.Perms&siteconst.PERM_SYSOP != 0 }

func (p *Person) policy() policy.Person {
	return policy.Person{
		ID: p.ID, Name: p.Name, Perms: p.Perms, ShowNSFW: p.ShowNSFW, Published: p.Published,
		NumLoginDays: p.NumLoginDays, Badpost: p.Badpost,
	}
}

// validUserID is is_validuserid() of the BBS.
func validUserID(s string) bool {
	if len(s) < 2 || len(s) > siteconst.IDLEN {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		if !(c >= 'a' && c <= 'z' || i > 0 && s[i] >= '0' && s[i] <= '9') {
			return false
		}
	}
	return true
}

// account is what the SHM has of the account named name.
func (s *Reader) account(name string) (shm.Person, error) {
	if !validUserID(name) {
		return shm.Person{}, errInvalid
	}
	e, ok := s.persons.ByName(name)
	if !ok {
		return shm.Person{}, errNoPerson
	}
	return e, nil
}

// Person asks person.svc for the account named name: the SHM has not all of
// it.
func (s *Reader) Person(name string) (Person, error) {
	e, err := s.account(name)
	if err != nil {
		return Person{}, err
	}
	var a struct {
		DisplayName  string `json:"display_name"`
		Published    int64  `json:"published_at"`
		Perms        uint32 `json:"bbs_userlevel"`
		ShowNSFW     int    `json:"show_nsfw"`
		NumLoginDays int    `json:"bbs_numlogindays"`
		NumPosts     int    `json:"bbs_numposts"`
		Badpost      int    `json:"bbs_badpost"`
		Email        string `json:"email"`
		Agreement    int    `json:"bbs_ua_version"`
		TwoFA        int    `json:"bbs_2fa"`
	}
	if s.person.Get(&a, protocol.CmdGetAccount, client.Fields("id", e.ID)) != nil {
		return Person{}, errNoPerson
	}
	return Person{
		ID:           e.ID,
		Name:         e.Name,
		DisplayName:  svctext.Visible(a.DisplayName),
		Published:    a.Published,
		Perms:        a.Perms,
		ShowNSFW:     a.ShowNSFW != 0,
		NumLoginDays: a.NumLoginDays,
		NumPosts:     a.NumPosts,
		Badpost:      a.Badpost,
		Email:        a.Email,
		Agreement:    a.Agreement,
		TOTPEnabled:  a.TwoFA != 0,
	}, nil
}

// PersonName is the userid of the account of a person ID.
func (s *Reader) PersonName(id uint64) (string, error) {
	if id == 0 || id > 1<<31-1 {
		return "", errNoPerson
	}
	if e, ok := s.persons.ByID(uint32(id)); ok && e.Name != "" {
		return e.Name, nil
	}
	return "", errNoPerson
}

// Complete gives up to limit userids that start with prefix, in any case.
func (s *Reader) Complete(prefix string, limit int) []string {
	out := []string{}
	if prefix == "" || limit <= 0 {
		return out
	}
	s.persons.Each(func(p shm.Person) bool {
		if len(p.Name) >= len(prefix) && strings.EqualFold(p.Name[:len(prefix)], prefix) {
			out = append(out, p.Name)
		}
		return len(out) < limit
	})
	return out
}
