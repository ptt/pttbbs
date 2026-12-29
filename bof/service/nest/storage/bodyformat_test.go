// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"os"
	"strings"
	"testing"

	"bof/lib/posthead"
	"bof/lib/svctext"
	"bof/service/nest/model"
)

const testMarkdown = "# Hello\n\nSome **bold** text.\n\n- one\n- two\n"

func mustCreateMarkdown(t *testing.T, e *Engine) *model.Post {
	t.Helper()
	p, err := e.CreatePost(&model.Post{
		Community:   "Test",
		PostFile:    "M.1700000000.A.MD1",
		Title:       "md post",
		CreatorName: "alice",
		CreatedAt:   1700000000,
		Content:     testMarkdown,
		BodyFormat:  model.BodyFormatMarkdown,
		BBSSiteSig:  "※ 發信站: 批踢踢實業坊(ptt.cc), 來自: 1.2.3.4\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestMarkdownPost checks that a Markdown post keeps its source and format
// and is rendered for the BBS as a BBS post: a header, the text as ANSI,
// then the site signature and the comments.
func TestMarkdownPost(t *testing.T) {
	e, _ := openTestEngine(t)
	p := mustCreateMarkdown(t, e)
	if _, err := e.AddComment(&model.Comment{PostID: p.ID, CreatorName: "bob", Content: "nice", CreatedAt: 1700000100, LegacyType: model.LegacyTypePush}); err != nil {
		t.Fatal(err)
	}

	got, err := e.GetPost(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != testMarkdown || got.BodyFormat != model.BodyFormatMarkdown {
		t.Fatalf("stored %q as %q", got.Content, got.BodyFormat)
	}
	meta, err := e.GetPostMeta(p.ID)
	if err != nil || meta.BodyFormat != model.BodyFormatMarkdown {
		t.Fatalf("meta.sqlite3 has format %q (%v)", meta.BodyFormat, err)
	}
	list, err := e.ListPostMeta("Test")
	if err != nil || len(list) != 1 || list[0].BodyFormat != model.BodyFormatMarkdown {
		t.Fatalf("ListPostMeta: %v %v", list, err)
	}

	out, err := e.RenderFullPostText(p.ID, svctext.UTF8{})
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{
		"作者: alice () 看板: Test\n標題: md post\n時間: ",
		"\x1b[1;33mHello\x1b[m\n",
		"Some \x1b[1mbold\x1b[m text.\n",
		"• one\n• two\n\n--\n※ 發信站: 批踢踢實業坊(ptt.cc), 來自: 1.2.3.4\n",
		"nice",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%q not in the rendering:\n%s", want, text)
		}
	}
	if strings.Contains(text, "**bold**") || strings.Contains(text, "# Hello") {
		t.Errorf("Markdown left in the rendering:\n%s", text)
	}
	// The file of the BBS is the rendering.
	if b, err := os.ReadFile(e.BoardFilePath(got)); err != nil || !strings.Contains(string(b), "作者: alice ()") {
		t.Errorf("board file: %q %v", b, err)
	}
	// BBS posts are as they were.
	bbs := mustCreatePost(t, e, "Test", "M.1700000001.A.BB1", "作者: x\n\n# not a heading\n")
	if bbs.BodyFormat != model.BodyFormatBBS || !strings.HasPrefix(bbs.Text(), "作者: x\n\n# not a heading\n") {
		t.Errorf("BBS post: %q %q", bbs.BodyFormat, bbs.Text())
	}
}

// TestMarkdownEdit checks that edits keep the format unless told, and
// that revisions keep the format they had.
func TestMarkdownEdit(t *testing.T) {
	e, _ := openTestEngine(t)
	p := mustCreateMarkdown(t, e)

	if _, _, err := e.UpdatePost(p.ID, "", "## Edited\n", "alice", 0, 0); err != nil {
		t.Fatal(err)
	}
	got, _ := e.GetPost(p.ID)
	if got.BodyFormat != model.BodyFormatMarkdown || got.Content != "## Edited\n" {
		t.Fatalf("after an edit: %q %q", got.BodyFormat, got.Content)
	}
	if !strings.Contains(got.Text(), "\x1b[1;37mEdited\x1b[m") {
		t.Errorf("not rendered: %q", got.Text())
	}
	r, err := e.GetPostHistory(p.ID, 1)
	if err != nil || r.BodyFormat != model.BodyFormatMarkdown || r.Content != testMarkdown ||
		!strings.Contains(r.BBSContent(), "\x1b[1;33mHello") {
		t.Fatalf("revision: %+v %v", r, err)
	}

	// The same content as BBS text is a change, kept as a revision.
	rev, _, err := e.UpdatePostFormat(p.ID, "", "## Edited\n", model.BodyFormatBBS, "alice", 0, 0)
	if err != nil || rev != 2 {
		t.Fatalf("UpdatePostFormat: rev %d, %v", rev, err)
	}
	got, _ = e.GetPost(p.ID)
	meta, _ := e.GetPostMeta(p.ID)
	if got.BodyFormat != model.BodyFormatBBS || meta.BodyFormat != model.BodyFormatBBS || !strings.HasPrefix(got.Text(), "作者: alice () 看板: Test\n") ||
		!strings.HasSuffix(got.Text(), "\n\n## Edited\n\n--\n※ 發信站: 批踢踢實業坊(ptt.cc), 來自: 1.2.3.4\n") {
		t.Fatalf("as BBS: %q %q %q", got.BodyFormat, meta.BodyFormat, got.Text())
	}
	if rev, _, _ := e.UpdatePostFormat(p.ID, "", got.ShownContent(), model.BodyFormatBBS, "alice", 0, 0); rev != 0 {
		t.Errorf("no change made revision %d", rev)
	}
}

// TestMarkdownHidden checks that a hidden Markdown post keeps its header,
// and gets its format back when shown again.
func TestMarkdownHidden(t *testing.T) {
	e, _ := openTestEngine(t)
	p := mustCreateMarkdown(t, e)
	if err := e.HidePost(p.ID, true, "mod", 0); err != nil {
		t.Fatal(err)
	}
	out, _ := e.RenderFullPostText(p.ID, svctext.UTF8{})
	if !strings.HasPrefix(string(out), "作者: alice () 看板: Test\n") || strings.Contains(string(out), "Hello") {
		t.Errorf("hidden:\n%s", out)
	}
	if err := e.HidePost(p.ID, false, "mod", 0); err != nil {
		t.Fatal(err)
	}
	got, _ := e.GetPost(p.ID)
	if got.Content != testMarkdown || got.BodyFormat != model.BodyFormatMarkdown {
		t.Errorf("shown again: %q %q", got.BodyFormat, got.Content)
	}
}

// TestMarkdownRebuild checks that the format is rebuilt into meta.sqlite3
// from posts.pebble, and is in the dump.
func TestMarkdownRebuild(t *testing.T) {
	e, _ := openTestEngine(t)
	p := mustCreateMarkdown(t, e)
	if _, _, err := e.RebuildSQLiteFromPebble(); err != nil {
		t.Fatal(err)
	}
	meta, err := e.GetPostMeta(p.ID)
	if err != nil || meta.BodyFormat != model.BodyFormatMarkdown {
		t.Fatalf("after rebuild: %q %v", meta.BodyFormat, err)
	}
	if got := postFromMeta(p.ID, model.DecodeRFC822PostMeta(model.EncodeRFC822PostMeta(p))); got.BodyFormat != model.BodyFormatMarkdown {
		t.Errorf("postFromMeta: %q", got.BodyFormat)
	}
}

func TestParseBodyFormat(t *testing.T) {
	for s, want := range map[string]model.BodyFormat{"": "", "-": "", "bbs": "", "markdown": "markdown"} {
		if got, err := model.ParseBodyFormat(s); err != nil || got != want {
			t.Errorf("%q: %q %v", s, got, err)
		}
	}
	if _, err := model.ParseBodyFormat("html"); err == nil {
		t.Error("html accepted")
	}
}

// TestMarkdownBBSHeader checks that a Markdown body never keeps the header
// of the BBS, and that BBS text made of Markdown gets one.
func TestMarkdownBBSHeader(t *testing.T) {
	e, _ := openTestEngine(t)
	bbs := mustCreatePost(t, e, "Test", "M.1700000003.A.BB3", "作者: author () 看板: Test\n標題: t\n時間: x\n\n# body\n")
	if _, _, err := e.UpdatePostFormat(bbs.ID, "", bbs.Content, model.BodyFormatMarkdown, "author", 0, 0); err != nil {
		t.Fatal(err)
	}
	got, _ := e.GetPost(bbs.ID)
	if got.Content != "# body\n" || strings.Count(got.Text(), "作者:") != 1 {
		t.Errorf("to Markdown: %q\n%s", got.Content, got.Text())
	}
	if _, _, err := e.UpdatePostFormat(bbs.ID, "", got.Content, model.BodyFormatBBS, "author", 0, 0); err != nil {
		t.Fatal(err)
	}
	got, _ = e.GetPost(bbs.ID)
	if c := got.ShownContent(); !strings.HasPrefix(c, "作者: author () 看板: Test\n標題: title of M.1700000003.A.BB3\n時間: ") || !strings.HasSuffix(c, "\n\n# body\n") {
		t.Errorf("to BBS: %q", c)
	}
	md, err := e.CreatePost(&model.Post{Community: "Test", PostFile: "M.1700000004.A.MD4", Title: "t", CreatorName: "a",
		Content: "作者: a () 看板: Test\n標題: t\n時間: x\n\nhello\n", BodyFormat: model.BodyFormatMarkdown})
	if err != nil || md.Content != "hello\n" {
		t.Errorf("created %q %v", md.Content, err)
	}
	if s := posthead.Strip("作者: only one line"); s != "作者: only one line" {
		t.Errorf("no blank line: %q", s)
	}
}

// The title in the header of a BBS post follows the title of the post, but
// for what the author wrote there; edits of the body alone keep the header.
func TestBBSHeaderFollowsTitle(t *testing.T) {
	e, _ := openTestEngine(t)
	head := func(title string) string {
		return "作者: alice (小愛) 看板: Test\n標題: " + title + "\n時間: Sun Dec 27 14:35:11 2026\n\n"
	}
	p, err := e.CreatePost(&model.Post{Community: "Test", PostFile: "M.1798353312.A.CDB",
		Title: "甲", CreatorName: "alice", CreatedAt: 1798353312, Content: head("甲") + "內文\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.UpdatePostTitle(p.ID, "乙", "", 0); err != nil {
		t.Fatal(err)
	}
	if c := mustContent(t, e, p.ID); c != head("乙")+"內文\n" {
		t.Fatalf("title: %q", c)
	}
	// The update_title revision keeps the old title and headers, marked MetaOnly.
	if h, err := e.GetPostHistory(p.ID, 1); err != nil || h.Title != "甲" || h.Action != "update_title" || !h.MetaOnly || h.Content != "" || h.BBSContent() != head("甲") {
		t.Fatalf("revision: %+v, %v", h, err)
	}
	quoted := "作者: bob () 看板: Other\n標題: 引用\n時間: 昨天\n\n"
	for _, c := range []struct {
		step, title string
		body        bool
		sent, want  string
	}{
		{"body", "丙", true, "新\n", head("丙") + "新\n"},
		{"body, no title", "", true, "新二\n", head("丙") + "新二\n"},
		{"body that quotes", "丙", true, quoted + "引\n", head("丙") + quoted + "引\n"},
		{"body with the header", "丁", true, head("丙") + "舊頁\n", head("丁") + "舊頁\n"},
		{"whole, same header", "戊", false, head("丁") + "文\n", head("戊") + "文\n"},
		{"whole, own header", "己", false, quoted + "文\n", quoted + "文\n"},
		{"whole, no header", "庚", false, "動畫\n", "動畫\n"},
		{"body, no header", "辛", true, "動畫二\n", "動畫二\n"},
	} {
		if c.body {
			_, _, err = e.UpdatePostBody(p.ID, c.title, c.sent, nil, "alice", 0, 0)
		} else {
			_, _, err = e.UpdatePost(p.ID, c.title, c.sent, "alice", 0, 0)
		}
		if got := mustContent(t, e, p.ID); err != nil || got != c.want {
			t.Fatalf("%s: %q, %v; want %q", c.step, got, err, c.want)
		}
	}
	if _, err := e.UpdatePostTitle(p.ID, "壬", "", 0); err != nil || mustContent(t, e, p.ID) != "動畫二\n" {
		t.Fatalf("no header: %q, %v", mustContent(t, e, p.ID), err)
	}
	// To Markdown and back.
	md, bbs := model.BodyFormatMarkdown, model.BodyFormatBBS
	if _, _, err := e.UpdatePostBody(p.ID, "", "# 文\n", &md, "alice", 0, 0); err != nil || mustContent(t, e, p.ID) != "# 文\n" {
		t.Fatalf("to Markdown: %q, %v", mustContent(t, e, p.ID), err)
	}
	if _, _, err := e.UpdatePostBody(p.ID, "", quoted, &bbs, "alice", 0, 0); err != nil ||
		!strings.HasPrefix(mustContent(t, e, p.ID), "作者: alice (小愛) 看板: Test\n標題: 壬\n") || !strings.HasSuffix(mustContent(t, e, p.ID), "\n\n"+quoted) {
		t.Fatalf("to BBS: %q, %v", mustContent(t, e, p.ID), err)
	}
}

func mustContent(t *testing.T, e *Engine, id uint64) string {
	t.Helper()
	p, err := e.GetPost(id)
	if err != nil {
		t.Fatal(err)
	}
	return p.ShownContent()
}
