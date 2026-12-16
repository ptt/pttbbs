// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cockroachdb/pebble"

	"pttbbs/progress"
	"pttbbs/recenc"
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
	s.counts.renders.Add(1)
	unlock := s.lock(mailbox)
	defer unlock()
	recs, err := s.records(mailbox)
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
		hs[i] = m.Header(s.opts.Codec)
	}
	if err := s.cache.WriteDir(box, hs); err != nil {
		return 0, 0, errorf(ErrStorage, "write .DIR of %s: %v", box, err)
	}
	// .DIR from the database: mailbox.svc's from now on.
	lbox := recs[0].box()
	if err := s.setState(lbox, boxState{kind: stateLive}); err != nil {
		return 0, 0, err
	}
	s.live.Store(lbox, struct{}{})
	restored := 0
	for _, m := range ms {
		if s.opts.NoMailFiles {
			break
		}
		path := s.cache.Path(box, m.Filename())
		if _, err := os.Stat(path); err == nil || !os.IsNotExist(err) {
			continue
		}
		data, err := readContent(s.db, m.Blob, m.Size)
		if err != nil {
			return len(ms), restored, err
		}
		out := s.opts.Codec.EncodeContent(data)
		if err := WriteFileAtomic(path, out); err != nil {
			return len(ms), restored, errorf(ErrStorage, "write %s: %v", path, err)
		}
		s.counts.file(len(out))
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

// Import reads a mailbox from its cache (.DIR and the files, taken in
// UTF-8; the files stay as they are) and returns the mails imported and
// those whose file is missing (skipped). A mailbox with records is refused
// unless replace. Large mailboxes are committed in parts: a failed import
// is done again with replace. With noSync, call Sync after the imports.
// The site may still run on the files meanwhile: .DIR is not written, and
// the mailbox is live only from its first command (Ensure).
func (s *Store) Import(mailbox string, replace, noSync bool) (int, int, error) {
	if err := checkMailbox(mailbox); err != nil {
		return 0, 0, err
	}
	if err := s.noCache(); err != nil {
		return 0, 0, err
	}
	lbox, pub, err := s.key(mailbox)
	if err != nil {
		return 0, 0, err
	}
	unlock := s.lock(mailbox)
	defer unlock()
	return s.importLocked(mailbox, lbox, pub, replace, noSync)
}

func (s *Store) importLocked(mailbox, lbox string, pub uint32, replace, noSync bool) (int, int, error) {
	old, err := records(s.db, lbox)
	if err != nil {
		return 0, 0, err
	}
	if len(old) > 0 && !replace {
		return 0, 0, errorf(ErrMailboxExists, "%s", mailbox)
	}
	s.live.Delete(lbox)
	if err := s.setState(lbox, boxState{kind: stateImporting}); err != nil {
		return 0, 0, err
	}
	// Before reading .DIR: a change while importing makes it import again.
	mtime, size, _ := s.dirStamp(mailbox)
	hs, err := s.cache.ReadDir(mailbox)
	if err != nil {
		return 0, 0, errorf(ErrStorage, "read .DIR of %s: %v", mailbox, err)
	}
	if len(old) > 0 {
		c := s.newChange()
		c.noSync = noSync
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
	c.noSync = noSync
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
		content, escaped := s.opts.Codec.EscapeContent(data)
		m := &Mail{
			ID:      s.newID(c),
			Mailbox: mailbox,
			File:    name,

			MailboxPublished: pub,
			Date:             h.Date(),
			Creator:          ownerUserid(&h),
			Recipient:        mailbox,
			Published:        published,
			Blob:             HashContent(content),
			Size:             uint64(len(content)),
			FileSize:         uint64(len(data)),
		}
		if m.importHeader(&h, s.opts.Codec) || escaped {
			s.logf("import %s %s: bytes not text kept as escapes", mailbox, name)
		}
		if h.Modified() > published {
			m.Updated = h.Modified()
		}
		c.putRecord(m)
		c.ref(m.Blob, 1, content)
		kept = append(kept, h)
		if c.n >= importBatchMails || c.bytes >= importBatchBytes {
			if err := s.commit(c); err != nil {
				return len(kept), missing, err
			}
			c.close()
			c = s.newChange()
			c.noSync = noSync
		}
	}
	c.b.Set(stateKey(lbox), boxState{kind: stateImported, mtime: mtime, size: size,
		missing: uint64(missing)}.encode(), nil)
	if err := s.commit(c); err != nil {
		return len(kept), missing, err
	}
	return len(kept), missing, nil
}

// Drop removes a mailbox with its trash for good (the cache is left), of
// every account of that userid: it is called once the account is gone.
func (s *Store) Drop(mailbox string) (int, error) {
	if err := checkMailbox(mailbox); err != nil {
		return 0, err
	}
	unlock := s.lock(mailbox)
	defer unlock()
	var recs []*Mail
	p := append([]byte{pEntry}, lower(mailbox)+"#"...)
	if err := scanPrefix(s.db, p, func(k, v []byte) error {
		m, err := decodeMail(v)
		if err != nil {
			return errorf(ErrStorage, "record %x: %v", k, err)
		}
		recs = append(recs, m)
		return nil
	}); err != nil {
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
	if err := s.commit(c); err != nil {
		return 0, err
	}
	return len(recs), s.forgetStates(mailbox)
}

// Export writes the files of the mails (not of the trash) of every account
// of userid mailbox into dir that are not there, as the files of a home in
// the storage encoding: an account deleted, whose home (with only .DIR if
// mailbox.svc keeps no mail files) is kept as purged before Drop. As Drop,
// it goes by the userid, the account being gone. It returns the mails and
// the files written.
func (s *Store) Export(mailbox, dir string) (int, int, error) {
	if err := checkMailbox(mailbox); err != nil {
		return 0, 0, err
	}
	if !filepath.IsAbs(dir) {
		return 0, 0, errorf(ErrBadRequest, "not an absolute path: %s", dir)
	}
	unlock := s.lock(mailbox)
	defer unlock()
	var recs []*Mail
	p := append([]byte{pEntry}, lower(mailbox)+"#"...)
	if err := scanPrefix(s.db, p, func(k, v []byte) error {
		m, err := decodeMail(v)
		if err != nil {
			return errorf(ErrStorage, "record %x: %v", k, err)
		}
		recs = append(recs, m)
		return nil
	}); err != nil {
		return 0, 0, err
	}
	if len(recs) == 0 {
		return 0, 0, errorf(ErrNoMailbox, "%s", mailbox)
	}
	ms := inbox(recs)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, 0, errorf(ErrStorage, "%v", err)
	}
	written := 0
	for _, m := range ms {
		name := m.Filename()
		if name == "" || name[0] == '.' || strings.ContainsRune(name, '/') {
			continue
		}
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil || !os.IsNotExist(err) {
			continue
		}
		data, err := readContent(s.db, m.Blob, m.Size)
		if err != nil {
			return len(ms), written, err
		}
		if err := WriteFileAtomic(path, s.opts.Codec.EncodeContent(data)); err != nil {
			return len(ms), written, errorf(ErrStorage, "write %s: %v", path, err)
		}
		written++
	}
	return len(ms), written, nil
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
	// The account is renamed already: it is found by the new userid.
	lto, pub, err := s.key(to)
	if err != nil {
		return 0, err
	}
	unlock := s.lock(from, to)
	defer unlock()
	recs, err := records(s.db, boxKey(from, pub))
	if err != nil {
		return 0, err
	}
	if len(recs) == 0 {
		return 0, errorf(ErrNoMailbox, "%s", from)
	}
	if lower(from) != lower(to) {
		dst, err := records(s.db, lto)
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
	if err := s.commit(c); err != nil {
		return 0, err
	}
	if err := s.forgetStates(from); err != nil {
		return 0, err
	}
	return len(recs), s.setState(lto, boxState{kind: stateLive})
}

// Mailboxes lists the mailboxes with records, as registered (those of
// accounts gone too, until Verify fixes them).
func (s *Store) Mailboxes() ([]string, error) {
	bs, err := s.listBoxes()
	var out []string
	for _, b := range bs {
		if len(out) == 0 || lower(out[len(out)-1]) != lower(b.name) {
			out = append(out, b.name)
		}
	}
	return out, err
}

type boxRef struct{ name, lbox string }

// listBoxes lists the boxes with records, with their userids as registered.
func (s *Store) listBoxes() ([]boxRef, error) {
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pEntry}, UpperBound: []byte{pEntry + 1}})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []boxRef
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
		out = append(out, boxRef{m.Mailbox, string(k[1:i])})
		valid = it.SeekGE(prefixEnd(k[:i+1]))
	}
	return out, it.Error()
}

