// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

// What the tests of the server share.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bof-site/fhdr"
	"bof-site/service/nest/importer"
	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/nest/client"
	"bof/service/nest/daemon"
	"bof/service/nest/storage"
)

// site is a nest.svc to test, and its client.
type site struct {
	*client.Client
	t         *testing.T
	dir, home string // home (BBSHOME) is in dir
	st        *storage.Engine
	srv       *daemon.Server
}

// start runs a nest.svc in a new directory; what is not set in sc and cfg is
// made up.
func start(t *testing.T, sc storage.Config, cfg daemon.ServerConfig) *site {
	t.Helper()
	dir := t.TempDir()
	sc.BBSHome, sc.DataDir, sc.CacheSizeMB = filepath.Join(dir, "bbshome"), filepath.Join(dir, "data"), 16
	if sc.CacheDir == "" {
		sc.CacheDir = filepath.Join(dir, "cache")
	}
	if sc.Codec == nil {
		sc.Codec = fhdr.Codec{}
	}
	sc.Files = importer.BoardFiles(sc.BBSHome)
	st, err := storage.OpenEngine(sc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg.BBSHome = sc.BBSHome
	s := serve(t, dir, st, cfg)
	s.st = st
	return s
}

// serve runs the server of a storage; its socket is in dir.
func serve(t *testing.T, dir string, st storage.Storage, cfg daemon.ServerConfig) *site {
	t.Helper()
	cfg.UnixSocket = filepath.Join(dir, "nest.sock")
	if cfg.Codec == nil {
		cfg.Codec = fhdr.Codec{}
	}
	cfg.Legacy = &importer.Files{BBSHome: cfg.BBSHome, IsBig5: cfg.Codec == fhdr.Codec{}}
	srv := daemon.NewServer(cfg, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Stop)
	return &site{Client: &client.Client{Socket: cfg.UnixSocket}, t: t, dir: dir, home: cfg.BBSHome, srv: srv}
}

// call is Call of what must work.
func (s *site) call(cmd string, kv ...any) svcmsg.Msg {
	s.t.Helper()
	m, err := s.Call(cmd, kv...)
	if err != nil {
		s.t.Fatalf("%s %v: %v", cmd, kv, err)
	}
	return m
}

// fails is Call of what must fail with the error name ("": any), and gives its
// message.
func (s *site) fails(name, cmd string, kv ...any) string {
	s.t.Helper()
	m, err := s.Call(cmd, kv...)
	var e *client.Error
	if !errors.As(err, &e) || name != "" && e.Name != name {
		s.t.Errorf("%s %v: %v, %v; want the error %s", cmd, kv, m, err, name)
		return ""
	}
	return e.Message
}

// replies checks that the reply of a command is want: its fields as "key=value"
// with spaces between, or the error.
func (s *site) replies(want, cmd string, kv ...any) {
	s.t.Helper()
	m, err := s.Call(cmd, kv...)
	var f []string
	for _, v := range m {
		f = append(f, fmt.Sprintf("%s=%s", v.Key, v.Value))
	}
	got := strings.Join(f, " ")
	if err != nil {
		got = err.Error()
	}
	if got != want {
		s.t.Errorf("%s %v: %q, want %q", cmd, kv, got, want)
	}
}

// list is call for a list of T.
func list[T any](s *site, first, cmd string, kv ...any) []T {
	s.t.Helper()
	l, err := wire.List[T](s.call(cmd, kv...), first)
	if err != nil {
		s.t.Fatalf("%s %v: %v", cmd, kv, err)
	}
	return l
}

// of is kv after the fields that name a post by its file.
func of(community, file string, kv ...any) []any {
	return append([]any{"community_name", community, "bbs_post_file", file}, kv...)
}

// boardDir makes the directory of a board.
func (s *site) boardDir(board string) string {
	return mkdir(s.t, filepath.Join(s.home, "boards", board[:1], board))
}

func mkdir(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}
