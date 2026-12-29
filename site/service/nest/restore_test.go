// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof/service/nest/daemon"
	"bof-site/service/nest/importer"
	"bof/service/nest/model"
	"bof/service/nest/storage"
)

// A locked board refuses writes; RESTORE_COMMUNITY makes a board what a
// backup has, .DIR and article files included.
func TestServerLockAndRestoreCommunity(t *testing.T) {
	tmpDir := t.TempDir()
	bbsHome := filepath.Join(tmpDir, "bbshome")
	boardDir := filepath.Join(bbsHome, "boards", "T", "Test")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}
	st, err := storage.OpenEngine(storage.Config{
		BBSHome:        bbsHome,
		DataDir:        filepath.Join(tmpDir, "data"),
		CacheDir:       "boards",
		CacheSizeMB:    16,
		FilterEncoding: "utf-8",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sockPath := filepath.Join(tmpDir, "nest.sock")
	srv := daemon.NewServer(daemon.ServerConfig{BBSHome: bbsHome, UnixSocket: sockPath, FilterEncoding: "utf-8"}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	ipc := func(cmd string, payload string) (string, string) {
		t.Helper()
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write([]byte(cmd + "\n" + payload))
		conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		r := bufio.NewReader(conn)
		line, _ := r.ReadString('\n')
		rest, _ := io.ReadAll(r)
		return strings.TrimSpace(line), string(rest)
	}
	mk := func(file, body string) *model.Post {
		t.Helper()
		p, err := st.CreatePost(&model.Post{Community: "Test", PostFile: file, Title: "t " + file,
			CreatorName: "author", CreatedAt: 1727800000, Content: body})
		if err != nil {
			t.Fatalf("CreatePost: %v", err)
		}
		return p
	}
	comment := func(file, text string) string {
		t.Helper()
		resp, _ := ipc(fmt.Sprintf("CREATE_COMMENT Test %s userB 0 1.2.3.4 1727800100 %d", file, len(text)), text)
		return resp
	}
	records := func() []string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(boardDir, ".DIR"))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for off := 0; off+importer.FileHeaderSize <= len(data); off += importer.FileHeaderSize {
			names = append(names, strings.TrimRight(string(data[off:off+22]), "\x00"))
		}
		return names
	}

	p1 := mk("M.1727800001.A.001", "first")
	mk("M.1727800002.A.002", "second")
	if resp := comment(p1.PostFile, "kept"); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("CREATE_COMMENT: %q", resp)
	}
	if resp, _ := ipc("SYNC_DIR Test 0 rebuild", ""); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("SYNC_DIR: %q", resp)
	}
	backup := filepath.Join(tmpDir, "backup")
	if resp, _ := ipc("BACKUP "+backup, ""); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("BACKUP: %q", resp)
	}

	// Since the backup: a comment and a new post.
	if resp := comment(p1.PostFile, "later"); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("CREATE_COMMENT: %q", resp)
	}
	p3 := mk("M.1727800003.A.003", "third")

	// Locked: writes are refused, reads are not.
	if resp, _ := ipc("LOCK_COMMUNITY Test sysop maintenance now", ""); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("LOCK_COMMUNITY: %q", resp)
	}
	if resp := comment(p1.PostFile, "refused"); !strings.HasPrefix(resp, "ERR bbs_community_locked Test by sysop: maintenance now") {
		t.Errorf("CREATE_COMMENT while locked: %q", resp)
	}
	if resp, _ := ipc(fmt.Sprintf("DELETE_POST %d author 0", p3.ID), ""); !strings.HasPrefix(resp, "ERR bbs_community_locked") {
		t.Errorf("DELETE_POST while locked: %q", resp)
	}
	if resp, _ := ipc(fmt.Sprintf("REMOVE_COMMENT %d sysop 0 spam", model.MakeCommentID(p1.ID, 1)), ""); !strings.HasPrefix(resp, "ERR bbs_community_locked") {
		t.Errorf("REMOVE_COMMENT while locked: %q", resp)
	}
	if resp, _ := ipc("GET_POST_FILE Test "+p1.PostFile, ""); !strings.HasPrefix(resp, "OK") {
		t.Errorf("GET_POST_FILE while locked: %q", resp)
	}
	if resp, rest := ipc("LIST_COMMUNITY_LOCKS", ""); resp != "OK 1" || !strings.Contains(rest, "\tTest\tsysop\t") {
		t.Errorf("LIST_COMMUNITY_LOCKS: %q %q", resp, rest)
	}

	// A lock taken by hand stays after the restore.
	resp, rest := ipc("RESTORE_COMMUNITY Test 0 1 0 "+backup, "")
	if !strings.HasPrefix(resp, "OK 2 3 0 0 ") {
		t.Fatalf("RESTORE_COMMUNITY dry run: %q %q", resp, rest)
	}
	if resp, rest = ipc("RESTORE_COMMUNITY Test 0 0 0 "+backup, ""); !strings.HasPrefix(resp, "OK 2 3 0 0 ") || !strings.HasSuffix(resp, " 2") {
		t.Fatalf("RESTORE_COMMUNITY: %q %q", resp, rest)
	}
	if _, ok := st.Communities().Locked(p1.CommunityID); !ok {
		t.Errorf("lock taken by hand released by the restore")
	}
	if resp, _ := ipc("UNLOCK_COMMUNITY Test", ""); resp != fmt.Sprintf("OK %d 1", p1.CommunityID) {
		t.Errorf("UNLOCK_COMMUNITY: %q", resp)
	}
	// Every community at once.
	if resp, _ := ipc("LOCK_COMMUNITY * sysop upgrading", ""); resp != "OK 1" {
		t.Errorf("LOCK_COMMUNITY *: %q", resp)
	}
	if _, ok := st.Communities().Locked(p1.CommunityID); !ok {
		t.Errorf("not locked by *")
	}
	if resp, _ := ipc("UNLOCK_COMMUNITY *", ""); resp != "OK 1" {
		t.Errorf("UNLOCK_COMMUNITY *: %q", resp)
	}

	if got := records(); len(got) != 2 || got[0] != "M.1727800001.A.001" || got[1] != "M.1727800002.A.002" {
		t.Errorf(".DIR = %q", got)
	}
	if n, err := st.GetCommentCount(p1.ID); err != nil || n != 1 {
		t.Errorf("comments of post 1 = %d, %v", n, err)
	}
	body, err := os.ReadFile(filepath.Join(boardDir, p1.PostFile))
	if err != nil || !strings.Contains(string(body), "kept") || strings.Contains(string(body), "later") {
		t.Errorf("article of post 1 = %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(boardDir, p3.PostFile)); err == nil {
		t.Errorf("article of post 3 left")
	}

	// Unlocked by the restore that locked it.
	if resp, _ := ipc("RESTORE_COMMUNITY Test 1 0 0 "+backup, ""); !strings.HasPrefix(resp, "OK 2 2 0 0 ") {
		t.Fatalf("RESTORE_COMMUNITY again: %q", resp)
	}
	if st.Communities().AnyLocked() {
		t.Errorf("restore left the board locked")
	}
	if resp := comment(p1.PostFile, "after"); !strings.HasPrefix(resp, "OK") {
		t.Errorf("CREATE_COMMENT after the restore: %q", resp)
	}
}
