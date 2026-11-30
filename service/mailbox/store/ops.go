package store

import (
	"errors"
	"os"
	"sort"

	"github.com/cockroachdb/pebble"
)

// Ref names a mail: its mailbox and file name.
type Ref struct {
	Mailbox  string
	Filename string
}

// CreateRequest is a new mail.
type CreateRequest struct {
	Mailbox   string
	Creator   string // userid or empty
	Recipient string // userid or empty
	// Header gives owner, title, filemode and multi.
	Header  Header
	Content []byte
	// CopyOf copies the content of that mail (Content is ignored).
	CopyOf *Ref
}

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
func (s *Store) stamp(mailbox string) (string, Header, error) {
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
		_, err = getCopy(s.db, fileKey(lower(mailbox), h.Filename()))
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
	if err := s.noCache(); err != nil {
		return nil, err
	}
	if req.CopyOf != nil {
		if err := checkMail(req.CopyOf.Mailbox, req.CopyOf.Filename); err != nil {
			return nil, err
		}
	}
	unlock := s.lock(req.Mailbox)
	defer unlock()
	if err := s.checkLocked(req.Mailbox); err != nil {
		return nil, err
	}
	box, err := s.canonical(req.Mailbox)
	if err != nil {
		return nil, err
	}
	content := req.Content
	if content == nil {
		content = []byte{}
	}
	var src *Mail
	if req.CopyOf != nil {
		if src, err = find(s.db, req.CopyOf.Mailbox, req.CopyOf.Filename); err != nil {
			return nil, err
		}
		if content, err = readContent(s.db, src.Blob, src.Size); err != nil {
			return nil, err
		}
	}
	path, stamped, err := s.stamp(box)
	if err != nil {
		return nil, errorf(ErrCreate, "%s: %v", box, err)
	}
	linked := false
	if src != nil && !src.Deleted {
		linked = linkFile(s.cache.Path(src.Mailbox, src.Filename()), path) == nil
	}
	if !linked {
		if err := os.WriteFile(path, content, 0644); err != nil {
			os.Remove(path)
			return nil, errorf(ErrCreate, "%s: %v", box, err)
		}
	}

	h := newHeader(&req.Header)
	h.SetFilename(stamped.Filename())
	h.SetDate(stamped.Date())
	h.SetModified(stamped.Modified())
	c := s.newChange()
	defer c.close()
	m := &Mail{
		ID:        s.newID(c),
		Mailbox:   box,
		Header:    h,
		Creator:   req.Creator,
		Recipient: req.Recipient,
		Published: s.now(),
		Blob:      HashContent(content),
		Size:      uint64(len(content)),
	}
	if src != nil {
		m.CopyOf = src.ID
	}
	c.putRecord(m)
	c.ref(m.Blob, 1, content)
	if err := s.commit(c); err != nil {
		os.Remove(path)
		return nil, errorf(ErrCreate, "%s: %v", box, err)
	}
	if err := s.cache.Append(box, &m.Header); err != nil {
		s.logf("append %s %s to .DIR: %v", box, m.Filename(), err)
	}
	if !m.Read() {
		s.cache.Alert(box)
	}
	return m, nil
}

// findLive returns a mail not in the trash.
func (s *Store) findLive(mailbox, filename string) (*Mail, error) {
	m, err := find(s.db, mailbox, filename)
	if err != nil {
		return nil, err
	}
	if m.Deleted {
		return nil, errorf(ErrNotFound, "%s %s is in the trash", mailbox, filename)
	}
	return m, nil
}

// Edit replaces the header (but its file name) of a mail, and its content
// unless content is nil.
func (s *Store) Edit(mailbox, filename string, h Header, content []byte) (*Mail, error) {
	if err := checkMail(mailbox, filename); err != nil {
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
	h.SetFilename(m.Filename())
	m.Header = h
	c := s.newChange()
	defer c.close()
	if content != nil {
		nh := HashContent(content)
		if nh != m.Blob {
			c.ref(m.Blob, -1, nil)
			c.ref(nh, 1, content)
			m.Blob = nh
		}
		m.Size = uint64(len(content))
	}
	m.Updated = s.now()
	c.putRecord(m)
	if err := s.commit(c); err != nil {
		return nil, errorf(ErrUpdate, "%s %s: %v", mailbox, filename, err)
	}
	if content != nil {
		if err := WriteFileAtomic(s.cache.Path(m.Mailbox, m.Filename()), content); err != nil {
			s.logf("write %s %s: %v", m.Mailbox, m.Filename(), err)
		}
	}
	if err := s.cache.Replace(m.Mailbox, &m.Header); err != nil {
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
		recs, err := records(s.db, mailbox)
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
		old := m.Header.Filemode()
		if mode := fn(old); mode != old {
			m.Header.SetFilemode(mode)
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
	} else if err := s.cache.Replace(last.Mailbox, &last.Header); err != nil {
		s.logf("replace %s %s in .DIR: %v", last.Mailbox, last.Filename(), err)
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
		hs[i] = m.Header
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
		}
	}
	return len(done), nil
}

// Restore puts a mail of the trash back where it was.
func (s *Store) Restore(mailbox, filename string) (*Mail, error) {
	if err := checkMail(mailbox, filename); err != nil {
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
	m, err := find(s.db, mailbox, filename)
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
	if err := WriteFileAtomic(s.cache.Path(m.Mailbox, m.Filename()), content); err != nil {
		s.logf("write %s %s: %v", m.Mailbox, m.Filename(), err)
	}
	if recs, err := records(s.db, mailbox); err != nil {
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
	unlock := s.lock(mailbox)
	defer unlock()
	if err := s.checkLocked(mailbox); err != nil {
		return 0, err
	}
	m, err := find(s.db, mailbox, filename)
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
	boxes, err := s.Mailboxes()
	if err != nil {
		return 0, err
	}
	total := 0
	for _, box := range boxes {
		n, err := s.purgeBox(box, cutoff)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (s *Store) purgeBox(mailbox string, cutoff int64) (int, error) {
	unlock := s.lock(mailbox)
	defer unlock()
	if s.checkLocked(mailbox) != nil {
		return 0, nil // left for the next purge
	}
	recs, err := records(s.db, mailbox)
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

// Get returns a mail (in the trash too) and its content.
func (s *Store) Get(mailbox, filename string) (*Mail, []byte, error) {
	if err := checkMail(mailbox, filename); err != nil {
		return nil, nil, err
	}
	snap := s.db.NewSnapshot()
	defer snap.Close()
	m, err := find(snap, mailbox, filename)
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
	recs, err := records(s.db, mailbox)
	if err != nil {
		return 0, nil, err
	}
	var sel []*Mail
	for _, m := range recs {
		if m.Deleted == trash && (!unreadOnly || !m.Read()) {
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

// Stats are the counts of a mailbox.
type Stats struct {
	Mails, Unread int
	Bytes         uint64
	Trash         int
}

// Stat counts a mailbox (zeros if it has nothing).
func (s *Store) Stat(mailbox string) (Stats, error) {
	var st Stats
	if err := checkMailbox(mailbox); err != nil {
		return st, err
	}
	recs, err := records(s.db, mailbox)
	if err != nil {
		return st, err
	}
	for _, m := range recs {
		if m.Deleted {
			st.Trash++
			continue
		}
		st.Mails++
		st.Bytes += m.Size
		if !m.Read() {
			st.Unread++
		}
	}
	return st, nil
}
