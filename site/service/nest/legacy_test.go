// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bof-site/big5uao"
	"bof-site/fhdr"
	"bof-site/service/nest/importer"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

// testUsers is an importer.UserResolver of a fixed set of accounts.
type testUsers map[string]struct {
	usernum    int
	firstlogin uint32
}

func (f testUsers) LookupUserid(userid string) (uint32, uint32, bool) {
	u, ok := f[userid]
	return uint32(u.usernum), u.firstlogin, ok
}

// The fake's person IDs are its old slots.
func (f testUsers) LookupPersonName(id uint32) (string, bool) {
	for name, u := range f {
		if uint32(u.usernum) == id {
			return name, true
		}
	}
	return "", false
}

func (f testUsers) PersonOfAccount(usernum int, firstlogin uint32) (uint32, bool) {
	for _, u := range f {
		if u.usernum == usernum && u.firstlogin == firstlogin {
			return uint32(usernum), true
		}
	}
	return 0, false
}

func (f testUsers) PersonAt(usernum int, t int64) (uint32, bool) {
	for _, u := range f {
		if u.usernum == usernum && int64(u.firstlogin) <= t {
			return uint32(usernum), true
		}
	}
	return 0, false
}

// legacyRecord is a fileheader_t record as mbbsd writes it to .DIR.
func legacyRecord(filename, owner, title string, modified uint32, filemode uint16, multi uint32) []byte {
	rec := make([]byte, importer.FileHeaderSize)
	copy(rec[0:28], filename)
	putU32 := func(off int, v uint32) {
		rec[off], rec[off+1], rec[off+2], rec[off+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
	}
	putU32(28, modified)
	copy(rec[34:48], owner)
	copy(rec[54:119], big5uao.Encode(title))
	putU32(120, multi)
	rec[124], rec[125] = byte(filemode), byte(filemode>>8)
	return rec
}

func legacyArticleText(owner, title string) []byte {
	return big5uao.Encode("\x1b[1;37;44m 作者 \x1b[0;34;47m " + owner + " (暱稱) \x1b[1;37;44m 看板 \x1b[0;34;47m Legacy \x1b[m\n" +
		"\x1b[1;37;44m 標題 \x1b[0;34;47m " + title + " \x1b[m\n" +
		"\n本文\n\n--\n※ 發信站: 批踢踢實業坊(ptt.cc)\n" +
		"\x1b[1;37m推 \x1b[33muserB\x1b[m\x1b[33m:好文                            \x1b[m 10/05 12:34\n")
}

// Commands on legacy posts (never imported) import them first from .DIR,
// and the fixes for the nest backend of mbbsd.
func TestServerLegacyPosts(t *testing.T) {
	s := start(t, storage.Config{CacheDir: "boards", Codec: fhdr.Codec{}},
		daemon.ServerConfig{Users: testUsers{"userA": {1, 1600000000}, "userB": {2, 1600000000}}})
	st, boardDir := s.st, s.boardDir("Legacy")
	mkdir(t, filepath.Join(s.home, "tmp"))
	post := func(n int) string { return fmt.Sprintf("M.17280000%02d.A.%03d", n, n) }
	type legacy struct {
		owner, title string
		filemode     uint16
		multi        uint32
	}
	posts := map[int]legacy{
		1: {"userA", "版本測試", 0, 0},
		2: {"userA", "鎖文測試", 0, 0},
		3: {"oldUser", "大小寫刪文", 0, 0},
		4: {"Anonymous.", "匿名文", 0, 1},
		5: {"userA", "改標題", 0, 0},
		6: {"userA", "設定", 0, 0},
		7: {"userA", "重設分數", 0, 0},
		8: {"userA", "列出推文", 0, 0},
		9: {"userA", "取得文章", 0, 0},
	}
	var dir []byte
	for n := 1; n <= 9; n++ {
		l := posts[n]
		dir = append(dir, legacyRecord(post(n), l.owner, l.title, uint32(1728000500+n), l.filemode, l.multi)...)
		write(t, filepath.Join(boardDir, post(n)), legacyArticleText(l.owner, l.title))
	}
	// Post 10 was deleted before the switch (its record is safe-deleted),
	// and mbbsd has put its article back to restore it.
	dir = append(dir, legacyRecord(".d1728000010.A.010", "-", "(本文已被刪除) [userA]", 1728000600, 0, 0)...)
	write(t, filepath.Join(boardDir, post(10)), legacyArticleText("userA", "舊文還原"))
	write(t, filepath.Join(boardDir, ".DIR"), dir)

	of := func(n int, kv ...any) []any { return of("Legacy", post(n), kv...) }
	get := func(n int) *model.Post {
		t.Helper()
		p, err := st.GetPostByCommunityFile("Legacy", post(n))
		if err != nil {
			t.Fatalf("post %d not in nest.svc: %v", n, err)
		}
		return p
	}

	// BBS_FETCH_POST without a path only tells the version, which (the .DIR
	// modified) is the same each time.
	for range 2 {
		s.replies("updated_at=1728000501 name=版本測試 bbs_body_format=bbs", "BBS_FETCH_POST", of(1)...)
	}
	p1 := get(1)
	if p1.CreatorName != "userA" || p1.CreatorID != model.PersonOf(1) || p1.CreatedAt != 1728000001 {
		t.Errorf("imported post 1: %+v", p1)
	}
	// Targets outside BBSHOME (or not regular files) are refused.
	for _, target := range []string{"/dev/null", filepath.Join(s.dir, "outside.txt"), filepath.Join(s.home, "tmp")} {
		s.fails("", "BBS_FETCH_POST", of(1, "path", target)...)
	}
	if fi, err := os.Stat("/dev/null"); err != nil || fi.Mode().IsRegular() {
		t.Fatalf("/dev/null was replaced")
	}
	if m := s.call("BBS_FETCH_POST", of(1, "path", "tmp/edit.txt")...); m.Int("updated_at") != 1728000501 {
		t.Errorf("BBS_FETCH_POST to tmp/edit.txt: %s", m)
	}
	if body, err := os.ReadFile(filepath.Join(s.home, "tmp", "edit.txt")); err != nil || !strings.Contains(big5uao.Decode(body), "本文") {
		t.Errorf("fetched body: %q, %v", body, err)
	}

	// A moderator may edit someone else's comment (mbbsd's mask); only an
	// edited one has updated_at.
	comments := func() protocol.Comment {
		t.Helper()
		l := list[protocol.Comment](s, "comment_id", "BBS_GET_COMMENT_RECORDS", of(1)...)
		if len(l) != 1 {
			t.Fatalf("comments: %+v", l)
		}
		return l[0]
	}
	if c := comments(); c.IP != "" || c.PublishedAt == 0 || c.UpdatedAt != 0 {
		t.Errorf("comment without an IP: %+v", c)
	}
	s.replies("bbs_revision=1", "EDIT_COMMENT", of(1, "bbs_floor", 1, "person_name", "sysop", "content", "masked")...)
	if c := comments(); c.PublishedAt == 0 || c.UpdatedAt == 0 || c.Content != "masked" {
		t.Errorf("edited comment: %+v", c)
	}

	// Hiding a legacy post imports it, then hides it: M. stays, with the
	// placeholder, and deleting it is refused.
	s.replies("", "BBS_HIDE_POST", of(2, "hidden", true, "person_name", "sysop", "person_id", 1)...)
	if p := get(2); !p.Hidden || !model.IsHiddenPostText(p.Content) {
		t.Errorf("post 2 not locked: %+v", p)
	}
	s.fails("locked", "REMOVE_POST", of(2, "person_name", "sysop", "person_id", 1)...)
	s.fails("locked", "PURGE_POST", of(2)...)
	if b, err := os.ReadFile(filepath.Join(boardDir, post(2))); err != nil || !strings.Contains(big5uao.Decode(b), model.HiddenPostBody) {
		t.Errorf("locked file %s: %q, %v", post(2), b, err)
	}

	// The creator of an imported post whose account cannot be resolved
	// (creator_id 0) is matched by name, ignoring case.
	s.fails("no_post_edit_allowed", "DELETE_POST", of(3, "person_name", "someone")...)
	s.call("DELETE_POST", of(3, "person_name", "OLDUSER")...)
	if p := get(3); !p.Deleted || p.Removed {
		t.Errorf("post 3 deletion = %+v, want deleted by its creator", p.Deletion)
	}
	// Who wrote an old anonymous post is not known anymore: moderators
	// remove it.
	s.fails("no_post_edit_allowed", "DELETE_POST", of(4, "person_name", "userA")...)
	s.call("REMOVE_POST", of(4, "person_name", "sysop", "person_id", 1)...)
	if p := get(4); !p.Removed {
		t.Errorf("post 4 deletion = %+v, want removed", p.Deletion)
	}

	// BBS_RESTORE_POST of a post deleted before the switch imports it from
	// its article (put back by mbbsd).
	if _, err := st.GetPostByCommunityFile("Legacy", post(10)); err == nil {
		t.Fatalf("post 10 imported too early")
	}
	s.replies("", "BBS_RESTORE_POST", of(10)...)
	if p := get(10); p.DeletedOrRemoved() || p.Title != "舊文還原" || p.CreatorName != "userA" {
		t.Errorf("restored post 10: %+v", p)
	}
	s.fails("couldnt_find_post", "BBS_RESTORE_POST", of(99)...)

	// The other commands import legacy posts too.
	s.call("EDIT_POST", of(5, "person_name", "userA", "name", "abc")...)
	if p := get(5); p.Title != "abc" {
		t.Errorf("post 5 title = %q", p.Title)
	}
	s.call("BBS_SET_POST_META", of(6, "bbs_modes", 2, "bbs_money", 10)...)
	if p := get(6); p.Filemode != 2 || p.Money != 10 {
		t.Errorf("post 6 filemode/money = %d/%d", p.Filemode, p.Money)
	}
	s.call("BBS_RESET_POST_SCORE", of(7)...)
	if l := list[protocol.PostLike](s, "person_name", "LIST_POST_LIKES", of(8)...); len(l) != 1 {
		t.Errorf("likes of post 8: %+v", l)
	}
	s.call("BBS_GET_POST_RECORD", of(9)...)
	s.fails("couldnt_find_post", "BBS_GET_POST_RECORD", of(99)...)
}
