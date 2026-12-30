// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package policy has the rules of the BBS: who may do what. There is no
// other copy: bof.svc and the gateways link it, and programs in C ask bof.svc.
//
// Can is a function of what it is given alone, and reads nothing. What a rule
// has to know beyond the person and the board costs something to find out, so
// it says what it lacks (Facts), and only then the caller finds that out. Ask
// does so with a Source. Neither allocates memory, so that they can go through
// all boards for one person.
package policy

import (
	"strings"

	"bof-site/siteconst"
	"bof-site/shm"
	"bof/siteapi"
)

// Error is a Lemmy error name.
type Error string

func (e Error) Error() string { return string(e) }

const (
	ErrNoCommunity  = Error("couldnt_find_community")
	ErrNotAllowed   = Error("bbs_not_allowed")
	ErrNotModerator = Error("not_a_moderator")
	ErrNotAdmin     = Error("not_an_admin")
	ErrNoPost       = Error("couldnt_find_post")
	ErrLocked       = Error("locked")
	ErrNoPostEdit   = Error("no_post_edit_allowed")
	ErrBanned       = Error("banned_from_community")
	ErrUnknown      = Error("unknown")
)

// Verdict is what a rule says: allowed if Err is "". Why may be DeniedHidden
// even then, for a hidden board that does not hide its posts.
type Verdict struct {
	Err Error
	Why siteapi.Denial
}

func (v Verdict) OK() bool { return v.Err == "" }

// Error gives nil if it is allowed.
func (v Verdict) Error() error {
	if v.Err == "" {
		return nil
	}
	return v.Err
}

var allowed = Verdict{"", siteapi.DeniedNone}

func deny(why siteapi.Denial, err Error) Verdict { return Verdict{err, why} }

func allowIf(ok bool, err Error) Verdict {
	if ok {
		return allowed
	}
	return deny(siteapi.DeniedRole, err)
}

// Person is who asks, or whom it is about; the zero one is a guest.
type Person struct {
	ID           uint32 // 0: has no account
	Name         string
	Perms        uint32
	ShowNSFW     bool
	Published    int64 // when the account was made; 0: not known
	NumLoginDays int
	Badpost      int
}

func (p *Person) has(perms uint32) bool { return p.Perms&perms != 0 }

func (p *Person) isSysop(orPerms uint32) bool { return p.has(siteconst.PERM_SYSOP | orPerms) }

func (p *Person) verified() bool {
	return p.has(siteconst.PERM_BASIC) && p.has(siteconst.PERM_ACCEPTED)
}

// mayRunGroups: accounts that have not completed registration moderate
// nothing, and some may not run groups.
func (p *Person) mayRunGroups() bool {
	return p.ID != 0 && p.verified() && !p.has(siteconst.PERM_NOCITIZEN)
}

// Board is what the rules look at. BoardOf sets the first part, which is
// enough for CanSeeCommunity and CanModerateCommunity.
type Board struct {
	BID, GID    int
	Attr, Level uint32
	Moderators  [shm.MaxBMs]uint32 // person IDs, 0 for an unknown one
	NModerators int

	ReadOnly         bool // by the system
	ForSysops        bool // anyone may write to them there
	PostLimitLogins  int  // as the header keeps them
	PostLimitBadpost int
	// Of those who open and sign its petitions.
	PetitionLimitLogins, PetitionLimitBadpost int
}

// BoardOf is for lists of boards.
func BoardOf(b shm.Board) Board {
	ids, n := b.Moderators()
	return Board{BID: b.BID, GID: b.GID(), Attr: b.Attr(), Level: b.Level(), Moderators: ids, NModerators: n}
}

func FullBoardOf(b shm.Board) Board {
	pb, name := BoardOf(b), b.Name()
	pb.ReadOnly = strings.EqualFold(name, siteconst.BN_SECURITY) || strings.EqualFold(name, siteconst.BN_ALLPOST)
	pb.ForSysops = strings.EqualFold(name, siteconst.BN_SYSOP)
	pb.PostLimitLogins, pb.PostLimitBadpost = int(b.PostLimitLogins()), int(b.PostLimitBadpost())
	pb.PetitionLimitLogins, pb.PetitionLimitBadpost = int(b.PetitionLimitLogins()), int(b.PetitionLimitBadpost())
	return pb
}

