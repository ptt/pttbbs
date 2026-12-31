// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"strings"
	"testing"
)

type mailBBS struct {
	*regBBS
	now          Contact
	listed       bool
	set, justify string
	told         string
}

func (b *mailBBS) Contact(string) (Contact, error)       { return b.now, nil }
func (b *mailBBS) EmailAccepts(string) (bool, error)     { return b.listed, nil }
func (b *mailBBS) SetContact(_ Actor, e, j string) error { b.set, b.justify = e, j; return nil }
func (b *mailBBS) ContactChanged(_ Actor, tag, old, _ string) error {
	b.told = tag + " " + old
	return errors.New("unknown") // does not undo it
}

func TestSetContactEmail(t *testing.T) {
	a := Actor{Name: "alice", From: "1.2.3.4"}
	for _, c := range []struct {
		name       string
		now        Contact
		listed     bool
		accept     bool
		email      string
		err, told  string
		set, mails bool
	}{
		{name: "changed", now: Contact{Email: "o@x"}, email: "n@x", told: "ContactEmail o@x", set: true},
		{name: "the same", now: Contact{Email: "n@x"}, email: "n@x", set: true},
		{name: "accepted keeps contact", now: Contact{Email: "o@x", MayAccept: true}, listed: true, accept: true, email: "n@x",
			set: false, mails: true},
		{name: "accepted sets empty contact", now: Contact{MayAccept: true}, listed: true, accept: true, email: "n@x",
			told: "EmailVerify ", set: true, mails: true},
		{name: "not listed", now: Contact{MayAccept: true}, accept: true, email: "n@x", err: "bbs_email_not_auto_approved"},
		{name: "to review", listed: true, accept: true, email: "n@x", err: "bbs_not_allowed"},
		{name: "no email", email: "n", err: "invalid_body_field"},
	} {
		b := &mailBBS{regBBS: &regBBS{bbs: &bbs{}}, now: c.now, listed: c.listed}
		rf := &fakeRegForms{}
		err := (&Flows{BBS: b, RegForms: rf}).SetContactEmail(a, c.email, c.accept)
		if got := ""; err != nil {
			got = AsError(err).Name
			if got != c.err {
				t.Errorf("%s: %q, want %q", c.name, got, c.err)
			}
		} else if c.err != "" {
			t.Errorf("%s: no error, want %q", c.name, c.err)
		}
		if (b.set != "") != c.set || b.told != c.told || (b.mails == 1) != c.mails ||
			strings.HasPrefix(b.justify, "<E-Mail>: ") != c.mails || (rf.verified != "") != c.mails {
			t.Errorf("%s: %+v, verified %q", c.name, b, rf.verified)
		}
	}
}

func TestAcceptByPhone(t *testing.T) {
	for _, c := range []struct {
		name, phone string
		may         bool
		err         string
	}{
		{name: "verified", phone: "886912345678", may: true},
		{name: "no phone", may: true, err: "bbs_not_allowed"},
		{name: "to review", phone: "886912345678", err: "bbs_not_allowed"},
	} {
		b := &mailBBS{regBBS: &regBBS{bbs: &bbs{}}, now: Contact{Email: "o@x", MayAccept: c.may}}
		err := (&Flows{BBS: b, RegForms: &fakeRegForms{verified: c.phone}}).AcceptByPhone(Actor{Name: "alice"})
		got := ""
		if err != nil {
			got = AsError(err).Name
		}
		if ok := c.err == ""; got != c.err || strings.HasPrefix(b.justify, "<SMS>: ") != ok || b.set != "" || (b.mails == 1) != ok {
			t.Errorf("%s: %q %+v", c.name, got, b)
		}
	}
}
