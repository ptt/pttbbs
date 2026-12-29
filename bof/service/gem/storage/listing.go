// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package storage keeps the gem areas (精華區, man/) of all boards in one
// Pebble database, as copy-on-write trees.
//
// # Model
//
// A directory of a gem area is a listing: the entries of its .DIR, in order.
// Each entry keeps the fields of its fileheader_t (Meta: name, owner,
// title, date, filemode...), texts in UTF-8, from which the fileheader_t of
// the wire and of .DIR is rendered in the encodings of the BBS (Codec), and
// what the entry is:
//
//   - a file: the content (UTF-8 text, or the bytes of what is not text),
//     kept once per distinct content (a blob, keyed by its SHA-256) however
//     many entries have it;
//   - a directory: the listing of the directory;
//   - a symbolic link: its target, as readlink(2) gave it;
//   - the table of contents of the gem area (util/mandex wrote it to .index
//     and linked to it): nothing is kept, gem.svc makes it when read;
//   - missing: a .DIR record whose file was gone when it was imported.
//
// Listings and blobs are reference counted. Copying an entry, a whole
// directory tree included, only adds a reference (O(1)): the copy and the
// original share the listing until one of them is changed. A change copies
// the listings from the first shared one down to the changed one (path
// copying) and leaves the other side as it was. A listing or blob whose
// last reference goes away is freed, the listings in the background.
//
// Each listing also keeps the totals of its subtree (files, directories,
// bytes, depth), as the copy sees them: a shared tree counts in every place
// that has it. The totals of a board are those of its root listing, which
// the quotas check.
//
// # Identity
//
// Lemmy, Reddit and Discourse have no gem area, so this is PTT specific.
// A gem area is a root: "board:<name>", "user:<id>" (a person's mail folder)
// or "site" (man/ itself). An entry is known by its root and the path of
// names from it; names are unique only within a directory. Listing IDs are
// internal and never exposed.
package storage

import (
	"encoding/binary"
	"errors"
	"fmt"

	"bof/lib/recenc"
	"bof/siteapi"
)

// Kind is what an entry of a listing is.
type Kind uint8

const (
	KindFile    Kind = 1
	KindDir     Kind = 2
	KindLink    Kind = 3
	KindMissing Kind = 4
	KindIndex   Kind = 5
)

func (k Kind) String() string {
	switch k {
	case KindFile:
		return "file"
	case KindDir:
		return "dir"
	case KindLink:
		return "link"
	case KindMissing:
		return "missing"
	case KindIndex:
		return "index"
	}
	return fmt.Sprintf("kind(%d)", uint8(k))
}

// ValidName tells whether name may name an entry: what a .DIR record may
// hold and a path component may be.
func ValidName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > MaxNameLen {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c <= ' ' || c == '/' || c >= 0x7f {
			return false
		}
	}
	return true
}

// BlobID is the SHA-256 of a content.
type BlobID [32]byte

func (b BlobID) String() string { return fmt.Sprintf("%x", b[:]) }

// ListingID identifies a listing within the database (never exposed).
type ListingID uint64

// Totals counts a subtree as copies see it (shared trees count in each
// place).
type Totals struct {
	Files   uint64 `json:"files"`
	Dirs    uint64 `json:"dirs"`
	Links   uint64 `json:"links"`
	Missing uint64 `json:"missing"`
	Bytes   uint64 `json:"bytes"` // of the files
	Depth   uint64 `json:"depth"` // levels of directories below (0: no subdirectory)
}

// Nodes is the number of entries in the subtree.
func (t Totals) Nodes() uint64 { return t.Files + t.Dirs + t.Links + t.Missing }

func (t *Totals) add(o Totals) {
	t.Files += o.Files
	t.Dirs += o.Dirs
	t.Links += o.Links
	t.Missing += o.Missing
	t.Bytes += o.Bytes
}

// Entry is one record of a listing.
type Entry struct {
	Meta   Meta
	Kind   Kind
	Size   uint64    // KindFile: length of the content
	Blob   BlobID    // KindFile
	Child  ListingID // KindDir
	Sub    Totals    // KindDir: the totals of Child
	Target string    // KindLink; KindMissing: what the link pointed to, if any
	Mtime  int64     // when it was made or last changed (Unix time)
}

