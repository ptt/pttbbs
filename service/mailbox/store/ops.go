// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"bytes"
	"errors"
	"os"
	"sort"

	"pttbbs/fhdr"

	"github.com/cockroachdb/pebble"
)

// Ref names a mail: its mailbox and file name.
type Ref struct {
	Mailbox  string
	Filename string
}

// CreateRequest is a new mail; texts are UTF-8.
type CreateRequest struct {
	Mailbox   string
	Creator   string // userid or empty
	Recipient string // userid or empty
	Owner     string // as listed
	Title     string
	Filemode  uint16 // FILE_READ, FILE_MARKED, ... of the new mail
	Money     uint32 // fileheader_t.multi
	Content   []byte
	// CopyOf copies the content of that mail (Content is ignored).
	CopyOf *Ref
}

// EditRequest changes a mail; Content nil keeps the content. With Sent
// (the fileheader_t a client sent) Owner and Title are taken from it:
// kept when it gives them as the mail renders them (not cut by a change
// of another field), else decoded strictly (ErrEncoding).
type EditRequest struct {
	Sent     *Header
	Owner    string
	Title    string
	Filemode uint16
	Money    uint32
	Content  []byte
}

// Codec is the encodings of the BBS the store writes the cache in.
func (s *Store) Codec() Codec { return s.opts.Codec }

func checkMailbox(mailbox string) error {
	if !ValidMailbox(mailbox) {
		return errorf(ErrBadRequest, "mailbox %q", mailbox)
	}
	return nil
}

func checkMail(mailbox, filename string) error {
	if err := checkMailbox(mailbox); err != nil {
		return err
	}
	if !ValidFilename(filename) {
		return errorf(ErrNotFound, "%s %q", mailbox, filename)
	}
	return nil
}

// stamp makes a new file in the cache, with a name no record (in a trash
// too) has.
func (s *Store) stamp(mailbox, lbox string) (string, Header, error) {
	var taken []string
	defer func() {
		for _, p := range taken {
			os.Remove(p)
		}
	}()
	for i := 0; i < 32; i++ {
		var h Header
		path, err := s.cache.Stamp(mailbox, &h)
		if err != nil {
			return "", h, err
		}
		_, err = getCopy(s.db, fileKey(lbox, h.Filename()))
		if errors.Is(err, pebble.ErrNotFound) {
			return path, h, nil
		}
		if err != nil {
			os.Remove(path)
			return "", h, err
		}
		taken = append(taken, path)
	}
	return "", Header{}, errorf(ErrCreate, "no free file name in %s", mailbox)
}

func (s *Store) noCache() error {
	if s.cache == nil {
		return errorf(ErrStorage, "no cache")
	}
	return nil
}

