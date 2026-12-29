// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/gem/protocol"
	"bof/service/gem/storage"
)

type command func(s *Server, q *request) (svcmsg.Msg, error)

// done is an empty reply.
func done(err error) (svcmsg.Msg, error) { return nil, err }

func number(key string, n int, err error) (m svcmsg.Msg, _ error) {
	if err != nil {
		return nil, err
	}
	m.AddInt(key, int64(n))
	return m, nil
}

func text(key, v string, err error) (m svcmsg.Msg, _ error) {
	if err != nil {
		return nil, err
	}
	m.Add(key, v)
	return m, nil
}

// entry replies with an entry and its index.
func entry(e *storage.Entry, at int, err error) (m svcmsg.Msg, _ error) {
	if err != nil {
		return nil, err
	}
	m.AddInt("bbs_index", int64(at))
	rec := protocol.FromEntry(e)
	rec.AddTo(&m)
	return m, nil
}

func content(data []byte, at int64) (m svcmsg.Msg) {
	m.AddInt("bbs_changed_at", at)
	m.AddBytes("content", data)
	return m
}

func addTotals(m *svcmsg.Msg, t *storage.Totals) {
	for _, f := range []struct {
		key string
		n   uint64
	}{{"files", t.Files}, {"dirs", t.Dirs}, {"links", t.Links}, {"missing", t.Missing}, {"bytes", t.Bytes}, {"depth", t.Depth}} {
		m.AddInt(f.key, int64(f.n))
	}
}

// ofArea is a command that only names an area.
func ofArea(do func(s *Server, root string) (svcmsg.Msg, error)) command {
	return func(s *Server, q *request) (svcmsg.Msg, error) {
		root := q.area()
		if err := q.check(); err != nil {
			return nil, err
		}
		return do(s, root)
	}
}

// ofDeleted is a command on an entry of the trash of an area.
func ofDeleted(do func(s *Server, root, name string) (svcmsg.Msg, error)) command {
	return func(s *Server, q *request) (svcmsg.Msg, error) {
		root, name := q.area(), q.Text("bbs_gem_file")
		if err := q.check(); err != nil {
			return nil, err
		}
		return do(s, root, name)
	}
}

// ofEntry is a command on an entry.
func ofEntry(do func(s *Server, q *request, rf storage.Ref) (svcmsg.Msg, error)) command {
	return func(s *Server, q *request) (svcmsg.Msg, error) {
		rf := q.ref()
		if err := q.check(); err != nil {
			return nil, err
		}
		return do(s, q, rf)
	}
}

// before is the time days days ago.
func (q *request) before() (int, int64) {
	q.Need("days")
	days := int(q.Int("days"))
	if days < 0 {
		q.fail(badRequest("days %d", days))
	}
	return days, time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
}

// duration is 0 if not sent.
func (q *request) duration(key string) time.Duration {
	s := q.Text(key)
	if s == "" {
		return 0
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		q.Bad(key)
	}
	return d
}

func (s *Server) importing() bool {
	s.importMu.Lock()
	defer s.importMu.Unlock()
	return len(s.imports) > 0
}

func importRunning(detail string) error {
	return &storage.Error{Code: "bbs_gem_import_running", Detail: detail}
}

// importInto runs do as the only import into root, and tells how long it took.
func (s *Server) importInto(root string, do func() (fmt.Stringer, error)) (m svcmsg.Msg, _ error) {
	key := strings.ToLower(root)
	s.importMu.Lock()
	if s.imports[key] {
		s.importMu.Unlock()
		return nil, importRunning(root)
	}
	s.imports[key] = true
	s.importMu.Unlock()
	defer func() {
		s.importMu.Lock()
		delete(s.imports, key)
		s.importMu.Unlock()
	}()
	start := time.Now()
	stats, err := do()
	if err != nil {
		return nil, err
	}
	m.AddInt("ms", time.Since(start).Milliseconds())
	m.Add("text", stats.String())
	return m, nil
}

var commands map[string]command

