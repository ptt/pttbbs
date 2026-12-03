// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package client talks to mailbox.svc
// (mailbox.svc.sock, see ../README.md), for mailbox.ctl and other services.
package client

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"pttbbs/mailbox/store"
)

// Socket is the socket of the mailboxes under BBSHOME.
func Socket(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "mailbox.svc.sock")
}

// Client sends commands to mailbox.svc at Socket.
type Client struct {
	Socket  string
	Timeout time.Duration // 0: none (imports take long)
	// Codec is the encodings of the BBS: headers on the wire are in its
	// memory encoding (zero: Big5-UAO).
	Codec store.Codec
}

// Error is an ERR reply.
type Error struct{ Line string }

func (e *Error) Error() string { return e.Line }

// Code is the error code of the reply.
func (e *Error) Code() string {
	code, _, _ := strings.Cut(e.Line, " ")
	return code
}

// IsCode tells whether err is an ERR reply with code.
func IsCode(err error, code string) bool {
	e, ok := err.(*Error)
	return ok && e.Code() == code
}

// Reply is an OK reply: its words and the connection to read its payload.
type Reply struct {
	Words []string
	R     *bufio.Reader
	conn  net.Conn
	codec store.Codec
}

// Close closes the connection of the reply.
func (r *Reply) Close() { r.conn.Close() }

// Int is word i as a number.
func (r *Reply) Int(i int) int64 {
	if i >= len(r.Words) {
		return 0
	}
	n, _ := strconv.ParseInt(r.Words[i], 10, 64)
	return n
}

// Record reads a struct mail_entry.
func (r *Reply) Record() (*store.Mail, error) {
	b := make([]byte, store.EntrySize)
	if _, err := io.ReadFull(r.R, b); err != nil {
		return nil, err
	}
	return store.DecodeEntry(b, r.codec)
}

// Lines reads n lines.
func (r *Reply) Lines(n int) ([]string, error) {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		l, err := r.R.ReadString('\n')
		if err != nil {
			return out, err
		}
		out = append(out, strings.TrimRight(l, "\n"))
	}
	return out, nil
}

// Do sends the command line and payload; the caller closes the reply.
func (c *Client) Do(line string, payload ...[]byte) (*Reply, error) {
	conn, err := net.Dial("unix", c.Socket)
	if err != nil {
		return nil, err
	}
	if c.Timeout > 0 {
		conn.SetDeadline(time.Now().Add(c.Timeout))
	}
	w := bufio.NewWriter(conn)
	w.WriteString(line + "\n")
	for _, p := range payload {
		w.Write(p)
	}
	if err := w.Flush(); err != nil {
		conn.Close()
		return nil, err
	}
	// One command per connection: the server sees the end of a short one.
	if uc, ok := conn.(*net.UnixConn); ok {
		uc.CloseWrite()
	}
	r := bufio.NewReader(conn)
	resp, err := r.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("%s: %v", strings.Fields(line)[0], err)
	}
	resp = strings.TrimRight(resp, "\r\n")
	if rest, ok := strings.CutPrefix(resp, "ERR "); ok {
		conn.Close()
		return nil, &Error{Line: rest}
	}
	if resp == "PONG" {
		return &Reply{Words: []string{"PONG"}, R: r, conn: conn, codec: c.Codec}, nil
	}
	if resp != "OK" && !strings.HasPrefix(resp, "OK ") {
		conn.Close()
		return nil, fmt.Errorf("bad reply %q", resp)
	}
	return &Reply{Words: strings.Fields(resp)[1:], R: r, conn: conn, codec: c.Codec}, nil
}

// Simple sends a command and returns the words of the reply.
func (c *Client) Simple(line string, payload ...[]byte) ([]string, error) {
	r, err := c.Do(line, payload...)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return r.Words, nil
}

func (c *Client) count(line string) (int, error) {
	w, err := c.Simple(line)
	if err != nil {
		return 0, err
	}
	if len(w) < 1 {
		return 0, fmt.Errorf("bad reply to %s", line)
	}
	return strconv.Atoi(w[0])
}

// record sends a command answered by OK and a record.
func (c *Client) record(line string, payload ...[]byte) (*store.Mail, error) {
	r, err := c.Do(line, payload...)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return r.Record()
}