// Create adds a mail: its file, the record, then .DIR and the alert.
func (s *Store) Create(req CreateRequest) (*Mail, error) {
	if err := checkMailbox(req.Mailbox); err != nil {
		return nil, err
	}
	if _, err := s.Ensure(req.Mailbox); err != nil {
		return nil, err
	}
	if err := s.noCache(); err != nil {
		return nil, err
	}
	if req.CopyOf != nil {
		if err := checkMail(req.CopyOf.Mailbox, req.CopyOf.Filename); err != nil {
			return nil, err
		}
		if _, err := s.Ensure(req.CopyOf.Mailbox); err != nil {
			return nil, err
		}
	}
	unlock := s.lock(req.Mailbox)
	defer unlock()
	if err := s.checkLocked(req.Mailbox); err != nil {
		return nil, err
	}
	lbox, pub, err := s.key(req.Mailbox)
	if err != nil {
		return nil, err
	}
	box, err := s.canonical(lbox, req.Mailbox)
	if err != nil {
		return nil, err
	}
	content := req.Content
	if content == nil {
		content = []byte{}
	}
	var src *Mail
	if req.CopyOf != nil {
		slbox, _, err := s.key(req.CopyOf.Mailbox)
		if err != nil {
			return nil, err
		}
		if src, err = find(s.db, slbox, req.CopyOf.Filename); err != nil {
			return nil, err
		}
		if content, err = readContent(s.db, src.Blob, src.Size); err != nil {
			return nil, err
		}
	}
	path, stamped, err := s.stamp(box, lbox)
	if err != nil {
		return nil, errorf(ErrCreate, "%s: %v", box, err)
	}
	var fileSize uint64
	if s.opts.NoMailFiles {
		// The name is taken in the database; no file.
		os.Remove(path)
		fileSize = uint64(len(s.opts.Codec.EncodeContent(content)))
	} else if src != nil && !src.Deleted &&
		linkFile(s.cache.Path(src.Mailbox, src.Filename()), path) == nil {
		s.counts.links.Add(1)
		fileSize = src.FileSize
	} else {
		out := s.opts.Codec.EncodeContent(content)
		if err := os.WriteFile(path, out, 0644); err != nil {
			os.Remove(path)
			return nil, errorf(ErrCreate, "%s: %v", box, err)
		}
		s.counts.file(len(out))
		fileSize = uint64(len(out))
	}

	c := s.newChange()
	defer c.close()
	m := &Mail{
		ID:      s.newID(c),
		Mailbox: box,
		File:    stamped.Filename(),

		MailboxPublished: pub,
		Owner:            req.Owner,
		Title:            req.Title,
		Date:             stamped.Date(),
		Money:            req.Money,
		Creator:          req.Creator,
		Recipient:        req.Recipient,
		Published:        s.now(),
		Blob:             HashContent(content),
		Size:             uint64(len(content)),
		FileSize:         fileSize,
	}
	m.SetFilemode(req.Filemode)
	if src != nil {
		m.CopyOf = src.ID
	}
	c.putRecord(m)
	c.ref(m.Blob, 1, content)
	if err := s.commit(c); err != nil {
		os.Remove(path)
		return nil, errorf(ErrCreate, "%s: %v", box, err)
	}
	h := m.Header(s.opts.Codec)
	if err := s.cache.Append(box, &h); err != nil {
		s.logf("append %s %s to .DIR: %v", box, m.Filename(), err)
	}
	if !m.Read {
		s.cache.Alert(box)
	}
	return m, nil
}

// records returns the mails of the mailbox of the account of mailbox.
func (s *Store) records(mailbox string) ([]*Mail, error) {
	lbox, _, err := s.key(mailbox)
	if err != nil {
		return nil, err
	}
	return records(s.db, lbox)
}

// findLive returns a mail not in the trash.
func (s *Store) findLive(mailbox, filename string) (*Mail, error) {
	lbox, _, err := s.key(mailbox)
	if err != nil {
		return nil, err
	}
	m, err := find(s.db, lbox, filename)
	if err != nil {
		return nil, err
	}
	if m.Deleted {
		return nil, errorf(ErrNotFound, "%s %s is in the trash", mailbox, filename)
	}
	return m, nil
}

// Edit replaces the owner, title and flags of a mail, and its content
// unless e.Content is nil.
func (s *Store) Edit(mailbox, filename string, e EditRequest) (*Mail, error) {
	if err := checkMail(mailbox, filename); err != nil {
		return nil, err
	}
	if _, err := s.Ensure(mailbox); err != nil {
		return nil, err
	}
	if err := s.noCache(); err != nil {
		return nil, err
	}
	unlock := s.lock(mailbox)
	defer unlock()
	if err := s.checkLocked(mailbox); err != nil {
		return nil, err
	}
	m, err := s.findLive(mailbox, filename)
	if err != nil {
		return nil, err
	}
	if e.Sent != nil {
		if e.Owner, e.Title, err = s.sentTexts(m, e.Sent); err != nil {
			return nil, err
		}
	}
	m.Owner, m.Title, m.Money = e.Owner, e.Title, e.Money
	m.SetFilemode(e.Filemode)
	c := s.newChange()
	defer c.close()
	var out []byte
	if e.Content != nil {
		nh := HashContent(e.Content)
		if nh != m.Blob {
			c.ref(m.Blob, -1, nil)
			c.ref(nh, 1, e.Content)
			m.Blob = nh
		}
		m.Size = uint64(len(e.Content))
		out = s.opts.Codec.EncodeContent(e.Content)
		m.FileSize = uint64(len(out))
	}
	m.Updated = s.now()
	c.putRecord(m)
	if err := s.commit(c); err != nil {
		return nil, errorf(ErrUpdate, "%s %s: %v", mailbox, filename, err)
	}
	if out != nil && !s.opts.NoMailFiles {
		if err := WriteFileAtomic(s.cache.Path(m.Mailbox, m.Filename()), out); err != nil {
			s.logf("write %s %s: %v", m.Mailbox, m.Filename(), err)
		} else {
			s.counts.file(len(out))
		}
	}
	h := m.Header(s.opts.Codec)
	if err := s.cache.Replace(m.Mailbox, &h); err != nil {
		s.logf("replace %s %s in .DIR: %v", m.Mailbox, m.Filename(), err)
	}
	return m, nil
}

