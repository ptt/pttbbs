// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"bof/lib/filecache"
	"bof/lib/svcmsg"
	"bof/lib/svcstats"
	"bof/lib/svctext"
	"bof/service/gem/client"
	"bof/service/gem/storage"
)

func TestGetCached(t *testing.T) {
	home := t.TempDir()
	st, err := storage.Open(storage.Options{Dir: filepath.Join(home, "gem.pebble"), NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	files, err := filecache.Open(filepath.Join(home, "cache", "gem"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(os.TempDir(), fmt.Sprintf("gem-cached-%d.sock", os.Getpid()))
	statsLog := filepath.Join(home, "log", "gem.stats.jsonl")
	srv := New(Config{BBSHome: home, UnixSocket: sock, DataDir: home, Files: files, Legacy: noFiles{}, Codec: svctext.UTF8{},
		StatsLog: statsLog}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			srv.Stop()
			st.Close()
			os.Remove(sock)
		}
	}
	t.Cleanup(stop)
	c := &client.Client{Socket: sock}
	if _, err := c.Call("BBS_CREATE_GEM_AREA", "bbs_gem_area", "Test"); err != nil {
		t.Fatal(err)
	}
	ask := func(name string) (svcmsg.Msg, error) {
		return c.Call("BBS_GET_CACHED_GEM", client.Of("Test", nil, -1, name, "")...)
	}
	get := func(name string) svcmsg.Msg {
		t.Helper()
		m, err := ask(name)
		if err != nil || m.Int("bbs_changed_at") == 0 {
			t.Fatal(m, err)
		}
		return m
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.1.A", "a"), []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.2.A", "b"), []byte("hello")); err != nil {
		t.Fatal(err)
	}
	w1 := get("M.1.A")
	w2 := get("M.2.A")
	if w1.Int("bbs_bytes") != 5 || w1.Text("path") != w2.Text("path") {
		t.Fatalf("same content, one file: %q %q", w1, w2)
	}
	if b, err := os.ReadFile(w1.Text("path")); err != nil || string(b) != "hello" {
		t.Fatalf("cached: %q %v", b, err)
	}
	if n, _ := files.Stats(); n != 1 {
		t.Fatalf("%d files", n)
	}
	// Too big for this cache: as GET.
	big := make([]byte, 200)
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.3.A", "c"), big); err != nil {
		t.Fatal(err)
	}
	if w := get("M.3.A"); w.Text("path") != "" || len(w.Text("content")) != 200 {
		t.Fatalf("inline: %q", w)
	}
	if _, err := ask("M.9.A"); code(err) != storage.ErrNotFound.Code {
		t.Fatalf("missing: %v", err)
	}

	// 4 gets: a miss written, a hit, a too big one inline, one not found.
	type report struct {
		Commands map[string]svcstats.Command
		Extra    struct {
			FileCache fileCacheReport `json:"file_cache"`
		}
	}
	r, err := c.Call("STATS")
	if err != nil {
		t.Fatal(err)
	}
	var rep report
	b := []byte(r.Text("text"))
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	fc := rep.Extra.FileCache
	if fc.Gets != 4 || fc.Hits != 1 || fc.Misses != 2 || fc.Writes != 1 ||
		fc.WriteBytes != 5 || fc.TooBig != 1 || fc.Inline != 1 || fc.Files != 1 {
		t.Fatalf("stats %s", b)
	}
	if g := rep.Commands["BBS_GET_CACHED_GEM"]; g.Count != 4 || g.Errors != 1 {
		t.Fatalf("BBS_GET_CACHED_GEM %+v", g)
	}
	// Stopping logs them.
	stop()
	line, err := os.ReadFile(statsLog)
	if err != nil {
		t.Fatal(err)
	}
	var logged report
	if err := json.Unmarshal(line, &logged); err != nil || logged.Extra.FileCache.Gets != 4 ||
		logged.Commands["BBS_CREATE_GEM"].Count != 3 {
		t.Fatalf("logged %q: %v", line, err)
	}
}