func word(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// Ping checks that mailbox.svc answers.
func (c *Client) Ping() error {
	_, err := c.Simple("PING")
	return err
}

// Create adds a mail with content, or a copy of the mail copyOf (content
// ignored).
func (c *Client) Create(box, creator, recipient string, h store.Header, content []byte, copyOf *store.Ref) (*store.Mail, error) {
	if copyOf != nil {
		return c.record(fmt.Sprintf("CREATE_PRIVATE_MESSAGE %s %s %s 0 %s %s", box, word(creator),
			word(recipient), copyOf.Mailbox, copyOf.Filename), h[:])
	}
	return c.record(fmt.Sprintf("CREATE_PRIVATE_MESSAGE %s %s %s %d", box, word(creator),
		word(recipient), len(content)), h[:], content)
}

// CreateUTF8 adds a mail given in UTF-8 (owner, title and content), as
// mailer.svc delivers mails from the Internet.
func (c *Client) CreateUTF8(box, creator, recipient string, filemode uint16, owner, title string, content []byte) (*store.Mail, error) {
	return c.record(fmt.Sprintf("CREATE_PRIVATE_MESSAGE_UTF8 %s %s %s %d %d %d %d", box, word(creator),
		word(recipient), filemode, len(owner), len(title), len(content)), []byte(owner), []byte(title), content)
}

// Edit replaces the header (but its file name) and, unless nil, the
// content of a mail.
func (c *Client) Edit(box, filename string, h store.Header, content []byte) (*store.Mail, error) {
	if content == nil {
		return c.record(fmt.Sprintf("EDIT_PRIVATE_MESSAGE %s %s -1", box, filename), h[:])
	}
	return c.record(fmt.Sprintf("EDIT_PRIVATE_MESSAGE %s %s %d", box, filename, len(content)), h[:], content)
}

// MarkRead marks a mail (or all, "*") read or unread.
func (c *Client) MarkRead(box, filename string, read bool) (int, error) {
	v := 0
	if read {
		v = 1
	}
	return c.count(fmt.Sprintf("MARK_PRIVATE_MESSAGE_AS_READ %s %s %d", box, filename, v))
}

// SetModes clears then sets filemode bits.
func (c *Client) SetModes(box, filename string, set, clr uint16) (*store.Mail, error) {
	return c.record(fmt.Sprintf("BBS_SET_MAIL_MODES %s %s %d %d", box, filename, set, clr))
}

// Delete moves mails to the trash.
func (c *Client) Delete(box, by string, filenames []string) (int, error) {
	var b strings.Builder
	for _, f := range filenames {
		b.WriteString(f + "\n")
	}
	w, err := c.Simple(fmt.Sprintf("DELETE_PRIVATE_MESSAGE %s %s %d", box, word(by), len(filenames)), []byte(b.String()))
	if err != nil {
		return 0, err
	}
	if len(w) < 1 {
		return 0, fmt.Errorf("bad reply to DELETE_PRIVATE_MESSAGE")
	}
	return strconv.Atoi(w[0])
}

// Restore puts a mail of the trash back.
func (c *Client) Restore(box, filename string) (*store.Mail, error) {
	return c.record(fmt.Sprintf("BBS_RESTORE_PRIVATE_MESSAGE %s %s", box, filename))
}

// Purge removes a mail of the trash for good.
func (c *Client) Purge(box, filename string) (int, error) {
	return c.count(fmt.Sprintf("BBS_PURGE_PRIVATE_MESSAGES %s %s", box, filename))
}

// PurgeOlder removes for good what has been in a trash for more than days.
func (c *Client) PurgeOlder(days int) (int, error) {
	return c.count(fmt.Sprintf("BBS_PURGE_PRIVATE_MESSAGES %d", days))
}

// List lists the inbox (or trash) from offset, up to limit (<= 0: all),
// and returns how many there are in all.
func (c *Client) List(box string, trash, unreadOnly bool, offset, limit int) (int, []*store.Mail, error) {
	folder, unread := "inbox", 0
	if trash {
		folder = "trash"
	}
	if unreadOnly {
		unread = 1
	}
	r, err := c.Do(fmt.Sprintf("GET_PRIVATE_MESSAGES %s %s %d %d %d", box, folder, unread, offset, limit))
	if err != nil {
		return 0, nil, err
	}
	defer r.Close()
	var out []*store.Mail
	for i := int64(0); i < r.Int(1); i++ {
		m, err := r.Record()
		if err != nil {
			return 0, nil, err
		}
		out = append(out, m)
	}
	return int(r.Int(0)), out, nil
}

// Get returns a mail (in the trash too) and its content in the storage
// encoding, as in the home.
func (c *Client) Get(box, filename string) (*store.Mail, []byte, error) {
	return c.get(fmt.Sprintf("GET_PRIVATE_MESSAGE %s %s", box, filename))
}

// GetUTF8 is Get with the content in UTF-8, as the database keeps it.
func (c *Client) GetUTF8(box, filename string) (*store.Mail, []byte, error) {
	return c.get(fmt.Sprintf("GET_PRIVATE_MESSAGE %s %s utf8", box, filename))
}

func (c *Client) get(line string) (*store.Mail, []byte, error) {
	r, err := c.Do(line)
	if err != nil {
		return nil, nil, err
	}
	defer r.Close()
	m, err := r.Record()
	if err != nil {
		return nil, nil, err
	}
	data := make([]byte, r.Int(0))
	_, err = io.ReadFull(r.R, data)
	return m, data, err
}

// Stat counts a mailbox.
func (c *Client) Stat(box string) (store.Stats, error) {
	r, err := c.Do("BBS_STAT_MAILBOX " + box)
	if err != nil {
		return store.Stats{}, err
	}
	defer r.Close()
	return store.Stats{Mails: int(r.Int(0)), Unread: int(r.Int(1)), Bytes: uint64(r.Int(2)), Trash: int(r.Int(3))}, nil
}

// Render writes .DIR again; it returns the mails and the files restored.
func (c *Client) Render(box string) (int, int, error) {
	w, err := c.Simple("BBS_RENDER_MAILBOX " + box)
	return pair(w, err)
}

// Ensure makes a mailbox live, importing it from its files if they
// changed since it was imported; it tells whether it imported.
func (c *Client) Ensure(box string) (bool, error) {
	w, err := c.Simple("BBS_ENSURE_MAILBOX " + box)
	if err != nil {
		return false, err
	}
	return len(w) > 0 && w[0] == "1", nil
}

// PruneFiles removes the mail files of a mailbox from the cache (not .DIR)
// and returns how many.
func (c *Client) PruneFiles(box string) (int, error) {
	w, err := c.Simple("BBS_PRUNE_FILES " + box)
	if err != nil {
		return 0, err
	}
	if len(w) < 1 {
		return 0, fmt.Errorf("bad reply %q", w)
	}
	return strconv.Atoi(w[0])
}

// Import imports a mailbox from its files; it returns the mails and
// those whose file is missing. With noSync, call Sync after the imports.
func (c *Client) Import(box string, replace, noSync bool) (int, int, error) {
	line := "BBS_IMPORT_MAILBOX " + box
	if replace {
		line += " replace"
	}
	if noSync {
		line += " nosync"
	}
	w, err := c.Simple(line)
	return pair(w, err)
}

// Sync makes the imports so far durable.
func (c *Client) Sync() error {
	_, err := c.Simple("BBS_SYNC")
	return err
}

func pair(w []string, err error) (int, int, error) {
	if err != nil {
		return 0, 0, err
	}
	if len(w) < 2 {
		return 0, 0, fmt.Errorf("bad reply %v", w)
	}
	a, _ := strconv.Atoi(w[0])
	b, _ := strconv.Atoi(w[1])
	return a, b, nil
}

// Drop removes a mailbox with its trash.
func (c *Client) Drop(box string) (int, error) { return c.count("BBS_DROP_MAILBOX " + box) }

// Rename renames a mailbox.
func (c *Client) Rename(from, to string) (int, error) {
	return c.count(fmt.Sprintf("BBS_RENAME_MAILBOX %s %s", from, to))
}

// Mailboxes lists the mailboxes.
func (c *Client) Mailboxes() ([]string, error) {
	r, err := c.Do("BBS_MAILBOXES")
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return r.Lines(int(r.Int(0)))
}

// Verify checks (and with fix, repairs) the database.
func (c *Client) Verify(fix bool) (*store.Report, error) {
	line := "VERIFY"
	if fix {
		line += " fix"
	}
	r, err := c.Do(line)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	rep := &store.Report{OK: r.Int(0) == 1, Records: int(r.Int(1)), Blobs: int(r.Int(2))}
	rep.Problems, err = r.Lines(int(r.Int(3)))
	return rep, err
}

// Backup makes a Pebble checkpoint (name, absolute path, or "" for the
// time) and returns its directory.
func (c *Client) Backup(name string) (string, error) {
	line := "BACKUP"
	if name != "" {
		line += " " + name
	}
	w, err := c.Simple(line)
	if err != nil {
		return "", err
	}
	return strings.Join(w, " "), nil
}

// Lock locks a mailbox (or store.AllMailboxes) for reason.
func (c *Client) Lock(box, reason string) error {
	line := "BBS_LOCK_MAILBOX " + box
	if reason = strings.Join(strings.Fields(reason), " "); reason != "" {
		line += " " + reason
	}
	_, err := c.Simple(line)
	return err
}

// Unlock unlocks a mailbox (or store.AllMailboxes) and tells if it was
// locked.
func (c *Client) Unlock(box string) (bool, error) {
	n, err := c.count("BBS_UNLOCK_MAILBOX " + box)
	return n == 1, err
}

// Locks lists the locks.
func (c *Client) Locks() ([]store.Lock, error) {
	r, err := c.Do("BBS_MAILBOX_LOCKS")
	if err != nil {
		return nil, err
	}
	defer r.Close()
	lines, err := r.Lines(int(r.Int(0)))
	if err != nil {
		return nil, err
	}
	out := make([]store.Lock, 0, len(lines))
	for _, l := range lines {
		f := strings.SplitN(l, " ", 3)
		if len(f) < 2 {
			return nil, fmt.Errorf("bad lock %q", l)
		}
		since, _ := strconv.ParseInt(f[1], 10, 64)
		lk := store.Lock{Mailbox: f[0], Since: since}
		if len(f) == 3 {
			lk.Reason = f[2]
		}
		out = append(out, lk)
	}
	return out, nil
}

// Metrics are Pebble's metrics of mailbox.svc.
func (c *Client) Metrics() (string, error) {
	return c.text("METRICS")
}

// Stats is the reply of STATS (JSON).
func (c *Client) Stats() (string, error) {
	return c.text("STATS")
}

func (c *Client) text(cmd string) (string, error) {
	r, err := c.Do(cmd)
	if err != nil {
		return "", err
	}
	defer r.Close()
	b := make([]byte, r.Int(0))
	_, err = io.ReadFull(r.R, b)
	return string(b), err
}
