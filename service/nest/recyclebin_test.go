// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"bufio"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pttbbs/nest/daemon"
	"pttbbs/nest/model"
	"pttbbs/nest/storage"
)

// The recycle bin of a board as bof's nest backend reads it
// (GET_DELETED_POSTS_FILE), and purging it (PURGE_DELETED_POSTS, for
// nest.ctl purge-deleted).
func TestServerRecycleBin(t *testing.T) {
	tmpDir := t.TempDir()
	bbsHome := filepath.Join(tmpDir, "bbshome")
	if err := os.MkdirAll(filepath.Join(bbsHome, "boards", "R", "Recycle"), 0755); err != nil {
		t.Fatal(err)
	}
	st, err := storage.OpenEngine(storage.Config{
		BBSHome:        bbsHome,
		DataDir:        filepath.Join(tmpDir, "data"),
		CacheDir:       "boards",
		CacheSizeMB:    16,
		FilterEncoding: "big5",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sockPath := filepath.Join(tmpDir, "post.sock")
	srv := daemon.NewServer(daemon.ServerConfig{BBSHome: bbsHome, UnixSocket: sockPath}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	ipc := func(cmd string) (string, string) {
		t.Helper()
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write([]byte(cmd + "\n"))
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		r := bufio.NewReader(conn)
		line, _ := r.ReadString('\n')
		rest, _ := io.ReadAll(r)
		return strings.TrimSpace(line), string(rest)
	}
	create := func(file, title string, filemode, money int) *model.Post {
		t.Helper()
		p, err := st.CreatePost(&model.Post{
			Community: "Recycle", PostFile: file, Title: title,
			CreatorName: "userA", Content: "body\n", CreatedAt: 1728000000,
			Filemode: filemode, Money: money,
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := create("M.1728000001.A.001", "刪掉的\t文", 2, 10)
	b := create("M.1728000002.A.002", "移除的", 0, 0)
	c := create("M.1728000003.A.003", "過期的", 0, 0)
	if _, err := st.DeletePost(a.ID, "userA", 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RemovePost(b.ID, "boss", 0, "spam"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RemovePost(c.ID, storage.SystemTakedownName, 0, "expire"); err != nil {
		t.Fatal(err)
	}

	resp, rest := ipc("GET_DELETED_POSTS_FILE Recycle 0 10")
	if resp != "OK 2 2" {
		t.Fatalf("GET_DELETED_POSTS_FILE: %q", resp)
	}
	lines := strings.Split(strings.TrimSuffix(rest, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines: %q", rest)
	}
	f := strings.Split(lines[0], "\t")
	if len(f) != 9 || f[0] != a.PostFile || f[1] != "userA" || f[2] != "1728000000" ||
		f[3] != "2" || f[4] != "10" || f[6] != "deleted" || f[7] != "userA" || f[8] != "刪掉的 文" {
		t.Errorf("deleted one: %q", f)
	}
	f = strings.Split(lines[1], "\t")
	if len(f) != 9 || f[0] != b.PostFile || f[6] != "removed" || f[7] != "boss" {
		t.Errorf("removed one: %q", f)
	}
	if resp, rest := ipc("GET_DELETED_POSTS_FILE Recycle 1 0"); resp != "OK 0 2" || rest != "" {
		t.Errorf("only the total: %q %q", resp, rest)
	}
	if resp, _ := ipc("GET_DELETED_POSTS_FILE Recycle -1 2"); !strings.HasPrefix(resp, "ERR") {
		t.Errorf("a negative start: %q", resp)
	}

	if resp, _ := ipc("PURGE_DELETED_POSTS 0"); !strings.HasPrefix(resp, "ERR") {
		t.Errorf("PURGE_DELETED_POSTS 0: %q", resp)
	}
	if resp, _ := ipc("PURGE_DELETED_POSTS 30"); resp != "OK 0" {
		t.Errorf("PURGE_DELETED_POSTS 30: %q", resp)
	}
}
