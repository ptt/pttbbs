// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package policy

import (
	"fmt"
	"slices"
	"testing"

	"bof-site/siteconst"
	"bof/siteapi"
)

const (
	basic     = siteconst.PERM_BASIC
	post      = siteconst.PERM_POST
	accepted  = siteconst.PERM_ACCEPTED
	sysop     = siteconst.PERM_SYSOP
	boards    = siteconst.PERM_BOARDS
	accounts  = siteconst.PERM_ACCOUNTS
	acctreg   = siteconst.PERM_ACCTREG
	bm        = siteconst.PERM_BM
	police    = siteconst.PERM_POLICE
	policeMan = siteconst.PERM_POLICE_MAN
	nocitizen = siteconst.PERM_NOCITIZEN
	unpaid    = siteconst.PERM_VIOLATELAW
	user      = basic | post | accepted

	me, other = 7, 8
	madeAt    = 1500000000
	now       = 1700000000
)

// world is what is found out for a case.
type world struct {
	friend      bool
	roles, here GroupRole // of the groups that the board is in; of itself
	muted       int64
	now         int64
}

func (w world) Fact(which Fact, _ *Person, _ *Board) int64 {
	switch which {
	case FactIsFriend:
		if w.friend {
			return 1
		}
	case FactGroupRoles:
		return int64(w.roles)
	case FactGroupRolesHere:
		return int64(w.here)
	case FactMutedUntil:
		return w.muted
	case FactNow:
		if w.now == 0 {
			return now
		}
		return w.now
	}
	return 0
}

func who(perms uint32) Person {
	return Person{ID: me, Name: "me", Perms: perms, Published: madeAt}
}

func moderatedBy(id uint32, attr uint32) *Board {
	b := &Board{BID: 10, GID: 2, Attr: attr, NModerators: 1}
	b.Moderators[0] = id
	return b
}

// aRule is a line of the tables below: want is "" if allowed.
type aRule struct {
	name    string
	ability siteapi.Ability
	person  Person
	of      Target
	world   world
	want    siteapi.Denial
}

func check(t *testing.T, rules []aRule) {
	t.Helper()
	for _, r := range rules {
		v := Ask(r.world, &r.person, r.ability, r.of)
		if r.want == "" {
			if !v.OK() {
				t.Errorf("%s: %s: denied, %+v", r.ability, r.name, v)
			}
		} else if v.OK() || v.Why != r.want {
			t.Errorf("%s: %s: %+v, want %s", r.ability, r.name, v, r.want)
		}
	}
}

func TestUnmetLimits(t *testing.T) {
	const few, bad = siteapi.DeniedTooFewLogins, siteapi.DeniedTooManyBadposts
	b := moderatedBy(other, 0)
	b.PostLimitLogins, b.PostLimitBadpost = 10, 255
	b.PetitionLimitLogins, b.PetitionLimitBadpost = 5, 255-1
	mine := *b
	mine.Moderators[0] = me
	p := who(user)
	p.NumLoginDays, p.Badpost = 50, 1
	poor, admin := who(user), who(user|sysop)
	poor.Badpost = 2
	for _, c := range []struct {
		p              *Person
		b              *Board
		post, petition []siteapi.Denial
	}{
		{&p, b, []siteapi.Denial{few, bad}, nil},
		{&poor, b, []siteapi.Denial{few, bad}, []siteapi.Denial{few, bad}},
		{&poor, &mine, nil, nil},
		{&admin, b, nil, nil},
	} {
		post, petition := UnmetLimits(world{}, c.p, c.b)
		if !slices.Equal(post, c.post) || !slices.Equal(petition, c.petition) {
			t.Errorf("%+v: %v %v, want %v %v", c.p, post, petition, c.post, c.petition)
		}
	}
}