// Name is the name of the entry (fileheader_t.filename).
func (e *Entry) Name() string { return e.Meta.Name }

// Totals is what the entry adds to the totals of its listing.
func (e *Entry) Totals() Totals {
	switch e.Kind {
	case KindFile:
		return Totals{Files: 1, Bytes: e.Size}
	case KindDir:
		t := e.Sub
		t.Dirs++
		t.Depth++
		return t
	case KindLink:
		return Totals{Links: 1}
	case KindIndex:
		// Made from the others when read: not content of its own.
		return Totals{}
	}
	return Totals{Missing: 1}
}

// Listing is a directory: its entries in order, and their totals.
type Listing struct {
	Totals  Totals
	Entries []Entry
}

// Recount computes Totals from the entries.
func (l *Listing) Recount() {
	var t Totals
	for i := range l.Entries {
		et := l.Entries[i].Totals()
		t.add(et)
		if et.Depth > t.Depth {
			t.Depth = et.Depth
		}
	}
	l.Totals = t
}

// Find returns the index of the entry named name, preferring hint when it
// names it (the index a client last saw); -1 when there is none.
func (l *Listing) Find(hint int, name string) int {
	if hint >= 0 && hint < len(l.Entries) && l.Entries[hint].Name() == name {
		return hint
	}
	for i := range l.Entries {
		if l.Entries[i].Name() == name {
			return i
		}
	}
	return -1
}

func (l *Listing) clone() *Listing {
	n := &Listing{Totals: l.Totals, Entries: make([]Entry, len(l.Entries))}
	copy(n.Entries, l.Entries)
	return n
}

// listingVersion 4 keeps the fields of fileheader_t (Meta), texts in
// UTF-8; 3 (and 2) kept its 128 bytes in the encoding of the BBS, which
// only Upgrade reads (decodeListingV3).
const listingVersion = 4

var errCorrupt = errors.New("corrupt listing")

func appendTotals(b []byte, t Totals) []byte {
	b = binary.AppendUvarint(b, t.Files)
	b = binary.AppendUvarint(b, t.Dirs)
	b = binary.AppendUvarint(b, t.Links)
	b = binary.AppendUvarint(b, t.Missing)
	b = binary.AppendUvarint(b, t.Bytes)
	b = binary.AppendUvarint(b, t.Depth)
	return b
}

// decoder reads a value; errors are errCorrupt (see fail).
type decoder = recenc.Decoder

// corrupt is errCorrupt if d failed.
func corrupt(d *decoder) error {
	if d.Err != nil {
		return errCorrupt
	}
	return nil
}

func readTotals(d *decoder) Totals {
	return Totals{
		Files: d.Uvarint(), Dirs: d.Uvarint(), Links: d.Uvarint(),
		Missing: d.Uvarint(), Bytes: d.Uvarint(), Depth: d.Uvarint(),
	}
}

func appendMeta(b []byte, m *Meta) []byte {
	for _, s := range []string{m.Name, m.Owner, m.Title, m.Date} {
		b = recenc.AppendString(b, s)
	}
	b = binary.AppendUvarint(b, uint64(m.Filemode))
	b = binary.AppendVarint(b, m.Modified)
	b = binary.AppendUvarint(b, uint64(m.Multi))
	b = binary.AppendVarint(b, int64(m.Upvote))
	b = binary.AppendVarint(b, int64(m.Downvote))
	b = binary.AppendUvarint(b, uint64(m.Comments))
	return binary.AppendVarint(b, m.Published)
}

func readMeta(d *decoder) Meta {
	m := Meta{Name: d.String(), Owner: d.String(), Title: d.String(), Date: d.String()}
	m.Filemode = uint16(d.Uvarint())
	m.Modified = d.Varint()
	m.Multi = uint32(d.Uvarint())
	m.Upvote = int16(d.Varint())
	m.Downvote = int16(d.Varint())
	m.Comments = uint16(d.Uvarint())
	m.Published = d.Varint()
	return m
}