func init() {
	commands = map[string]command{
		protocol.CmdBBSGetGemAreas: func(s *Server, q *request) (m svcmsg.Msg, _ error) {
			roots, err := s.st.Roots()
			for _, r := range roots {
				m.Add("bbs_gem_area", r)
			}
			return m, err
		},
		protocol.CmdBBSStatGemArea: ofArea(func(s *Server, root string) (m svcmsg.Msg, _ error) {
			t, err := s.st.RootTotals(root)
			if err != nil {
				return nil, err
			}
			addTotals(&m, &t)
			return m, nil
		}),
		protocol.CmdBBSGetGemQuota: ofArea(func(s *Server, root string) (m svcmsg.Msg, _ error) {
			l := s.limits(root)
			m.AddInt("nodes", l.Nodes)
			m.AddInt("dirs", l.Dirs)
			m.AddInt("bytes", l.Bytes)
			m.AddInt("width", l.Width)
			m.AddInt("depth", l.Depth)
			m.AddInt("copy", l.Copy)
			return m, nil
		}),
		protocol.CmdBBSGetGems:          (*Server).list,
		protocol.CmdBBSGetGem:           (*Server).get,
		protocol.CmdBBSGetGemContent:    (*Server).getContent,
		protocol.CmdBBSGetCachedGem:     (*Server).getCached,
		protocol.CmdBBSCreateGem:        (*Server).create,
		protocol.CmdBBSCopyGem:          (*Server).copyOrMove,
		protocol.CmdBBSMoveGem:          (*Server).copyOrMove,
		protocol.CmdBBSImportGemArea:    (*Server).importArea,
		protocol.CmdBBSImportDigest:     (*Server).importDigest,
		protocol.CmdBBSPruneMissingGems: (*Server).pruneMissing,
		protocol.CmdBBSResolveGemLinks:  (*Server).resolveLinks,
		protocol.CmdVerify:              (*Server).verify,
		protocol.CmdApplyPatch:          (*Server).applyPatch,
		protocol.CmdDedupe:              (*Server).dedupe,

		protocol.CmdBBSSetGemLink: ofEntry(func(s *Server, q *request, rf storage.Ref) (m svcmsg.Msg, _ error) {
			e, err := s.setLink(rf, q.Raw("bbs_target"))
			if err != nil {
				return nil, err
			}
			rec := s.record(rf.Root, rf.Path, &e)
			rec.AddTo(&m)
			return m, nil
		}),
		protocol.CmdBBSEditGem: ofEntry(func(s *Server, q *request, rf storage.Ref) (m svcmsg.Msg, _ error) {
			sent := q.meta()
			if err := q.check(); err != nil {
				return nil, err
			}
			e, err := s.st.SetHeader(rf, func(m *storage.Meta) error {
				m.SetFrom(&sent, s.cfg.Codec)
				return nil
			})
			if err != nil {
				return nil, err
			}
			rec := protocol.FromEntry(&e)
			rec.AddTo(&m)
			return m, nil
		}),
		protocol.CmdBBSSetGemContent: ofEntry(func(s *Server, q *request, rf storage.Ref) (svcmsg.Msg, error) {
			q.Need("content")
			data := q.content()
			if err := q.check(); err != nil {
				return nil, err
			}
			if ok, err := s.writeLink(rf, s.cfg.Codec.EncodeContent(data)); ok || err != nil {
				return nil, err
			}
			_, err := s.st.PutFile(rf, data)
			return nil, err
		}),
		protocol.CmdBBSRemoveGem: ofEntry(func(s *Server, q *request, rf storage.Ref) (svcmsg.Msg, error) {
			_, err := s.st.Remove(rf)
			return nil, err
		}),
		protocol.CmdBBSReorderGem: ofEntry(func(s *Server, q *request, rf storage.Ref) (svcmsg.Msg, error) {
			q.Need("pos")
			to := int(q.Int("pos"))
			if err := q.check(); err != nil {
				return nil, err
			}
			at, err := s.st.Reorder(rf, to)
			return number("bbs_index", at, err)
		}),
		protocol.CmdBBSCreateGemArea: ofArea(func(s *Server, root string) (svcmsg.Msg, error) { return done(s.st.CreateRoot(root)) }),
		protocol.CmdBBSDeleteGemArea: ofArea(func(s *Server, root string) (svcmsg.Msg, error) { return done(s.st.DeleteRoot(root)) }),
		protocol.CmdBBSRenameGemArea: func(s *Server, q *request) (svcmsg.Msg, error) {
			from, to := q.area(), q.areaOf("new_gem_area", storage.ValidRoot)
			if err := q.check(); err != nil {
				return nil, err
			}
			return done(s.st.RenameRoot(from, to))
		},
		protocol.CmdBBSLockGemArea: func(s *Server, q *request) (svcmsg.Msg, error) {
			q.Need("locked_by")
			root, by, reason := q.area(), q.Text("locked_by"), q.Raw("reason")
			if err := q.check(); err != nil {
				return nil, err
			}
			if !utf8.ValidString(reason) {
				return nil, storage.ErrEncoding
			}
			if err := s.st.LockRoot(root, by, reason); err != nil {
				return nil, err
			}
			log.Printf("[gem.svc] %s locked by %s: %s", root, by, reason)
			return nil, nil
		},
		protocol.CmdBBSUnlockGemArea: ofArea(func(s *Server, root string) (m svcmsg.Msg, _ error) {
			was, err := s.st.UnlockRoot(root)
			if err != nil {
				return nil, err
			}
			if was {
				log.Printf("[gem.svc] %s unlocked", root)
			}
			m.AddBool("unlocked", was)
			return m, nil
		}),
		protocol.CmdBBSGemAreaLocks: func(s *Server, q *request) (m svcmsg.Msg, _ error) {
			for _, l := range s.st.RootLocks() {
				wire.Add(&m, protocol.Lock{Area: l.Root, By: l.By, At: l.At, Reason: l.Reason})
			}
			return m, nil
		},
		protocol.CmdBBSExportGemArea: func(s *Server, q *request) (svcmsg.Msg, error) {
			root, dir := q.area(), q.Raw("dir")
			if err := q.check(); err != nil {
				return nil, err
			}
			if !filepath.IsAbs(dir) {
				return nil, badRequest("%q is not absolute", dir)
			}
			stats, err := s.cfg.Legacy.Export(s.st, root, dir)
			return text("text", fmt.Sprint(stats), err)
		},
		protocol.CmdBBSDeleteGem: ofEntry(func(s *Server, q *request, rf storage.Ref) (svcmsg.Msg, error) {
			name, err := s.st.Delete(rf, q.Text("bbs_deleted_by"))
			return text("bbs_gem_file", name, err)
		}),
		protocol.CmdBBSGetDeletedGems: ofArea(func(s *Server, root string) (m svcmsg.Msg, _ error) {
			l, infos, err := s.st.Trash(root)
			if err != nil {
				return nil, err
			}
			for i := range l.Entries {
				addDeleted(&m, &l.Entries[i], &infos[i])
			}
			return m, nil
		}),
		protocol.CmdBBSGetDeletedGem: ofDeleted(func(s *Server, root, name string) (m svcmsg.Msg, _ error) {
			e, ti, err := s.st.TrashEntry(root, name)
			if err != nil {
				return nil, err
			}
			addDeleted(&m, &e, &ti)
			return m, nil
		}),
		protocol.CmdBBSRestoreGem: ofDeleted(func(s *Server, root, name string) (m svcmsg.Msg, _ error) {
			r, err := s.st.Restore(root, name)
			if err != nil {
				return nil, err
			}
			m.AddInt("bbs_index", int64(r.Index))
			m.Add("bbs_gem_file", r.Name)
			m.Add("bbs_path", strings.Join(r.Path, "/"))
			return m, nil
		}),
		protocol.CmdBBSPurgeGem: ofDeleted(func(s *Server, root, name string) (svcmsg.Msg, error) {
			return done(s.st.PurgeEntry(root, name))
		}),
		protocol.CmdBBSPurgeOldGems: func(s *Server, q *request) (svcmsg.Msg, error) {
			days, t := q.before()
			if err := q.check(); err != nil {
				return nil, err
			}
			n, err := s.st.Purge(t)
			if err == nil {
				log.Printf("[gem.svc] purged %d deleted entries older than %d days", n, days)
			}
			return number("count", n, err)
		},
		protocol.CmdBBSExpireGems: func(s *Server, q *request) (svcmsg.Msg, error) {
			root, path := q.area(), q.pathOf("bbs_path")
			days, t := q.before()
			if err := q.check(); err != nil {
				return nil, err
			}
			n, err := s.st.Expire(root, path, t)
			if err == nil && n > 0 {
				log.Printf("[gem.svc] expired %d files of %s/%s older than %d days", n, root, protocol.Path(path), days)
			}
			return number("count", n, err)
		},
		protocol.CmdBBSRenderGems: func(s *Server, q *request) (m svcmsg.Msg, _ error) {
			root, path, role := q.readArea(), q.pathOf("bbs_path"), q.role()
			if err := q.check(); err != nil {
				return nil, err
			}
			l, err := s.st.ListAs(root, path, role)
			if err != nil {
				return nil, err
			}
			m.AddBytes("content", s.cfg.Legacy.RenderRecords(l.Entries))
			return m, nil
		},
		protocol.CmdBBSGetGemIndex: func(s *Server, q *request) (m svcmsg.Msg, _ error) {
			root := q.readArea()
			if err := q.check(); err != nil {
				return nil, err
			}
			b, err := s.cfg.Legacy.Index(s.st, root)
			if err != nil {
				return nil, err
			}
			m.AddBytes("content", s.cfg.Codec.EncodeContent(b))
			return m, nil
		},
		protocol.CmdStats: func(s *Server, q *request) (svcmsg.Msg, error) {
			b, err := json.MarshalIndent(s.report(false), "", "  ")
			return text("text", string(b)+"\n", err)
		},
		protocol.CmdPending: func(s *Server, q *request) (svcmsg.Msg, error) {
			n, err := s.st.Pending()
			return number("count", n, err)
		},
		protocol.CmdCompact: func(s *Server, q *request) (svcmsg.Msg, error) {
			which := q.Text("which")
			if which != "" && which != "index" && which != "contents" {
				return nil, badRequest("COMPACT: index or contents")
			}
			start := time.Now()
			err := s.st.Compact(which)
			return number("seconds", int(time.Since(start).Seconds()), err)
		},
		protocol.CmdBackup: func(s *Server, q *request) (svcmsg.Msg, error) {
			dest := q.Raw("name")
			if dest == "" {
				dest = time.Now().Format("20060102-150405")
			}
			if !filepath.IsAbs(dest) {
				if strings.ContainsAny(dest, "/\\") || dest == "." || dest == ".." {
					return nil, badRequest("BACKUP: %q", dest)
				}
				dest = filepath.Join(s.cfg.DataDir, "backup", dest)
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
				return nil, err
			}
			return text("path", dest, s.st.Checkpoint(dest))
		},
	}
}

