// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package policy

import (
	"testing"

	"bof-site/siteconst"
	"bof/siteapi"
)

func TestAccess(t *testing.T) {
	const hide, mask = siteconst.BRD_HIDE, siteconst.BRD_POSTMASK
	board := func(attr, level uint32) *Board { return &Board{BID: 10, Attr: attr, Level: level} }
	for _, c := range []struct {
		name  string
		perms uint32
		b     *Board
		w     world
		want  Access
	}{
		{"user", user, board(0, 0), world{}, CanSee},
		{"level", user, board(0, bm), world{}, 0},
		{"hidden", user, board(hide|mask, 0), world{}, 0},
		{"hidden, shows posts", user, board(hide, 0), world{}, CanSee | SeenHidden},
		{"hidden, a friend", user, board(hide, 0), world{friend: true}, CanSee},
		{"hidden, sysop", user | sysop, board(hide|mask, 0), world{}, CanSee | SeenByRole},
		{"level, sysop", user | sysop, board(0, bm), world{}, CanSee | SeenByRole},
		{"level of sysops", user | sysop, board(0, sysop), world{}, CanSee},
		{"any, sysop", user | sysop, board(0, 0), world{}, CanSee},
		{"moderator", user, moderatedBy(me, hide|mask), world{}, CanSee | Moderates},
		{"group op", user, board(0, bm), world{roles: GroupOp}, RunsGroup},
		{"group lead", user, board(0, 0), world{here: GroupOp | GroupLead}, CanSee | RunsGroup | LeadsGroup},
		{"PERM_NOCITIZEN", user | nocitizen, board(0, 0), world{roles: GroupOp}, CanSee},
	} {
		if p := who(c.perms); AccessTo(c.w, &p, c.b) != c.want {
			t.Errorf("%s: %#x, want %#x", c.name, AccessTo(c.w, &p, c.b), c.want)
		}
	}
}

func TestModRole(t *testing.T) {
	op, lead := world{roles: GroupOp}, world{roles: GroupOp | GroupLead}
	for _, c := range []struct {
		perms uint32
		b     *Board
		w     world
		want  ModRole
	}{
		{user | boards | sysop, moderatedBy(me, 0), lead, RoleModerator},
		{user | boards | sysop, moderatedBy(other, 0), lead, RoleBoardAdmin},
		{user | sysop, moderatedBy(other, 0), lead, RoleSysop},
		{user, moderatedBy(other, 0), lead, RoleGroupLead},
		{user, moderatedBy(other, 0), op, RoleGroupOp},
		{user | police, moderatedBy(other, 0), world{}, RoleStaff},
	} {
		if p := who(c.perms); ModRoleOf(c.w, &p, c.b) != c.want {
			t.Errorf("%x: %d, want %d", c.perms, ModRoleOf(c.w, &p, c.b), c.want)
		}
	}
}

func TestAskAll(t *testing.T) {
	p := who(user)
	of := Target{Board: moderatedBy(me, siteconst.BRD_RESTRICTEDPOST), Post: &Post{Creator: "me", MadeAt: now}}
	w := world{friend: true, roles: GroupOp}
	for i, v := range AskAll(w, &p, of) {
		if a := siteapi.Abilities[i]; v != Ask(w, &p, a, of) {
			t.Errorf("%s: %+v, alone %+v", a, v, Ask(w, &p, a, of))
		}
	}
}
