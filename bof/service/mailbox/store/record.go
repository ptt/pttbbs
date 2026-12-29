// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

	"bof/lib/flags"
	"bof/lib/recenc"
	"bof/lib/svcmsg"
	"bof/lib/svctext"
	"bof/lib/wire"
)

// BlobID is the SHA-256 of a content.
type BlobID [32]byte

func (b BlobID) String() string { return fmt.Sprintf("%x", b[:]) }

// HashContent is the BlobID of data.
func HashContent(data []byte) BlobID { return sha256.Sum256(data) }

// Mail is a private_message in a mailbox (bbs_mailbox). Texts are UTF-8;
// the record of .DIR is made from the fields (Record).
type Mail struct {
	ID      uint64
	Mailbox string // as registered
	// MailboxPublished is the firstlogin of the account of Mailbox.
	MailboxPublished uint32
	File             string // M.* in the home: names the mail in its mailbox
	Owner            string // the sender as listed (a userid, or "someone." ...)
	Title            string
	Read             bool   // Lemmy's read
	Marked           bool   // bbs_marked (FILE_MARKED)
	Replied          bool   // bbs_replied (FILE_REPLIED)
	Multi            bool   // bbs_multi (FILE_MULTI): sent to many
	Money            uint32 // kept as it is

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

// Filemode is the flags of the mail in the records of the BBS.
func (m *Mail) Filemode() uint16 {
	var f uint16
	for _, b := range []struct {
		on  bool
		bit uint16
	}{{m.Read, flags.PrivateMessageRead}, {m.Marked, flags.PrivateMessageBBSMarked}, {m.Replied, flags.PrivateMessageBBSReplied}, {m.Multi, flags.PrivateMessageBBSMulti}} {
		if b.on {
			f |= b.bit
		}
	}
	return f
}

// SetFilemode sets the flags of filemode (other bits are not of mails).
func (m *Mail) SetFilemode(f uint16) {
	m.Read, m.Marked = f&flags.PrivateMessageRead != 0, f&flags.PrivateMessageBBSMarked != 0
	m.Replied, m.Multi = f&flags.PrivateMessageBBSReplied != 0, f&flags.PrivateMessageBBSMulti != 0
}

// ListDate is the date listed ("MM/DD"): of when the mail came, as nest.svc
// lists posts, not a text of its own.
func (m *Mail) ListDate() string { return svctext.ListDate(m.Published) }

// modified is the last change.
func (m *Mail) modified() int64 { return max(m.Published, m.Updated) }

// Record is the mail as .DIR lists it.
func (m *Mail) Record() Record {
	return Record{File: m.File, Owner: m.Owner, Title: m.Title, Date: m.ListDate(),
		Modified: m.modified(), Money: m.Money, Filemode: m.Filemode()}
}

// importRecord takes the owner, title, money and flags of r (not the file
// name, date or times).
func (m *Mail) importRecord(r *Record) {
	m.Owner, m.Title, m.Money = r.Owner, r.Title, r.Money
	m.SetFilemode(r.Filemode)
}

const recordVersion = 3

func (m *Mail) encode() []byte {
	b := make([]byte, 0, 128+len(m.Title))
	b = append(b, recordVersion)
	b = binary.AppendUvarint(b, m.ID)
	// "": the date of before (ListDate replaces it).
	for _, s := range []string{m.Mailbox, m.File, m.Owner, m.Title, ""} {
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
	var date string // of before: ListDate replaces it
	for _, p := range []*string{&m.Mailbox, &m.File, &m.Owner, &m.Title, &date} {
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

// mailFields is a mail as it is sent (package wire).
type mailFields struct {
	ID          uint64 `json:"id"`
	Mailbox     string `json:"bbs_mailbox"`
	File        string `json:"bbs_mail_file"`
	Name        string `json:"name"`
	Owner       string `json:"bbs_owner"`
	Creator     string `json:"creator_name"`
	Recipient   string `json:"recipient_name"`
	PublishedAt int64  `json:"published_at"`
	UpdatedAt   int64  `json:"updated_at"`
	DeletedAt   int64  `json:"deleted_at"`
	DeletedBy   string `json:"bbs_deleted_by"`
	Date        string `json:"bbs_date"`
	Modes       uint16 `json:"bbs_modes"`
	Money       uint32 `json:"bbs_money"`
	Bytes       uint64 `json:"bbs_bytes"` // of the file in the home
}

// AddTo adds the mail to m; in a list, each begins with its "id".
func (m *Mail) AddTo(out *svcmsg.Msg) {
	wire.Add(out, mailFields{m.ID, m.Mailbox, m.File, m.Title, m.Owner, m.Creator, m.Recipient,
		m.Published, m.Updated, m.DeletedAt, m.DeletedBy, m.ListDate(), m.Filemode(), m.Money, m.FileSize})
}

// MailOf is the mail that AddTo added; the fields not sent are zero, Deleted
// is DeletedAt != 0, and Size and FileSize are both the bytes of the file.
func MailOf(in svcmsg.Msg) (*Mail, error) {
	var f mailFields
	if err := wire.Get(in, &f); err != nil {
		return nil, err
	}
	m := &Mail{ID: f.ID, Mailbox: f.Mailbox, File: f.File, Title: f.Name, Owner: f.Owner, Creator: f.Creator,
		Recipient: f.Recipient, Published: f.PublishedAt, Updated: f.UpdatedAt, DeletedAt: f.DeletedAt,
		DeletedBy: f.DeletedBy, Deleted: f.DeletedAt != 0, Money: f.Money, Size: f.Bytes, FileSize: f.Bytes}
	m.SetFilemode(f.Modes)
	return m, nil
}

// SearchMailsRequest is the fields of BBS_SEARCH_PRIVATE_MESSAGES, named
// like nest's SEARCH_POSTS (Lemmy's Search fields, with bbs_ for PTT).
type SearchMailsRequest struct {
	Q         string `json:"q,omitempty"`
	Mailbox   string `json:"bbs_mailbox,omitempty"`
	Creator   string `json:"creator_name,omitempty"`
	TitleOnly bool   `json:"title_only,omitempty"`
	Sort      string `json:"sort,omitempty"` // New (default), Old
	Page      int    `json:"page,omitempty"` // from 1
	Limit     int    `json:"limit,omitempty"`
	Since     int64  `json:"bbs_since,omitempty"`
	Until     int64  `json:"bbs_until,omitempty"`
	ShowTrash bool   `json:"bbs_show_trash,omitempty"`
	Regexp    string `json:"bbs_regexp,omitempty"`
	DeleteBy  string `json:"bbs_delete_by,omitempty"` // non-empty: move matches to trash
}
