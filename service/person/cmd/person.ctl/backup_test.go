// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bof-site/legacyslots"
	"bof/lib/svcmsg"
	"bof/service/person/store"
)

// fakeBackupServer answers BACKUP as person.svc does.
func fakeBackupServer(t *testing.T, st *store.Store, sock string) {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, m, _ := svcmsg.Read(bufio.NewReader(conn), 1000)
			dest := filepath.Join(st.BackupDir(), m.Text("name"))
			if err := st.Checkpoint(dest); err != nil {
				conn.Write(svcmsg.Encode("ERR", svcmsg.Msg{{Key: "error", Value: []byte("couldnt_backup")}}))
			} else {
				conn.Write(svcmsg.Encode("OK", svcmsg.Msg{{Key: "path", Value: []byte(dest)}}))
			}
			conn.Close()
		}
	}()
}

func TestDailyBackup(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(store.Dir(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := st.CreateAccountFull(&store.Account{Name: "alice", Published: 100, Userlevel: 1}, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacyslots.Write(legacyslots.Path(home), []legacyslots.Entry{{PersonID: a.ID, Firstlogin: 100}}); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(home, "etc"), 0755)
	conf := "-sync-interval 1h\n[backup]\ndest = backup/person\nkeep = 2\nkeep_local = 1\nverify = always\n"
	if err := os.WriteFile(filepath.Join(home, "etc", "person.svc.conf"), []byte(conf), 0644); err != nil {
		t.Fatal(err)
	}
	c := ctlClient{sock: filepath.Join(home, "person.sock")}
	fakeBackupServer(t, st, c.sock)

	for _, name := range []string{"daily-1", "daily-2", "daily-3"} {
		if rc := dailyBackup(c, home, []string{"-log", "-", name}); rc != 0 {
			t.Fatalf("%s: rc %d", name, rc)
		}
	}
	copies, _ := filepath.Glob(filepath.Join(home, "backup", "person", "daily-*"))
	local, _ := filepath.Glob(filepath.Join(st.BackupDir(), "daily-*"))
	if len(copies) != 2 || !strings.HasSuffix(copies[1], "daily-3") || len(local) != 1 {
		t.Fatalf("copies %v, local %v", copies, local)
	}
	if l, _ := os.Readlink(filepath.Join(home, "backup", "person", "latest")); l != "daily-3" {
		t.Errorf("latest -> %q", l)
	}
	if _, err := os.Stat(filepath.Join(copies[1], store.LegacySlotsFile)); err != nil {
		t.Errorf("legacy slots not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(copies[1], "sessions")); err == nil {
		t.Error("sessions backed up")
	}
	rep, err := store.VerifyBackup(copies[1], readSlots)
	if err != nil || !rep.OK() || rep.Accounts != 1 || rep.Slots != 1 {
		t.Fatalf("copy: %+v %v", rep, err)
	}
	if rc := dailyBackup(c, home, []string{"-log", "-", "latest"}); rc != 2 {
		t.Errorf("name latest: rc %d", rc)
	}
	if rc := dailyBackup(c, home, []string{"-log", "-", "daily-3"}); rc == 0 {
		t.Error("an existing name: want a failure")
	}
}
