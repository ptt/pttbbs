// Copyright (c) 2026 Hung-Te Lin (piaip) <chungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"bof/siteapi"
)

// fakeMails: "no..." is nobody, "rej..." rejects, "bad..." fails when it is
// sent to, and the mail of "gone..." cannot be copied.
type fakeMails struct {
	checked []string
	quota   MailQuota
	counted int
	sent    []string // to, or to<from whose mail the content is
	content string
}

func (b *bbs) MailRecipient(_ Actor, name string) (string, error) {
	switch {
	case strings.HasPrefix(name, "no"):
		return "", errors.New("couldnt_find_person")
	case strings.HasPrefix(name, "rej"):
		return "", errors.New("bbs_recipient_rejected")
	}
	return strings.ToLower(name), nil
}
func (b *bbs) MailQuota(Actor, int) (MailQuota, error) { return b.mails.quota, nil }
func (b *bbs) CountMails(_ Actor, n int)               { b.mails.counted += n }
func (b *bbs) Pay(_ string, money, _ int, _ bool, why string) error {
	if b.mails.quota.Money += int64(money); b.mails.quota.Money < 0 {
		return errors.New("bbs_insufficient_money")
	}
	return b.note("pay %d %s", money, why)
}
func (b *bbs) DeliverMail(_ Actor, to string, m GroupMailText, same MailRef) (Mail, error) {
	switch {
	case strings.HasPrefix(to, "bad"), strings.HasPrefix(same.Mailbox, "gone"):
		return Mail{}, errors.New("couldnt_create_private_message")
	case same.File != "":
		to += "<" + same.Mailbox
	default:
		b.mails.content = m.Content
	}
	b.title = m.Title
	b.mails.sent = append(b.mails.sent, to)
	return Mail{File: "M.1"}, nil
}
func (b *bbs) CopyMail(_ Actor, title string, of MailRef) (Mail, error) {
	return Mail{ID: 5, Title: title}, b.note("copy of %s", of.Mailbox)
}

type mailRules struct{ Rules }

func (mailRules) Check(a Actor, abilities []siteapi.Ability, _ AbilityTarget) ([]Verdict, error) {
	if a.Name == "unpaid" || len(abilities) != 1 || abilities[0] != siteapi.CanCreateGroupPrivateMessage && abilities[0] != siteapi.CanCreatePrivateMessage {
		return []Verdict{{Error: "bbs_not_allowed"}}, nil
	}
	return []Verdict{{}}, nil
}

// fakeFilter denies "spam", and fines for "ban".
func (b *bbs) CheckMail(_ Actor, d MailDraft) (v ContentVerdict, err error) {
	b.mails.checked = append(b.mails.checked, fmt.Sprint(d.Recipient, d.Group, d.Recipients))
	v.Ban = strings.Contains(d.Content, "ban")
	if v.Deny = v.Ban || strings.Contains(d.Content, "spam"); v.Deny {
		v.Reason, v.Details = "\x1b[1;31mwhy\x1b[m\nmore", "line"
	}
	return v, nil
}
func (b *bbs) GiveTicket(a Actor, reason, memo string) error { return b.note("ticket %s", a.Name) }

func TestMailFilter(t *testing.T) {
	f, b := setupMails(200, 0)
	me := Actor{Name: "me"}
	one := func(_ any, err error) error { return err }
	send := func(content string, raw bool, batch ...string) error {
		_, err := f.SendGroupMail(me, NewGroupMail{GroupMailText: GroupMailText{"t", content, raw}, Recipients: batch, Listed: []string{"amy", "ben", "cat"}})
		return err
	}
	for _, c := range []struct {
		err, why string
		got      error
	}{
		{"", "", send("fine", false, "Amy", "ben")},
		{"", "", send("fine", false, "cat")}, // not asked again
		{"", "", send("spam", true, "amy")},  // mbbsd did
		{"bbs_content_denied", "why\nmore\n有問題的內容: line", send("spam", false, "amy")},
		{"bbs_content_denied", "why\nmore", send("ban", false, "amy")},
		{"bbs_content_denied", "why\nmore\n有問題的內容: line", one(f.SendMail(me, NewMail{Recipient: "amy", Title: "t", Content: "spam"}))},
	} {
		if c.err == "" && c.got == nil {
			continue
		}
		if e := AsError(c.got); e.Name != c.err || e.Message != c.why {
			t.Errorf("%q: %+v", c.err, e)
		}
	}
	if fmt.Sprint(b.mails.checked) != "[amytrue 3 amytrue 3 amytrue 3 amyfalse 1]" || len(b.mails.sent) != 4 || b.mails.counted != 4 || !slices.Equal(b.log, []string{"ticket me"}) {
		t.Errorf("%q sent %q, %d, %q", b.mails.checked, b.mails.sent, b.mails.counted, b.log)
	}
	b.mails.checked = nil
	if _, err := f.SendMail(Actor{Name: "unpaid"}, NewMail{Recipient: "amy", Title: "t", Content: "spam"}); AsError(err).Name != "bbs_not_allowed" || b.mails.checked != nil {
		t.Error(err, b.mails.checked)
	}
}

