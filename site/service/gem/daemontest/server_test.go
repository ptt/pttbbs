// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemontest has the tests of gem.svc with the files of a BBS: the
// daemon is of bof, which knows neither them nor their encoding.
package daemontest

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bof-site/big5uao"
	"bof-site/fhdr"
	"bof-site/service/gem/legacy"
	"bof/lib/wire"
	"bof/service/gem/client"
	"bof/service/gem/daemon"
	"bof/service/gem/protocol"
	"bof/service/gem/storage"
)

func start(t *testing.T, lim storage.Limits) (*client.Client, string) {
	t.Helper()
	c, home, _ := startStore(t, lim)
	return c, home
}

func startStore(t *testing.T, lim storage.Limits) (*client.Client, string, *storage.Store) {
	t.Helper()
	home := t.TempDir()
	st, err := storage.Open(storage.Options{Dir: filepath.Join(home, "db", "gem.db", "gem.pebble"), NoSync: true,
		Limits: func(string) storage.Limits { return lim }})
	if err != nil {
		t.Fatal(err)
	}
	// UNIX socket paths are short: not under the (long) test directory.
	sock := filepath.Join(os.TempDir(), fmt.Sprintf("gem-test-%d.sock", os.Getpid()))
	srv := daemon.New(daemon.Config{BBSHome: home, Codec: fhdr.Codec{}, Legacy: legacy.NewFiles(home, fhdr.Codec{}), UnixSocket: sock, DataDir: filepath.Join(home, "db", "gem.db"),
		Limits: func(string) storage.Limits { return lim }}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		srv.Stop()
		st.Close()
		os.Remove(sock)
	})
	return &client.Client{Socket: sock}, home, st
}

func meta(name, title string) storage.Meta {
	return storage.Meta{Name: name, Title: title}
}

func hdr(name, title string) fhdr.Header {
	var h fhdr.Header
	h.SetFilename(name)
	h.SetTitle([]byte(title))
	return h
}

func code(err error) string {
	var ce *client.Error
	if errors.As(err, &ce) {
		return ce.Name
	}
	return fmt.Sprint(err)
}

