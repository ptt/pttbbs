// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package policy

import (
	"bof-site/siteconst"
	"bof/siteapi"
)

// Access is what lists of boards have to know of each, as mbbsd gets it.
type Access uint8

const (
	CanSee     Access = siteconst.ACCESS_SEE
	SeenHidden Access = siteconst.ACCESS_SEE_HIDDEN  // only as a hidden board that shows its posts
	SeenByRole Access = siteconst.ACCESS_SEE_BY_ROLE // not without PERM_SYSOP
	Moderates  Access = siteconst.ACCESS_MODERATOR   // listed as one
	RunsGroup  Access = siteconst.ACCESS_GROUP_OP    // of it, or of one that it is in
	LeadsGroup Access = siteconst.ACCESS_GROUP_LEAD  // the same
)

// AccessTo gives that of p to b.
func AccessTo(src Source, p *Person, b *Board) (a Access) {
	see := func(p *Person) Verdict { return Ask(src, p, siteapi.CanSeeCommunity, Target{Board: b}) }
	v := see(p)
	if v.OK() {
		a |= CanSee
		if v.Why == siteapi.DeniedHidden {
			a |= SeenHidden
		}
	}
	if v.OK() && p.isSysop(0) {
		// PERM_SYSOP still counts where the board asks for it.
		plain := *p
		plain.Perms &^= siteconst.PERM_SYSOP
		if v := see(&plain); !v.OK() && (v.Why != siteapi.DeniedLevel || !p.has(b.Level)) {
			a |= SeenByRole
		}
	}
	if b.IsModerator(p) {
		a |= Moderates
	}
	if p.mayRunGroups() {
		roles := src.Fact(FactGroupRoles, p, b) | src.Fact(FactGroupRolesHere, p, b)
		if GroupRole(roles)&GroupOp != 0 {
			a |= RunsGroup
		}
		if GroupRole(roles)&GroupLead != 0 {
			a |= LeadsGroup
		}
	}
	return a
}

// CanMoveCommunity: who runs groups moves b between those, but not to where
// that would make them more to b than now.
func CanMoveCommunity(src Source, p *Person, b, into *Board) Verdict {
	switch {
	case b.GID == into.BID || p.isSysop(siteconst.PERM_BOARDS):
		return Ask(src, p, siteapi.CanAddModToCommunity, Target{Board: b})
	case !p.mayRunGroups():
		return deny(siteapi.DeniedRole, ErrNotAdmin)
	}
	from, to := GroupRole(src.Fact(FactGroupRoles, p, b)), GroupRole(src.Fact(FactGroupRolesHere, p, into))
	return allowIf(from&to&GroupOp != 0 && to&^from == 0, ErrNotAdmin)
}

// ModRole is what p does as in b, for a modlog that shows no names: what is
// closest to the board.
type ModRole uint8

const (
	RoleStaff ModRole = iota
	RoleModerator
	RoleGroupLead
	RoleGroupOp
	RoleBoardAdmin
	RoleSysop
)

func ModRoleOf(src Source, p *Person, b *Board) ModRole {
	switch {
	case b.IsModerator(p):
		return RoleModerator
	case p.has(siteconst.PERM_BOARDS):
		return RoleBoardAdmin
	case p.has(siteconst.PERM_SYSOP):
		return RoleSysop
	}
	if p.mayRunGroups() {
		roles := GroupRole(src.Fact(FactGroupRoles, p, b))
		if roles&GroupLead != 0 {
			return RoleGroupLead
		} else if roles&GroupOp != 0 {
			return RoleGroupOp
		}
	}
	return RoleStaff
}