// gone tells if a box is not of the account of its userid now.
func (s *Store) gone(name, lbox string) bool {
	if s.opts.Published == nil {
		return false
	}
	pub, err := s.opts.Published(name)
	if errors.Is(err, ErrNoMailbox) {
		return true
	}
	return err == nil && boxKey(name, pub) != lbox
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
// sizes of the contents, and finds the mailboxes of accounts gone; with
// fix, it repairs keys and counts and drops those mailboxes (holding all
// commits meanwhile). Records whose content is gone are only told.
func (s *Store) Verify(fix bool) (*Report, error) {
	return s.VerifyProgress(fix, nil)
}

// idSet is a set of ids, in pages of 64K ids so that it follows the ids in
// use rather than the largest one.
type idSet map[uint64]*[1024]uint64

func (ids idSet) add(id uint64) {
	p := ids[id>>16]
	if p == nil {
		p = new([1024]uint64)
		ids[id>>16] = p
	}
	p[id>>6&1023] |= 1 << (id & 63)
}

func (ids idSet) has(id uint64) bool {
	p := ids[id>>16]
	return p != nil && p[id>>6&1023]&(1<<(id&63)) != 0
}

// verifyProgress logs a stage of Verify when it ends, and every minute
// with how far it is through the keys of the stage, by their disk usage.
type verifyProgress struct {
	logf        func(format string, args ...any)
	db          *pebble.DB
	stage       string
	disk        *progress.Disk
	n           int
	start, last time.Time
}

func (p *verifyProgress) begin(stage string, prefix byte) {
	p.stage, p.n, p.disk = stage, 0, nil
	if p.db != nil {
		p.disk = progress.NewDisk(p.db, []byte{prefix}, []byte{prefix + 1})
	}
	p.start = time.Now()
	p.last = p.start
}

func (p *verifyProgress) tick(k []byte) {
	if p.n++; p.logf == nil || p.n&4095 != 0 {
		return
	}
	now := time.Now()
	if now.Sub(p.last) < time.Minute {
		return
	}
	p.last = now
	took := now.Sub(p.start)
	p.logf("verify: %s: %d so far (%v%s)", p.stage, p.n, took.Round(time.Second), p.estimate(k, took))
}

// estimate is ", x%, about y left", or "".
func (p *verifyProgress) estimate(k []byte, took time.Duration) string {
	if s := p.disk.ETA(k, took); s != "" {
		return ", " + s
	}
	return ""
}

func (p *verifyProgress) end() {
	if p.logf != nil {
		p.logf("verify: %s: %d in %v", p.stage, p.n, time.Since(p.start).Round(time.Second))
	}
}

// VerifyProgress is Verify, logging its progress with logf (if not nil).
// It keeps one mailbox at a time; what it holds for the whole run is a
// set of the record ids and the references of each content.
func (s *Store) VerifyProgress(fix bool, logf func(format string, args ...any)) (*Report, error) {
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
	prog := &verifyProgress{logf: logf, db: s.db}
	type blobUse struct {
		refs uint64
		size uint64
	}
	uses := map[BlobID]blobUse{}
	ids := idSet{}
	gone := 0

	// The records, a mailbox at a time (keys are sorted by mailbox).
	var lbox string
	var ms []*Mail
	endBox := func() error {
		if len(ms) == 0 {
			return nil
		}
		defer func() {
			clear(ms)
			ms = ms[:0]
		}()
		if s.gone(ms[0].Mailbox, lbox) {
			// An account gone (whose drop failed).
			gone++
			rep.problem("%s: %d mails of an account gone", lbox, len(ms))
			if !fix {
				return nil
			}
			for _, m := range ms {
				b.Delete(entryKey(lbox, m.ID), nil)
				b.Delete(fileKey(lbox, m.Filename()), nil)
				b.Delete(idKey(m.ID), nil)
				b.Delete(timeKey(m.Published, m.ID), nil)
				if m.Creator != "" {
					b.Delete(creatorKey(m.Creator, m.Published, m.ID), nil)
				}
				if u, ok := uses[m.Blob]; ok {
					if u.refs--; u.refs == 0 {
						delete(uses, m.Blob)
					} else {
						uses[m.Blob] = u
					}
				}
			}
			return b.Delete(statsKey(lbox), nil)
		}
		want := count(ms)
		v, err := getCopy(r, statsKey(lbox))
		if got, derr := decodeStats(v); err != nil || derr != nil || got != want {
			rep.problem("%s: counts %+v, not %+v", lbox, got, want)
			if fix {
				return b.Set(statsKey(lbox), want.encode(), nil)
			}
		}
		return nil
	}
	prog.begin("records", pEntry)
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: []byte{pEntry}, UpperBound: []byte{pEntry + 1}})
	if err != nil {
		return nil, err
	}
	for it.First(); it.Valid(); it.Next() {
		prog.tick(it.Key())
		k := it.Key()
		m, err := decodeMail(it.Value())
		i := bytes.IndexByte(k, 0)
		if err != nil || i < 0 || len(k) != i+9 {
			rep.problem("bad record %x", k)
			continue
		}
		rep.Records++
		if string(k[1:i]) != lbox {
			if err := endBox(); err != nil {
				it.Close()
				return nil, err
			}
			lbox = string(k[1:i])
		}
		id := binary.BigEndian.Uint64(k[i+1:])
		if id != m.ID || m.box() != lbox {
			rep.problem("record %x is %s %d", k, m.Mailbox, m.ID)
			continue
		}
		ids.add(id)
		ms = append(ms, m)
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
		u, ok := uses[m.Blob]
		if !ok {
			u.size = m.Size
		}
		u.refs++
		uses[m.Blob] = u
		if u.size != m.Size {
			rep.problem("%s %s: size %d, content has %d", m.Mailbox, m.Filename(), m.Size, u.size)
		}
	}
	if err := it.Close(); err != nil {
		return nil, err
	}
	if err := endBox(); err != nil {
		return nil, err
	}
	prog.end()

	// File keys naming no record.
	prog.begin("file keys", pFile)
	if err := scan(r, pFile, func(k, v []byte) {
		prog.tick(k)
		i := bytes.IndexByte(k, 0)
		if i < 0 || len(v) != 8 {
			rep.problem("file key %q names no record", k)
			if fix {
				b.Delete(k, nil)
			}
			return
		}
		m, err := readMail(r, entryKey(string(k[1:i]), binary.BigEndian.Uint64(v)))
		if errors.Is(err, pebble.ErrNotFound) || (err == nil && !ids.has(m.ID)) {
			rep.problem("file key %q names no record", k)
		} else if err != nil || m.Filename() != string(k[i+1:]) {
			rep.problem("file key %q names another record", k)
		} else {
			return
		}
		if fix {
			b.Delete(k, nil)
		}
	}); err != nil {
		return nil, err
	}
	prog.end()
	// The id keys a record has were checked with the records.
	prog.begin("id keys", pID)
	if err := scan(r, pID, func(k, v []byte) {
		prog.tick(k)
		if len(k) != 9 {
			rep.problem("bad id key %x", k)
			return
		}
		if !ids.has(binary.BigEndian.Uint64(k[1:])) {
			rep.problem("id key %d names no record", binary.BigEndian.Uint64(k[1:]))
			if fix {
				b.Delete(k, nil)
			}
		}
	}); err != nil {
		return nil, err
	}
	prog.end()

	// Counts of mailboxes with no mail (the others were checked with them).
	prog.begin("counts", pStats)
	eit, err := r.NewIter(&pebble.IterOptions{LowerBound: []byte{pEntry}, UpperBound: []byte{pEntry + 1}})
	if err != nil {
		return nil, err
	}
	err = scan(r, pStats, func(k, v []byte) {
		prog.tick(k)
		p := entryPrefix(string(k[1:]))
		if !eit.SeekGE(p) || !bytes.HasPrefix(eit.Key(), p) {
			rep.problem("counts of %s, which has no mail", k[1:])
			if fix {
				b.Delete(k, nil)
			}
		}
	})
	if cerr := eit.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	prog.end()

	// Contents: references and sizes. What is left in uses is gone.
	prog.begin("contents", pBlob)
	var want []chunkWant
	if err := scan(r, pBlob, func(k, v []byte) {
		prog.tick(k)
		if len(k) != 33 {
			rep.problem("bad content key %x", k)
			return
		}
		var h BlobID
		copy(h[:], k[1:])
		rep.Blobs++
		d := recenc.New(v)
		meta := decodeBlobMeta(d)
		u, ok := uses[h]
		if !ok {
			if fix {
				b.Delete(k, nil)
				p := chunkPrefix(meta.id)
				b.DeleteRange(p, prefixEnd(p), nil)
			}
			if gone == 0 {
				rep.problem("content %s: %d references, none used", h, meta.refs)
			}
			return
		}
		delete(uses, h)
		if d.Err != nil || meta.refs != u.refs {
			rep.problem("content %s: %d references, %d used", h, meta.refs, u.refs)
			if fix {
				meta.refs = u.refs
				b.Set(k, meta.encode(), nil)
			}
		}
		want = append(want, chunkWant{meta.id, meta.size})
	}); err != nil {
		return nil, err
	}
	for h, u := range uses {
		rep.problem("content %s used %d times is gone", h, u.refs)
	}
	prog.end()

	// The chunks in key (content id) order: reading them by content hash
	// would make each content a random read.
	prog.begin("chunks", pChunk)
	slices.SortFunc(want, func(a, b chunkWant) int { return cmp.Compare(a.id, b.id) })
	bad, err := checkChunks(r, want, prog)
	if err != nil {
		return nil, err
	}
	want = nil
	prog.end()
	if len(bad) > 0 {
		if err := scan(r, pBlob, func(k, v []byte) {
			id := decodeBlobMeta(recenc.New(v)).id
			if msg, ok := bad[id]; ok && len(k) == 33 {
				rep.problem("content %x %s", k[1:], msg)
				delete(bad, id)
			}
		}); err != nil {
			return nil, err
		}
		for id, msg := range bad {
			rep.problem("content id %d %s", id, msg)
		}
	}
	if s.searchReady.Load() {
		prog.begin("time keys", pTime)
		if err := scan(r, pTime, func(k, _ []byte) {
			prog.tick(k)
			id := timeKeyID(k)
			if !ids.has(id) {
				rep.problem("orphan time key for id %d", id)
				if fix {
					b.Delete(k, nil)
				}
			}
		}); err != nil {
			return nil, err
		}
		prog.end()
		prog.begin("creator keys", pCreator)
		if err := scan(r, pCreator, func(k, _ []byte) {
			prog.tick(k)
			id := creatorKeyID(k)
			if !ids.has(id) {
				rep.problem("orphan creator key for id %d", id)
				if fix {
					b.Delete(k, nil)
				}
			}
		}); err != nil {
			return nil, err
		}
		prog.end()
	}
	rep.OK = len(rep.Problems) == 0
	if fix && !b.Empty() {
		if err := b.Commit(s.writeOpts()); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

type chunkWant struct{ id, size uint64 }

// checkChunks scans all the chunks and returns, by content id, what is
// wrong with the contents of want (sorted by id).
func checkChunks(r reader, want []chunkWant, prog *verifyProgress) (map[uint64]string, error) {
	bad := map[uint64]string{}
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: []byte{pChunk}, UpperBound: []byte{pChunk + 1}})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	i, got := 0, uint64(0)
	done := func() {
		if w := want[i]; got != w.size {
			bad[w.id] = fmt.Sprintf("has %d of %d bytes", got, w.size)
		}
		i, got = i+1, 0
	}
	for it.First(); it.Valid(); it.Next() {
		prog.tick(it.Key())
		k := it.Key()
		if len(k) != 13 {
			continue
		}
		id := binary.BigEndian.Uint64(k[1:9])
		for i < len(want) && want[i].id < id {
			done()
		}
		if i < len(want) && want[i].id == id {
			got += uint64(len(it.Value()))
		}
	}
	if err := it.Error(); err != nil {
		return nil, err
	}
	for i < len(want) {
		done()
	}
	return bad, nil
}

