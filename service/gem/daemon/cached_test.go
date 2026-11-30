// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"pttbbs/filecache"
	"pttbbs/gem/client"
	"pttbbs/gem/storage"
	"pttbbs/svcstats"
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
	srv := New(Config{BBSHome: home, UnixSocket: sock, DataDir: home, Files: files,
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
	if _, err := c.Simple("CREATE_ROOT Test"); err != nil {
		t.Fatal(err)
	}
	get := func(name string) (words []string, inline string) {
		t.Helper()
		r, err := c.Do("GET_CACHED Test . -1 " + name)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if len(r.Words) == 3 && r.Words[2] == "-" {
			b := make([]byte, r.Int(0))
			if _, err := io.ReadFull(r.R, b); err != nil {
				t.Fatal(err)
			}
			inline = string(b)
		}
		return r.Words, inline
	}
	if _, _, err := c.Add("file", "Test", nil, -1, hdr("M.1.A", "a"), []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Add("file", "Test", nil, -1, hdr("M.2.A", "b"), []byte("hello")); err != nil {
		t.Fatal(err)
	}
	w1, _ := get("M.1.A")
	w2, _ := get("M.2.A")
	if len(w1) != 3 || w1[0] != "5" || w1[2] != w2[2] {
		t.Fatalf("same content, one file: %q %q", w1, w2)
	}
	if b, err := os.ReadFile(w1[2]); err != nil || string(b) != "hello" {
		t.Fatalf("cached: %q %v", b, err)
	}
	if n, _ := files.Stats(); n != 1 {
		t.Fatalf("%d files", n)
	}
	// Too big for this cache: as GET.
	big := make([]byte, 200)
	if _, _, err := c.Add("file", "Test", nil, -1, hdr("M.3.A", "c"), big); err != nil {
		t.Fatal(err)
	}
	if w, data := get("M.3.A"); w[0] != "200" || len(data) != 200 {
		t.Fatalf("inline: %q %d", w, len(data))
	}
	if _, err := c.Do("GET_CACHED Test . -1 M.9.A"); code(err) != storage.ErrNotFound.Code {
		t.Fatalf("missing: %v", err)
	}

	// 4 gets: a miss written, a hit, a too big one inline, one not found.
	type report struct {
		Commands map[string]svcstats.Command
		Extra    struct {
			FileCache fileCacheReport `json:"file_cache"`
		}
	}
	r, err := c.Do("STATS")
	if err != nil {
		t.Fatal(err)
	}
	var rep report
	b := make([]byte, r.Int(0))
	io.ReadFull(r.R, b)
	r.Close()
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	fc := rep.Extra.FileCache
	if fc.Gets != 4 || fc.Hits != 1 || fc.Misses != 2 || fc.Writes != 1 ||
		fc.WriteBytes != 5 || fc.TooBig != 1 || fc.Inline != 1 || fc.Files != 1 {
		t.Fatalf("stats %s", b)
	}
	if g := rep.Commands["GET_CACHED"]; g.Count != 4 || g.Errors != 1 {
		t.Fatalf("GET_CACHED %+v", g)
	}
	// Stopping logs them.
	stop()
	line, err := os.ReadFile(statsLog)
	if err != nil {
		t.Fatal(err)
	}
	var logged report
	if err := json.Unmarshal(line, &logged); err != nil || logged.Extra.FileCache.Gets != 4 ||
		logged.Commands["ADD"].Count != 3 {
		t.Fatalf("logged %q: %v", line, err)
	}
}
