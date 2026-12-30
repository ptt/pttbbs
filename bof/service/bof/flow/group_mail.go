// Copyright (c) 2026 Hung-Te Lin (piaip) <chungte@gmail.com>
// SPDX-License-Identifier: MIT

// Mails to many. Lemmy has none; as Discourse's group messages, but each
// recipient has a mail of their own, and the text lists who got it, which is
// what replying to all goes by.
//
// Many recipients take long, so callers send to at most GroupMailBatch in a
// request. Each batch is checked, paid and told by itself: when one gets no
// answer, only its recipients are in doubt.

package flow

import (
	"fmt"
	"log"
	"slices"
	"strings"

	"bof/service/bof/protocol"
	"bof/siteapi"
)

const GroupMailBatch = protocol.GroupMailBatch

type groupMailBBS interface {
	// MailRecipient gives the name as its owner spells it, or why that person
	// gets no group mail of a.
	MailRecipient(a Actor, name string) (string, error)
	// MailQuota is of a, today. Money is only told if n mails are not free.
	MailQuota(a Actor, n int) (MailQuota, error)
	CountMails(a Actor, n int)
	// DeliverMail sends m to one recipient; its content may be that of a mail
	// sent already.
	DeliverMail(a Actor, recipient string, m GroupMailText, same MailRef) (Mail, error)
	// CopyMail keeps a mail sent in the mailbox of a.
	CopyMail(a Actor, title string, of MailRef) (Mail, error)
}

type MailRef struct{ Mailbox, File string }

type MailQuota struct {
	Exempt    bool
	Free, Fee int // mails left, and what each one past them costs
	Money     int64
}

func (q MailQuota) cost(n int) (chargeable, cost int) {
	if q.Exempt || n <= q.Free {
		return 0, 0
	}
	return n - q.Free, (n - q.Free) * q.Fee
}

type BadRecipient struct{ Name, Error string }

type GroupMailCheck struct {
	Recipients             []string // those who can get it
	Bad                    []BadRecipient
	Free, Chargeable, Cost int
	CanAfford              bool
}

// GroupMailText: Raw is as the editor of mbbsd wrote it, with its header and
// the list of recipients.
type GroupMailText struct {
	Title, Content string
	Raw            bool
}

type NewGroupMail struct {
	GroupMailText
	Recipients []string // of this batch
	Listed     []string // of all batches; none: this is the only one
	Charge     bool     // for mails that are not free, rather than refuse
	SaveCopy   bool
}

type GroupMailResult struct {
	Sent, Cost int
	Failed     []BadRecipient
	Copy       Mail // if Copied
}

var errMailQuota = &Error{Name: "bbs_mail_quota_exceeded"}

func (f *Flows) mayMail(a Actor, ability siteapi.Ability) error {
	v, err := f.Rules.Check(a, []siteapi.Ability{ability}, AbilityTarget{})
	if err != nil {
		return err
	}
	if len(v) != 1 || v[0].Error != "" {
		return &Error{Name: "bbs_not_allowed"}
	}
	return nil
}

// recipients splits names, each once, into who can get mails and who cannot.
func (f *Flows) recipients(a Actor, names []string, limit int) (good []string, bad []BadRecipient, err error) {
	seen := map[string]bool{"": true}
	names = slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		key := strings.ToLower(strings.TrimSpace(name))
		was := seen[key]
		seen[key] = true
		return was
	})
	switch {
	case len(names) == 0:
		return nil, nil, &Error{ErrInvalid.Name, "recipient_name is required"}
	case len(names) > limit:
		return nil, nil, &Error{ErrInvalid.Name, fmt.Sprintf("recipient_name: at most %d", limit)}
	}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if to, err := f.BBS.MailRecipient(a, name); err != nil {
			bad = append(bad, BadRecipient{name, AsError(err).Name})
		} else {
			good = append(good, to)
		}
	}
	return good, bad, nil
}

