package store

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"

	"github.com/cockroachdb/pebble"
)

// Render writes .DIR again from the database (the inbox, by id) and
// writes the files that are missing. It returns the mails and the files
// restored.
func (s *Store) Render(mailbox string) (int, int, error) {
	if err := checkMailbox(mailbox); err != nil {
		return 0, 0, err
	}
	if err := s.noCache(); err != nil {
		return 0, 0, err
	}
	unlock := s.lock(mailbox)
	defer unlock()
	recs, err := records(s.db, mailbox)
	if err != nil {
		return 0, 0, err
	}
	if len(recs) == 0 {
		return 0, 0, errorf(ErrNoMailbox, "%s", mailbox)
	}
	box := recs[0].Mailbox
	ms := inbox(recs)
	hs := make([]Header, len(ms))
	for i, m := range ms {
		hs[i] = m.Header
	}
	if err := s.cache.WriteDir(box, hs); err != nil {
		return 0, 0, errorf(ErrStorage, "write .DIR of %s: %v", box, err)
	}
	restored := 0
	for _, m := range ms {
		path := s.cache.Path(box, m.Filename())
		if _, err := os.Stat(path); err == nil || !os.IsNotExist(err) {
			continue
		}
		data, err := readContent(s.db, m.Blob, m.Size)
		if err != nil {
			return len(ms), restored, err
		}
		if err := WriteFileAtomic(path, data); err != nil {
			return len(ms), restored, errorf(ErrStorage, "write %s: %v", path, err)
		}
		restored++
	}
	return len(ms), restored, nil
}

// ownerUserid is the owner of an imported header if it is a plain userid
// (not "someone." from the Internet, nor an address).
func ownerUserid(h *Header) string {
	if o := h.Owner(); ValidMailbox(o) {
		return o
	}
	return ""
}

// Import limits of one commit.
const (
	importBatchMails = 1000
	importBatchBytes = 64 << 20
)

// Import reads a mailbox from its cache (.DIR and the files) and returns
// the mails imported and those whose file is missing (skipped, and left
// out of .DIR). A mailbox with records is refused unless replace. Large
// mailboxes are committed in parts: a failed import is done again with
// replace.
func (s *Store) Import(mailbox string, replace bool) (int, int, error) {
	if err := checkMailbox(mailbox); err != nil {
		return 0, 0, err
	}
	if err := s.noCache(); err != nil {
		return 0, 0, err
	}
	unlock := s.lock(mailbox)
	defer unlock()
	old, err := records(s.db, mailbox)
	if err != nil {
		return 0, 0, err
	}
	if len(old) > 0 && !replace {
		return 0, 0, errorf(ErrMailboxExists, "%s", mailbox)
	}
	hs, err := s.cache.ReadDir(mailbox)
	if err != nil {
		return 0, 0, errorf(ErrStorage, "read .DIR of %s: %v", mailbox, err)
	}
	if len(old) > 0 {
		c := s.newChange()
		for _, m := range old {
			c.deleteRecord(m)
			c.ref(m.Blob, -1, nil)
		}
		err := s.commit(c)
		c.close()
		if err != nil {
			return 0, 0, err
		}
	}

	c := s.newChange()
	defer func() { c.close() }()
	seen := map[string]bool{}
	var kept []Header
	missing := 0
	for i := range hs {
		h := hs[i]
		name := h.Filename()
		if !ValidFilename(name) || seen[name] {
			missing++
			continue
		}
		data, err := os.ReadFile(s.cache.Path(mailbox, name))
		if err != nil {
			missing++
			continue
		}
		seen[name] = true
		published := fileTime(name)
		if published == 0 {
			published = h.Modified()
		}
		m := &Mail{
			ID:        s.newID(c),
			Mailbox:   mailbox,
			Header:    h,
			Creator:   ownerUserid(&h),
			Recipient: mailbox,
			Published: published,
			Blob:      HashContent(data),
			Size:      uint64(len(data)),
		}
		c.putRecord(m)
		c.ref(m.Blob, 1, data)
		kept = append(kept, h)
		if c.n >= importBatchMails || c.bytes >= importBatchBytes {
			if err := s.commit(c); err != nil {
				return len(kept), missing, err
			}
			c.close()
			c = s.newChange()
		}
	}
	if err := s.commit(c); err != nil {
		return len(kept), missing, err
	}
	if missing > 0 {
		if err := s.cache.WriteDir(mailbox, kept); err != nil {
			s.logf("write .DIR of %s: %v", mailbox, err)
		}
	}
	return len(kept), missing, nil
}

