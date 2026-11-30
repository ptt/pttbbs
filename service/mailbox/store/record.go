package store

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
)

// BlobID is the SHA-256 of a content.
type BlobID [32]byte

func (b BlobID) String() string { return fmt.Sprintf("%x", b[:]) }

// HashContent is the BlobID of data.
func HashContent(data []byte) BlobID { return sha256.Sum256(data) }

// Mail is a private_message in a mailbox (bbs_mailbox).
type Mail struct {
	ID        uint64
	Mailbox   string // as registered
	Header    Header
	Creator   string
	Recipient string
	Published int64
	Updated   int64
	Deleted   bool
	DeletedAt int64
	DeletedBy string
	CopyOf    uint64 // bbs_copy_of: the record this one was copied from
	Blob      BlobID
	Size      uint64
}

// Filename names the mail in its mailbox.
func (m *Mail) Filename() string { return m.Header.Filename() }

// Read tells whether the mail is read (FILE_READ).
func (m *Mail) Read() bool { return m.Header.Filemode()&FileRead != 0 }

const recordVersion = 1

func appendString(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

func (m *Mail) encode() []byte {
	b := make([]byte, 0, 1+HeaderSize+64+len(m.Mailbox)+len(m.Creator)+len(m.Recipient)+32)
	b = append(b, recordVersion)
	b = append(b, m.Header[:]...)
	b = binary.AppendUvarint(b, m.ID)
	b = appendString(b, m.Mailbox)
	b = appendString(b, m.Creator)
	b = appendString(b, m.Recipient)
	b = binary.AppendVarint(b, m.Published)
	b = binary.AppendVarint(b, m.Updated)
	if m.Deleted {
		b = append(b, 1)
	} else {
		b = append(b, 0)
	}
	b = binary.AppendVarint(b, m.DeletedAt)
	b = appendString(b, m.DeletedBy)
	b = binary.AppendUvarint(b, m.CopyOf)
	b = append(b, m.Blob[:]...)
	return binary.AppendUvarint(b, m.Size)
}

type decoder struct {
	b   []byte
	err error
}

var errShort = errors.New("short record")

func (d *decoder) uvarint() uint64 {
	if d.err != nil {
		return 0
	}
	v, n := binary.Uvarint(d.b)
	if n <= 0 {
		d.err = errShort
		return 0
	}
	d.b = d.b[n:]
	return v
}

func (d *decoder) varint() int64 {
	if d.err != nil {
		return 0
	}
	v, n := binary.Varint(d.b)
	if n <= 0 {
		d.err = errShort
		return 0
	}
	d.b = d.b[n:]
	return v
}

func (d *decoder) bytes(n int) []byte {
	if d.err != nil {
		return nil
	}
	if n < 0 || n > len(d.b) {
		d.err = errShort
		return nil
	}
	v := d.b[:n]
	d.b = d.b[n:]
	return v
}

func (d *decoder) string() string {
	n := d.uvarint()
	if n > uint64(len(d.b)) {
		d.err = errShort
		return ""
	}
	return string(d.bytes(int(n)))
}

func decodeMail(v []byte) (*Mail, error) {
	if len(v) == 0 || v[0] != recordVersion {
		return nil, errors.New("unknown record version")
	}
	d := &decoder{b: v[1:]}
	m := &Mail{}
	copy(m.Header[:], d.bytes(HeaderSize))
	m.ID = d.uvarint()
	m.Mailbox = d.string()
	m.Creator = d.string()
	m.Recipient = d.string()
	m.Published = d.varint()
	m.Updated = d.varint()
	if del := d.bytes(1); len(del) == 1 {
		m.Deleted = del[0] != 0
	}
	m.DeletedAt = d.varint()
	m.DeletedBy = d.string()
	m.CopyOf = d.uvarint()
	copy(m.Blob[:], d.bytes(32))
	m.Size = d.uvarint()
	return m, d.err
}

// EntrySize is the size of struct mail_entry on the wire (README.md).
const EntrySize = HeaderSize + 5*8 + 3*16

// Entry is the mail as struct mail_entry, little endian.
func (m *Mail) Entry() []byte {
	b := make([]byte, EntrySize)
	copy(b, m.Header[:])
	o := HeaderSize
	for _, v := range []uint64{m.ID, m.Size, uint64(m.Published), uint64(m.Updated), uint64(m.DeletedAt)} {
		binary.LittleEndian.PutUint64(b[o:], v)
		o += 8
	}
	for _, s := range []string{m.Creator, m.Recipient, m.DeletedBy} {
		copy(b[o:o+15], s)
		o += 16
	}
	return b
}

// DecodeEntry reads a struct mail_entry; the fields not on the wire are
// zero, Deleted is DeletedAt != 0.
func DecodeEntry(b []byte) (*Mail, error) {
	if len(b) < EntrySize {
		return nil, errShort
	}
	m := &Mail{}
	copy(m.Header[:], b)
	o := HeaderSize
	u := func() uint64 { v := binary.LittleEndian.Uint64(b[o:]); o += 8; return v }
	m.ID, m.Size = u(), u()
	m.Published, m.Updated, m.DeletedAt = int64(u()), int64(u()), int64(u())
	s := func() string { v := string(cstr(b[o : o+16])); o += 16; return v }
	m.Creator, m.Recipient, m.DeletedBy = s(), s(), s()
	m.Deleted = m.DeletedAt != 0
	return m, nil
}
