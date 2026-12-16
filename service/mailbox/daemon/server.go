// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon is mailbox.svc: it serves the mailboxes (CONFIG_MAILBOX)
// on one UNIX socket, one command per connection (see ../README.md).
package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"pttbbs/filecache"
	"pttbbs/mailbox/store"
	"pttbbs/svcstats"
)

const (
	// MaxMailSize is the largest content taken (as mailer.svc takes).
	MaxMailSize = 32 << 20

	maxConns        = 512 // every mbbsd session
	boxReadTimeout  = 60 * time.Second
	boxWriteTimeout = 120 * time.Second
	maxDeleteNames  = 100000
)

// Users finds the registered userid of a mailbox (libcmbbs, or a fake).
type Users interface {
	LoadMailUser(userid string) (uid int, registered string, rejects bool)
}

// Config configures a Server.
type Config struct {
	Socket  string
	DataDir string // where BACKUP <name> writes (DataDir/backup/<name>)
	Store   *store.Store
	Verbose bool
	// StatsLog gets a line of JSON of the counts of the commands and of
	// the cache writes a day ("": none).
	StatsLog string
	// Files keeps the contents GET_PRIVATE_MESSAGE_CACHED hands out. May
	// be nil.
	Files *filecache.Cache
}

// Server serves a Store on a socket.
type Server struct {
	cfg   Config
	bbs   Users
	stop  chan struct{}
	stats *svcstats.Recorder

	cacheMu     sync.Mutex
	cacheGets   int64
	cacheInline int64
}

// NewServer makes a Server.
func NewServer(cfg Config, users Users) (*Server, error) {
	if cfg.Store == nil || cfg.Socket == "" {
		return nil, errors.New("mailbox.svc: no store or socket")
	}
	return &Server{cfg: cfg, bbs: users, stop: make(chan struct{}), stats: svcstats.New()}, nil
}

// SocketPath is the socket of mailbox.svc under BBSHOME.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "mailbox.svc.sock")
}

// IsSocketOccupied tells if another instance serves socketPath.
func IsSocketOccupied(socketPath string) bool {
	conn, err := net.DialTimeout("unix", socketPath, 200*time.Millisecond)
	if err == nil {
		conn.Close()
		return true
	}
	return false
}

func listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	if IsSocketOccupied(path) {
		return nil, fmt.Errorf("another mailbox.svc is running on %s", path)
	}
	_ = os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// Only the BBS (and its group).
	if err := os.Chmod(path, 0660); err != nil {
		log.Printf("[mailbox.svc] Warning: chmod %s: %v", path, err)
	}
	return l, nil
}

// Start serves until SIGINT or SIGTERM.
func (s *Server) Start() error {
	l, err := listen(s.cfg.Socket)
	if err != nil {
		return err
	}
	defer l.Close()
	log.Printf("[mailbox.svc] Listening on %s", s.cfg.Socket)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		log.Printf("[mailbox.svc] Shutting down...")
		close(s.stop)
		l.Close()
	}()
	logged := make(chan struct{})
	if s.cfg.StatsLog != "" {
		go func() {
			defer close(logged)
			svcstats.Daily(s.stop, s.writeReport)
		}()
	} else {
		close(logged)
	}
	err = s.serve(l)
	<-logged
	return err
}

// report is the reply of STATS and a line of cfg.StatsLog: the commands,
// and what keeping the cache (home/<c>/<id>/) wrote.
func (s *Server) report(take bool) svcstats.Report {
	rep := s.stats.Report(take)
	rep.Extra = map[string]any{"cache": s.cfg.Store.CacheCounters(take)}
	if fc := s.fileCacheReport(take); fc != nil {
		rep.Extra["file_cache"] = *fc
	}
	return rep
}