func addDeleted(m *svcmsg.Msg, e *storage.Entry, ti *storage.TrashInfo) {
	wire.Add(m, protocol.Deleted{Name: e.Name(), Kind: e.Kind.String(), DeletedAt: ti.At, By: ti.By,
		Index: ti.Index, OldName: ti.Name, Path: strings.Join(ti.Path, "/"), Title: e.Meta.Title})
}

func (s *Server) list(q *request) (m svcmsg.Msg, _ error) {
	root, path, role := q.readArea(), q.pathOf("bbs_path"), q.role()
	offset, limit := int(q.Int("offset")), q.index("limit")
	if err := q.check(); err != nil {
		return nil, err
	}
	var l *storage.Listing
	var infos []storage.TrashInfo
	var err error
	if area, ok := storage.SplitTrashRoot(root); ok && len(path) == 0 && role == storage.RoleAll {
		l, infos, err = s.st.Trash(area)
	} else {
		l, err = s.st.ListAs(root, path, role)
	}
	if err != nil {
		return nil, err
	}
	ents := l.Entries
	offset = max(0, min(offset, len(ents)))
	ents = ents[offset:]
	if limit >= 0 && limit < len(ents) {
		ents = ents[:limit]
	}
	m = make(svcmsg.Msg, 0, 7+10*len(ents))
	m.AddInt("total", int64(len(l.Entries)))
	addTotals(&m, &l.Totals)
	for i := range ents {
		rec := s.record(root, path, &ents[i])
		// The top of a trash: who deleted each entry, and when, in
		// place of its owner and time (see BBS_GET_DELETED_GEMS for the rest).
		if infos != nil {
			ti := &infos[offset+i]
			rec.Meta.Owner = ti.By
			rec.Mtime = ti.At
		}
		rec.AddTo(&m)
	}
	return m, nil
}

