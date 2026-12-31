// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"strings"
	"testing"

	personclient "bof/service/person/client"
)

type fakeRegForms struct {
	reason string
	err    error
	calls  int

	verified string
}

func (f *fakeRegForms) SetVerification(_ int64, _ int, key string) error {
	f.verified = key
	return nil
}

func (f *fakeRegForms) VerifiedKey(int64, int) (string, error) { return f.verified, nil }

func (f *fakeRegForms) ApproveRegForm(id, admin uint32, approve bool, reason string) (*personclient.RegFormView, error) {
	f.calls++
	f.reason = reason
	if f.err != nil {
		return nil, f.err
	}
	return &personclient.RegFormView{ID: id, PersonID: 123, Username: "alice", Realname: "王小明"}, nil
}

type regBBS struct {
	*bbs
	refuse, mailErr              error
	title, body, rejection, line string
	mails                        int
}

func (b *regBBS) CanReviewRegForm(Actor) error { return b.refuse }
func (b *regBBS) MailFile(_, title, body string, _ []byte) error {
	b.mails++
	b.title, b.body = title, body
	return b.mailErr
}
func (b *regBBS) RegFormDecided(_, r string) error { b.rejection = r; return nil }
func (b *regBBS) ReadRegFile(name string) string   { return "<" + name + ">" }
func (b *regBBS) LogRegReview(line string) error   { b.line = line; return nil }

func TestReviewRegForm(t *testing.T) {
	b, rf := &regBBS{bbs: &bbs{}}, &fakeRegForms{}
	f := &Flows{BBS: b, RegForms: rf}
	a := Actor{Name: "sysop"}

	if _, _, err := f.ReviewRegForm(a, 42, false, " ", ""); err == nil || rf.calls != 0 {
		t.Fatalf("no reason: %v, %d calls", err, rf.calls)
	}
	if _, ok, err := f.ReviewRegForm(a, 42, true, "", "WEB-PAGE"); err != nil || !ok ||
		b.body != "<reg/accepted>" || b.rejection != "" || b.line != "sysop WEB-PAGE finished: 1 forms\n" {
		t.Fatalf("approve: %v %v %+v", ok, err, b)
	}
	b.line = ""
	if _, ok, err := f.ReviewRegForm(a, 42, false, "地址\n不完整", ""); err != nil || !ok || rf.reason != "地址 不完整" ||
		!strings.Contains(b.body, "[退回原因] 地址 不完整") || !strings.HasSuffix(b.body, "<reg_reject.notes>") ||
		strings.Contains(b.body, "sysop") || strings.Contains(b.body, "#P") ||
		!strings.HasPrefix(b.rejection, "#P") || b.line != "" {
		t.Fatalf("deny: %v %v %+v", ok, err, b)
	}

	// The decision stays when the mail fails, and the caller is told.
	b.mailErr = errors.New("unknown")
	if _, ok, err := f.ReviewRegForm(a, 42, true, "", ""); err != nil || ok {
		t.Fatalf("mail failed: %v %v", ok, err)
	}
	// Nobody is told of a decision that was not made.
	b.mails, rf.err = 0, personclient.Error("bbs_registration_already_decided")
	if _, _, err := f.ReviewRegForm(a, 42, true, "", ""); AsError(err).Name != "bbs_registration_already_decided" || b.mails != 0 {
		t.Fatalf("decided: %v, %d mails", err, b.mails)
	}
	rf.err = errors.New("person.svc: dial unix: refused")
	if _, _, err := f.ReviewRegForm(a, 42, true, "", ""); AsError(err).Name != "bbs_person_unavailable" {
		t.Fatalf("down: %v", err)
	}
	rf.calls, b.refuse = 0, errors.New("bbs_not_allowed")
	if _, _, err := f.ReviewRegForm(a, 42, true, "", ""); err == nil || rf.calls != 0 {
		t.Fatalf("refused: %v, %d calls", err, rf.calls)
	}
}