// IsModerator tells whether p, a verified account, is listed as one.
func (b *Board) IsModerator(p *Person) bool {
	if p.ID == 0 || !p.verified() {
		return false
	}
	for _, id := range b.Moderators[:b.NModerators] {
		if id == p.ID {
			return true
		}
	}
	return false
}

// Post is what the rules look at of a post in its list.
type Post struct {
	Creator string
	MadeAt  int64 // by its file name; 0: not known
	Hidden  bool
	Locked  bool
	Deleted bool
}

// isBy: posts made before the account are of another of the same name.
func (post *Post) isBy(p *Person) bool {
	return p.Name != "" && strings.EqualFold(post.Creator, p.Name) &&
		(p.Published == 0 || post.MadeAt != 0 && post.MadeAt >= p.Published)
}

// Target is what of; those that an ability does not need are nil.
type Target struct {
	Board  *Board
	Post   *Post
	Person *Person
}

// Fact is what a rule may have to know.
type Fact uint8

const (
	FactNone           Fact = iota
	FactIsFriend            // 1 if the person is a friend of the board
	FactGroupRoles          // GroupRoles of the groups that the board is in
	FactGroupRolesHere      // the same from the board itself, a group
	FactMutedUntil          // in the board; 0 if not, -1 if that cannot be told
	FactNow
	numFacts
)

// Facts are those found out so far.
type Facts struct {
	known  uint8
	wanted Fact
	value  [numFacts]int64
}

func (f *Facts) Set(which Fact, v int64) {
	f.value[which] = v
	f.known |= 1 << which
}

// Wanted is what Can lacked. Unless FactNone, its verdict does not count: Set
// it, and call Can again.
func (f *Facts) Wanted() Fact { return f.wanted }

// get wants only the first that lacks: with it, others may not be needed.
func (f *Facts) get(which Fact) int64 {
	if f.known&(1<<which) == 0 && f.wanted == FactNone {
		f.wanted = which
	}
	return f.value[which]
}

// Source finds facts out. b is nil if the target has none.
type Source interface {
	Fact(which Fact, p *Person, b *Board) int64
}

// Ask tells whether p may do a to t.
func Ask(src Source, p *Person, a siteapi.Ability, t Target) Verdict {
	var f Facts
	for {
		v := Can(p, a, t, &f)
		if f.wanted == FactNone {
			return v
		}
		f.Set(f.wanted, src.Fact(f.wanted, p, t.Board))
	}
}

// AskAll gives the verdicts on every ability, in the order of
// siteapi.Abilities. It finds each fact out once.
func AskAll(src Source, p *Person, t Target) []Verdict {
	var f Facts
	out := make([]Verdict, len(siteapi.Abilities))
	for i, a := range siteapi.Abilities {
		for {
			out[i] = Can(p, a, t, &f)
			if f.wanted == FactNone {
				break
			}
			f.Set(f.wanted, src.Fact(f.wanted, p, t.Board))
		}
	}
	return out
}

// GroupRole is what moderating a group makes a person in the boards of it.
type GroupRole int64

const (
	GroupOp GroupRole = 1 << iota
	GroupLead
)

// groupDepthMax is in case of a cycle.
const groupDepthMax = 64

// GroupRoles gives what p is by the group at gid and those that it is in.
// group gives a group by its place, false if there is none. A board that is
// in itself, as a few old ones, is in no group.
func GroupRoles(p *Person, gid int, group func(bid int) (Board, bool)) (roles GroupRole) {
	if !p.mayRunGroups() {
		return 0
	}
	for depth := 0; depth < groupDepthMax && gid > 1; depth++ {
		g, ok := group(gid)
		if !ok || g.Attr&siteconst.BRD_GROUPBOARD == 0 || g.Attr&siteconst.BRD_TOP != 0 {
			break
		}
		if g.IsModerator(p) {
			roles |= GroupOp
			if g.GID == 1 {
				roles |= GroupLead
			}
		}
		if g.GID == gid {
			break
		}
		gid = g.GID
	}
	return roles
}

