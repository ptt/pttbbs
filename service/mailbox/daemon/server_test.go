// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pttbbs/filecache"
	"pttbbs/mailbox/client"
	"pttbbs/mailbox/store"
	"pttbbs/svcstats"
)

// fakeBBS knows the users, by their registered ids.
type fakeBBS struct{ users map[string]bool }

func (f *fakeBBS) LoadMailUser(userid string) (int, string, bool) {
	for id, rejects := range f.users {
		if strings.EqualFold(id, userid) {
			return 1, id, rejects
		}
	}
	return 0, "", false
}

type boxEnv struct {
	s     *Server
	bbs   *fakeBBS
	cache *store.FileCache
	cl    *client.Client
	home  string
}

func newBoxEnv(t *testing.T) *boxEnv {
	t.Helper()
	// Short: UNIX socket paths are limited.
	home, err := os.MkdirTemp("", "mbox")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	os.MkdirAll(filepath.Join(home, "etc"), 0755)
	cache := store.NewFileCache(home)
	st, err := store.Open(store.Options{Dir: store.DBPath(store.DefaultDir(home)),
		Cache: cache, NoSync: true, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	bbs := &fakeBBS{users: map[string]bool{"Tester": false, "Alice": false}}
	s, err := NewServer(Config{
		Socket:  filepath.Join(home, "box.sock"),
		DataDir: store.DefaultDir(home),
		Store:   st,
	}, bbs)
	if err != nil {
		t.Fatal(err)
	}
	l, err := listen(s.cfg.Socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		close(s.stop)
		l.Close()
		st.Close()
	})
	go s.serve(l)
	return &boxEnv{s: s, bbs: bbs, cache: cache, home: home,
		cl: &client.Client{Socket: s.cfg.Socket, Timeout: 10 * time.Second}}
}

func boxHeader(owner, title string, mode uint16) store.Header {
	var h store.Header
	h.SetOwner(owner)
	h.SetTitle([]byte(title))
	h.SetFilemode(mode)
	return h
}

func TestBoxCommands(t *testing.T) {
	e := newBoxEnv(t)
	cl := e.cl
	if err := cl.Ping(); err != nil {
		t.Fatal(err)
	}
	// The mailbox is named as registered.
	m, err := cl.Create("tester", "Alice", "Tester", boxHeader("Alice", "hello", 0), []byte("content"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID == 0 || m.Size != 7 || m.Creator != "Alice" || m.Owner != "Alice" || m.Published == 0 {
		t.Fatalf("created %+v", m)
	}
	if b, _ := os.ReadFile(e.cache.Path("Tester", m.Filename())); string(b) != "content" {
		t.Errorf("file = %q", b)
	}
	if e.cache.Alerts("Tester") != 1 {
		t.Errorf("alerts = %d", e.cache.Alerts("Tester"))
	}
	// The sender's copy, read, a hard link.
	cp, err := cl.Create("Alice", "Alice", "Tester", boxHeader("Tester", "hello", store.FileRead), nil,
		&store.Ref{Mailbox: "Tester", Filename: m.Filename()})
	if err != nil || cp.Size != 7 {
		t.Fatalf("copy: %v %+v", err, cp)
	}
	fi1, _ := os.Stat(e.cache.Path("Tester", m.Filename()))
	fi2, _ := os.Stat(e.cache.Path("Alice", cp.Filename()))
	if !os.SameFile(fi1, fi2) {
		t.Errorf("not a hard link")
	}
	if _, err := cl.Create("Tester", "-", "-", store.Header{}, nil,
		&store.Ref{Mailbox: "Tester", Filename: "M.1.A.000"}); !client.IsCode(err, "couldnt_find_private_message") {
		t.Errorf("copy of missing: %v", err)
	}

	m2, err := cl.Create("Tester", "", "", boxHeader("x.", "second", 0), []byte("two"), nil)
	if err != nil || m2.Creator != "" {
		t.Fatalf("second: %v %+v", err, m2)
	}
	total, ms, err := cl.List("Tester", false, false, 0, 0)
	if err != nil || total != 2 || len(ms) != 2 || ms[0].ID != m.ID {
		t.Fatalf("list: %v %d %+v", err, total, ms)
	}
	if total, ms, _ := cl.List("Tester", false, true, 1, 1); total != 2 || len(ms) != 1 || ms[0].ID != m2.ID {
		t.Errorf("list unread offset: %d %+v", total, ms)
	}
	got, data, err := cl.Get("Tester", m.Filename())
	if err != nil || string(data) != "content" || got.ID != m.ID {
		t.Fatalf("get: %v %q", err, data)
	}

	e2, err := cl.Edit("Tester", m.Filename(), boxHeader("Alice", "edited", 0), []byte("changed"))
	if err != nil || e2.Title != "edited" || e2.Updated == 0 || e2.Filename() != m.Filename() {
		t.Fatalf("edit: %v %+v", err, e2)
	}
	if _, data, _ := cl.Get("Alice", cp.Filename()); string(data) != "content" {
		t.Errorf("the copy changed: %q", data)
	}
	if e3, err := cl.Edit("Tester", m.Filename(), boxHeader("Alice", "again", 0), nil); err != nil || e3.Size != 7 {
		t.Errorf("edit header: %v %+v", err, e3)
	}

	if n, err := cl.MarkRead("Tester", "*", true); err != nil || n != 2 {
		t.Errorf("mark all: %v %d", err, n)
	}
	if n, _ := cl.MarkRead("Tester", m.Filename(), false); n != 1 {
		t.Errorf("mark unread: %d", n)
	}
	if mm, err := cl.SetModes("Tester", m.Filename(), store.FileMarked, 0); err != nil ||
		mm.Filemode() != store.FileMarked {
		t.Errorf("modes: %v", err)
	}
	if st, err := cl.Stat("tester"); err != nil || st != (store.Stats{Mails: 2, Unread: 1, Bytes: 10}) {
		t.Errorf("stat: %v %+v", err, st)
	}

	if n, err := cl.Delete("Tester", "Tester", []string{m.Filename(), "M.0.A.000"}); err != nil || n != 1 {
		t.Fatalf("delete: %v %d", err, n)
	}
	total, ms, _ = cl.List("Tester", true, false, 0, 0)
	if total != 1 || ms[0].DeletedBy != "Tester" || ms[0].DeletedAt == 0 || !ms[0].Deleted {
		t.Fatalf("trash: %d %+v", total, ms)
	}
	if _, data, err := cl.Get("Tester", m.Filename()); err != nil || string(data) != "changed" {
		t.Errorf("get from trash: %v %q", err, data)
	}
	if r, err := cl.Restore("Tester", m.Filename()); err != nil || r.DeletedAt != 0 {
		t.Fatalf("restore: %v", err)
	}
	cl.Delete("Tester", "", []string{m.Filename()})
	if n, err := cl.Purge("Tester", m.Filename()); err != nil || n != 1 {
		t.Errorf("purge: %v %d", err, n)
	}
	if n, err := cl.PurgeOlder(30); err != nil || n != 0 {
		t.Errorf("purge older: %v %d", err, n)
	}

	os.Remove(e.cache.Path("Tester", m2.Filename()))
	if n, restored, err := cl.Render("Tester"); err != nil || n != 1 || restored != 1 {
		t.Errorf("render: %v %d %d", err, n, restored)
	}
	boxes, err := cl.Mailboxes()
	if err != nil || strings.Join(boxes, ",") != "Alice,Tester" {
		t.Errorf("mailboxes: %v %v", err, boxes)
	}
	if n, err := cl.Rename("Alice", "Bob"); err != nil || n != 1 {
		t.Errorf("rename: %v %d", err, n)
	}
	if n, err := cl.Drop("bob"); err != nil || n != 1 {
		t.Errorf("drop: %v %d", err, n)
	}
	if _, err := cl.Drop("bob"); !client.IsCode(err, "bbs_couldnt_find_mailbox") {
		t.Errorf("drop again: %v", err)
	}
	rep, err := cl.Verify(false)
	if err != nil || !rep.OK || rep.Records != 1 {
		t.Errorf("verify: %v %+v", err, rep)
	}
	dir, err := cl.Backup("b1")
	if err != nil || dir != filepath.Join(store.DefaultDir(e.home), "backup", "b1") {
		t.Errorf("backup: %v %q", err, dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "MANIFEST-000001")); err != nil {
		if ents, _ := os.ReadDir(dir); len(ents) == 0 {
			t.Errorf("empty backup")
		}
	}
	if _, err := cl.Backup("../x"); !client.IsCode(err, "bbs_bad_request") {
		t.Errorf("bad backup: %v", err)
	}
}

func TestBoxImport(t *testing.T) {
	e := newBoxEnv(t)
	home := filepath.Join(e.home, "home", "T", "Tester")
	os.MkdirAll(home, 0755)
	var hs []store.Header
	for _, n := range []string{"M.1600000000.A.001", "M.1600000001.A.002"} {
		h := boxHeader("Alice", n, 0)
		h.SetFilename(n)
		hs = append(hs, h)
		os.WriteFile(filepath.Join(home, n), []byte("c "+n), 0644)
	}
	h := boxHeader("x@y", "gone", 0)
	h.SetFilename("M.1600000002.A.003")
	hs = append(hs, h)
	e.cache.WriteDir("Tester", hs)
	n, missing, err := e.cl.Import("tester", false, false)
	if err != nil || n != 2 || missing != 1 {
		t.Fatalf("import: %v %d %d", err, n, missing)
	}
	if _, _, err := e.cl.Import("Tester", false, false); !client.IsCode(err, "bbs_mailbox_exists") {
		t.Errorf("import again: %v", err)
	}
	if n, _, err := e.cl.Import("Tester", true, true); err != nil || n != 2 {
		t.Errorf("replace: %v %d", err, n)
	}
}

func TestBoxErrors(t *testing.T) {
	e := newBoxEnv(t)
	for line, code := range map[string]string{
		"CREATE_PRIVATE_MESSAGE Tester - - x":           "bbs_bad_request",
		"NOPE":                                          "bbs_bad_request",
		"GET_PRIVATE_MESSAGE Tester M.1.A.000":          "couldnt_find_private_message",
		"GET_PRIVATE_MESSAGE ../etc passwd":             "bbs_bad_request",
		"GET_PRIVATE_MESSAGES Tester spam":              "bbs_bad_request",
		"BBS_RENDER_MAILBOX Tester":                     "bbs_couldnt_find_mailbox",
		"CREATE_PRIVATE_MESSAGE Tester - - 99999999999": "invalid_body_field",
		"CREATE_PRIVATE_MESSAGE Tester - - 40000000":    "invalid_body_field",
		"BBS_RENAME_MAILBOX Nobody Other":               "bbs_couldnt_find_mailbox",
	} {
		_, err := e.cl.Simple(line)
		if !client.IsCode(err, code) {
			t.Errorf("%s: %v, want %s", line, err, code)
		}
	}
	// A short header.
	if _, err := e.cl.Simple("CREATE_PRIVATE_MESSAGE Tester - - 0", []byte("short")); !client.IsCode(err, "bbs_bad_request") {
		t.Errorf("short header: %v", err)
	}
	if st, err := e.cl.Stat("Nobody"); err != nil || st != (store.Stats{}) {
		t.Errorf("stat of none: %v %+v", err, st)
	}
}

func TestBoxLocks(t *testing.T) {
	e := newBoxEnv(t)
	cl := e.cl
	if err := cl.Lock("tester", "put back from a backup"); err != nil {
		t.Fatal(err)
	}
	h := boxHeader("Alice", "hi", 0)
	if _, err := cl.Create("Tester", "Alice", "Tester", h, []byte("x"), nil); !client.IsCode(err, "bbs_mailbox_locked") {
		t.Errorf("create: %v", err)
	}
	locks, err := cl.Locks()
	if err != nil || len(locks) != 1 || locks[0].Mailbox != "Tester" || locks[0].Reason != "put back from a backup" {
		t.Errorf("locks: %v %+v", err, locks)
	}
	if ok, err := cl.Unlock("Tester"); !ok || err != nil {
		t.Errorf("unlock: %v %v", ok, err)
	}
	if _, err := cl.Create("Tester", "Alice", "Tester", h, []byte("x"), nil); err != nil {
		t.Errorf("create after unlock: %v", err)
	}
	if m, err := cl.Metrics(); err != nil || !strings.Contains(m, "level") {
		t.Errorf("metrics: %v %q", err, m)
	}
}

func TestBoxUTF8(t *testing.T) {
	e := newBoxEnv(t)
	cl := e.cl
	m, err := cl.CreateUTF8("tester", "", "Tester", 0, "ming.", "\u4f60\u597d \U0001F600", []byte("\u5167\u5bb9 \U0001F600"))
	if err != nil {
		t.Fatal(err)
	}
	// On the wire the header is Big5 (memory encoding), decoded by the client.
	if m.Owner != "ming." || m.Title != "\u4f60\u597d ?" || m.Read {
		t.Fatalf("created %+v", m)
	}
	if b, _ := os.ReadFile(e.cache.Path("Tester", m.Filename())); string(b) != "\xa4\xba\xae\x65 ?" {
		t.Errorf("file = %q", b)
	}
	if _, data, _ := cl.Get("Tester", m.Filename()); string(data) != "\xa4\xba\xae\x65 ?" {
		t.Errorf("get = %q", data)
	}
	if _, data, _ := cl.GetUTF8("Tester", m.Filename()); string(data) != "\u5167\u5bb9 \U0001F600" {
		t.Errorf("get utf8 = %q", data)
	}
	if _, err := cl.CreateUTF8("Tester", "", "Tester", 0, "x", "t", []byte("\xa4\xba")); !client.IsCode(err, "invalid_body_field") {
		t.Errorf("not UTF-8: %v", err)
	}
	// A mark (another field) keeps the title Big5 cannot say whole.
	h := m.Header(store.Codec{})
	h.SetFilemode(store.FileMarked)
	if m2, err := cl.Edit("Tester", m.Filename(), h, nil); err != nil || m2.Title != "\u4f60\u597d ?" {
		t.Fatalf("edit: %+v %v", m2, err)
	}
	if _, data, _ := cl.GetUTF8("Tester", m.Filename()); string(data) != "\u5167\u5bb9 \U0001F600" {
		t.Errorf("content changed: %q", data)
	}
	if got := e.s.cfg.Store; got != nil {
		if k, _ := got.Find("Tester", m.Filename()); k == nil || k.Title != "\u4f60\u597d \U0001F600" || !k.Marked {
			t.Errorf("kept %+v", k)
		}
	}
	// UTF-8 sent as the BBS encodings (Big5) is refused.
	if _, err := cl.Create("Tester", "", "Tester", boxHeader("x", "\u6a19\u984c", 0), []byte("t"), nil); !client.IsCode(err, "bbs_invalid_encoding") {
		t.Errorf("utf8 title: %v", err)
	}
	if _, err := cl.Create("Tester", "", "Tester", boxHeader("x", "t", 0), []byte("\u4e2d\u6587"), nil); !client.IsCode(err, "bbs_invalid_encoding") {
		t.Errorf("utf8 content: %v", err)
	}
	if _, err := cl.Edit("Tester", m.Filename(), h, []byte("\u4e2d\u6587")); !client.IsCode(err, "bbs_invalid_encoding") {
		t.Errorf("utf8 edit: %v", err)
	}
}

func TestStats(t *testing.T) {
	e := newBoxEnv(t)
	cl := e.cl
	m, err := cl.Create("Tester", "Alice", "Tester", boxHeader("Alice", "hi", 0), []byte("content"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Create("Alice", "Alice", "Tester", boxHeader("Tester", "hi", store.FileRead), nil,
		&store.Ref{Mailbox: "Tester", Filename: m.Filename()}); err != nil {
		t.Fatal(err)
	}
	cl.Do("NO_SUCH_COMMAND")
	out, err := cl.Stats()
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Commands map[string]svcstats.Command
		Extra    struct{ Cache store.CacheCounters }
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	c := rep.Extra.Cache
	if rep.Commands["CREATE_PRIVATE_MESSAGE"].Count != 2 || rep.Commands["NO_SUCH_COMMAND"].Errors != 1 ||
		c.Files != 1 || c.FileBytes != 7 || c.Links != 1 || c.DirAppends != 2 || c.DirBytes != 2*store.HeaderSize {
		t.Fatalf("stats %s", out)
	}
	e.s.cfg.StatsLog = filepath.Join(e.home, "log", "mailbox.stats.jsonl")
	e.s.writeReport()
	if b, err := os.ReadFile(e.s.cfg.StatsLog); err != nil || !strings.Contains(string(b), `"links":1`) {
		t.Fatalf("log %q: %v", b, err)
	}
	if after := e.s.report(false); after.Extra["cache"].(store.CacheCounters).Files != 0 {
		t.Fatalf("not taken: %+v", after)
	}
}

func TestGetCached(t *testing.T) {
	e := newBoxEnv(t)
	files, err := filecache.Open(filepath.Join(e.home, "cache", "mail"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	e.s.cfg.Files = files
	cl := e.cl
	m, err := cl.Create("Tester", "Alice", "Tester", boxHeader("Alice", "hi", 0), []byte("content"), nil)
	if err != nil {
		t.Fatal(err)
	}
	get := func() []string {
		t.Helper()
		w, err := cl.Simple("GET_PRIVATE_MESSAGE_CACHED Tester " + m.Filename())
		if err != nil || len(w) != 2 || w[0] != "7" || w[1] == "-" {
			t.Fatalf("cached: %q %v", w, err)
		}
		if b, err := os.ReadFile(w[1]); err != nil || string(b) != "content" {
			t.Fatalf("file %q: %v", b, err)
		}
		return w
	}
	w1 := get()
	// The files of the homes go; the cache still has it, from the database.
	if n, err := cl.PruneFiles("Tester"); err != nil || n != 1 {
		t.Fatalf("prune: %d %v", n, err)
	}
	if _, err := os.Stat(e.cache.Path("Tester", m.Filename())); !os.IsNotExist(err) {
		t.Fatalf("file kept: %v", err)
	}
	if w2 := get(); w2[1] != w1[1] {
		t.Fatalf("another file: %q %q", w1, w2)
	}
	if _, err := cl.Simple("GET_PRIVATE_MESSAGE_CACHED Tester M.1.A.000"); err == nil {
		t.Fatal("found a missing mail")
	}
	fc := e.s.fileCacheReport(false)
	if fc.Gets != 3 || fc.Hits != 1 || fc.Misses != 1 || fc.Writes != 1 || fc.Inline != 0 {
		t.Fatalf("file cache %+v", fc)
	}
	// Without a cache: inline.
	e.s.cfg.Files = nil
	r, err := cl.Do("GET_PRIVATE_MESSAGE_CACHED Tester " + m.Filename())
	if err != nil || len(r.Words) != 2 || r.Words[1] != "-" {
		t.Fatalf("inline: %v %v", r, err)
	}
	b := make([]byte, r.Int(0))
	io.ReadFull(r.R, b)
	r.Close()
	if string(b) != "content" {
		t.Fatalf("inline %q", b)
	}
}

func TestEnsure(t *testing.T) {
	e := newBoxEnv(t)
	home := filepath.Join(e.home, "home", "A", "Alice")
	os.MkdirAll(home, 0755)
	os.WriteFile(filepath.Join(home, "M.1600000000.A.001"), []byte("old"), 0644)
	var h store.Header
	h.SetFilename("M.1600000000.A.001")
	e.cache.WriteDir("Alice", []store.Header{h})
	if _, _, err := e.cl.Import("Alice", false, false); err != nil {
		t.Fatal(err)
	}
	h2 := h
	h2.SetFilename("M.1600000001.A.002")
	os.WriteFile(filepath.Join(home, "M.1600000001.A.002"), []byte("new"), 0644)
	e.cache.WriteDir("Alice", []store.Header{h, h2})
	if again, err := e.cl.Ensure("Alice"); err != nil || !again {
		t.Fatalf("ensure: %v %v", again, err)
	}
	if again, err := e.cl.Ensure("Alice"); err != nil || again {
		t.Fatalf("ensure again: %v %v", again, err)
	}
	if n, _, err := e.cl.List("Alice", false, false, 0, 0); err != nil || n != 2 {
		t.Fatalf("list: %d %v", n, err)
	}
}

func TestSearchMails(t *testing.T) {
	e := newBoxEnv(t)
	cl := e.cl
	if _, err := cl.Create("Tester", "Alice", "Tester", boxHeader("Alice", "promo offer", 0), []byte("buy now"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Create("Alice", "Tester", "Alice", boxHeader("Tester", "hello", 0), []byte("normal mail"), nil); err != nil {
		t.Fatal(err)
	}
	req, _ := json.Marshal(SearchMailsRequest{Creator: "Alice", Q: "BUY", DeleteBy: "sysop"})
	r, err := cl.Do(fmt.Sprintf("BBS_SEARCH_PRIVATE_MESSAGES %d", len(req)), req)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := r.Lines(int(r.Int(0)))
	deleted := r.Int(1)
	r.Close()
	if err != nil || len(lines) != 1 || deleted != 1 || !strings.Contains(lines[0], "\tTester\t") {
		t.Fatalf("search: deleted=%d lines=%q err=%v", deleted, lines, err)
	}
	// Moved to Tester's trash: inbox is now empty, trash has 1.
	if n, _, _ := cl.List("Tester", false, false, 0, 0); n != 0 {
		t.Fatalf("inbox %d", n)
	}
	if n, _, _ := cl.List("Tester", true, false, 0, 0); n != 1 {
		t.Fatalf("trash %d", n)
	}
}