func setupMails(free int, money int64) (*Flows, *bbs) {
	f, b, _ := setup()
	f.Rules, f.MaxGroupRecipients = mailRules{}, 60
	b.mails.quota = MailQuota{Free: free, Fee: 5, Money: money}
	return f, b
}

var hello = GroupMailText{Title: "hi", Content: "body"}

func TestCheckGroupMail(t *testing.T) {
	f, _ := setupMails(1, 9)
	c, err := f.CheckGroupMail(Actor{Name: "me"}, []string{"Amy", "nobody", " amy ", "rejector", "", "ben", "cat"})
	if err != nil || !slices.Equal(c.Recipients, []string{"amy", "ben", "cat"}) || c.Chargeable != 2 || c.Cost != 10 || c.CanAfford ||
		fmt.Sprint(c.Bad) != "[{nobody couldnt_find_person} {rejector bbs_recipient_rejected}]" {
		t.Errorf("%+v %v", c, err)
	}
	if _, err = f.CheckGroupMail(Actor{Name: "unpaid"}, []string{"amy"}); AsError(err).Name != "bbs_not_allowed" {
		t.Error(err)
	}
	if _, err = f.CheckGroupMail(Actor{Name: "me"}, []string{" "}); AsError(err).Name != ErrInvalid.Name {
		t.Error(err)
	}
	var many []string
	for i := range 61 {
		many = append(many, fmt.Sprint("u", i))
	}
	if _, err = f.CheckGroupMail(Actor{Name: "me"}, many); AsError(err).Name != ErrInvalid.Name {
		t.Error(err)
	}
	if _, err = f.CheckGroupMail(Actor{Name: "me"}, many[:60]); err != nil {
		t.Error(err)
	}
	if _, err = f.SendGroupMail(Actor{Name: "me"}, NewGroupMail{GroupMailText: hello, Recipients: many[:GroupMailBatch+1]}); AsError(err).Name != ErrInvalid.Name {
		t.Error("a batch may be larger than ", GroupMailBatch, err)
	}
}

func TestSendGroupMail(t *testing.T) {
	f, b := setupMails(10, 0)
	r, err := f.SendGroupMail(Actor{Name: "me"}, NewGroupMail{GroupMailText: hello,
		Recipients: []string{"nobody", "gone1", "amy", "bad1", "ben"}, SaveCopy: true})
	// The mail of gone1 is not there to copy: amy's has the content again.
	if err != nil || r.Sent != 3 || r.Cost != 0 || !r.Copy.Copied || !slices.Equal(b.mails.sent, []string{"gone1", "amy", "ben<amy"}) ||
		fmt.Sprint(r.Failed) != "[{nobody couldnt_find_person} {bad1 couldnt_create_private_message}]" {
		t.Errorf("%+v %v %q", r, err, b.mails.sent)
	}
	if b.mails.counted != 4 || !slices.Equal(b.forwards, []string{"gone1", "amy", "ben"}) || !slices.Equal(b.log, []string{"copy of ben"}) {
		t.Errorf("%d %q %q", b.mails.counted, b.forwards, b.log)
	}
	want := "※ [通告] 共 4 人收件\n※ gone1 amy bad1 ben\n" + strings.Repeat("-", 75) + "\n\nbody"
	if b.title != "[通告] hi" || b.mails.content != want {
		t.Errorf("%q %q", b.title, b.mails.content)
	}
}

func TestSendGroupMailBatch(t *testing.T) {
	f, b := setupMails(10, 0)
	m := NewGroupMail{GroupMailText: hello, Recipients: []string{"ben"}, Listed: []string{"amy", "ben"}}
	if _, err := f.SendGroupMail(Actor{Name: "me"}, m); err != nil || !strings.Contains(b.mails.content, "共 2 人收件\n※ amy ben\n") {
		t.Errorf("%v %q", err, b.mails.content)
	}
	m.Raw = true
	if _, err := f.SendGroupMail(Actor{Name: "me"}, m); err != nil || b.mails.content != "body" || b.title != "hi" {
		t.Errorf("raw: %v %q %q", err, b.title, b.mails.content)
	}
}

func TestGroupMailCost(t *testing.T) {
	m := NewGroupMail{GroupMailText: hello, Recipients: []string{"amy", "ben", "cat"}}
	for _, c := range []struct {
		free   int
		money  int64
		exempt bool
		charge bool
		cost   int
		err    string
	}{
		{3, 0, false, false, 0, ""},
		{2, 100, false, false, 0, "bbs_mail_quota_exceeded"},
		{1, 10, false, true, 10, ""},
		{1, 9, false, true, 0, "bbs_insufficient_money"},
		{0, 0, true, false, 0, ""},
	} {
		f, b := setupMails(c.free, c.money)
		b.mails.quota.Exempt = c.exempt
		m.Charge = c.charge
		r, err := f.SendGroupMail(Actor{Name: "me"}, m)
		if c.err != "" {
			if err == nil || AsError(err).Name != c.err || b.mails.sent != nil || b.mails.counted != 0 {
				t.Errorf("%+v: %v, sent %q", c, err, b.mails.sent)
			}
			continue
		}
		if err != nil || r.Sent != 3 || r.Cost != c.cost || b.mails.counted != 3 {
			t.Errorf("%+v: %+v %v", c, r, err)
		}
	}
}
