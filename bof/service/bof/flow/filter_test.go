// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// fakeFilter denies "spam", and fines for "ban"; "down" gets no answer.
type fakeFilter struct{ asked []string }

func (f *fakeFilter) Check(_ Actor, d Draft) (v ContentVerdict, err error) {
	f.asked = append(f.asked, fmt.Sprintf("%d %s/%s %q %s %d %v %v", d.Kind, d.Writer.Board, d.Title, d.Text[strings.LastIndex(d.Text, "\n\n")+1:], d.Recipient, d.Recipients, d.Group, d.Edit))
	if strings.Contains(d.Text, "down") {
		return v, errors.New("timeout")
	}
	v.Ban = strings.Contains(d.Text, "ban")
	if v.Deny = v.Ban || strings.Contains(d.Text, "spam"); v.Deny {
		v.Report, v.Reason, v.Details = d.Header, "\x1b[1;31mwhy\x1b[m\nmore", "line"
	}
	return v, nil
}

func (b *bbs) NewWriter(a Actor, board string) (Writer, error) {
	if a.Name == "muted" {
		return Writer{}, errors.New("bbs_not_allowed")
	}
	return Writer{Board: board}, nil
}
func (b *bbs) CheckEditPost(Actor, int32) (Writer, error) {
	return Writer{Board: "Test", Title: "old"}, nil
}
func (b *bbs) CheckComment(Actor, int32, int) (Writer, error) { return Writer{Board: "Test"}, nil }
func (b *bbs) ReportSpam(a Actor, board, _, text string) error {
	if !strings.HasPrefix(text, "作者: "+a.Name+"\n標題: ") {
		return errors.New(text)
	}
	return b.note("report %s/%s", board, a.Name)
}
func (b *bbs) GiveTicket(a Actor, reason, memo string) error { return b.note("ticket %s", a.Name) }

const denied = "why\nmore\n有問題的內容: line"

func setupFilter() (*Flows, *contBBS, *fakeFilter) {
	f, b := setupMails(200, 0)
	c, w := &contBBS{bbs: b}, &fakeFilter{}
	f.BBS, f.Filter = c, w
	return f, c, w
}

func TestFilterMail(t *testing.T) {
	f, b, w := setupFilter()
	me := Actor{Name: "me"}
	one := func(_ any, err error) error { return err }
	send := func(content string, raw bool, batch ...string) error {
		return one(f.SendGroupMail(me, NewGroupMail{GroupMailText: GroupMailText{"t", content, raw}, Recipients: batch, Listed: []string{"amy", "ben", "cat"}}))
	}
	for i, c := range []struct {
		got error
		why string
	}{
		{send("fine", false, "Amy", "ben"), ""},
		{send("fine", false, "cat"), ""}, // not asked again
		{send("spam", true, "amy"), ""},  // mbbsd did
		{send("down", false, "amy"), ""},
		{send("spam", false, "amy"), denied},
		{send("ban", false, "amy"), "why\nmore"},
		{one(f.SendMail(me, NewMail{Recipient: "amy", Title: "t", Content: "spam"})), denied},
	} {
		if c.why == "" && c.got != nil || c.why != "" && *AsError(c.got) != (Error{"bbs_content_denied", c.why}) {
			t.Errorf("%d: %+v", i, c.got)
		}
	}
	if len(w.asked) != 5 || !strings.HasSuffix(w.asked[0], "amy 3 true false") || !strings.HasSuffix(w.asked[4], "amy 1 false false") ||
		len(b.mails.sent) != 5 || !slices.Equal(b.log, []string{"report /me", "report /me", "ticket me", "report /me"}) {
		t.Errorf("%q sent %q, %q", w.asked, b.mails.sent, b.log)
	}
	w.asked = nil
	if _, err := f.SendMail(Actor{Name: "unpaid"}, NewMail{Recipient: "amy", Title: "t", Content: "spam"}); AsError(err).Name != "bbs_not_allowed" || w.asked != nil {
		t.Error(err, w.asked)
	}
}

func TestFilterPosts(t *testing.T) {
	f, b, w := setupFilter()
	me, spam, title := Actor{Name: "me"}, "spam", "new"
	post := func(a Actor) error {
		_, _, err := f.CreatePost(a, NewPost{Board: "Test", Title: "Hello", Body: "spam"})
		return err
	}
	comment := func(text string) error { _, err := f.CreateComment(me, 1, text, 0); return err }
	for i, err := range []error{
		post(me), comment("spam"), f.EditComment(me, 1, 2, "spam"),
		f.EditPost(me, 1, nil, &spam), f.EditPost(me, 1, &title, &spam),
	} {
		if err == nil || *AsError(err) != (Error{"bbs_content_denied", denied}) {
			t.Errorf("%d: %v", i, err)
		}
	}
	want := []string{
		`0 Test/Hello "\nspam\n"  0 false false`, `1 Test/ "spam"  0 false false`, `1 Test/ "spam"  0 false false`,
		`0 Test/old "\nspam\n"  0 false true`, `0 Test/new "\nspam\n"  0 false true`,
	}
	if b.calls != 0 || !slices.Equal(w.asked, want) || !slices.Equal(b.log, []string{"report Test/me", "report Test/me", "report Test/me"}) {
		t.Errorf("%d done, asked %q, %q", b.calls, w.asked, b.log)
	}
	w.asked = nil
	if err := post(Actor{Name: "muted"}); AsError(err).Name != "bbs_not_allowed" || w.asked != nil {
		t.Error(err, w.asked)
	}
	if comment("fine") != nil || f.EditPost(me, 1, &title, nil) != nil || b.calls != 2 || len(w.asked) != 1 {
		t.Error(b.calls, w.asked)
	}
}
