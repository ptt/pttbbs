// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"bof-site/fhdr"
	"bof/lib/flags"
	"bof/service/mailbox/store"
	"bof/service/mailer/daemon"
)

// homeMails reads the mails of user from its home (without CONFIG_MAILBOX).
func homeMails(bbsHome, user string, t text) ([]daemon.HomeMail, error) {
	home := filepath.Join(bbsHome, "home", user[:1], user)
	dir, err := os.ReadFile(filepath.Join(home, ".DIR"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	mails := make([]daemon.HomeMail, 0, len(dir)/fhdr.Size)
	for ; len(dir) >= fhdr.Size; dir = dir[fhdr.Size:] {
		h := (*fhdr.Header)(dir)
		name := h.Filename()
		if !store.ValidFilename(name) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(home, name))
		if err != nil {
			log.Printf("[mailer.svc] The mailbox of %s: %s: %v", user, name, err)
			continue
		}
		mode := h.Filemode()
		mails = append(mails, daemon.HomeMail{
			Owner:   t.fromMB([]byte(h.Owner())),
			Title:   t.fromMB(h.Title()),
			Date:    t.fromMB([]byte(h.Date())),
			Time:    h.Modified(),
			Read:    mode&flags.PrivateMessageRead != 0,
			Marked:  mode&flags.PrivateMessageBBSMarked != 0,
			Replied: mode&flags.PrivateMessageBBSReplied != 0,
			Body:    t.FromStorage(raw),
		})
	}
	return mails, nil
}