// inbox is the mails of ms not in the trash.
func inbox(ms []*Mail) []*Mail {
	var out []*Mail
	for _, m := range ms {
		if !m.Deleted {
			out = append(out, m)
		}
	}
	return out
}

// changeModes sets the filemode of mails (one, or all with filename "*")
// with fn, and returns how many changed and the last one.
func (s *Store) changeModes(mailbox, filename string, fn func(uint16) uint16) (int, *Mail, error) {
	all := filename == "*"
	if all {
		if err := checkMailbox(mailbox); err != nil {
			return 0, nil, err
		}
	} else if err := checkMail(mailbox, filename); err != nil {
		return 0, nil, err
	}
	if _, err := s.Ensure(mailbox); err != nil {
		return 0, nil, err
	}
	if err := s.noCache(); err != nil {
		return 0, nil, err
	}
	unlock := s.lock(mailbox)
	defer unlock()
	if err := s.checkLocked(mailbox); err != nil {
		return 0, nil, err
	}
	var ms []*Mail
	if all {
		recs, err := s.records(mailbox)
		if err != nil {
			return 0, nil, err
		}
		ms = inbox(recs)
	} else {
		m, err := s.findLive(mailbox, filename)
		if err != nil {
			return 0, nil, err
		}
		ms = []*Mail{m}
	}
	c := s.newChange()
	defer c.close()
	var changed []*Mail
	for _, m := range ms {
		old := m.Filemode()
		if mode := fn(old); mode != old {
			m.SetFilemode(mode)
			c.putRecord(m)
			changed = append(changed, m)
		}
	}
	var last *Mail
	if len(ms) == 1 {
		last = ms[0]
	}
	if len(changed) == 0 {
		return 0, last, nil
	}
	if err := s.commit(c); err != nil {
		return 0, nil, errorf(ErrUpdate, "%s %s: %v", mailbox, filename, err)
	}
	if all {
		s.writeDir(changed[0].Mailbox, ms)
	} else {
		h := last.Header(s.opts.Codec)
		if err := s.cache.Replace(last.Mailbox, &h); err != nil {
			s.logf("replace %s %s in .DIR: %v", last.Mailbox, last.Filename(), err)
		}
	}
	return len(changed), last, nil
}

// MarkRead marks a mail (or all, filename "*") read or unread and returns
// how many changed.
func (s *Store) MarkRead(mailbox, filename string, read bool) (int, error) {
	n, _, err := s.changeModes(mailbox, filename, func(m uint16) uint16 {
		if read {
			return m | FileRead
		}
		return m &^ FileRead
	})
	return n, err
}

// SetModes clears then sets filemode bits of a mail.
func (s *Store) SetModes(mailbox, filename string, set, clr uint16) (*Mail, error) {
	if filename == "*" {
		return nil, errorf(ErrNotFound, "%s *", mailbox)
	}
	_, m, err := s.changeModes(mailbox, filename, func(m uint16) uint16 { return m&^clr | set })
	return m, err
}

// writeDir writes .DIR with the mails ms (logging a failure).
func (s *Store) writeDir(mailbox string, ms []*Mail) {
	hs := make([]Header, len(ms))
	for i, m := range ms {
		hs[i] = m.Header(s.opts.Codec)
	}
	if err := s.cache.WriteDir(mailbox, hs); err != nil {
		s.logf("write .DIR of %s: %v", mailbox, err)
	}
}

