// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Reading a mailbox out of a backup (mailbox.ctl extract-backup), read only
// and without mailbox.svc: a backup has no accounts to resolve a userid, so
// a mailbox is named by its userid and published (the firstlogin of its
// account), as one userid may have had several accounts.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// BackupBox is a mailbox with records.
type BackupBox struct {
	Mailbox      string
	Published    uint32
	Mails, Trash int
}

// Boxes lists the mailboxes of userid mailbox ("" for all), by userid then
// published.
func (s *Store) Boxes(mailbox string) ([]BackupBox, error) {
	refs, err := s.listBoxes()
	if err != nil {
		return nil, err
	}
	var out []BackupBox
	for _, r := range refs {
		if mailbox != "" && boxName(r.lbox) != lower(mailbox) {
			continue
		}
		recs, err := records(s.db, r.lbox)
		if err != nil {
			return out, err
		}
		b := BackupBox{Mailbox: r.name}
		for _, m := range recs {
			b.Published = m.MailboxPublished
			if m.Deleted {
				b.Trash++
			} else {
				b.Mails++
			}
		}
		out = append(out, b)
	}
	return out, nil
}

// Extract writes the inbox (or the trash) of a mailbox into dir as a home
// has it: the mail files in the encoding of Options.Codec, and the list of them by
// writeList. It returns the mails written.
func (s *Store) Extract(mailbox string, published uint32, trash bool, dir string, writeList func(dir string, rs []Record) error) (int, error) {
	if s.opts.Codec == nil {
		return 0, errNoCodec
	}
	if err := checkMailbox(mailbox); err != nil {
		return 0, err
	}
	recs, err := records(s.db, boxKey(mailbox, published))
	if err != nil {
		return 0, err
	}
	if len(recs) == 0 {
		return 0, errorf(ErrNoMailbox, "%s (published %d)", mailbox, published)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, err
	}
	var rs []Record
	n := 0
	for _, m := range recs {
		name := m.Filename()
		if m.Deleted != trash || name == "" || name[0] == '.' || strings.ContainsRune(name, '/') {
			continue
		}
		data, err := readContent(s.db, m.Blob, m.Size)
		if err != nil {
			return n, fmt.Errorf("%s: %w", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), s.opts.Codec.EncodeContent(data), 0644); err != nil {
			return n, err
		}
		rs = append(rs, m.Record())
		n++
	}
	return n, writeList(dir, rs)
}
