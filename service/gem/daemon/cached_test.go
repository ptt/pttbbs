// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package daemon

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"pttbbs/filecache"
	"pttbbs/gem/client"
	"pttbbs/gem/storage"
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
	srv := New(Config{BBSHome: home, UnixSocket: sock, DataDir: home, Files: files}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		srv.Stop()
		st.Close()
		os.Remove(sock)
	})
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
}
