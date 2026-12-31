// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon is nest.svc: it serves its storage by package svcrpc (see
// ../README.md for the commands).
package daemon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/svctext"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
	notifyclient "bof/service/notify/client"
	"bof/siteapi"
)

type ServerConfig struct {
	BBSHome       string
	UnixSocket    string        // e.g. "$BBSHOME/run/nest.svc.sock"
	Codec         siteapi.Codec // of the files; it must be set
	ImportWorkers int           // Default worker threads for board import (default: 8)
	// Users resolves the person IDs of the users named in legacy articles and
	// .DIR (BBS_IMPORT_BOARD, and posts imported on demand). Optional.
	Users model.UserResolver
	// SyncBoardsAtStart mirrors all of $BBSHOME/.BRD when the server
	// starts, for what changed while it was down (see SyncBoards).
	SyncBoardsAtStart bool
	// Crosspost limits the crossposts that BBS_CHECK_CROSSPOST allows.
	Crosspost storage.CrosspostLimits
	// Legacy has the files of the posts and communities; it must be set.
	Legacy LegacyFiles
	// NotifyClient receives reply and mention events (optional).
	NotifyClient *notifyclient.Client
	// LookupPerson resolves a userid to its person.svc ID (person_shm).
	LookupPerson func(userid string) (uint32, bool)
	// PersonHadName reports whether personID currently holds or previously held
	// userid name (optional, for repairing SQLite creator_id=0 mismatches).
	PersonHadName func(personID uint32, name string) (bool, error)
}

type Server struct {
	cfg             ServerConfig
	storage         storage.Storage
	rpc             *svcrpc.Server
	served          chan struct{} // closed when no command runs any more
	activeImportsMu sync.Mutex
	activeImports   map[string]bool
	importMu        sync.Mutex // serializes postByFile imports
	users           model.UserResolver

	// ctx is cancelled by Stop, which waits for the commands running and the
	// conversions (handlers), so that the storage is not closed under them.
	ctx      context.Context
	cancel   context.CancelFunc
	handlers sync.WaitGroup

	hiddenConv hiddenConversion
	conv       converter // BBS_CONVERT_PERSONS
}

func NewServer(cfg ServerConfig, st storage.Storage) *Server {
	if cfg.BBSHome == "" {
		cfg.BBSHome = "/home/bbs"
	}
	if cfg.UnixSocket == "" {
		cfg.UnixSocket = filepath.Join(cfg.BBSHome, "run", "nest.svc.sock")
	}
	if cfg.ImportWorkers <= 0 {
		cfg.ImportWorkers = 8
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		cfg:           cfg,
		storage:       st,
		users:         model.NewCachedResolver(cfg.Users),
		served:        make(chan struct{}),
		activeImports: make(map[string]bool),
		ctx:           ctx,
		cancel:        cancel,
	}
	s.rpc = &svcrpc.Server{Name: "nest.svc", Invalid: badField, MaxRequest: maxRequest, Handle: s.handle,
		Streams: map[string]func(net.Conn, *svcrpc.Request){
			protocol.CmdBBSImportBoard:     s.watched(s.importBoard),
			protocol.CmdBBSRenderCommunity: s.watched(s.renderCommunity),
			protocol.CmdBBSCountPersons:    s.watchedPhase(s.countPersons),
		}}
	return s
}

func (s *Server) Start() error {
	if s.cfg.Legacy == nil || s.cfg.Codec == nil {
		return errors.New("ServerConfig.Legacy or Codec is not set")
	}
	if err := s.rpc.Listen(s.cfg.UnixSocket); err != nil {
		return err
	}
	go func() {
		defer close(s.served)
		s.rpc.Serve()
	}()
	log.Printf("[nest.svc] listening on %s", s.cfg.UnixSocket)
	if s.cfg.SyncBoardsAtStart {
		if _, err := s.SyncBoards(); err != nil && !os.IsNotExist(err) {
			log.Printf("[nest.svc] Cannot mirror .BRD: %v", err)
		}
	}
	return nil
}

// Stop stops accepting, cancels the commands that can be (BBS_IMPORT_BOARD)
// and waits until none runs, so the caller may close the storage then.
func (s *Server) Stop() {
	s.rpc.Stop()
	s.cancel()
	<-s.served
	s.handlers.Wait()
}

// maxRequest is a post of mbbsd's EDIT_SIZE_LIMIT (32 MB), in UTF-8.
const maxRequest = 64 << 20