// scanPrefix calls fn with the keys starting with p and their values,
// until fn fails.
func scanPrefix(r reader, p []byte, fn func(k, v []byte) error) error {
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: p, UpperBound: prefixEnd(p)})
	if err != nil {
		return err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		if err := fn(it.Key(), it.Value()); err != nil {
			return err
		}
	}
	return it.Error()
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

// PruneFiles removes the mail files of mailbox from the cache, keeping
// .DIR, for readers that get them by GET_PRIVATE_MESSAGE_CACHED: only
// those whose content the database has. Returns how many were removed.
func (s *Store) PruneFiles(mailbox string) (int, error) {
	if err := checkMailbox(mailbox); err != nil {
		return 0, err
	}
	if _, err := s.Ensure(mailbox); err != nil {
		return 0, err
	}
	if err := s.noCache(); err != nil {
		return 0, err
	}
	lbox, _, err := s.key(mailbox)
	if err != nil {
		return 0, err
	}
	unlock := s.lock(mailbox)
	defer unlock()
	recs, err := records(s.db, lbox)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range recs {
		if _, ok, err := readBlobMeta(s.db, m.Blob); err != nil {
			return n, err
		} else if !ok {
			s.logf("prune %s %s: no content, file kept", m.Mailbox, m.Filename())
			continue
		}
		err := os.Remove(s.cache.Path(m.Mailbox, m.Filename()))
		if err == nil {
			n++
			s.counts.removed.Add(1)
		} else if !os.IsNotExist(err) {
			return n, err
		}
	}
	return n, nil
}
