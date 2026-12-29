// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof/service/gem/client"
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
	srv := New(Config{BBSHome: home, UnixSocket: sock, DataDir: filepath.Join(home, "db", "gem.db"),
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

// add sends ADD with a meta as raw words, for errors.
func addLine(line string, m storage.Meta, data []byte) (string, []byte) {
	b := protocol.AppendMeta(nil, &m)
	return fmt.Sprintf("%s %d %d", line, len(b), len(data)), append(b, data...)
}

func hdr(name, title string) storage.Header {
	var h storage.Header
	h.SetFilename(name)
	h.SetTitle([]byte(title))
	return h
}

func code(err error) string {
	var ce *client.Error
	if errors.As(err, &ce) {
		return ce.Code()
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
	if _, err := c.Simple("IMPORT Test " + in); err != nil {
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
	if r, err := c.Do("GET Test " + dname + " 0 M.1.A"); err != nil || r.Int(0) != 1000 || r.Int(1) == 0 {
		t.Fatalf("get: mtime in the reply: %v", err)
	} else {
		r.Close()
	}

	// Copy the directory twice (shared), then change one copy.
	h := meta("Dcopy", "copy")
	if _, _, err := c.CopyOrMove("COPY", storage.Ref{Root: "Test", Index: 1, Name: dname}, "Test", nil, -1, &h); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.CopyOrMove("COPY", storage.Ref{Root: "Test", Index: 1, Name: dname}, "Test", nil, -1, nil); code(err) != storage.ErrExists.Code {
		t.Fatalf("copy over the same name: %v", err)
	}
	if _, err := c.Simple("PUT Test Dcopy 0 M.1.A 3", []byte("new")); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get("Test", []string{dname}, 0, "M.1.A"); !bytes.Equal(got, body) {
		t.Fatal("original changed with its copy")
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.2.A", ""), nil); code(err) != storage.ErrQuota.Code {
		t.Fatalf("width quota: %v", err)
	}
	if w, err := c.Simple("STAT Test"); err != nil || w[0] != "2" || w[1] != "2" || w[2] != "1" {
		t.Fatalf("stat: %v %v", w, err)
	}
	if _, err := c.Simple("REORDER Test . 2 Dcopy 0"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Simple("REMOVE Test . 0 Dcopy"); err != nil {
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
	if _, err := c.Simple("EXPORT Test " + out); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Simple("IMPORT Copy " + out); err != nil {
		t.Fatal(err)
	}
	a, _ := c.List("Test", nil, 0, -1)
	b, _ := c.List("Copy", nil, 0, -1)
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Fatalf("roundtrip:\n%+v\n%+v", a, b)
	}
	r, err := c.Do("VERIFY")
	if err != nil {
		t.Fatal(err)
	}
	problems, _ := r.Lines(int(r.Int(6)))
	r.Close()
	if r.Int(0) != 1 {
		t.Fatalf("verify: %v %v", r.Words, problems)
	}
	// L1 (in Test and in Copy) points out of the gem areas: missing.
	if _, err := c.Simple("RESOLVE_LINKS x"); code(err) != "bbs_gem_bad_request" {
		t.Fatalf("relative old home: %v", err)
	}
	r, err = c.Do("RESOLVE_LINKS")
	if err != nil {
		t.Fatal(err)
	}
	problems, _ = r.Lines(int(r.Int(5)))
	r.Close()
	if strings.Join(r.Words, " ") != "0 0 0 2 0 2" || len(problems) != 2 {
		t.Fatalf("resolve links: %v %q", r.Words, problems)
	}
	if l, _ := c.List("Test", nil, 0, -1); l.Records[0].Kind != storage.KindMissing {
		t.Fatalf("L1 is a %s", l.Records[0].Kind)
	}
	for _, c2 := range [][2]string{
		{"PRUNE_MISSING * SYSOP dry", "board:Copy/L1 board:Test/L1"},
		{"PRUNE_MISSING Test SYSOP", "board:Test/L1"},
	} {
		line, want := c2[0], c2[1]
		r, err := c.Do(line)
		if err != nil {
			t.Fatal(err)
		}
		refs, _ := r.Lines(int(r.Int(0)))
		r.Close()
		if got := strings.Join(refs, " "); got != want {
			t.Fatalf("%s: %q", line, got)
		}
	}
	if l, _ := c.List("Test", nil, 0, -1); l.Count != 0 && l.Records[0].Meta.Name == "L1" {
		t.Fatalf("L1 not pruned: %+v", l.Records[0])
	}
	if w, err := c.Simple("PRUNE_MISSING Test SYSOP"); err != nil || w[0] != "0" {
		t.Fatalf("prune again: %v %v", w, err)
	}
	if _, err := c.Simple("BACKUP snap"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "db", "gem.db", "backup", "snap")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Simple("FROB"); code(err) != "bbs_gem_bad_request" {
		t.Fatalf("unknown command: %v", err)
	}
}

func TestTrashProtocol(t *testing.T) {
	c, _ := start(t, storage.Limits{})
	if _, err := c.Simple("CREATE_ROOT Test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.1.A", "first"), []byte("body")); err != nil {
		t.Fatal(err)
	}
	w, err := c.Simple("DELETE Test . 0 M.1.A alice")
	if err != nil {
		t.Fatal(err)
	}
	name := w[0]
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
	r, err := c.Do("TRASH Test")
	if err != nil {
		t.Fatal(err)
	}
	lines, _ := r.Lines(int(r.Int(0)))
	r.Close()
	if len(lines) != 1 || !strings.HasPrefix(lines[0], name+" file ") || !strings.HasSuffix(lines[0], " alice 0 M.1.A .\tfirst") {
		t.Fatalf("trash: %q", lines)
	}
	if _, err := c.Simple(addLine("ADD file trash:board:Test . -1", meta("", "x"), nil)); code(err) != "bbs_gem_bad_request" {
		t.Fatalf("add to the trash: %v", err)
	}
	if _, err := c.Simple("MOVE trash:board:Test . 0 " + name + " Test . -1 0"); code(err) != "bbs_gem_bad_request" {
		t.Fatalf("move out of the trash: %v", err)
	}
	if w, err := c.Simple("RESTORE Test " + name); err != nil || w[0] != "0" || w[1] != "M.1.A" {
		t.Fatalf("restore: %v %v", w, err)
	}
	if w, err := c.Simple("DELETE Test . 0 M.1.A bob"); err != nil {
		t.Fatal(err)
	} else if _, err := c.Simple("PURGE 30"); err != nil {
		t.Fatal(err)
	} else if _, err := c.Simple("PURGE Test " + w[0]); err != nil {
		t.Fatal(err)
	} else if _, err := c.Simple("RESTORE Test " + w[0]); code(err) != storage.ErrNotFound.Code {
		t.Fatalf("restore what was purged: %v", err)
	}
}

func TestPublicRole(t *testing.T) {
	c, _ := start(t, storage.Limits{})
	if _, err := c.Simple("CREATE_ROOT board:Test"); err != nil {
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
		r, err := c.Do("LIST Test " + path + " 0 -1 " + role)
		if err != nil {
			return 0, 0, err
		}
		r.Close()
		return int(r.Int(0)), int(r.Int(1)), nil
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
	r, err := c.Do("ENTRY Test D1 -1 M.3.A public")
	if err != nil || r.Int(0) != 1 {
		t.Fatalf("public entry index: %v", err)
	}
	r.Close()
	if r, err := c.Do("GET Test D1 -1 M.2.A public"); code(err) != storage.ErrNotFound.Code {
		if r != nil {
			r.Close()
		}
		t.Fatalf("public get of a hidden file: %v", err)
	}
	if r, err := c.Do("GET Test D2 -1 M.4.A public"); code(err) != storage.ErrNotFound.Code {
		if r != nil {
			r.Close()
		}
		t.Fatalf("public get below a hidden dir: %v", err)
	}
	if r, err := c.Do("GET Test D1 -1 M.1.A public"); err != nil || r.Int(0) != 1 || r.Int(1) == 0 {
		t.Fatalf("public get: %v", err)
	} else {
		r.Close()
	}
	if _, err := c.Simple("LIST trash:board:Test . 0 -1 public"); code(err) != storage.ErrNoRoot.Code {
		t.Fatalf("public trash: %v", err)
	}
	if _, err := c.Simple("CREATE_ROOT user:someone"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Simple("LIST user:someone . 0 -1 public"); code(err) != storage.ErrNoRoot.Code {
		t.Fatalf("public mail folder: %v", err)
	}
}

// A locked area refuses writes (PURGE <days> skips its trash) but not
// reads, and IMPORT still works.
func TestLockProtocol(t *testing.T) {
	c, home := start(t, storage.Limits{})
	for _, r := range []string{"Test", "Other"} {
		if _, err := c.Simple("CREATE_ROOT " + r); err != nil {
			t.Fatal(err)
		}
		if _, _, err := c.Add("file", r, nil, -1, meta("M.1.A", "first"), []byte("body")); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.3.A", "third"), []byte("three")); err != nil {
		t.Fatal(err)
	}
	w, err := c.Simple("DELETE Test . 0 M.1.A alice")
	if err != nil {
		t.Fatal(err)
	}
	trashed := w[0]
	if _, err := c.Simple("LOCK_ROOT Test sysop restoring it"); err != nil {
		t.Fatal(err)
	}
	locked := "bbs_gem_area_locked"
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.2.A", "second"), []byte("x")); code(err) != locked {
		t.Errorf("ADD: %v", err)
	}
	if _, err := c.Simple("RESTORE Test " + trashed); code(err) != locked {
		t.Errorf("RESTORE: %v", err)
	}
	if _, err := c.Simple("MOVE Other . 0 M.1.A Test . -1 0"); code(err) != locked {
		t.Errorf("MOVE into it: %v", err)
	}
	if _, err := c.Simple("COPY Test . 0 M.3.A Other . -1 0"); err != nil {
		t.Errorf("COPY out of it: %v", err)
	}
	if _, err := c.Simple("DELETE_ROOT Test"); code(err) != locked {
		t.Errorf("DELETE_ROOT: %v", err)
	}
	if got, err := c.Get("Test", nil, 0, "M.3.A"); err != nil || string(got) != "three" {
		t.Errorf("GET: %q %v", got, err)
	}
	if l, err := c.List("Test", nil, 0, -1); err != nil || l.Count != 1 {
		t.Errorf("LIST: %+v %v", l, err)
	}
	if _, err := c.Simple("PURGE 0"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Simple("TRASH_ENTRY Test " + trashed); err != nil {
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
	if _, err := c.Simple("IMPORT Test replace " + in); err != nil {
		t.Errorf("IMPORT replace into a locked area: %v", err)
	}
	r, err := c.Do("LOCKS")
	if err != nil {
		t.Fatal(err)
	}
	lines, _ := r.Lines(int(r.Int(0)))
	r.Close()
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "board:Test sysop ") || !strings.HasSuffix(lines[0], "\trestoring it") {
		t.Errorf("LOCKS: %q", lines)
	}
	if w, err := c.Simple("UNLOCK_ROOT Test"); err != nil || w[0] != "1" {
		t.Fatalf("UNLOCK_ROOT: %v %v", w, err)
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.2.A", "second"), []byte("x")); err != nil {
		t.Errorf("ADD after unlocking: %v", err)
	}
}

func TestRunning(t *testing.T) {
	s := New(Config{}, nil)
	if got := s.Running(); got != "" {
		t.Fatalf("idle: %q", got)
	}
	long := strings.Repeat("x", 100)
	s.running[&request{args: []string{"VERIFY", "fix"}}] = time.Now().Add(-time.Minute)
	s.running[&request{args: []string{"GET", long}}] = time.Now()
	got := s.Running()
	if !strings.HasPrefix(got, "2 commands: VERIFY fix (1m0s), GET x") || !strings.Contains(got, "...") {
		t.Fatalf("got %q", got)
	}
}