// Names of errors.
const (
	badField    = "invalid_body_field"
	errPost     = "couldnt_find_post"
	errComment  = "couldnt_find_comment"
	errCommun   = "couldnt_find_community"
	errHidden   = "locked"
	errLocked   = "bbs_community_locked"
	errConflict = "bbs_edit_conflict" // the message: when it was modified
)

func fail(name, format string, args ...any) error {
	return &svcrpc.Error{Name: name, Message: fmt.Sprintf(format, args...)}
}

func noPost(format string, args ...any) error { return fail(errPost, format, args...) }

func invalid(format string, args ...any) error { return fail(badField, format, args...) }

// named is an error that begins with its name, as Lemmy's do.
var named = regexp.MustCompile(`^([a-z]+(?:_[a-z]+)+|locked)(?:$|[: ]+)`)

// wireError is err by its name.
func wireError(err error) error {
	var re *svcrpc.Error
	var ce *model.ConflictError
	msg := err.Error()
	switch {
	case errors.As(err, &re):
		return re
	case errors.As(err, &ce):
		return fail(errConflict, "%d", ce.LatestModified)
	case errors.Is(err, storage.ErrCommunityNotFound), errors.Is(err, ErrUnknownCommunity),
		strings.HasPrefix(msg, "community not found"):
		return fail(errCommun, "%s", msg)
	case errors.Is(err, storage.ErrCommentNotFound):
		return fail(errComment, "%s", msg)
	case errors.Is(err, sql.ErrNoRows), strings.HasPrefix(msg, "post not found"):
		return noPost("%s", msg)
	}
	if m := named.FindStringSubmatch(msg); m != nil {
		return fail(m[1], "%s", msg[len(m[0]):])
	}
	return fail(svcrpc.Unknown, "%s", msg)
}

// request is a command.
type request struct {
	*svcrpc.Request
	cmd string
}

func (q *request) has(key string) bool {
	_, ok := q.Get(key)
	return ok
}

// person reads the name and the ID of a person from two fields.
func (q *request) person(name, id string) (string, model.PersonID) {
	return q.Text(name), model.ParseWritePersonID(q.Text(id))
}

// actor is who does what the command asks.
func (q *request) actor() (string, model.PersonID) { return q.person("person_name", "person_id") }

// text is a field that must be UTF-8, which clients send (converted from the
// BBS encodings); one with escapes (bytes that were not text) is logged.
func (q *request) text(key string) (string, error) {
	t := q.Raw(key)
	if !utf8.ValidString(t) {
		return "", fail(svctext.ErrEncoding.Error(), "%s", key)
	}
	if svctext.Escaped(t) {
		q.logEscaped(key)
	}
	return t, nil
}