// CheckGroupMail tells who can get a mail, and what it would cost.
func (f *Flows) CheckGroupMail(a Actor, names []string) (c GroupMailCheck, err error) {
	if err = f.mayMail(a, siteapi.CanCreateGroupPrivateMessage); err != nil {
		return c, err
	}
	if c.Recipients, c.Bad, err = f.recipients(a, names, f.MaxGroupRecipients); err != nil {
		return c, err
	}
	n := len(c.Recipients)
	q, err := f.BBS.MailQuota(a, n)
	if err != nil {
		return c, err
	}
	c.Free = q.Free
	c.Chargeable, c.Cost = q.cost(n)
	c.CanAfford = c.Cost == 0 || q.Money >= int64(c.Cost)
	return c, nil
}

// takeQuota counts n mails, after they are paid if they are not free.
func (f *Flows) takeQuota(a Actor, n int, charge bool) (cost int, err error) {
	f.quotaMu.Lock()
	defer f.quotaMu.Unlock()
	q, err := f.BBS.MailQuota(a, n)
	if err != nil {
		return 0, err
	}
	chargeable, cost := q.cost(n)
	if cost > 0 {
		if !charge {
			return 0, errMailQuota
		}
		if err = f.BBS.Pay(a.Name, -cost, 0, false, fmt.Sprintf("超額群組寄信手續費 (超額 %d 封)", chargeable)); err != nil {
			return 0, err
		}
	}
	f.BBS.CountMails(a, n)
	return cost, nil
}

// SendGroupMail sends one batch. What is paid is not given back for those that
// fail, as they were good when it was.
func (f *Flows) SendGroupMail(a Actor, m NewGroupMail) (r GroupMailResult, err error) {
	if err = f.mayMail(a, siteapi.CanCreateGroupPrivateMessage); err != nil {
		return r, err
	}
	m.Title = noControls(m.Title)
	for _, c := range []struct{ field, v string }{{"bbs_title", m.Title}, {"content", strings.TrimSpace(m.Content)}} {
		if c.v == "" {
			return r, &Error{ErrInvalid.Name, c.field + " is required"}
		}
	}
	if len(m.Listed) > f.MaxGroupRecipients {
		return r, &Error{ErrInvalid.Name, fmt.Sprintf("bbs_listed_recipient: at most %d", f.MaxGroupRecipients)}
	}
	good, bad, err := f.recipients(a, m.Recipients, GroupMailBatch)
	if err != nil {
		return r, err
	}
	r.Failed = bad
	if len(good) == 0 {
		return r, nil
	}
	if !m.Raw {
		if len(m.Listed) == 0 {
			m.Listed = good
		}
		if !strings.Contains(m.Title, protocol.GroupMailTag) {
			m.Title = protocol.GroupMailTag + " " + m.Title
		}
		m.Content = protocol.GroupMailList(m.Listed) + m.Content
	}
	// Once for all batches, by the first one. Raw ones were checked by the
	// editor of mbbsd, where they can still be changed.
	if !m.Raw && strings.EqualFold(m.Listed[0], good[0]) {
		if err = f.checkMail(a, MailDraft{Recipient: good[0], Title: m.Title, Content: m.Content, Group: true, Recipients: len(m.Listed)}); err != nil {
			return GroupMailResult{}, err
		}
	}
	if r.Cost, err = f.takeQuota(a, len(good), m.Charge); err != nil {
		return GroupMailResult{}, err
	}
	var first MailRef
	for _, to := range good {
		sent, err := f.BBS.DeliverMail(a, to, m.GroupMailText, first)
		if err != nil && first.File != "" {
			// Its recipient may have deleted the first one.
			sent, err = f.BBS.DeliverMail(a, to, m.GroupMailText, MailRef{})
		}
		if err != nil {
			log.Printf("[bof.svc] group mail of %s to %s: %v", a.Name, to, err)
			r.Failed = append(r.Failed, BadRecipient{to, AsError(err).Name})
			continue
		}
		r.Sent++
		first = MailRef{to, sent.File}
		f.BBS.ForwardMail(a, to, sent.File, m.Title)
	}
	if m.SaveCopy && r.Sent > 0 {
		if r.Copy, err = f.BBS.CopyMail(a, m.Title, first); err != nil {
			log.Printf("[bof.svc] copy of a group mail of %s: %v", a.Name, err)
		}
		r.Copy.Copied = err == nil
	}
	return r, nil
}