func (s *Server) writeReport() {
	rep := s.report(true)
	c := rep.Extra["cache"].(store.CacheCounters)
	log.Printf("[mailbox.svc] Stats: %d commands; cache: %d files (%d bytes), %d links, "+
		"%d removed, .DIR %d appends %d replaces %d removes %d rewrites (%d bytes)",
		total(rep), c.Files, c.FileBytes, c.Links, c.Removed, c.DirAppends,
		c.DirReplaces, c.DirRemoves, c.DirWrites, c.DirBytes)
	if fc, ok := rep.Extra["file_cache"].(fileCacheReport); ok {
		log.Printf("[mailbox.svc] Stats: file cache: %d gets, %d hits, %d misses (%d again), "+
			"%d written (%d bytes), %d removed; %d files, %d of %d bytes",
			fc.Gets, fc.Hits, fc.Misses, fc.Refetches, fc.Writes, fc.WriteBytes,
			fc.Evictions, fc.Files, fc.Bytes, fc.Max)
	}
	if err := svcstats.Append(s.cfg.StatsLog, rep); err != nil {
		log.Printf("[mailbox.svc] Stats log: %v", err)
	}
}

func total(rep svcstats.Report) (n int64) {
	for _, c := range rep.Commands {
		n += c.Count
	}
	return n
}

func (s *Server) serve(l net.Listener) error {
	sem := make(chan struct{}, maxConns)
	for {
		conn, err := l.Accept()
		if err != nil {
			select {
			case <-s.stop:
				return nil
			default:
			}
			log.Printf("[mailbox.svc] Accept error: %v", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		select {
		case sem <- struct{}{}:
			go func() {
				defer func() { <-sem }()
				defer conn.Close()
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[mailbox.svc] PANIC in a request: %v\n%s", r, debug.Stack())
						fmt.Fprintf(conn, "ERR internal error\n")
					}
				}()
				s.handle(conn)
			}()
		default:
			fmt.Fprintf(conn, "ERR service overloaded\n")
			conn.Close()
		}
	}
}

type boxRequest struct {
	codec store.Codec
	args  []string
	r     *bufio.Reader
	w     *bufio.Writer
}

func (q *boxRequest) ok(format string, args ...any) {
	q.w.WriteString("OK")
	if format != "" {
		q.w.WriteString(" ")
		fmt.Fprintf(q.w, format, args...)
	}
	q.w.WriteString("\n")
}

func (q *boxRequest) fail(err error) {
	var e *store.Error
	if !errors.As(err, &e) {
		e = &store.Error{Code: store.ErrStorage.Code, Detail: err.Error()}
	}
	fmt.Fprintf(q.w, "ERR %s\n", strings.NewReplacer("\r", " ", "\n", " ").Replace(e.Error()))
}

func boxBad(format string, args ...any) error {
	return &store.Error{Code: store.ErrBadRequest.Code, Detail: fmt.Sprintf(format, args...)}
}

func (q *boxRequest) need(n int, usage string) ([]string, error) {
	if len(q.args)-1 < n {
		return nil, boxBad("usage: %s", usage)
	}
	return q.args[1:], nil
}

func (q *boxRequest) header() (store.Header, error) {
	var h store.Header
	if _, err := io.ReadFull(q.r, h[:]); err != nil {
		return h, boxBad("short header")
	}
	return h, nil
}

func checkSize(n int) error {
	if n < 0 || n > MaxMailSize {
		return &store.Error{Code: store.ErrInvalidBody.Code, Detail: fmt.Sprintf("%d bytes", n)}
	}
	return nil
}

func (q *boxRequest) payload(n int) ([]byte, error) {
	if err := checkSize(n); err != nil {
		return nil, err
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(q.r, b); err != nil {
		return nil, boxBad("short content")
	}
	return b, nil
}

func (q *boxRequest) record(m *store.Mail) { q.w.Write(m.Entry(q.codec)) }

// word is "-" as the empty word.
func word(s string) string {
	if s == "-" {
		return ""
	}
	return s
}

func boxAtoi(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, boxBad("not a number: %q", s)
	}
	return n, nil
}

func boxFlag(s string) (bool, error) {
	switch s {
	case "0":
		return false, nil
	case "1":
		return true, nil
	}
	return false, boxBad("not 0 or 1: %q", s)
}

