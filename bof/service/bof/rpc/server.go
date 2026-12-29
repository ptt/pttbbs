// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package rpc is the protocol of bof.svc: messages of package svcmsg over
// a UNIX domain socket, any number of them on a connection, one after
// another. Texts are UTF-8.
//
// A request is a command with the fields "user", the userid of who asks,
// "from", the address they are at, and those of the command, which are in
// the file of its flow. The reply is OK with what came of it, or ERR with
// "error", a name, and maybe "message", why, for the user. PING and STATUS
// take no fields; STATUS gives a "text".
package rpc

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bof/service/bof/flow"
	"bof/lib/svcmsg"
)

const (
	maxRequest  = 4 << 20
	idleTimeout = 5 * time.Minute // a connection kept and not used
	ioTimeout   = 30 * time.Second
)

// SocketPath is where bof.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "bof.svc.sock")
}

// request is a command as it came. The first field that is not what it
// should be is kept in err.
type request struct {
	flow.Actor
	svcmsg.Msg
	err error
}

// Int is a number; 0 if it is not there.
func (r *request) Int(key string) int64 {
	v, ok := r.Get(key)
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(string(v), 10, 64)
	if err != nil {
		r.bad(key)
	}
	return n
}

// ID is a number that must be there, of at most so many bits.
func (r *request) ID(key string, bits int) int64 {
	v, _ := r.Get(key)
	n, err := strconv.ParseInt(string(v), 10, bits)
	if err != nil || n <= 0 {
		r.bad(key)
	}
	return n
}

// Bool is 1, or 0 or not there.
func (r *request) Bool(key string) bool {
	n := r.Int(key)
	if n != 0 && n != 1 {
		r.bad(key)
	}
	return n == 1
}

func (r *request) bad(key string) {
	if r.err == nil {
		r.err = &flow.Error{Name: flow.ErrInvalid.Name, Message: key}
	}
}

// A command reads its fields, checks r.err, and gives those of the reply.
type command func(f *flow.Flows, r *request) (svcmsg.Msg, error)

var commands = map[string]command{}

// register adds the commands of a flow.
func register(cmds map[string]command) {
	for k, c := range cmds {
		commands[k] = c
	}
}

type stat struct {
	n          int64
	total, max time.Duration
}

type Server struct {
	Flows    *flow.Flows
	Verbose  bool
	listener net.Listener
	started  time.Time

	wg    sync.WaitGroup
	mu    sync.Mutex
	conns map[net.Conn]bool // true: in a request
	stop  bool
	stats map[string]*stat
}

func New(f *flow.Flows) *Server {
	return &Server{Flows: f, started: time.Now(),
		conns: map[net.Conn]bool{}, stats: map[string]*stat{}}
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
		return fmt.Errorf("another bof.svc is listening on %s", path)
	}
	os.MkdirAll(filepath.Dir(path), 0755)
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	s.listener = l
	return os.Chmod(path, 0660)
}

// Serve accepts until Stop, then waits for the requests being served.
func (s *Server) Serve() error {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				break
			}
			log.Printf("[bof.svc] accept: %v", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.serve(conn)
		}()
	}
	s.wg.Wait()
	return nil
}

func (s *Server) Stop() {
	s.mu.Lock()
	s.stop = true
	for c, busy := range s.conns {
		if !busy {
			c.Close()
		}
	}
	s.mu.Unlock()
	if s.listener != nil {
		s.listener.Close() // also removes the socket
	}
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
		head, m, err := svcmsg.Read(r, maxRequest)
		out := reply(nil, flow.ErrInvalid)
		if err == nil {
			out = s.request(head, m)
		}
		conn.SetDeadline(time.Now().Add(ioTimeout))
		if _, werr := conn.Write(out); werr != nil || err == svcmsg.ErrFrame {
			return
		}
	}
}

func (s *Server) request(name string, m svcmsg.Msg) []byte {
	switch name {
	case "PING":
		return reply(nil, nil)
	case "STATUS":
		var out svcmsg.Msg
		out.Add("text", s.status())
		return reply(out, nil)
	}
	c, ok := commands[name]
	r := &request{Actor: flow.Actor{Name: m.Text("user"), From: m.Text("from")}, Msg: m}
	if !ok || r.Name == "" {
		return reply(nil, flow.ErrInvalid)
	}
	start := time.Now()
	out, err := s.do(name, c, r)
	took := time.Since(start)
	s.record(name, took)
	if s.Verbose || err != nil {
		log.Printf("[bof.svc] %s by %s: %v, err=%v", name, r.Name, took.Round(time.Microsecond), err)
	}
	return reply(out, err)
}

func (s *Server) do(name string, c command, r *request) (out svcmsg.Msg, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("[bof.svc] %s: panic: %v\n%s", name, p, debug.Stack())
			out, err = nil, &flow.Error{Name: "unknown"}
		}
	}()
	return c(s.Flows, r)
}

func reply(out svcmsg.Msg, err error) []byte {
	if err == nil {
		return svcmsg.Encode("OK", out)
	}
	e := flow.AsError(err)
	name, why := e.Name, e.Message
	if name == "" || strings.ContainsAny(name, " \n") {
		name, why = "unknown", ""
	}
	if strings.HasSuffix(name, "_unavailable") {
		why = "" // it is about the site
	}
	var m svcmsg.Msg
	m.Add("error", name)
	if why != "" {
		m.Add("message", why)
	}
	return svcmsg.Encode("ERR", m)
}

func (s *Server) record(name string, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.stats[name]
	if c == nil {
		c = &stat{}
		s.stats[name] = c
	}
	c.n++
	c.total += d
	c.max = max(c.max, d)
}

func (s *Server) status() string {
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
		fmt.Fprintf(&b, "%-24s n=%d avg=%dus max=%dus\n", k, c.n,
			(c.total / time.Duration(c.n)).Microseconds(), c.max.Microseconds())
	}
	return b.String()
}
