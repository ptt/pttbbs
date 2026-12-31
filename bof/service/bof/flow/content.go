// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"fmt"
	"log"
	"slices"
	"strings"

	"bof/siteapi"
)

// NewPost is a post to make. Markdown: what Body is, or else BBS text.
type NewPost struct {
	Board, Title, Body string
	Markdown           bool
}

// CommentRemoval removes a comment that says Content, or puts it back.
type CommentRemoval struct {
	Vote                    int
	Author, Content, Reason string
	Removed                 bool
}

// contentBBS has the rules of who may do these: they are one step each, and
// the same that BoF has for mbbsd.
type contentBBS interface {
	CreatePost(a Actor, n NewPost) (file string, err error)
	// EditPost is for the author; nil keeps the title or the body.
	EditPost(a Actor, id int32, title, body *string) error
	LikePost(a Actor, id int32, score int) error
	CreateComment(a Actor, id int32, text string, vote int) (floor int, err error)
	EditComment(a Actor, id int32, floor int, content string) error
	DeleteComment(a Actor, id int32, floor int) error
	RemoveComment(a Actor, id int32, floor int, r CommentRemoval) error
	// Comments gives those at floors (ascending) that are not gone.
	Comments(a Actor, id PostKey, floors []int) ([]Comment, error)
	// RemoveComments leaves out those that changed since Comments.
	RemoveComments(a Actor, id PostKey, cs []Comment, reason string) (removed int, err error)
}

// Comment is one of a post, by its Floor.
type Comment struct {
	Floor, Vote     int
	Author, Content string
}

// maxPostTitle is the columns a post title may take: TTLEN - 1 (as mbbsd's
// getdata keeps a NUL inside TTLEN), or 4 less for a new post to leave room
// for "Re: " / "Fw: ".
func maxPostTitle(title string, newPost bool) int {
	max := siteapi.SiteLimits.MaxPostTitleLength - 1
	if newPost && !hasReplyPrefix(title) {
		max -= 4
	}
	return max
}

func hasReplyPrefix(s string) bool {
	return len(s) >= 3 && (strings.EqualFold(s[:3], "Re:") || strings.EqualFold(s[:3], "Fw:"))
}

// CreatePost gives the file of the post, and its ID (0 if nest.svc does not
// tell).
func (f *Flows) CreatePost(a Actor, n NewPost) (id int32, file string, err error) {
	n.Title = noControls(n.Title)
	if err = needText("name", n.Title, maxPostTitle(n.Title, true)); err != nil {
		return 0, "", err
	}
	if err = f.filter(a, Draft{Kind: DraftPost, Title: n.Title, Text: n.Body}, func() (Writer, error) { return f.BBS.NewWriter(a, n.Board) }); err != nil {
		return 0, "", err
	}
	if file, err = f.BBS.CreatePost(a, n); err != nil {
		return 0, "", err
	}
	if id, err = f.BBS.PostID(n.Board, file); err != nil {
		log.Printf("[bof.svc] ID of the new post %s/%s: %v", n.Board, file, err)
		return 0, file, nil
	}
	return id, file, nil
}

// EditPost is for the author; nil keeps the title or the body.
func (f *Flows) EditPost(a Actor, id int32, title, body *string) error {
	if title != nil {
		t := noControls(*title)
		if t != "" && width(t) > maxPostTitle(t, false) {
			p, err := f.BBS.Post(a, PostKey{ID: id})
			if err != nil {
				return err
			}
			if t != p.Title {
				return needText("name", t, maxPostTitle(t, false))
			}
		}
		title = &t
	}
	// As in mbbsd, a title alone is not asked about.
	if body != nil {
		d := Draft{Kind: DraftPost, Edit: true, Text: *body}
		if title != nil {
			d.Title = *title
		}
		if err := f.filter(a, d, func() (Writer, error) { return f.BBS.CheckEditPost(a, id) }); err != nil {
			return err
		}
	}
	return f.BBS.EditPost(a, id, title, body)
}

func (f *Flows) LikePost(a Actor, id int32, score int) error {
	if score < -1 || score > 1 {
		return &Error{ErrInvalid.Name, "score"}
	}
	return f.BBS.LikePost(a, id, score)
}

