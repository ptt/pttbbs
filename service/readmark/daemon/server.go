// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon serves the read marks on a UNIX socket, one request per
// connection, as the other services of the BBS:
//
//	LOAD <userid> <published>\n                  -> OK <n>\n + n bytes of boards
//	LOAD_BOARD <userid> <published> <bid>\n      -> OK <n>\n + the board (n 0: none)
//	UNREAD_BOARDS <userid> <published>\n         -> OK <n>\n + t0 u32, nboards u32,
//	                                                bits (LE; bit bid - 1 set: the
//	                                                last post of the board, as of
//	                                                t0, is unread)
//	IMPORT_BRC3 <userid> <published> <n>\n + n   -> OK 0\n (read records of brc.c,
//	                                                as a .brc3, merged)
//	METRICS\n                                    -> OK <n>\n + text
//	SAVE <userid> <published> <n> [nosync]\n + n  -> OK 0\n (merged per board)
//	SYNC\n                                       -> OK 0\n (after nosync saves)
//	DELETE <userid>\n                            -> OK 0\n
//	RENAME <from> <to>\n                         -> OK 0\n (an account renamed;
//	                                                what to had is dropped)
//	BACKUP [name]\n                              -> OK <n>\n + the directory of a
//	                                                Pebble checkpoint, under
//	                                                readmark.db/backup/
//	PING\n                                       -> OK 0\n
//
// Errors are "ERR <reason>\n". The boards are in the marks encoding.
package daemon

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"pttbbs/readmark/marks"
	"pttbbs/readmark/store"
)

const (
	maxPayload = 8 << 20
	ioTimeout  = 5 * time.Second
	// A checkpoint links the tables but copies the WAL and MANIFEST.
	backupTimeout = 5 * time.Minute
)

// SocketPath is where readmark.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "readmark.svc.sock")
}

type Server struct {
	store    *store.Store
	listener net.Listener
	wg       sync.WaitGroup
	Verbose  bool
	// LastPostTimes gives the time of the last post of each board (bid 1
	// first), from the SHM of the BBS.
	LastPostTimes func() []uint32
	stats         stats
	started       time.Time
}

func NewServer(st *store.Store) *Server {
	return &Server{store: st, started: time.Now(), stats: stats{m: map[string]*stat{}}}
}

// stats count the requests and their time, per command.
type stats struct {
	mu sync.Mutex
	m  map[string]*stat
}

type stat struct {
	n, lastN       int64
	total, lastSum time.Duration
	max, lastMax   time.Duration
	// Requests over 100ms and over 1s (mbbsd gives up at 1s).
	slow, lastSlow   int64
	stuck, lastStuck int64
	// The boards and bytes of requests that carry them (sizes counts those).
	sizes, lastSizes     int64
	boards, lastBoards   int64
	bytes, lastBytes     int64
	maxBytes, lastMaxB   int64
	maxBoards, lastMaxBd int64
}

func (st *stats) get(cmd string) *stat {
	c := st.m[cmd]
	if c == nil {
		c = &stat{}
		st.m[cmd] = c
	}
	return c
}

// Record counts a request done elsewhere (e.g. a .brc3 merged).
func (s *Server) Record(cmd string, d time.Duration, boards, bytes int) {
	s.stats.add(cmd, d)
	s.stats.size(cmd, boards, bytes)
}

// size counts the boards and bytes a request carried.
func (st *stats) size(cmd string, boards, bytes int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	c := st.get(cmd)
	c.sizes++
	c.lastSizes++
	c.boards += int64(boards)
	c.lastBoards += int64(boards)
	c.bytes += int64(bytes)
	c.lastBytes += int64(bytes)
	c.maxBytes = max(c.maxBytes, int64(bytes))
	c.lastMaxB = max(c.lastMaxB, int64(bytes))
	c.maxBoards = max(c.maxBoards, int64(boards))
	c.lastMaxBd = max(c.lastMaxBd, int64(boards))
}

func (st *stats) add(cmd string, d time.Duration) {
	st.mu.Lock()
	defer st.mu.Unlock()
	c := st.get(cmd)
	c.n++
	c.total += d
	c.max = max(c.max, d)
	c.lastN++
	c.lastSum += d
	c.lastMax = max(c.lastMax, d)
	if d > 100*time.Millisecond {
		c.slow++
		c.lastSlow++
	}
	if d > time.Second {
		c.stuck++
		c.lastStuck++
	}
}

