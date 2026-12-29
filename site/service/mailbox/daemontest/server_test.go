// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemontest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof-site/fhdr"
	"bof-site/service/mailbox/homes"
	"bof/service/mailbox/client"
	"bof/service/mailbox/daemon"
	"bof/service/mailbox/store"
)

// users are the accounts, by their registered ids.
type users []string

func (us users) LoadMailUser(userid string) (int, string, bool) {
	for _, u := range us {
		if strings.EqualFold(u, userid) {
			return 1, u, false
		}
	}
	return 0, "", false
}

type boxEnv struct {
	st    *store.Store
	cache *homes.FileCache
	cl    *client.Client
}

func newBoxEnv(t *testing.T) *boxEnv {
	t.Helper()
	// Short: UNIX socket paths are limited.
	home, err := os.MkdirTemp("", "mbox")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	cache := homes.NewFileCache(home, fhdr.Codec{})
	st, err := store.Open(store.Options{Dir: store.DBPath(store.DefaultDir(home)), Cache: cache, Codec: cache.Codec, NoSync: true, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	e := &boxEnv{st: st, cache: cache, cl: &client.Client{Socket: filepath.Join(home, "box.sock"), Timeout: 10 * time.Second}}
	s, err := daemon.NewServer(daemon.Config{Socket: e.cl.Socket, DataDir: store.DefaultDir(home), Store: st}, users{"Tester", "Alice"})
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- s.Start() }()
	t.Cleanup(func() {
		s.Stop()
		if err := <-served; err != nil {
			t.Error(err)
		}
		st.Close()
	})
	for i := 0; i < 100 && e.cl.Ping() != nil; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	return e
}
