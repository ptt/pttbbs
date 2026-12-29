// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

import (
	"database/sql/driver"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"bof/siteapi"
)

// ServiceName returns name in UTF-8, as nest.svc keeps names. One that is
// not (the owner of a system post, as older BoF sent it) is in the encoding of
// before.
func ServiceName(name string) string {
	if utf8.ValidString(name) {
		return name
	}
	return strings.TrimSpace(siteapi.Legacy.ImportText([]byte(name)))
}

// PersonID identifies a user (a Lemmy person) for real. It is the person ID
// of person.svc (userec_t.person_id) with the top bit set (personTag):
// PersonOf(id). 0 means unknown (e.g. system posts, or legacy records whose
// author cannot be resolved any more).
//
// Records written before person IDs keep the BBS account instead: user_t
// of include/pttstruct.h ({ int unum; time4_t firstlogin; }) as one 64-bit
// integer with the same bits as in (little-endian) memory, i.e. firstlogin
// << 32 | unum, unum the slot of .PASSWDS. firstlogin 0 with a usernum is
// the author of a legacy anonymous post whose account cannot be told any
// more. Reading turns them into person IDs (NormPerson) until the
// converter has rewritten every record (see SetPersonForms).
//
// Every record that nest.svc keeps about what a user did has both the name
// shown for the user (which may be changed, e.g. for anonymous posts) and
// this PersonID.
type PersonID uint64

const (
	userPersonTag = 0x80000000 // PERSON_TAG of user_t.unum
	personTag     = 1 << 63
)

// MakePersonID returns the PersonID of the account in slot usernum created at
// firstlogin, or of the person ID a tagged usernum holds.
func MakePersonID(usernum int, firstlogin uint32) PersonID {
	if u := uint32(usernum); u&userPersonTag != 0 {
		return PersonOf(u &^ userPersonTag)
	}
	if usernum <= 0 {
		return 0
	}
	return PersonID(uint64(firstlogin)<<32 | uint64(uint32(usernum)))
}

// PersonOf returns the PersonID of person id (of person.svc).
func PersonOf(id uint32) PersonID {
	if id == 0 {
		return 0
	}
	return PersonID(personTag | uint64(id))
}

// Person returns the person ID p holds, if it is one rather than an account.
func (p PersonID) Person() (uint32, bool) {
	if p&personTag == 0 {
		return 0, false
	}
	return uint32(p), true
}

// Usernum returns the slot of the account in .PASSWDS (user_t.unum); 0 for
// a person ID.
func (p PersonID) Usernum() int {
	if p&personTag != 0 {
		return 0
	}
	return int(int32(uint32(p)))
}

// Firstlogin returns the creation time of the account (user_t.firstlogin);
// 0 for a person ID.
func (p PersonID) Firstlogin() uint32 {
	if p&personTag != 0 {
		return 0
	}
	return uint32(uint64(p) >> 32)
}

func (p PersonID) String() string { return fmt.Sprintf("%d", uint64(p)) }

// ParsePersonID parses a PersonID in decimal, as in IPC and RFC 822
// headers, as NormPerson gives it.
func ParsePersonID(s string) PersonID {
	return NormPerson(ParseRawPersonID(s))
}

// ParseRawPersonID parses a PersonID as written, old forms kept.
func ParseRawPersonID(s string) PersonID {
	v, _ := strconv.ParseUint(s, 10, 64)
	return PersonID(v)
}

// NormWritePerson turns an old form into its person ID, or 0 if it cannot
// be told (or has no firstlogin), so writes never store old forms.
func NormWritePerson(p PersonID) PersonID {
	if !p.IsOld() {
		return p
	}
	if p.Firstlogin() == 0 {
		return 0
	}
	if n := NormPerson(p); !n.IsOld() {
		return n
	}
	return 0
}

// ParseWritePersonID parses a PersonID for writing, never keeping old forms.
func ParseWritePersonID(s string) PersonID {
	return NormWritePerson(ParseRawPersonID(s))
}

