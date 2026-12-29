// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package client talks to mailbox.svc
// (mailbox.svc.sock, see ../README.md), for mailbox.ctl and other services.
package client

import (
	"path/filepath"
	"strings"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
	"bof/service/mailbox/protocol"
	"bof/service/mailbox/store"
)

// Socket is the socket of the mailboxes under BBSHOME.
func Socket(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "mailbox.svc.sock")
}

// Client sends commands to mailbox.svc at Socket.
type Client struct {
	Socket  string
	Timeout time.Duration // 0: none (imports take long)
}

// Error is an error mailbox.svc answered with.
type Error = svcrpc.Error

// IsCode tells whether err is an Error with that name.
func IsCode(err error, code string) bool {
	e, ok := err.(*Error)
	return ok && e.Name == code
}

func (c *Client) call(cmd string, m svcmsg.Msg) (svcmsg.Msg, error) {
	return svcrpc.Call(c.Socket, c.Timeout, cmd, m)
}

func of(box string) (m svcmsg.Msg) {
	m.Add("bbs_mailbox", box)
	return m
}

func ofMail(box, filename string) svcmsg.Msg {
	m := of(box)
	m.Add("bbs_mail_file", filename)
	return m
}

func (c *Client) count(cmd string, m svcmsg.Msg) (int, error) {
	n, _, err := c.counts(cmd, m, "")
	return n, err
}

// counts gives "count" and the number at more.
func (c *Client) counts(cmd string, m svcmsg.Msg, more string) (int, int, error) {
	r, err := c.call(cmd, m)
	return int(r.Int("count")), int(r.Int(more)), err
}

func (c *Client) mail(cmd string, m svcmsg.Msg) (*store.Mail, error) {
	r, err := c.call(cmd, m)
	if err != nil {
		return nil, err
	}
	return store.MailOf(r)
}

