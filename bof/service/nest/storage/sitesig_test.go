// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"strings"
	"testing"

	"bof/lib/svctext"
	"bof/service/nest/model"
)

const (
	testOrigin = "※ 發信站: 批踢踢實業坊(ptt.cc), 來自: 1.2.3.4 (臺灣)\n"
	testURL    = "※ 文章網址: https://www.ptt.cc/bbs/test/M.1700000000.A.ABC.html\n"
	testEdit1  = "※ 編輯: author (5.6.7.8 臺灣), 11/30/2026 22:53:26"
	testEdit2  = "※ 編輯: author (9.9.9.9 臺灣), 12/01/2026 00:10:00"
)

var testFrom = model.BBSOrigin{BBSFrom: "1.2.3.4 (臺灣)", BBSURL: "https://www.ptt.cc/bbs/test/M.1700000000.A.ABC.html"}

// The site signature is made when shown; one of another form stays a text.
func TestSiteSigMade(t *testing.T) {
	e, _ := openTestEngine(t)
	p, err := e.CreatePost(&model.Post{Community: "test", PostFile: "M.1700000000.A.ABC", Title: "t",
		CreatorName: "author", Content: "body\n", BBSOrigin: testFrom})
	if err != nil {
		t.Fatal(err)
	}
	other := "※ 發信站: 別站(example.org), 來自: 1.2.3.4\n"
	q := mustCreatePost(t, e, "test", "M.1700000001.A.ABC", "body\n\n--\n"+other)
	show := func(id uint64) string {
		p, err := e.GetPost(id)
		if err != nil {
			t.Fatal(err)
		}
		return p.Text()
	}
	if got := show(p.ID); got != "body\n\n--\n"+testOrigin+testURL {
		t.Errorf("made: %q", got)
	}
	if err := e.HidePost(p.ID, true, "mod", 0); err != nil || strings.Contains(show(p.ID), "1.2.3.4") {
		t.Errorf("hidden: %q %v", show(p.ID), err)
	}
	if err := e.HidePost(p.ID, false, "mod", 0); err != nil {
		t.Fatal(err)
	}
	was := model.SiteOrigin
	defer func() { model.SiteOrigin = was }()
	model.SetSite("新站", "example.com")
	if got := show(p.ID); got != "body\n\n--\n"+strings.Replace(testOrigin, was, "新站(example.com)", 1)+testURL {
		t.Errorf("renamed: %q", got)
	}
	if got := show(q.ID); got != "body\n\n--\n"+other {
		t.Errorf("another site: %q", got)
	}
}