func TestProtocol(t *testing.T) {
	c, home := start(t, storage.Limits{Width: 3})
	if err := c.Ping(); err != nil {
		t.Fatal(err)
	}
	// A symbolic link comes only from an import (gem.svc makes none).
	in := filepath.Join(home, "in")
	l1 := hdr("L1", "link")
	if err := os.MkdirAll(in, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(in, ".DIR"), l1[:], 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/x/y", filepath.Join(in, "L1")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call("BBS_IMPORT_GEM_AREA", "bbs_gem_area", "Test", "dir", in); err != nil {
		t.Fatal(err)
	}
	if _, err := c.List("Nope", nil, 0, -1); code(err) != storage.ErrNoRoot.Code {
		t.Fatalf("no board: %v", err)
	}
	rec, at, err := c.Add("dir", "Test", nil, -1, meta("", "a dir"), nil)
	if err != nil || at != 1 || rec.Kind != storage.KindDir || !strings.HasPrefix(rec.Meta.Name, "D") {
		t.Fatalf("add dir: %+v %d %v", rec, at, err)
	}
	dname := rec.Meta.Name
	body := bytes.Repeat([]byte("x"), 1000)
	if _, _, err := c.Add("file", "Test", []string{dname}, -1, meta("M.1.A", "file"), body); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Add("link", "Test", nil, 0, meta("L2", "link"), []byte("/x/y")); code(err) != "bbs_gem_bad_request" {
		t.Fatalf("add a link: %v", err)
	}
	l, err := c.List("Test", nil, 0, -1)
	if err != nil || l.Count != 2 || l.Records[0].Kind != storage.KindLink || l.Records[1].Nodes != 1 || l.Records[1].Bytes != 1000 {
		t.Fatalf("list: %+v %v", l, err)
	}
	if l, err := c.List("Test", nil, 1, 5); err != nil || len(l.Records) != 1 || l.Count != 2 {
		t.Fatalf("list from 1: %+v %v", l, err)
	}
	if got, err := c.Get("Test", []string{dname}, 0, "M.1.A"); err != nil || !bytes.Equal(got, body) {
		t.Fatalf("get: %v", err)
	}
	if _, _, target, err := c.Entry("Test", nil, 0, "L1"); err != nil || target != "/x/y" {
		t.Fatalf("entry: %q %v", target, err)
	}
	if _, err := c.Get("Test", nil, 0, "L1"); code(err) != storage.ErrNotFile.Code {
		t.Fatalf("get link: %v", err)
	}
	if m, err := c.Call("BBS_GET_GEM_CONTENT", client.Of("Test", []string{dname}, 0, "M.1.A", "")...); err != nil || m.Int("bbs_changed_at") == 0 {
		t.Fatalf("get: when it changed: %v", err)
	}

	// Copy the directory twice (shared), then change one copy.
	h := meta("Dcopy", "copy")
	if _, _, err := c.Copy(storage.Ref{Root: "Test", Index: 1, Name: dname}, "Test", nil, -1, &h); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Copy(storage.Ref{Root: "Test", Index: 1, Name: dname}, "Test", nil, -1, nil); code(err) != storage.ErrExists.Code {
		t.Fatalf("copy over the same name: %v", err)
	}
	if _, err := c.Call("BBS_SET_GEM_CONTENT", "bbs_gem_area", "Test", "bbs_path", "Dcopy", "bbs_index", 0, "bbs_gem_file", "M.1.A", "content", "new"); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get("Test", []string{dname}, 0, "M.1.A"); !bytes.Equal(got, body) {
		t.Fatal("original changed with its copy")
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.2.A", ""), nil); code(err) != storage.ErrQuota.Code {
		t.Fatalf("width quota: %v", err)
	}
	if m, err := c.Call("BBS_STAT_GEM_AREA", "bbs_gem_area", "Test"); err != nil || m.Int("files") != 2 || m.Int("dirs") != 2 || m.Int("links") != 1 {
		t.Fatalf("stat: %q %v", m, err)
	}
	if _, err := c.Call("BBS_REORDER_GEM", "bbs_gem_area", "Test", "bbs_path", "", "bbs_index", 2, "bbs_gem_file", "Dcopy", "pos", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call("BBS_REMOVE_GEM", "bbs_gem_area", "Test", "bbs_path", "", "bbs_index", 0, "bbs_gem_file", "Dcopy"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetHeader("Test", nil, -1, "L1", meta("", "new title")); err != nil {
		t.Fatal(err)
	}
	if rec, _, _, _ := c.Entry("Test", nil, -1, "L1"); rec.Meta.Title != "new title" {
		t.Fatalf("title %q", rec.Meta.Title)
	}

	// Export, import back as another board, compare.
	out := filepath.Join(home, "out")
	if _, err := c.Call("BBS_EXPORT_GEM_AREA", "bbs_gem_area", "Test", "dir", out); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call("BBS_IMPORT_GEM_AREA", "bbs_gem_area", "Copy", "dir", out); err != nil {
		t.Fatal(err)
	}
	a, _ := c.List("Test", nil, 0, -1)
	b, _ := c.List("Copy", nil, 0, -1)
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Fatalf("roundtrip:\n%+v\n%+v", a, b)
	}
	if m, err := c.Call("VERIFY"); err != nil || m.Int("ok") != 1 {
		t.Fatalf("verify: %q %v", m, err)
	}
	// L1 (in Test and in Copy) points out of the gem areas: missing.
	if _, err := c.Call("BBS_RESOLVE_GEM_LINKS", "old_home", "x"); code(err) != "bbs_gem_bad_request" {
		t.Fatalf("relative old home: %v", err)
	}
	if m, err := c.Call("BBS_RESOLVE_GEM_LINKS"); err != nil || m.Int("broken") != 2 || m.Int("dirs")+m.Int("files")+m.Int("indexes")+m.Int("loops") != 0 || len(m.Texts("problem")) != 2 {
		t.Fatalf("resolve links: %q %v", m, err)
	}
	if l, _ := c.List("Test", nil, 0, -1); l.Records[0].Kind != storage.KindMissing {
		t.Fatalf("L1 is a %s", l.Records[0].Kind)
	}
	prune := func(area string, dry bool) string {
		m, err := c.Call("BBS_PRUNE_MISSING_GEMS", "bbs_gem_area", area, "bbs_deleted_by", "SYSOP", "dry", dry)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(m.Texts("entry"), " ")
	}
	if got := prune("*", true); got != "board:Copy/L1 board:Test/L1" {
		t.Fatalf("missing: %q", got)
	}
	if got := prune("Test", false); got != "board:Test/L1" {
		t.Fatalf("pruned: %q", got)
	}
	if l, _ := c.List("Test", nil, 0, -1); l.Count != 0 && l.Records[0].Meta.Name == "L1" {
		t.Fatalf("L1 not pruned: %+v", l.Records[0])
	}
	if got := prune("Test", false); got != "" {
		t.Fatalf("prune again: %q", got)
	}
	if _, err := c.Call("BACKUP", "name", "snap"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "db", "gem.db", "backup", "snap")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call("FROB"); code(err) != "unknown_command" {
		t.Fatalf("unknown command: %v", err)
	}
}

// Renders are in Big5, which must come as it is.
func TestRenderBig5(t *testing.T) {
	c, _ := start(t, storage.Limits{})
	if _, err := c.Call("BBS_CREATE_GEM", "kind", "dir", "bbs_gem_area", "Test", "bbs_path", "", "pos", -1, "name", "精華目錄"); err != nil {
		t.Fatal(err)
	}
	want := big5uao.Encode("精華目錄")
	for _, cmd := range []string{"BBS_RENDER_GEMS", "BBS_GET_GEM_INDEX"} {
		if b, err := c.Content(cmd, "bbs_gem_area", "Test"); err != nil || !bytes.Contains(b, want) {
			t.Errorf("%s = %q, %v", cmd, b, err)
		}
	}
}

func TestTrashProtocol(t *testing.T) {
	c, _ := start(t, storage.Limits{})
	if _, err := c.Call("BBS_CREATE_GEM_AREA", "bbs_gem_area", "Test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.1.A", "first"), []byte("body")); err != nil {
		t.Fatal(err)
	}
	w, err := c.Call("BBS_DELETE_GEM", "bbs_gem_area", "Test", "bbs_path", "", "bbs_index", 0, "bbs_gem_file", "M.1.A", "bbs_deleted_by", "alice")
	if err != nil {
		t.Fatal(err)
	}
	name := w.Text("bbs_gem_file")
	if l, _ := c.List("Test", nil, 0, -1); l.Count != 0 {
		t.Fatalf("still listed: %+v", l)
	}
	// The top of the trash: who deleted it in place of the owner.
	l, err := c.List("trash:board:Test", nil, 0, -1)
	if err != nil || l.Count != 1 || l.Records[0].Meta.Name != name || l.Records[0].Meta.Owner != "alice" {
		t.Fatalf("trash list: %+v %v", l, err)
	}
	if got, err := c.Get("trash:board:Test", nil, 0, name); err != nil || string(got) != "body" {
		t.Fatalf("get from the trash: %q %v", got, err)
	}
	r, err := c.Call("BBS_GET_DELETED_GEMS", "bbs_gem_area", "Test")
	if err != nil {
		t.Fatal(err)
	}
	ds, err := wire.List[protocol.Deleted](r, "bbs_gem_file")
	if err != nil || len(ds) != 1 || ds[0].DeletedAt == 0 {
		t.Fatalf("trash: %+v %v", ds, err)
	}
	ds[0].DeletedAt = 0
	if ds[0] != (protocol.Deleted{Name: name, Kind: "file", By: "alice", OldName: "M.1.A", Title: "first"}) {
		t.Fatalf("trash: %+v", ds[0])
	}
	if _, _, err := c.Add("file", "trash:board:Test", nil, -1, meta("", "x"), nil); code(err) != "bbs_gem_bad_request" {
		t.Fatalf("add to the trash: %v", err)
	}
	if _, _, err := c.Move(storage.Ref{Root: "trash:board:Test", Name: name}, "Test", nil, -1, nil); code(err) != "bbs_gem_bad_request" {
		t.Fatalf("move out of the trash: %v", err)
	}
	if w, err := c.Call("BBS_RESTORE_GEM", "bbs_gem_area", "Test", "bbs_gem_file", name); err != nil || w.Text("bbs_index") != "0" || w.Text("bbs_gem_file") != "M.1.A" {
		t.Fatalf("restore: %v %v", w, err)
	}
	if w, err := c.Call("BBS_DELETE_GEM", "bbs_gem_area", "Test", "bbs_path", "", "bbs_index", 0, "bbs_gem_file", "M.1.A", "bbs_deleted_by", "bob"); err != nil {
		t.Fatal(err)
	} else if _, err := c.Call("BBS_PURGE_OLD_GEMS", "days", 30); err != nil {
		t.Fatal(err)
	} else if _, err := c.Call("BBS_PURGE_GEM", "bbs_gem_area", "Test", "bbs_gem_file", w.Text("bbs_gem_file")); err != nil {
		t.Fatal(err)
	} else if _, err := c.Call("BBS_RESTORE_GEM", "bbs_gem_area", "Test", "bbs_gem_file", w.Text("bbs_gem_file")); code(err) != storage.ErrNotFound.Code {
		t.Fatalf("restore what was purged: %v", err)
	}
}