// Those that differed between mbbsd, bof.svc and the web, as decided.
func TestDecidedRules(t *testing.T) {
	const role, unverified = siteapi.DeniedRole, siteapi.DeniedNotVerified
	mine, theirs := &Post{Creator: "Me", MadeAt: now}, &Post{Creator: "other", MadeAt: now}
	older := &Post{Creator: "me", MadeAt: madeAt - 1}
	board, moderated := moderatedBy(other, 0), moderatedBy(me, 0)
	adults := moderatedBy(other, 0)
	adults.Level, adults.PostLimitLogins = sysop, 200
	limited := moderatedBy(other, 0)
	limited.PetitionLimitLogins, limited.PetitionLimitBadpost = 10, 255-3
	limited.PostLimitLogins = 200
	limitedMine := *limited
	limitedMine.Moderators[0] = me
	seen, bad := who(user), who(user)
	seen.NumLoginDays, seen.Badpost = 100, 3
	bad.NumLoginDays, bad.Badpost = 100, 4

	reports, forms := siteapi.CanListReports, siteapi.CanApproveRegistrationApplication
	petition, remove := siteapi.CanBBSSignPetition, siteapi.CanBBSRemovePetition
	moderate := siteapi.CanModerateCommunity
	edit, del, purge := siteapi.CanEditPost, siteapi.CanDeletePost, siteapi.CanPurgePerson
	check(t, []aRule{
		{"sysop", reports, who(sysop), Target{}, world{}, ""},
		{"police", reports, who(police), Target{}, world{}, ""},
		{"head of the police", reports, who(policeMan), Target{}, world{}, ""},
		{"board admin", reports, who(user | boards), Target{}, world{}, role},

		{"accounts", forms, who(accounts), Target{}, world{}, ""},
		{"reviewer", forms, who(acctreg), Target{}, world{}, ""},
		{"sysop alone", forms, who(user | sysop), Target{}, world{}, role},

		{"board admin", remove, who(boards), Target{Board: board}, world{}, ""},
		{"sysop", remove, who(sysop), Target{Board: board}, world{}, ""},
		{"moderator", remove, who(user | bm), Target{Board: moderated}, world{}, role},

		{"author", edit, who(user), Target{Board: board, Post: mine}, world{}, ""},
		{"moderator", edit, who(user), Target{Board: moderated, Post: theirs}, world{}, role},
		{"sysop", edit, who(user | sysop), Target{Board: board, Post: theirs}, world{}, role},
		{"another of that name", edit, who(user), Target{Board: board, Post: older}, world{}, role},

		{"author", del, who(user), Target{Board: board, Post: mine}, world{}, ""},
		{"who may not post", del, who(basic), Target{Board: adults, Post: mine}, world{muted: now + 1}, ""},
		{"without PERM_BASIC", del, who(post | accepted), Target{Board: board, Post: mine}, world{}, unverified},
		{"unpaid ticket", del, who(user | unpaid), Target{Board: board, Post: mine}, world{}, siteapi.DeniedUnpaidTicket},
		{"moderator", del, who(user), Target{Board: moderated, Post: theirs}, world{}, role},

		{"within its limits", petition, seen, Target{Board: limited}, world{}, ""},
		{"few logins", petition, who(user), Target{Board: limited}, world{}, siteapi.DeniedTooFewLogins},
		{"moderator", petition, who(user), Target{Board: &limitedMine}, world{}, ""},
		{"sysop", petition, who(user | sysop), Target{Board: limited}, world{}, ""},
		{"PERM_NOCITIZEN", petition, who(user | nocitizen), Target{Board: board}, world{}, role},
		{"who may not post", petition, who(basic), Target{Board: board}, world{}, unverified},
		{"muted", petition, seen, Target{Board: limited}, world{muted: now + 1}, siteapi.DeniedMuted},

		{"unreadable", siteapi.CanCreatePost, who(user), Target{Board: board}, world{muted: -1}, siteapi.DeniedMuted},
		{"unreadable", siteapi.CanCreateComment, who(user), Target{Board: board, Post: theirs}, world{muted: -1}, siteapi.DeniedMuted},
		{"unreadable", siteapi.CanBBSVotePoll, who(user), Target{Board: board}, world{muted: -1}, siteapi.DeniedMuted},
		{"unreadable", petition, seen, Target{Board: limited}, world{muted: -1}, siteapi.DeniedMuted},

		{"without PERM_BM", moderate, who(user), Target{Board: moderated}, world{}, ""},
		{"PERM_BM alone", moderate, who(user | bm), Target{Board: board}, world{}, role},
		{"not verified", moderate, who(basic | bm), Target{Board: moderated}, world{}, role},
		{"PERM_NOCITIZEN", moderate, who(user | nocitizen), Target{Board: moderated}, world{}, role},

		{"accounts", purge, who(accounts), Target{}, world{}, ""},
		{"sysop", purge, who(sysop), Target{}, world{}, ""},
		{"board admin", purge, who(boards), Target{}, world{}, role},
		{"accounts", siteapi.CanAdministerPerson, who(accounts), Target{}, world{}, ""},
		{"board admin", siteapi.CanAdministerPerson, who(boards), Target{}, world{}, role},
	})
	if siteconst.CONFIG_ASSESS {
		check(t, []aRule{{"many bad posts", petition, bad, Target{Board: limited}, world{}, siteapi.DeniedTooManyBadposts}})
	}
}