func (s *Server) get(q *request) (m svcmsg.Msg, _ error) {
	rf, role := q.readRef(), q.role()
	if err := q.check(); err != nil {
		return nil, err
	}
	e, i, err := s.st.StatAs(rf.Root, rf.Path, rf.Index, rf.Name, role)
	if err != nil {
		return nil, err
	}
	m.AddInt("bbs_index", int64(i))
	if e.Target != "" {
		m.Add("bbs_target", e.Target)
	}
	rec := s.record(rf.Root, rf.Path, &e)
	rec.AddTo(&m)
	return m, nil
}

func (s *Server) getContent(q *request) (svcmsg.Msg, error) {
	rf, role := q.readRef(), q.role()
	if err := q.check(); err != nil {
		return nil, err
	}
	if data, mtime, ok, err := s.readLink(rf, role); ok || err != nil {
		if err != nil {
			return nil, err
		}
		data, _ = s.cfg.Codec.EscapeContent(data)
		return content(data, mtime), nil
	}
	data, e, err := s.st.ReadFileAs(rf.Root, rf.Path, rf.Index, rf.Name, role)
	if err != nil {
		return nil, err
	}
	return content(data, e.Mtime), nil
}

// create adds a file or a directory (no links, see resolveLinks).
func (s *Server) create(q *request) (svcmsg.Msg, error) {
	q.Need("kind")
	root, path, pos, m, data := q.area(), q.pathOf("bbs_path"), q.index("pos"), q.meta(), q.content()
	kind := q.Text("kind")
	if kind != "file" && kind != "dir" {
		q.fail(badRequest("kind %q", kind))
	}
	if err := q.check(); err != nil {
		return nil, err
	}
	if err := s.ensureTop(root, path); err != nil {
		return nil, err
	}
	if kind == "dir" {
		e, at, err := s.st.AddDir(root, path, pos, m)
		return entry(&e, at, err)
	}
	e, at, err := s.st.AddFile(root, path, pos, m, data)
	return entry(&e, at, err)
}