func (f *Flows) CreateComment(a Actor, id int32, text string, vote int) (int, error) {
	if text == "" {
		return 0, &Error{ErrInvalid.Name, "content"}
	}
	if vote < -1 || vote > 1 {
		return 0, &Error{ErrInvalid.Name, "bbs_vote"}
	}
	if err := f.filterComment(a, id, 0, text); err != nil {
		return 0, err
	}
	return f.BBS.CreateComment(a, id, text, vote)
}

func (f *Flows) EditComment(a Actor, id int32, floor int, content string) error {
	if err := f.filterComment(a, id, floor, content); err != nil {
		return err
	}
	return f.BBS.EditComment(a, id, floor, content)
}

func (f *Flows) filterComment(a Actor, id int32, floor int, text string) error {
	return f.filter(a, Draft{Kind: DraftComment, Text: text}, func() (Writer, error) { return f.BBS.CheckComment(a, id, floor) })
}

const titleRemovedComment = "移除留言"

// RemoveComment removes or restores a comment. Removing another user's
// comment mails its text back to keep, like RemovePost.
func (f *Flows) RemoveComment(a Actor, id int32, floor int, r CommentRemoval) error {
	r.Reason = oneLine(r.Reason)
	if r.Removed {
		if _, err := removalReason(r.Reason); err != nil {
			return err
		}
	}
	if err := f.BBS.RemoveComment(a, id, floor, r); err != nil {
		return err
	}
	if !r.Removed || r.Author == "" || strings.EqualFold(r.Author, a.Name) {
		return nil
	}
	p, err := f.BBS.Post(a, PostKey{ID: id})
	if err != nil {
		log.Printf("[bof.svc] post %d for removed comment mail to %s: %v", id, r.Author, err)
		return nil
	}
	f.mailComments(p, r.Author, r.Reason, []string{r.Content})
	return nil
}

func (f *Flows) mailComments(p Post, author, reason string, contents []string) bool {
	body := fmt.Sprintf("您在 %s 看板文章「%s」的留言已被移除。\n原因: %s\n", p.OnBoard, p.Title, reason)
	body += "原文供您留存：\n\n" + strings.Join(contents, "\n\n") + "\n"
	if err := f.BBS.Notify(author, cut(titleRemovedComment+": "+p.Title, siteapi.SiteLimits.MaxPostTitleLength), body); err != nil {
		log.Printf("[bof.svc] mail of comments removed from %s of %s to %s: %v", p.PostKey, p.OnBoard, author, err)
		return false
	}
	return true
}

// maxMailedComments is as maxMailedPosts.
const maxMailedComments = maxMailedPosts

// RemoveComments removes many comments of a post at once, with one record in
// the modlog. Up to maxMailedComments are mailed back, one mail for each
// author.
func (f *Flows) RemoveComments(a Actor, id PostKey, floors []int, reason string) (removed, mailed int, err error) {
	if reason, err = removalReason(reason); err != nil {
		return 0, 0, err
	}
	if len(floors) == 0 {
		return 0, 0, &Error{ErrInvalid.Name, "bbs_floor"}
	}
	floors = slices.Clone(floors)
	slices.Sort(floors)
	floors = slices.Compact(floors)
	p, err := f.BBS.Post(a, id)
	if err != nil {
		return 0, 0, err
	}
	if !p.CanModerate {
		return 0, 0, &Error{Name: "not_a_moderator"}
	}
	cs, err := f.BBS.Comments(a, id, floors)
	if err != nil {
		return 0, 0, err
	}
	if len(cs) == 0 {
		return 0, 0, &Error{"couldnt_find_comment", ""}
	}
	if removed, err = f.BBS.RemoveComments(a, id, cs, reason); err != nil || len(cs) > maxMailedComments {
		return removed, 0, err
	}
	var authors []string
	contents := map[string][]string{}
	for _, c := range cs {
		if c.Author == "" || strings.EqualFold(c.Author, a.Name) {
			continue
		}
		if contents[c.Author] == nil {
			authors = append(authors, c.Author)
		}
		contents[c.Author] = append(contents[c.Author], c.Content)
	}
	for _, author := range authors {
		if f.mailComments(p, author, reason, contents[author]) {
			mailed++
		}
	}
	return removed, mailed, nil
}
