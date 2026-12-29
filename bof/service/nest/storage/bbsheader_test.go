// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"strings"
	"testing"

	"bof/lib/posthead"
	"bof/lib/svctext"
	"bof/service/nest/model"
)

// What mbbsd wrote and what is kept of it.
func TestRenderHeaders(t *testing.T) {
	e, _ := openTestEngine(t)
	const at = 1798353312
	h := model.BBSHeader{HeaderNickname: "小愛 \"x\""}
	head := h.Lines("alice", "Test", "甲", at)
	late := h
	late.HeaderTime = at - 7
	n := 0
	create := func(content string, h model.BBSHeader) *model.Post {
		t.Helper()
		n++
		p, err := e.CreatePost(&model.Post{Community: "Test", PostFile: "M.1798353312.A.00" + string(rune('0'+n)),
			Title: "甲", CreatorName: "alice", CreatedAt: at, Content: content, BBSHeader: h})
		if err != nil {
			t.Fatal(err)
		}
		if p, err = e.GetPost(p.ID); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, c := range []struct {
		name, content, kept string
		render              bool
	}{
		{"header", head + "文\n", "文\n", true},
		{"earlier", late.Lines("alice", "Test", "甲", at) + "文\n", "文\n", true},
		{"header alone", head, "", true},
		{"twice", head + head + "文\n", head + "文\n", true},
		{"none", "文\n", "文\n", false},
		{"other author", h.Lines("bob", "Test", "甲", at) + "文\n", "", false},
		{"other board", h.Lines("alice", "Other", "甲", at) + "文\n", "", false},
		{"other title", h.Lines("alice", "Test", "乙", at) + "文\n", "", false},
		{"odd time", strings.Replace(head, "時間: ", "時間:  ", 1) + "文\n", "", false},
		{"a line more", strings.TrimSuffix(head, "\n") + "轉信: x\n\n文\n", "", false},
	} {
		p := create(c.content, model.BBSHeader{})
		if !c.render && c.kept == "" {
			c.kept = c.content
		}
		if p.Content != c.kept || p.RenderHeaders != c.render || p.BBSContent() != c.content || p.ShownContent() != c.content {
			t.Errorf("%s: %q %+v, shown %q", c.name, p.Content, p.BBSHeader, p.BBSContent())
		}
	}

	// Asked for (the web): the text is only the body, whatever it is.
	p := create(head+"引\n", model.BBSHeader{RenderHeaders: true, HeaderNickname: h.HeaderNickname})
	if p.Content != head+"引\n" || p.BBSContent() != head+head+"引\n" {
		t.Errorf("body alone: %q", p.BBSContent())
	}

	// Markdown written in mbbsd: its nickname and time stay.
	md, err := e.CreatePost(&model.Post{Community: "Test", PostFile: "M.1798353398.A.001", Title: "甲", CreatorName: "alice",
		CreatedAt: at, Content: late.Lines("alice", "Test", "甲", at) + "# 文\n", BodyFormat: model.BodyFormatMarkdown})
	if err != nil {
		t.Fatal(err)
	}
	if md, _ = e.GetPost(md.ID); md.Content != "# 文\n" || posthead.Of(md.BBSContent()) != late.Lines("alice", "Test", "甲", at) {
		t.Errorf("Markdown: %q %q", md.Content, md.BBSContent())
	}

	// Anonymous posts keep the fixed nickname mbbsd writes.
	anon := model.BBSHeader{HeaderNickname: "猜猜我是誰 ? ^o^"}.Lines("Anonymous.", "Test", "甲", at)
	a, err := e.CreatePost(&model.Post{Community: "Test", PostFile: "M.1798353397.A.001", Title: "甲", CreatorName: "Anonymous.",
		CreatedAt: at, Content: anon + "文\n"})
	if err != nil {
		t.Fatal(err)
	}
	if a, _ = e.GetPost(a.ID); a.Content != "文\n" || a.BBSContent() != anon+"文\n" {
		t.Errorf("anonymous: %q %q", a.Content, a.BBSContent())
	}

	// Edited in mbbsd, which gets and gives the header.
	p = create(head+"文\n", model.BBSHeader{})
	edit := func(step, title, text, kept string, render bool) {
		t.Helper()
		if _, _, err := e.UpdatePost(p.ID, title, text, "alice", 0, 0); err != nil {
			t.Fatal(err)
		}
		if p, _ = e.GetPost(p.ID); p.Content != kept || p.RenderHeaders != render {
			t.Errorf("%s: %q %v", step, p.Content, p.RenderHeaders)
		}
	}
	edit("body", "", p.ShownContent()+"二\n", "文\n二\n", true)
	edit("title and body", "乙", p.ShownContent()+"三\n", "文\n二\n三\n", true)
	if want := h.Lines("alice", "Test", "乙", at); posthead.Of(p.ShownContent()) != want {
		t.Errorf("header %q, want %q", p.ShownContent(), want)
	}
	if _, err := e.UpdatePostTitle(p.ID, "甲", "alice", 0); err != nil {
		t.Fatal(err)
	}
	if err := e.HidePost(p.ID, true, "mod", 0); err != nil {
		t.Fatal(err)
	}
	if q, _ := e.GetPost(p.ID); q.ShownContent() != head+model.HiddenPostBody+"\n" {
		t.Errorf("hidden: %q", q.ShownContent())
	}
	if err := e.HidePost(p.ID, false, "mod", 0); err != nil {
		t.Fatal(err)
	}
	if p, _ = e.GetPost(p.ID); p.ShownContent() != head+"文\n二\n三\n" {
		t.Errorf("shown again: %q", p.ShownContent())
	}
	own := strings.Replace(head, "小愛", "大愛", 1) + "文\n"
	edit("own header", "", own, own, false)
	edit("no header", "", "動畫\n", "動畫\n", false)
	revs, err := e.ListPostHistory(p.ID)
	if err != nil || len(revs) != 5 || revs[0].BBSContent() != head+"文\n" || !revs[3].RenderHeaders || revs[4].BBSContent() != own {
		t.Errorf("revisions: %+v %v", revs, err)
	}

	// Characters Big5 lacks come back from mbbsd as "?".
	p = create("文\n", model.BBSHeader{RenderHeaders: true, HeaderNickname: "😀"})
	if e.cfg.Codec != (svctext.UTF8{}) {
		text := string(e.cfg.Codec.EncodeContent([]byte(p.ShownContent() + "二\n")))
		back, _ := e.cfg.Codec.EscapeContent([]byte(text))
		edit("emoji", "", string(back), "文\n二\n", true)
		if p.HeaderNickname != "😀" {
			t.Errorf("nickname %q", p.HeaderNickname)
		}
	}
}
