// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon serves gem.svc's commands on a UNIX socket (see package
// protocol for the format).
package daemon

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"bof-site/fhdr"
	"bof/lib/filecache"
	"bof/service/gem/convspec"
	"bof-site/service/gem/legacy"
	"bof/service/gem/protocol"
	"bof/service/gem/storage"
	"bof/lib/svcstats"
)

// oldDirTitle (Big5 "[舊目錄] ", storage.Text) heads the title of a directory that IMPORT
// attach adds, e.g. one of two directories of a board differing in case.
var oldDirTitle = []byte{'[', 0xc2, 0xc2, 0xa5, 0xd8, 0xbf, 0xfd, ']', ' '}

// Config of a Server.
type Config struct {
	BBSHome    string
	UnixSocket string
	DataDir    string // where BACKUP <name> writes (DataDir/backup/<name>)
	Workers    int    // readers per import
	Limits     func(board string) storage.Limits
	// LinkFile tells the file a link of root to target reads and writes,
	// if its board may link to it (config.LinkFile). May be nil.
	LinkFile func(root, target string) (string, bool)
	// Files keeps the contents GET_CACHED hands out. May be nil.
	Files *filecache.Cache
	// StatsLog gets a line of JSON of the counts of the commands and of
	// Files a day ("": none).
	StatsLog string
	// Codec converts what goes over the wire (the encodings of the BBS)
	// from and to the UTF-8 kept.
	Codec storage.Codec
}

// Server answers the commands of gem.svc.
type Server struct {
	cfg Config
	st  *storage.Store

	ln       net.Listener
	quit     chan struct{}
	wg       sync.WaitGroup
	runMu    sync.Mutex
	running  map[*request]time.Time // the commands running, since when
	connsMu  sync.Mutex
	conns    map[net.Conn]struct{}
	importMu sync.Mutex
	applyMu  sync.Mutex // one APPLY or DEDUPE at a time
	// homeDirs: BBSHOME and the old ones, for link targets (homes).
	homesOnce sync.Once
	homeDirs  []string
	imports   map[string]bool // lower(board)

	stats       *svcstats.Recorder
	cacheMu     sync.Mutex
	cacheGets   int64
	cacheInline int64
}

// New makes a Server on st.
func New(cfg Config, st *storage.Store) *Server {
	if cfg.Workers <= 0 {
		cfg.Workers = 8
	}
	return &Server{cfg: cfg, st: st, quit: make(chan struct{}), conns: map[net.Conn]struct{}{}, imports: map[string]bool{},
		running: map[*request]time.Time{}, stats: svcstats.New()}
}

// IsSocketOccupied tells whether a server answers on socketPath.
func IsSocketOccupied(socketPath string) bool {
	conn, err := net.DialTimeout("unix", socketPath, 100*time.Millisecond)
	if err == nil {
		conn.Close()
		return true
	}
	return false
}

// Start listens and serves in the background.
func (s *Server) Start() error {
	if IsSocketOccupied(s.cfg.UnixSocket) {
		return fmt.Errorf("unix socket %s is already served by another instance", s.cfg.UnixSocket)
	}
	os.Remove(s.cfg.UnixSocket)
	if err := os.MkdirAll(filepath.Dir(s.cfg.UnixSocket), 0755); err != nil {
		return err
	}
	ln, err := net.Listen("unix", s.cfg.UnixSocket)
	if err != nil {
		return err
	}
	_ = os.Chmod(s.cfg.UnixSocket, 0660)
	s.ln = ln
	s.wg.Add(1)
	go s.acceptLoop()
	if s.cfg.StatsLog != "" {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			svcstats.Daily(s.quit, s.writeReport)
		}()
	}
	log.Printf("[gem.svc] listening on %s", s.cfg.UnixSocket)
	// Neither util/initbbs nor gem.ctl import-all has run.
	if roots, err := s.st.Roots(); err == nil && len(roots) == 0 {
		log.Printf("[gem.svc] no gem area yet: run util/initbbs on a new site, or gem.ctl import-all to import man/ (docs/INSTALL.md)")
	}
	return nil
}

// Stop stops accepting, closes the connections and waits for the commands
// running (an import is cut at its next directory), telling which every
// 5 seconds.
func (s *Server) Stop() {
	close(s.quit)
	if s.ln != nil {
		s.ln.Close()
	}
	s.connsMu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.connsMu.Unlock()
	if r := s.Running(); r != "" {
		log.Printf("[gem.svc] stopping: waiting for %s", r)
	}
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			log.Printf("[gem.svc] stopping: still waiting for %s", s.Running())
		}
	}
}

// Running tells the commands running, longest first ("" if none).
func (s *Server) Running() string {
	type cmd struct {
		args string
		d    time.Duration
	}
	s.runMu.Lock()
	cmds := make([]cmd, 0, len(s.running))
	for q, t := range s.running {
		a := strings.Join(q.args, " ")
		if len(a) > 80 {
			a = a[:80] + "..."
		}
		cmds = append(cmds, cmd{a, time.Since(t)})
	}
	s.runMu.Unlock()
	if len(cmds) == 0 {
		return ""
	}
	sort.Slice(cmds, func(i, j int) bool { return cmds[i].d > cmds[j].d })
	out := make([]string, len(cmds))
	for i, c := range cmds {
		out[i] = fmt.Sprintf("%s (%v)", c.args, c.d.Round(time.Second))
	}
	return fmt.Sprintf("%d commands: %s", len(cmds), strings.Join(out, ", "))
}

func (s *Server) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.quit:
				return
			default:
			}
			log.Printf("[gem.svc] accept: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		s.connsMu.Lock()
		s.conns[conn] = struct{}{}
		s.connsMu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() {
				s.connsMu.Lock()
				delete(s.conns, conn)
				s.connsMu.Unlock()
				conn.Close()
			}()
			s.handle(conn)
		}()
	}
}

// logEscaped logs that what the request sent (its first words) had bytes
// that are not text, kept as escapes.
func (q *request) logEscaped(what string) {
	log.Printf("[gem.svc] %s: %s has bytes not text (kept as escapes)",
		strings.Join(q.args[:min(len(q.args), 4)], " "), what)
}