// Delete moves mails to the trash and returns how many; mails not found
// (or in the trash already) are skipped.
func (s *Store) Delete(mailbox, by string, filenames []string) (int, error) {
	if err := checkMailbox(mailbox); err != nil {
		return 0, err
	}
	if _, err := s.Ensure(mailbox); err != nil {
		return 0, err
	}
	if err := s.noCache(); err != nil {
		return 0, err
	}
	unlock := s.lock(mailbox)
	defer unlock()
	if err := s.checkLocked(mailbox); err != nil {
		return 0, err
	}
	c := s.newChange()
	defer c.close()
	var done []*Mail
	seen := map[string]bool{}
	for _, fn := range filenames {
		if !ValidFilename(fn) || seen[fn] {
			continue
		}
		seen[fn] = true
		m, err := s.findLive(mailbox, fn)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return 0, err
		}
		m.Deleted, m.DeletedAt, m.DeletedBy = true, s.now(), by
		c.putRecord(m)
		done = append(done, m)
	}
	if len(done) == 0 {
		return 0, nil
	}
	if err := s.commit(c); err != nil {
		return 0, errorf(ErrUpdate, "%s: %v", mailbox, err)
	}
	box := done[0].Mailbox
	names := make([]string, len(done))
	for i, m := range done {
		names[i] = m.Filename()
	}
	if err := s.cache.Remove(box, names); err != nil {
		s.logf("remove from .DIR of %s: %v", box, err)
	}
	for _, n := range names {
		if err := os.Remove(s.cache.Path(box, n)); err != nil && !os.IsNotExist(err) {
			s.logf("remove %s %s: %v", box, n, err)
		} else if err == nil {
			s.counts.removed.Add(1)
		}
	}
	return len(done), nil
}

// Restore puts a mail of the trash back where it was.
func (s *Store) Restore(mailbox, filename string) (*Mail, error) {
	if err := checkMail(mailbox, filename); err != nil {
		return nil, err
	}
	if _, err := s.Ensure(mailbox); err != nil {
		return nil, err
	}
	if err := s.noCache(); err != nil {
		return nil, err
	}
	unlock := s.lock(mailbox)
	defer unlock()
	if err := s.checkLocked(mailbox); err != nil {
		return nil, err
	}
	lbox, _, err := s.key(mailbox)
	if err != nil {
		return nil, err
	}
	m, err := find(s.db, lbox, filename)
	if err != nil {
		return nil, err
	}
	if !m.Deleted {
		return nil, errorf(ErrNotFound, "%s %s is not in the trash", mailbox, filename)
	}
	content, err := readContent(s.db, m.Blob, m.Size)
	if err != nil {
		return nil, err
	}
	m.Deleted, m.DeletedAt, m.DeletedBy = false, 0, ""
	c := s.newChange()
	defer c.close()
	c.putRecord(m)
	if err := s.commit(c); err != nil {
		return nil, errorf(ErrUpdate, "%s %s: %v", mailbox, filename, err)
	}
	if !s.opts.NoMailFiles {
		out := s.opts.Codec.EncodeContent(content)
		if err := WriteFileAtomic(s.cache.Path(m.Mailbox, m.Filename()), out); err != nil {
			s.logf("write %s %s: %v", m.Mailbox, m.Filename(), err)
		} else {
			s.counts.file(len(out))
		}
	}
	if recs, err := records(s.db, lbox); err != nil {
		s.logf("render %s: %v", mailbox, err)
	} else {
		s.writeDir(m.Mailbox, inbox(recs))
	}
	return m, nil
}

// Purge removes a mail of the trash for good.
func (s *Store) Purge(mailbox, filename string) (int, error) {
	if err := checkMail(mailbox, filename); err != nil {
		return 0, err
	}
	if _, err := s.Ensure(mailbox); err != nil {
		return 0, err
	}
	unlock := s.lock(mailbox)
	defer unlock()
	if err := s.checkLocked(mailbox); err != nil {
		return 0, err
	}
	lbox, _, err := s.key(mailbox)
	if err != nil {
		return 0, err
	}
	m, err := find(s.db, lbox, filename)
	if err != nil {
		return 0, err
	}
	if !m.Deleted {
		return 0, errorf(ErrNotFound, "%s %s is not in the trash", mailbox, filename)
	}
	c := s.newChange()
	defer c.close()
	c.deleteRecord(m)
	c.ref(m.Blob, -1, nil)
	if err := s.commit(c); err != nil {
		return 0, err
	}
	return 1, nil
}