func runsGroup(p *Person, b *Board, role GroupRole, f *Facts) bool {
	return b != nil && p.mayRunGroups() && GroupRole(f.get(FactGroupRoles))&role != 0
}

func mayModerate(p *Person, b *Board, f *Facts) bool {
	switch {
	case b == nil:
		return false
	case p.isSysop(0):
		return true
	case p.has(siteconst.PERM_NOCITIZEN):
		return false
	case p.has(siteconst.PERM_BOARDS) || b.IsModerator(p):
		return true
	}
	return b.NModerators == 0 && runsGroup(p, b, GroupOp, f)
}

func canSee(p *Person, b *Board, f *Facts) Verdict {
	switch {
	case b == nil:
		return deny(siteapi.DeniedNoCommunity, ErrNoCommunity)
	case p.has(siteconst.PERM_SYSOP):
		return allowed
	// The police may enter the boards of moderators.
	case b.Level&siteconst.PERM_BM != 0 && p.has(siteconst.PERM_POLICE|siteconst.PERM_POLICE_MAN):
		return allowed
	case b.IsModerator(p):
		return allowed
	case b.Attr&siteconst.BRD_HIDE != 0:
		if p.ID != 0 && f.get(FactIsFriend) != 0 {
			return allowed
		}
		if b.Attr&siteconst.BRD_POSTMASK != 0 {
			return deny(siteapi.DeniedHidden, ErrNoCommunity)
		}
		// Allowed, but told: lists treat it apart.
		return deny(siteapi.DeniedHidden, "")
	case b.Attr&siteconst.BRD_OVER18 != 0 && !p.ShowNSFW:
		return deny(siteapi.DeniedAdultsOnly, ErrNotAllowed)
	case b.Level != 0 && b.Attr&siteconst.BRD_POSTMASK == 0 && !p.has(b.Level):
		return deny(siteapi.DeniedLevel, ErrNotAllowed)
	}
	return allowed
}

// postPermission is canPost before the limits of the board.
func postPermission(p *Person, b *Board, f *Facts) Verdict {
	switch {
	case b == nil:
		return deny(siteapi.DeniedNoCommunity, ErrNoCommunity)
	case b.ReadOnly:
		return deny(siteapi.DeniedReadOnly, ErrNotAllowed)
	case p.has(siteconst.PERM_SYSOP):
		return allowed
	}
	if muted := f.get(FactMutedUntil); muted < 0 {
		return deny(siteapi.DeniedMuted, ErrUnknown)
	} else if muted != 0 {
		return deny(siteapi.DeniedMuted, ErrBanned)
	}
	switch {
	case b.ForSysops || b.Attr&siteconst.BRD_NOREG_CAN_POST != 0:
		return allowed
	case !p.has(siteconst.PERM_POST):
		return deny(siteapi.DeniedNotVerified, ErrNotAllowed)
	case b.Attr&siteconst.BRD_HIDE != 0:
		return allowed
	case b.Attr&siteconst.BRD_RESTRICTEDPOST != 0 && f.get(FactIsFriend) == 0:
		return deny(siteapi.DeniedRestricted, ErrNotAllowed)
	// With a ticket unpaid, only in the boards about tickets.
	case p.has(siteconst.PERM_VIOLATELAW):
		if b.Level&siteconst.PERM_VIOLATELAW != 0 {
			return allowed
		}
		return deny(siteapi.DeniedUnpaidTicket, ErrNotAllowed)
	}
	if level := b.Level &^ siteconst.PERM_POST; level != 0 && !p.has(level) {
		return deny(siteapi.DeniedLevel, ErrNotAllowed)
	}
	return allowed
}

// postRestriction has the limits of the board, which its moderators pass.
func postRestriction(p *Person, b *Board) Verdict {
	if p.has(siteconst.PERM_SYSOP) || b.IsModerator(p) {
		return allowed
	}
	return withinLimits(p, b.PostLimitLogins, b.PostLimitBadpost)
}