func TestReading(t *testing.T) {
	see := siteapi.CanSeeCommunity
	board := func(attr, level uint32) Target { return Target{Board: &Board{BID: 10, Attr: attr, Level: level}} }
	const hide, mask, adults = siteconst.BRD_HIDE, siteconst.BRD_POSTMASK, siteconst.BRD_OVER18
	grown := who(user)
	grown.ShowNSFW = true
	check(t, []aRule{
		{"guest", see, Person{}, board(0, 0), world{}, ""},
		{"no board", see, who(sysop), Target{}, world{}, siteapi.DeniedNoCommunity},
		{"level", see, who(user), board(0, bm), world{}, siteapi.DeniedLevel},
		{"level", see, who(user | bm), board(0, bm), world{}, ""},
		{"level of posting only", see, who(user), board(mask, bm), world{}, ""},
		{"police", see, who(police), board(0, bm), world{}, ""},
		{"hidden", see, who(user), board(hide|mask, 0), world{}, siteapi.DeniedHidden},
		{"hidden, a friend", see, who(user), board(hide|mask, 0), world{friend: true}, ""},
		{"hidden, sysop", see, who(sysop), board(hide|mask, 0), world{}, ""},
		{"hidden, moderator", see, who(user), Target{Board: moderatedBy(me, hide|mask)}, world{}, ""},
		{"adults", see, who(user), board(adults, 0), world{}, siteapi.DeniedAdultsOnly},
		{"adults", see, grown, board(adults, 0), world{}, ""},
	})
	p := who(user)
	if v := Ask(world{}, &p, see, board(hide, 0)); !v.OK() || v.Why != siteapi.DeniedHidden {
		t.Errorf("a hidden board that shows its posts: %+v", v)
	}
}

