// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof-site/fhdr"
	mbhomes "bof-site/service/mailbox/homes"
	"bof/service/mailbox/client"
	"bof/service/mailbox/daemon"
	"bof/service/mailbox/store"
)

type users struct{}

func (users) LoadMailUser(id string) (int, string, bool) { return 1, id, false }

// serve runs mailbox.svc on a FileCache in a new BBSHOME and points cl at it.
func serve(t *testing.T) string {
	t.Helper()
	// Short: UNIX socket paths are limited.
	home, err := os.MkdirTemp("", "mctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	st, err := store.Open(store.Options{Dir: store.DBPath(store.DefaultDir(home)),
		Codec: codec, Cache: mbhomes.NewFileCache(home, codec), NoSync: true, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sock := filepath.Join(home, "box.sock")
	srv, err := daemon.NewServer(daemon.Config{Socket: sock, DataDir: store.DefaultDir(home), Store: st}, users{})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	cl = &client.Client{Socket: sock, Timeout: 10 * time.Second}
	for i := 0; cl.Ping() != nil; i++ {
		if i > 100 {
			t.Fatal("mailbox.svc does not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return home
}

func TestDailyBackup(t *testing.T) {
	home := serve(t)
	if _, err := cl.Create("Bob", "alice", "Bob", client.Texts{Owner: "alice"}, []byte("hello"), nil); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(home, "etc"), 0755)
	os.WriteFile(filepath.Join(home, "etc", "mailbox.svc.conf"),
		[]byte("[backup]\ndest = ~/backup/mailbox\nkeep = 2\nkeep_local = 1\nverify = always\n"), 0644)
	for _, name := range []string{"daily-1", "daily-2", "daily-3"} {
		if rc := dailyBackup(home, []string{"-log", "-", name}); rc != 0 {
			t.Fatalf("%s: rc %d", name, rc)
		}
	}
	copies, _ := filepath.Glob(filepath.Join(home, "backup", "mailbox", "daily-*"))
	local, _ := filepath.Glob(filepath.Join(store.DefaultDir(home), "backup", "daily-*"))
	if len(copies) != 2 || !strings.HasSuffix(copies[1], "daily-3") || len(local) != 1 {
		t.Errorf("copies %v, local %v", copies, local)
	}
	if ok, err := verifyBackup(copies[1]); !ok || err != nil {
		t.Errorf("verify: %v %v", ok, err)
	}
	b, err := store.OpenBackup(copies[1])
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := b.Stat("Bob"); st.Mails != 1 {
		t.Errorf("backup has %+v", st)
	}
	b.Close()

	out := filepath.Join(t.TempDir(), "Bob")
	if rc := extractBackup([]string{"bob", copies[1], "-o", out}); rc != 0 {
		t.Fatalf("extract-backup: rc %d", rc)
	}
	files, _ := filepath.Glob(filepath.Join(out, "M.*"))
	if d, _ := os.Stat(filepath.Join(out, ".DIR")); d == nil || d.Size() != fhdr.Size || len(files) != 1 {
		t.Errorf("extracted .DIR %v, files %v", d, files)
	} else if c, _ := os.ReadFile(files[0]); string(c) != "hello" {
		t.Errorf("extracted %q", c)
	}
	if rc := extractBackup([]string{"-o", out, "Bob", copies[1]}); rc != 1 {
		t.Errorf("extract-backup into a dir not empty: rc %d", rc)
	}
}

func TestLockAll(t *testing.T) {
	serve(t)
	unlock, err := lockAll("import-all")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Create("Bob", "", "Bob", client.Texts{}, []byte("x"), nil); !client.IsCode(err, "bbs_mailbox_locked") {
		t.Errorf("create while importing: %v", err)
	}
	unlock()
	if locks, _ := cl.Locks(); len(locks) != 0 {
		t.Errorf("locks left: %+v", locks)
	}
	// A lock taken by hand stays.
	cl.Lock(store.AllMailboxes, "by hand")
	unlock, _ = lockAll("import-all")
	unlock()
	if locks, _ := cl.Locks(); len(locks) != 1 || locks[0].Reason != "by hand" {
		t.Errorf("locks %+v", locks)
	}
}
