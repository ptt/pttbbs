// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"fmt"
	"log"
	"strings"
	"time"

	"bof/siteapi"
)

const (
	statusOK     = "OK"
	statusReject = "REJECT"
	statusErr    = "ERR"
)

// prettySubject replaces the subjects of bounces with a friendly one.
func prettySubject(subject string) string {
	table := []struct{ prefix, title string }{
		{"Undelivered Mail Returned to Sender", "<對方退信通知>"},
		{"Returned mail: see transcript for details", "<對方退信通知>"},
	}
	for _, t := range table {
		if strings.HasPrefix(subject, t.prefix) {
			return t.title
		}
	}
	return subject
}

// ownerOf gives fileheader_t.owner for sender, as the old bbsmail did: the
// part before the first ' ', '.' or '@', with a '.' to tell it's not a
// local user, in a byte more than a name may have.
func ownerOf(sender string) string {
	idLen := siteapi.SiteLimits.ActorNameMaxLength
	s := strings.TrimLeft(sender, " .@")
	if s != "" {
		if i := strings.IndexAny(s, " .@"); i >= 0 {
			s = s[:i]
		}
		s += "."
		if len(s) > idLen+1 {
			s = s[:idLen] + "."
		}
	} else if len(sender) > idLen+1 {
		s = sender[:idLen+1]
	} else {
		s = sender
	}
	return s
}

// decodeMail decodes incoming mails (replaced in tests).
var decodeMail = func(raw []byte, tx Text) ParsedMail { return ParseMail(raw, tx, false) }

// receiverID gives the BBS user id in "userid" or "userid.bbs".
func receiverID(receiver string) string {
	receiver = strings.TrimLeft(receiver, ".")
	if i := strings.IndexByte(receiver, '.'); i >= 0 {
		receiver = receiver[:i]
	}
	return receiver
}

// mailHeader is the header of mails in the BBS.
func mailHeader(author, title string, t time.Time) string {
	return "作者: " + author + "\n標題: " + title + "\n時間: " +
		t.Format("Mon Jan _2 15:04:05 2006") + "\n\n"
}

// deliver puts a mail from the Internet in the mailbox of receiver.
func (s *Server) deliver(receiver string, raw []byte) (string, string) {
	userid := receiverID(receiver)
	uid, registered, rejects := s.bbs.LoadMailUser(userid)
	if uid < 1 {
		msg := fmt.Sprintf("BBS user <%s> not existed", userid)
		s.mailog(msg)
		return statusReject, msg
	}
	if rejects { // 不接受站外信
		return statusReject, "rejects outside mails"
	}

	// A mail that can't be decoded is still delivered, as it is.
	m, ok := safely("decoding a mail to "+registered, func() ParsedMail {
		return decodeMail(raw, s.cfg.Text)
	})
	if !ok {
		m, ok = safely("decoding a mail to "+registered+" (legacy)", func() ParsedMail {
			return ParseMail(raw, s.cfg.Text, true)
		})
	}
	if !ok {
		m = ParsedMail{Body: normalizeBody(mailDecoder{s.cfg.Text}.unlabelled(raw))}
	}
	sender := m.Sender
	if !strings.Contains(sender, "@") { // 由 local host 寄信
		sender += "@" + s.cfg.Hostname
	}
	title := m.Subject
	if title == "" {
		r := []rune(sender)
		if len(r) > 64 {
			r = r[:64]
		}
		title = "來自 " + string(r)
	}
	// Cut as in the fileheader for the files; mailbox.svc keeps it whole.
	if !s.cfg.Mailbox {
		title = s.cfg.Text.Truncate(title, siteapi.SiteLimits.MaxPostTitleLength)
	}

	if err := s.deliverHome(registered, ownerOf(sender), prettySubject(title),
		mailHeader(sender, title, time.Now())+m.Body); err != nil {
		log.Printf("[mailer.svc] Deliver %s => %s: %v", sender, registered, err)
		return statusErr, "cannot deliver"
	}
	s.mailog(fmt.Sprintf("%s => %s", sender, registered))
	return statusOK, ""
}

// notify tells a BBS user something in a BBS mail from SYSOP.
func (s *Server) notify(userid, title, body string) error {
	uid, registered, _ := s.bbs.LoadMailUser(userid)
	if uid < 1 {
		return fmt.Errorf("no such user %s", userid)
	}
	if !s.cfg.Mailbox {
		title = s.cfg.Text.Truncate(title, siteapi.SiteLimits.MaxPostTitleLength)
	}
	return s.deliverHome(registered, sysopOwner, title,
		mailHeader(sysopOwner+" (系統通知)", title, time.Now())+body)
}

// deliverHome puts a mail (in UTF-8) in the mailbox of userid: as it is in
// mailbox.svc with CONFIG_MAILBOX, else as the site has it in files.
func (s *Server) deliverHome(userid, owner, title, content string) error {
	if s.cfg.Mailbox {
		return s.bbs.DeliverMailboxUTF8(userid, owner, title, content)
	}
	return s.bbs.DeliverHomeMail(userid, owner, title, content)
}