// copyOrMove copies an entry (a directory is shared: copy on write), maybe
// out of a trash, or moves it.
func (s *Server) copyOrMove(q *request) (svcmsg.Msg, error) {
	rf, move := q.readRef(), q.cmd == protocol.CmdBBSMoveGem
	if _, trash := storage.SplitTrashRoot(rf.Root); trash && move {
		q.fail(badRequest("move out of %s: restore it", rf.Root))
	}
	root, path, pos := q.areaOf("to_gem_area", storage.ValidRoot), q.pathOf("to_path"), q.index("pos")
	// The fields of the source, changed by those sent (its name too: empty
	// makes one up).
	var update func(m *storage.Meta) error
	if protocol.HasMeta(q.Msg) {
		sent := q.meta()
		update = func(m *storage.Meta) error {
			m.SetFrom(&sent, s.cfg.Codec)
			m.Name = sent.Name
			return nil
		}
	}
	if err := q.check(); err != nil {
		return nil, err
	}
	if err := s.ensureTop(root, path); err != nil {
		return nil, err
	}
	if move {
		e, at, err := s.st.Move(rf, root, path, pos, update)
		return entry(&e, at, err)
	}
	// A link is never copied: what it reads is, if anything.
	src, _, err := s.st.Stat(rf.Root, rf.Path, rf.Index, rf.Name)
	if err != nil || src.Kind != storage.KindLink {
		e, at, err := s.st.Copy(rf, root, path, pos, update)
		return entry(&e, at, err)
	}
	data, _, isLink, err := s.readLink(rf, storage.RoleAll)
	if err != nil {
		return nil, err
	}
	if !isLink {
		return nil, &storage.Error{Code: storage.ErrNotFile.Code, Detail: "a link is not copied"}
	}
	m := src.Meta
	if update != nil {
		if err := update(&m); err != nil {
			return nil, err
		}
	}
	// A file of BBSHOME: imported, as a file.
	data, _ = s.cfg.Codec.EscapeContent(data)
	e, at, err := s.st.AddFile(root, path, pos, m, data)
	return entry(&e, at, err)
}

