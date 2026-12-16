// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

	"pttbbs/fhdr"
	"pttbbs/recenc"
)

// BlobID is the SHA-256 of a content.
type BlobID [32]byte

func (b BlobID) String() string { return fmt.Sprintf("%x", b[:]) }

// HashContent is the BlobID of data.
func HashContent(data []byte) BlobID { return sha256.Sum256(data) }

// Mail is a private_message in a mailbox (bbs_mailbox). Texts are UTF-8;
// the fileheader_t of .DIR and of the wire is made from the fields (Header).
type Mail struct {
	ID      uint64
	Mailbox string // as registered
	// MailboxPublished is the firstlogin of the account of Mailbox.
	MailboxPublished uint32
	File             string // M.* in the home: names the mail in its mailbox
	Owner            string // the sender as listed (a userid, or "someone." ...)
	Title            string
	Date             string // "MM/DD" as listed
	Read             bool   // Lemmy's read
	Marked           bool   // bbs_marked (FILE_MARKED)
	Replied          bool   // bbs_replied (FILE_REPLIED)
	Multi            bool   // bbs_multi (FILE_MULTI): sent to many
	Money            uint32 // fileheader_t.multi, kept as it is

	Creator   string
	Recipient string
	Published int64
	Updated   int64
	Deleted   bool
	DeletedAt int64
	DeletedBy string
	CopyOf    uint64 // bbs_copy_of: the record this one was copied from
	Blob      BlobID // of the UTF-8 content
	Size      uint64 // of the UTF-8 content
	FileSize  uint64 // of the file in the home (storage encoding)
}

func (m *Mail) box() string { return boxKey(m.Mailbox, m.MailboxPublished) }

// Filename names the mail in its mailbox.
func (m *Mail) Filename() string { return m.File }

// Filemode is fileheader_t.filemode of the mail.
func (m *Mail) Filemode() uint16 {
	var f uint16
	for _, b := range []struct {
		on  bool
		bit uint16
	}{{m.Read, FileRead}, {m.Marked, FileMarked}, {m.Replied, FileReplied}, {m.Multi, FileMulti}} {
		if b.on {
			f |= b.bit
		}
	}
	return f
}

// SetFilemode sets the flags of filemode (other bits are not of mails).
func (m *Mail) SetFilemode(f uint16) {
	m.Read, m.Marked = f&FileRead != 0, f&FileMarked != 0
	m.Replied, m.Multi = f&FileReplied != 0, f&FileMulti != 0
}

// modified is fileheader_t.modified: the last change.
func (m *Mail) modified() int64 { return max(m.Published, m.Updated) }

// Header is the fileheader_t of the mail, in the memory encoding of c.
func (m *Mail) Header(c Codec) Header {
	var h Header
	h.SetFilename(m.File)
	h.SetOwner(string(c.EncodeText(m.Owner, fhdr.OwnerLen-1)))
	h.SetTitle(c.EncodeText(m.Title, fhdr.TitleLen-1))
	h.SetDate(m.Date)
	h.SetModified(m.modified())
	h.SetMulti(m.Money)
	h.SetFilemode(m.Filemode())
	return h
}

// importHeader takes what the cache gives in a fileheader_t: owner, title,
// multi and filemode (not the file name, date or times). It tells whether
// the texts had bytes that are not text (kept as escapes).
func (m *Mail) importHeader(h *Header, c Codec) bool {
	var e1, e2 bool
	m.Owner, e1 = c.EscapeText([]byte(h.Owner()))
	m.Title, e2 = c.EscapeText(h.Title())
	m.Money = h.Multi()
	m.SetFilemode(h.Filemode())
	return e1 || e2
}

const recordVersion = 3