// Drop removes a mailbox with its trash for good (the cache is left).
func (s *Store) Drop(mailbox string) (int, error) {
	if err := checkMailbox(mailbox); err != nil {
		return 0, err
	}
	unlock := s.lock(mailbox)
	defer unlock()
	recs, err := records(s.db, mailbox)
	if err != nil {
		return 0, err
	}
	if len(recs) == 0 {
		return 0, errorf(ErrNoMailbox, "%s", mailbox)
	}
	c := s.newChange()
	defer c.close()
	for _, m := range recs {
		c.deleteRecord(m)
		c.ref(m.Blob, -1, nil)
	}
	return len(recs), s.commit(c)
}

// Rename renames a mailbox (the cache is moved by whoever renames the
// home). Creator and recipient naming the old id are renamed too.
func (s *Store) Rename(from, to string) (int, error) {
	if err := checkMailbox(from); err != nil {
		return 0, err
	}
	if err := checkMailbox(to); err != nil {
		return 0, err
	}
	unlock := s.lock(from, to)
	defer unlock()
	recs, err := records(s.db, from)
	if err != nil {
		return 0, err
	}
	if len(recs) == 0 {
		return 0, errorf(ErrNoMailbox, "%s", from)
	}
	if lower(from) != lower(to) {
		dst, err := records(s.db, to)
		if err != nil {
			return 0, err
		}
		if len(dst) > 0 {
			return 0, errorf(ErrMailboxExists, "%s", to)
		}
	}
	c := s.newChange()
	defer c.close()
	for _, m := range recs {
		c.deleteRecord(m)
		old := m.Mailbox
		m.Mailbox = to
		for _, p := range []*string{&m.Creator, &m.Recipient, &m.DeletedBy} {
			if lower(*p) == lower(old) {
				*p = to
			}
		}
		c.putRecord(m)
	}
	return len(recs), s.commit(c)
}

// Mailboxes lists the mailboxes with records, as registered.
func (s *Store) Mailboxes() ([]string, error) {
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pEntry}, UpperBound: []byte{pEntry + 1}})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []string
	for valid := it.First(); valid; {
		k := it.Key()
		i := bytes.IndexByte(k, 0)
		if i < 0 {
			return out, errorf(ErrStorage, "key %x", k)
		}
		m, err := decodeMail(it.Value())
		if err != nil {
			return out, errorf(ErrStorage, "record %x: %v", k, err)
		}
		out = append(out, m.Mailbox)
		valid = it.SeekGE(prefixEnd(k[:i+1]))
	}
	return out, it.Error()
}

// Report is what Verify found.
type Report struct {
	OK       bool
	Records  int
	Blobs    int
	Problems []string
}

func (r *Report) problem(format string, args ...any) {
	r.Problems = append(r.Problems, fmt.Sprintf(format, args...))
}

