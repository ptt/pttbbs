// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package lemmy

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"pttbbs/nest/model"
	"pttbbs/nest/storage"
)

func openTest(t *testing.T) (*storage.Engine, *Service) {
	t.Helper()
	dir := t.TempDir()
	e, err := storage.OpenEngine(storage.Config{
		BBSHome:        filepath.Join(dir, "bbshome"),
		DataDir:        filepath.Join(dir, "data"),
		CacheDir:       filepath.Join(dir, "cache"),
		FilterEncoding: "utf-8",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e, &Service{Storage: e, SiteURL: "https://bbs.example"}
}

func mustPost(t *testing.T, e *storage.Engine, community, file, title string, at int64, creator model.PersonID) *model.Post {
	t.Helper()
	p, err := e.CreatePost(&model.Post{Community: community, PostFile: file, Title: title, CreatorName: "author", CreatorID: creator, CreatedAt: at, Content: "body of " + title})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGetPostsAndComments(t *testing.T) {
	e, s := openTest(t)
	reg := e.Communities()
	for _, c := range []*model.Community{
		{Name: "Board", Title: "a board"},
		{Name: "Secret", Title: "hidden", Flags: model.BrdHide},
		{Name: "Anon", Title: "anonymous", Flags: model.BrdAnonymous},
	} {
		c.Derive()
		if _, err := reg.Upsert(c); err != nil {
			t.Fatal(err)
		}
	}
	alice := model.MakePersonID(7, 1600000000)
	old := mustPost(t, e, "Board", "M.1000.A.001", "old", 1000, alice)
	pinned := mustPost(t, e, "Board", "M.1500.A.001", "pinned", 1500, alice)
	newer := mustPost(t, e, "Board", "M.2000.A.001", "newer", 2000, alice)
	mustPost(t, e, "Secret", "M.3000.A.001", "secret", 3000, alice)
	anon := mustPost(t, e, "Anon", "M.2500.A.001", "anon", 2500, alice)
	if err := e.SetPostMeta("Board", pinned.PostFile, model.FileBottom, 0); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"v1", "v2"} {
		if _, _, err := e.VotePost(old.ID, name, model.MakePersonID(10+i, 1600000000), model.VoteUp, 0, ""); err != nil {
			t.Fatal(err)
		}
	}
	for i, content := range []string{"first", "second", "third"} {
		if _, err := e.AddComment(&model.Comment{PostID: newer.ID, CreatorName: "c" + content, CreatedAt: int64(2100 + i*1000), Content: content, LegacyType: model.LegacyTypePush}); err != nil {
			t.Fatal(err)
		}
	}

	// One community: the pinned (featured) post first, then the newest.
	r, err := s.GetPosts(GetPosts{CommunityName: "board"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, pv := range r.Posts {
		ids = append(ids, pv.Post.ID)
		if pv.Post.Body != nil {
			t.Errorf("GetPosts returned the body of post %d", pv.Post.ID)
		}
	}
	if len(ids) != 3 || ids[0] != int64(pinned.ID) || ids[1] != int64(newer.ID) || ids[2] != int64(old.ID) {
		t.Fatalf("GetPosts(Board) = %v", ids)
	}
	if pv := r.Posts[0]; !pv.Post.FeaturedCommunity || pv.Community.Name != "Board" || pv.Creator.Name != "author" || pv.Creator.ID != 1 ||
		pv.Post.APID != "https://bbs.example/post/2" {
		t.Fatalf("featured post view: %+v", pv)
	}
	if c := r.Posts[2].Counts; c.Upvotes != 2 || c.Score != 2 {
		t.Fatalf("counts of the old post: %+v", c)
	}
	if r.Posts[1].Counts.Comments != 3 {
		t.Fatalf("counts of the newer post: %+v", r.Posts[1].Counts)
	}
	// Top, paging.
	if r, _ := s.GetPosts(GetPosts{CommunityID: old.CommunityID, Sort: "TopAll", Limit: 1, Page: 2}); len(r.Posts) != 1 || r.Posts[0].Post.ID != int64(old.ID) {
		t.Fatalf("GetPosts(TopAll, page 2) = %+v", r.Posts)
	}

	// Every community: not the hidden one; the anonymous author is shown by
	// name only.
	all, err := s.GetPosts(GetPosts{Sort: "New"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Posts) != 4 || all.Posts[0].Post.ID != int64(anon.ID) {
		t.Fatalf("GetPosts(all) = %+v", all.Posts)
	}
	if all.Posts[0].Creator.ID == r.Posts[0].Creator.ID {
		t.Fatalf("anonymous post shown with its author's person")
	}
	if _, err := s.GetPosts(GetPosts{CommunityName: "Secret"}); !errors.Is(err, ErrCouldntFindCommun) {
		t.Fatalf("GetPosts(Secret) = %v", err)
	}
	if _, err := s.GetPosts(GetPosts{Sort: "Controversial"}); !errors.Is(err, ErrInvalidSort) {
		t.Fatalf("GetPosts(Controversial) = %v", err)
	}

	// GetPost has the body, unless the post is hidden (PTT: locked): then it
	// is removed for Lemmy clients.
	gp, err := s.GetPost(GetPost{ID: int64(newer.ID)})
	if err != nil || gp.PostView.Post.Body == nil || *gp.PostView.Post.Body != "body of newer" {
		t.Fatalf("GetPost = %+v, %v", gp, err)
	}
	if err := s.Storage.HidePost(newer.ID, true, "sysop", 1); err != nil {
		t.Fatal(err)
	}
	hp, err := s.GetPost(GetPost{ID: int64(newer.ID)})
	if err != nil || !hp.PostView.Post.Removed || hp.PostView.Post.Locked || hp.PostView.Post.Body != nil {
		t.Fatalf("GetPost of a hidden post = %+v, %v", hp, err)
	}
	if err := s.Storage.HidePost(newer.ID, false, "sysop", 1); err != nil {
		t.Fatal(err)
	}
	if gp, err := s.GetPost(GetPost{ID: int64(newer.ID)}); err != nil || gp.PostView.Post.Body == nil || *gp.PostView.Post.Body != "body of newer" {
		t.Fatalf("GetPost of a shown post = %+v, %v", gp, err)
	}

	// Comments by floor, or newest first.
	cr, err := s.GetComments(GetComments{PostID: int64(newer.ID), Limit: 2})
	if err != nil || len(cr.Comments) != 2 || cr.Comments[0].Comment.BBSFloor != 1 || cr.Comments[0].Comment.Content != "first" ||
		cr.Comments[0].Comment.BBSType != "push" || cr.Comments[0].Comment.ID != int64(newer.ID<<16|1) ||
		cr.Comments[0].Comment.Path != fmt.Sprintf("0.%d", newer.ID<<16|1) {
		t.Fatalf("GetComments = %+v, %v", cr, err)
	}
	cr, err = s.GetComments(GetComments{PostID: int64(newer.ID), Sort: "New", Limit: 2, Page: 1})
	if err != nil || len(cr.Comments) != 2 || cr.Comments[0].Comment.Content != "third" || cr.Comments[1].Comment.Content != "second" {
		t.Fatalf("GetComments(New) = %+v, %v", cr, err)
	}
	gc, err := s.GetComment(GetComment{ID: cr.Comments[0].Comment.ID})
	if err != nil || gc.CommentView.Comment.BBSFloor != 3 || gc.CommentView.Post.ID != int64(newer.ID) {
		t.Fatalf("GetComment = %+v, %v", gc, err)
	}
	if gp, err := s.GetPost(GetPost{CommentID: gc.CommentView.Comment.ID}); err != nil || gp.PostView.Post.ID != int64(newer.ID) {
		t.Fatalf("GetPost(comment_id) = %+v, %v", gp, err)
	}
}

func TestHandle(t *testing.T) {
	e, s := openTest(t)
	p := mustPost(t, e, "Board", "M.1000.A.001", "hello", 1000, 0)

	out, err := s.Handle("GetPost", []byte(`{"id":1}`))
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		PostView struct {
			Post map[string]any `json:"post"`
		} `json:"post_view"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	post := resp.PostView.Post
	if post["name"] != "hello" || post["id"] != float64(p.ID) || !strings.HasSuffix(post["published"].(string), "Z") {
		t.Fatalf("GetPost JSON: %s", out)
	}
	if _, err := s.Handle("GetPost", []byte(`{"id":99}`)); !errors.Is(err, ErrCouldntFindPost) {
		t.Fatalf("GetPost(99) = %v", err)
	}
	if _, err := s.Handle("GetPost", []byte(`{`)); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("bad JSON = %v", err)
	}
	if _, err := s.Handle("Nope", nil); !errors.Is(err, ErrUnknownMethod) {
		t.Fatalf("unknown method = %v", err)
	}
}

func TestReportCounts(t *testing.T) {
	e, s := openTest(t)
	p := mustPost(t, e, "Board", "M.1000.A.001", "hello", 1000, 0)
	want := `{"counts":[]}`
	if out, err := s.Handle("BBSGetReportCounts", []byte(`{}`)); err != nil || string(out) != want {
		t.Errorf("none = %s, %v", out, err)
	}
	r := &storage.Report{Type: storage.ReportPost, CommunityID: p.CommunityID, CreatorName: "a", PostFile: p.PostFile, Reason: "spam", Published: 1}
	if err := e.Communities().Moderation().CreateReport(r, 3, 3600); err != nil {
		t.Fatal(err)
	}
	want = fmt.Sprintf(`{"counts":[{"community_id":%d,"bbs_community_name":"Board","post_reports":1,"comment_reports":0}]}`, p.CommunityID)
	if out, err := s.Handle("BBSGetReportCounts", nil); err != nil || string(out) != want {
		t.Errorf("one = %s, %v", out, err)
	}
}

// A gateway that checks who may read (bbs_all) is served hidden boards.
func TestBBSGetPosts(t *testing.T) {
	e, s := openTest(t)
	reg := e.Communities()
	for _, c := range []*model.Community{
		{Name: "Board", Title: "a board"},
		{Name: "Secret", Title: "hidden", Flags: model.BrdHide},
	} {
		c.Derive()
		if _, err := reg.Upsert(c); err != nil {
			t.Fatal(err)
		}
	}
	open := mustPost(t, e, "Board", "M.1000.A.001", "open", 1000, 0)
	secret := mustPost(t, e, "Secret", "M.2000.A.001", "secret", 2000, 0)

	// Without bbs_all: hidden community, missing, and non-positive IDs are skipped.
	out, err := s.Handle("BBSGetPosts", []byte(fmt.Sprintf(`{"ids":[%d,%d,999,0,-1]}`, open.ID, secret.ID)))
	if err != nil {
		t.Fatal(err)
	}
	var resp GetPostsResponse
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Posts) != 1 || resp.Posts[0].Post.ID != int64(open.ID) || resp.Posts[0].Post.Body == nil || *resp.Posts[0].Post.Body == "" {
		t.Fatalf("BBSGetPosts() = %+v", resp.Posts)
	}

	// With bbs_all: hidden community post is included with body.
	r, err := s.BBSGetPosts(BBSGetPosts{IDs: []int64{int64(open.ID), int64(secret.ID)}, BBSAll: true})
	if err != nil || len(r.Posts) != 2 || r.Posts[1].Post.Body == nil {
		t.Fatalf("BBSGetPosts(bbs_all) = %+v, %v", r, err)
	}

	// Empty list returns empty slice, not error.
	if r, err := s.BBSGetPosts(BBSGetPosts{}); err != nil || len(r.Posts) != 0 {
		t.Fatalf("BBSGetPosts(empty) = %+v, %v", r, err)
	}
}

func TestBBSAll(t *testing.T) {
	e, s := openTest(t)
	reg := e.Communities()
	for _, c := range []*model.Community{
		{Name: "Board", Title: "a board"},
		{Name: "Secret", Title: "hidden", Flags: model.BrdHide},
	} {
		c.Derive()
		if _, err := reg.Upsert(c); err != nil {
			t.Fatal(err)
		}
	}
	alice := model.MakePersonID(7, 1600000000)
	mustPost(t, e, "Board", "M.1000.A.001", "open", 1000, alice)
	secret := mustPost(t, e, "Secret", "M.2000.A.001", "secret", 2000, alice)

	if _, err := s.GetPost(GetPost{ID: int64(secret.ID)}); err == nil {
		t.Fatal("GetPost served a hidden board without bbs_all")
	}
	if r, err := s.GetPost(GetPost{ID: int64(secret.ID), BBSAll: true}); err != nil || r.PostView.Post.Name != "secret" {
		t.Fatalf("GetPost(bbs_all) = %+v, %v", r, err)
	}
	if _, err := s.GetComments(GetComments{PostID: int64(secret.ID), BBSAll: true}); err != nil {
		t.Fatalf("GetComments(bbs_all): %v", err)
	}
	r, err := s.GetPosts(GetPosts{BBSAll: true, BBSCommunityNames: []string{"Secret"}})
	if err != nil || len(r.Posts) != 1 || r.Posts[0].Post.Name != "secret" {
		t.Fatalf("GetPosts(bbs_community_names) = %+v, %v", r, err)
	}
	r, err = s.GetPosts(GetPosts{})
	if err != nil || len(r.Posts) != 1 || r.Posts[0].Post.Name != "open" {
		t.Fatalf("GetPosts() = %+v, %v", r, err)
	}
}

// TestBodyFormat checks bbs_body_format: "markdown" with the source as the
// body, absent for BBS posts.
func TestBodyFormat(t *testing.T) {
	e, s := openTest(t)
	c := &model.Community{Name: "Board", Title: "a board"}
	c.Derive()
	if _, err := e.Communities().Upsert(c); err != nil {
		t.Fatal(err)
	}
	bbs := mustPost(t, e, "Board", "M.1000.A.001", "bbs", 1000, 0)
	md, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.2000.A.001", Title: "md", CreatorName: "author",
		CreatedAt: 2000, Content: "# Hi\n\n**there**\n", BodyFormat: model.BodyFormatMarkdown})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.GetPost(GetPost{ID: int64(md.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if p := r.PostView.Post; p.BBSBodyFormat != "markdown" || p.Body == nil || *p.Body != "# Hi\n\n**there**\n" {
		t.Errorf("markdown post: %+v", p)
	}
	r, err = s.GetPost(GetPost{ID: int64(bbs.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(r.PostView.Post); strings.Contains(string(b), "bbs_body_format") {
		t.Errorf("BBS post: %s", b)
	}
	list, err := s.GetPosts(GetPosts{CommunityName: "Board"})
	if err != nil {
		t.Fatal(err)
	}
	for _, pv := range list.Posts {
		if want := map[int64]string{int64(md.ID): "markdown", int64(bbs.ID): ""}[pv.Post.ID]; pv.Post.BBSBodyFormat != want {
			t.Errorf("GetPosts %d: %q", pv.Post.ID, pv.Post.BBSBodyFormat)
		}
	}
}

func TestGetPostsAndCommentsByCreator(t *testing.T) {
	e, s := openTest(t)
	reg := e.Communities()
	for _, c := range []*model.Community{
		{Name: "Board", Title: "a board"},
		{Name: "Secret", Title: "hidden", Flags: model.BrdHide},
		{Name: "Anon", Title: "anonymous", Flags: model.BrdAnonymous},
	} {
		c.Derive()
		if _, err := reg.Upsert(c); err != nil {
			t.Fatal(err)
		}
	}
	alice := model.MakePersonID(7, 1600000000)
	// Old post before current account's published time.
	if _, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.900.A.001", Title: "pre", CreatorName: "alice", CreatorID: alice, CreatedAt: 900, Content: "pre"}); err != nil {
		t.Fatal(err)
	}
	p1, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.1500.A.001", Title: "p1", CreatorName: "Alice", CreatorID: alice, CreatedAt: 1500, Content: "b1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.1600.A.001", Title: "anon-post", CreatorName: "alice", CreatorID: alice, CreatedAt: 1600, Filemode: model.FileAnonymous, Content: "secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.CreatePost(&model.Post{Community: "Anon", PostFile: "M.1700.A.001", Title: "in-anon", CreatorName: "alice", CreatorID: alice, CreatedAt: 1700, Content: "anon"}); err != nil {
		t.Fatal(err)
	}
	sec, err := e.CreatePost(&model.Post{Community: "Secret", PostFile: "M.1800.A.001", Title: "in-secret", CreatorName: "alice", CreatorID: alice, CreatedAt: 1800, Content: "sec"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddComment(&model.Comment{PostID: p1.ID, CreatorName: "alice", CreatorID: alice, CreatedAt: 1900, Content: "c1", LegacyType: model.LegacyTypePush}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddComment(&model.Comment{PostID: sec.ID, CreatorName: "alice", CreatorID: alice, CreatedAt: 2000, Content: "c-secret", LegacyType: model.LegacyTypePush}); err != nil {
		t.Fatal(err)
	}

	posts, err := s.GetPosts(GetPosts{CreatorName: "alice", BBSSince: 1000, BBSAll: true, BBSCommunityNames: []string{"Board", "Anon"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(posts.Posts) != 1 || posts.Posts[0].Post.Name != "p1" {
		t.Fatalf("GetPosts by creator = %+v", posts.Posts)
	}

	comments, err := s.GetComments(GetComments{CreatorName: "alice", BBSSince: 1000, BBSAll: true, BBSCommunityNames: []string{"Board", "Anon"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(comments.Comments) != 1 || comments.Comments[0].Comment.Content != "c1" || comments.Comments[0].Post.Name != "p1" {
		t.Fatalf("GetComments by creator = %+v", comments.Comments)
	}

	counts, err := s.GetPersonCounts(GetPersonCounts{CreatorName: "alice", BBSSince: 1000, BBSAll: true, BBSCommunityNames: []string{"Board", "Anon"}})
	if err != nil {
		t.Fatal(err)
	}
	if counts.PostCount != 1 || counts.CommentCount != 1 {
		t.Fatalf("GetPersonCounts = %+v, want {PostCount:1 CommentCount:1}", counts)
	}
}

func TestGetPostsNewIDOnly(t *testing.T) {
	e, s := openTest(t)

	if _, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.1000.A.001", Title: "old-user", CreatorName: "alice", CreatedAt: 1000, Content: "hello"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.2000.A.001", Title: "new-user", CreatorName: "bob", CreatedAt: 2000, Content: "hi", IsNewID: true}); err != nil {
		t.Fatal(err)
	}
	resp, err := s.GetPosts(GetPosts{Sort: "New", BBSAll: true, BBSCommunityNames: []string{"Board"}, BBSNewIDOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Posts) != 1 || resp.Posts[0].Post.Name != "new-user" {
		t.Fatalf("GetPosts NewIDOnly = %+v, want [new-user]", resp.Posts)
	}
}