func mails(r svcmsg.Msg) (out []*store.Mail, _ error) {
	for _, item := range wire.Items(r, "id") {
		m, err := store.MailOf(item)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// Ping checks that mailbox.svc answers.
func (c *Client) Ping() error {
	_, err := c.call("PING", nil)
	return err
}

// Texts are what a mail is created or edited with (UTF-8).
type Texts struct {
	Owner, Title string
	Filemode     uint16
	Money        uint32 // fileheader_t.multi
}

func (t Texts) addTo(m *svcmsg.Msg) {
	m.AddInt("bbs_modes", int64(t.Filemode))
	m.AddInt("bbs_money", int64(t.Money))
	m.Add("bbs_owner", t.Owner)
	m.Add("name", t.Title)
}

// Create adds a mail with content, or a copy of the mail copyOf (content
// ignored).
func (c *Client) Create(box, creator, recipient string, t Texts, content []byte, copyOf *store.Ref) (*store.Mail, error) {
	m := of(box)
	m.Add("creator_name", creator)
	m.Add("recipient_name", recipient)
	t.addTo(&m)
	if copyOf != nil {
		m.Add("bbs_copy_mailbox", copyOf.Mailbox)
		m.Add("bbs_copy_mail_file", copyOf.Filename)
	} else {
		m.AddBytes("content", content)
	}
	return c.mail(protocol.CmdCreatePrivateMessage, m)
}

// Edit replaces the texts and, unless nil, the content of a mail.
func (c *Client) Edit(box, filename string, t Texts, content []byte) (*store.Mail, error) {
	m := ofMail(box, filename)
	t.addTo(&m)
	if content != nil {
		m.AddBytes("content", content)
	}
	return c.mail(protocol.CmdEditPrivateMessage, m)
}

// MarkRead marks a mail (or all, "*") read or unread.
func (c *Client) MarkRead(box, filename string, read bool) (int, error) {
	m := ofMail(box, filename)
	m.AddBool("read", read)
	return c.count(protocol.CmdMarkPrivateMessageAsRead, m)
}

// SetModes clears then sets filemode bits.
func (c *Client) SetModes(box, filename string, set, clr uint16) (*store.Mail, error) {
	m := ofMail(box, filename)
	m.AddInt("set", int64(set))
	m.AddInt("clear", int64(clr))
	return c.mail(protocol.CmdBBSSetMailModes, m)
}

// Delete moves mails to the trash.
func (c *Client) Delete(box, by string, filenames []string) (int, error) {
	m := of(box)
	m.Add("bbs_deleted_by", by)
	for _, f := range filenames {
		m.Add("bbs_mail_file", f)
	}
	return c.count(protocol.CmdDeletePrivateMessage, m)
}

// Restore puts a mail of the trash back.
func (c *Client) Restore(box, filename string) (*store.Mail, error) {
	return c.mail(protocol.CmdBBSRestorePrivateMessage, ofMail(box, filename))
}

// Purge removes a mail of the trash for good.
func (c *Client) Purge(box, filename string) (int, error) {
	return c.count(protocol.CmdBBSPurgePrivateMessage, ofMail(box, filename))
}

// PurgeOlder removes for good what has been in a trash for more than days.
func (c *Client) PurgeOlder(days int) (int, error) {
	var m svcmsg.Msg
	m.AddInt("days", int64(days))
	return c.count(protocol.CmdBBSPurgeOldPrivateMessages, m)
}

// List lists the inbox (or trash) from offset, up to limit (<= 0: all),
// and returns how many there are in all.
func (c *Client) List(box string, trash, unreadOnly bool, offset, limit int) (int, []*store.Mail, error) {
	m := of(box)
	m.AddBool("bbs_trash", trash)
	m.AddBool("unread_only", unreadOnly)
	m.AddInt("offset", int64(offset))
	m.AddInt("limit", int64(limit))
	r, err := c.call(protocol.CmdGetPrivateMessages, m)
	if err != nil {
		return 0, nil, err
	}
	out, err := mails(r)
	return int(r.Int("total")), out, err
}

// Search finds mails of all mailboxes, and tells how many it moved to the
// trash.
func (c *Client) Search(q store.SearchMailsRequest) ([]*store.Mail, int, error) {
	r, err := c.call(protocol.CmdBBSSearchPrivateMessages, wire.Msg(q))
	if err != nil {
		return nil, 0, err
	}
	out, err := mails(r)
	return out, int(r.Int("deleted")), err
}

// Get returns a mail (in the trash too) and its content (UTF-8).
func (c *Client) Get(box, filename string) (*store.Mail, []byte, error) {
	r, err := c.call(protocol.CmdGetPrivateMessage, ofMail(box, filename))
	if err != nil {
		return nil, nil, err
	}
	m, err := store.MailOf(r)
	data, _ := r.Get("content")
	return m, data, err
}

// Stat counts a mailbox.
func (c *Client) Stat(box string) (store.Stats, error) {
	r, err := c.call(protocol.CmdBBSStatMailbox, of(box))
	return store.Stats{Mails: int(r.Int("mails")), Unread: int(r.Int("unread")),
		Bytes: uint64(r.Int("bbs_bytes")), Trash: int(r.Int("trash"))}, err
}

// Render writes .DIR again; it returns the mails and the files restored.
func (c *Client) Render(box string) (int, int, error) {
	return c.counts(protocol.CmdBBSRenderMailbox, of(box), "restored")
}

// Ensure makes a mailbox live, importing it from its files if they
// changed since it was imported; it tells whether it imported.
func (c *Client) Ensure(box string) (bool, error) {
	r, err := c.call(protocol.CmdBBSEnsureMailbox, of(box))
	return r.Int("imported") == 1, err
}

// PruneFiles removes the mail files of a mailbox from the cache (not .DIR)
// and returns how many.
func (c *Client) PruneFiles(box string) (int, error) {
	return c.count(protocol.CmdBBSPruneFiles, of(box))
}

// Import imports a mailbox from its files; it returns the mails and
// those whose file is missing. With noSync, call Sync after the imports.
func (c *Client) Import(box string, replace, noSync bool) (int, int, error) {
	m := of(box)
	m.AddBool("replace", replace)
	m.AddBool("nosync", noSync)
	return c.counts(protocol.CmdBBSImportMailbox, m, "missing")
}

// Sync makes the imports so far durable.
func (c *Client) Sync() error {
	_, err := c.call(protocol.CmdBBSSync, nil)
	return err
}

// Drop removes a mailbox with its trash.
func (c *Client) Drop(box string) (int, error) { return c.count(protocol.CmdBBSDropMailbox, of(box)) }

// Rename renames a mailbox.
func (c *Client) Rename(from, to string) (int, error) {
	m := of(from)
	m.Add("new_mailbox", to)
	return c.count(protocol.CmdBBSRenameMailbox, m)
}

// Mailboxes lists the mailboxes.
func (c *Client) Mailboxes() ([]string, error) {
	r, err := c.call(protocol.CmdBBSMailboxes, nil)
	return r.Texts("bbs_mailbox"), err
}

// Verify checks (and with fix, repairs) the database.
func (c *Client) Verify(fix bool) (*store.Report, error) {
	var m svcmsg.Msg
	m.AddBool("fix", fix)
	r, err := c.call(protocol.CmdVerify, m)
	if err != nil {
		return nil, err
	}
	return &store.Report{OK: r.Int("ok") == 1, Records: int(r.Int("records")),
		Blobs: int(r.Int("blobs")), Problems: r.Texts("problem")}, nil
}

// Backup makes a Pebble checkpoint (name, absolute path, or "" for the
// time) and returns its directory.
func (c *Client) Backup(name string) (string, error) {
	var m svcmsg.Msg
	m.Add("name", name)
	r, err := c.call(protocol.CmdBackup, m)
	return r.Text("path"), err
}

// Lock locks a mailbox (or store.AllMailboxes) for reason.
func (c *Client) Lock(box, reason string) error {
	m := of(box)
	m.Add("reason", strings.Join(strings.Fields(reason), " "))
	_, err := c.call(protocol.CmdBBSLockMailbox, m)
	return err
}

// Unlock unlocks a mailbox (or store.AllMailboxes) and tells if it was
// locked.
func (c *Client) Unlock(box string) (bool, error) {
	r, err := c.call(protocol.CmdBBSUnlockMailbox, of(box))
	return r.Int("unlocked") == 1, err
}

// Locks lists the locks.
func (c *Client) Locks() ([]store.Lock, error) {
	r, err := c.call(protocol.CmdBBSMailboxLocks, nil)
	if err != nil {
		return nil, err
	}
	return wire.List[store.Lock](r, "bbs_mailbox")
}

// Metrics is what STATUS tells: Pebble's metrics too.
func (c *Client) Metrics() (string, error) { return svcrpc.Status(c.Socket) }

// Stats is the reply of STATS (JSON).
func (c *Client) Stats() (string, error) {
	r, err := c.call(protocol.CmdStats, nil)
	return r.Text("text"), err
}