// PurgeOlder removes for good the mails in a trash for more than days.
func (s *Store) PurgeOlder(days int) (int, error) {
	if days < 0 {
		return 0, errorf(ErrBadRequest, "days %d", days)
	}
	cutoff := s.now() - int64(days)*86400
	boxes, err := s.listBoxes()
	if err != nil {
		return 0, err
	}
	total := 0
	for _, b := range boxes {
		n, err := s.purgeBox(b.name, b.lbox, cutoff)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (s *Store) purgeBox(mailbox, lbox string, cutoff int64) (int, error) {
	// Most trashes are empty: skip reading their records. A mail trashed
	// meanwhile is newer than cutoff.
	if v, err := getCopy(s.db, statsKey(lbox)); err == nil {
		if st, err := decodeStats(v); err == nil && st.Trash == 0 {
			return 0, nil
		}
	}
	unlock := s.lock(mailbox)
	defer unlock()
	if s.checkLocked(mailbox) != nil {
		return 0, nil // left for the next purge
	}
	recs, err := records(s.db, lbox)
	if err != nil {
		return 0, err
	}
	c := s.newChange()
	defer c.close()
	n := 0
	for _, m := range recs {
		if m.Deleted && m.DeletedAt <= cutoff {
			c.deleteRecord(m)
			c.ref(m.Blob, -1, nil)
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	return n, s.commit(c)
}

// Get returns a mail (in the trash too) and its content (UTF-8).
func (s *Store) Get(mailbox, filename string) (*Mail, []byte, error) {
	if err := checkMail(mailbox, filename); err != nil {
		return nil, nil, err
	}
	if _, err := s.Ensure(mailbox); err != nil {
		return nil, nil, err
	}
	lbox, _, err := s.key(mailbox)
	if err != nil {
		return nil, nil, err
	}
	snap := s.db.NewSnapshot()
	defer snap.Close()
	m, err := find(snap, lbox, filename)
	if err != nil {
		return nil, nil, err
	}
	data, err := readContent(snap, m.Blob, m.Size)
	return m, data, err
}

// List returns the mails of the inbox (by id) or of the trash (last
// deleted first) of a mailbox, unread only if asked, from offset, up to
// limit (<= 0: all), and how many there are in all.
func (s *Store) List(mailbox string, trash, unreadOnly bool, offset, limit int) (int, []*Mail, error) {
	if err := checkMailbox(mailbox); err != nil {
		return 0, nil, err
	}
	if _, err := s.Ensure(mailbox); err != nil {
		return 0, nil, err
	}
	recs, err := s.records(mailbox)
	if err != nil {
		return 0, nil, err
	}
	var sel []*Mail
	for _, m := range recs {
		if m.Deleted == trash && (!unreadOnly || !m.Read) {
			sel = append(sel, m)
		}
	}
	if trash {
		sort.SliceStable(sel, func(i, j int) bool {
			if sel[i].DeletedAt != sel[j].DeletedAt {
				return sel[i].DeletedAt > sel[j].DeletedAt
			}
			return sel[i].ID > sel[j].ID
		})
	}
	total := len(sel)
	offset = max(offset, 0)
	if offset >= total {
		return total, nil, nil
	}
	sel = sel[offset:]
	if limit > 0 && limit < len(sel) {
		sel = sel[:limit]
	}
	return total, sel, nil
}

// Find returns a mail (in the trash too), without its content.
func (s *Store) Find(mailbox, filename string) (*Mail, error) {
	if err := checkMail(mailbox, filename); err != nil {
		return nil, err
	}
	if _, err := s.Ensure(mailbox); err != nil {
		return nil, err
	}
	lbox, _, err := s.key(mailbox)
	if err != nil {
		return nil, err
	}
	return find(s.db, lbox, filename)
}

// sentTexts are the owner and title of h for m (see EditRequest.Sent).
func (s *Store) sentTexts(m *Mail, h *Header) (owner, title string, err error) {
	c := s.opts.Codec
	pick := func(kept string, sent []byte, n int) (string, error) {
		if bytes.Equal(c.EncodeText(kept, n), sent) {
			return kept, nil
		}
		v, err := c.DecodeText(sent)
		if err != nil {
			return "", ErrEncoding
		}
		return v, nil
	}
	if owner, err = pick(m.Owner, []byte(h.Owner()), fhdr.OwnerLen-1); err != nil {
		return
	}
	title, err = pick(m.Title, h.Title(), fhdr.TitleLen-1)
	return
}
