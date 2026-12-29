// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof-site/service/nest/importer"
	"bof/lib/flags"
	"bof/lib/svctext"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

// A post hidden before dbe073bd7 (imported here with its text) is not
// read out, and BBS_CONVERT_HIDDEN_POSTS converts it in the background.
func TestServerConvertHiddenPosts(t *testing.T) {
	s := start(t, storage.Config{CacheDir: "boards", Codec: svctext.UTF8{}}, daemon.ServerConfig{})
	st, boardDir := s.st, s.boardDir("Hid")
	const file = "M.1728000003.A.003"
	head := "作者: userA (A)\n看板: Hid\n標題: hidden\n時間: Thu Oct  3 00:00:00 2024\n\n"
	write(t, filepath.Join(boardDir, file), []byte(head+"secret body\n"))
	rec := make([]byte, importer.FileHeaderSize)
	copy(rec, file)
	binary.LittleEndian.PutUint16(rec[124:], flags.PostHidden)
	write(t, filepath.Join(boardDir, ".DIR"), rec)
	if _, err := importer.ImportBoard(st, importer.ImportBoardOptions{BBSHome: s.home, Board: "Hid", Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	p, err := st.GetPostByCommunityFile("Hid", file)
	if err != nil || !p.Hidden || !strings.Contains(p.Content, "secret") {
		t.Fatalf("imported = %+v, %v", p, err)
	}

	if m := s.call("BBS_GET_POST_RECORD", of("Hid", file, "with_body", true)...); !strings.Contains(m.Text("body"), model.HiddenPostBody) ||
		strings.Contains(m.Text("body"), "secret") {
		t.Errorf("BBS_GET_POST_RECORD gave the text: %s", m)
	}
	// run converts, and checks the counts and the posts of the status.
	run := func(dry bool, converted int64) {
		t.Helper()
		const cmd = "BBS_CONVERT_HIDDEN_POSTS"
		s.replies("", cmd, "do", "start", "dry", dry)
		m := s.call(cmd, "do", "status")
		for i := 0; m.Text("state") == "running" || m.Text("state") == "stopping"; i++ {
			if i == 500 {
				t.Fatal("still running")
			}
			time.Sleep(10 * time.Millisecond)
			m = s.call(cmd, "do", "status")
		}
		if m.Text("state") != "done" || (m.Int("dry") == 1) != dry || m.Int("scanned") != 1 || m.Int("hidden") != 1 ||
			m.Int("converted") != converted || m.Int("skipped") != 0 || m.Int("failed") != 0 {
			t.Fatalf("status = %s", m)
		}
		if l := list[protocol.HiddenPost](s, "post_id", cmd, "do", "status"); len(l) != 1 ||
			l[0] != (protocol.HiddenPost{ID: p.ID, Community: "Hid", File: file, Name: l[0].Name}) {
			t.Fatalf("found = %+v", l)
		}
	}

	run(true, 1)
	if got, _ := st.GetPost(p.ID); !strings.Contains(got.Content, "secret") {
		t.Fatal("dry run converted it")
	}

	run(false, 1)
	got, _ := st.GetPost(p.ID)
	revs, _ := st.ListPostHistory(p.ID)
	if !got.Hidden || got.Content != head+model.HiddenPostBody+"\n" || len(revs) != 1 || !strings.Contains(revs[0].Content, "secret") {
		t.Fatalf("converted = %q, %+v", got.Content, revs)
	}
	if b, _ := os.ReadFile(filepath.Join(boardDir, file)); strings.Contains(string(b), "secret") {
		t.Errorf("board file = %q", b)
	}
	s.replies("state=done", "BBS_CONVERT_HIDDEN_POSTS", "do", "stop")
}