func TestPosting(t *testing.T) {
	create, comment := siteapi.CanCreatePost, siteapi.CanCreateComment
	open := &Post{Creator: "other", MadeAt: now}
	board := func(attr, level uint32) Target { return Target{Board: moderatedBy(other, attr), Post: open} }
	level := board(0, 0)
	level.Board.Level = post | bm
	tickets := board(0, 0)
	tickets.Board.Level = unpaid
	readOnly := board(0, 0)
	readOnly.Board.ReadOnly = true
	forSysops := board(0, 0)
	forSysops.Board.ForSysops = true
	limited := board(0, 0)
	limited.Board.PostLimitLogins = 10
	noComments := func(id uint32) Target {
		return Target{Board: moderatedBy(id, siteconst.BRD_NO_COMMENTS), Post: open}
	}
	of := func(p Post) Target { return Target{Board: moderatedBy(me, 0), Post: &p} }
	check(t, []aRule{
		{"user", create, who(user), board(0, 0), world{}, ""},
		{"not verified", create, who(basic), board(0, 0), world{}, siteapi.DeniedNotVerified},
		{"not verified", create, who(basic), board(siteconst.BRD_NOREG_CAN_POST, 0), world{}, ""},
		{"not verified, to the sysops", create, who(basic), forSysops, world{}, ""},
		{"muted", create, who(user), board(0, 0), world{muted: now + 1}, siteapi.DeniedMuted},
		{"muted sysop", create, who(sysop), board(0, 0), world{muted: now + 1}, ""},
		{"read only, a sysop", create, who(sysop), readOnly, world{}, siteapi.DeniedReadOnly},
		{"restricted", create, who(user), board(siteconst.BRD_RESTRICTEDPOST, 0), world{}, siteapi.DeniedRestricted},
		{"restricted, a friend", create, who(user), board(siteconst.BRD_RESTRICTEDPOST, 0), world{friend: true}, ""},
		{"level", create, who(user), level, world{}, siteapi.DeniedLevel},
		{"level", create, who(user | bm), level, world{}, ""},
		{"unpaid ticket", create, who(user | unpaid), board(0, 0), world{}, siteapi.DeniedUnpaidTicket},
		{"unpaid ticket, about tickets", create, who(user | unpaid), tickets, world{}, ""},
		{"few logins", create, who(user), limited, world{}, siteapi.DeniedTooFewLogins},
		{"few logins", comment, who(user), limited, world{}, siteapi.DeniedTooFewLogins},

		{"user", comment, who(user), board(0, 0), world{}, ""},
		{"no comments", comment, who(user), noComments(other), world{}, siteapi.DeniedNoComments},
		{"no comments, like", siteapi.CanCreatePostLike, who(user), noComments(other), world{}, ""},
		{"no comments, moderator", comment, who(user), noComments(me), world{}, ""},
		{"no comments, group", comment, who(user), noComments(other), world{roles: GroupOp}, ""},
		{"hidden post", comment, who(sysop), of(Post{Hidden: true}), world{}, siteapi.DeniedNoComments},
		{"locked post", comment, who(user), of(Post{Locked: true}), world{}, siteapi.DeniedNoComments},
		{"deleted post", comment, who(user), of(Post{Deleted: true}), world{}, siteapi.DeniedDeleted},
	})
}