// importArea imports an area from its files or dir; with attach, dir
// becomes a directory of it.
func (s *Server) importArea(q *request) (svcmsg.Msg, error) {
	root, replace, attach, dir := q.area(), q.Bool("replace"), q.Bool("attach"), q.Raw("dir")
	if dir != "" && !filepath.IsAbs(dir) {
		q.fail(badRequest("%q is not absolute", dir))
	}
	if attach && (dir == "" || replace) {
		q.fail(badRequest("attach needs a dir and no replace"))
	}
	if err := q.check(); err != nil {
		return nil, err
	}
	opts := ImportOptions{Dir: dir, Replace: replace, Attach: attach, Workers: s.cfg.Workers, Stop: s.quit,
		Logf: func(f string, args ...any) { log.Printf("[gem.svc] import %s: "+f, append([]any{root}, args...)...) }}
	return s.importInto(root, func() (fmt.Stringer, error) {
		start := time.Now()
		stats, err := s.cfg.Legacy.Import(s.st, root, opts)
		if err == nil {
			log.Printf("[gem.svc] imported %s in %v: %v", root, time.Since(start), stats)
		}
		return stats, err
	})
}

// importDigest imports the digest of a board ("board:" may be left out).
func (s *Server) importDigest(q *request) (svcmsg.Msg, error) {
	board, dir := q.Text("bbs_gem_area"), q.Raw("dir")
	if _, name, ok := storage.SplitRoot(board); ok {
		board = name
	}
	root := "board:" + board
	if !storage.ValidRoot(root) {
		return nil, badRequest("invalid board %q", board)
	}
	if dir != "" && !filepath.IsAbs(dir) {
		return nil, badRequest("%q is not absolute", dir)
	}
	opts := ImportOptions{Dir: dir, Workers: s.cfg.Workers, Stop: s.quit,
		Logf: func(f string, args ...any) {
			log.Printf("[gem.svc] import-digest %s: "+f, append([]any{board}, args...)...)
		}}
	var stats DigestStats
	m, err := s.importInto(root, func() (fmt.Stringer, error) {
		start := time.Now()
		var err error
		if stats, err = s.cfg.Legacy.ImportDigest(s.st, board, opts); err == nil {
			log.Printf("[gem.svc] imported digest %s in %v: %v", board, time.Since(start), stats)
		}
		return stats, err
	})
	if err != nil {
		return nil, err
	}
	m.AddInt("added", int64(stats.Added))
	m.AddInt("existing", int64(stats.Existing))
	m.AddInt("missing", int64(stats.Missing))
	m.AddInt("errors", int64(stats.Errors))
	return m, nil
}

func (s *Server) verify(q *request) (m svcmsg.Msg, _ error) {
	fix := q.Bool("fix")
	if err := q.check(); err != nil {
		return nil, err
	}
	// The listings of an import in progress are not reachable yet: fixing
	// would drop them.
	if fix && s.importing() {
		return nil, importRunning("VERIFY waits for the imports to fix")
	}
	rep, err := s.st.Verify(fix)
	if err != nil {
		return nil, err
	}
	m.AddBool("ok", rep.OK())
	m.AddInt("listings", int64(rep.Listings))
	m.AddInt("blobs", int64(rep.Blobs))
	m.AddInt("entries", int64(rep.Entries))
	m.AddInt("stored_bytes", int64(rep.StoredBytes))
	m.AddInt("pending", int64(rep.Pending))
	for _, p := range rep.Problems {
		m.Add("problem", p)
	}
	return m, nil
}

