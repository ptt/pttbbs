// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"fmt"
	"log"
	"time"

	personclient "bof/service/person/client"
)

type regformBBS interface {
	CanReviewRegForm(a Actor) error
	// RegFormDecided has the sessions of person take the new permissions,
	// and keeps rejection to show before the next form ("": removes it).
	RegFormDecided(person, rejection string) error
	// ReadRegFile reads a file of etc/, "" if there is none.
	ReadRegFile(name string) string
	LogRegReview(line string) error
}

// RegForms is person.svc, for how accounts are accepted.
type RegForms interface {
	ApproveRegForm(appID, adminID uint32, approve bool, denyReason string) (*personclient.RegFormView, error)
	SetVerification(id int64, method int, key string) error
	VerifiedKey(id int64, method int) (string, error)
}

// ReviewRegForm approves or denies a form and mails its person, who is not
// told by whom. mode is for the log ("": the caller has its own). notified is
// false if the mail failed: the decision stays.
func (f *Flows) ReviewRegForm(a Actor, appID uint32, approve bool, reason, mode string) (v *personclient.RegFormView, notified bool, err error) {
	reason = oneLine(reason)
	if appID == 0 || (!approve && reason == "") {
		return nil, false, ErrInvalid
	}
	if err := f.BBS.CanReviewRegForm(a); err != nil {
		return nil, false, err
	}
	admin, err := f.BBS.Person(a.Name)
	if err != nil {
		return nil, false, err
	}
	if v, err = f.RegForms.ApproveRegForm(appID, uint32(admin.ID), approve, reason); err != nil {
		var named personclient.Error
		if !errors.As(err, &named) {
			log.Printf("[bof.svc] form %d: %v", appID, err)
			err = &Error{Name: "bbs_person_unavailable"}
		}
		return nil, false, err
	}

	if approve {
		notified = f.tellAccepted(v.Username)
	} else {
		body := rejectionText(v, reason) + f.BBS.ReadRegFile("reg_reject.notes")
		// Who to reply to, only for mbbsd to read.
		if err := f.BBS.RegFormDecided(v.Username, fmt.Sprintf("#P%010d\n\n", admin.ID)+body); err != nil {
			log.Printf("[bof.svc] form %d of %s: %v", appID, v.Username, err)
		}
		if err := f.BBS.MailFile(v.Username, "[註冊認證申請單退回記錄]", body, nil); err != nil {
			log.Printf("[bof.svc] mail of form %d to %s: %v", appID, v.Username, err)
		} else {
			notified = true
		}
	}
	if mode != "" {
		if err := f.BBS.LogRegReview(fmt.Sprintf("%s %s finished: 1 forms\n", admin.Name, oneLine(mode))); err != nil {
			log.Printf("[bof.svc] log of form %d: %v", appID, err)
		}
	}
	return v, notified, nil
}

func rejectionText(v *personclient.RegFormView, reason string) string {
	return fmt.Sprintf("使用者ID: %s\n真實姓名: %s\n職業學校: %s\n目前住址: %s\n上站位置: %s\n----\n"+
		"%s 註冊認證申請單被退回。\n\x1b[1;33m[退回原因] %s\x1b[m\n--\n",
		v.Username, oneLine(v.Realname), oneLine(v.Career), oneLine(v.Address), oneLine(v.Lasthost),
		time.Now().Format("01/02/2006 15:04:05 Mon"), reason)
}