func TestPublicRole(t *testing.T) {
	c, _ := start(t, storage.Limits{})
	if _, err := c.Call("BBS_CREATE_GEM_AREA", "bbs_gem_area", "board:Test"); err != nil {
		t.Fatal(err)
	}
	add := func(kind string, path []string, name string, mode uint16) {
		t.Helper()
		m := meta(name, name)
		m.Filemode = mode
		if _, _, err := c.Add(kind, "Test", path, -1, m, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	add("dir", nil, "D1", 0)
	add("dir", nil, "D2", 0x0040) // FILE_BM
	add("file", []string{"D1"}, "M.1.A", 0)
	add("file", []string{"D1"}, "M.2.A", 0x0020) // FILE_HIDE
	add("file", []string{"D1"}, "M.3.A", 0)
	add("file", []string{"D2"}, "M.4.A", 0)

	list := func(path, role string) (int, int, error) {
		m, err := c.Call("BBS_GET_GEMS", "bbs_gem_area", "Test", "bbs_path", path, "role", role)
		return int(m.Int("total")), len(m.Texts("kind")), err
	}
	if count, n, err := list(".", "all"); err != nil || count != 2 || n != 2 {
		t.Fatalf("all: %d %d %v", count, n, err)
	}
	if count, n, err := list(".", "public"); err != nil || count != 1 || n != 1 {
		t.Fatalf("public: %d %d %v", count, n, err)
	}
	if count, _, err := list("D1", "public"); err != nil || count != 2 {
		t.Fatalf("public D1: %d %v", count, err)
	}
	if _, _, err := list("D2", "public"); code(err) != storage.ErrNotFound.Code {
		t.Fatalf("public through a hidden dir: %v", err)
	}
	if _, _, err := list(".", "nobody"); code(err) != "bbs_gem_bad_request" {
		t.Fatalf("bad role: %v", err)
	}
	// Indexes are those the role lists: M.3.A is the second in public.
	r, err := c.Call("BBS_GET_GEM", "bbs_gem_area", "Test", "bbs_path", "D1", "bbs_index", -1, "bbs_gem_file", "M.3.A", "role", "public")
	if err != nil || r.Int("bbs_index") != 1 {
		t.Fatalf("public entry index: %v", err)
	}
	if _, err := c.Call("BBS_GET_GEM_CONTENT", "bbs_gem_area", "Test", "bbs_path", "D1", "bbs_index", -1, "bbs_gem_file", "M.2.A", "role", "public"); code(err) != storage.ErrNotFound.Code {
		t.Fatalf("public get of a hidden file: %v", err)
	}
	if _, err := c.Call("BBS_GET_GEM_CONTENT", "bbs_gem_area", "Test", "bbs_path", "D2", "bbs_index", -1, "bbs_gem_file", "M.4.A", "role", "public"); code(err) != storage.ErrNotFound.Code {
		t.Fatalf("public get below a hidden dir: %v", err)
	}
	if r, err := c.Call("BBS_GET_GEM_CONTENT", "bbs_gem_area", "Test", "bbs_path", "D1", "bbs_index", -1, "bbs_gem_file", "M.1.A", "role", "public"); err != nil || r.Text("content") != "x" || r.Int("bbs_changed_at") == 0 {
		t.Fatalf("public get: %v", err)
	}
	if _, err := c.ListAs("public", "trash:board:Test", nil, 0, -1); code(err) != storage.ErrNoRoot.Code {
		t.Fatalf("public trash: %v", err)
	}
	if _, err := c.Call("BBS_CREATE_GEM_AREA", "bbs_gem_area", "user:someone"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListAs("public", "user:someone", nil, 0, -1); code(err) != storage.ErrNoRoot.Code {
		t.Fatalf("public mail folder: %v", err)
	}
}

// A locked area refuses writes (PURGE <days> skips its trash) but not
// reads, and IMPORT still works.
func TestLockProtocol(t *testing.T) {
	c, home := start(t, storage.Limits{})
	for _, r := range []string{"Test", "Other"} {
		if _, err := c.Call("BBS_CREATE_GEM_AREA", "bbs_gem_area", r); err != nil {
			t.Fatal(err)
		}
		if _, _, err := c.Add("file", r, nil, -1, meta("M.1.A", "first"), []byte("body")); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.3.A", "third"), []byte("three")); err != nil {
		t.Fatal(err)
	}
	w, err := c.Call("BBS_DELETE_GEM", "bbs_gem_area", "Test", "bbs_path", "", "bbs_index", 0, "bbs_gem_file", "M.1.A", "bbs_deleted_by", "alice")
	if err != nil {
		t.Fatal(err)
	}
	trashed := w.Text("bbs_gem_file")
	if _, err := c.Call("BBS_LOCK_GEM_AREA", "bbs_gem_area", "Test", "locked_by", "sysop", "reason", "restoring it"); err != nil {
		t.Fatal(err)
	}
	locked := "bbs_gem_area_locked"
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.2.A", "second"), []byte("x")); code(err) != locked {
		t.Errorf("ADD: %v", err)
	}
	if _, err := c.Call("BBS_RESTORE_GEM", "bbs_gem_area", "Test", "bbs_gem_file", trashed); code(err) != locked {
		t.Errorf("RESTORE: %v", err)
	}
	if _, _, err := c.Move(storage.Ref{Root: "Other", Name: "M.1.A"}, "Test", nil, -1, nil); code(err) != locked {
		t.Errorf("MOVE into it: %v", err)
	}
	if _, _, err := c.Copy(storage.Ref{Root: "Test", Name: "M.3.A"}, "Other", nil, -1, nil); err != nil {
		t.Errorf("COPY out of it: %v", err)
	}
	if _, err := c.Call("BBS_DELETE_GEM_AREA", "bbs_gem_area", "Test"); code(err) != locked {
		t.Errorf("DELETE_ROOT: %v", err)
	}
	if got, err := c.Get("Test", nil, 0, "M.3.A"); err != nil || string(got) != "three" {
		t.Errorf("GET: %q %v", got, err)
	}
	if l, err := c.List("Test", nil, 0, -1); err != nil || l.Count != 1 {
		t.Errorf("LIST: %+v %v", l, err)
	}
	if _, err := c.Call("BBS_PURGE_OLD_GEMS", "days", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call("BBS_GET_DELETED_GEM", "bbs_gem_area", "Test", "bbs_gem_file", trashed); err != nil {
		t.Errorf("PURGE took the trash of a locked area: %v", err)
	}
	in := filepath.Join(home, "in")
	h := hdr("M.9.A", "imported")
	if err := os.MkdirAll(in, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(in, ".DIR"), h[:], 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(in, "M.9.A"), []byte("nine"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call("BBS_IMPORT_GEM_AREA", "bbs_gem_area", "Test", "dir", in, "replace", true); err != nil {
		t.Errorf("IMPORT replace into a locked area: %v", err)
	}
	m, err := c.Call("BBS_GEM_AREA_LOCKS")
	if err != nil || len(m.Texts("bbs_gem_area")) != 1 || m.Text("bbs_gem_area") != "board:Test" || m.Text("locked_by") != "sysop" ||
		m.Int("locked_at") == 0 || m.Text("reason") != "restoring it" {
		t.Errorf("locks: %q %v", m, err)
	}
	if w, err := c.Call("BBS_UNLOCK_GEM_AREA", "bbs_gem_area", "Test"); err != nil || w.Int("unlocked") != 1 {
		t.Fatalf("UNLOCK_ROOT: %v %v", w, err)
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.2.A", "second"), []byte("x")); err != nil {
		t.Errorf("ADD after unlocking: %v", err)
	}
}