// withinLimits takes them as the header of a board keeps them.
func withinLimits(p *Person, logins, badpost int) Verdict {
	switch {
	case tooFewLogins(p, logins):
		return deny(siteapi.DeniedTooFewLogins, ErrNotAllowed)
	case tooManyBadposts(p, badpost):
		return deny(siteapi.DeniedTooManyBadposts, ErrNotAllowed)
	}
	return allowed
}

func tooFewLogins(p *Person, limit int) bool { return p.NumLoginDays/10 < limit }

func tooManyBadposts(p *Person, limit int) bool {
	return siteconst.CONFIG_ASSESS && p.Badpost > 255-limit
}

// UnmetLimits are all the limits of b that p is short of, to post and to sign
// petitions; none for those who pass them anyway.
func UnmetLimits(src Source, p *Person, b *Board) (post, petition []siteapi.Denial) {
	unmet := func(logins, badpost int) (out []siteapi.Denial) {
		if tooFewLogins(p, logins) {
			out = append(out, siteapi.DeniedTooFewLogins)
		}
		if tooManyBadposts(p, badpost) {
			out = append(out, siteapi.DeniedTooManyBadposts)
		}
		return out
	}
	if !postRestriction(p, b).OK() {
		post = unmet(b.PostLimitLogins, b.PostLimitBadpost)
	}
	if !Ask(src, p, siteapi.CanModerateCommunity, Target{Board: b}).OK() {
		petition = unmet(b.PetitionLimitLogins, b.PetitionLimitBadpost)
	}
	return post, petition
}

func canPost(p *Person, b *Board, f *Facts) Verdict {
	if v := postPermission(p, b, f); !v.OK() {
		return v
	}
	return postRestriction(p, b)
}

func canInteractWithPost(p *Person, b *Board, post *Post, checkNoComments bool, f *Facts) Verdict {
	switch {
	case b == nil:
		return deny(siteapi.DeniedNoCommunity, ErrNoCommunity)
	case post == nil:
		return deny(siteapi.DeniedDeleted, ErrNoPost)
	case post.Hidden:
		return deny(siteapi.DeniedNoComments, ErrLocked)
	case post.Locked:
		return deny(siteapi.DeniedNoComments, ErrNotAllowed)
	// Its moderators and group ops still may, as Lemmy's on a locked post.
	case checkNoComments && b.Attr&siteconst.BRD_NO_COMMENTS != 0 && !mayModerate(p, b, f) && !runsGroup(p, b, GroupOp|GroupLead, f):
		return deny(siteapi.DeniedNoComments, ErrNotAllowed)
	}
	if v := postPermission(p, b, f); !v.OK() {
		return v
	}
	if post.Deleted {
		return deny(siteapi.DeniedDeleted, ErrNoPost)
	}
	return postRestriction(p, b)
}

// canDeletePost is for who wrote it, who need not be able to post there now.
func canDeletePost(p *Person, post *Post) Verdict {
	switch {
	case post == nil || !post.isBy(p):
		return deny(siteapi.DeniedRole, ErrNoPostEdit)
	case !p.has(siteconst.PERM_BASIC):
		return deny(siteapi.DeniedNotVerified, ErrNotAllowed)
	case p.has(siteconst.PERM_VIOLATELAW):
		return deny(siteapi.DeniedUnpaidTicket, ErrNotAllowed)
	}
	return allowed
}

// canSignPetition: petitions have limits of their own, not those of posts.
func canSignPetition(p *Person, b *Board, f *Facts) Verdict {
	if v := postPermission(p, b, f); !v.OK() {
		return v
	}
	switch {
	case p.has(siteconst.PERM_NOCITIZEN):
		return deny(siteapi.DeniedRole, ErrNotAllowed)
	case mayModerate(p, b, f):
		return allowed
	}
	return withinLimits(p, b.PetitionLimitLogins, b.PetitionLimitBadpost)
}

const daySeconds = 86400

