// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cockroachdb/pebble"
)

type testEnv struct {
	s     *Store
	cache *FileCache
	root  string
	now   time.Time
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	root := t.TempDir()
	e := &testEnv{cache: NewFileCache(root), root: root, now: time.Unix(1700000000, 0)}
	s, err := Open(Options{
		Dir:    DBPath(DefaultDir(root)),
		Cache:  e.cache,
		NoSync: true,
		Logf:   t.Logf,
		Now:    func() time.Time { return e.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	e.s = s
	return e
}

func hdr(owner, title string, mode uint16) Header {
	var h Header
	h.SetOwner(owner)
	h.SetTitle([]byte(title))
	h.SetFilemode(mode)
	return h
}

func (e *testEnv) create(t *testing.T, box, title, content string) *Mail {
	t.Helper()
	m, err := e.s.Create(CreateRequest{Mailbox: box, Creator: "alice", Recipient: box,
		Owner: "alice", Title: title, Content: []byte(content)})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (e *testEnv) dirNames(t *testing.T, box string) []string {
	t.Helper()
	hs, err := e.cache.ReadDir(box)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := range hs {
		out = append(out, hs[i].Filename())
	}
	return out
}

func (e *testEnv) verify(t *testing.T) {
	t.Helper()
	rep, err := e.s.Verify(false)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK {
		t.Fatalf("verify: %v", rep.Problems)
	}
}

func fileContent(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCreateListGet(t *testing.T) {
	e := newEnv(t)
	m1 := e.create(t, "Bob", "hello", "first")
	m2 := e.create(t, "bob", "again", "second")
	if m1.ID >= m2.ID || m2.Mailbox != "Bob" {
		t.Fatalf("ids %d %d, mailbox %q", m1.ID, m2.ID, m2.Mailbox)
	}
	if m1.ListDate() == "" || m1.Published == 0 || fileTime(m1.Filename()) == 0 {
		t.Errorf("stamp: %q %d", m1.ListDate(), m1.Published)
	}
	if m1.Owner != "alice" || m1.Title != "hello" || m1.FileSize != 5 {
		t.Errorf("fields: %q %q %d", m1.Owner, m1.Title, m1.FileSize)
	}
	if got := fileContent(t, e.cache.Path("Bob", m1.Filename())); got != "first" {
		t.Errorf("file = %q", got)
	}
	if got := e.dirNames(t, "Bob"); len(got) != 2 || got[0] != m1.Filename() || got[1] != m2.Filename() {
		t.Errorf(".DIR = %v", got)
	}
	if e.cache.Alerts("Bob") != 2 {
		t.Errorf("alerts = %d", e.cache.Alerts("Bob"))
	}
	m, data, err := e.s.Get("BOB", m2.Filename())
	if err != nil || string(data) != "second" || m.ID != m2.ID || m.Creator != "alice" {
		t.Fatalf("get: %v %q %+v", err, data, m)
	}
	total, ms, err := e.s.List("bob", false, false, 1, 5)
	if err != nil || total != 2 || len(ms) != 1 || ms[0].ID != m2.ID {
		t.Fatalf("list: %v %d %v", err, total, ms)
	}
	st, _ := e.s.Stat("bob")
	if st != (Stats{Mails: 2, Unread: 2, Bytes: 11}) {
		t.Errorf("stat = %+v", st)
	}
	if _, _, err := e.s.Get("bob", "M.1.A.000"); !errors.Is(err, ErrNotFound) {
		t.Errorf("get missing: %v", err)
	}
	// Created read: no alert.
	if _, err := e.s.Create(CreateRequest{Mailbox: "Bob", Owner: "Bob", Title: "saved", Filemode: FileRead,
		Content: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	if e.cache.Alerts("Bob") != 2 {
		t.Errorf("alerts after a read mail = %d", e.cache.Alerts("Bob"))
	}
	if _, err := e.s.Create(CreateRequest{Mailbox: "../x", Content: []byte("x")}); !errors.Is(err, ErrBadRequest) {
		t.Errorf("bad mailbox: %v", err)
	}
	e.verify(t)
}

func TestCopyOfAndEdit(t *testing.T) {
	e := newEnv(t)
	orig := e.create(t, "Bob", "hi", "shared content")
	cp, err := e.s.Create(CreateRequest{Mailbox: "Alice", Creator: "Alice", Recipient: "Bob",
		Owner: "Bob", Title: "hi", Filemode: FileRead, CopyOf: &Ref{"bob", orig.Filename()}})
	if err != nil {
		t.Fatal(err)
	}
	if cp.CopyOf != orig.ID || cp.Blob != orig.Blob || cp.Size != orig.Size {
		t.Fatalf("copy: %+v", cp)
	}
	p1, p2 := e.cache.Path("Bob", orig.Filename()), e.cache.Path("Alice", cp.Filename())
	fi1, _ := os.Stat(p1)
	fi2, _ := os.Stat(p2)
	if !os.SameFile(fi1, fi2) {
		t.Errorf("copy is not a hard link")
	}
	meta, _, _ := readBlobMeta(e.s.db, orig.Blob)
	if meta.refs != 2 {
		t.Errorf("refs = %d", meta.refs)
	}
	// Editing one copy leaves the other.
	m, err := e.s.Edit("alice", cp.Filename(), EditRequest{Owner: "Bob", Title: "edited",
		Filemode: FileRead, Content: []byte("new content")})
	if err != nil {
		t.Fatal(err)
	}
	if m.Filename() != cp.Filename() || m.Title != "edited" || m.Updated == 0 {
		t.Errorf("edit: %+v", m)
	}
	if fileContent(t, p1) != "shared content" || fileContent(t, p2) != "new content" {
		t.Errorf("files: %q %q", fileContent(t, p1), fileContent(t, p2))
	}
	hs, _ := e.cache.ReadDir("Alice")
	if string(hs[0].Title()) != "edited" {
		t.Errorf(".DIR title %q", hs[0].Title())
	}
	if meta, _, _ := readBlobMeta(e.s.db, orig.Blob); meta.refs != 1 {
		t.Errorf("refs after edit = %d", meta.refs)
	}
	// Header only.
	if m, err = e.s.Edit("Alice", cp.Filename(), EditRequest{Owner: "Bob", Title: "t2"}); err != nil || m.Size != 11 {
		t.Fatalf("edit header: %v %+v", err, m)
	}
	// A copy of a mail whose file is gone gets the content written.
	os.Remove(p1)
	cp2, err := e.s.Create(CreateRequest{Mailbox: "Carol", CopyOf: &Ref{"Bob", orig.Filename()}})
	if err != nil {
		t.Fatal(err)
	}
	if fileContent(t, e.cache.Path("Carol", cp2.Filename())) != "shared content" {
		t.Errorf("copy without source file")
	}
	if _, err := e.s.Create(CreateRequest{Mailbox: "Carol", CopyOf: &Ref{"Bob", "M.1.A.000"}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("copy of missing: %v", err)
	}
	e.verify(t)
}

func TestModes(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, "Bob", "a", "1")
	e.create(t, "Bob", "b", "2")
	n, err := e.s.MarkRead("Bob", a.Filename(), true)
	if err != nil || n != 1 {
		t.Fatalf("mark: %v %d", err, n)
	}
	if n, _ := e.s.MarkRead("Bob", a.Filename(), true); n != 0 {
		t.Errorf("mark again: %d", n)
	}
	if n, _ := e.s.MarkRead("Bob", "*", true); n != 1 {
		t.Errorf("mark all: %d", n)
	}
	hs, _ := e.cache.ReadDir("Bob")
	if hs[0].Filemode()&FileRead == 0 || hs[1].Filemode()&FileRead == 0 {
		t.Errorf(".DIR modes %x %x", hs[0].Filemode(), hs[1].Filemode())
	}
	total, _, _ := e.s.List("Bob", false, true, 0, 0)
	if total != 0 {
		t.Errorf("unread = %d", total)
	}
	m, err := e.s.SetModes("Bob", a.Filename(), FileMarked|FileReplied, FileRead)
	if err != nil || m.Filemode() != FileMarked|FileReplied || m.Read || !m.Marked {
		t.Fatalf("modes: %v %x", err, m.Filemode())
	}
	hs, _ = e.cache.ReadDir("Bob")
	if hs[0].Filemode() != FileMarked|FileReplied {
		t.Errorf(".DIR mode %x", hs[0].Filemode())
	}
	if _, err := e.s.SetModes("Bob", "M.9.A.000", 1, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("modes of missing: %v", err)
	}
}

func TestTrash(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, "Bob", "a", "aaa")
	b := e.create(t, "Bob", "b", "bbb")
	c := e.create(t, "Bob", "c", "ccc")
	n, err := e.s.Delete("bob", "Bob", []string{a.Filename(), c.Filename(), "M.0.A.000", a.Filename()})
	if err != nil || n != 2 {
		t.Fatalf("delete: %v %d", err, n)
	}
	if got := e.dirNames(t, "Bob"); len(got) != 1 || got[0] != b.Filename() {
		t.Errorf(".DIR = %v", got)
	}
	if _, err := os.Stat(e.cache.Path("Bob", a.Filename())); !os.IsNotExist(err) {
		t.Errorf("file of a deleted mail: %v", err)
	}
	total, ms, _ := e.s.List("Bob", true, false, 0, 0)
	if total != 2 || ms[0].DeletedBy != "Bob" || ms[0].DeletedAt != e.now.Unix() || ms[0].ID != c.ID {
		t.Fatalf("trash: %d %+v", total, ms)
	}
	if st, _ := e.s.Stat("Bob"); st.Mails != 1 || st.Trash != 2 {
		t.Errorf("stat %+v", st)
	}
	// In the trash: readable, not editable.
	if _, data, err := e.s.Get("Bob", a.Filename()); err != nil || string(data) != "aaa" {
		t.Errorf("get from trash: %v %q", err, data)
	}
	if _, err := e.s.Edit("Bob", a.Filename(), EditRequest{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("edit in trash: %v", err)
	}
	m, err := e.s.Restore("Bob", a.Filename())
	if err != nil || m.Deleted || m.DeletedBy != "" {
		t.Fatalf("restore: %v %+v", err, m)
	}
	if got := e.dirNames(t, "Bob"); len(got) != 2 || got[0] != a.Filename() {
		t.Errorf(".DIR after restore = %v", got)
	}
	if fileContent(t, e.cache.Path("Bob", a.Filename())) != "aaa" {
		t.Errorf("restored file")
	}
	if _, err := e.s.Restore("Bob", a.Filename()); !errors.Is(err, ErrNotFound) {
		t.Errorf("restore again: %v", err)
	}
	if _, err := e.s.Purge("Bob", b.Filename()); !errors.Is(err, ErrNotFound) {
		t.Errorf("purge of inbox: %v", err)
	}
	// Purge by age.
	e.s.Delete("Bob", "", []string{b.Filename()})
	e.now = e.now.Add(10 * 86400 * time.Second)
	e.s.Delete("Bob", "", []string{a.Filename()})
	if _, ms, _ := e.s.List("Bob", true, false, 0, 0); len(ms) != 3 || ms[0].ID != a.ID || ms[1].ID != c.ID {
		t.Errorf("trash order: %+v", ms)
	}
	if n, err := e.s.PurgeOlder(5); err != nil || n != 2 {
		t.Errorf("purge older: %v %d", err, n)
	}
	if _, _, err := e.s.Get("Bob", c.Filename()); !errors.Is(err, ErrNotFound) {
		t.Errorf("purged: %v", err)
	}
	if n, err := e.s.Purge("Bob", a.Filename()); err != nil || n != 1 {
		t.Errorf("purge: %v %d", err, n)
	}
	if _, found, _ := readBlobMeta(e.s.db, a.Blob); found {
		t.Errorf("content of a purged mail is kept")
	}
	if n, _ := e.s.Purge("Bob", a.Filename()); n != 0 {
		t.Errorf("purge again: %d", n)
	}
	e.verify(t)
}

func writeHome(t *testing.T, e *testEnv, box string, mails map[string]string, order []Header) {
	t.Helper()
	home := filepath.Join(e.root, "home", box[:1], box)
	os.MkdirAll(home, 0755)
	for name, content := range mails {
		os.WriteFile(filepath.Join(home, name), []byte(content), 0644)
	}
	if err := e.cache.WriteDir(box, order); err != nil {
		t.Fatal(err)
	}
}

func named(name, owner string, modified int64, mode uint16) Header {
	h := hdr(owner, "t "+name, mode)
	h.SetFilename(name)
	h.SetModified(modified)
	return h
}

func TestImportRender(t *testing.T) {
	e := newEnv(t)
	writeHome(t, e, "Bob", map[string]string{
		"M.1600000000.A.001": "one",
		"M.1600000001.A.002": "two",
		"old":                "three",
	}, []Header{
		named("M.1600000000.A.001", "alice", 0, FileRead),
		named("M.1599999999.A.003", "gone", 0, 0), // no file
		named("M.1600000001.A.002", "x@example.org", 0, 0),
		named("old", "carol.", 1500000000, 0),
	})
	n, missing, err := e.s.Import("Bob", false, false)
	if err != nil || n != 3 || missing != 1 {
		t.Fatalf("import: %v %d %d", err, n, missing)
	}
	_, ms, _ := e.s.List("Bob", false, false, 0, 0)
	if len(ms) != 3 || ms[0].Creator != "alice" || ms[1].Creator != "" || ms[2].Creator != "" ||
		ms[0].Recipient != "Bob" || ms[0].Published != 1600000000 || ms[2].Published != 1500000000 ||
		!ms[0].Read || ms[0].Owner != "alice" || ms[0].Title != "t M.1600000000.A.001" ||
		ms[2].Updated != 0 {
		t.Fatalf("imported %+v %+v %+v", ms[0], ms[1], ms[2])
	}
	if got := e.dirNames(t, "Bob"); len(got) != 3 || got[1] != "M.1600000001.A.002" {
		t.Errorf(".DIR = %v", got)
	}
	if _, _, err := e.s.Import("bob", false, false); !errors.Is(err, ErrMailboxExists) {
		t.Errorf("import again: %v", err)
	}
	// Replace: records again from the cache.
	os.Remove(e.cache.Path("Bob", "old"))
	if n, missing, err = e.s.Import("Bob", true, false); err != nil || n != 2 || missing != 1 {
		t.Fatalf("replace: %v %d %d", err, n, missing)
	}
	if _, found, _ := readBlobMeta(e.s.db, HashContent([]byte("three"))); found {
		t.Errorf("content of a replaced record kept")
	}
	// Render restores files and .DIR.
	os.Remove(e.cache.Path("Bob", "M.1600000000.A.001"))
	e.cache.WriteDir("Bob", nil)
	n, restored, err := e.s.Render("Bob")
	if err != nil || n != 2 || restored != 1 {
		t.Fatalf("render: %v %d %d", err, n, restored)
	}
	if got := e.dirNames(t, "Bob"); len(got) != 2 {
		t.Errorf(".DIR = %v", got)
	}
	if fileContent(t, e.cache.Path("Bob", "M.1600000000.A.001")) != "one" {
		t.Errorf("restored file")
	}
	if _, _, err := e.s.Render("Nobody"); !errors.Is(err, ErrNoMailbox) {
		t.Errorf("render of none: %v", err)
	}
	// An empty or missing .DIR imports nothing.
	if n, _, err := e.s.Import("Empty", false, false); err != nil || n != 0 {
		t.Errorf("import empty: %v %d", err, n)
	}
	e.verify(t)
}

func TestImportLarge(t *testing.T) {
	e := newEnv(t)
	mails := map[string]string{}
	var order []Header
	big := bytes.Repeat([]byte("0123456789abcdef"), (3*ChunkSize)/16+7)
	for i := 0; i < importBatchMails+10; i++ {
		name := fmt.Sprintf("M.%d.A.%03X", 1600000000+i, i%0x1000)
		content := fmt.Sprintf("mail %d", i%50) // shared contents
		if i == 5 {
			content = string(big)
		}
		mails[name] = content
		order = append(order, named(name, "alice", 0, 0))
	}
	writeHome(t, e, "Bob", mails, order)
	n, missing, err := e.s.Import("Bob", false, false)
	if err != nil || n != len(order) || missing != 0 {
		t.Fatalf("import: %v %d %d", err, n, missing)
	}
	_, data, err := e.s.Get("Bob", order[5].Filename())
	if err != nil || !bytes.Equal(data, big) {
		t.Fatalf("big mail: %v %d", err, len(data))
	}
	rep, _ := e.s.Verify(false)
	if !rep.OK || rep.Records != len(order) || rep.Blobs != 51 {
		t.Errorf("verify: %+v", rep)
	}
}

func TestExport(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, "Bob", "a", "kept")
	b := e.create(t, "Bob", "b", "trashed")
	c := e.create(t, "Bob", "c", "there")
	e.s.Delete("Bob", "Bob", []string{b.Filename()})
	dir := filepath.Join(t.TempDir(), "purged", "Bob")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	// A file already in the home is left as it is.
	if err := os.WriteFile(filepath.Join(dir, c.Filename()), []byte("mine"), 0644); err != nil {
		t.Fatal(err)
	}
	n, written, err := e.s.Export("bob", dir)
	if err != nil || n != 2 || written != 1 {
		t.Fatalf("export: %v %d %d", err, n, written)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, a.Filename())); string(got) != "kept" {
		t.Errorf("exported = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, c.Filename())); string(got) != "mine" {
		t.Errorf("overwritten = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, b.Filename())); err == nil {
		t.Errorf("the trash was exported")
	}
	if _, _, err := e.s.Export("carol", dir); !errors.Is(err, ErrNoMailbox) {
		t.Errorf("export of none: %v", err)
	}
	if _, _, err := e.s.Export("bob", "relative"); !errors.Is(err, ErrBadRequest) {
		t.Errorf("relative dir: %v", err)
	}
}

func TestDropRename(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, "Bob", "a", "x")
	e.create(t, "Carol", "c", "x")
	if n, err := e.s.Rename("Bob", "Dave"); err != nil || n != 1 {
		t.Fatalf("rename: %v %d", err, n)
	}
	if _, err := e.s.Rename("Dave", "carol"); !errors.Is(err, ErrMailboxExists) {
		t.Errorf("rename onto: %v", err)
	}
	if _, err := e.s.Rename("Bob", "Erin"); !errors.Is(err, ErrNoMailbox) {
		t.Errorf("rename of none: %v", err)
	}
	m, _, err := e.s.Get("dave", a.Filename())
	if err != nil || m.Mailbox != "Dave" || m.Recipient != "Dave" {
		t.Fatalf("renamed: %v %+v", err, m)
	}
	if n, err := e.s.Rename("Dave", "DAVE"); err != nil || n != 1 {
		t.Errorf("rename case: %v %d", err, n)
	}
	boxes, _ := e.s.Mailboxes()
	if len(boxes) != 2 || boxes[0] != "Carol" || boxes[1] != "DAVE" {
		t.Errorf("mailboxes = %v", boxes)
	}
	if n, err := e.s.Drop("carol"); err != nil || n != 1 {
		t.Errorf("drop: %v %d", err, n)
	}
	if _, err := e.s.Drop("carol"); !errors.Is(err, ErrNoMailbox) {
		t.Errorf("drop again: %v", err)
	}
	if meta, _, _ := readBlobMeta(e.s.db, a.Blob); meta.refs != 1 {
		t.Errorf("refs = %d", meta.refs)
	}
	e.verify(t)
}

func TestVerifyFix(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, "Bob", "a", "x")
	e.create(t, "Bob", "b", "y")
	// Break things: a wrong count, a stray file key, a missing id key.
	meta, _, _ := readBlobMeta(e.s.db, a.Blob)
	meta.refs = 5
	e.s.db.Set(blobKey(a.Blob), meta.encode(), pebble.Sync)
	e.s.db.Set(fileKey(boxKey("bob", 0), "M.stray"), be64(999), pebble.Sync)
	e.s.db.Delete(idKey(a.ID), pebble.Sync)
	var junk BlobID
	junk[0] = 1
	e.s.db.Set(blobKey(junk), blobMeta{refs: 1, size: 0}.encode(), pebble.Sync)
	rep, err := e.s.Verify(false)
	if err != nil || rep.OK || len(rep.Problems) != 4 {
		t.Fatalf("verify: %v %+v", err, rep)
	}
	if rep, err = e.s.Verify(true); err != nil || rep.OK {
		t.Fatalf("fix: %v %+v", err, rep)
	}
	e.verify(t)
}

func TestVerifyProgress(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, "Bob", "a", "x")
	e.create(t, "Amy", "b", "y")
	// An id key naming another mailbox, counts of a mailbox with no mail.
	e.s.db.Set(idKey(a.ID), []byte(boxKey("amy", 0)), pebble.Sync)
	e.s.db.Set(statsKey(boxKey("cat", 0)), Stats{Mails: 1}.encode(), pebble.Sync)
	var lines []string
	logf := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	rep, err := e.s.VerifyProgress(false, logf)
	if err != nil || rep.OK || len(rep.Problems) != 2 {
		t.Fatalf("verify: %v %+v", err, rep)
	}
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "verify: records: 2 in ") {
		t.Errorf("progress: %q", lines)
	}
	if rep, err = e.s.Verify(true); err != nil || rep.OK {
		t.Fatalf("fix: %v %+v", err, rep)
	}
	e.verify(t)
}

func TestVerifyChunks(t *testing.T) {
	e := newEnv(t)
	e.create(t, "Bob", "a", "x")
	big := e.create(t, "Bob", "b", strings.Repeat("y", 2*ChunkSize+10))
	c := e.create(t, "Amy", "c", "z")
	e.create(t, "Amy", "d", "x")
	e.verify(t)
	meta := func(h BlobID) blobMeta {
		m, _, _ := readBlobMeta(e.s.db, h)
		return m
	}
	e.s.db.Delete(chunkKey(meta(big.Blob).id, 1), pebble.Sync)
	e.s.db.Delete(chunkKey(meta(c.Blob).id, 0), pebble.Sync)
	rep, err := e.s.Verify(false)
	if err != nil || rep.OK || len(rep.Problems) != 2 {
		t.Fatalf("verify: %v %+v", err, rep)
	}
	got := strings.Join(rep.Problems, "\n")
	for _, want := range []string{
		fmt.Sprintf("content %s has %d of %d bytes", big.Blob, ChunkSize+10, 2*ChunkSize+10),
		fmt.Sprintf("content %s has 0 of 1 bytes", c.Blob),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("problems %q, want %q", got, want)
		}
	}
}

func TestVerifyEstimate(t *testing.T) {
	e := newEnv(t)
	var ms []*Mail
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		b := make([]byte, 16<<10)
		for i := range b {
			b[i] = 'a' + byte(rnd.IntN(26))
		}
		ms = append(ms, e.create(t, "Bob", "a", string(b)))
	}
	if err := e.s.db.Flush(); err != nil {
		t.Fatal(err)
	}
	p := &verifyProgress{db: e.s.db}
	p.begin("chunks", pChunk)
	meta, _, _ := readBlobMeta(e.s.db, ms[100].Blob)
	got := p.estimate(chunkKey(meta.id, 0), time.Minute)
	if !strings.HasPrefix(got, ", ") || !strings.Contains(got, "%, about ") {
		t.Fatalf("estimate = %q", got)
	}
	var pct float64
	fmt.Sscanf(got, ", %f%%", &pct)
	if pct < 30 || pct > 70 {
		t.Errorf("estimate = %q", got)
	}
}

func TestIDSet(t *testing.T) {
	ids := idSet{}
	for _, id := range []uint64{0, 63, 64, 65535, 65536, 1 << 62} {
		ids.add(id)
	}
	for _, id := range []uint64{0, 63, 64, 65535, 65536, 1 << 62} {
		if !ids.has(id) {
			t.Errorf("has(%d) = false", id)
		}
	}
	for _, id := range []uint64{1, 62, 65537, 1<<62 + 1} {
		if ids.has(id) {
			t.Errorf("has(%d) = true", id)
		}
	}
	if len(ids) != 3 {
		t.Errorf("%d pages", len(ids))
	}
}

func TestBackupReopen(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, "Bob", "a", "x")
	dest := filepath.Join(e.root, "backup", "b1")
	if err := e.s.Checkpoint(dest); err != nil {
		t.Fatal(err)
	}
	b, err := OpenBackup(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, data, err := b.Get("Bob", a.Filename()); err != nil || string(data) != "x" {
		t.Errorf("backup get: %v %q", err, data)
	}
	// Ids continue after a reopen.
	dir := e.s.opts.Dir
	e.s.Close()
	s, err := Open(Options{Dir: dir, Cache: e.cache, NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m, err := s.Create(CreateRequest{Mailbox: "Bob", Content: []byte("y")})
	if err != nil || m.ID <= a.ID {
		t.Errorf("after reopen: %v %+v", err, m)
	}
}

func TestRecord(t *testing.T) {
	m := &Mail{ID: 7, FileSize: 9, Published: 10, Updated: 11, DeletedAt: 12, Deleted: true,
		Creator: "a", Recipient: "b", DeletedBy: "abcdefghijklmnopqrstu", File: "M.1.A.001",
		Owner: "o", Title: "\u6a19\u984c \U000F00A4", Read: true, Marked: true, Money: 5}
	b := m.Record()
	if len(b) != RecordFixed+9+5+1+len(m.Title)+1+1+21 {
		t.Fatalf("size %d", len(b))
	}
	d, err := ReadRecord(bytes.NewReader(b))
	if err != nil || d.ID != 7 || d.FileSize != 9 || d.Published != 10 || d.Updated != 11 ||
		d.DeletedAt != 12 || d.Creator != "a" || d.Recipient != "b" ||
		d.DeletedBy != m.DeletedBy || !d.Deleted || d.File != m.File || d.Owner != "o" ||
		d.Title != m.Title || !d.Read || !d.Marked || d.Replied || d.Money != 5 {
		t.Errorf("decoded %+v", d)
	}
	if _, err := ReadRecord(bytes.NewReader(b[:len(b)-1])); err == nil {
		t.Error("short record read")
	}
}

// fixedCache stamps the names given first, to test collisions.
type fixedCache struct {
	*FileCache
	names []string
}

func (c *fixedCache) Stamp(box string, h *Header) (string, error) {
	if len(c.names) == 0 {
		return c.FileCache.Stamp(box, h)
	}
	name := c.names[0]
	c.names = c.names[1:]
	*h = Header{}
	h.SetFilename(name)
	p := c.Path(box, name)
	os.MkdirAll(filepath.Dir(p), 0755)
	return p, os.WriteFile(p, nil, 0644)
}

func TestStampSkipsTrash(t *testing.T) {
	e := newEnv(t)
	fc := &fixedCache{FileCache: e.cache, names: []string{"M.1.A.001", "M.1.A.001", "M.2.A.002"}}
	e.s.cache = fc
	a := e.create(t, "Bob", "a", "x")
	e.s.Delete("Bob", "", []string{a.Filename()})
	b := e.create(t, "Bob", "b", "y")
	if b.Filename() != "M.2.A.002" {
		t.Errorf("stamped %s", b.Filename())
	}
	if _, err := os.Stat(e.cache.Path("Bob", "M.1.A.001")); !os.IsNotExist(err) {
		t.Errorf("taken name left: %v", err)
	}
}

func TestConcurrent(t *testing.T) {
	e := newEnv(t)
	var wg sync.WaitGroup
	boxes := []string{"Bob", "Carol", "Dave", "Erin"}
	for _, box := range boxes {
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func(box string, i int) {
				defer wg.Done()
				m, err := e.s.Create(CreateRequest{Mailbox: box, Content: []byte(fmt.Sprintf("c%d", i%3))})
				if err != nil {
					t.Error(err)
					return
				}
				if i%2 == 0 {
					e.s.Delete(box, "", []string{m.Filename()})
				}
			}(box, i)
		}
	}
	wg.Wait()
	for _, box := range boxes {
		st, _ := e.s.Stat(box)
		if st.Mails != 5 || st.Trash != 5 || len(e.dirNames(t, box)) != 5 {
			t.Errorf("%s: %+v %v", box, st, e.dirNames(t, box))
		}
	}
	n, err := e.s.PurgeOlder(0)
	if err != nil || n != 20 {
		t.Errorf("purge: %v %d", err, n)
	}
	e.verify(t)
}

func TestAccounts(t *testing.T) {
	e := newEnv(t)
	accounts := map[string]uint32{"bob": 100}
	e.s.opts.Published = func(box string) (uint32, error) {
		if p, ok := accounts[lower(box)]; ok {
			return p, nil
		}
		return 0, errorf(ErrNoMailbox, "%s", box)
	}
	a := e.create(t, "Bob", "a", "x")
	if a.MailboxPublished != 100 {
		t.Fatalf("published %d", a.MailboxPublished)
	}
	// A new account of the same userid sees none of the mails before.
	accounts["bob"] = 200
	if n, _, err := e.s.List("Bob", false, false, 0, 0); err != nil || n != 0 {
		t.Fatalf("list: %d %v", n, err)
	}
	if _, _, err := e.s.Get("Bob", a.Filename()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get: %v", err)
	}
	e.create(t, "Bob", "b", "x")
	if rep, err := e.s.Verify(false); err != nil || rep.OK || len(rep.Problems) != 1 {
		t.Fatalf("verify: %v %+v", err, rep)
	}
	if _, err := e.s.Verify(true); err != nil {
		t.Fatal(err)
	}
	e.verify(t)
	if n, _, err := e.s.List("Bob", false, false, 0, 0); err != nil || n != 1 {
		t.Fatalf("list after fix: %d %v", n, err)
	}
	delete(accounts, "bob")
	if _, err := e.s.Create(CreateRequest{Mailbox: "Bob", Content: []byte("y")}); !errors.Is(err, ErrNoMailbox) {
		t.Fatalf("create without an account: %v", err)
	}
	if n, err := e.s.Drop("bob"); err != nil || n != 1 {
		t.Fatalf("drop: %d %v", n, err)
	}
	e.verify(t)
}

func TestNoMailFiles(t *testing.T) {
	e := newEnv(t)
	m1 := e.create(t, "Tester", "kept", "one")
	// Pruned: the file goes, .DIR and the content stay.
	if n, err := e.s.PruneFiles("Tester"); err != nil || n != 1 {
		t.Fatalf("prune: %d %v", n, err)
	}
	if _, err := os.Stat(e.cache.Path("Tester", m1.Filename())); !os.IsNotExist(err) {
		t.Fatalf("file kept: %v", err)
	}
	if _, data, err := e.s.Get("Tester", m1.Filename()); err != nil || string(data) != "one" {
		t.Fatalf("get: %q %v", data, err)
	}

	e.s.opts.NoMailFiles = true
	m2 := e.create(t, "Tester", "new", "two")
	if _, err := os.Stat(e.cache.Path("Tester", m2.Filename())); !os.IsNotExist(err) {
		t.Fatalf("file written: %v", err)
	}
	if m2.FileSize != 3 || m2.Filename() == m1.Filename() {
		t.Fatalf("created %+v", m2)
	}
	if got := e.dirNames(t, "Tester"); len(got) != 2 || got[1] != m2.Filename() {
		t.Fatalf(".DIR %v", got)
	}
	if _, err := e.s.Delete("Tester", "alice", []string{m2.Filename()}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Restore("Tester", m2.Filename()); err != nil {
		t.Fatal(err)
	}
	if _, restored, err := e.s.Render("Tester"); err != nil || restored != 0 {
		t.Fatalf("render: %d %v", restored, err)
	}
	if _, err := os.Stat(e.cache.Path("Tester", m2.Filename())); !os.IsNotExist(err) {
		t.Fatalf("file restored: %v", err)
	}
	if m, err := e.s.Find("Tester", m2.Filename()); err != nil || m.Blob != HashContent([]byte("two")) {
		t.Fatalf("find: %+v %v", m, err)
	}
	e.verify(t)
}

// A mailbox imported while the site still runs on its files, and changed
// before mailbox.svc takes it, is imported again by its first command.
func TestOnlineImport(t *testing.T) {
	e := newEnv(t)
	writeHome(t, e, "Carol", map[string]string{"M.1600000000.A.001": "one"},
		[]Header{named("M.1600000000.A.001", "alice", 0, 0)})
	writeHome(t, e, "Dave", map[string]string{"M.1600000000.A.001": "one"},
		[]Header{named("M.1600000000.A.001", "alice", 0, 0),
			named("M.1600000002.A.002", "gone", 0, 0)})
	for _, box := range []string{"Carol", "Dave"} {
		if _, _, err := e.s.Import(box, false, false); err != nil {
			t.Fatal(err)
		}
	}
	// Dave's .DIR keeps the record without a file until Dave is live.
	if got := e.dirNames(t, "Dave"); len(got) != 2 {
		t.Fatalf("Dave's .DIR written by the import: %v", got)
	}
	// mbbsd without CONFIG_MAILBOX gives Carol another mail meanwhile.
	time.Sleep(10 * time.Millisecond)
	writeHome(t, e, "Carol", map[string]string{"M.1600000001.A.002": "two"},
		[]Header{named("M.1600000000.A.001", "alice", 0, 0),
			named("M.1600000001.A.002", "bob", 0, 0)})
	if n, _, err := e.s.List("Carol", false, false, 0, 0); err != nil || n != 2 {
		t.Fatalf("Carol: %d %v", n, err)
	}
	if n, _, err := e.s.List("Dave", false, false, 0, 0); err != nil || n != 1 {
		t.Fatalf("Dave: %d %v", n, err)
	}
	if got := e.dirNames(t, "Dave"); len(got) != 1 {
		t.Fatalf("Dave's .DIR: %v", got)
	}
	if c := e.s.CacheCounters(false); c.Imports != 1 {
		t.Fatalf("imported again %d times", c.Imports)
	}
	// Live: changes of the files are not taken any more.
	writeHome(t, e, "Carol", nil, nil)
	if n, _, _ := e.s.List("Carol", false, false, 0, 0); n != 2 {
		t.Fatalf("live Carol imported again: %d", n)
	}

	// A home never imported: only with ImportOnUse.
	writeHome(t, e, "Erin", map[string]string{"M.1600000000.A.001": "one"},
		[]Header{named("M.1600000000.A.001", "alice", 0, 0)})
	if n, _, _ := e.s.List("Erin", false, false, 0, 0); n != 0 {
		t.Fatalf("Erin imported: %d", n)
	}
	writeHome(t, e, "Fay", map[string]string{"M.1600000000.A.001": "one"},
		[]Header{named("M.1600000000.A.001", "alice", 0, 0)})
	e.s.opts.ImportOnUse = true
	if n, _, err := e.s.List("Fay", false, false, 0, 0); err != nil || n != 1 {
		t.Fatalf("Fay: %d %v", n, err)
	}
	// A new mail to a mailbox not imported yet keeps the old ones.
	writeHome(t, e, "Gus", map[string]string{"M.1600000000.A.001": "one"},
		[]Header{named("M.1600000000.A.001", "alice", 0, 0)})
	e.create(t, "Gus", "new", "two")
	if n, _, _ := e.s.List("Gus", false, false, 0, 0); n != 2 {
		t.Fatalf("Gus: %d", n)
	}
	e.verify(t)
}

// After a restart, mailboxes live already (with a state or none) are made
// live without a write; an imported one still is written live.
func TestEnsureLiveWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.create(t, "Bob", "a", "aaa")
	writeHome(t, e, "Carol", map[string]string{"M.1600000000.A.001": "one"},
		[]Header{named("M.1600000000.A.001", "alice", 0, 0)})
	if _, _, err := e.s.Import("Carol", false, false); err != nil {
		t.Fatal(err)
	}
	lbox, _, _ := e.s.key("Dave")
	if err := e.s.setState(lbox, boxState{kind: stateLive}); err != nil {
		t.Fatal(err)
	}
	e.s.live.Clear()
	walIn := func() uint64 { return e.s.db.Metrics().WAL.BytesIn }
	before := walIn()
	for _, box := range []string{"Bob", "Dave"} {
		if _, err := e.s.Stat(box); err != nil {
			t.Fatal(err)
		}
	}
	if after := walIn(); after != before {
		t.Errorf("live mailboxes wrote %d bytes", after-before)
	}
	lbox, _, _ = e.s.key("Bob")
	if _, ok, _ := readState(e.s.db, lbox); ok {
		t.Errorf("Bob got a state")
	}
	if _, err := e.s.Stat("Carol"); err != nil {
		t.Fatal(err)
	}
	lbox, _, _ = e.s.key("Carol")
	if st, ok, _ := readState(e.s.db, lbox); !ok || st.kind != stateLive {
		t.Errorf("Carol: %c %v", st.kind, ok)
	}
}

// PurgeOlder skips mailboxes whose counts say the trash is empty, and
// reads the records of those without counts.
func TestPurgeOlderByStats(t *testing.T) {
	e := newEnv(t)
	for _, box := range []string{"Bob", "Carol"} {
		m := e.create(t, box, "a", "aaa")
		if _, err := e.s.Delete(box, box, []string{m.Filename()}); err != nil {
			t.Fatal(err)
		}
	}
	e.now = e.now.Add(10 * 86400 * time.Second)
	bob, _, _ := e.s.key("Bob")
	carol, _, _ := e.s.key("Carol")
	e.s.db.Set(statsKey(bob), Stats{}.encode(), pebble.Sync)
	e.s.db.Delete(statsKey(carol), pebble.Sync)
	if n, err := e.s.PurgeOlder(5); err != nil || n != 1 {
		t.Fatalf("purge older: %v %d", err, n)
	}
	if n, _, _ := e.s.List("Carol", true, false, 0, 0); n != 0 {
		t.Errorf("Carol's trash: %d", n)
	}
	if n, _, _ := e.s.List("Bob", true, false, 0, 0); n != 1 {
		t.Errorf("Bob's trash (counted empty): %d", n)
	}
}

func TestSearch(t *testing.T) {
	e := newEnv(t)
	send := func(box, creator, title, body string) *Mail {
		t.Helper()
		e.now = e.now.Add(time.Minute)
		m, err := e.s.Create(CreateRequest{Mailbox: box, Creator: creator, Recipient: box,
			Owner: creator, Title: title, Content: []byte(body)})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	t0 := e.now.Unix()
	m1 := send("Bob", "Spammer", "buy gold", "cheap promo link")
	m2 := send("Carol", "Spammer", "buy gold", "cheap promo link")
	m3 := send("Bob", "Alice", "hello", "nothing special")
	m4 := send("Carol", "Alice", "secret", "also mentions Promo inside")

	// By creator, newest first.
	got, err := e.s.Search(MailSearch{Creator: "spammer"})
	if err != nil || len(got) != 2 || got[0].ID != m2.ID || got[1].ID != m1.ID {
		t.Fatalf("by creator: %v %v", got, err)
	}
	// Keyword in title or body (case-insensitive), bounded by Since.
	got, err = e.s.Search(MailSearch{Keyword: "PROMO", Since: t0})
	if err != nil || len(got) != 3 || got[0].ID != m4.ID {
		t.Fatalf("keyword: %v %v", got, err)
	}
	// Title-only skips body matches.
	got, err = e.s.Search(MailSearch{Keyword: "promo", TitleOnly: true})
	if err != nil || len(got) != 0 {
		t.Fatalf("title-only: %v %v", got, err)
	}
	// Unbounded body search is refused.
	if _, err := e.s.Search(MailSearch{Keyword: "promo"}); err == nil {
		t.Fatal("unbounded body search allowed")
	}
	// Regexp + single mailbox.
	got, err = e.s.Search(MailSearch{Mailbox: "Bob", Pattern: regexp.MustCompile(`hel+o`)})
	if err != nil || len(got) != 1 || got[0].ID != m3.ID {
		t.Fatalf("regexp: %v %v", got, err)
	}
	// DeleteMails moves matches to their mailboxes' trash.
	spam, _ := e.s.Search(MailSearch{Creator: "Spammer"})
	if n, err := e.s.DeleteMails(spam, "sysop"); err != nil || n != 2 {
		t.Fatalf("delete: %d %v", n, err)
	}
	if got, _ := e.s.Search(MailSearch{Creator: "Spammer"}); len(got) != 0 {
		t.Fatalf("after delete: %v", got)
	}
	if got, _ := e.s.Search(MailSearch{Creator: "Spammer", ShowTrash: true}); len(got) != 2 {
		t.Fatalf("with trash: %v", got)
	}
	e.verify(t)
}

// The date listed is of when the mail came, whatever .DIR had (Big5 marks
// some put there); the date of .DIR is not kept.
func TestImportBig5Date(t *testing.T) {
	e := newEnv(t)
	h := named("M.1600000000.A.001", "alice", 0, 0)
	h.SetDate("\xa1\xb9\xa1\xb9") // two Big5 stars
	writeHome(t, e, "Bob", map[string]string{"M.1600000000.A.001": "one"}, []Header{h})
	if _, _, err := e.s.Import("Bob", false, false); err != nil {
		t.Fatal(err)
	}
	m, err := e.s.Find("Bob", "M.1600000000.A.001")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Header(e.s.Codec()); got.Date() != listDate(1600000000) {
		t.Errorf("listed %q", got.Date())
	}
}
