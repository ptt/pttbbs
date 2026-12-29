// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"bof/service/poll/client"
)

type petitionBBS interface {
	// CheckPetitionPerm: may a open and sign petitions; else also why.
	CheckPetitionPerm(a Actor, board string) (string, error)
	IsModerator(board, user string) bool
	// CreatePetitionPost posts for a, who was checked; the file name.
	CreatePetitionPost(a Actor, board, title, body string) (string, error)
	// SavePetitionList puts list in place of the signatures in the post;
	// couldnt_update_post if the post was changed meanwhile.
	SavePetitionList(a Actor, post int32, list string) error
	// UndoPost takes back a post a just made.
	UndoPost(a Actor, post int32) error
}

type petitions struct {
	mu sync.Mutex // so that the newest signatures are written last
}

// NewPetition is a petition to open. Which fields it needs depends on Type,
// see petitionText.
type NewPetition struct {
	Community   string
	Type        string
	Topic       string
	BoardName   string
	BoardTitle  string
	BoardClass  string
	Moderators  string
	TargetUser  string
	Description string
}

type CreatedPetition struct {
	PostID int32
	PollID int64
	File   string // of the post
}

const (
	petitionDuration = 14 * 24 * time.Hour
	maxSignReason    = 34
	maxTopic         = 40
	maxBoardTitle    = 41
	maxBoardClass    = 19
	maxPersons       = 60
	maxDescription   = 2000
	// Lines that start with this split legacy petitions into sections.
	petitionDivider = "----------"
	headSupport     = petitionDivider + "支持" + petitionDivider + "\n"
	headOppose      = petitionDivider + "反對" + petitionDivider + "\n"
)

// petitionText gives the title and the text of a petition by its type.
func (f *Flows) petitionText(a Actor, r NewPetition) (title, body string, err error) {
	invalid := func(why string) (string, string, error) {
		return "", "", &Error{Name: "invalid_body_field", Message: why}
	}
	switch r.Type {
	case "activity", "referendum", "add_group_lead", "remove_group_lead", "new_group":
		if r.Topic == "" {
			return invalid("topic is required")
		}
	case "new_board", "remove_board", "add_bm", "remove_bm":
		if r.BoardName == "" {
			return invalid("board_name is required")
		}
		_, err := f.BBS.Board(a, r.BoardName)
		if exists := err == nil; exists && r.Type == "new_board" {
			return invalid("board already exists")
		} else if !exists && r.Type != "new_board" {
			return "", "", err
		}
	default:
		return invalid("unknown type")
	}

	switch r.Type {
	case "activity":
		return "[活動連署] " + r.Topic,
			fmt.Sprintf("活動連署\n\n活動主題: %s\n\n活動內容:\n%s\n", r.Topic, r.Description), nil
	case "referendum":
		return "[記名公投] " + r.Topic,
			fmt.Sprintf("記名公投\n\n公投主題: %s\n\n公投原因:\n%s\n", r.Topic, r.Description), nil
	case "new_board":
		if r.BoardTitle == "" || r.BoardClass == "" {
			return invalid("board_title and board_class are required")
		}
		return "[申請新板] " + r.BoardName,
			fmt.Sprintf("申請新板\n\n英文名稱: %s\n中文名稱: %s\n看板類別: %s\n板主名單: %s\n申請原因:\n%s\n",
				r.BoardName, r.BoardTitle, r.BoardClass, r.Moderators, r.Description), nil
	case "remove_board":
		return "[廢除舊板] " + r.BoardName,
			fmt.Sprintf("廢除舊板\n\n英文名稱: %s\n\n廢除原因:\n%s\n", r.BoardName, r.Description), nil
	case "add_bm":
		return "[連署板主] " + r.BoardName,
			fmt.Sprintf("連署板主\n\n英文名稱: %s\n申請 ID : %s\n申請政見:\n%s\n", r.BoardName, a.Name, r.Description), nil
	case "remove_bm":
		if r.TargetUser == "" {
			return invalid("target_user is required")
		}
		if !f.BBS.IsModerator(r.BoardName, r.TargetUser) {
			return invalid("target user is not a moderator")
		}
		return "[罷免板主] " + r.BoardName,
			fmt.Sprintf("罷免板主\n\n英文名稱: %s\n板主 ID : %s\n罷免原因:\n%s\n", r.BoardName, r.TargetUser, r.Description), nil
	case "add_group_lead":
		return "[連署小組長] " + r.Topic,
			fmt.Sprintf("連署小組長\n\n小組名稱: %s\n申請 ID : %s\n申請政見:\n%s\n", r.Topic, a.Name, r.Description), nil
	case "remove_group_lead":
		if r.TargetUser == "" {
			return invalid("target_user is required")
		}
		return "[罷免小組長] " + r.Topic,
			fmt.Sprintf("罷免小組長\n\n小組名稱: %s\n小組長 ID : %s\n罷免原因:\n%s\n", r.Topic, r.TargetUser, r.Description), nil
	default: // new_group
		return "[申請新群組] " + r.Topic,
			fmt.Sprintf("申請群組\n\n群組名稱: %s\n申請 ID : %s\n申請政見:\n%s\n", r.Topic, a.Name, r.Description), nil
	}
}