// texts is text of some fields.
func (q *request) texts(keys ...string) ([]string, error) {
	out := make([]string, len(keys))
	for i, k := range keys {
		var err error
		if out[i], err = q.text(k); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (q *request) logEscaped(what string) {
	log.Printf("[nest.svc] %s %s%s %s: %s has bytes not text (kept as escapes)", q.cmd,
		q.Text("post_id"), q.Text("community_name"), q.Text("bbs_post_file"), what)
}

// publishedAt is now if it is not sent.
func (q *request) publishedAt() int64 {
	if t := q.Int("published_at"); t != 0 {
		return t
	}
	return time.Now().Unix()
}

// reason is lenient (see decodeText), so that a bad one does not stop a
// removal.
func (s *Server) reason(q *request) string { return s.decodeText(q.Raw("reason")) }

func (s *Server) handle(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
	q := &request{r, cmd}
	c, ok := commands[cmd]
	if !ok {
		return nil, fail("unknown_command", "%s", cmd)
	}
	r.Need(c.need...)
	if err := r.Err(); err != nil {
		return nil, err
	}
	if c.writes != nil {
		if err := s.lockedWrite(q, c.writes); err != nil {
			return nil, err
		}
	}
	if c.archivedRefuses {
		if err := s.archivedWrite(q); err != nil {
			return nil, err
		}
	}
	if c.hiddenRefuses {
		if err := s.hiddenWrite(q); err != nil {
			return nil, err
		}
	}
	out, err := c.do(s, q)
	if err != nil {
		return nil, wireError(err)
	}
	return out, r.Err()
}

// watched makes a stream of a command that tells how far it is ("PROGRESS")
// before it replies; it is cancelled if the client goes.
func (s *Server) watched(do func(ctx context.Context, q *request, progress func(current, total int)) (svcmsg.Msg, error)) func(net.Conn, *svcrpc.Request) {
	return s.watchedPhase(func(ctx context.Context, q *request, progress func(phase string, current, total int)) (svcmsg.Msg, error) {
		return do(ctx, q, func(current, total int) { progress("", current, total) })
	})
}

// watchedPhase is watched with an optional phase label on PROGRESS messages.
func (s *Server) watchedPhase(do func(ctx context.Context, q *request, progress func(phase string, current, total int)) (svcmsg.Msg, error)) func(net.Conn, *svcrpc.Request) {
	return func(conn net.Conn, r *svcrpc.Request) {
		ctx, cancel := context.WithCancel(s.ctx)
		defer cancel()
		go func() {
			io.Copy(io.Discard, conn)
			cancel()
		}()
		var mu sync.Mutex
		var lastSent time.Time
		var lastPhase, pendPhase string
		var pending bool
		var pendCur, pendTot int
		send := func(phase string, cur, tot int) {
			lastSent, lastPhase, pending = time.Now(), phase, false
			kv := []any{"current", cur, "total", tot}
			if phase != "" {
				kv = append(kv, "phase", phase)
			}
			if svcmsg.Write(conn, "PROGRESS", svcmsg.Fields(kv...)) != nil {
				cancel()
			}
		}
		out, err := do(ctx, &request{Request: r}, func(phase string, current, total int) {
			mu.Lock()
			defer mu.Unlock()
			if pending && phase != pendPhase {
				send(pendPhase, pendCur, pendTot)
			}
			if !lastSent.IsZero() && time.Since(lastSent) < 100*time.Millisecond && current != total && phase == lastPhase {
				pending, pendPhase, pendCur, pendTot = true, phase, current, total
				return
			}
			send(phase, current, total)
		})
		if err == nil {
			err = r.Err()
		}
		if err == nil {
			mu.Lock()
			if pending {
				send(pendPhase, pendCur, pendTot)
			}
			mu.Unlock()
			svcmsg.Write(conn, "OK", out)
			return
		}
		e := svcrpc.AsError(wireError(err))
		svcmsg.Write(conn, "ERR", svcmsg.Fields("error", e.Name, "message", e.Message))
	}
}

// post is the post a command names, by post_id or by community_name and
// bbs_post_file.
func (s *Server) post(q *request) (*model.Post, error) {
	if !q.has("post_id") {
		return s.postByFile(q.Text("community_name"), q.Text("bbs_post_file"))
	}
	return found(s.storage.GetPost(q.Uint("post_id", 64)))
}

// postMeta is post without its body.
func (s *Server) postMeta(q *request) (*model.Post, error) {
	if q.has("post_id") {
		return found(s.storage.GetPostMeta(q.Uint("post_id", 64)))
	}
	if p := s.metaHere(q); p != nil {
		return p, nil
	}
	return s.postByFile(q.Text("community_name"), q.Text("bbs_post_file"))
}

// metaHere is postMeta of what nest.svc has: no legacy post is imported.
func (s *Server) metaHere(q *request) (p *model.Post) {
	if q.has("post_id") {
		p, _ = s.storage.GetPostMeta(q.Uint("post_id", 64))
	} else if file := q.Text("bbs_post_file"); file != "" {
		p, _ = s.storage.GetPostMetaByCommunityFile(q.Text("community_name"), file)
	}
	return p
}

func found(p *model.Post, err error) (*model.Post, error) {
	if err == nil && p == nil {
		err = noPost("")
	}
	return p, err
}

// comment is the comment a command names, by comment_id or by its post and
// bbs_floor.
func (s *Server) comment(q *request) (*model.Comment, error) {
	id := q.Uint("comment_id", 64)
	if id == 0 {
		floor := uint32(q.Uint("bbs_floor", 32))
		if floor == 0 {
			return nil, invalid("no comment")
		}
		p, err := s.postMeta(q)
		if err != nil {
			return nil, err
		}
		id = model.MakeCommentID(p.ID, floor)
	}
	return s.storage.GetComment(id)
}

// floors are those of a request with many.
func (q *request) floors() []uint32 {
	var out []uint32
	for _, v := range q.Texts("bbs_floor") {
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			q.Bad("bbs_floor")
			return nil
		}
		out = append(out, uint32(n))
	}
	return out
}

// postByFile returns the post postFile (its M., L. or X. name) of
// community. A legacy post that nest.svc does not have yet is imported
// first, from its .DIR record and article, the way BBS_IMPORT_BOARD imports it
// (LegacyFiles.ImportPost), so that every command works on posts from before
// the switch to nest.svc.
func (s *Server) postByFile(community, postFile string) (*model.Post, error) {
	if community == "" || postFile == "" || postFile == "-" {
		return nil, noPost("%s/%s", community, postFile)
	}
	if p, err := s.storage.GetPostByCommunityFile(community, postFile); err == nil && p != nil {
		return p, nil
	}
	// One import at a time, so that two commands on the same new post do
	// not both import it.
	s.importMu.Lock()
	defer s.importMu.Unlock()
	p, err := s.cfg.Legacy.ImportPost(s.storage, s.users, community, postFile, false)
	if err != nil {
		if !errors.Is(err, ErrPostNotFound) {
			log.Printf("[nest.svc] Cannot import %s/%s: %v", community, postFile, err)
		}
		return nil, noPost("%s/%s", community, postFile)
	}
	return p, nil
}

// readDiskPostFile reads the article file of a post from its board.
func (s *Server) readDiskPostFile(community, postFile string) []byte {
	if postFile == "" || postFile == "-" {
		return nil
	}
	return s.cfg.Legacy.ReadPost(community, postFile)
}

func (s *Server) readDiskPostFileWithRetry(community, postFile string, retries int) []byte {
	for i := 0; i <= retries; i++ {
		b := s.readDiskPostFile(community, postFile)
		if len(b) > 0 {
			return b
		}
		if i < retries {
			time.Sleep(20 * time.Millisecond)
		}
	}
	return nil
}

// checkOutputPath refuses to write over anything but a regular file (e.g.
// /dev/null), and, if inBBSHome, anywhere outside BBSHOME.
func (s *Server) checkOutputPath(path string, inBBSHome bool) error {
	clean := filepath.Clean(path)
	if inBBSHome {
		home := filepath.Clean(s.cfg.BBSHome)
		if !strings.HasPrefix(clean, home+string(filepath.Separator)) {
			return fmt.Errorf("target outside BBSHOME: %s", path)
		}
	}
	if fi, err := os.Lstat(clean); err == nil && !fi.Mode().IsRegular() && !fi.IsDir() {
		return fmt.Errorf("target is not a regular file: %s", path)
	}
	return nil
}

// writeFile writes path at once.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// decodeText is auxiliary text from a client (or a tool), UTF-8 by
// protocol, taken leniently rather than failing what it goes with: bytes
// that are not UTF-8 are kept as escapes, never read as another encoding.
func (s *Server) decodeText(text string) string {
	return svctext.EscapeUTF8([]byte(text))
}

// storedText is a text kept by an old nest.svc, which may be in the encoding of before.
func (s *Server) storedText(text string) string {
	return s.cfg.Codec.ImportText([]byte(text))
}

// resolveCommunityRef resolves an active community name, or #<id> for any
// registered community (including taken-down ones), to its ID.
func (s *Server) resolveCommunityRef(ref string) (int64, error) {
	reg := s.storage.Communities()
	if strings.HasPrefix(ref, "#") {
		id, err := strconv.ParseInt(ref[1:], 10, 64)
		if err != nil || id <= 0 {
			return 0, fmt.Errorf("invalid community id: %s", ref)
		}
		if _, ok := reg.Get(id); !ok {
			return 0, fmt.Errorf("%w: %s", storage.ErrCommunityNotFound, ref)
		}
		return id, nil
	}
	id, ok := reg.Lookup(ref)
	if !ok {
		return 0, fmt.Errorf("%w: %s", storage.ErrCommunityNotFound, ref)
	}
	return id, nil
}

// postCreator tells whether name / id (the person ID resolved from name
// if not given) is the creator of p, who alone may delete it (Lemmy's
// DeletePost), and returns that person ID. Posts imported from .DIR whose
// author cannot be resolved (creator_id 0) are matched by name, ignoring
// case as BBS user IDs do. The name of an anonymous post is a nickname, so
// only its real account (creator_id) is its creator.
func (s *Server) postCreator(p *model.Post, name string, id model.PersonID) (model.PersonID, bool) {
	if id == 0 && name != "" {
		id = model.ResolvePersonID(s.users, name, 0, 0)
	}
	return id, model.IsCreator(p.CreatorName, p.CreatorID, name, id)
}
