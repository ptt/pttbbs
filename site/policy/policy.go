// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package policy has the rules of who may read and moderate which boards,
// the same as bof/policy.c, which mbbsd uses. Change both: make -C site/read test
// compares them case by case.
package policy

import (
	"strings"

	"bof-site/siteconst"
	"bof-site/shm"
)

// Error is a Lemmy error name.
type Error string

func (e Error) Error() string { return string(e) }

const (
	ErrNoCommunity = Error("couldnt_find_community")
	ErrNotAllowed  = Error("bbs_not_allowed")
)

// Rule is why something is denied, or allowed but told (bof_bbs_rule_t).
type Rule int

const (
	RuleNone Rule = iota
	RuleHidden
	RuleAdultsOnly
	RuleLevel
)

// Person is who asks; the zero one is a guest.
type Person struct {
	ID       uint32 // 0: has no account
	Perms    uint32
	ShowNSFW bool
}

func (p *Person) has(perms uint32) bool { return p.Perms&perms != 0 }

// Moderates tells whether p may be a moderator at all: accounts that have
// not completed registration are not.
func (p *Person) Moderates() bool {
	return p.ID != 0 && p.has(siteconst.PERM_BASIC) && p.has(siteconst.PERM_ACCEPTED)
}

// Board is what the rules look at.
type Board struct {
	Attr, Level uint32
	Moderators  [shm.MaxBMs]uint32 // person IDs, 0 for an unknown one
	NModerators int
}

func BoardOf(b shm.Board) Board {
	ids, n := b.Moderators()
	return Board{b.Attr(), b.Level(), ids, n}
}

func (b *Board) IsModerator(p *Person) bool {
	if !p.Moderates() {
		return false
	}
	for _, id := range b.Moderators[:b.NModerators] {
		if id == p.ID {
			return true
		}
	}
	return false
}

// CanRead tells whether p may read b. friend tells whether p is a friend of
// b, asked only for hidden boards.
func CanRead(p *Person, b *Board, friend func() bool) (Rule, error) {
	if p.has(siteconst.PERM_SYSOP) {
		return RuleNone, nil
	}
	// The police may enter the boards of moderators.
	if b.Level&siteconst.PERM_BM != 0 && p.has(siteconst.PERM_POLICE|siteconst.PERM_POLICE_MAN) {
		return RuleNone, nil
	}
	if b.IsModerator(p) {
		return RuleNone, nil
	}
	if b.Attr&siteconst.BRD_HIDE != 0 {
		if p.ID != 0 && friend() {
			return RuleNone, nil
		}
		if b.Attr&siteconst.BRD_POSTMASK != 0 {
			return RuleHidden, ErrNoCommunity
		}
		return RuleHidden, nil
	}
	if b.Attr&siteconst.BRD_OVER18 != 0 && !p.ShowNSFW {
		return RuleAdultsOnly, ErrNotAllowed
	}
	if b.Level != 0 && b.Attr&siteconst.BRD_POSTMASK == 0 && !p.has(b.Level) {
		return RuleLevel, ErrNotAllowed
	}
	return RuleNone, nil
}

// MayModerate tells whether p may moderate b. groupOp tells whether p runs a
// group b is in, asked only for boards without moderators.
func MayModerate(p *Person, b *Board, groupOp func() bool) bool {
	if p.has(siteconst.PERM_SYSOP) {
		return true
	}
	if p.has(siteconst.PERM_NOCITIZEN) {
		return false
	}
	if p.has(siteconst.PERM_BOARDS) || b.IsModerator(p) {
		return true
	}
	return b.NModerators == 0 && groupOp()
}

// groupDepthMax is BOF_GROUP_DEPTH_MAX, in case of a cycle.
const groupDepthMax = 64

// IsGroupOp tells whether p is a moderator of a group that b is in, however
// deep (bof_bbs_group_roles()).
func IsGroupOp(p *Person, s *shm.SHM, b shm.Board) bool {
	gid := b.GID()
	if gid == b.BID || !p.Moderates() || p.has(siteconst.PERM_NOCITIZEN) {
		return false
	}
	for depth := 0; depth < groupDepthMax && gid > 1 && gid <= shm.MaxBoard; depth++ {
		g, _ := s.Board(gid)
		if g.Attr()&siteconst.BRD_GROUPBOARD == 0 || g.Attr()&siteconst.BRD_TOP != 0 {
			break
		}
		if pb := BoardOf(g); pb.IsModerator(p) {
			return true
		}
		if g.GID() == gid {
			break
		}
		gid = g.GID()
	}
	return false
}

// PasswordAllowed tells whether userid ("": not known yet) may have this
// password, as get_new_passwd() of mbbsd.
func PasswordAllowed(userid, plain string) bool {
	return len(plain) >= siteconst.PW_PLAIN_MIN && len(plain) <= siteconst.PW_PLAIN_LEN &&
		!strings.Contains(plain, "\x00") && plain != userid
}
