// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"fmt"
	"strings"
	"testing"
)

func (b *bbs) note(format string, v ...any) error {
	b.log = append(b.log, fmt.Sprintf(format, v...))
	return nil
}

func (b *bbs) EditCommunity(_ Actor, board string, e CommunityEdit) error {
	s := "edit " + board
	if e.Title != nil {
		s += " title=" + *e.Title
	}
	if e.PetitionLimitBadpost != nil {
		s += fmt.Sprint(" badpost=", *e.PetitionLimitBadpost)
	}
	return b.note("%s", s)
}
func (b *bbs) CreateCommunity(_ Actor, n NewCommunity) error      { return b.note("create %+v", n) }
func (b *bbs) SetCommunityFile(_ Actor, _, field, _ string) error { return b.note("file %s", field) }
func (b *bbs) SetPostTypes(_ Actor, _ string, t []PostType) error { return b.note("types %v", t) }
func (b *bbs) SetCommunityUsers(_ Actor, _, _ string, u []CommunityUser) error {
	return b.note("users %v", u)
}
func (b *bbs) RenameCommunity(_ Actor, board, newName string) error {
	return b.note("rename %s %s", board, newName)
}
func (b *bbs) MoveCommunity(_ Actor, board string, groupID int, _, _ *string) error {
	return b.note("move %s %d", board, groupID)
}
func (b *bbs) CreateCommunityLink(_ Actor, board string, groupID int) error {
	return b.note("link %s %d", board, groupID)
}
func (b *bbs) RemoveCommunityLinks(_ Actor, board string) (int, error) {
	return 0, b.note("unlink %s", board)
}
func (b *bbs) RebuildCommunity(_ Actor, board string) (bool, error) {
	return false, b.note("rebuild %s", board)
}
func (b *bbs) MergeCommunities(_ Actor, from, to string) (int, int, error) {
	return 0, 0, b.note("merge %s %s", from, to)
}

func TestCommunities(t *testing.T) {
	f, b, _ := setup()
	mod := Actor{Name: "mod"}
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	for _, c := range []struct {
		err       error
		want, why string
	}{
		{f.EditCommunity(mod, "Test", CommunityEdit{Title: str(" a　 b\n\x1b[31mc "), PetitionLimitBadpost: num(-1)}),
			"edit Test title=a　 b  [31mc badpost=255", ""},
		{f.EditCommunity(mod, "Test", CommunityEdit{Title: str(" ")}), "", "title is required"},
		{f.EditCommunity(mod, "Test", CommunityEdit{Title: str(strings.Repeat("字", 21))}), "", "title: 42 columns, at most 41"},
		{f.EditCommunity(mod, "Test", CommunityEdit{PetitionLimitLogins: num(2560)}), "", "bbs_petition_limit_logins"},
		{f.EditCommunity(mod, "Test", CommunityEdit{PetitionLimitBadpost: num(256)}), "", "bbs_petition_limit_badpost"},
		{f.CreateCommunity(mod, NewCommunity{Name: "New-B.oard_1", Title: "t", Class: "測試", GroupID: 2}), "create {Name:New-B.oard_1 Title:t Class:測試 GroupID:2 NSFW:false Hidden:false IsGroup:false}", ""},
		{f.CreateCommunity(mod, NewCommunity{Name: "Board"}), "", "bbs_group_id is required"},
		{f.CreateCommunity(mod, NewCommunity{Name: "a"}), "", "name"},
		{f.CreateCommunity(mod, NewCommunity{Name: "thirteen-char"}), "", "name"},
		{f.CreateCommunity(mod, NewCommunity{Name: "../x"}), "", "name"},
		{f.CreateCommunity(mod, NewCommunity{Name: "Board", GroupID: 2, Class: "三個字"}), "", "bbs_class: 4 columns"},
		{f.RenameCommunity(mod, "Test", "../x"), "", "new_name"},
		{f.MoveCommunity(mod, "Test", 0, nil, nil), "", "bbs_group_id"},
		{f.MoveCommunity(mod, "Test", 0, str("abc"), nil), "", "bbs_class: 4 columns"},
		{f.MoveCommunity(mod, "Test", 0, nil, str(" ")), "", "title is required"},
		{f.MoveCommunity(mod, "Test", 0, str("測試"), nil), "move Test 0", ""},
		{f.SetPostTypes(mod, "Test", make([]PostType, 9)), "", "bbs_post_type"},
	} {
		if c.why != "" {
			if e := AsError(c.err); c.err == nil || e.Name != "invalid_body_field" || e.Message != c.why {
				t.Errorf("%v, want %s", c.err, c.why)
			}
			continue
		}
		if c.err != nil || len(b.log) == 0 || b.log[0] != c.want {
			t.Errorf("%v %q, want %q", c.err, b.log, c.want)
		} else {
			b.log = b.log[1:]
		}
	}
	if len(b.log) != 0 {
		t.Errorf("also did %q", b.log)
	}
}
