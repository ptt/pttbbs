// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the entries of gem.svc as fields of messages (package
// svcmsg), shared by the server and its clients (gem.ctl, gw-http;
// bof/client/gem.c is the C one). The commands are in ../README.md.
//
// Text is UTF-8 as gem.svc keeps it, as with the other services; bytes
// that were not text in the BBS encodings are escapes (bof/lib/svctext).
package protocol

import (
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/gem/storage"
)

const (
	// MaxMeta bounds the texts of an entry as sent.
	MaxMeta = 4096
	// MaxPayload bounds a content as sent (MAX_FILE_SIZE of mbbsd is 32 MB).
	MaxPayload = 64 << 20
)

// Record is one entry as sent.
type Record struct {
	Meta  storage.Meta
	Kind  storage.Kind
	Nodes uint32
	Bytes uint64
	Mtime int64
}

// FromEntry makes the record of e.
func FromEntry(e *storage.Entry) Record {
	r := Record{Meta: e.Meta, Kind: e.Kind, Mtime: e.Mtime}
	switch e.Kind {
	case storage.KindFile:
		r.Bytes = e.Size
	case storage.KindDir:
		r.Nodes = uint32(min(e.Sub.Nodes(), math.MaxUint32))
		r.Bytes = e.Sub.Bytes
	case storage.KindIndex:
		// Made when read: as of now (mbbsd shows it as the date).
		r.Mtime = time.Now().Unix()
	}
	return r
}

// MetaFields is the fields of fileheader_t but its name.
type MetaFields struct {
	Title     string `json:"name"`
	Owner     string `json:"creator_name"`
	Date      string `json:"bbs_date"`
	UpdatedAt int64  `json:"updated_at"`
	Money     uint32 `json:"bbs_money"`
	Modes     uint16 `json:"bbs_modes"`
	Upvotes   int16  `json:"upvotes"`
	Downvotes int16  `json:"downvotes"`
	Comments  uint16 `json:"comments"`
}

// newMeta is a meta as a request sends it. The name comes first, so it is
// always there: "" keeps the old one, or has one made up.
type newMeta struct {
	Name string `json:"new_gem_file"`
	MetaFields
}

type recordFields struct {
	Kind      string `json:"kind"`
	Name      string `json:"bbs_gem_file"`
	Nodes     uint32 `json:"bbs_nodes"`
	Bytes     uint64 `json:"bbs_bytes"`
	ChangedAt int64  `json:"bbs_changed_at"`
	MetaFields
}

func fieldsOf(m *storage.Meta) MetaFields {
	return MetaFields{m.Title, m.Owner, m.ListDate(), m.Modified, m.Multi, m.Filemode, m.Upvote, m.Downvote, m.Comments}
}

func metaOf(name string, f *MetaFields) storage.Meta {
	return storage.Meta{Name: name, Title: f.Title, Owner: f.Owner, Date: f.Date, Modified: f.UpdatedAt,
		Multi: f.Money, Filemode: f.Modes, Upvote: f.Upvotes, Downvote: f.Downvotes, Comments: f.Comments}
}

// AddMeta adds the fields of a new or changed entry to a request.
func AddMeta(out *svcmsg.Msg, m *storage.Meta) { wire.Add(out, newMeta{m.Name, fieldsOf(m)}) }

// HasMeta tells whether a request has what AddMeta adds.
func HasMeta(m svcmsg.Msg) bool {
	_, ok := m.Get("new_gem_file")
	return ok
}

// MetaOf is the meta that AddMeta added; its texts must be UTF-8 (else
// ErrEncoding).
func MetaOf(in svcmsg.Msg) (storage.Meta, error) {
	var f newMeta
	if err := wire.Get(in, &f); err != nil {
		return storage.Meta{}, err
	}
	n := 0
	for _, t := range []string{f.Name, f.Title, f.Owner, f.Date} {
		if !utf8.ValidString(t) {
			return storage.Meta{}, storage.ErrEncoding
		}
		n += len(t)
	}
	if n > MaxMeta {
		return storage.Meta{}, wire.ErrField
	}
	return metaOf(f.Name, &f.MetaFields), nil
}

// AddTo adds the record to a reply; in a list, each begins with its "kind".
func (r *Record) AddTo(out *svcmsg.Msg) {
	wire.Add(out, recordFields{r.Kind.String(), r.Meta.Name, r.Nodes, r.Bytes, r.Mtime, fieldsOf(&r.Meta)})
}

var kinds = map[string]storage.Kind{}

func init() {
	for k := storage.KindFile; k <= storage.KindIndex; k++ {
		kinds[k.String()] = k
	}
}

// RecordOf is the record that AddTo added.
func RecordOf(in svcmsg.Msg) (Record, error) {
	var f recordFields
	if err := wire.Get(in, &f); err != nil {
		return Record{}, err
	}
	return Record{Meta: metaOf(f.Name, &f.MetaFields), Kind: kinds[f.Kind], Nodes: f.Nodes, Bytes: f.Bytes,
		Mtime: f.ChangedAt}, nil
}

// Records are the records of a list.
func Records(in svcmsg.Msg) (out []Record, _ error) {
	for _, item := range wire.Items(in, "kind") {
		r, err := RecordOf(item)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// Deleted is an entry of a trash.
type Deleted struct {
	Name      string `json:"bbs_gem_file"` // in the trash
	Kind      string `json:"kind"`
	DeletedAt int64  `json:"deleted_at"`
	By        string `json:"bbs_deleted_by"`
	Index     int    `json:"bbs_index"` // where it was, with the two below
	OldName   string `json:"old_gem_file"`
	Path      string `json:"bbs_path"`
	Title     string `json:"name"`
}

// Lock is a locked area.
type Lock struct {
	Area   string `json:"bbs_gem_area"`
	By     string `json:"locked_by"`
	At     int64  `json:"locked_at"`
	Reason string `json:"reason"`
}

// Path is the path of a directory as people write it: "." is the top.
func Path(p []string) string {
	if len(p) == 0 {
		return "."
	}
	return strings.Join(p, "/")
}
