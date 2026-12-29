// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package lemmy

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"bof/lib/flags"
	"bof/lib/svctext"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
	sitetest "bof/siteapi/test"
)

func openTest(t *testing.T) (*storage.Engine, *Service) {
	t.Helper()
	dir := t.TempDir()
	e, err := storage.OpenEngine(storage.Config{
		BBSHome: filepath.Join(dir, "bbshome"), Files: sitetest.PostFiles(filepath.Join(dir, "bbshome")),
		DataDir:  filepath.Join(dir, "data"),
		CacheDir: filepath.Join(dir, "cache"),
		Codec:    svctext.UTF8{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e, &Service{Storage: e}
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
		{Name: "Secret", Title: "hidden", Flags: flags.CommunityHidden},
		{Name: "Anon", Title: "anonymous", Flags: flags.CommunityBBSAnonymous},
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
	if err := e.SetPostMeta("Board", pinned.PostFile, flags.PostFeatured, 0); err != nil {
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
	r, err := s.GetPosts(protocol.GetPosts{CommunityName: "board"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, pv := range r {
		ids = append(ids, pv.ID)
		if pv.Body != nil {
			t.Errorf("GetPosts returned the body of post %d", pv.ID)
		}
	}
	if len(ids) != 3 || ids[0] != int64(pinned.ID) || ids[1] != int64(newer.ID) || ids[2] != int64(old.ID) {
		t.Fatalf("GetPosts(Board) = %v", ids)
	}
	if pv := r[0]; !pv.FeaturedCommunity || pv.Community != "Board" || pv.Creator.Creator != "author" || pv.CreatorID != 1 {
		t.Fatalf("featured post view: %+v", pv)
	}
	if c := r[2]; c.Upvotes != 2 || c.Downvotes != 0 {
		t.Fatalf("counts of the old post: %+v", c)
	}
	if r[1].Comments != 3 {
		t.Fatalf("counts of the newer post: %+v", r[1])
	}
	// Top, paging.
	if r, _ := s.GetPosts(protocol.GetPosts{CommunityID: old.CommunityID, Sort: "TopAll", Limit: 1, Page: 2}); len(r) != 1 || r[0].ID != int64(old.ID) {
		t.Fatalf("GetPosts(TopAll, page 2) = %+v", r)
	}

	// Every community: not the hidden one; the anonymous author is shown by
	// name only.
	all, err := s.GetPosts(protocol.GetPosts{Sort: "New"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 || all[0].ID != int64(anon.ID) {
		t.Fatalf("GetPosts(all) = %+v", all)
	}
	if all[0].CreatorID == r[0].CreatorID {
		t.Fatalf("anonymous post shown with its author's person")
	}
	if _, err := s.GetPosts(protocol.GetPosts{CommunityName: "Secret"}); !errors.Is(err, ErrCouldntFindCommun) {
		t.Fatalf("GetPosts(Secret) = %v", err)
	}
	if _, err := s.GetPosts(protocol.GetPosts{Sort: "Controversial"}); !errors.Is(err, ErrInvalidSort) {
		t.Fatalf("GetPosts(Controversial) = %v", err)
	}

	// GetPost has the body, unless the post is hidden (PTT: locked): then it
	// is removed for Lemmy clients.
	gp, err := s.GetPost(protocol.GetPost{ID: int64(newer.ID)})
	if err != nil || gp.Body == nil || *gp.Body != "body of newer" {
		t.Fatalf("GetPost = %+v, %v", gp, err)
	}
	if err := s.Storage.HidePost(newer.ID, true, "sysop", 1); err != nil {
		t.Fatal(err)
	}
	hp, err := s.GetPost(protocol.GetPost{ID: int64(newer.ID)})
	if err != nil || !hp.Hidden || hp.Locked || hp.Body != nil {
		t.Fatalf("GetPost of a hidden post = %+v, %v", hp, err)
	}
	if err := s.Storage.HidePost(newer.ID, false, "sysop", 1); err != nil {
		t.Fatal(err)
	}
	if gp, err := s.GetPost(protocol.GetPost{ID: int64(newer.ID)}); err != nil || gp.Body == nil || *gp.Body != "body of newer" {
		t.Fatalf("GetPost of a shown post = %+v, %v", gp, err)
	}

	// Comments by floor, or newest first.
	cr, _, err := s.GetComments(protocol.GetComments{PostID: int64(newer.ID), Limit: 2})
	if err != nil || len(cr) != 2 || cr[0].Floor != 1 || cr[0].Content != "first" ||
		cr[0].Type != int(model.LegacyTypePush) || cr[0].ID != int64(newer.ID<<16|1) {
		t.Fatalf("GetComments = %+v, %v", cr, err)
	}
	cr, _, err = s.GetComments(protocol.GetComments{PostID: int64(newer.ID), Sort: "New", Limit: 2, Page: 1})
	if err != nil || len(cr) != 2 || cr[0].Content != "third" || cr[1].Content != "second" {
		t.Fatalf("GetComments(New) = %+v, %v", cr, err)
	}
	gc, err := s.GetComment(protocol.GetComment{ID: cr[0].ID})
	if err != nil || gc.Floor != 3 || gc.PostID() != int64(newer.ID) {
		t.Fatalf("GetComment = %+v, %v", gc, err)
	}
	if gp, err := s.GetPost(protocol.GetPost{CommentID: gc.ID}); err != nil || gp.ID != int64(newer.ID) {
		t.Fatalf("GetPost(comment_id) = %+v, %v", gp, err)
	}
}

func TestReportCounts(t *testing.T) {
	e, s := openTest(t)
	p := mustPost(t, e, "Board", "M.1000.A.001", "hello", 1000, 0)
	if out, err := s.BBSGetReportCounts(); err != nil || len(out) != 0 {
		t.Errorf("none = %+v, %v", out, err)
	}
	r := &storage.Report{Type: storage.ReportPost, CommunityID: p.CommunityID, CreatorName: "a", PostFile: p.PostFile, Reason: "spam", Published: 1}
	if err := e.Communities().Moderation().CreateReport(r, 3, 3600); err != nil {
		t.Fatal(err)
	}
	want := protocol.ReportCount{CommunityID: p.CommunityID, Community: "Board", Posts: 1}
	if out, err := s.BBSGetReportCounts(); err != nil || len(out) != 1 || out[0] != want {
		t.Errorf("one = %+v, %v", out, err)
	}
}

// A gateway that checks who may read (bbs_all) is served hidden boards.
func TestBBSGetPosts(t *testing.T) {
	e, s := openTest(t)
	reg := e.Communities()
	for _, c := range []*model.Community{
		{Name: "Board", Title: "a board"},
		{Name: "Secret", Title: "hidden", Flags: flags.CommunityHidden},
	} {
		c.Derive()
		if _, err := reg.Upsert(c); err != nil {
			t.Fatal(err)
		}
	}
	open := mustPost(t, e, "Board", "M.1000.A.001", "open", 1000, 0)
	secret := mustPost(t, e, "Secret", "M.2000.A.001", "secret", 2000, 0)

	// Without bbs_all: hidden community, missing, and non-positive IDs are skipped.
	resp := s.BBSGetPosts([]int64{int64(open.ID), int64(secret.ID), 999, 0, -1}, false)
	if len(resp) != 1 || resp[0].ID != int64(open.ID) || resp[0].Body == nil || *resp[0].Body == "" {
		t.Fatalf("BBSGetPosts() = %+v", resp)
	}

	// With bbs_all: hidden community post is included with body.
	r := s.BBSGetPosts([]int64{int64(open.ID), int64(secret.ID)}, true)
	if len(r) != 2 || r[1].Body == nil {
		t.Fatalf("BBSGetPosts(bbs_all) = %+v", r)
	}

	// Empty list returns empty slice, not error.
	if r := s.BBSGetPosts(nil, true); len(r) != 0 {
		t.Fatalf("BBSGetPosts(empty) = %+v", r)
	}
}

func TestBBSAll(t *testing.T) {
	e, s := openTest(t)
	reg := e.Communities()
	for _, c := range []*model.Community{
		{Name: "Board", Title: "a board"},
		{Name: "Secret", Title: "hidden", Flags: flags.CommunityHidden},
	} {
		c.Derive()
		if _, err := reg.Upsert(c); err != nil {
			t.Fatal(err)
		}
	}
	alice := model.MakePersonID(7, 1600000000)
	mustPost(t, e, "Board", "M.1000.A.001", "open", 1000, alice)
	secret := mustPost(t, e, "Secret", "M.2000.A.001", "secret", 2000, alice)

	if _, err := s.GetPost(protocol.GetPost{ID: int64(secret.ID)}); err == nil {
		t.Fatal("GetPost served a hidden board without bbs_all")
	}
	if r, err := s.GetPost(protocol.GetPost{ID: int64(secret.ID), All: true}); err != nil || r.Name != "secret" {
		t.Fatalf("GetPost(bbs_all) = %+v, %v", r, err)
	}
	if _, _, err := s.GetComments(protocol.GetComments{PostID: int64(secret.ID), All: true}); err != nil {
		t.Fatalf("GetComments(bbs_all): %v", err)
	}
	r, err := s.GetPosts(protocol.GetPosts{All: true, CommunityNames: []string{"Secret"}})
	if err != nil || len(r) != 1 || r[0].Name != "secret" {
		t.Fatalf("GetPosts(bbs_community_names) = %+v, %v", r, err)
	}
	r, err = s.GetPosts(protocol.GetPosts{})
	if err != nil || len(r) != 1 || r[0].Name != "open" {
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
	r, err := s.GetPost(protocol.GetPost{ID: int64(md.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if p := r; p.BodyFormat != "markdown" || p.Body == nil || *p.Body != "# Hi\n\n**there**\n" {
		t.Errorf("markdown post: %+v", p)
	}
	r, err = s.GetPost(protocol.GetPost{ID: int64(bbs.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if r.BodyFormat != "" {
		t.Errorf("BBS post: %+v", r)
	}
	list, err := s.GetPosts(protocol.GetPosts{CommunityName: "Board"})
	if err != nil {
		t.Fatal(err)
	}
	for _, pv := range list {
		if want := map[int64]string{int64(md.ID): "markdown", int64(bbs.ID): ""}[pv.ID]; pv.BodyFormat != want {
			t.Errorf("GetPosts %d: %q", pv.ID, pv.BodyFormat)
		}
	}
}

func TestGetPostsAndCommentsByCreator(t *testing.T) {
	e, s := openTest(t)
	reg := e.Communities()
	for _, c := range []*model.Community{
		{Name: "Board", Title: "a board"},
		{Name: "Secret", Title: "hidden", Flags: flags.CommunityHidden},
		{Name: "Anon", Title: "anonymous", Flags: flags.CommunityBBSAnonymous},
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
	if _, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.1600.A.001", Title: "anon-post", CreatorName: "Anonymous.", CreatorID: 0, CreatedAt: 1600, Content: "secret"}); err != nil {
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

	posts, err := s.GetPosts(protocol.GetPosts{CreatorName: "alice", Since: 1000, All: true, CommunityNames: []string{"Board", "Anon"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(posts) != 1 || posts[0].Name != "p1" {
		t.Fatalf("GetPosts by creator = %+v", posts)
	}

	comments, commented, err := s.GetComments(protocol.GetComments{CreatorName: "alice", Since: 1000, All: true, CommunityNames: []string{"Board", "Anon"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 || comments[0].Content != "c1" || len(commented) != 1 || commented[0].Name != "p1" || commented[0].ID != comments[0].PostID() {
		t.Fatalf("GetComments by creator = %+v", comments)
	}

	posted, commentedOn, err := s.GetPersonCounts("alice", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if posted != 3 || commentedOn != 2 {
		t.Fatalf("GetPersonCounts = %d, %d, want 3, 2", posted, commentedOn)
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
	resp, err := s.GetPosts(protocol.GetPosts{Sort: "New", All: true, CommunityNames: []string{"Board"}, NewIDOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp) != 1 || resp[0].Name != "new-user" {
		t.Fatalf("GetPosts NewIDOnly = %+v, want [new-user]", resp)
	}
}

type fakeResolver map[string]struct {
	id         uint32
	firstlogin uint32
}

func (f fakeResolver) LookupUserid(userid string) (uint32, uint32, bool) {
	u, ok := f[userid]
	return u.id, u.firstlogin, ok
}

func (f fakeResolver) LookupPersonName(id uint32) (string, bool) {
	for name, u := range f {
		if u.id == id {
			return name, true
		}
	}
	return "", false
}

type panicPersonIDs struct{}

func (panicPersonIDs) Account(model.PersonID, string) (int64, error) { return 200, nil }
func (panicPersonIDs) Anonymous(string) (int64, error)               { panic("unexpected Anonymous call") }
func (panicPersonIDs) Legacy(string) (int64, error)                  { panic("unexpected Legacy call for person ID 0") }

func TestCreatorZeroAndReusedName(t *testing.T) {
	e, s := openTest(t)
	if err := e.Communities().SetPersonIDs(panicPersonIDs{}); err != nil {
		t.Fatal(err)
	}
	rebornID := model.PersonOf(200)
	s.Users = fakeResolver{"reborn": {id: 200, firstlogin: 2000}}

	now := time.Now().Unix()
	pOld, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.1000.A.001", Title: "old-reborn", CreatorName: "reborn", CreatorID: 0, CreatedAt: now - 100, Content: "old"})
	if err != nil {
		t.Fatal(err)
	}
	pNew, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.2000.A.002", Title: "new-reborn", CreatorName: "reborn", CreatorID: rebornID, CreatedAt: now - 10, Content: "new"})
	if err != nil {
		t.Fatal(err)
	}
	pGone, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.1500.A.003", Title: "gone-post", CreatorName: "gone", CreatorID: 0, CreatedAt: now - 50, Content: "gone"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddComment(&model.Comment{PostID: pNew.ID, CreatorName: "reborn", CreatorID: 0, CreatedAt: 1500, Content: "old-c", LegacyType: model.LegacyTypePush}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddComment(&model.Comment{PostID: pNew.ID, CreatorName: "reborn", CreatorID: rebornID, CreatedAt: now - 5, Content: "new-c", LegacyType: model.LegacyTypePush}); err != nil {
		t.Fatal(err)
	}

	// ID 0 returns CreatorID 0, Deleted true, without calling Legacy() or inserting into person table.
	pv, err := s.GetPost(protocol.GetPost{ID: int64(pGone.ID), All: true})
	if err != nil {
		t.Fatal(err)
	}
	if pv.CreatorID != 0 || pv.Creator.Creator != "gone" || !pv.Creator.Deleted || pv.Creator.Anonymous {
		t.Fatalf("ID 0 creator = %+v, want id=0 name=gone deleted=true", pv.Creator)
	}

	// Active user "reborn": GetPosts/GetComments/GetPersonCounts return ONLY rebornID (not old ID 0).
	posts, err := s.GetPosts(protocol.GetPosts{CreatorName: "reborn", All: true, CommunityNames: []string{"Board"}})
	if err != nil || len(posts) != 1 || posts[0].ID != int64(pNew.ID) {
		t.Fatalf("GetPosts(reborn) = %+v, %v; want only new-reborn", posts, err)
	}
	comments, _, err := s.GetComments(protocol.GetComments{CreatorName: "reborn", All: true, CommunityNames: []string{"Board"}})
	if err != nil || len(comments) != 1 || comments[0].Content != "new-c" {
		t.Fatalf("GetComments(reborn) = %+v, %v; want only new-c", comments, err)
	}
	pc, cc, err := s.GetPersonCounts("reborn", 0)
	if err != nil || pc != 1 || cc != 1 {
		t.Fatalf("GetPersonCounts(reborn) = %d, %d, %v; want 1, 1", pc, cc, err)
	}

	// Inactive name "gone": lists all by name.
	gonePosts, err := s.GetPosts(protocol.GetPosts{CreatorName: "gone", All: true, CommunityNames: []string{"Board"}})
	if err != nil || len(gonePosts) != 1 || gonePosts[0].ID != int64(pGone.ID) || !gonePosts[0].Creator.Deleted {
		t.Fatalf("GetPosts(gone) = %+v, %v", gonePosts, err)
	}

	// RemoveUserPosts / RemoveUserComments with rebornID must not touch old ID 0 records.
	if n, err := e.RemoveUserPosts("reborn", rebornID, time.Hour); err != nil || n != 1 {
		t.Fatalf("RemoveUserPosts(rebornID) = %d, %v; want 1", n, err)
	}
	if got, _ := e.GetPostMeta(pOld.ID); got.Removed {
		t.Fatal("RemoveUserPosts removed old ID 0 post of reused name")
	}
	if got, _ := e.GetPostMeta(pNew.ID); !got.Removed {
		t.Fatal("RemoveUserPosts did not remove new rebornID post")
	}
	if n, err := e.RemoveUserComments("reborn", rebornID, 24*time.Hour*365*60); err != nil || n != 1 {
		t.Fatalf("RemoveUserComments(rebornID) = %d, %v; want 1", n, err)
	}
	cs, _ := e.GetComments(pNew.ID, 1, 10)
	if len(cs) != 2 || cs[0].Removed || !cs[1].Removed {
		t.Fatalf("comments after RemoveUserComments = %+v; want old kept, new removed", cs)
	}
}