// indentDividers keeps lines of the text from being read as sections.
func indentDividers(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, petitionDivider) {
			lines[i] = " " + l
		}
	}
	return strings.Join(lines, "\n")
}

// CreatePetition posts the petition and opens its poll; without the poll
// nobody could sign, so the post is then deleted again.
func (f *Flows) CreatePetition(a Actor, req NewPetition) (CreatedPetition, error) {
	var none CreatedPetition
	me, err := f.BBS.Person(a.Name)
	if err != nil {
		return none, err
	}
	for _, s := range []*string{&req.Community, &req.Topic, &req.BoardName,
		&req.BoardTitle, &req.BoardClass, &req.Moderators, &req.TargetUser} {
		*s = oneLine(*s)
	}
	req.Description = indentDividers(strings.TrimSpace(strings.ReplaceAll(req.Description, "\r\n", "\n")))
	b, err := f.BBS.Board(a, req.Community)
	if err != nil {
		return none, err
	}
	if !b.Petition {
		return none, &Error{Name: "bbs_not_allowed", Message: "not a board of petitions"}
	}
	if err := f.CheckPetition(a, b.Name); err != nil {
		return none, err
	}
	if err := errors.Join(needText("description", req.Description, maxDescription),
		fits("topic", req.Topic, maxTopic), fits("board_title", req.BoardTitle, maxBoardTitle),
		fits("board_class", req.BoardClass, maxBoardClass), fits("moderators", req.Moderators, maxPersons),
		fits("target_user", req.TargetUser, maxPersons)); err != nil {
		return none, AsError(err)
	}
	title, body, err := f.petitionText(Actor{me.Name, a.From}, req)
	if err != nil {
		return none, err
	}

	closeAt := time.Now().Add(petitionDuration)
	post := fmt.Sprintf("%s\n連署結束時間: (%d)%s\n\n"+
		"（本連署由 poll.svc 管理，請於 Web 連署卡片或站內按 y 參與連署）\n\n"+headSupport+headOppose,
		body,
		closeAt.Unix(), closeAt.Format("2006/01/02 15:04:05"))

	file, err := f.BBS.CreatePetitionPost(a, b.Name, title, post)
	if err != nil {
		return none, err
	}
	postID, err := f.BBS.PostID(b.Name, file)
	if err != nil || postID <= 0 {
		// No ID to delete it by either.
		log.Printf("[bof.svc] petition %s/%s has no post ID: %v", b.Name, file, err)
		return none, &Error{Name: "couldnt_create_post"}
	}
	id, err := f.Polls.Create(client.NewPoll{
		CommunityID:  b.ID,
		CreatorID:    me.ID,
		Board:        b.Name,
		PostID:       postID,
		Title:        title,
		Body:         body,
		CloseAt:      closeAt.Unix(),
		MaxChoices:   1,
		MinLoginDays: b.PetitionMinLogins,
		MaxBadpost:   b.PetitionMaxBadpost,
		Kind:         "petition",
		PetitionType: req.Type,
		LogVoter:     true,
		LogIP:        true,
		LogTime:      true,
		LogChoice:    true,
		Options:      []string{"支持", "反對"},
	})
	if err != nil {
		log.Printf("[bof.svc] petition %s/%s: %v", b.Name, file, err)
		if derr := f.BBS.UndoPost(a, postID); derr != nil {
			log.Printf("[bof.svc] petition %s/%s is left without a poll: %v", b.Name, file, derr)
		}
		return none, err
	}
	return CreatedPetition{PostID: postID, PollID: id, File: file}, nil
}