// content checks a content a client sent (UTF-8).
func (q *request) content(data []byte) ([]byte, error) {
	if !utf8.Valid(data) {
		return nil, storage.ErrEncoding
	}
	if fhdr.Escaped(string(data)) {
		q.logEscaped("content")
	}
	return data, nil
}

func escapeText(c storage.Codec, s string) string {
	out, _ := c.EscapeText([]byte(s))
	return out
}

type request struct {
	args []string
	r    *bufio.Reader
	w    *bufio.Writer
}

func (q *request) ok(format string, args ...any) {
	q.w.WriteString("OK")
	if format != "" {
		q.w.WriteString(" ")
		fmt.Fprintf(q.w, format, args...)
	}
	q.w.WriteString("\n")
}

func (q *request) fail(err error) {
	var se *storage.Error
	if errors.As(err, &se) {
		fmt.Fprintf(q.w, "ERR %s\n", oneLine(se.Error()))
		return
	}
	fmt.Fprintf(q.w, "ERR bbs_gem_internal %s\n", oneLine(err.Error()))
}

func oneLine(s string) string { return strings.ReplaceAll(s, "\n", " ") }

func (q *request) payload(n int) ([]byte, error) {
	if n < 0 || n > protocol.MaxPayload {
		return nil, &storage.Error{Code: "bbs_gem_bad_request", Detail: fmt.Sprintf("payload %d", n)}
	}
	b := make([]byte, n)
	_, err := io.ReadFull(q.r, b)
	return b, err
}

// meta reads a meta of n bytes (protocol.ReadMeta).
func (q *request) meta(n int) (storage.Meta, error) {
	if n < protocol.MetaFixed || n > protocol.MaxMeta {
		return storage.Meta{}, badRequest("meta %d", n)
	}
	b, err := q.payload(n)
	if err != nil {
		return storage.Meta{}, err
	}
	r := bytes.NewReader(b)
	m, err := protocol.ReadMeta(r)
	if err == nil && r.Len() != 0 {
		err = badRequest("meta %d: %d bytes left", n, r.Len())
	}
	if err == nil && (fhdr.Escaped(m.Owner) || fhdr.Escaped(m.Title) || fhdr.Escaped(m.Date)) {
		q.logEscaped("meta")
	}
	return m, err
}

func badRequest(format string, args ...any) error {
	return &storage.Error{Code: "bbs_gem_bad_request", Detail: fmt.Sprintf(format, args...)}
}

// need returns args[1:] when there are at least n of them.
func (q *request) need(n int, usage string) ([]string, error) {
	if len(q.args)-1 < n {
		return nil, badRequest("usage: %s", usage)
	}
	return q.args[1:], nil
}

func atoi(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, badRequest("not a number: %q", s)
	}
	return n, nil
}

// dir reads "<root> <path>"; a bare board name is the root of its area.
func dir(root, path string) (string, []string, error) {
	root = storage.NormalizeRoot(root)
	if !storage.ValidRoot(root) {
		return "", nil, badRequest("bad root %q", root)
	}
	p, err := storage.SplitPath(path)
	return root, p, err
}

// readDir is dir for reading: the trash of a root may be read too.
func readDir(root, path string) (string, []string, error) {
	root = storage.NormalizeRoot(root)
	if !storage.ValidReadRoot(root) {
		return "", nil, badRequest("bad root %q", root)
	}
	p, err := storage.SplitPath(path)
	return root, p, err
}

// readRef is ref for reading: an entry of the trash of a root too.
func readRef(a []string) (storage.Ref, error) {
	board, path, err := readDir(a[0], a[1])
	if err != nil {
		return storage.Ref{}, err
	}
	idx, err := atoi(a[2])
	if err != nil {
		return storage.Ref{}, err
	}
	return storage.Ref{Root: board, Path: path, Index: idx, Name: a[3]}, nil
}

// roleArg reads the optional role a[i] (default all).
func roleArg(a []string, i int) (storage.Role, error) {
	if len(a) <= i {
		return storage.RoleAll, nil
	}
	r, err := storage.ParseRole(a[i])
	if err != nil {
		return r, badRequest("%v", err)
	}
	return r, nil
}

// rootArg reads a root argument.
func rootArg(s string) (string, error) {
	r := storage.NormalizeRoot(s)
	if !storage.ValidRoot(r) {
		return "", badRequest("bad root %q", s)
	}
	return r, nil
}

// ensureTop makes the area of root when something is added at its top and
// it has none yet (as mbbsd made the directory of a mail folder on the
// first paste).
func (s *Server) ensureTop(root string, path []string) error {
	if len(path) == 0 {
		return s.st.EnsureRoot(root)
	}
	return nil
}

// ref reads "<root> <path> <index> <name>" from a.
func ref(a []string) (storage.Ref, error) {
	board, path, err := dir(a[0], a[1])
	if err != nil {
		return storage.Ref{}, err
	}
	idx, err := atoi(a[2])
	if err != nil {
		return storage.Ref{}, err
	}
	return storage.Ref{Root: board, Path: path, Index: idx, Name: a[3]}, nil
}

func (s *Server) handle(conn net.Conn) {
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	defer w.Flush()
	line, err := r.ReadString('\n')
	if err != nil {
		return
	}
	args := strings.Fields(strings.TrimRight(line, "\r\n"))
	if len(args) == 0 {
		return
	}
	q := &request{args: args, r: r, w: w}
	start := time.Now()
	s.runMu.Lock()
	s.running[q] = start
	s.runMu.Unlock()
	defer func() {
		s.runMu.Lock()
		delete(s.running, q)
		s.runMu.Unlock()
	}()
	err = s.dispatch(q)
	if err != nil {
		q.fail(err)
	}
	s.stats.Observe(strings.ToUpper(args[0]), time.Since(start), err != nil)
}

// lockedArgs are the write commands that a locked area refuses (see
// storage/lock.go), by the arguments that name areas.
var lockedArgs = map[string][]int{
	"ADD": {2}, "SET_HEADER": {1}, "PUT": {1}, "REMOVE": {1}, "REORDER": {1},
	"COPY": {5}, "MOVE": {1, 5}, "DELETE": {1}, "RESTORE": {1}, "EXPIRE": {1},
	"PURGE": {1}, "DELETE_ROOT": {1}, "RENAME_ROOT": {1, 2},
}