// line sums up since the last call (since start if all), "" if nothing.
func (st *stats) line(all bool) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	cmds := make([]string, 0, len(st.m))
	for k := range st.m {
		cmds = append(cmds, k)
	}
	sort.Strings(cmds)
	var b strings.Builder
	for _, k := range cmds {
		c := st.m[k]
		n, sum, mx := c.lastN, c.lastSum, c.lastMax
		slow, stuck := c.lastSlow, c.lastStuck
		sz, bd, by, mby, mbd := c.lastSizes, c.lastBoards, c.lastBytes, c.lastMaxB, c.lastMaxBd
		if all {
			n, sum, mx = c.n, c.total, c.max
			slow, stuck = c.slow, c.stuck
			sz, bd, by, mby, mbd = c.sizes, c.boards, c.bytes, c.maxBytes, c.maxBoards
		} else {
			c.lastN, c.lastSum, c.lastMax = 0, 0, 0
			c.lastSlow, c.lastStuck = 0, 0
			c.lastSizes, c.lastBoards, c.lastBytes, c.lastMaxB, c.lastMaxBd = 0, 0, 0, 0, 0
		}
		if n == 0 {
			continue
		}
		fmt.Fprintf(&b, " %s=%d avg=%s max=%s", k, n,
			usec(sum/time.Duration(n)), usec(mx))
		if slow > 0 {
			fmt.Fprintf(&b, " >100ms=%d >1s=%d", slow, stuck)
		}
		if sz > 0 {
			fmt.Fprintf(&b, " (boards avg=%d max=%d, bytes avg=%d max=%d)", bd/sz, mbd, by/sz, mby)
		}
	}
	return b.String()
}

// usec formats d to the microsecond, as "us": the BBS shows Big5, not "\u00b5s".
func usec(d time.Duration) string {
	return strings.Replace(d.Round(time.Microsecond).String(), "\u00b5s", "us", 1)
}

// LogStats logs what was asked each period, until Stop.
func (s *Server) LogStats(period time.Duration) {
	t := time.NewTicker(period)
	defer t.Stop()
	for range t.C {
		if s.listener == nil {
			return
		}
		if l := s.stats.line(false); l != "" {
			log.Printf("[readmark.svc] stats %s:%s %s, %s", period, l, s.cacheLine(), memLine())
		}
	}
}

// cacheLine tells how the persons kept in memory serve (since start).
func (s *Server) cacheLine() string {
	n, bytes := s.store.CacheStats()
	return fmt.Sprintf("person cache: unread %d of %d, board %d of %d, %d persons %dMB",
		s.store.UnreadHits.Load(), s.store.UnreadCalls.Load(),
		s.store.BoardHits.Load(), s.store.BoardCalls.Load(), n, bytes>>20)
}

// memLine tells the memory of the process; the Pebble block cache is in rss
// but not in go.
func memLine() string {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	limit := "none"
	if l := debug.SetMemoryLimit(-1); l != math.MaxInt64 {
		limit = fmt.Sprintf("%dMB", l>>20)
	}
	return fmt.Sprintf("memory: rss %s, go %dMB (heap %dMB, goal %dMB, limit %s), %d GCs",
		rss(), m.Sys>>20, m.HeapAlloc>>20, m.NextGC>>20, limit, m.NumGC)
}

// rss is the resident size from /proc (Linux), "?" without it.
func rss() string {
	b, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return "?"
	}
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return "?"
	}
	pages, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil {
		return "?"
	}
	return fmt.Sprintf("%dMB", pages*int64(os.Getpagesize())>>20)
}

// IsSocketOccupied tells whether another instance is listening there.
func IsSocketOccupied(path string) bool {
	conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err == nil {
		conn.Close()
		return true
	}
	return false
}

// Listen starts listening at path.
func (s *Server) Listen(path string) error {
	if IsSocketOccupied(path) {
		return fmt.Errorf("another readmark.svc is listening on %s", path)
	}
	os.MkdirAll(filepath.Dir(path), 0755)
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	os.Chmod(path, 0660)
	s.listener = l
	return nil
}

// Serve accepts until Stop.
func (s *Server) Serve() error {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if strings.Contains(err.Error(), "use of closed network connection") {
				break
			}
			log.Printf("[readmark.svc] accept: %v", err)
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(conn)
		}()
	}
	s.wg.Wait()
	return nil
}

func (s *Server) Stop() {
	if s.listener != nil {
		addr := s.listener.Addr().String()
		s.listener.Close()
		os.Remove(addr)
	}
}

func reply(w io.Writer, payload []byte) {
	fmt.Fprintf(w, "OK %d\n", len(payload))
	w.Write(payload)
}

func replyErr(w io.Writer, reason string) {
	fmt.Fprintf(w, "ERR %s\n", reason)
}