// CheckPetition gives why a may not open and sign petitions of a board.
func (f *Flows) CheckPetition(a Actor, board string) error {
	why, err := f.BBS.CheckPetitionPerm(a, board)
	if err != nil {
		return &Error{Name: AsError(err).Name, Message: why}
	}
	return nil
}

func (f *Flows) SignPetition(a Actor, postID int32, support bool, reason string) (listed bool, err error) {
	me, err := f.BBS.Person(a.Name)
	if err != nil {
		return false, err
	}
	reason = oneLine(reason)
	if err := needText("reason", reason, maxSignReason); err != nil {
		return false, err
	}
	d, err := f.Polls.GetByPost(postID, me.ID)
	if err != nil {
		return false, err
	}
	if d.Kind != "petition" || len(d.Options) < 2 {
		return false, &Error{Name: "invalid_body_field", Message: "not a petition"}
	}
	if d.Status != "open" || d.CloseAt <= now() {
		return false, &Error{Name: "poll_closed"}
	}
	if err := f.CheckPetition(a, d.Board); err != nil {
		return false, err
	}
	opt := d.Options[1].ID
	if support {
		opt = d.Options[0].ID
	}
	if err := f.Polls.Vote(d.ID, me.ID, []int64{opt}, a.From, reason); err != nil {
		return false, err
	}
	if err := f.listSignatures(a, postID, d.ID); err != nil {
		log.Printf("[bof.svc] signatures of post %d not listed: %v", postID, err)
		return false, nil
	}
	return true, nil
}

// signatureList is the part of the post after its text, as petitions have
// always had it.
func (f *Flows) signatureList(d client.Detail) (string, error) {
	if len(d.Options) < 2 {
		return "", &Error{Name: "bbs_poll_bad_choice"}
	}
	var b strings.Builder
	var count [2]int
	for op, head := range []string{headSupport, headOppose} {
		b.WriteString(head)
		for _, v := range d.VoterList {
			if !slices.Contains(v.Choices, d.Options[op].ID) {
				continue
			}
			name, err := f.BBS.PersonName(v.PersonID)
			if err != nil || name == "" {
				name = "?"
			}
			count[op]++
			why := oneLine(v.Comment)
			fmt.Fprintf(&b, "%3d.%-15s%s%s 來源:%s\n", count[op], name, why,
				strings.Repeat(" ", max(0, 34-width(why))), v.IP)
		}
	}
	fmt.Fprintf(&b, "%s總計%s\n支持人數:%-9d反對人數:%-9d\n", petitionDivider, petitionDivider, count[0], count[1])
	return b.String(), nil
}

func (f *Flows) listSignatures(a Actor, postID int32, pollID int64) error {
	f.petitions.mu.Lock()
	defer f.petitions.mu.Unlock()
	d, err := f.Polls.Results(pollID)
	if err != nil {
		return err
	}
	list, err := f.signatureList(d)
	if err != nil {
		return err
	}
	for tries := 0; tries < 3; tries++ {
		err = f.BBS.SavePetitionList(a, postID, list)
		if err == nil || AsError(err).Name != "couldnt_update_post" {
			break
		}
	}
	return err
}