func (m *Mail) encode() []byte {
	b := make([]byte, 0, 128+len(m.Title))
	b = append(b, recordVersion)
	b = binary.AppendUvarint(b, m.ID)
	for _, s := range []string{m.Mailbox, m.File, m.Owner, m.Title, m.Date} {
		b = recenc.AppendString(b, s)
	}
	for _, v := range []bool{m.Read, m.Marked, m.Replied, m.Multi} {
		b = recenc.AppendBool(b, v)
	}
	b = binary.AppendUvarint(b, uint64(m.Money))
	b = recenc.AppendString(b, m.Creator)
	b = recenc.AppendString(b, m.Recipient)
	b = binary.AppendVarint(b, m.Published)
	b = binary.AppendVarint(b, m.Updated)
	b = recenc.AppendBool(b, m.Deleted)
	b = binary.AppendVarint(b, m.DeletedAt)
	b = recenc.AppendString(b, m.DeletedBy)
	b = binary.AppendUvarint(b, m.CopyOf)
	b = append(b, m.Blob[:]...)
	b = binary.AppendUvarint(b, m.Size)
	b = binary.AppendUvarint(b, m.FileSize)
	return binary.AppendUvarint(b, uint64(m.MailboxPublished))
}

var errShort = recenc.ErrShort

func decodeMail(v []byte) (*Mail, error) {
	if len(v) == 0 || v[0] != recordVersion {
		return nil, errors.New("unknown record version")
	}
	d := recenc.New(v[1:])
	m := &Mail{}
	m.ID = d.Uvarint()
	for _, p := range []*string{&m.Mailbox, &m.File, &m.Owner, &m.Title, &m.Date} {
		*p = d.String()
	}
	for _, p := range []*bool{&m.Read, &m.Marked, &m.Replied, &m.Multi} {
		*p = d.Bool()
	}
	m.Money = uint32(d.Uvarint())
	m.Creator = d.String()
	m.Recipient = d.String()
	m.Published = d.Varint()
	m.Updated = d.Varint()
	m.Deleted = d.Bool()
	m.DeletedAt = d.Varint()
	m.DeletedBy = d.String()
	m.CopyOf = d.Uvarint()
	copy(m.Blob[:], d.Bytes(32))
	m.Size = d.Uvarint()
	m.FileSize = d.Uvarint()
	m.MailboxPublished = uint32(d.Uvarint())
	return m, d.Err
}

// EntrySize is the size of struct mail_entry on the wire (README.md).
const EntrySize = HeaderSize + 5*8 + 3*16

// Entry is the mail as struct mail_entry, little endian: the header in the
// memory encoding of c, and the size of the file in the home.
func (m *Mail) Entry(c Codec) []byte {
	b := make([]byte, EntrySize)
	h := m.Header(c)
	copy(b, h[:])
	o := HeaderSize
	for _, v := range []uint64{m.ID, m.FileSize, uint64(m.Published), uint64(m.Updated), uint64(m.DeletedAt)} {
		binary.LittleEndian.PutUint64(b[o:], v)
		o += 8
	}
	for _, s := range []string{m.Creator, m.Recipient, m.DeletedBy} {
		copy(b[o:o+15], s)
		o += 16
	}
	return b
}

// DecodeEntry reads a struct mail_entry (header in the memory encoding of
// c); the fields not on the wire are zero, Deleted is DeletedAt != 0, and
// Size and FileSize are both the size on the wire.
func DecodeEntry(b []byte, c Codec) (*Mail, error) {
	if len(b) < EntrySize {
		return nil, errShort
	}
	var h Header
	copy(h[:], b)
	m := &Mail{File: h.Filename(), Date: h.Date()}
	m.importHeader(&h, c)
	o := HeaderSize
	u := func() uint64 { v := binary.LittleEndian.Uint64(b[o:]); o += 8; return v }
	m.ID, m.FileSize = u(), u()
	m.Size = m.FileSize
	m.Published, m.Updated, m.DeletedAt = int64(u()), int64(u()), int64(u())
	s := func() string { v := string(cstr(b[o : o+16])); o += 16; return v }
	m.Creator, m.Recipient, m.DeletedBy = s(), s(), s()
	m.Deleted = m.DeletedAt != 0
	return m, nil
}
