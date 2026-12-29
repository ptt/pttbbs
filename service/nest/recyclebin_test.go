// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"testing"

	"bof-site/fhdr"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

// The recycle bin of a board as bof's nest backend reads it
// (BBS_GET_DELETED_POSTS), and purging it (BBS_PURGE_DELETED_POSTS, for
// nest.ctl purge-deleted).
func TestServerRecycleBin(t *testing.T) {
	s := start(t, storage.Config{CacheDir: "boards", Codec: fhdr.Codec{}}, daemon.ServerConfig{})
	s.boardDir("Recycle")
	create := func(file, title string, filemode, money int) *model.Post {
		t.Helper()
		p, err := s.st.CreatePost(&model.Post{
			Community: "Recycle", PostFile: file, Title: title,
			CreatorName: "userA", Content: "body\n", CreatedAt: 1728000000,
			Filemode: filemode, Money: money,
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := create("M.1728000001.A.001", "刪掉的\t文", 2, 10)
	b := create("M.1728000002.A.002", "移除的", 0, 0)
	c := create("M.1728000003.A.003", "過期的", 0, 0)
	if _, err := s.st.DeletePost(a.ID, "userA", 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.RemovePost(b.ID, "boss", 0, "spam"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.RemovePost(c.ID, storage.SystemTakedownName, 0, "expire"); err != nil {
		t.Fatal(err)
	}

	const cmd = "BBS_GET_DELETED_POSTS"
	if m := s.call(cmd, "community_name", "Recycle", "limit", 10); m.Int("total") != 2 {
		t.Errorf("total %d", m.Int("total"))
	}
	l := list[protocol.Post](s, "post_id", cmd, "community_name", "Recycle", "limit", 10)
	if len(l) != 2 {
		t.Fatalf("list: %+v", l)
	}
	if p := l[0]; p.File != a.PostFile || p.Creator != "userA" || p.PublishedAt != 1728000000 || p.Modes != 2 || p.Money != 10 ||
		p.DeletedAt == 0 || !p.Deleted || p.Removed || p.DeletedBy != "userA" || p.Name != "刪掉的\t文" {
		t.Errorf("deleted one: %+v", p)
	}
	if p := l[1]; p.File != b.PostFile || !p.Removed || p.DeletedBy != "boss" {
		t.Errorf("removed one: %+v", p)
	}
	s.replies("total=2", cmd, "community_name", "Recycle", "offset", 1, "limit", 0)
	s.fails("invalid_body_field", cmd, "community_name", "Recycle", "offset", -1, "limit", 2)

	s.fails("invalid_body_field", "BBS_ARCHIVE_DELETED_POSTS", "days", 0)
	s.replies("count=0", "BBS_ARCHIVE_DELETED_POSTS", "days", 30)
	s.fails("invalid_body_field", "BBS_PURGE_DELETED_POSTS", "days", 0)
	s.replies("count=0", "BBS_PURGE_DELETED_POSTS", "days", 30)
}
