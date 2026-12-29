// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the wire format of gem.svc, shared by the server and
// its clients (gem.ctl here; the gem backend of bof for mbbsd).
//
// One command per connection: a header line of words separated by single
// spaces, then the payload the command announces; the reply is a line
// "OK ..." (and its payload) or "ERR <code> [detail]". Codes follow Lemmy's
// error names, with bbs_ for what Lemmy has not (see package storage).
//
// A directory is named by its root (a gem area: "board:<name>",
// "user:<id>" or "site"; a bare name is a board) and path: names separated
// by '/', "." for the top of the area. An entry is named by its directory,
// the index the client last saw it at (-1 for none) and its name.
//
// Text is UTF-8 as gem.svc keeps it, as with the other services; bytes
// that were not text in the BBS encodings are escapes (fhdr.Codec). Only
// renders (RENDER, INDEX, GET_CACHED) are in the encodings of the BBS. An
// entry goes over the wire as a record, little endian:
//
//	uint8_t  kind;              // 1 file, 2 dir, 3 link, 4 missing, 5 index
//	uint8_t  pad[3];
//	uint32_t nodes;             // dir: entries below it (saturated)
//	uint64_t bytes;             // file: its size; dir: bytes of files below
//	int64_t  mtime;             // made or last changed (Unix time)
//	meta                        // the fields of fileheader_t (Meta)
//
// and the fields of fileheader_t (a meta, also sent by ADD, SET_HEADER,
// COPY and MOVE) as
//
//	int64_t  modified;
//	uint32_t multi;
//	uint16_t filemode;
//	int16_t  upvote, downvote;
//	uint16_t comments;
//	uint16_t len[4];            // of name, owner, date, title
//	char     texts[];           // name, owner, date, title (UTF-8)
package protocol

import (
	"encoding/binary"
	"io"
	"math"
	"time"
	"unicode/utf8"

	"bof/service/gem/storage"
)

// MetaFixed is the size of a meta before its texts; MaxMeta bounds a
// meta as sent.
const (
	MetaFixed = 8 + 4 + 2 + 2 + 2 + 2 + 4*2
	MaxMeta   = 4096
)

// MaxPayload bounds what a request may send (MAX_FILE_SIZE of mbbsd is
// 32 MB).
const MaxPayload = 64 << 20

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

// AppendMeta appends the wire form of m to b.
func AppendMeta(b []byte, m *storage.Meta) []byte {
	le := binary.LittleEndian
	b = le.AppendUint64(b, uint64(m.Modified))
	b = le.AppendUint32(b, m.Multi)
	b = le.AppendUint16(b, m.Filemode)
	b = le.AppendUint16(b, uint16(m.Upvote))
	b = le.AppendUint16(b, uint16(m.Downvote))
	b = le.AppendUint16(b, m.Comments)
	texts := [4]string{m.Name, m.Owner, m.ListDate(), m.Title}
	for i, t := range texts {
		texts[i] = t[:min(len(t), 0xffff)]
		b = le.AppendUint16(b, uint16(len(texts[i])))
	}
	for _, t := range texts {
		b = append(b, t...)
	}
	return b
}

// ReadMeta reads a meta; its texts must be UTF-8 (else ErrEncoding).
func ReadMeta(r io.Reader) (storage.Meta, error) {
	var m storage.Meta
	b := make([]byte, MetaFixed)
	if _, err := io.ReadFull(r, b); err != nil {
		return m, err
	}
	le := binary.LittleEndian
	m.Modified = int64(le.Uint64(b))
	m.Multi = le.Uint32(b[8:])
	m.Filemode = le.Uint16(b[12:])
	m.Upvote, m.Downvote = int16(le.Uint16(b[14:])), int16(le.Uint16(b[16:]))
	m.Comments = le.Uint16(b[18:])
	for i, p := range []*string{&m.Name, &m.Owner, &m.Date, &m.Title} {
		t := make([]byte, le.Uint16(b[20+2*i:]))
		if _, err := io.ReadFull(r, t); err != nil {
			return m, err
		}
		if !utf8.Valid(t) {
			return m, storage.ErrEncoding
		}
		*p = string(t)
	}
	return m, nil
}

// Append appends the wire form of r to b.
func (r *Record) Append(b []byte) []byte {
	b = append(b, byte(r.Kind), 0, 0, 0)
	b = binary.LittleEndian.AppendUint32(b, r.Nodes)
	b = binary.LittleEndian.AppendUint64(b, r.Bytes)
	b = binary.LittleEndian.AppendUint64(b, uint64(r.Mtime))
	return AppendMeta(b, &r.Meta)
}

// ReadRecord reads a record.
func ReadRecord(rd io.Reader) (Record, error) {
	var r Record
	b := make([]byte, 24)
	if _, err := io.ReadFull(rd, b); err != nil {
		return r, err
	}
	r.Kind = storage.Kind(b[0])
	r.Nodes = binary.LittleEndian.Uint32(b[4:])
	r.Bytes = binary.LittleEndian.Uint64(b[8:])
	r.Mtime = int64(binary.LittleEndian.Uint64(b[16:]))
	var err error
	r.Meta, err = ReadMeta(rd)
	return r, err
}

// Path renders a directory path for the wire.
func Path(p []string) string {
	if len(p) == 0 {
		return "."
	}
	s := p[0]
	for _, n := range p[1:] {
		s += "/" + n
	}
	return s
}
