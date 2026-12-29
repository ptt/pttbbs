// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof/lib/filecache"
	"bof/lib/flags"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/svcstats"
	"bof/service/mailbox/client"
	"bof/service/mailbox/store"
	"bof/siteapi/test"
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
		Cache: cache, Codec: sitetest.Big5{}, NoSync: true, Logf: t.Logf})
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
	if err := s.rpc.Listen(s.cfg.Socket); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.rpc.Stop()
		st.Close()
	})
	go s.rpc.Serve()
	return &boxEnv{s: s, bbs: bbs, cache: cache, home: home,
		cl: &client.Client{Socket: s.cfg.Socket, Timeout: 10 * time.Second}}
}

func boxRecord(owner, title string, mode uint16) store.Record {
	return store.Record{Owner: owner, Title: title, Filemode: mode}
}

func boxTexts(owner, title string, mode uint16) client.Texts {
	return client.Texts{Owner: owner, Title: title, Filemode: mode}
}

func TestBoxCommands(t *testing.T) {
	e := newBoxEnv(t)
	cl := e.cl
	if err := cl.Ping(); err != nil {
		t.Fatal(err)
	}
	// The mailbox is named as registered.
	m, err := cl.Create("tester", "Alice", "Tester", boxTexts("Alice", "hello", 0), []byte("content"), nil)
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
	cp, err := cl.Create("Alice", "Alice", "Tester", boxTexts("Tester", "hello", flags.PrivateMessageRead), nil,
		&store.Ref{Mailbox: "Tester", Filename: m.Filename()})
	if err != nil || cp.Size != 7 {
		t.Fatalf("copy: %v %+v", err, cp)
	}
	fi1, _ := os.Stat(e.cache.Path("Tester", m.Filename()))
	fi2, _ := os.Stat(e.cache.Path("Alice", cp.Filename()))
	if !os.SameFile(fi1, fi2) {
		t.Errorf("not a hard link")
	}
	if _, err := cl.Create("Tester", "", "", client.Texts{}, nil,
		&store.Ref{Mailbox: "Tester", Filename: "M.1.A.000"}); !client.IsCode(err, "couldnt_find_private_message") {
		t.Errorf("copy of missing: %v", err)
	}

	m2, err := cl.Create("Tester", "", "", boxTexts("x.", "second", 0), []byte("two"), nil)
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

	e2, err := cl.Edit("Tester", m.Filename(), boxTexts("Alice", "edited", 0), []byte("changed"))
	if err != nil || e2.Title != "edited" || e2.Updated == 0 || e2.Filename() != m.Filename() {
		t.Fatalf("edit: %v %+v", err, e2)
	}
	if _, data, _ := cl.Get("Alice", cp.Filename()); string(data) != "content" {
		t.Errorf("the copy changed: %q", data)
	}
	if e3, err := cl.Edit("Tester", m.Filename(), boxTexts("Alice", "again", 0), nil); err != nil || e3.Size != 7 {
		t.Errorf("edit header: %v %+v", err, e3)
	}

	if n, err := cl.MarkRead("Tester", "*", true); err != nil || n != 2 {
		t.Errorf("mark all: %v %d", err, n)
	}
	if n, _ := cl.MarkRead("Tester", m.Filename(), false); n != 1 {
		t.Errorf("mark unread: %d", n)
	}
	if mm, err := cl.SetModes("Tester", m.Filename(), flags.PrivateMessageBBSMarked, 0); err != nil ||
		mm.Filemode() != flags.PrivateMessageBBSMarked {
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
	var hs []store.Record
	for _, n := range []string{"M.1600000000.A.001", "M.1600000001.A.002"} {
		h := boxRecord("Alice", n, 0)
		h.File = n
		hs = append(hs, h)
		os.WriteFile(filepath.Join(home, n), []byte("c "+n), 0644)
	}
	h := boxRecord("x@y", "gone", 0)
	h.File = "M.1600000002.A.003"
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

// ask sends a command with the fields kv and gives the reply.
func (e *boxEnv) ask(cmd string, kv ...string) (svcmsg.Msg, error) {
	var m svcmsg.Msg
	for i := 0; i < len(kv); i += 2 {
		m.Add(kv[i], kv[i+1])
	}
	return svcrpc.Call(e.s.cfg.Socket, 10*time.Second, cmd, m)
}

func TestBoxErrors(t *testing.T) {
	e := newBoxEnv(t)
	big := strings.Repeat("a", MaxMailSize+1)
	for _, c := range []struct {
		code, cmd string
		kv        []string
	}{
		{"bbs_bad_request", "CREATE_PRIVATE_MESSAGE", []string{"bbs_mailbox", "Tester"}},
		{"bbs_bad_request", "CREATE_PRIVATE_MESSAGE", []string{"content", "x"}},
		{"bbs_bad_request", "CREATE_PRIVATE_MESSAGE", []string{"bbs_mailbox", "Tester", "content", "x", "bbs_modes", "65536"}},
		{"bbs_bad_request", "CREATE_PRIVATE_MESSAGE", []string{"bbs_mailbox", "Tester", "content", "x", "bbs_owner", strings.Repeat("a", 999)}},
		{"invalid_body_field", "CREATE_PRIVATE_MESSAGE", []string{"bbs_mailbox", "Tester", "content", big}},
		{"unknown_command", "NOPE", nil},
		{"couldnt_find_private_message", "GET_PRIVATE_MESSAGE", []string{"bbs_mailbox", "Tester", "bbs_mail_file", "M.1.A.000"}},
		{"bbs_bad_request", "GET_PRIVATE_MESSAGE", []string{"bbs_mailbox", "../etc", "bbs_mail_file", "passwd"}},
		{"bbs_bad_request", "GET_PRIVATE_MESSAGES", []string{"bbs_mailbox", "Tester", "bbs_trash", "spam"}},
		{"bbs_couldnt_find_mailbox", "BBS_RENDER_MAILBOX", []string{"bbs_mailbox", "Tester"}},
		{"bbs_couldnt_find_mailbox", "BBS_RENAME_MAILBOX", []string{"bbs_mailbox", "Nobody", "new_mailbox", "Other"}},
	} {
		if _, err := e.ask(c.cmd, c.kv...); !client.IsCode(err, c.code) {
			t.Errorf("%s %.80q: %v, want %s", c.cmd, c.kv, err, c.code)
		}
	}
	if st, err := e.cl.Stat("Nobody"); err != nil || st != (store.Stats{}) {
		t.Errorf("stat of none: %v %+v", err, st)
	}
}

func TestBoxLocks(t *testing.T) {
	e := newBoxEnv(t)
	cl := e.cl
	if err := cl.Lock("tester", "\xa4\xa4"); err == nil {
		t.Error("lock accepted non-UTF-8 reason")
	}
	if err := cl.Lock("tester", "put back from a backup"); err != nil {
		t.Fatal(err)
	}
	h := boxTexts("Alice", "hi", 0)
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
	title := "\u4f60\u597d \U0001F600"
	m, err := cl.Create("tester", "", "Tester", boxTexts("ming.", title, 0), []byte("\u5167\u5bb9 \U0001F600"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Owner != "ming." || m.Title != title || m.Read {
		t.Fatalf("created %+v", m)
	}
	if b, _ := os.ReadFile(e.cache.Path("Tester", m.Filename())); string(b) != "\xa4\xba\xae\x65 ?" {
		t.Errorf("file = %q", b)
	}
	if _, data, _ := cl.Get("Tester", m.Filename()); string(data) != "\u5167\u5bb9 \U0001F600" {
		t.Errorf("get = %q", data)
	}
	// Bytes that were not Big5 come as escapes and go back as they were.
	esc, err := cl.Create("Tester", "", "Tester", boxTexts("x", "t", 0), []byte("a\U000F00A4"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(e.cache.Path("Tester", esc.Filename())); string(b) != "a\xa4" {
		t.Errorf("escaped file = %q", b)
	}
	for _, c := range [][3]string{{"\xa4\xba", "t", "x"}, {"x", "\xa4", "t"}} {
		if _, err := cl.Create("Tester", "", "Tester", boxTexts(c[1], c[2], 0), []byte(c[0]), nil); !client.IsCode(err, "bbs_invalid_encoding") {
			t.Errorf("not UTF-8 %q: %v", c, err)
		}
	}
	// A mark sends back the title as mbbsd shows it: kept whole.
	if m2, err := cl.Edit("Tester", m.Filename(), boxTexts("ming.", "\u4f60\u597d ?", flags.PrivateMessageBBSMarked), nil); err != nil ||
		m2.Title != title || !m2.Marked {
		t.Fatalf("edit: %+v %v", m2, err)
	}
	if m3, err := cl.Edit("Tester", m.Filename(), boxTexts("ming.", "new", 0), nil); err != nil || m3.Title != "new" {
		t.Fatalf("edit title: %+v %v", m3, err)
	}
	if _, data, _ := cl.Get("Tester", m.Filename()); string(data) != "\u5167\u5bb9 \U0001F600" {
		t.Errorf("content changed: %q", data)
	}
}

func TestStats(t *testing.T) {
	e := newBoxEnv(t)
	cl := e.cl
	m, err := cl.Create("Tester", "Alice", "Tester", boxTexts("Alice", "hi", 0), []byte("content"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Create("Alice", "Alice", "Tester", boxTexts("Tester", "hi", flags.PrivateMessageRead), nil,
		&store.Ref{Mailbox: "Tester", Filename: m.Filename()}); err != nil {
		t.Fatal(err)
	}
	e.ask("NO_SUCH_COMMAND")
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
	if rep.Commands["CREATE_PRIVATE_MESSAGE"].Count != 2 || rep.Commands["UNKNOWN"].Errors != 1 ||
		c.Files != 1 || c.FileBytes != 7 || c.Links != 1 || c.DirAppends != 2 || c.DirBytes != 2*int64(e.cache.RecordSize()) {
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
	m, err := cl.Create("Tester", "Alice", "Tester", boxTexts("Alice", "hi", 0), []byte("content"), nil)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(file string) (svcmsg.Msg, error) {
		return e.ask("BBS_GET_CACHED_PRIVATE_MESSAGE", "bbs_mailbox", "Tester", "bbs_mail_file", file)
	}
	get := func() string {
		t.Helper()
		r, err := ask(m.Filename())
		if err != nil || r.Int("bbs_bytes") != 7 {
			t.Fatalf("cached: %q %v", r, err)
		}
		if b, err := os.ReadFile(r.Text("path")); err != nil || string(b) != "content" {
			t.Fatalf("file %q: %v", b, err)
		}
		return r.Text("path")
	}
	w1 := get()
	// The files of the homes go; the cache still has it, from the database.
	if n, err := cl.PruneFiles("Tester"); err != nil || n != 1 {
		t.Fatalf("prune: %d %v", n, err)
	}
	if _, err := os.Stat(e.cache.Path("Tester", m.Filename())); !os.IsNotExist(err) {
		t.Fatalf("file kept: %v", err)
	}
	if w2 := get(); w2 != w1 {
		t.Fatalf("another file: %q %q", w1, w2)
	}
	if _, err := ask("M.1.A.000"); err == nil {
		t.Fatal("found a missing mail")
	}
	fc := e.s.fileCacheReport(false)
	if fc.Gets != 3 || fc.Hits != 1 || fc.Misses != 1 || fc.Writes != 1 || fc.Inline != 0 {
		t.Fatalf("file cache %+v", fc)
	}
	// Without a cache: inline.
	e.s.cfg.Files = nil
	if r, err := ask(m.Filename()); err != nil || r.Text("path") != "" || r.Text("content") != "content" {
		t.Fatalf("inline: %q %v", r, err)
	}
}

func TestEnsure(t *testing.T) {
	e := newBoxEnv(t)
	home := filepath.Join(e.home, "home", "A", "Alice")
	os.MkdirAll(home, 0755)
	os.WriteFile(filepath.Join(home, "M.1600000000.A.001"), []byte("old"), 0644)
	var h store.Record
	h.File = "M.1600000000.A.001"
	e.cache.WriteDir("Alice", []store.Record{h})
	if _, _, err := e.cl.Import("Alice", false, false); err != nil {
		t.Fatal(err)
	}
	h2 := h
	h2.File = "M.1600000001.A.002"
	os.WriteFile(filepath.Join(home, "M.1600000001.A.002"), []byte("new"), 0644)
	e.cache.WriteDir("Alice", []store.Record{h, h2})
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
	if _, err := cl.Create("Tester", "Alice", "Tester", boxTexts("Alice", "promo offer", 0), []byte("buy now"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Create("Alice", "Tester", "Alice", boxTexts("Tester", "hello", 0), []byte("normal mail"), nil); err != nil {
		t.Fatal(err)
	}
	ms, deleted, err := cl.Search(store.SearchMailsRequest{Creator: "Alice", Q: "BUY", DeleteBy: "sysop"})
	if err != nil || len(ms) != 1 || deleted != 1 || ms[0].Mailbox != "Tester" {
		t.Fatalf("search: deleted=%d %+v err=%v", deleted, ms, err)
	}
	// Moved to Tester's trash: inbox is now empty, trash has 1.
	if n, _, _ := cl.List("Tester", false, false, 0, 0); n != 0 {
		t.Fatalf("inbox %d", n)
	}
	if n, _, _ := cl.List("Tester", true, false, 0, 0); n != 1 {
		t.Fatalf("trash %d", n)
	}
}
