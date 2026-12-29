// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bof-site/big5uao"
	"bof-site/fhdr"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/storage"
)

// Clients send text in UTF-8 (converted from the BBS encodings), and new
// post files in the storage encoding: anything else is refused, not stored.
func TestServerRejectsInvalidEncoding(t *testing.T) {
	tmpDir := t.TempDir()
	bbsHome := filepath.Join(tmpDir, "bbshome")
	sockPath := filepath.Join(tmpDir, "nest.sock")
	st, err := storage.OpenEngine(storage.Config{
		BBSHome:     bbsHome,
		DataDir:     filepath.Join(tmpDir, "data"),
		CacheDir:    filepath.Join(tmpDir, "cache"),
		CacheSizeMB: 16,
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

	const file = "M.1700000000.A.001"
	p, err := st.CreatePost(&model.Post{Community: "Test", PostFile: file, Title: "t",
		CreatorName: "author", Content: "body\n", CreatedAt: 1700000000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddComment(&model.Comment{PostID: p.ID, CreatorName: "u", Content: "c", CreatedAt: 1700000001}); err != nil {
		t.Fatal(err)
	}
	request := func(header string, body []byte) string {
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write(append([]byte(header+"\n"), body...))
		resp, _ := bufio.NewReader(conn).ReadString('\n')
		return strings.TrimSpace(resp)
	}
	big5 := big5uao.Encode("中文")
	for _, tc := range []struct {
		header string
		body   []byte
		what   string
	}{
		{fmt.Sprintf("CREATE_POST Test M.1700000000.A.002 author 0 0 0 0 0 %d 1", len(big5)), append(big5, 'x'), "title"},
		{fmt.Sprintf("CREATE_POST Test M.1700000000.A.002 author 0 0 0 0 0 1 %d", len(big5)), append([]byte("t"), big5...), "content"},
		{fmt.Sprintf("CREATE_COMMENT Test %s u 0 - 0 %d", file, len(big5)), big5, "content"},
		{fmt.Sprintf("EDIT_POST_FILE Test %s author 0 0 1 %d", file, len(big5)), append([]byte("t"), big5...), "content"},
		{fmt.Sprintf("EDIT_POST_TITLE_FILE Test %s author 0 %d", file, len(big5)), big5, "title"},
		{fmt.Sprintf("EDIT_COMMENT_FILE Test %s 1 u 0 %d", file, len(big5)), big5, "content"},
	} {
		if resp := request(tc.header, tc.body); resp != "ERR bbs_invalid_encoding "+tc.what {
			t.Errorf("%s = %q; want bbs_invalid_encoding %s", tc.header, resp, tc.what)
		}
	}
	if got, _ := st.GetPost(p.ID); got.Title != "t" || got.Content != "body\n" {
		t.Errorf("post changed: %q %q", got.Title, got.Content)
	}
	if c, _ := st.GetComments(p.ID, 1, 10); len(c) != 1 || c[0].Content != "c" {
		t.Errorf("comments changed: %+v", c)
	}
	if q, _ := st.GetPostByCommunityFile("Test", "M.1700000000.A.002"); q != nil {
		t.Errorf("refused post created: %+v", q)
	}

	// A new post file in UTF-8 on a Big5 site (an mbbsd bug) is taken, its
	// bytes that are not Big5 kept as escapes, so it renders back whole.
	boardDir := filepath.Join(bbsHome, "boards", "T", "Test")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{
		"M.1700000000.A.003": []byte("中文本文\n"),
		"M.1700000000.A.004": big5uao.Encode("中文本文\n"),
	} {
		if err := os.WriteFile(filepath.Join(boardDir, name), content, 0644); err != nil {
			t.Fatal(err)
		}
	}
	title := []byte("標題")
	header := "CREATE_POST_FILE Test %s author 0 0 0 0 %d"
	if resp := request(fmt.Sprintf(header, "M.1700000000.A.003", len(title)), title); !strings.HasPrefix(resp, "OK ") {
		t.Errorf("UTF-8 file = %q; want OK", resp)
	}
	if q, err := st.GetPostByCommunityFile("Test", "M.1700000000.A.003"); err != nil || !fhdr.Escaped(q.Content) ||
		string((fhdr.Codec{}).EncodeContent([]byte(q.Content))) != "中文本文\n" {
		t.Errorf("UTF-8 file imported as %+v, %v", q, err)
	}
	if resp := request(fmt.Sprintf(header, "M.1700000000.A.004", len(title)), title); !strings.HasPrefix(resp, "OK ") {
		t.Errorf("Big5 file = %q; want OK", resp)
	}
	if q, err := st.GetPostByCommunityFile("Test", "M.1700000000.A.004"); err != nil || q.Content != "中文本文\n" || q.Title != "標題" {
		t.Errorf("Big5 file imported as %+v, %v", q, err)
	}

	// A reason does not stop a removal: one in Big5 is taken leniently.
	if resp := request(fmt.Sprintf("REMOVE_POST_FILE Test %s mod 0 %s", file, big5), nil); !strings.HasPrefix(resp, "OK") {
		t.Errorf("REMOVE_POST_FILE with a Big5 reason = %q; want OK", resp)
	}
	if got, _ := st.GetPost(p.ID); !got.Removed || got.Reason != "中文" {
		t.Errorf("removed %v for %q", got.Removed, got.Reason)
	}
}
