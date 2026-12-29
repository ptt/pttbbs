// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/svctext"
	"bof/service/gem/client"
	"bof/service/gem/storage"
)

// noFiles is of a site without files; site/service/gem/daemontest has the
// tests that need them.
type noFiles struct{ LegacyFiles }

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
		Legacy: noFiles{}, Codec: svctext.UTF8{}, Limits: func(string) storage.Limits { return lim }}, st)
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

func code(err error) string {
	var ce *client.Error
	if errors.As(err, &ce) {
		return ce.Name
	}
	return fmt.Sprint(err)
}

func TestRunning(t *testing.T) {
	s := New(Config{}, nil)
	run := func(cmd string, since time.Time, kv ...any) {
		s.running[&request{cmd: cmd, Request: &svcrpc.Request{Msg: svcmsg.Fields(kv...)}}] = since
	}
	if got := s.Running(); got != "" {
		t.Fatalf("idle: %q", got)
	}
	long := strings.Repeat("x", 100)
	run("VERIFY", time.Now().Add(-time.Minute))
	run("BBS_GET_GEM", time.Now(), "bbs_gem_area", long)
	got := s.Running()
	if !strings.HasPrefix(got, "2 commands: VERIFY (1m0s), BBS_GET_GEM x") || !strings.Contains(got, "...") {
		t.Fatalf("got %q", got)
	}
}