// encodeListing serializes l: version, totals, count, then per entry its
// kind, fields and what the kind needs.
func encodeListing(l *Listing) []byte {
	b := make([]byte, 0, 16+len(l.Entries)*96)
	b = append(b, listingVersion)
	b = appendTotals(b, l.Totals)
	b = binary.AppendUvarint(b, uint64(len(l.Entries)))
	for i := range l.Entries {
		e := &l.Entries[i]
		b = append(b, byte(e.Kind))
		b = appendMeta(b, &e.Meta)
		b = binary.AppendVarint(b, e.Mtime)
		b = appendKind(b, e)
	}
	return b
}

func appendKind(b []byte, e *Entry) []byte {
	switch e.Kind {
	case KindFile:
		b = binary.AppendUvarint(b, e.Size)
		b = append(b, e.Blob[:]...)
	case KindDir:
		b = binary.AppendUvarint(b, uint64(e.Child))
		b = appendTotals(b, e.Sub)
	case KindLink, KindMissing:
		b = recenc.AppendString(b, e.Target)
	}
	return b
}

func readKind(d *decoder, e *Entry, v byte) error {
	switch e.Kind {
	case KindFile:
		e.Size = d.Uvarint()
		copy(e.Blob[:], d.Bytes(32))
	case KindDir:
		e.Child = ListingID(d.Uvarint())
		e.Sub = readTotals(d)
	case KindLink:
		e.Target = d.String()
	case KindMissing:
		if v >= 3 {
			e.Target = d.String()
		}
	case KindIndex:
	default:
		return errCorrupt
	}
	return nil
}

// errOldListing is a listing of before layout 4 (see Upgrade).
var errOldListing = errors.New("listing of an older layout: run gem.ctl upgrade")

func decodeListing(b []byte) (*Listing, error) {
	if len(b) == 0 {
		return nil, errCorrupt
	}
	if b[0] == 2 || b[0] == 3 {
		return nil, errOldListing
	}
	if b[0] != listingVersion {
		return nil, errCorrupt
	}
	d := recenc.Shared(b[1:])
	l := &Listing{Totals: readTotals(d)}
	n := d.Uvarint()
	if d.Err != nil || n > uint64(len(d.Rest())) {
		return nil, errCorrupt
	}
	l.Entries = make([]Entry, n)
	for i := range l.Entries {
		e := &l.Entries[i]
		k := d.Bytes(1)
		if err := corrupt(d); err != nil {
			return nil, err
		}
		e.Kind = Kind(k[0])
		e.Meta = readMeta(d)
		e.Mtime = d.Varint()
		if err := readKind(d, e, listingVersion); err != nil {
			return nil, err
		}
	}
	if err := corrupt(d); err != nil {
		return nil, err
	}
	return l, nil
}

// OldRecords reads the records of the BBS that listings had before layout 4.
type OldRecords interface {
	Size() int
	Meta(rec []byte, c siteapi.Codec) Meta
}

// decodeListingV3 reads a listing of layout 3 (or 2), whose records are in
// the encoding of the database (c), into the fields kept now.
func decodeListingV3(b []byte, recs OldRecords, c siteapi.Codec) (*Listing, error) {
	if len(b) == 0 || (b[0] != 3 && b[0] != 2) {
		return nil, errCorrupt
	}
	v := b[0]
	d := recenc.Shared(b[1:])
	l := &Listing{Totals: readTotals(d)}
	n := d.Uvarint()
	if d.Err != nil || n > uint64(len(d.Rest())/(recs.Size()+1)) {
		return nil, errCorrupt
	}
	l.Entries = make([]Entry, n)
	for i := range l.Entries {
		e := &l.Entries[i]
		k := d.Bytes(1)
		h := d.Bytes(recs.Size())
		if err := corrupt(d); err != nil {
			return nil, err
		}
		e.Kind = Kind(k[0])
		e.Meta = recs.Meta(h, c)
		e.Mtime = d.Varint()
		if err := readKind(d, e, v); err != nil {
			return nil, err
		}
	}
	if err := corrupt(d); err != nil {
		return nil, err
	}
	return l, nil
}

// decodeTotals reads only the totals of an encoded listing (of any
// layout: they come first).
func decodeTotals(b []byte) (Totals, error) {
	if len(b) == 0 || b[0] < 2 || b[0] > listingVersion {
		return Totals{}, errCorrupt
	}
	d := recenc.New(b[1:])
	t := readTotals(d)
	return t, corrupt(d)
}
