// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon serves the read marks by package svcrpc (../README.md has
// the commands).
package daemon

import (
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/readmark/marks"
	"bof/service/readmark/protocol"
	"bof/service/readmark/store"
)

const maxRequest = 8 << 20

// SocketPath is where readmark.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "readmark.svc.sock")
}

type Server struct {
	*svcrpc.Server
	store *store.Store
	// LastPostTimes gives the time of the last post of each board (bid 1
	// first), from the SHM of the BBS.
	LastPostTimes func() []uint32
	stats         stats
	stopped       chan struct{}
}

func NewServer(st *store.Store) *Server {
	s := &Server{store: st, stopped: make(chan struct{}), stats: stats{m: map[string]*stat{}}}
	s.Server = &svcrpc.Server{Name: "readmark.svc", MaxRequest: maxRequest, Handle: s.handle, Status: s.status}
	return s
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
	for {
		select {
		case <-s.stopped:
			return
		case <-t.C:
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

// Stop stops accepting; Serve then returns.
func (s *Server) Stop() {
	close(s.stopped)
	s.Server.Stop()
}

func (s *Server) status() (string, svcmsg.Msg) {
	return fmt.Sprintf("since start:%s\n%s\n%s\n\n%s", s.stats.line(true), s.cacheLine(), memLine(),
		s.store.Metrics()), nil
}

type command func(s *Server, r *svcrpc.Request) (svcmsg.Msg, error)

// person is the account a command is about; published_at is 0 if not known.
func person(r *svcrpc.Request) (name string, published uint32) {
	r.Need("name")
	return r.Word("name"), uint32(r.Uint("published_at", 32))
}

// failed logs what the store failed to do for a command and names the error.
func failed(name, what string, err error) error {
	log.Printf("[readmark.svc] %s: %v", what, err)
	return &svcrpc.Error{Name: name}
}

var commands = map[string]command{
	protocol.CmdBBSGetReadMarks: func(s *Server, r *svcrpc.Request) (m svcmsg.Msg, _ error) {
		name, pub := person(r)
		if err := r.Err(); err != nil {
			return nil, err
		}
		boards, err := s.store.Load(name, pub)
		if err != nil {
			return nil, failed("couldnt_load", "load "+name, err)
		}
		m.AddBytes("marks", marks.Encode(boards))
		return m, nil
	},
	protocol.CmdBBSGetBoardReadMarks: func(s *Server, r *svcrpc.Request) (m svcmsg.Msg, _ error) {
		name, pub := person(r)
		bid := uint32(r.ID("bbs_board_id", 32))
		if err := r.Err(); err != nil {
			return nil, err
		}
		b, err := s.store.LoadBoard(name, pub, bid)
		if err != nil {
			return nil, failed("couldnt_load", fmt.Sprintf("load %s %d", name, bid), err)
		}
		if b != nil {
			m.AddBytes("marks", b.Append(nil))
		}
		return m, nil
	},
	protocol.CmdBBSGetUnreadBoards: func(s *Server, r *svcrpc.Request) (m svcmsg.Msg, _ error) {
		name, pub := person(r)
		if err := r.Err(); err != nil {
			return nil, err
		}
		if s.LastPostTimes == nil {
			return nil, &svcrpc.Error{Name: "couldnt_load", Message: "no SHM"}
		}
		// t0 before the times: a post made meanwhile is the caller's.
		t0 := uint32(time.Now().Unix())
		t0, n, bits, err := s.store.Unread(name, pub, s.LastPostTimes(), t0)
		if err != nil {
			return nil, failed("couldnt_load", "unread boards of "+name, err)
		}
		m.AddInt("checked_at", int64(t0))
		m.AddInt("boards", int64(n))
		m.AddBytes("bits", bits)
		return m, nil
	},
	protocol.CmdBBSSaveReadMarks: func(s *Server, r *svcrpc.Request) (svcmsg.Msg, error) {
		name, pub := person(r)
		r.Need("marks")
		save := s.store.Save
		if r.Bool("nosync") {
			save = s.store.Import
		}
		buf, _ := r.Get("marks")
		if err := r.Err(); err != nil {
			return nil, err
		}
		boards, err := marks.Decode(buf)
		if err != nil {
			return nil, &svcrpc.Error{Name: "malformed"}
		}
		s.stats.size(protocol.CmdBBSSaveReadMarks, len(boards), len(buf))
		if err := save(name, pub, boards); err != nil {
			return nil, failed("couldnt_save", "save "+name, err)
		}
		return nil, nil
	},
	protocol.CmdBBSSync: func(s *Server, r *svcrpc.Request) (svcmsg.Msg, error) {
		if err := s.store.Sync(); err != nil {
			return nil, failed("couldnt_save", "sync", err)
		}
		return nil, nil
	},
	protocol.CmdBBSDeleteReadMarks: func(s *Server, r *svcrpc.Request) (svcmsg.Msg, error) {
		name, _ := person(r)
		if err := r.Err(); err != nil {
			return nil, err
		}
		if err := s.store.Delete(name); err != nil {
			return nil, failed("couldnt_delete", "delete "+name, err)
		}
		return nil, nil
	},
	protocol.CmdBBSRenameReadMarks: func(s *Server, r *svcrpc.Request) (svcmsg.Msg, error) {
		from, _ := person(r)
		r.Need("new_name")
		to := r.Word("new_name")
		if err := r.Err(); err != nil {
			return nil, err
		}
		if err := s.store.Rename(from, to); err != nil {
			return nil, failed("couldnt_rename", "rename "+from+" "+to, err)
		}
		return nil, nil
	},
	protocol.CmdBackup: func(s *Server, r *svcrpc.Request) (m svcmsg.Msg, _ error) {
		name := r.Raw("name")
		if name == "" {
			name = time.Now().Format("20060102-150405")
		}
		if strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
			r.Bad("name")
			return nil, r.Err()
		}
		dest := filepath.Join(s.store.BackupDir(), name)
		if _, err := os.Stat(dest); err == nil {
			return nil, &svcrpc.Error{Name: "backup_exists"}
		}
		if err := s.store.Checkpoint(dest); err != nil {
			return nil, failed("couldnt_backup", "backup "+dest, err)
		}
		log.Printf("[readmark.svc] backup in %s", dest)
		m.Add("path", dest)
		return m, nil
	},
}

func (s *Server) handle(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
	c := commands[cmd]
	if c == nil {
		return nil, svcrpc.ErrUnknownCommand
	}
	start := time.Now()
	defer func() { s.stats.add(cmd, time.Since(start)) }()
	return c(s, r)
}
