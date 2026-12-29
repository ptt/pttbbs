// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package svcrpc

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"bof/lib/svcmsg"
)

const (
	defaultMaxRequest = 4 << 20
	idleTimeout       = 5 * time.Minute // a connection kept and not used
	ioTimeout         = 30 * time.Second
	refuseTimeout     = 500 * time.Millisecond
	slow              = 100 * time.Millisecond
)

// Server answers on a socket. Its settings are made before Listen.
type Server struct {
	Name string // of the service, e.g. "stash.svc"
	// Handle does a command other than PING and STATUS. It is called by
	// many goroutines.
	Handle func(cmd string, r *Request) (svcmsg.Msg, error)
	// Status, if any, gives more text, and more fields, for STATUS.
	Status func() (string, svcmsg.Msg)
	// Streams do the commands that keep a connection for themselves, which
	// is closed as they return. They end once the service stops, or Serve
	// would wait for them.
	Streams map[string]func(conn net.Conn, r *Request)
	// Invalid is the error of a request that cannot be read (BadRequest).
	Invalid    string
	MaxRequest int  // bytes (4 MiB)
	MaxConns   int  // at a time, more are told Overloaded (0: any)
	Verbose    bool // log each request

	wg       sync.WaitGroup
	mu       sync.Mutex
	listener net.Listener
	started  time.Time
	conns    map[net.Conn]bool // true: in a request
	stop     bool
	stats    map[string]*stat
}

type stat struct {
	n, slow    int64
	total, max time.Duration
}

// IsSocketOccupied tells whether another instance is listening there.
func IsSocketOccupied(path string) bool {
	conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err == nil {
		conn.Close()
	}
	return err == nil
}

func (s *Server) Listen(path string) error {
	if IsSocketOccupied(path) {
		return fmt.Errorf("another %s is listening on %s", s.Name, path)
	}
	os.MkdirAll(filepath.Dir(path), 0755)
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop {
		l.Close()
		return net.ErrClosed
	}
	s.listener = l
	s.started = time.Now()
	return os.Chmod(path, 0660)
}

// Serve accepts until Stop, then waits for the requests being served.
func (s *Server) Serve() {
	s.mu.Lock()
	l := s.listener
	s.mu.Unlock()
	for {
		conn, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				break
			}
			log.Printf("[%s] accept: %v", s.Name, err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if !s.add(conn) {
			conn.SetDeadline(time.Now().Add(refuseTimeout))
			word, out := s.reply(nil, &Error{Name: Overloaded})
			svcmsg.Write(conn, word, out)
			conn.Close()
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.serve(conn)
		}()
	}
	s.wg.Wait()
}

// ServeConn answers on conn until it ends, for tests.
func (s *Server) ServeConn(conn net.Conn) {
	if s.add(conn) {
		s.serve(conn)
	}
}

func (s *Server) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stop = true
	for c, busy := range s.conns {
		if !busy {
			c.Close()
		}
	}
	if s.listener != nil {
		s.listener.Close() // also removes the socket
	}
}

func (s *Server) add(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.MaxConns > 0 && len(s.conns) >= s.MaxConns {
		return false
	}
	if s.conns == nil {
		s.conns = map[net.Conn]bool{}
	}
	s.conns[c] = false
	return true
}

// setBusy marks a connection; false once stopping, when it should end.
func (s *Server) setBusy(c net.Conn, busy bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conns[c] = busy
	return !s.stop
}

func (s *Server) serve(conn net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		conn.Close()
	}()
	r := bufio.NewReader(conn)
	for s.setBusy(conn, false) {
		conn.SetDeadline(time.Now().Add(idleTimeout))
		if _, err := r.Peek(1); err != nil || !s.setBusy(conn, true) {
			return
		}
		conn.SetDeadline(time.Now().Add(ioTimeout))
		head, m, err := svcmsg.Read(r, cmp.Or(s.MaxRequest, defaultMaxRequest))
		if stream := s.Streams[head]; stream != nil && err == nil {
			conn.SetDeadline(time.Time{})
			stream(conn, &Request{Msg: m, invalid: s.invalid()})
			return
		}
		word, out := s.reply(nil, &Error{Name: s.invalid()})
		if err == nil {
			word, out = s.request(head, m)
		} else if err == svcmsg.ErrFrame {
			log.Printf("[%s] not a request: a client of another version?", s.Name)
		}
		conn.SetDeadline(time.Now().Add(ioTimeout))
		if werr := svcmsg.Write(conn, word, out); werr != nil || err == svcmsg.ErrFrame {
			return
		}
	}
}

func (s *Server) invalid() string { return cmp.Or(s.Invalid, BadRequest) }

func (s *Server) request(cmd string, m svcmsg.Msg) (string, svcmsg.Msg) {
	switch cmd {
	case "PING":
		return s.reply(nil, nil)
	case "STATUS":
		return s.reply(s.do(cmd, func() (svcmsg.Msg, error) { return s.status(), nil }))
	}
	start := time.Now()
	out, err := s.do(cmd, func() (svcmsg.Msg, error) {
		return s.Handle(cmd, &Request{Msg: m, invalid: s.invalid()})
	})
	took := time.Since(start)
	s.record(cmd, took)
	if err != nil && AsError(err).Name == ErrUnknownCommand.Name {
		log.Printf("[%s] unknown command %.64q", s.Name, cmd)
	} else if s.Verbose || err != nil && AsError(err).Name == Unknown {
		log.Printf("[%s] %s: %v, err=%v", s.Name, cmd, took.Round(time.Microsecond), err)
	}
	return s.reply(out, err)
}

func (s *Server) do(cmd string, f func() (svcmsg.Msg, error)) (out svcmsg.Msg, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("[%s] %s: panic: %v\n%s", s.Name, cmd, p, debug.Stack())
			out, err = nil, &Error{Name: Unknown}
		}
	}()
	return f()
}

func (s *Server) reply(out svcmsg.Msg, err error) (string, svcmsg.Msg) {
	if err == nil {
		return "OK", out
	}
	e := AsError(err)
	var m svcmsg.Msg
	m.Add("error", e.Name)
	if e.Message != "" {
		m.Add("message", e.Message)
	}
	return "ERR", m
}

func (s *Server) record(cmd string, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.stats[cmd]
	if c == nil {
		// Whatever is asked is not kept: names may be made up.
		if len(s.stats) >= 256 {
			return
		}
		if s.stats == nil {
			s.stats = map[string]*stat{}
		}
		c = &stat{}
		s.stats[cmd] = c
	}
	c.n++
	c.total += d
	c.max = max(c.max, d)
	if d > slow {
		c.slow++
	}
}

func (s *Server) status() (m svcmsg.Msg) {
	var text string
	var more svcmsg.Msg
	if s.Status != nil {
		text, more = s.Status()
	}
	m.Add("text", s.statsText()+text)
	return append(m, more...)
}

func (s *Server) statsText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "pid %d\nuptime %s\nconnections %d\n", os.Getpid(),
		time.Since(s.started).Round(time.Second), len(s.conns))
	names := make([]string, 0, len(s.stats))
	for k := range s.stats {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool { return s.stats[names[i]].total > s.stats[names[j]].total })
	for _, k := range names {
		c := s.stats[k]
		fmt.Fprintf(&b, "%-24s n=%d avg=%dus max=%dus >100ms=%d\n", k, c.n,
			(c.total / time.Duration(c.n)).Microseconds(), c.max.Microseconds(), c.slow)
	}
	return b.String()
}