func (s *Server) checkLocked(cmd string, args []string) error {
	idx, ok := lockedArgs[cmd]
	if !ok || (cmd == "PURGE" && len(args) < 3) { // PURGE <days> skips them
		return nil
	}
	var roots []string
	for _, i := range idx {
		if i < len(args) {
			roots = append(roots, storage.NormalizeRoot(args[i]))
		}
	}
	return s.st.CheckUnlocked(roots...)
}

func (s *Server) dispatch(q *request) error {
	cmd := strings.ToUpper(q.args[0])
	if err := s.checkLocked(cmd, q.args); err != nil {
		return err
	}
	switch cmd {
	case "PING":
		q.w.WriteString("PONG\n")
		return nil

	case "ROOTS":
		// ROOTS -> OK <n>\n<root>\n...
		boards, err := s.st.Roots()
		if err != nil {
			return err
		}
		q.ok("%d", len(boards))
		for _, b := range boards {
			q.w.WriteString(b + "\n")
		}
		return nil

	case "STAT":
		// STAT <root> -> OK <files> <dirs> <links> <missing> <bytes> <depth> <nodes>
		a, err := q.need(1, "STAT <root>")
		if err != nil {
			return err
		}
		root, err := rootArg(a[0])
		if err != nil {
			return err
		}
		t, err := s.st.RootTotals(root)
		if err != nil {
			return err
		}
		q.ok("%d %d %d %d %d %d %d", t.Files, t.Dirs, t.Links, t.Missing, t.Bytes, t.Depth, t.Nodes())
		return nil

	case "QUOTA":
		// QUOTA <root> -> OK <nodes> <dirs> <bytes> <width> <depth> <copy> (0: none)
		a, err := q.need(1, "QUOTA <root>")
		if err != nil {
			return err
		}
		root, err := rootArg(a[0])
		if err != nil {
			return err
		}
		var l storage.Limits
		if s.cfg.Limits != nil {
			l = s.cfg.Limits(root)
		}
		q.ok("%d %d %d %d %d %d", l.Nodes, l.Dirs, l.Bytes, l.Width, l.Depth, l.Copy)
		return nil

	case "LIST":
		// LIST <root> <path> [<offset> [<limit> [<role>]]]
		//   -> OK <count> <n> <files> <dirs> <links> <missing> <bytes> <depth>\n
		//      then n records from offset (count: entries in the directory).
		a, err := q.need(2, "LIST <root> <path> [<offset> [<limit> [<role>]]]")
		if err != nil {
			return err
		}
		board, path, err := readDir(a[0], a[1])
		if err != nil {
			return err
		}
		offset, limit := 0, -1
		if len(a) > 2 {
			if offset, err = atoi(a[2]); err != nil {
				return err
			}
		}
		if len(a) > 3 {
			if limit, err = atoi(a[3]); err != nil {
				return err
			}
		}
		role, err := roleArg(a, 4)
		if err != nil {
			return err
		}
		var l *storage.Listing
		var infos []storage.TrashInfo
		if root, ok := storage.SplitTrashRoot(board); ok && len(path) == 0 && role == storage.RoleAll {
			l, infos, err = s.st.Trash(root)
		} else {
			l, err = s.st.ListAs(board, path, role)
		}
		if err != nil {
			return err
		}
		ents := l.Entries
		offset = max(0, min(offset, len(ents)))
		ents = ents[offset:]
		if limit >= 0 && limit < len(ents) {
			ents = ents[:limit]
		}
		t := l.Totals
		q.ok("%d %d %d %d %d %d %d %d", len(l.Entries), len(ents), t.Files, t.Dirs, t.Links, t.Missing, t.Bytes, t.Depth)
		buf := make([]byte, 0, 256)
		for i := range ents {
			rec := s.record(board, path, &ents[i])
			// The top of a trash: who deleted each entry, and when, in
			// place of its owner and time (see TRASH for the rest).
			if infos != nil {
				ti := &infos[offset+i]
				rec.Meta.Owner = ti.By
				rec.Mtime = ti.At
			}
			q.w.Write(rec.Append(buf[:0]))
		}
		return nil

	case "ENTRY":
		// ENTRY <root> <path> <index> <name> [<role>]
		//   -> OK <index> <target_bytes>\n<record><link target>
		a, err := q.need(4, "ENTRY <root> <path> <index> <name> [<role>]")
		if err != nil {
			return err
		}
		rf, err := readRef(a)
		if err != nil {
			return err
		}
		role, err := roleArg(a, 4)
		if err != nil {
			return err
		}
		e, i, err := s.st.StatAs(rf.Root, rf.Path, rf.Index, rf.Name, role)
		if err != nil {
			return err
		}
		q.ok("%d %d", i, len(e.Target))
		rec := s.record(rf.Root, rf.Path, &e)
		q.w.Write(rec.Append(nil))
		q.w.WriteString(e.Target)
		return nil

	case "GET":
		// GET <root> <path> <index> <name> [<role>] -> OK <bytes> <mtime>\n<content>
		a, err := q.need(4, "GET <root> <path> <index> <name> [<role>]")
		if err != nil {
			return err
		}
		rf, err := readRef(a)
		if err != nil {
			return err
		}
		role, err := roleArg(a, 4)
		if err != nil {
			return err
		}
		if data, mtime, ok, err := s.readLink(rf, role); ok || err != nil {
			if err != nil {
				return err
			}
			data, _ = s.cfg.Codec.EscapeContent(data)
			q.ok("%d %d", len(data), mtime)
			q.w.Write(data)
			return nil
		}
		data, e, err := s.st.ReadFileAs(rf.Root, rf.Path, rf.Index, rf.Name, role)
		if err != nil {
			return err
		}
		q.ok("%d %d", len(data), e.Mtime)
		q.w.Write(data)
		return nil

	case "GET_CACHED":
		// GET_CACHED <root> <path> <index> <name> [<role>]
		//   -> OK <bytes> <mtime> <file>, the content in <file> (absolute,
		//   shared: not to change or remove), or as GET with <file> "-"
		//   (links, no cache).
		a, err := q.need(4, "GET_CACHED <root> <path> <index> <name> [<role>]")
		if err != nil {
			return err
		}
		rf, err := readRef(a)
		if err != nil {
			return err
		}
		role, err := roleArg(a, 4)
		if err != nil {
			return err
		}
		return s.getCached(q, rf, role)

	case "ADD":
		// ADD <file|dir> <root> <path> <pos> <meta bytes> <bytes>\n<meta><content>
		// (no links, see RESOLVE_LINKS)
		//   -> OK <index>\n<record>. An empty name in the meta is made up.
		a, err := q.need(6, "ADD <file|dir> <root> <path> <pos> <meta bytes> <bytes>")
		if err != nil {
			return err
		}
		board, path, err := dir(a[1], a[2])
		if err != nil {
			return err
		}
		pos, err := atoi(a[3])
		if err != nil {
			return err
		}
		mn, err := atoi(a[4])
		if err != nil {
			return err
		}
		n, err := atoi(a[5])
		if err != nil {
			return err
		}
		m, err := q.meta(mn)
		if err != nil {
			return err
		}
		data, err := q.payload(n)
		if err != nil {
			return err
		}
		if data, err = q.content(data); err != nil {
			return err
		}
		if err := s.ensureTop(board, path); err != nil {
			return err
		}
		var e storage.Entry
		var at int
		switch strings.ToLower(a[0]) {
		case "file":
			e, at, err = s.st.AddFile(board, path, pos, m, data)
		case "dir":
			e, at, err = s.st.AddDir(board, path, pos, m)
		default:
			return badRequest("kind %q", a[0])
		}
		if err != nil {
			return err
		}
		q.ok("%d", at)
		rec := protocol.FromEntry(&e)
		q.w.Write(rec.Append(nil))
		return nil

	case "SET_LINK":
		// SET_LINK <root> <path> <index> <name> <target> -> OK\n<record>
		// Makes the entry a link to target (relative to BBSHOME), which its
		// board must allow ([board] links); see links.go.
		a, err := q.need(5, "SET_LINK <root> <path> <index> <name> <target>")
		if err != nil {
			return err
		}
		rf, err := ref(a)
		if err != nil {
			return err
		}
		e, err := s.setLink(rf, a[4])
		if err != nil {
			return err
		}
		q.ok("")
		rec := s.record(rf.Root, rf.Path, &e)
		q.w.Write(rec.Append(nil))
		return nil

	case "SET_HEADER":
		// SET_HEADER <root> <path> <index> <name> <meta bytes>\n<meta> -> OK\n<record>
		a, err := q.need(5, "SET_HEADER <root> <path> <index> <name> <meta bytes>")
		if err != nil {
			return err
		}
		rf, err := ref(a)
		if err != nil {
			return err
		}
		mn, err := atoi(a[4])
		if err != nil {
			return err
		}
		sent, err := q.meta(mn)
		if err != nil {
			return err
		}
		e, err := s.st.SetHeader(rf, func(m *storage.Meta) error {
			m.SetFrom(&sent, s.cfg.Codec)
			return nil
		})
		if err != nil {
			return err
		}
		q.ok("")
		rec := protocol.FromEntry(&e)
		q.w.Write(rec.Append(nil))
		return nil

	case "PUT":
		// PUT <root> <path> <index> <name> <bytes>\n<content> -> OK
		a, err := q.need(5, "PUT <root> <path> <index> <name> <bytes>")
		if err != nil {
			return err
		}
		rf, err := ref(a)
		if err != nil {
			return err
		}
		n, err := atoi(a[4])
		if err != nil {
			return err
		}
		data, err := q.payload(n)
		if err != nil {
			return err
		}
		if data, err = q.content(data); err != nil {
			return err
		}
		if ok, err := s.writeLink(rf, s.cfg.Codec.EncodeContent(data)); ok || err != nil {
			if err != nil {
				return err
			}
			q.ok("")
			return nil
		}
		if _, err := s.st.PutFile(rf, data); err != nil {
			return err
		}
		q.ok("")
		return nil

	case "REMOVE":
		// REMOVE <root> <path> <index> <name> -> OK
		a, err := q.need(4, "REMOVE <root> <path> <index> <name>")
		if err != nil {
			return err
		}
		rf, err := ref(a)
		if err != nil {
			return err
		}
		if _, err := s.st.Remove(rf); err != nil {
			return err
		}
		q.ok("")
		return nil

	case "REORDER":
		// REORDER <root> <path> <index> <name> <to> -> OK <index>
		a, err := q.need(5, "REORDER <root> <path> <index> <name> <to>")
		if err != nil {
			return err
		}
		rf, err := ref(a)
		if err != nil {
			return err
		}
		to, err := atoi(a[4])
		if err != nil {
			return err
		}
		at, err := s.st.Reorder(rf, to)
		if err != nil {
			return err
		}
		q.ok("%d", at)
		return nil

	case "COPY", "MOVE":
		// COPY|MOVE <root> <path> <index> <name> <to_root> <to_path> <pos> <meta bytes>\n[<meta>]
		//   -> OK <index>\n<record>. COPY of a directory shares it (copy on
		//   write); meta bytes 0 keeps the fields of the source.
		a, err := q.need(8, cmd+" <root> <path> <index> <name> <to_root> <to_path> <pos> <meta bytes>")
		if err != nil {
			return err
		}
		// Copied out of a trash, not moved (RESTORE moves back).
		rf, err := readRef(a)
		if err != nil {
			return err
		}
		if _, trash := storage.SplitTrashRoot(rf.Root); trash && cmd == "MOVE" {
			return badRequest("MOVE out of %s: RESTORE it", rf.Root)
		}
		dboard, dpath, err := dir(a[4], a[5])
		if err != nil {
			return err
		}
		pos, err := atoi(a[6])
		if err != nil {
			return err
		}
		// The fields of the source, changed by the meta given (its name
		// too: empty makes one up).
		var update func(m *storage.Meta) error
		mn, err := atoi(a[7])
		if err != nil {
			return err
		}
		if mn != 0 {
			sent, err := q.meta(mn)
			if err != nil {
				return err
			}
			update = func(m *storage.Meta) error {
				m.SetFrom(&sent, s.cfg.Codec)
				m.Name = sent.Name
				return nil
			}
		}
		if err := s.ensureTop(dboard, dpath); err != nil {
			return err
		}
		var e storage.Entry
		var at int
		if cmd == "COPY" {
			// A link is never copied: what it reads is, if anything.
			src, _, serr := s.st.Stat(rf.Root, rf.Path, rf.Index, rf.Name)
			if serr == nil && src.Kind == storage.KindLink {
				data, _, isLink, lerr := s.readLink(rf, storage.RoleAll)
				if lerr != nil {
					return lerr
				}
				if !isLink {
					return &storage.Error{Code: storage.ErrNotFile.Code, Detail: "a link is not copied"}
				}
				m := src.Meta
				if update != nil {
					if err := update(&m); err != nil {
						return err
					}
				}
				// A file of BBSHOME: imported, as a file.
				data, _ = s.cfg.Codec.EscapeContent(data)
				e, at, err = s.st.AddFile(dboard, dpath, pos, m, data)
			} else {
				e, at, err = s.st.Copy(rf, dboard, dpath, pos, update)
			}
		} else {
			e, at, err = s.st.Move(rf, dboard, dpath, pos, update)
		}
		if err != nil {
			return err
		}
		q.ok("%d", at)
		rec := protocol.FromEntry(&e)
		q.w.Write(rec.Append(nil))
		return nil

	case "CREATE_ROOT":
		a, err := q.need(1, "CREATE_ROOT <root>")
		if err != nil {
			return err
		}
		root, err := rootArg(a[0])
		if err != nil {
			return err
		}
		if err := s.st.CreateRoot(root); err != nil {
			return err
		}
		q.ok("")
		return nil

	case "DELETE_ROOT":
		a, err := q.need(1, "DELETE_ROOT <root>")
		if err != nil {
			return err
		}
		root, err := rootArg(a[0])
		if err != nil {
			return err
		}
		if err := s.st.DeleteRoot(root); err != nil {
			return err
		}
		q.ok("")
		return nil

	case "RENAME_ROOT":
		a, err := q.need(2, "RENAME_ROOT <from> <to>")
		if err != nil {
			return err
		}
		from, err := rootArg(a[0])
		if err != nil {
			return err
		}
		to, err := rootArg(a[1])
		if err != nil {
			return err
		}
		if err := s.st.RenameRoot(from, to); err != nil {
			return err
		}
		q.ok("")
		return nil

	case "LOCK_ROOT":
		// LOCK_ROOT <root> <by> [reason...] -> OK
		a, err := q.need(2, "LOCK_ROOT <root> <by> [reason...]")
		if err != nil {
			return err
		}
		root, err := rootArg(a[0])
		if err != nil {
			return err
		}
		reason := strings.Join(a[2:], " ")
		if !utf8.ValidString(reason) {
			return storage.ErrEncoding
		}
		if err := s.st.LockRoot(root, a[1], reason); err != nil {
			return err
		}
		log.Printf("[gem.svc] %s locked by %s: %s", root, a[1], reason)
		q.ok("")
		return nil

	case "UNLOCK_ROOT":
		// UNLOCK_ROOT <root> -> OK <was locked: 0|1>
		a, err := q.need(1, "UNLOCK_ROOT <root>")
		if err != nil {
			return err
		}
		root, err := rootArg(a[0])
		if err != nil {
			return err
		}
		was, err := s.st.UnlockRoot(root)
		if err != nil {
			return err
		}
		if was {
			log.Printf("[gem.svc] %s unlocked", root)
			q.ok("1")
		} else {
			q.ok("0")
		}
		return nil

	case "LOCKS":
		// LOCKS -> OK <n>\n then n lines: <root> <by> <at>\t<reason>
		locks := s.st.RootLocks()
		q.ok("%d", len(locks))
		for _, l := range locks {
			fmt.Fprintf(q.w, "%s %s %d\t%s\n", l.Root, l.By, l.At, oneLine(l.Reason))
		}
		return nil

	case "IMPORT":
		// IMPORT <root> [replace|attach] [<dir>] -> OK <stats>
		// From its files (legacy.RootDir), or dir (absolute). attach adds
		// dir to the area as a directory titled oldDirTitle.
		a, err := q.need(1, "IMPORT <root> [replace|attach] [<dir>]")
		if err != nil {
			return err
		}
		root, err := rootArg(a[0])
		if err != nil {
			return err
		}
		opts := legacy.ImportOptions{BBSHome: s.cfg.BBSHome, Root: root, Workers: s.cfg.Workers, Stop: s.quit, Codec: s.cfg.Codec,
			Logf: func(f string, args ...any) { log.Printf("[gem.svc] import %s: "+f, append([]any{a[0]}, args...)...) }}
		attach := false
		for _, x := range a[1:] {
			switch {
			case x == "replace":
				opts.Replace = true
			case x == "attach":
				attach = true
			case filepath.IsAbs(x):
				opts.Dir = x
			default:
				return badRequest("IMPORT: %q", x)
			}
		}
		if attach {
			if opts.Dir == "" || opts.Replace {
				return badRequest("IMPORT attach needs a dir and no replace")
			}
			opts.Attach = &storage.Meta{Title: storage.Text(oldDirTitle) + escapeText(s.cfg.Codec, filepath.Base(opts.Dir))}
		}
		key := strings.ToLower(opts.Root)
		s.importMu.Lock()
		if s.imports[key] {
			s.importMu.Unlock()
			return &storage.Error{Code: "bbs_gem_import_running", Detail: opts.Root}
		}
		s.imports[key] = true
		s.importMu.Unlock()
		defer func() {
			s.importMu.Lock()
			delete(s.imports, key)
			s.importMu.Unlock()
		}()
		start := time.Now()
		stats, err := legacy.ImportRoot(s.st, opts)
		if err != nil {
			return err
		}
		log.Printf("[gem.svc] imported %s in %v: %v", opts.Root, time.Since(start), stats)
		q.ok("%d %s", time.Since(start).Milliseconds(), stats)
		return nil

	case "IMPORT_DIGEST":
		// IMPORT_DIGEST <board> [<dir>] -> OK <ms> total=.. added=.. existing=.. missing=.. errors=.. bytes=..
		a, err := q.need(1, "IMPORT_DIGEST <board> [<dir>]")
		if err != nil {
			return err
		}
		board := a[0]
		if _, name, ok := storage.SplitRoot(board); ok {
			board = name
		}
		root := "board:" + board
		if !storage.ValidRoot(root) {
			return badRequest("IMPORT_DIGEST: invalid board %q", a[0])
		}
		opts := legacy.ImportDigestOptions{
			BBSHome: s.cfg.BBSHome,
			Board:   board,
			Workers: s.cfg.Workers,
			Stop:    s.quit,
			Codec:   s.cfg.Codec,
			Logf: func(f string, args ...any) {
				log.Printf("[gem.svc] import-digest %s: "+f, append([]any{board}, args...)...)
			},
		}
		if len(a) >= 2 {
			if !filepath.IsAbs(a[1]) {
				return badRequest("IMPORT_DIGEST: %q", a[1])
			}
			opts.Dir = a[1]
		}
		key := strings.ToLower(root)
		s.importMu.Lock()
		if s.imports[key] {
			s.importMu.Unlock()
			return &storage.Error{Code: "bbs_gem_import_running", Detail: root}
		}
		s.imports[key] = true
		s.importMu.Unlock()
		defer func() {
			s.importMu.Lock()
			delete(s.imports, key)
			s.importMu.Unlock()
		}()
		start := time.Now()
		stats, err := legacy.ImportDigest(s.st, opts)
		if err != nil {
			return err
		}
		log.Printf("[gem.svc] imported digest %s in %v: %v", board, time.Since(start), stats)
		q.ok("%d %s", time.Since(start).Milliseconds(), stats)
		return nil

	case "EXPORT":
		// EXPORT <root> <dir> -> OK <stats>; dir absolute, new or empty.
		a, err := q.need(2, "EXPORT <root> <dir>")
		if err != nil {
			return err
		}
		root, err := rootArg(a[0])
		if err != nil {
			return err
		}
		if !filepath.IsAbs(a[1]) {
			return badRequest("EXPORT: %q is not absolute", a[1])
		}
		stats, err := legacy.ExportRoot(s.st, root, a[1], s.cfg.BBSHome, s.cfg.Codec)
		if err != nil {
			return err
		}
		q.ok("%s", stats)
		return nil

	case "VERIFY":
		// VERIFY [fix] -> OK <ok> <listings> <blobs> <entries> <stored_bytes> <pending> <n>\n<problem>...
		fix := len(q.args) > 1 && q.args[1] == "fix"
		if fix {
			s.importMu.Lock()
			running := len(s.imports)
			s.importMu.Unlock()
			// The listings of an import in progress are not reachable
			// yet: fixing would drop them.
			if running > 0 {
				return &storage.Error{Code: "bbs_gem_import_running", Detail: "VERIFY fix waits for the imports"}
			}
		}
		rep, err := s.st.Verify(fix)
		if err != nil {
			return err
		}
		okv := 0
		if rep.OK() {
			okv = 1
		}
		q.ok("%d %d %d %d %d %d %d", okv, rep.Listings, rep.Blobs, rep.Entries, rep.StoredBytes, rep.Pending, len(rep.Problems))
		for _, p := range rep.Problems {
			q.w.WriteString(oneLine(p) + "\n")
		}
		return nil

	case "DELETE":
		// DELETE <root> <path> <index> <name> <by> -> OK <name in the trash>
		// Moves the entry to the trash of its area (storage.Delete).
		a, err := q.need(5, "DELETE <root> <path> <index> <name> <by>")
		if err != nil {
			return err
		}
		rf, err := ref(a)
		if err != nil {
			return err
		}
		name, err := s.st.Delete(rf, a[4])
		if err != nil {
			return err
		}
		q.ok("%s", name)
		return nil

	case "TRASH":
		// TRASH <root> -> OK <n>\n then n lines:
		//   <name> <kind> <deleted at> <by> <index> <name it had> <path>\t<title>
		// (path "." for the top; the title in the memory encoding).
		a, err := q.need(1, "TRASH <root>")
		if err != nil {
			return err
		}
		root, err := rootArg(a[0])
		if err != nil {
			return err
		}
		l, infos, err := s.st.Trash(root)
		if err != nil {
			return err
		}
		q.ok("%d", len(l.Entries))
		for i := range l.Entries {
			e, ti := &l.Entries[i], &infos[i]
			by := ti.By
			if by == "" {
				by = "-"
			}
			fmt.Fprintf(q.w, "%s %s %d %s %d %s %s\t%s\n", e.Name(), e.Kind, ti.At, by, ti.Index,
				ti.Name, protocol.Path(ti.Path), oneLine(e.Meta.Title))
		}
		return nil

	case "TRASH_ENTRY":
		// TRASH_ENTRY <root> <name> -> OK <index> <deleted at> <by> <name it had>\n<path>\n
		a, err := q.need(2, "TRASH_ENTRY <root> <name>")
		if err != nil {
			return err
		}
		root, err := rootArg(a[0])
		if err != nil {
			return err
		}
		_, ti, err := s.st.TrashEntry(root, a[1])
		if err != nil {
			return err
		}
		by := ti.By
		if by == "" {
			by = "-"
		}
		q.ok("%d %d %s %s", ti.Index, ti.At, by, ti.Name)
		q.w.WriteString(protocol.Path(ti.Path) + "\n")
		return nil

	case "RESTORE":
		// RESTORE <root> <name in the trash> -> OK <index> <name>\n<path>\n
		// Back where it was (storage.Restore).
		a, err := q.need(2, "RESTORE <root> <name>")
		if err != nil {
			return err
		}
		root, err := rootArg(a[0])
		if err != nil {
			return err
		}
		r, err := s.st.Restore(root, a[1])
		if err != nil {
			return err
		}
		q.ok("%d %s", r.Index, r.Name)
		q.w.WriteString(protocol.Path(r.Path) + "\n")
		return nil

	case "EXPIRE":
		// EXPIRE <root> <path> <days> -> OK <n>: removes for good the
		// files of the directory older than days days (storage.Expire).
		a, err := q.need(3, "EXPIRE <root> <path> <days>")
		if err != nil {
			return err
		}
		board, path, err := dir(a[0], a[1])
		if err != nil {
			return err
		}
		days, err := atoi(a[2])
		if err != nil || days < 0 {
			return badRequest("EXPIRE: days %q", a[2])
		}
		n, err := s.st.Expire(board, path, time.Now().Add(-time.Duration(days)*24*time.Hour).Unix())
		if err != nil {
			return err
		}
		if n > 0 {
			log.Printf("[gem.svc] expired %d files of %s/%s older than %d days", n, board, protocol.Path(path), days)
		}
		q.ok("%d", n)
		return nil

	case "PURGE":
		// PURGE <days> -> OK <n>: removes for good what every trash has
		// had for more than days days. PURGE <root> <name>: one entry.
		a, err := q.need(1, "PURGE <days> | PURGE <root> <name>")
		if err != nil {
			return err
		}
		if len(a) >= 2 {
			root, err := rootArg(a[0])
			if err != nil {
				return err
			}
			if err := s.st.PurgeEntry(root, a[1]); err != nil {
				return err
			}
			q.ok("1")
			return nil
		}
		days, err := atoi(a[0])
		if err != nil || days < 0 {
			return badRequest("PURGE: days %q", a[0])
		}
		n, err := s.st.Purge(time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix())
		if err != nil {
			return err
		}
		log.Printf("[gem.svc] purged %d deleted entries older than %d days", n, days)
		q.ok("%d", n)
		return nil

	case "PRUNE_MISSING":
		// PRUNE_MISSING <root|*> <by> [dry] -> OK <n>\n<entry>...: moves the
		// missing entries (broken links) of root, or of every area, to the
		// trash; dry lists them only.
		a, err := q.need(2, "PRUNE_MISSING <root|*> <by> [dry]")
		if err != nil {
			return err
		}
		dry := len(a) > 2 && a[2] == "dry"
		roots := []string{a[0]}
		if a[0] == "*" {
			if roots, err = s.st.Roots(); err != nil {
				return err
			}
		} else if roots[0], err = rootArg(a[0]); err != nil {
			return err
		}
		var refs []storage.Ref
		for _, root := range roots {
			var rs []storage.Ref
			if dry {
				rs, err = s.st.Missing(root)
			} else {
				rs, err = s.st.PruneMissing(root, a[1])
			}
			refs = append(refs, rs...)
			if err != nil {
				return err
			}
		}
		if !dry {
			log.Printf("[gem.svc] %s moved %d missing entries to the trash", a[1], len(refs))
		}
		q.ok("%d", len(refs))
		for _, r := range refs {
			// Records with no name (empty in .DIR) by their number.
			if r.Name == "" {
				r.Name = fmt.Sprintf("#%d", r.Index+1)
			}
			q.w.WriteString(oneLine(r.String()) + "\n")
		}
		return nil

	case "RESOLVE_LINKS":
		// RESOLVE_LINKS [<old BBSHOME>...]
		//   -> OK <dirs> <files> <indexes> <broken> <loops> <n>\n<problem>...
		// Follows absolute targets under BBSHOME or an old BBSHOME
		// (default legacy.DefaultOldHomes).
		olds := legacy.DefaultOldHomes
		if len(q.args) > 1 {
			olds = q.args[1:]
			for _, o := range olds {
				if !filepath.IsAbs(o) {
					return badRequest("RESOLVE_LINKS: %q is not absolute", o)
				}
			}
		}
		s.importMu.Lock()
		running := len(s.imports)
		s.importMu.Unlock()
		// Links to an area being imported would point nowhere yet.
		if running > 0 {
			return &storage.Error{Code: "bbs_gem_import_running", Detail: "RESOLVE_LINKS waits for the imports"}
		}
		var problems []string
		start := time.Now()
		stats, err := legacy.ResolveLinks(s.st, s.cfg.BBSHome, olds, s.keepLink, func(f string, args ...any) {
			p := fmt.Sprintf(f, args...)
			log.Printf("[gem.svc] resolve links: %s", p)
			problems = append(problems, p)
		})
		if err != nil {
			return err
		}
		log.Printf("[gem.svc] resolved links in %v: %+v", time.Since(start), stats)
		q.ok("%d %d %d %d %d %d", stats.Dirs, stats.Files, stats.Indexes, stats.Broken, stats.Loops, len(problems))
		for _, p := range problems {
			q.w.WriteString(oneLine(p) + "\n")
		}
		return nil

	case "RENDER":
		// RENDER <root> <path> [<role>] -> OK <bytes>\n<.DIR>: the .DIR of
		// the directory, made from the fields kept (memory encoding).
		a, err := q.need(2, "RENDER <root> <path> [<role>]")
		if err != nil {
			return err
		}
		board, path, err := readDir(a[0], a[1])
		if err != nil {
			return err
		}
		role, err := roleArg(a, 2)
		if err != nil {
			return err
		}
		l, err := s.st.ListAs(board, path, role)
		if err != nil {
			return err
		}
		data := storage.RenderDIR(l.Entries, s.cfg.Codec)
		q.ok("%d", len(data))
		q.w.Write(data)
		return nil

	case "INDEX":
		// INDEX <root> -> OK <bytes>\n<text>: the table of contents of the
		// area, as util/mandex wrote it to .index.
		a, err := q.need(1, "INDEX <root>")
		if err != nil {
			return err
		}
		root := storage.NormalizeRoot(a[0])
		if !storage.ValidReadRoot(root) {
			return badRequest("bad root %q", a[0])
		}
		if err != nil {
			return err
		}
		text, err := legacy.Index(s.st, root)
		if err != nil {
			return err
		}
		text = s.cfg.Codec.EncodeContent(text)
		q.ok("%d", len(text))
		q.w.Write(text)
		return nil

	case "METRICS":
		// METRICS -> OK <bytes>\n<text>: Pebble's metrics (levels,
		// compactions, write amplification, caches).
		text := s.st.Metrics()
		q.ok("%d", len(text))
		q.w.WriteString(text)
		return nil

	case "STATS":
		// STATS -> OK <bytes>\n<JSON>: the counts of the commands and of
		// the file cache since the last line of the stats log (report).
		b, _ := json.MarshalIndent(s.report(false), "", "  ")
		b = append(b, '\n')
		q.ok("%d", len(b))
		q.w.Write(b)
		return nil

	case "PENDING":
		// PENDING -> OK <listings waiting to be freed>
		n, err := s.st.Pending()
		if err != nil {
			return err
		}
		q.ok("%d", n)
		return nil

	case "APPLY":
		// APPLY <patch dir> [pause=<duration>] [max=<entries>] [workers=<n>] -> OK <stats>
		// A patch of gem.ctl convert-plan, applied area by area while
		// serving (storage.ApplyPatchByRoot); the log tells how far it is.
		if len(q.args) < 2 {
			return badRequest("APPLY <patch dir> [pause=<duration>] [max=<entries>] [workers=<n>]")
		}
		a := q.args[1:]
		o := storage.ByRootOptions{}
		for _, x := range a[1:] {
			k, v, _ := strings.Cut(x, "=")
			switch k {
			case "pause":
				d, err := time.ParseDuration(v)
				if err != nil {
					return badRequest("APPLY: %q", x)
				}
				o.Pause = d
			case "max":
				n, err := strconv.Atoi(v)
				if err != nil {
					return badRequest("APPLY: %q", x)
				}
				o.MaxNodes = n
			case "workers":
				n, err := strconv.Atoi(v)
				if err != nil {
					return badRequest("APPLY: %q", x)
				}
				o.Workers = n
			default:
				return badRequest("APPLY: %q", x)
			}
		}
		if !filepath.IsAbs(a[0]) {
			return badRequest("APPLY: %q is not absolute", a[0])
		}
		s.importMu.Lock()
		running := len(s.imports)
		s.importMu.Unlock()
		if running > 0 {
			return &storage.Error{Code: "bbs_gem_import_running", Detail: "APPLY waits for the imports"}
		}
		if !s.applyMu.TryLock() {
			return &storage.Error{Code: "bbs_gem_apply_running", Detail: "one APPLY at a time"}
		}
		defer s.applyMu.Unlock()
		st, err := applyOnline(s.st, a[0], o)
		if err != nil {
			return err
		}
		q.ok("%s", oneLine(st))
		return nil

	case "DEDUPE":
		// DEDUPE [dry] [batch=<n>] [pause=<duration>] -> OK <stats>
		// Merges the directories alike (storage.DedupeDirs).
		o := storage.DedupeOptions{Progress: func(msg string) { log.Printf("[gem.svc] dedupe: %s", msg) }}
		for _, x := range q.args[1:] {
			k, v, _ := strings.Cut(x, "=")
			switch k {
			case "dry":
				o.DryRun = true
			case "batch":
				n, err := strconv.Atoi(v)
				if err != nil {
					return badRequest("DEDUPE: %q", x)
				}
				o.Batch = n
			case "pause":
				d, err := time.ParseDuration(v)
				if err != nil {
					return badRequest("DEDUPE: %q", x)
				}
				o.Pause = d
			default:
				return badRequest("DEDUPE: %q", x)
			}
		}
		s.importMu.Lock()
		running := len(s.imports)
		s.importMu.Unlock()
		if running > 0 {
			return &storage.Error{Code: "bbs_gem_import_running", Detail: "DEDUPE waits for the imports"}
		}
		if !s.applyMu.TryLock() {
			return &storage.Error{Code: "bbs_gem_apply_running", Detail: "one APPLY or DEDUPE at a time"}
		}
		defer s.applyMu.Unlock()
		st, err := s.st.DedupeDirs(o)
		if err != nil {
			log.Printf("[gem.svc] dedupe: failed: %v (%s)", err, st)
			return err
		}
		q.ok("%s", st)
		return nil

	case "COMPACT":
		// COMPACT [index|contents] -> OK <seconds>
		which := ""
		if len(q.args) > 1 {
			which = q.args[1]
		}
		if which != "" && which != "index" && which != "contents" {
			return badRequest("COMPACT [index|contents]")
		}
		start := time.Now()
		if err := s.st.Compact(which); err != nil {
			return err
		}
		q.ok("%d", int(time.Since(start).Seconds()))
		return nil

	case "BACKUP":
		// BACKUP [<name> | <absolute path>] -> OK <dir>
		// A Pebble checkpoint: DataDir/backup/<name> (default: the time).
		dest := time.Now().Format("20060102-150405")
		if len(q.args) > 1 {
			dest = q.args[1]
		}
		if !filepath.IsAbs(dest) {
			if strings.ContainsAny(dest, "/\\") || dest == "." || dest == ".." {
				return badRequest("BACKUP: %q", dest)
			}
			dest = filepath.Join(s.cfg.DataDir, "backup", dest)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return err
		}
		if err := s.st.Checkpoint(dest); err != nil {
			return err
		}
		q.ok("%s", dest)
		return nil
	}
	return badRequest("unknown command %s", cmd)
}