func canSendMail(p, to *Person, group bool, f *Facts) Verdict {
	switch {
	case !p.verified():
		return deny(siteapi.DeniedNotVerified, ErrNotAllowed)
	case (group || siteconst.CONFIG_VIOLATELAW_NOMAIL) && p.has(siteconst.PERM_VIOLATELAW):
		return deny(siteapi.DeniedUnpaidTicket, ErrNotAllowed)
	case (f.get(FactNow)-p.Published)/daySeconds < siteconst.MAIL_MIN_ACCOUNT_DAYS:
		return deny(siteapi.DeniedTooNew, ErrNotAllowed)
	case to != nil && !to.has(siteconst.PERM_READMAIL):
		return deny(siteapi.DeniedRecipient, ErrNotAllowed)
	}
	return allowed
}

func canVotePoll(p *Person, f *Facts) Verdict {
	switch {
	case !p.verified():
		return deny(siteapi.DeniedNotVerified, ErrNotAllowed)
	case p.has(siteconst.PERM_VIOLATELAW):
		return deny(siteapi.DeniedUnpaidTicket, ErrNotAllowed)
	case f.get(FactMutedUntil) != 0:
		return deny(siteapi.DeniedMuted, ErrNotAllowed)
	}
	return allowed
}

func canRegisterByEmail(p *Person, f *Facts) Verdict {
	switch {
	case p.ID == 0 || p.has(siteconst.PERM_ACCEPTED|siteconst.PERM_NEED_APPROVAL):
		return deny(siteapi.DeniedRole, ErrNotAllowed)
	case siteconst.REGISTER_MIN_ACCOUNT_DAYS > 0 &&
		(f.get(FactNow)-p.Published)/daySeconds < siteconst.REGISTER_MIN_ACCOUNT_DAYS:
		return deny(siteapi.DeniedTooNew, ErrNotAllowed)
	}
	return allowed
}

// announcers are the staff whose titles may say that a post is an
// announcement, on any board.
const announcers = siteconst.PERM_SYSOP | siteconst.PERM_ACCOUNTS | siteconst.PERM_BOARDS | siteconst.PERM_BBSADM |
	siteconst.PERM_VIEWSYSOP | siteconst.PERM_POLICE_MAN | siteconst.PERM_GROUP_LEAD | siteconst.PERM_GROUP_OP

