// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon serves gem.svc's commands (../README.md) by package svcrpc.
package daemon

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"bof/lib/filecache"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/svcstats"
	"bof/lib/svctext"
	"bof/service/gem/convspec"
	"bof/service/gem/protocol"
	"bof/service/gem/storage"
	"bof/siteapi"
)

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
	// Files keeps the contents BBS_GET_CACHED_GEM hands out. May be nil.
	Files *filecache.Cache
	// StatsLog gets a line of JSON of the counts of the commands and of
	// Files a day ("": none).
	StatsLog string
	// Codec is of the files that links read and write, and of those handed
	// out; it must be set.
	Codec siteapi.Codec
	// Legacy imports and exports areas as files; it must be set.
	Legacy LegacyFiles
}

// Server answers the commands of gem.svc.
type Server struct {
	cfg Config
	st  *storage.Store

	rpc      *svcrpc.Server
	quit     chan struct{}
	wg       sync.WaitGroup
	runMu    sync.Mutex
	running  map[*request]time.Time // the commands running, since when
	importMu sync.Mutex
	applyMu  sync.Mutex      // one APPLY or DEDUPE at a time
	imports  map[string]bool // lower(board)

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
	s := &Server{cfg: cfg, st: st, quit: make(chan struct{}), imports: map[string]bool{},
		running: map[*request]time.Time{}, stats: svcstats.New()}
	s.rpc = &svcrpc.Server{Name: "gem.svc", Invalid: badRequestCode, MaxRequest: protocol.MaxPayload + 64<<10,
		Handle: s.handle, Status: func() (string, svcmsg.Msg) { return "\n" + st.Metrics(), nil }}
	return s
}