// Verify checks the records, their keys and the reference counts and
// sizes of the contents; with fix, it repairs keys and counts (holding
// all commits meanwhile). Records whose content is gone are only told.
func (s *Store) Verify(fix bool) (*Report, error) {
	var r reader
	if fix {
		if s.opts.ReadOnly {
			return nil, errors.New("mailbox: read only")
		}
		s.wmu.Lock()
		defer s.wmu.Unlock()
		r = s.db
	} else {
		snap := s.db.NewSnapshot()
		defer snap.Close()
		r = snap
	}
	rep := &Report{}
	var b *pebble.Batch
	if fix {
		b = s.db.NewBatch()
		defer b.Close()
	}
	type blobUse struct {
		refs uint64
		size uint64
	}
	uses := map[BlobID]*blobUse{}
	ids := map[uint64]string{}

	it, err := r.NewIter(&pebble.IterOptions{LowerBound: []byte{pEntry}, UpperBound: []byte{pEntry + 1}})
	if err != nil {
		return nil, err
	}
	for it.First(); it.Valid(); it.Next() {
		k := append([]byte(nil), it.Key()...)
		m, err := decodeMail(it.Value())
		i := bytes.IndexByte(k, 0)
		if err != nil || i < 0 || len(k) != i+9 {
			rep.problem("bad record %x", k)
			continue
		}
		rep.Records++
		lbox := string(k[1:i])
		id := binary.BigEndian.Uint64(k[i+1:])
		if id != m.ID || lower(m.Mailbox) != lbox {
			rep.problem("record %x is %s %d", k, m.Mailbox, m.ID)
			continue
		}
		ids[id] = lbox
		if v, err := getCopy(r, fileKey(lbox, m.Filename())); err != nil || len(v) != 8 || binary.BigEndian.Uint64(v) != id {
			rep.problem("%s %s: file key does not name %d", m.Mailbox, m.Filename(), id)
			if fix {
				b.Set(fileKey(lbox, m.Filename()), be64(id), nil)
			}
		}
		if v, err := getCopy(r, idKey(id)); err != nil || string(v) != lbox {
			rep.problem("id %d: id key does not name %s", id, m.Mailbox)
			if fix {
				b.Set(idKey(id), []byte(lbox), nil)
			}
		}
		u := uses[m.Blob]
		if u == nil {
			u = &blobUse{size: m.Size}
			uses[m.Blob] = u
		}
		u.refs++
		if u.size != m.Size {
			rep.problem("%s %s: size %d, content has %d", m.Mailbox, m.Filename(), m.Size, u.size)
		}
	}
	if err := it.Close(); err != nil {
		return nil, err
	}

	// File keys naming no record.
	if err := scan(r, pFile, func(k, v []byte) {
		i := bytes.IndexByte(k, 0)
		if i < 0 || len(v) != 8 || ids[binary.BigEndian.Uint64(v)] != string(k[1:i]) {
			rep.problem("file key %q names no record", k)
			if fix {
				b.Delete(k, nil)
			}
			return
		}
		m, err := readMail(r, entryKey(string(k[1:i]), binary.BigEndian.Uint64(v)))
		if err != nil || m.Filename() != string(k[i+1:]) {
			rep.problem("file key %q names another record", k)
			if fix {
				b.Delete(k, nil)
			}
		}
	}); err != nil {
		return nil, err
	}
	if err := scan(r, pID, func(k, v []byte) {
		if len(k) != 9 {
			rep.problem("bad id key %x", k)
			return
		}
		if lbox, ok := ids[binary.BigEndian.Uint64(k[1:])]; !ok || lbox != string(v) {
			rep.problem("id key %d names no record", binary.BigEndian.Uint64(k[1:]))
			if fix {
				b.Delete(k, nil)
			}
		}
	}); err != nil {
		return nil, err
	}

	// Contents: references and sizes.
	seen := map[BlobID]bool{}
	var blobErr error
	if err := scan(r, pBlob, func(k, v []byte) {
		if len(k) != 33 {
			rep.problem("bad content key %x", k)
			return
		}
		var h BlobID
		copy(h[:], k[1:])
		seen[h] = true
		rep.Blobs++
		d := &decoder{b: v}
		meta := blobMeta{refs: d.uvarint(), size: d.uvarint()}
		u := uses[h]
		if u == nil {
			rep.problem("content %s: %d references, none used", h, meta.refs)
			if fix {
				b.Delete(k, nil)
				p := chunkPrefix(h)
				b.DeleteRange(p, prefixEnd(p), nil)
			}
			return
		}
		if d.err != nil || meta.refs != u.refs {
			rep.problem("content %s: %d references, %d used", h, meta.refs, u.refs)
			if fix {
				meta.refs = u.refs
				b.Set(k, meta.encode(), nil)
			}
		}
		if _, err := readContent(r, h, meta.size); err != nil {
			var e *Error
			if !errors.As(err, &e) {
				blobErr = err
			}
			rep.problem("content %s: %v", h, err)
		}
	}); err != nil {
		return nil, err
	}
	if blobErr != nil {
		return nil, blobErr
	}
	for h, u := range uses {
		if !seen[h] {
			rep.problem("content %s used %d times is gone", h, u.refs)
		}
	}
	rep.OK = len(rep.Problems) == 0
	if fix && !b.Empty() {
		if err := b.Commit(s.writeOpts()); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

// scan calls fn with the keys starting with p and their values.
func scan(r reader, p byte, fn func(k, v []byte)) error {
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: []byte{p}, UpperBound: []byte{p + 1}})
	if err != nil {
		return err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		fn(append([]byte(nil), it.Key()...), append([]byte(nil), it.Value()...))
	}
	return it.Error()
}