// applyTries is how often APPLY starts again when written meanwhile.
const applyTries = 10

// applyOnline applies the patch in dir to st area by area, converting the
// contents made after the plan as the patch says.
func applyOnline(st *storage.Store, dir string, o storage.ByRootOptions) (string, error) {
	pt, err := storage.OpenPatch(dir, true)
	if err != nil {
		return "", err
	}
	defer pt.Close()
	args, err := pt.Spec()
	if err != nil {
		return "", err
	}
	spec, err := convspec.Parse(args)
	if err != nil {
		return "", err
	}
	sel, fn, ext, n, err := spec.Build(st)
	if err != nil {
		return "", err
	}
	if ext != nil {
		defer ext.Close()
	}
	logf := func(msg string) { log.Printf("[gem.svc] apply %s: %s", dir, msg) }
	o.Tries, o.Progress = applyTries, logf
	stats, err := storage.ApplyPatchByRoot(st, pt, sel, fn, o)
	if err != nil {
		// The client may be gone (it waits for hours): the log tells.
		logf(fmt.Sprintf("failed: %v (%s)", err, stats))
		return "", err
	}
	logf(fmt.Sprintf("done: %s; made after the plan: %s", stats, n))
	return fmt.Sprintf("%s; made after the plan: %s", stats, n), nil
}