// IsOld tells whether p is the old form (a BBS account, user_t).
func (p PersonID) IsOld() bool { return p != 0 && p&personTag == 0 }

// Value stores p in SQLite as the int64 of the same bits (person IDs are
// then negative), which database/sql takes where it refuses a uint64 with
// the top bit.
func (p PersonID) Value() (driver.Value, error) { return int64(p), nil }

// Scan reads what Value stored, as NormPerson gives it.
func (p *PersonID) Scan(src any) error {
	switch v := src.(type) {
	case int64:
		*p = NormPerson(PersonID(uint64(v)))
	case nil:
		*p = 0
	default:
		return fmt.Errorf("PersonID: cannot scan %T", src)
	}
	return nil
}

// PersonForms turns the old form of a person into its person ID (Norm,
// which keeps what it cannot tell), and the person ID of an account into
// the old form of that account (Old, 0 if none), while records of both
// forms are kept.
type PersonForms interface {
	Norm(p PersonID) PersonID
	Old(p PersonID) PersonID
}

var personForms atomic.Pointer[PersonForms]

// SetPersonForms makes reading normalize persons with f; nil (once every
// record is converted, or without person.svc) leaves them as they are.
func SetPersonForms(f PersonForms) {
	if f == nil {
		personForms.Store(nil)
		return
	}
	personForms.Store(&f)
}

// NormPerson is p as a person ID, if p is an old form that can be told.
func NormPerson(p PersonID) PersonID {
	if !p.IsOld() {
		return p
	}
	if f := personForms.Load(); f != nil {
		return (*f).Norm(p)
	}
	return p
}

// NormPersonAt is NormPerson, also telling the author of a legacy
// anonymous post (firstlogin 0) by the time at it was posted, if the forms
// can (NormAt).
func NormPersonAt(p PersonID, at int64) PersonID {
	f := personForms.Load()
	if f == nil || !p.IsOld() {
		return p
	}
	if e, ok := (*f).(interface {
		NormAt(p PersonID, at int64) PersonID
	}); ok {
		return e.NormAt(p, at)
	}
	return (*f).Norm(p)
}

// NormPersonErr is NormPerson, but tells when the person could not be
// asked about (forms with NormErr), so that a converter does not take the
// old form as final; false if there are no forms.
func NormPersonErr(p PersonID) (PersonID, bool, error) {
	f := personForms.Load()
	if f == nil {
		return p, false, nil
	}
	if !p.IsOld() {
		return p, true, nil
	}
	if e, ok := (*f).(interface {
		NormErr(p PersonID) (PersonID, error)
	}); ok {
		n, err := e.NormErr(p)
		return n, true, err
	}
	return (*f).Norm(p), true, nil
}

// OldPerson is the old form of the account of person ID p while old forms
// are still kept, else 0: what records written before may name it by.
func OldPerson(p PersonID) PersonID {
	if p.IsOld() || p == 0 {
		return 0
	}
	if f := personForms.Load(); f != nil {
		return (*f).Old(p)
	}
	return 0
}

// Person is a person as Lemmy has it (its person table): ID is a small
// serial (Lemmy and its clients use int32, and JavaScript numbers), Name the
// BBS userid and DisplayName the BBS nickname. User is its BBS account
// (Lemmy's local_user; usernum and firstlogin, as the usernum alone is not
// enough: .PASSWDS reuses the slots of deleted accounts).
//
// A userid may be taken again after its account is deleted: the old person
// is then marked Deleted (keeping its name), as Lemmy keeps the names of
// deleted persons. Persons without an account are either Anonymous (the
// nickname of an anonymous post, which must not lead to its author; named
// anon<id>) or legacy (the userid of an account that cannot be told any
// more; Deleted from the start).
type Person struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"`
	User        PersonID `json:"-"` // local_user.bbs_user: the BBS account, 0 if none
	Anonymous   bool     `json:"-"` // bbs_anonymous
	Deleted     bool     `json:"deleted"`
	Published   int64    `json:"published"`
	Updated     int64    `json:"updated,omitempty"`
}
