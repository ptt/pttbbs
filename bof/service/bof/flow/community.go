// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"fmt"
	"strings"

	"bof/siteapi"
)

// communityBBS checks who may do each: moderators for those of a board they
// have.
type communityBBS interface {
	EditCommunity(a Actor, board string, e CommunityEdit) error
	CreateCommunity(a Actor, n NewCommunity) error
	RenameCommunity(a Actor, board, newName string) error
	MoveCommunity(a Actor, board string, groupID int, class, title *string) error
	CreateCommunityLink(a Actor, board string, groupID int) error
	RemoveCommunityLinks(a Actor, board string) (int, error)
	RebuildCommunity(a Actor, board string) (bool, error)
	MergeCommunities(a Actor, from, to string) (int, int, error)
	SetCommunityFile(a Actor, board, field, text string) error
	SetPostTypes(a Actor, board string, types []PostType) error
	SetCommunityUsers(a Actor, board, field string, users []CommunityUser) error
}

// CommunityEdit is what to change of a board; nil is left as it is.
type CommunityEdit struct {
	Title            *string
	Hidden, NSFW     *bool
	Bmcount          *bool // what moderators change is noted in the modlog
	Comments         *bool
	CommentEdit      *bool // comments may be edited
	Rating           *bool
	Downvote         *bool
	Bnote            *bool // its notes are shown on entering
	RestrictedPost   *bool
	NoReply          *bool
	NoSelfDel        *bool
	Cooldown         *bool
	CooldownReason   *string
	FastCommentPause *int // 0: off; 5..240 seconds
	CommentShowIP    *bool
	AlignedComment   *bool
	Cplog            *bool
	BmMaskContent    *bool
	// Who may sign its petitions: login days, and bad posts at most (-1:
	// any).
	PetitionLimitLogins, PetitionLimitBadpost *int
}

type NewCommunity struct {
	Name, Title  string
	Class        string
	GroupID      int // the group of boards it is in, by its place
	NSFW, Hidden bool
	IsGroup      bool
}

// PostType is a name of up to 4 columns, and a sample to start posts from.
type PostType struct{ Name, Sample string }

type CommunityUser struct{ Name, Note string }

const (
	minCommunityName  = 2
	anyBadpost        = 255 // no limit, as BoF has it
	maxPetitionLogins = 2550
	maxPostTypes      = 8 // BOF_BBS_MAX_POST_TAGS
)

func (f *Flows) EditCommunity(a Actor, board string, e CommunityEdit) error {
	if e.Title != nil {
		t := noControls(*e.Title)
		if err := needText("title", t, siteapi.SiteLimits.BBSCommunityTitleMaxLength); err != nil {
			return err
		}
		e.Title = &t
	}
	if v := e.FastCommentPause; v != nil && *v != 0 && (*v < 5 || *v > 240) {
		return &Error{ErrInvalid.Name, "bbs_fast_comment_pause"}
	}
	if e.CooldownReason != nil {
		r := strings.TrimSpace(noControls(*e.CooldownReason))
		e.CooldownReason = &r
	}
	if v := e.PetitionLimitLogins; v != nil && (*v < 0 || *v > maxPetitionLogins) {
		return &Error{ErrInvalid.Name, "bbs_petition_limit_logins"}
	}
	if v := e.PetitionLimitBadpost; v != nil {
		n := *v
		if n < 0 {
			n = anyBadpost
		}
		if n > anyBadpost {
			return &Error{ErrInvalid.Name, "bbs_petition_limit_badpost"}
		}
		e.PetitionLimitBadpost = &n
	}
	return f.BBS.EditCommunity(a, board, e)
}

func validCommunityName(s string) bool {
	if len(s) < minCommunityName || len(s) > siteapi.SiteLimits.ActorNameMaxLength {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' ||
			r == '_' || r == '-' || r == '.')
	})
}

func (f *Flows) CreateCommunity(a Actor, n NewCommunity) error {
	if !validCommunityName(n.Name) {
		return &Error{ErrInvalid.Name, "name"}
	}
	if n.GroupID <= 0 {
		return &Error{ErrInvalid.Name, "bbs_group_id is required"}
	}
	n.Title = noControls(n.Title)
	n.Class = noControls(n.Class)
	if err := checkClass(n.Class); err != nil {
		return err
	}
	if err := fits("title", n.Title, siteapi.SiteLimits.BBSCommunityTitleMaxLength); err != nil {
		return err
	}
	return f.BBS.CreateCommunity(a, n)
}

func (f *Flows) RenameCommunity(a Actor, board, newName string) error {
	if !validCommunityName(newName) {
		return &Error{ErrInvalid.Name, "new_name"}
	}
	return f.BBS.RenameCommunity(a, board, newName)
}

// MoveCommunity puts a board, or a group of boards, in another group (0: where
// it is). class and title may change with it, or alone; nil: as they are.
func (f *Flows) MoveCommunity(a Actor, board string, groupID int, class, title *string) error {
	if groupID <= 0 && class == nil && title == nil {
		return &Error{ErrInvalid.Name, "bbs_group_id"}
	}
	if class != nil {
		class = ptrTo(noControls(*class))
		if err := checkClass(*class); err != nil {
			return err
		}
	}
	if title != nil {
		title = ptrTo(noControls(*title))
		if err := needText("title", *title, siteapi.SiteLimits.BBSCommunityTitleMaxLength); err != nil {
			return err
		}
	}
	if err := f.BBS.MoveCommunity(a, board, groupID, class, title); err != nil || groupID <= 0 {
		return err
	}
	// Those who run a group need another permission at the top.
	if staff, err := f.BBS.Staff(a, board); err == nil {
		f.grantModerators(a, staff)
	}
	return nil
}

func ptrTo(s string) *string { return &s }

const communityClassWidth = 4 // what the lists of the BBS have room for

func checkClass(class string) error {
	if width(class) != communityClassWidth {
		return &Error{ErrInvalid.Name, fmt.Sprintf("bbs_class: %d columns", communityClassWidth)}
	}
	return nil
}

func (f *Flows) CreateCommunityLink(a Actor, board string, groupID int) error {
	if groupID <= 0 {
		return &Error{ErrInvalid.Name, "bbs_group_id"}
	}
	return f.BBS.CreateCommunityLink(a, board, groupID)
}

func (f *Flows) RemoveCommunityLinks(a Actor, board string) (int, error) {
	return f.BBS.RemoveCommunityLinks(a, board)
}

func (f *Flows) RebuildCommunity(a Actor, board string) (inBackground bool, err error) {
	return f.BBS.RebuildCommunity(a, board)
}

func (f *Flows) MergeCommunities(a Actor, from, to string) (moved, collisions int, err error) {
	if from == "" || to == "" || strings.EqualFold(from, to) {
		return 0, 0, &Error{ErrInvalid.Name, "to"}
	}
	return f.BBS.MergeCommunities(a, from, to)
}

func (f *Flows) SetCommunityFile(a Actor, board, field, text string) error {
	return f.BBS.SetCommunityFile(a, board, field, text)
}

func (f *Flows) SetPostTypes(a Actor, board string, types []PostType) error {
	if len(types) > maxPostTypes {
		return &Error{ErrInvalid.Name, "bbs_post_type"}
	}
	return f.BBS.SetPostTypes(a, board, types)
}

func (f *Flows) SetCommunityUsers(a Actor, board, field string, users []CommunityUser) error {
	return f.BBS.SetCommunityUsers(a, board, field, users)
}