// pruneMissing moves the missing entries (broken links) of an area, or of
// every one ("*"), to the trash; with dry, it only lists them.
func (s *Server) pruneMissing(q *request) (m svcmsg.Msg, err error) {
	by, dry := q.Text("bbs_deleted_by"), q.Bool("dry")
	var roots []string
	if q.Text("bbs_gem_area") == "*" {
		if roots, err = s.st.Roots(); err != nil {
			return nil, err
		}
	} else {
		roots = []string{q.area()}
	}
	if err := q.check(); err != nil {
		return nil, err
	}
	n := 0
	for _, root := range roots {
		var refs []storage.Ref
		if dry {
			refs, err = s.st.Missing(root)
		} else {
			refs, err = s.st.PruneMissing(root, by)
		}
		if err != nil {
			return nil, err
		}
		for _, r := range refs {
			// Records with no name (empty in .DIR) by their number.
			if r.Name == "" {
				r.Name = fmt.Sprintf("#%d", r.Index+1)
			}
			m.Add("entry", r.String())
			n++
		}
	}
	if !dry {
		log.Printf("[gem.svc] %s moved %d missing entries to the trash", by, n)
	}
	return m, nil
}

// resolveLinks follows absolute targets under BBSHOME or an old BBSHOME
// (default: LegacyFiles knows).
func (s *Server) resolveLinks(q *request) (m svcmsg.Msg, _ error) {
	olds := q.Texts("old_home")
	for _, o := range olds {
		if !filepath.IsAbs(o) {
			return nil, badRequest("%q is not absolute", o)
		}
	}
	// Links to an area being imported would point nowhere yet.
	if s.importing() {
		return nil, importRunning("links wait for the imports")
	}
	var problems []string
	start := time.Now()
	stats, err := s.cfg.Legacy.ResolveLinks(s.st, olds, s.keepLink, func(f string, args ...any) {
		p := fmt.Sprintf(f, args...)
		log.Printf("[gem.svc] resolve links: %s", p)
		problems = append(problems, p)
	})
	if err != nil {
		return nil, err
	}
	log.Printf("[gem.svc] resolved links in %v: %+v", time.Since(start), stats)
	m.AddInt("dirs", int64(stats.Dirs))
	m.AddInt("files", int64(stats.Files))
	m.AddInt("indexes", int64(stats.Indexes))
	m.AddInt("broken", int64(stats.Broken))
	m.AddInt("loops", int64(stats.Loops))
	for _, p := range problems {
		m.Add("problem", p)
	}
	return m, nil
}

// alone keeps what rewrites areas to one at a time and out of the imports.
func (s *Server) alone(cmd string) (release func(), _ error) {
	if s.importing() {
		return nil, importRunning(cmd + " waits for the imports")
	}
	if !s.applyMu.TryLock() {
		return nil, &storage.Error{Code: "bbs_gem_apply_running", Detail: "one APPLY_PATCH or DEDUPE at a time"}
	}
	return s.applyMu.Unlock, nil
}

// applyPatch applies a patch of gem.ctl convert-plan area by area while
// serving (storage.ApplyPatchByRoot); the log tells how far it is.
func (s *Server) applyPatch(q *request) (svcmsg.Msg, error) {
	dir := q.Raw("dir")
	o := storage.ByRootOptions{Pause: q.duration("pause"), MaxNodes: int(q.Int("max")), Workers: int(q.Int("workers"))}
	if !filepath.IsAbs(dir) {
		q.fail(badRequest("%q is not absolute", dir))
	}
	if err := q.check(); err != nil {
		return nil, err
	}
	release, err := s.alone(q.cmd)
	if err != nil {
		return nil, err
	}
	defer release()
	st, err := applyOnline(s.st, dir, o)
	return text("text", st, err)
}

// dedupe merges the directories alike (storage.DedupeDirs).
func (s *Server) dedupe(q *request) (svcmsg.Msg, error) {
	o := storage.DedupeOptions{DryRun: q.Bool("dry"), Batch: int(q.Int("batch")), Pause: q.duration("pause"),
		Progress: func(msg string) { log.Printf("[gem.svc] dedupe: %s", msg) }}
	if err := q.check(); err != nil {
		return nil, err
	}
	release, err := s.alone(q.cmd)
	if err != nil {
		return nil, err
	}
	defer release()
	st, err := s.st.DedupeDirs(o)
	if err != nil {
		log.Printf("[gem.svc] dedupe: failed: %v (%s)", err, st)
	}
	return text("text", fmt.Sprint(st), err)
}
