// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"encoding/binary"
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

// A post hidden before dbe073bd7 (imported here with its text) is not
// read out, and BBS_CONVERT_HIDDEN_POSTS converts it in the background.
func TestServerConvertHiddenPosts(t *testing.T) {
	tmpDir := t.TempDir()
	bbsHome := filepath.Join(tmpDir, "bbshome")
	sockPath := filepath.Join(tmpDir, "nest.sock")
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
	srv := daemon.NewServer(daemon.ServerConfig{BBSHome: bbsHome, UnixSocket: sockPath}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	const file = "M.1728000003.A.003"
	boardDir := filepath.Join(bbsHome, "boards", "H", "Hid")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}
	head := "作者: userA (A)\n看板: Hid\n標題: hidden\n時間: Thu Oct  3 00:00:00 2024\n\n"
	if err := os.WriteFile(filepath.Join(boardDir, file), []byte(head+"secret body\n"), 0644); err != nil {
		t.Fatal(err)
	}
	rec := make([]byte, importer.FileHeaderSize)
	copy(rec, file)
	binary.LittleEndian.PutUint16(rec[124:], model.FileHide)
	if err := os.WriteFile(filepath.Join(boardDir, ".DIR"), rec, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := importer.ImportBoard(st, importer.ImportBoardOptions{BBSHome: bbsHome, Board: "Hid", Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	p, err := st.GetPostByCommunityFile("Hid", file)
	if err != nil || !p.Hidden || !strings.Contains(p.Content, "secret") {
		t.Fatalf("imported = %+v, %v", p, err)
	}

	request := func(line string) (string, string) {
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write([]byte(line + "\n"))
		r := bufio.NewReader(conn)
		resp, _ := r.ReadString('\n')
		rest, _ := io.ReadAll(r)
		return strings.TrimSpace(resp), string(rest)
	}
	if _, body := request("GET_POST_FILE Hid " + file); strings.Contains(body, "secret") {
		t.Errorf("GET_POST_FILE gave the text: %q", body)
	}
	wait := func() (string, string) {
		for i := 0; i < 500; i++ {
			resp, rest := request("BBS_CONVERT_HIDDEN_POSTS status")
			if f := strings.Fields(resp); len(f) > 1 && f[1] != "running" && f[1] != "stopping" {
				return resp, rest
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("still running")
		return "", ""
	}

	if resp, _ := request("BBS_CONVERT_HIDDEN_POSTS start 1"); resp != "OK" {
		t.Fatalf("start dry run = %q", resp)
	}
	resp, rest := wait()
	// state dry scanned hidden converted skipped failed started finished listed errors
	if f := strings.Fields(resp); len(f) != 12 || f[1] != "done" || f[2] != "1" || f[4] != "1" || f[5] != "1" || f[10] != "1" ||
		!strings.HasPrefix(rest, fmt.Sprintf("%d\tHid\t%s\t-\t", p.ID, file)) {
		t.Fatalf("dry run status = %q %q", resp, rest)
	}
	if got, _ := st.GetPost(p.ID); !strings.Contains(got.Content, "secret") {
		t.Fatal("dry run converted it")
	}

	if resp, _ := request("BBS_CONVERT_HIDDEN_POSTS start 0"); resp != "OK" {
		t.Fatalf("start = %q", resp)
	}
	if resp, _ = wait(); !strings.HasPrefix(resp, "OK done 0 1 1 1 0 0 ") {
		t.Fatalf("status = %q", resp)
	}
	got, _ := st.GetPost(p.ID)
	revs, _ := st.ListPostHistory(p.ID)
	if !got.Hidden || got.Content != head+model.HiddenPostBody+"\n" || len(revs) != 1 || !strings.Contains(revs[0].Content, "secret") {
		t.Fatalf("converted = %q, %+v", got.Content, revs)
	}
	if b, _ := os.ReadFile(filepath.Join(boardDir, file)); strings.Contains(string(b), "secret") {
		t.Errorf("board file = %q", b)
	}
	if resp, _ := request("BBS_CONVERT_HIDDEN_POSTS stop"); resp != "OK done" {
		t.Errorf("stop = %q", resp)
	}
}