// Start listens and serves in the background.
func (s *Server) Start() error {
	if s.cfg.Legacy == nil || s.cfg.Codec == nil || siteapi.SiteLimits.MaxPostTitleLength == 0 {
		return errors.New("Config.Legacy, Codec or siteapi.SiteLimits is not set")
	}
	if err := s.rpc.Listen(s.cfg.UnixSocket); err != nil {
		return err
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.rpc.Serve()
	}()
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

// Stop stops accepting and waits for the commands running (an import is cut
// at its next directory), telling which every 5 seconds.
func (s *Server) Stop() {
	close(s.quit)
	s.rpc.Stop()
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
		a := q.String()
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

// logEscaped logs that what the request sent had bytes that are not text,
// kept as escapes.
func (q *request) logEscaped(what string) {
	log.Printf("[gem.svc] %s: %s has bytes not text (kept as escapes)",
		q, what)
}

// content is the content a client sent (UTF-8).
func (q *request) content() []byte {
	data, _ := q.Get("content")
	switch {
	case len(data) > protocol.MaxPayload:
		q.fail(badRequest("content %d", len(data)))
	case !utf8.Valid(data):
		q.fail(storage.ErrEncoding)
	case svctext.Escaped(string(data)):
		q.logEscaped("content")
	}
	return data
}

// request is a command. What is wrong in its fields is kept (fail): check
// tells the first.
type request struct {
	*svcrpc.Request
	cmd string
	err error
}

func (q *request) String() string {
	return strings.TrimSpace(strings.Join([]string{q.cmd, q.Text("bbs_gem_area"), q.Text("bbs_path"), q.Text("bbs_gem_file")}, " "))
}

func (q *request) fail(err error) {
	if q.err == nil {
		q.err = err
	}
}

func (q *request) check() error {
	if q.err != nil {
		return q.err
	}
	return q.Err()
}

const badRequestCode = "bbs_gem_bad_request"

func badRequest(format string, args ...any) error {
	return &storage.Error{Code: badRequestCode, Detail: fmt.Sprintf(format, args...)}
}

// areaOf reads an area; a bare board name is the root of its area.
func (q *request) areaOf(key string, valid func(string) bool) string {
	root := storage.NormalizeRoot(q.Text(key))
	if !valid(root) {
		q.fail(badRequest("bad %s %q", key, q.Text(key)))
	}
	return root
}

func (q *request) area() string { return q.areaOf("bbs_gem_area", storage.ValidRoot) }

// readArea is area for reading: a trash may be read too.
func (q *request) readArea() string { return q.areaOf("bbs_gem_area", storage.ValidReadRoot) }

func (q *request) pathOf(key string) []string {
	p, err := storage.SplitPath(q.Text(key))
	if err != nil {
		q.fail(err)
	}
	return p
}

// index is -1 if not sent.
func (q *request) index(key string) int {
	if _, ok := q.Get(key); !ok {
		return -1
	}
	return int(q.Int(key))
}

func (q *request) refIn(root string) storage.Ref {
	return storage.Ref{Root: root, Path: q.pathOf("bbs_path"), Index: q.index("bbs_index"), Name: q.Text("bbs_gem_file")}
}

func (q *request) ref() storage.Ref { return q.refIn(q.area()) }

// readRef is ref for reading: an entry of a trash too.
func (q *request) readRef() storage.Ref { return q.refIn(q.readArea()) }

// role is all if not sent.
func (q *request) role() storage.Role {
	s := q.Text("role")
	if s == "" {
		return storage.RoleAll
	}
	r, err := storage.ParseRole(s)
	if err != nil {
		q.fail(badRequest("%v", err))
	}
	return r
}

func (q *request) meta() storage.Meta {
	m, err := protocol.MetaOf(q.Msg)
	var se *storage.Error
	switch {
	case errors.As(err, &se):
		q.fail(err)
	case err != nil:
		q.fail(badRequest("the fields of the entry"))
	case svctext.Escaped(m.Owner) || svctext.Escaped(m.Title) || svctext.Escaped(m.Date):
		q.logEscaped("entry")
	}
	return m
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

// locked is the write commands that a locked area refuses (see
// storage/lock.go), by the fields that name areas.
var locked = map[string][]string{
	protocol.CmdBBSCreateGem: {"bbs_gem_area"}, protocol.CmdBBSEditGem: {"bbs_gem_area"}, protocol.CmdBBSSetGemContent: {"bbs_gem_area"},
	protocol.CmdBBSRemoveGem: {"bbs_gem_area"}, protocol.CmdBBSReorderGem: {"bbs_gem_area"}, protocol.CmdBBSCopyGem: {"to_gem_area"},
	protocol.CmdBBSMoveGem: {"bbs_gem_area", "to_gem_area"}, protocol.CmdBBSDeleteGem: {"bbs_gem_area"},
	protocol.CmdBBSRestoreGem: {"bbs_gem_area"}, protocol.CmdBBSExpireGems: {"bbs_gem_area"}, protocol.CmdBBSPurgeGem: {"bbs_gem_area"},
	protocol.CmdBBSDeleteGemArea: {"bbs_gem_area"}, protocol.CmdBBSRenameGemArea: {"bbs_gem_area", "new_gem_area"},
}

func (s *Server) dispatch(q *request) (svcmsg.Msg, error) {
	c, ok := commands[q.cmd]
	if !ok {
		return nil, svcrpc.ErrUnknownCommand
	}
	var roots []string
	for _, k := range locked[q.cmd] {
		roots = append(roots, storage.NormalizeRoot(q.Text(k)))
	}
	if len(roots) > 0 {
		if err := s.st.CheckUnlocked(roots...); err != nil {
			return nil, err
		}
	}
	return c(s, q)
}

func (s *Server) handle(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
	q := &request{Request: r, cmd: cmd}
	start := time.Now()
	s.runMu.Lock()
	s.running[q] = start
	s.runMu.Unlock()
	defer func() {
		s.runMu.Lock()
		delete(s.running, q)
		s.runMu.Unlock()
	}()
	out, err := s.dispatch(q)
	if _, ok := commands[cmd]; !ok {
		cmd = "UNKNOWN"
	}
	s.stats.Observe(cmd, time.Since(start), err != nil)
	var se *storage.Error
	var re *svcrpc.Error
	switch {
	case err == nil || errors.As(err, &re):
		return out, err
	case errors.As(err, &se):
		return nil, &svcrpc.Error{Name: se.Code, Message: se.Detail}
	}
	return nil, &svcrpc.Error{Name: "bbs_gem_internal", Message: err.Error()}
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