func parsePublished(s string) (uint32, bool) {
	v, err := strconv.ParseUint(s, 10, 32)
	return uint32(v), err == nil
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(ioTimeout))
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return
	}
	f := strings.Fields(line)
	if len(f) == 0 {
		replyErr(conn, "bad_request")
		return
	}
	w := bufio.NewWriter(conn)
	defer w.Flush()
	start := time.Now()
	defer func() { s.stats.add(f[0], time.Since(start)) }()

	switch f[0] {
	case "PING":
		reply(w, nil)
	case "LOAD":
		if len(f) != 3 {
			replyErr(w, "bad_request")
			return
		}
		pub, ok := parsePublished(f[2])
		if !ok {
			replyErr(w, "bad_request")
			return
		}
		boards, err := s.store.Load(f[1], pub)
		if err != nil {
			log.Printf("[readmark.svc] LOAD %s: %v", f[1], err)
			replyErr(w, "couldnt_load")
			return
		}
		reply(w, marks.Encode(boards))
		if s.Verbose {
			log.Printf("[readmark.svc] LOAD %s: %d boards", f[1], len(boards))
		}
	case "LOAD_BOARD":
		if len(f) != 4 {
			replyErr(w, "bad_request")
			return
		}
		pub, ok := parsePublished(f[2])
		bid, ok2 := parsePublished(f[3])
		if !ok || !ok2 || bid == 0 {
			replyErr(w, "bad_request")
			return
		}
		b, err := s.store.LoadBoard(f[1], pub, bid)
		if err != nil {
			log.Printf("[readmark.svc] LOAD_BOARD %s %d: %v", f[1], bid, err)
			replyErr(w, "couldnt_load")
			return
		}
		var out []byte
		if b != nil {
			out = b.Append(nil)
		}
		reply(w, out)
	case "UNREAD_BOARDS":
		if len(f) != 3 {
			replyErr(w, "bad_request")
			return
		}
		pub, ok := parsePublished(f[2])
		if !ok || s.LastPostTimes == nil {
			replyErr(w, "bad_request")
			return
		}
		// t0 before the times: a post made meanwhile is the caller's.
		t0 := uint32(time.Now().Unix())
		t0, n, bits, err := s.store.Unread(f[1], pub, s.LastPostTimes(), t0)
		if err != nil {
			log.Printf("[readmark.svc] UNREAD_BOARDS %s: %v", f[1], err)
			replyErr(w, "couldnt_load")
			return
		}
		le := binary.LittleEndian
		out := le.AppendUint32(nil, t0)
		out = le.AppendUint32(out, uint32(n))
		reply(w, append(out, bits...))
	case "IMPORT_BRC3":
		if len(f) != 4 {
			replyErr(w, "bad_request")
			return
		}
		pub, ok := parsePublished(f[2])
		n, err := strconv.Atoi(f[3])
		if !ok || err != nil || n < 0 || n > maxPayload {
			replyErr(w, "bad_request")
			return
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			replyErr(w, "bad_request")
			return
		}
		nb, err := s.store.ImportBRC3(f[1], pub, buf)
		s.stats.size("IMPORT_BRC3", nb, n)
		if err != nil {
			log.Printf("[readmark.svc] IMPORT_BRC3 %s: %v", f[1], err)
			replyErr(w, "couldnt_save")
			return
		}
		reply(w, nil)
	case "METRICS":
		text := fmt.Sprintf("up %s\nsince start:%s\n%s\n%s\n\n%s",
			time.Since(s.started).Round(time.Second), s.stats.line(true),
			s.cacheLine(), memLine(), s.store.Metrics())
		reply(w, []byte(text))
	case "SAVE":
		nosync := len(f) == 5 && f[4] == "nosync"
		if len(f) != 4 && !nosync {
			replyErr(w, "bad_request")
			return
		}
		pub, ok := parsePublished(f[2])
		n, err := strconv.Atoi(f[3])
		if !ok || err != nil || n < 0 || n > maxPayload {
			replyErr(w, "bad_request")
			return
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			replyErr(w, "bad_request")
			return
		}
		boards, err := marks.Decode(buf)
		if err != nil {
			replyErr(w, "malformed")
			return
		}
		save := s.store.Save
		if nosync {
			save = s.store.Import
		}
		s.stats.size("SAVE", len(boards), n)
		if err := save(f[1], pub, boards); err != nil {
			log.Printf("[readmark.svc] SAVE %s: %v", f[1], err)
			replyErr(w, "couldnt_save")
			return
		}
		reply(w, nil)
		if s.Verbose {
			log.Printf("[readmark.svc] SAVE %s: %d boards", f[1], len(boards))
		}
	case "SYNC":
		if err := s.store.Sync(); err != nil {
			replyErr(w, "couldnt_save")
			return
		}
		reply(w, nil)
	case "DELETE":
		if len(f) != 2 {
			replyErr(w, "bad_request")
			return
		}
		if err := s.store.Delete(f[1]); err != nil {
			replyErr(w, "couldnt_delete")
			return
		}
		reply(w, nil)
	case "RENAME":
		if len(f) != 3 {
			replyErr(w, "bad_request")
			return
		}
		if err := s.store.Rename(f[1], f[2]); err != nil {
			replyErr(w, "couldnt_rename")
			return
		}
		reply(w, nil)
	case "BACKUP":
		if len(f) > 2 {
			replyErr(w, "bad_request")
			return
		}
		name := time.Now().Format("20060102-150405")
		if len(f) == 2 {
			name = f[1]
		}
		if strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
			replyErr(w, "bad_request")
			return
		}
		dest := filepath.Join(s.store.BackupDir(), name)
		if _, err := os.Stat(dest); err == nil {
			replyErr(w, "backup_exists")
			return
		}
		conn.SetDeadline(time.Now().Add(backupTimeout))
		if err := s.store.Checkpoint(dest); err != nil {
			log.Printf("[readmark.svc] BACKUP %s: %v", dest, err)
			replyErr(w, "couldnt_backup")
			return
		}
		log.Printf("[readmark.svc] backup in %s", dest)
		reply(w, []byte(dest))
	default:
		replyErr(w, "unknown_command")
	}
}