// userid is the mailbox of userid, as registered if there is such a user.
func (s *Server) userid(id string) string {
	if !store.ValidMailbox(id) {
		return id
	}
	if uid, registered, _ := s.bbs.LoadMailUser(id); uid > 0 && registered != "" {
		return registered
	}
	return id
}

func (s *Server) handle(conn net.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(boxReadTimeout))
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	defer func() {
		_ = conn.SetWriteDeadline(time.Now().Add(boxWriteTimeout))
		w.Flush()
	}()
	line, err := r.ReadString('\n')
	if err != nil {
		return
	}
	args := strings.Split(strings.TrimRight(line, "\r\n"), " ")
	if len(args) == 0 || args[0] == "" {
		return
	}
	q := &boxRequest{codec: s.cfg.Store.Codec(), args: args, r: r, w: w}
	start := time.Now()
	err = s.dispatchBox(q)
	if err != nil {
		w.Reset(conn) // drop a partial reply
		q.fail(err)
	}
	s.stats.Observe(strings.ToUpper(args[0]), time.Since(start), err != nil)
}

func (s *Server) dispatchBox(q *boxRequest) error {
	st := s.cfg.Store
	switch cmd := strings.ToUpper(q.args[0]); cmd {
	case "PING":
		q.w.WriteString("PONG\n")

	case "CREATE_PRIVATE_MESSAGE":
		a, err := q.need(4, "CREATE_PRIVATE_MESSAGE <mailbox> <creator> <recipient> <bytes> [<copy_of mailbox> <copy_of filename>]")
		if err != nil {
			return err
		}
		n, err := boxAtoi(a[3])
		if err != nil {
			return err
		}
		if err := checkSize(n); err != nil {
			return err
		}
		req := store.CreateRequest{Mailbox: s.userid(a[0]), Creator: word(a[1]), Recipient: word(a[2])}
		if len(a) >= 6 {
			req.CopyOf = &store.Ref{Mailbox: s.userid(a[4]), Filename: a[5]}
		} else if len(a) != 4 {
			return boxBad("copy_of needs a mailbox and a file name")
		}
		h, err := q.header()
		if err != nil {
			return err
		}
		var oerr, terr error
		req.Owner, oerr = q.codec.DecodeText([]byte(h.Owner()))
		req.Title, terr = q.codec.DecodeText(h.Title())
		req.Filemode, req.Money = h.Filemode(), h.Multi()
		if req.Content, err = q.payload(n); err != nil {
			return err
		}
		var cerr error
		req.Content, cerr = q.codec.DecodeContent(req.Content)
		if oerr != nil || terr != nil || cerr != nil {
			return store.ErrEncoding
		}
		m, err := st.Create(req)
		if err != nil {
			return err
		}
		q.ok("")
		q.record(m)

	case "CREATE_PRIVATE_MESSAGE_UTF8":
		a, err := q.need(7, "CREATE_PRIVATE_MESSAGE_UTF8 <mailbox> <creator> <recipient> <filemode> <owner bytes> <title bytes> <content bytes>")
		if err != nil {
			return err
		}
		var n [4]int
		for i, w := range a[3:7] {
			if n[i], err = boxAtoi(w); err != nil {
				return err
			}
		}
		if n[1] > 64 || n[2] > 1024 || n[0] < 0 || n[0] > 0xffff {
			return boxBad("owner or title too long")
		}
		var texts [3][]byte
		for i, size := range n[1:] {
			if texts[i], err = q.payload(size); err != nil {
				return err
			}
			if !utf8.Valid(texts[i]) {
				return &store.Error{Code: store.ErrInvalidBody.Code, Detail: "not UTF-8"}
			}
		}
		m, err := st.Create(store.CreateRequest{Mailbox: s.userid(a[0]), Creator: word(a[1]),
			Recipient: word(a[2]), Filemode: uint16(n[0]), Owner: string(texts[0]),
			Title: string(texts[1]), Content: texts[2]})
		if err != nil {
			return err
		}
		q.ok("")
		q.record(m)

	case "EDIT_PRIVATE_MESSAGE":
		a, err := q.need(3, "EDIT_PRIVATE_MESSAGE <mailbox> <filename> <bytes or -1>")
		if err != nil {
			return err
		}
		n, err := boxAtoi(a[2])
		if err != nil {
			return err
		}
		if n != -1 {
			if err := checkSize(n); err != nil {
				return err
			}
		}
		h, err := q.header()
		if err != nil {
			return err
		}
		e := store.EditRequest{Sent: &h, Filemode: h.Filemode(), Money: h.Multi()}
		if n != -1 {
			b, err := q.payload(n)
			if err != nil {
				return err
			}
			if e.Content, err = q.codec.DecodeContent(b); err != nil {
				return store.ErrEncoding
			}
		}
		m, err := st.Edit(s.userid(a[0]), a[1], e)
		if err != nil {
			return err
		}
		q.ok("")
		q.record(m)

	case "MARK_PRIVATE_MESSAGE_AS_READ":
		a, err := q.need(3, "MARK_PRIVATE_MESSAGE_AS_READ <mailbox> <filename or *> <0 or 1>")
		if err != nil {
			return err
		}
		read, err := boxFlag(a[2])
		if err != nil {
			return err
		}
		n, err := st.MarkRead(s.userid(a[0]), a[1], read)
		if err != nil {
			return err
		}
		q.ok("%d", n)

	case "BBS_SET_MAIL_MODES":
		a, err := q.need(4, "BBS_SET_MAIL_MODES <mailbox> <filename> <set> <clear>")
		if err != nil {
			return err
		}
		set, err1 := strconv.ParseUint(a[2], 10, 16)
		clr, err2 := strconv.ParseUint(a[3], 10, 16)
		if err1 != nil || err2 != nil {
			return boxBad("modes %q %q", a[2], a[3])
		}
		m, err := st.SetModes(s.userid(a[0]), a[1], uint16(set), uint16(clr))
		if err != nil {
			return err
		}
		q.ok("")
		q.record(m)

	case "DELETE_PRIVATE_MESSAGE":
		a, err := q.need(3, "DELETE_PRIVATE_MESSAGE <mailbox> <by> <n>")
		if err != nil {
			return err
		}
		n, err := boxAtoi(a[2])
		if err != nil {
			return err
		}
		if n < 0 || n > maxDeleteNames {
			return boxBad("%d file names", n)
		}
		names := make([]string, 0, n)
		for i := 0; i < n; i++ {
			l, err := q.r.ReadString('\n')
			if err != nil {
				return boxBad("short list of file names")
			}
			names = append(names, strings.TrimRight(l, "\r\n"))
		}
		d, err := st.Delete(s.userid(a[0]), word(a[1]), names)
		if err != nil {
			return err
		}
		q.ok("%d", d)

	case "BBS_RESTORE_PRIVATE_MESSAGE":
		a, err := q.need(2, "BBS_RESTORE_PRIVATE_MESSAGE <mailbox> <filename>")
		if err != nil {
			return err
		}
		m, err := st.Restore(s.userid(a[0]), a[1])
		if err != nil {
			return err
		}
		q.ok("")
		q.record(m)

	case "BBS_PURGE_PRIVATE_MESSAGES":
		a, err := q.need(1, "BBS_PURGE_PRIVATE_MESSAGES <days> | <mailbox> <filename>")
		if err != nil {
			return err
		}
		var n int
		if len(a) >= 2 {
			n, err = st.Purge(s.userid(a[0]), a[1])
		} else {
			days, err2 := boxAtoi(a[0])
			if err2 != nil {
				return err2
			}
			n, err = st.PurgeOlder(days)
		}
		if err != nil {
			return err
		}
		q.ok("%d", n)

	case "GET_PRIVATE_MESSAGES":
		a, err := q.need(2, "GET_PRIVATE_MESSAGES <mailbox> <inbox or trash> [<unread_only> [<offset> [<limit>]]]")
		if err != nil {
			return err
		}
		var trash bool
		switch strings.ToLower(a[1]) {
		case "inbox":
		case "trash":
			trash = true
		default:
			return boxBad("not inbox or trash: %q", a[1])
		}
		unread, offset, limit := false, 0, 0
		if len(a) > 2 {
			if unread, err = boxFlag(a[2]); err != nil {
				return err
			}
		}
		if len(a) > 3 {
			if offset, err = boxAtoi(a[3]); err != nil {
				return err
			}
		}
		if len(a) > 4 {
			if limit, err = boxAtoi(a[4]); err != nil {
				return err
			}
		}
		total, ms, err := st.List(s.userid(a[0]), trash, unread, offset, limit)
		if err != nil {
			return err
		}
		q.ok("%d %d", total, len(ms))
		for _, m := range ms {
			q.record(m)
		}

	case "GET_PRIVATE_MESSAGE":
		a, err := q.need(2, "GET_PRIVATE_MESSAGE <mailbox> <filename> [utf8]")
		if err != nil {
			return err
		}
		m, data, err := st.Get(s.userid(a[0]), a[1])
		if err != nil {
			return err
		}
		// The storage encoding, as the file in the home, unless asked.
		if len(a) < 3 || !strings.EqualFold(a[2], "utf8") {
			data = q.codec.EncodeContent(data)
		}
		q.ok("%d", len(data))
		q.record(m)
		q.w.Write(data)

	case "GET_PRIVATE_MESSAGE_CACHED":
		// -> OK <bytes> <file>: the content (storage encoding) in <file>,
		// shared, not to change or remove; or OK <bytes> -, then the content.
		a, err := q.need(2, "GET_PRIVATE_MESSAGE_CACHED <mailbox> <filename>")
		if err != nil {
			return err
		}
		return s.getCached(q, s.userid(a[0]), a[1])

	case "BBS_SEARCH_PRIVATE_MESSAGES":
		a, err := q.need(1, "BBS_SEARCH_PRIVATE_MESSAGES <json_bytes>")
		if err != nil {
			return err
		}
		return s.searchMails(q, a)

	case "BBS_ENSURE_MAILBOX":
		// -> OK <1 if imported for it>: the mailbox live (store/state.go).
		a, err := q.need(1, "BBS_ENSURE_MAILBOX <mailbox>")
		if err != nil {
			return err
		}
		imported, err := st.Ensure(s.userid(a[0]))
		if err != nil {
			return err
		}
		q.ok("%d", btoi(imported))

	case "BBS_PRUNE_FILES":
		a, err := q.need(1, "BBS_PRUNE_FILES <mailbox>")
		if err != nil {
			return err
		}
		n, err := st.PruneFiles(s.userid(a[0]))
		if err != nil {
			return err
		}
		q.ok("%d", n)

	case "BBS_STAT_MAILBOX":
		a, err := q.need(1, "BBS_STAT_MAILBOX <mailbox>")
		if err != nil {
			return err
		}
		t, err := st.Stat(s.userid(a[0]))
		if err != nil {
			return err
		}
		q.ok("%d %d %d %d", t.Mails, t.Unread, t.Bytes, t.Trash)

	case "BBS_RENDER_MAILBOX":
		a, err := q.need(1, "BBS_RENDER_MAILBOX <mailbox>")
		if err != nil {
			return err
		}
		n, restored, err := st.Render(s.userid(a[0]))
		if err != nil {
			return err
		}
		q.ok("%d %d", n, restored)

	case "BBS_IMPORT_MAILBOX":
		a, err := q.need(1, "BBS_IMPORT_MAILBOX <mailbox> [replace] [nosync]")
		if err != nil {
			return err
		}
		var replace, noSync bool
		for _, o := range a[1:] {
			switch strings.ToLower(o) {
			case "replace":
				replace = true
			case "nosync":
				noSync = true
			default:
				return boxBad("not replace or nosync: %q", o)
			}
		}
		n, missing, err := st.Import(s.userid(a[0]), replace, noSync)
		if err != nil {
			return err
		}
		q.ok("%d %d", n, missing)

	case "BBS_SYNC":
		if err := st.Sync(); err != nil {
			return err
		}
		q.ok("0")

	case "BBS_DROP_MAILBOX":
		a, err := q.need(1, "BBS_DROP_MAILBOX <mailbox>")
		if err != nil {
			return err
		}
		n, err := st.Drop(a[0])
		if err != nil {
			return err
		}
		q.ok("%d", n)

	case "BBS_EXPORT_MAILBOX":
		a, err := q.need(2, "BBS_EXPORT_MAILBOX <mailbox> <dir>")
		if err != nil {
			return err
		}
		n, written, err := st.Export(a[0], a[1])
		if err != nil {
			return err
		}
		q.ok("%d %d", n, written)

	case "BBS_RENAME_MAILBOX":
		a, err := q.need(2, "BBS_RENAME_MAILBOX <from> <to>")
		if err != nil {
			return err
		}
		n, err := st.Rename(a[0], s.userid(a[1]))
		if err != nil {
			return err
		}
		q.ok("%d", n)

	case "BBS_MAILBOXES":
		boxes, err := st.Mailboxes()
		if err != nil {
			return err
		}
		q.ok("%d", len(boxes))
		for _, b := range boxes {
			q.w.WriteString(b + "\n")
		}

	case "VERIFY":
		fix := len(q.args) > 1 && strings.EqualFold(q.args[1], "fix")
		rep, err := st.VerifyProgress(fix, func(format string, args ...any) {
			log.Printf("[mailbox.svc] "+format, args...)
		})
		if err != nil {
			return err
		}
		ok := 0
		if rep.OK {
			ok = 1
		}
		q.ok("%d %d %d %d", ok, rep.Records, rep.Blobs, len(rep.Problems))
		for _, p := range rep.Problems {
			q.w.WriteString(strings.ReplaceAll(p, "\n", " ") + "\n")
		}

	case "BACKUP":
		dest := time.Now().Format("20060102-150405")
		if len(q.args) > 1 {
			dest = q.args[1]
		}
		if !filepath.IsAbs(dest) {
			if strings.ContainsAny(dest, "/\\") || dest == "." || dest == ".." || dest == "" {
				return boxBad("BACKUP: %q", dest)
			}
			dest = filepath.Join(s.cfg.DataDir, "backup", dest)
		}
		if _, err := os.Stat(dest); err == nil {
			return boxBad("BACKUP: %s exists", dest)
		}
		if err := st.Checkpoint(dest); err != nil {
			return err
		}
		log.Printf("[mailbox.svc] Backup in %s", dest)
		q.ok("%s", dest)

	case "BBS_LOCK_MAILBOX":
		a, err := q.need(1, "BBS_LOCK_MAILBOX <mailbox or *> [reason]")
		if err != nil {
			return err
		}
		box := a[0]
		if box != store.AllMailboxes {
			box = s.userid(box)
		}
		if err := st.Lock(box, strings.Join(a[1:], " ")); err != nil {
			return err
		}
		log.Printf("[mailbox.svc] Locked %s: %s", box, strings.Join(a[1:], " "))
		q.ok("")

	case "BBS_UNLOCK_MAILBOX":
		a, err := q.need(1, "BBS_UNLOCK_MAILBOX <mailbox or *>")
		if err != nil {
			return err
		}
		ok, err := st.Unlock(a[0])
		if err != nil {
			return err
		}
		if ok {
			log.Printf("[mailbox.svc] Unlocked %s", a[0])
		}
		q.ok("%d", btoi(ok))

	case "BBS_MAILBOX_LOCKS":
		locks := st.Locks()
		q.ok("%d", len(locks))
		for _, l := range locks {
			fmt.Fprintf(q.w, "%s %d %s\n", l.Mailbox, l.Since, l.Reason)
		}

	case "METRICS":
		m := st.Metrics()
		q.ok("%d", len(m))
		q.w.WriteString(m)

	case "STATS":
		b, _ := json.MarshalIndent(s.report(false), "", "  ")
		b = append(b, '\n')
		q.ok("%d", len(b))
		q.w.Write(b)

	default:
		return boxBad("unknown command %q", cmd)
	}
	return nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
