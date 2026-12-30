// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import "testing"

func (b *bbs) SendMail(a Actor, m NewMail, copyTitle string) (Mail, error) {
	b.note("mail %s %q copy %q", m.Recipient, m.Title, copyTitle)
	return Mail{ID: 1, Creator: a.Name, Copied: copyTitle != ""}, nil
}
func (b *bbs) ForwardMail(_ Actor, to, file, title string) { b.forwards = append(b.forwards, to) }
func (b *bbs) MarkMailRead(_ Actor, file string, on bool) error {
	return b.note("read %s %v", file, on)
}
func (b *bbs) MarkAllMailsRead(Actor) error { return b.note("all read") }
func (b *bbs) DeleteMail(_ Actor, file string, on bool) error {
	return b.note("delete %s %v", file, on)
}
func (b *bbs) CreateReport(_ Actor, post int32, floor int, _, reason string) (Report, error) {
	return Report{ID: 1, Type: 1}, b.note("report %d %d %s", post, floor, reason)
}
func (b *bbs) ResolveReport(_ Actor, _ string, typ int, id int32, on bool) (Report, error) {
	return Report{ID: id, Type: typ}, b.note("resolve %d %d %v", typ, id, on)
}
func (b *bbs) FeaturePost(Actor, int32, bool) error { return nil }
func (b *bbs) LockPost(Actor, int32, bool) error    { return nil }
func (b *bbs) SetPostModes(_ Actor, _ int32, on, off []string) error {
	return b.note("modes %v %v", on, off)
}

func TestMailAndReports(t *testing.T) {
	f, b, _ := setup()
	f.Rules = mailRules{}
	a := Actor{Name: "abc"}
	one := func(_ any, err error) error { return err }
	for _, c := range []struct {
		err       error
		want, why string
	}{
		{one(f.SendMail(a, NewMail{Recipient: "bob", Title: "a\n  b", Content: "x", SaveCopy: true})), `mail bob "a   b" copy "(bob) a   b"`, ""},
		{one(f.SendMail(a, NewMail{Recipient: "bob", Title: "t", Content: "x"})), `mail bob "t" copy ""`, ""},
		{one(f.SendMail(a, NewMail{Title: "t", Content: "x"})), "", "recipient_name is required"},
		{one(f.SendMail(a, NewMail{Recipient: "bob", Title: " ", Content: "x"})), "", "bbs_title is required"},
		{one(f.SendMail(a, NewMail{Recipient: "bob", Title: "t", Content: " \n"})), "", "content is required"},
		{f.MarkMailRead(a, "", true), "", "bbs_file"},
		{f.DeleteMail(a, "M.1.A", true), "delete M.1.A true", ""},
		{one(f.ResolveReport(a, "Test", 3, 1, true)), "", "type"},
		{f.SetPostModes(a, 5, []string{"marked"}, nil), "modes [marked] []", ""},
		{f.SetPostModes(a, 5, nil, nil), "", "enable"},
	} {
		if c.why != "" {
			if c.err == nil || AsError(c.err).Message != c.why {
				t.Errorf("%v, want %s", c.err, c.why)
			}
			continue
		}
		if c.err != nil || len(b.log) == 0 || b.log[0] != c.want {
			t.Errorf("%v %q, want %q", c.err, b.log, c.want)
			continue
		}
		b.log = b.log[1:]
	}
	if len(b.log) != 0 {
		t.Errorf("also did %q", b.log)
	}
	if len(b.forwards) != 2 {
		t.Errorf("forwarded to %q", b.forwards)
	}
}
