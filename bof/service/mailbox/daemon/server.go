// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon is mailbox.svc: it serves the mailboxes (CONFIG_MAILBOX),
// by package svcrpc (see ../README.md for the commands).
package daemon

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"bof/lib/filecache"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/svcstats"
	"bof/lib/svctext"
	"bof/service/mailbox/store"
)

const (
	// MaxMailSize is the largest content taken (as mailer.svc takes).
	MaxMailSize = 32 << 20

	maxConns       = 512 // every mbbsd session
	maxRequest     = 2 * MaxMailSize
	maxDeleteNames = 100000
	maxOwnerBytes  = 256
	maxTitleBytes  = 1024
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
	// Files keeps the contents BBS_GET_CACHED_PRIVATE_MESSAGE hands out. May
	// be nil.
	Files *filecache.Cache
}

// Server serves a Store on a socket.
type Server struct {
	cfg   Config
	bbs   Users
	rpc   *svcrpc.Server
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
	s := &Server{cfg: cfg, bbs: users, stop: make(chan struct{}), stats: svcstats.New()}
	s.rpc = &svcrpc.Server{Name: "mailbox.svc", Invalid: store.ErrBadRequest.Code,
		MaxRequest: maxRequest, MaxConns: maxConns, Handle: s.handle,
		Status: func() (string, svcmsg.Msg) { return "\n" + cfg.Store.Metrics(), nil }}
	return s, nil
}

// SocketPath is the socket of mailbox.svc under BBSHOME.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "mailbox.svc.sock")
}

// Start serves until SIGINT or SIGTERM.
func (s *Server) Start() error {
	if err := s.rpc.Listen(s.cfg.Socket); err != nil {
		return err
	}
	log.Printf("[mailbox.svc] Listening on %s", s.cfg.Socket)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		log.Printf("[mailbox.svc] Shutting down...")
		s.Stop()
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
	s.rpc.Serve()
	<-logged
	return nil
}

// Stop ends Start, once.
func (s *Server) Stop() {
	close(s.stop)
	s.rpc.Stop()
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

func boxBad(format string, args ...any) error {
	return &store.Error{Code: store.ErrBadRequest.Code, Detail: fmt.Sprintf(format, args...)}
}

// sentTexts is what CREATE and EDIT send.
type sentTexts struct {
	modes       uint16
	money       uint32
	owner, name string
	content     []byte // nil if not sent
}

func readTexts(cmd string, r *svcrpc.Request) (*sentTexts, error) {
	t := &sentTexts{modes: uint16(r.Uint("bbs_modes", 16)), money: uint32(r.Uint("bbs_money", 32)),
		owner: r.Raw("bbs_owner"), name: r.Raw("name")}
	if v, ok := r.Get("content"); ok {
		t.content = append([]byte{}, v...)
	}
	if len(t.owner) > maxOwnerBytes || len(t.name) > maxTitleBytes {
		return nil, boxBad("owner or title too long")
	}
	if len(t.content) > MaxMailSize {
		return nil, &store.Error{Code: store.ErrInvalidBody.Code, Detail: fmt.Sprintf("%d bytes", len(t.content))}
	}
	for _, f := range []struct{ key, v string }{{"owner", t.owner}, {"title", t.name}, {"content", string(t.content)}} {
		if !utf8.ValidString(f.v) {
			return nil, store.ErrEncoding
		}
		if svctext.Escaped(f.v) {
			log.Printf("[mailbox.svc] %s %s: %s has bytes not text (kept as escapes)", cmd, r.Text("bbs_mailbox"), f.key)
		}
	}
	return t, nil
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

func (s *Server) handle(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
	start := time.Now()
	c, ok := commands[cmd]
	if !ok {
		cmd = "UNKNOWN"
		c = func(*Server, *request) (svcmsg.Msg, error) { return nil, svcrpc.ErrUnknownCommand }
	}
	q := &request{Request: r, cmd: cmd, box: r.Text("bbs_mailbox"), file: r.Text("bbs_mail_file")}
	out, err := c(s, q)
	s.stats.Observe(cmd, time.Since(start), err != nil)
	if err == nil {
		return out, nil
	}
	if err == r.Err() || err == svcrpc.ErrUnknownCommand {
		return nil, err
	}
	var e *store.Error
	if !errors.As(err, &e) {
		e = &store.Error{Code: store.ErrStorage.Code, Detail: err.Error()}
	}
	return nil, &svcrpc.Error{Name: e.Code, Message: e.Detail}
}
