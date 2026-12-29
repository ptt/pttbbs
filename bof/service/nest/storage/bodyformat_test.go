// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"os"
	"strings"
	"testing"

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

	out, err := e.RenderFullPostText(p.ID, false)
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
	if rev, _, _ := e.UpdatePostFormat(p.ID, "", got.Content, model.BodyFormatBBS, "alice", 0, 0); rev != 0 {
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
	out, _ := e.RenderFullPostText(p.ID, false)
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

// TestMarkdownBig5 checks that what Big5-UAO lacks in a Markdown post is
// '?' in its Big5 rendering, and variation selectors go.
func TestMarkdownBig5(t *testing.T) {
	e, _ := openTestEngine(t)
	p, err := e.CreatePost(&model.Post{Community: "Test", PostFile: "M.1700000002.A.MD2", Title: "t",
		CreatorName: "alice", CreatedAt: 1700000000, Content: "編輯過了 ✏️，好", BodyFormat: model.BodyFormatMarkdown})
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.RenderFullPostText(p.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "\xff\xfd") || !strings.Contains(string(out), " ?\xa1A") {
		t.Errorf("Big5 rendering: %q", out)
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
	if !strings.HasPrefix(got.Content, "作者: author () 看板: Test\n標題: title of M.1700000003.A.BB3\n時間: ") || !strings.HasSuffix(got.Content, "\n\n# body\n") {
		t.Errorf("to BBS: %q", got.Content)
	}
	md, err := e.CreatePost(&model.Post{Community: "Test", PostFile: "M.1700000004.A.MD4", Title: "t", CreatorName: "a",
		Content: "作者: a () 看板: Test\n標題: t\n時間: x\n\nhello\n", BodyFormat: model.BodyFormatMarkdown})
	if err != nil || md.Content != "hello\n" {
		t.Errorf("created %q %v", md.Content, err)
	}
	if s := model.StripBBSHeader("作者: only one line"); s != "作者: only one line" {
		t.Errorf("no blank line: %q", s)
	}
}