// TestSiteSigApart checks that a new post keeps its site signature apart
// from the body, rendered as it was written, and that edits keep it with
// the line of the last edit only.
func TestSiteSigApart(t *testing.T) {
	e, _ := openTestEngine(t)
	written := "body\n\n--\nmy sig\n\n--\n" + testOrigin + testURL
	p := mustCreatePost(t, e, "test", "M.1700000000.A.ABC", written)
	render := func() string {
		b, err := e.RenderFullPostText(p.ID, svctext.UTF8{})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	got, _ := e.GetPost(p.ID)
	if got.Content != "body\n\n--\nmy sig\n" || got.BBSSiteSig != "" || got.BBSOrigin != testFrom {
		t.Fatalf("kept: %q %q %+v", got.Content, got.BBSSiteSig, got.BBSOrigin)
	}
	if out := render(); out != written {
		t.Fatalf("rendered:\n%s", out)
	}

	// Edits (of the body as fetched for editing) and their lines.
	for i, mark := range []string{testEdit1, testEdit2} {
		if _, _, err := e.UpdatePost(p.ID, "", "body"+strings.Repeat("!", i+1)+"\n\n--\nmy sig\n", "author", 0, 0); err != nil {
			t.Fatal(err)
		}
		if err := e.SetPostEditMark(p.ID, mark); err != nil {
			t.Fatal(err)
		}
	}
	if out := render(); out != "body!!\n\n--\nmy sig\n\n--\n"+testOrigin+testURL+testEdit2+"\n" {
		t.Fatalf("after the edits:\n%s", out)
	}
	// A revision shows the lines of its time.
	r, err := e.GetPostHistory(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if text := r.Text(); text != written {
		t.Fatalf("revision 1:\n%s", text)
	}
	if r, _ = e.GetPostHistory(p.ID, 2); !strings.HasSuffix(r.Text(), testURL+testEdit1+"\n") {
		t.Fatalf("revision 2:\n%s", r.Text())
	}
}

// TestSplitSiteSigs checks taking the site signatures (and their edit
// lines) out of posts kept with them in the body.
func TestSplitSiteSigs(t *testing.T) {
	e, _ := openTestEngine(t)
	written := "body\n\n--\n" + testOrigin + testURL + "※ 編輯: author 來自: 9.9.9.9 (11/29 10:00)\n"
	plain := mustCreatePost(t, e, "test", "M.1700000000.A.ABC", "x\n")
	if err := e.SetPostContent(plain.ID, written); err != nil {
		t.Fatal(err)
	}
	// Edited after being kept: the line apart is newer than the one in it.
	edited := mustCreatePost(t, e, "test", "M.1700000001.A.ABC", "x\n")
	if err := e.SetPostContent(edited.ID, written); err != nil {
		t.Fatal(err)
	}
	p, _ := e.GetPost(edited.ID)
	p.BBSEditMark = testEdit1
	if err := putPostMeta(e.postsDB, p); err != nil {
		t.Fatal(err)
	}
	copied := mustCreatePost(t, e, "test", "M.1700000002.A.ABC", "x\n")
	if err := e.SetPostContent(copied.ID, "copy\n--\n"+testOrigin+"推 bob: hi 11/30 23:00\n"); err != nil {
		t.Fatal(err)
	}

	st, err := e.SplitSiteSigs("test", true)
	if err != nil || st.Posts != 3 || st.Split != 2 || st.Rendered != 1 {
		t.Fatalf("dry run: %+v %v", st, err)
	}
	if got, _ := e.GetPost(plain.ID); got.BBSSiteSig != "" {
		t.Fatal("split in a dry run")
	}
	if st, err = e.SplitSiteSigs("test", false); err != nil || st.Split != 2 || st.Rendered != 1 {
		t.Fatalf("split: %+v %v", st, err)
	}
	if got, _ := e.GetPost(plain.ID); got.Content != "body\n" || got.BBSOrigin != testFrom || got.Text() != written {
		t.Fatalf("plain: %q %q", got.Content, got.BBSSiteSig)
	}
	if got, _ := e.GetPost(edited.ID); got.BBSEditMark != testEdit1 || got.BBSOrigin != testFrom ||
		got.Text() != "body\n\n--\n"+testOrigin+testURL+testEdit1+"\n" {
		t.Fatalf("edited:\n%s", got.Text())
	}
	if got, _ := e.GetPost(copied.ID); got.BBSSiteSig != "" {
		t.Fatalf("with comments: %q", got.BBSSiteSig)
	}
	if st, _ = e.SplitSiteSigs("test", false); st.Split != 0 {
		t.Fatalf("split again: %+v", st)
	}
}

// TestSplitSiteSigsKeptWithEdits checks that site signatures kept apart
// with their edit lines get those taken out too.
func TestSplitSiteSigsKeptWithEdits(t *testing.T) {
	e, _ := openTestEngine(t)
	p := mustCreatePost(t, e, "test", "M.1700000000.A.ABC", "body\n")
	p.BBSSiteSig = testOrigin + testURL + testEdit1 + "\n" + testEdit2 + "\n"
	if err := putPostMeta(e.postsDB, p); err != nil {
		t.Fatal(err)
	}
	if st, err := e.SplitSiteSigs("test", false); err != nil || st.Split != 1 || st.Rendered != 1 {
		t.Fatalf("split: %+v %v", st, err)
	}
	got, _ := e.GetPost(p.ID)
	if got.BBSOrigin != testFrom || got.BBSSiteSig != "" || got.BBSEditMark != testEdit2 {
		t.Fatalf("kept: %q %q", got.SiteSig(), got.BBSEditMark)
	}
}
