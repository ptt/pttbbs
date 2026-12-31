// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"log"
	"strings"
	"time"

	personclient "bof/service/person/client"
)

// Contact is the contact email of an account, and whether an email may
// (or a phone) accept it: not yet accepted, old enough, and not one to be reviewed.
type Contact struct {
	Email     string
	MayAccept bool
}

type emailBBS interface {
	Contact(user string) (Contact, error)
	// EmailAccepts: email is in etc/email/auto_approve.
	EmailAccepts(email string) (bool, error)
	// SetContact also accepts the account if there is a justify.
	SetContact(a Actor, email, justify string) error
	// ContactChanged logs the change for the person, and mails old.
	ContactChanged(a Actor, tag, old, email string) error
}

// SetContactEmail makes email the contact email of the actor, and with accept
// has it accept the account without overwriting an existing contact email.
// The caller had the actor prove to be the person, and to read email.
func (f *Flows) SetContactEmail(a Actor, email string, accept bool) error {
	if !strings.Contains(email, "@") || strings.ContainsAny(email, " \r\n") {
		return ErrInvalid
	}
	now, err := f.BBS.Contact(a.Name)
	if err != nil {
		return err
	}
	tag, justify := "ContactEmail", ""
	if accept {
		if !now.MayAccept {
			return &Error{Name: "bbs_not_allowed"}
		}
		if ok, err := f.BBS.EmailAccepts(email); err != nil {
			return err
		} else if !ok {
			return &Error{Name: "bbs_email_not_auto_approved"}
		}
		p, err := f.BBS.Person(a.Name)
		if err != nil {
			return err
		}
		// First: an email accepts an account only once.
		if err := f.RegForms.SetVerification(int64(p.ID), personclient.VerifiedByEmail, strings.ToLower(email)); err != nil {
			log.Printf("[bof.svc] verification of %s: %v", a.Name, err)
			return &Error{Name: "bbs_person_unavailable"}
		}
		tag, justify = "EmailVerify", "<E-Mail>: "+time.Now().Format("01/02/2006 15:04:05 Mon")
	}
	target := email
	if accept && now.Email != "" {
		target = ""
	}
	if err := f.BBS.SetContact(a, target, justify); err != nil {
		return err
	}
	if target != "" && target != now.Email {
		if err := f.BBS.ContactChanged(a, tag, now.Email, target); err != nil {
			log.Printf("[bof.svc] telling %s of the new email of %s: %v", now.Email, a.Name, err)
		}
	}
	if accept {
		f.tellAccepted(a.Name)
	}
	return nil
}

// AcceptByPhone accepts the account of the actor by the phone that
// register.svc recorded for it.
func (f *Flows) AcceptByPhone(a Actor) error {
	now, err := f.BBS.Contact(a.Name)
	if err != nil {
		return err
	}
	if !now.MayAccept {
		return &Error{Name: "bbs_not_allowed"}
	}
	p, err := f.BBS.Person(a.Name)
	if err != nil {
		return err
	}
	phone, err := f.RegForms.VerifiedKey(int64(p.ID), personclient.VerifiedByPhone)
	if err != nil {
		log.Printf("[bof.svc] phone of %s: %v", a.Name, err)
		return &Error{Name: "bbs_person_unavailable"}
	}
	if phone == "" {
		return &Error{Name: "bbs_not_allowed"}
	}
	if err := f.BBS.SetContact(a, "", "<SMS>: "+time.Now().Format("01/02/2006")); err != nil {
		return err
	}
	f.tellAccepted(a.Name)
	return nil
}

// tellAccepted has the sessions of person take the new permissions, and mails
// the person; false if the mail failed.
func (f *Flows) tellAccepted(person string) bool {
	if err := f.BBS.RegFormDecided(person, ""); err != nil {
		log.Printf("[bof.svc] acceptance of %s: %v", person, err)
	}
	body := f.BBS.ReadRegFile("reg/accepted")
	if body == "" {
		body = "您的帳號已通過認證。\n"
	}
	if err := f.BBS.MailFile(person, "[系統通知] 帳號認證通過", body, nil); err != nil {
		log.Printf("[bof.svc] mail of acceptance to %s: %v", person, err)
		return false
	}
	return true
}