func TestStaff(t *testing.T) {
	const role = siteapi.DeniedRole
	none := &Board{BID: 10, GID: 3}
	board := moderatedBy(other, 0)
	op, lead := world{roles: GroupOp}, world{roles: GroupOp | GroupLead}
	to, self := &Person{ID: other, Perms: user}, &Person{ID: me, Perms: user}
	check(t, []aRule{
		{"group op, no moderators", siteapi.CanModerateCommunity, who(user), Target{Board: none}, op, ""},
		{"group op, moderators", siteapi.CanModerateCommunity, who(user), Target{Board: board}, op, role},
		{"board admin", siteapi.CanModerateCommunity, who(boards), Target{Board: board}, world{}, ""},
		{"group op", siteapi.CanEditCommunity, who(user), Target{Board: board}, op, ""},
		{"group op", siteapi.CanAddModToCommunity, who(user), Target{Board: board}, op, ""},
		{"moderator", siteapi.CanAddModToCommunity, who(user), Target{Board: moderatedBy(me, 0)}, world{}, role},
		{"group op", siteapi.CanRemoveCommunity, who(user), Target{Board: board}, op, role},
		{"group lead", siteapi.CanRemoveCommunity, who(user), Target{Board: board}, lead, ""},
		{"lead of it", siteapi.CanBBSLinkCommunity, who(user), Target{Board: board}, world{here: GroupLead}, ""},
		{"lead above", siteapi.CanBBSLinkCommunity, who(user), Target{Board: board}, lead, role},
		{"group lead", siteapi.CanCreateCommunity, who(user), Target{}, lead, role},
		{"group op here", siteapi.CanCreateCommunity, who(user), Target{Board: board}, world{here: GroupOp}, ""},
		{"group op other", siteapi.CanCreateCommunity, who(user), Target{Board: board}, world{}, role},
		{"nocitizen op", siteapi.CanCreateCommunity, who(user | nocitizen), Target{Board: board}, world{here: GroupOp}, role},
		{"head of the police", siteapi.CanGetModlog, who(policeMan), Target{}, world{}, role},
		{"head of the police", siteapi.CanBBSHidePost, who(policeMan), Target{}, world{}, role},
		{"accounts", siteapi.CanAddAdmin, who(accounts), Target{}, world{}, role},
		{"accounts", siteapi.CanSeeIP, who(accounts), Target{}, world{}, role},
		{"oneself", siteapi.CanEditPerson, who(basic), Target{Person: self}, world{}, ""},
		{"another", siteapi.CanEditPerson, who(user), Target{Person: to}, world{}, role},
		{"announcement", siteapi.CanBBSAnnounce, who(user), Target{Board: board}, world{}, role},
		{"announcement", siteapi.CanBBSAnnounce, who(policeMan), Target{Board: board}, world{}, ""},
		{"announcement", siteapi.CanBBSAnnounce, who(user), Target{Board: board}, op, ""},
	})
}

func TestVerified(t *testing.T) {
	mail, gmail, vote := siteapi.CanCreatePrivateMessage, siteapi.CanCreateGroupPrivateMessage, siteapi.CanBBSVotePoll
	board := Target{Board: moderatedBy(other, 0)}
	rules := []aRule{
		{"user", mail, who(user), Target{Person: &Person{Perms: basic}}, world{}, ""},
		{"not verified", mail, who(basic), Target{}, world{}, siteapi.DeniedNotVerified},
		{"who reads none", mail, who(user), Target{Person: &Person{Perms: post}}, world{}, siteapi.DeniedRecipient},
		{"group mail user", gmail, who(user), Target{Person: &Person{Perms: basic}}, world{}, ""},
		{"group mail not verified", gmail, who(basic), Target{}, world{}, siteapi.DeniedNotVerified},
		{"group mail unpaid ticket", gmail, who(user | unpaid), Target{}, world{}, siteapi.DeniedUnpaidTicket},
		{"group mail who reads none", gmail, who(user), Target{Person: &Person{Perms: post}}, world{}, siteapi.DeniedRecipient},
		{"user", vote, who(user), board, world{}, ""},
		{"not verified", vote, who(basic), board, world{}, siteapi.DeniedNotVerified},
		{"unpaid ticket", vote, who(user | unpaid), board, world{}, siteapi.DeniedUnpaidTicket},
		{"accepted already", siteapi.CanBBSRegisterByEmail, who(user), Target{}, world{}, siteapi.DeniedRole},
		{"new", siteapi.CanBBSRegisterByEmail, who(basic), Target{}, world{}, ""},
	}
	if siteconst.MAIL_MIN_ACCOUNT_DAYS > 0 {
		rules = append(rules, aRule{"new", mail, who(user), Target{}, world{now: madeAt}, siteapi.DeniedTooNew})
	}
	check(t, rules)
}

