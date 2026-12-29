// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"path/filepath"
	"strings"
	"testing"

	"bof-site/big5uao"
	"bof-site/fhdr"
	"bof/lib/svctext"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/storage"
)

// Clients send text in UTF-8 (converted from the BBS encodings), and new
// post files in the storage encoding: anything else is refused, not stored.
func TestServerRejectsInvalidEncoding(t *testing.T) {
	s := start(t, storage.Config{Codec: fhdr.Codec{}}, daemon.ServerConfig{})
	st := s.st
	const file = "M.1700000000.A.001"
	p, err := st.CreatePost(&model.Post{Community: "Test", PostFile: file, Title: "t",
		CreatorName: "author", Content: "body\n", CreatedAt: 1700000000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddComment(&model.Comment{PostID: p.ID, CreatorName: "u", Content: "c", CreatedAt: 1700000001}); err != nil {
		t.Fatal(err)
	}
	big5 := big5uao.Encode("中文")
	for _, tc := range []struct {
		field, cmd string
		kv         []any
	}{
		{"name", "CREATE_POST", of("Test", "M.1700000000.A.002", "creator_name", "author", "name", big5, "body", "x")},
		{"body", "CREATE_POST", of("Test", "M.1700000000.A.002", "creator_name", "author", "name", "t", "body", big5)},
		{"content", "CREATE_COMMENT", of("Test", file, "creator_name", "u", "content", big5)},
		{"body", "EDIT_POST", of("Test", file, "person_name", "author", "name", "t", "body", big5)},
		{"name", "EDIT_POST", of("Test", file, "person_name", "author", "name", big5)},
		{"content", "EDIT_COMMENT", of("Test", file, "bbs_floor", 1, "person_name", "u", "content", big5)},
	} {
		if msg := s.fails("bbs_invalid_encoding", tc.cmd, tc.kv...); msg != tc.field {
			t.Errorf("%s: the bad field is %q; want %q", tc.cmd, msg, tc.field)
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
	boardDir := s.boardDir("Test")
	for name, content := range map[string][]byte{
		"M.1700000000.A.003": []byte("中文本文\n"),
		"M.1700000000.A.004": big5uao.Encode("中文本文\n"),
	} {
		write(t, filepath.Join(boardDir, name), content)
		s.call("CREATE_POST", of("Test", name, "creator_name", "author", "name", "標題")...)
	}
	if q, err := st.GetPostByCommunityFile("Test", "M.1700000000.A.003"); err != nil || !svctext.Escaped(q.Content) ||
		string((fhdr.Codec{}).EncodeContent([]byte(q.Content))) != "中文本文\n" {
		t.Errorf("UTF-8 file imported as %+v, %v", q, err)
	}
	if q, err := st.GetPostByCommunityFile("Test", "M.1700000000.A.004"); err != nil || q.Content != "中文本文\n" || q.Title != "標題" {
		t.Errorf("Big5 file imported as %+v, %v", q, err)
	}

	// A reason does not stop a removal: one not in UTF-8 is kept escaped.
	s.call("REMOVE_POST", of("Test", file, "person_name", "mod", "reason", big5)...)
	if got, _ := st.GetPost(p.ID); !got.Removed || got.Reason != svctext.EscapeUTF8(big5) {
		t.Errorf("removed %v for %q", got.Removed, got.Reason)
	}
}

// TestMarkdownBig5 checks that what Big5-UAO lacks in a Markdown post is
// '?' in its Big5 rendering, and variation selectors go.
func TestMarkdownBig5(t *testing.T) {
	e := start(t, storage.Config{}, daemon.ServerConfig{}).st
	p, err := e.CreatePost(&model.Post{Community: "Test", PostFile: "M.1700000002.A.MD2", Title: "t",
		CreatorName: "alice", CreatedAt: 1700000000, Content: "編輯過了 ✏️，好", BodyFormat: model.BodyFormatMarkdown})
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.RenderFullPostText(p.ID, fhdr.Codec{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "\xff\xfd") || !strings.Contains(string(out), " ?\xa1A") {
		t.Errorf("Big5 rendering: %q", out)
	}
}