// Can tells whether p may do a to t, by what f has (see Facts.Wanted). An
// ability that it does not know is denied.
func Can(p *Person, a siteapi.Ability, t Target, f *Facts) Verdict {
	b := t.Board
	runsBoards := p.isSysop(siteconst.PERM_BOARDS)
	f.wanted = FactNone
	switch a {
	case siteapi.CanSeeCommunity:
		return canSee(p, b, f)
	case siteapi.CanCreatePost:
		return canPost(p, b, f)
	case siteapi.CanCreateComment:
		return canInteractWithPost(p, b, t.Post, true, f)
	case siteapi.CanCreatePostLike:
		return canInteractWithPost(p, b, t.Post, false, f)
	case siteapi.CanEditPost:
		return allowIf(t.Post != nil && t.Post.isBy(p), ErrNoPostEdit)
	case siteapi.CanDeletePost:
		return canDeletePost(p, t.Post)
	case siteapi.CanBBSAnnounce:
		return allowIf(p.has(announcers) || mayModerate(p, b, f) || runsGroup(p, b, GroupOp|GroupLead, f), ErrNotAllowed)
	case siteapi.CanModerateCommunity:
		return allowIf(mayModerate(p, b, f), ErrNotModerator)

	case siteapi.CanEditCommunity:
		return allowIf(runsBoards || mayModerate(p, b, f) || runsGroup(p, b, GroupOp, f), ErrNotAdmin)
	case siteapi.CanAddModToCommunity, siteapi.CanBBSRenameCommunity:
		return allowIf(runsBoards || runsGroup(p, b, GroupOp, f), ErrNotAdmin)
	case siteapi.CanRemoveCommunity:
		return allowIf(runsBoards || runsGroup(p, b, GroupLead, f), ErrNotAdmin)
	case siteapi.CanBBSLinkCommunity:
		return allowIf(runsBoards || b != nil && p.mayRunGroups() && GroupRole(f.get(FactGroupRolesHere))&GroupLead != 0, ErrNotAdmin)
	case siteapi.CanCreateCommunity:
		return allowIf(runsBoards || b != nil && p.mayRunGroups() && GroupRole(f.get(FactGroupRolesHere))&(GroupOp|GroupLead) != 0, ErrNotAdmin)
	case siteapi.CanBBSRebuildCommunity, siteapi.CanBBSRemovePetition:
		return allowIf(runsBoards, ErrNotAdmin)
	case siteapi.CanManageCommunitySettings:
		return allowIf(runsBoards || runsGroup(p, b, GroupLead, f), ErrNotAdmin)
	case siteapi.CanSetCommunitySlowMode:
		return allowIf(runsBoards || runsGroup(p, b, GroupLead, f) ||
			(p.has(siteconst.PERM_BASIC) && p.has(siteconst.PERM_POLICE)), ErrNotAdmin)
	case siteapi.CanAdministerCommunity:
		return allowIf(p.has(siteconst.PERM_BASIC) && runsBoards, ErrNotAdmin)
	case siteapi.CanBBSSeeHiddenGem:
		return allowIf(b != nil && (mayModerate(p, b, f) || (p.ID != 0 && f.get(FactIsFriend) != 0)), ErrNotAllowed)
	case siteapi.CanBBSQueryLogins:
		return allowIf(p.has(siteconst.PERM_SYSOP|siteconst.PERM_ACCOUNTS|siteconst.PERM_POLICE_MAN), ErrNotAdmin)
	case siteapi.CanBBSEditXfiles:
		return allowIf(p.isSysop(siteconst.PERM_VIEWSYSOP), ErrNotAdmin)
	case siteapi.CanBBSSearchUsers:
		return allowIf(p.has(siteconst.PERM_SYSOP|siteconst.PERM_ACCOUNTS|siteconst.PERM_POLICE_MAN), ErrNotAdmin)
	case siteapi.CanBBSVerifySearch:
		return allowIf(p.isSysop(siteconst.PERM_ACCOUNTS), ErrNotAdmin)
	case siteapi.CanBBSViolateLaw:
		return allowIf(p.isSysop(siteconst.PERM_ACCOUNTS|siteconst.PERM_POLICE), ErrNotAdmin)

	case siteapi.CanListReports:
		return allowIf(p.isSysop(siteconst.PERM_POLICE|siteconst.PERM_POLICE_MAN), ErrNotAdmin)
	case siteapi.CanBBSHidePost, siteapi.CanGetModlog:
		return allowIf(p.isSysop(siteconst.PERM_POLICE), ErrNotAdmin)
	case siteapi.CanAdministerPerson, siteapi.CanPurgePerson:
		return allowIf(p.isSysop(siteconst.PERM_ACCOUNTS), ErrNotAdmin)
	case siteapi.CanEditPerson:
		return allowIf(p.isSysop(siteconst.PERM_ACCOUNTS) || p.ID != 0 && t.Person != nil && p.ID == t.Person.ID, ErrNotAdmin)
	case siteapi.CanAddAdmin, siteapi.CanSeeIP:
		return allowIf(p.isSysop(0), ErrNotAdmin)
	// Not sysops: who may is told of those that wait.
	case siteapi.CanApproveRegistrationApplication:
		return allowIf(p.has(siteconst.PERM_ACCOUNTS|siteconst.PERM_ACCTREG), ErrNotAllowed)

	case siteapi.CanCreatePrivateMessage:
		return canSendMail(p, t.Person, false, f)
	case siteapi.CanCreateGroupPrivateMessage:
		return canSendMail(p, t.Person, true, f)
	case siteapi.CanBBSVotePoll:
		return canVotePoll(p, f)
	case siteapi.CanBBSSignPetition:
		return canSignPetition(p, b, f)
	case siteapi.CanBBSRegisterByEmail:
		return canRegisterByEmail(p, f)
	}
	return deny(siteapi.DeniedRole, ErrNotAllowed)
}

// PasswordAllowed tells whether userid ("": not known yet) may have this
// password, as get_new_passwd() of mbbsd.
func PasswordAllowed(userid, plain string) bool {
	return len(plain) >= siteconst.PW_PLAIN_MIN && len(plain) <= siteconst.PW_PLAIN_LEN &&
		!strings.Contains(plain, "\x00") && plain != userid
}