func TestGroupRoles(t *testing.T) {
	const group = siteconst.BRD_GROUPBOARD
	of := func(gid int, attr, moderator uint32) Board {
		b := *moderatedBy(moderator, attr)
		b.GID = gid
		return b
	}
	all := map[int]Board{
		1: of(1, group, 0), 2: of(1, group, other),
		3: of(1, group, me), 4: of(2, group, me), 5: of(4, group, other),
		6: of(1, group|siteconst.BRD_TOP, me), 7: of(7, group, me), 8: of(3, 0, me),
	}
	at := func(bid int) (Board, bool) { b, ok := all[bid]; return b, ok }
	p := who(user)
	for gid, want := range map[int]GroupRole{
		0: 0, 1: 0, 2: 0, 3: GroupOp | GroupLead, 4: GroupOp, 5: GroupOp, 6: 0, 7: GroupOp, 8: 0, 99: 0,
	} {
		if got := GroupRoles(&p, gid, at); got != want {
			t.Errorf("group %d: %d, want %d", gid, got, want)
		}
	}
	for _, perms := range []uint32{basic, user | nocitizen} {
		if p := who(perms); GroupRoles(&p, 3, at) != 0 {
			t.Errorf("%x runs a group", perms)
		}
	}
}

func TestUnknownAbility(t *testing.T) {
	sysop := Person{ID: 1, Perms: ^uint32(0)}
	for _, a := range []siteapi.Ability{"", "nothing", "SEE_COMMUNITY"} {
		if v := Can(&sysop, a, Target{Board: &Board{}}, &Facts{}); v.OK() {
			t.Errorf("%q is allowed", a)
		}
	}
	for _, a := range siteapi.Abilities {
		if v := Can(&Person{}, a, Target{}, &Facts{}); v.OK() {
			t.Errorf("a guest may %s without a target", a)
		}
	}
}

// friends is a source that counts.
type friends struct{ asked int }

func (s *friends) Fact(which Fact, _ *Person, _ *Board) int64 {
	if s.asked++; which != FactIsFriend {
		panic(fmt.Sprint("asked for ", which))
	}
	return 1
}

// All boards of a site are asked for at once.
// CreatePostLike matches CreateComment everywhere except BRD_NO_COMMENTS.
func TestCreatePostLikeMatchesComment(t *testing.T) {
	perms, targets, worlds := everyPerms(), everyTarget(), everyWorld()
	var sawDiff bool
	for i, ps := range perms {
		p := who(ps)
		p.ShowNSFW, p.NumLoginDays, p.Badpost = i%2 != 0, i%3*50, i%4*2
		if i%13 == 12 {
			p.ID, p.Name = 0, ""
		}
		for _, target := range targets {
			noCmt := target.Board != nil && target.Board.Attr&siteconst.BRD_NO_COMMENTS != 0
			for _, w := range worlds {
				like := Ask(w, &p, siteapi.CanCreatePostLike, target)
				cmt := Ask(w, &p, siteapi.CanCreateComment, target)
				if !noCmt && like != cmt {
					t.Fatalf("diff without BRD_NO_COMMENTS: p=%+v t=%+v w=%+v like=%+v cmt=%+v", p, target, w, like, cmt)
				}
				if noCmt && like != cmt {
					sawDiff = true
				}
			}
		}
	}
	if !sawDiff {
		t.Fatal("expected at least one case where BRD_NO_COMMENTS differs")
	}
}

func TestListsAreCheap(t *testing.T) {
	src, p, b := &friends{}, &Person{ID: 7}, &Board{}
	hidden := &Board{Attr: siteconst.BRD_HIDE}
	if n := testing.AllocsPerRun(100, func() {
		Ask(src, p, siteapi.CanSeeCommunity, Target{Board: b})
	}); n != 0 || src.asked != 0 {
		t.Errorf("%v allocations, %d facts for a board", n, src.asked)
	}
	if n := testing.AllocsPerRun(100, func() {
		Ask(src, p, siteapi.CanSeeCommunity, Target{Board: hidden})
	}); n != 0 || src.asked != 101 {
		t.Errorf("%v allocations, %d facts for a hidden board", n, src.asked)
	}
}
