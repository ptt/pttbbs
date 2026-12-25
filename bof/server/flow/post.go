// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"fmt"
	"log"
)

type postBBS interface {
	// Post gives a post on a board that a may read.
	Post(a Actor, id PostKey) (Post, error)
	// AllowedTitle is title without what a may not put in one.
	AllowedTitle(a Actor, board, title string) (string, error)
	// PostFile is the post as the BBS shows it, in the encoding of the files.
	PostFile(a Actor, id PostKey) ([]byte, error)
	// PostKeyOf gives the board and the file name of a post by its ID.
	PostKeyOf(id int32) (PostKey, error)
	// SetPostTitle, with the modlog unless action is "".
	SetPostTitle(a Actor, id PostKey, title, action, reason string) error
	DeletePost(a Actor, id PostKey) (Gone, error)
	// RemovePost, with one of the actions in the modlog: unarchived if the
	// content could not be kept.
	RemovePost(a Actor, id PostKey, r Removal, action, unarchived string) (Gone, error)
	// RemovePosts removes many posts of a board by their files, with one
	// record in the modlog; audit has lines for its audit record only.
	RemovePosts(a Actor, board string, files []string, reason, action, audit string) (int, error)
	// RestorePost puts a removed post back, with the modlog.
	RestorePost(a Actor, id int32, reason, action string) (Post, error)
	// UnpayPost: the post no longer earned any money.
	UnpayPost(a Actor, id int32) error
	// Pay changes the money of a person, and how many posts it has. A debit
	// larger than what there is fails, or with clamp takes that.
	Pay(person string, money, posts int, clamp bool, reason string) error
	// MailFile sends a mail of the system: body, then file.
	MailFile(person, title, body string, file []byte) error
}

// PostKey is a post by its ID, or if that is 0 by its board and file name: on
// sites without nest.svc posts have no IDs.
type PostKey struct {
	ID          int32
	Board, File string
}

func (k PostKey) String() string {
	if k.ID != 0 {
		return fmt.Sprint(k.ID)
	}
	return k.Board + "/" + k.File
}

// Post is a post as an actor sees it.
type Post struct {
	PostKey
	OnBoard          string // its name as it is
	Title, Date      string
	Owner            string // as shown
	Author           string // the account that wrote it, "" if it is gone
	Own, CanModerate bool
	RunsBoards       bool  // the actor, all of them
	MayPost          error // on this board
	Pinned, Marked   bool
	Hidden, Petition bool
	Anonymous        bool
	NoSelfDelete     bool // on this board
	ReadOnly         bool // the board
	BadPosts         bool // the site has them
	Earned           int  // the money its author got for it
}

// Gone is where the content of a post went.
type Gone struct {
	Archived      string // the path, "" if it could not be kept
	ContentResult int    // DELETE_FILE_CONTENT_* of the BBS
}

const (
	maxPostTitle      = 64 // TTLEN
	actionEditTitle   = "修改文章標題"
	actionRemovePost  = "移除文章"
	actionRemoveBad   = "退回文章"
	actionRestorePost = "還原文章"
	errNoPostEdit     = "no_post_edit_allowed"
	errPostNotAllowed = "bbs_not_allowed"
)

// EditPostTitle changes the title of a post, by its author or a moderator.
func (f *Flows) EditPostTitle(a Actor, id PostKey, title, reason string) error {
	p, err := f.BBS.Post(a, id)
	if err != nil {
		return err
	}
	switch {
	case p.CanModerate:
	case !p.Own:
		return &Error{errNoPostEdit, ""}
	case p.Petition:
		return &Error{errPostNotAllowed, ""}
	case p.MayPost != nil:
		return p.MayPost
	}
	if title = oneLine(title); title == p.Title {
		return nil
	}
	if title, err = f.BBS.AllowedTitle(a, p.OnBoard, title); err != nil {
		return err
	}
	if err = needText("name", title, maxPostTitle); err != nil {
		return err
	}
	if title == p.Title {
		return nil
	}
	action := ""
	if !p.Own {
		action = fmt.Sprintf("%s (%s %s)", actionEditTitle, p.Date, p.Owner)
	}
	return f.BBS.SetPostTitle(a, id, title, action, oneLine(reason))
}

func (f *Flows) payBack(person string, money, posts int, why string) {
	if money <= 0 {
		return
	}
	if err := f.BBS.Pay(person, money, posts, false, why); err != nil {
		log.Printf("[bof.svc] could not give %s back %d: %s: %v", person, money, why, err)
	}
}

// mayGo tells why a post may not be deleted or removed, whoever asks.
func (p *Post) mayGo() error {
	switch {
	case p.ReadOnly, p.Petition && !p.RunsBoards:
		return &Error{errPostNotAllowed, ""}
	case p.Hidden:
		return &Error{"locked", ""}
	case p.Pinned:
		return &Error{"bbs_post_pinned", ""}
	case p.Marked:
		return &Error{"bbs_post_marked", ""}
	}
	return nil
}

// Deleted is a post that is gone. Fee is what its author gave back.
type Deleted struct {
	Gone
	Fee int
	// Mailed is whether the author of a removed post got it back.
	Mailed bool
}

// DeletePost is for authors: they give back what they got for the post.
func (f *Flows) DeletePost(a Actor, id PostKey) (d Deleted, err error) {
	p, err := f.BBS.Post(a, id)
	if err != nil {
		return d, err
	}
	if !p.Own {
		return d, &Error{errNoPostEdit, ""}
	}
	if err = p.mayGo(); err != nil {
		return d, err
	}
	if p.MayPost != nil {
		return d, p.MayPost
	}
	if p.NoSelfDelete && !p.CanModerate {
		return d, &Error{"bbs_no_self_delete", ""}
	}
	// First, and only if it is all there: else the author could spend it
	// meanwhile. The error tells only that: what to do then is for the
	// caller to say.
	if d.Fee = p.Earned; d.Fee > 0 {
		if err = f.BBS.Pay(a.Name, -d.Fee, -1, false, fmt.Sprintf("%s 看板 文章自刪清潔費: %s", p.OnBoard, p.Title)); err != nil {
			return Deleted{}, err
		}
	}
	if d.Gone, err = f.BBS.DeletePost(a, id); err != nil {
		f.payBack(a.Name, d.Fee, 1, fmt.Sprintf("%s 看板 文章自刪失敗，退還清潔費: %s", p.OnBoard, p.Title))
		return Deleted{}, err
	}
	return d, nil
}

// mailBack gives the author of a removed post its file; false if it failed.
func (f *Flows) mailBack(p Post, reason string, file []byte) bool {
	body := fmt.Sprintf("您在 %s 看板的文章「%s」已被移除。\n", p.OnBoard, p.Title)
	if reason != "" {
		body += "原因: " + reason + "\n"
	}
	if p.BadPosts {
		body += "注意這並不是退文，只是基於著作權將原文交還，您的發文資格並不受影響。\n"
	}
	err := f.BBS.MailFile(p.Author, cut(actionRemovePost+": "+p.Title, maxPostTitle), body+"原文如下：\n\n", file)
	if err != nil {
		log.Printf("[bof.svc] mail of post %s of %s to %s: %v", p.PostKey, p.OnBoard, p.Author, err)
	}
	return err == nil
}

// Removal is how a moderator removes a post.
type Removal struct {
	Reason string
	// KeepRecord keeps Title ("": one with the author and the reason) in the
	// list. Boards with many readers do anyway.
	KeepRecord bool
	Title      string
	// BadPost: the caller, mbbsd, makes it one, and mails it to its author.
	// Not for the web.
	BadPost bool
}

// RemovePost is for moderators. The author gives back what it earned, and
// gets the post by mail, as it is not on the board anymore.
func (f *Flows) RemovePost(a Actor, id PostKey, r Removal) (d Deleted, err error) {
	p, err := f.BBS.Post(a, id)
	if err != nil {
		return d, err
	}
	if !p.CanModerate {
		return d, &Error{"not_a_moderator", ""}
	}
	if err = p.mayGo(); err != nil {
		return d, err
	}
	r.Reason, r.Title = oneLine(r.Reason), oneLine(r.Title)
	mail := !r.BadPost && !p.Own && p.Author != ""
	// As it is before a line of who removed it is added.
	var file []byte
	if mail {
		if file, err = f.BBS.PostFile(a, id); err != nil {
			log.Printf("[bof.svc] post %s of %s to mail back: %v", id, p.OnBoard, err)
			mail = false
		}
	}
	action := actionRemovePost
	if r.BadPost {
		action = actionRemoveBad
	}
	if d.Gone, err = f.BBS.RemovePost(a, id, r, action, actionRemovePost); err != nil {
		return Deleted{}, err
	}

	// Removed now: what fails from here on is logged.
	why := ""
	if r.Reason != "" {
		why = "原因: " + r.Reason
	}
	if p.Earned > 0 && p.Author != "" {
		how := "移除"
		if r.BadPost {
			how = "退回"
		}
		note := fmt.Sprintf("%s 看板 文章「%s」被%s，扣除稿酬", p.OnBoard, p.Title, how)
		if why != "" {
			note += "。" + why
		}
		if err := f.BBS.Pay(p.Author, -p.Earned, -1, true, note); err != nil {
			log.Printf("[bof.svc] pay of %s for post %s of %s: %v", p.Author, id, p.OnBoard, err)
		} else {
			d.Fee = p.Earned
		}
	}
	if mail && d.Archived != "" {
		d.Mailed = f.mailBack(p, r.Reason, file)
	}
	return d, nil
}

// RestorePost puts a removed post back on the board, and tells its author;
// false if they could not be told. What the author gave back is not returned,
// so it is not to give back again when the post goes for good.
func (f *Flows) RestorePost(a Actor, id int32, reason string) (notified bool, err error) {
	reason = oneLine(reason)
	p, err := f.BBS.RestorePost(a, id, reason, actionRestorePost)
	if err != nil {
		return false, err
	}
	if p.Earned > 0 {
		if err := f.BBS.UnpayPost(a, id); err != nil {
			log.Printf("[bof.svc] money of restored post %d of %s: %v", id, p.OnBoard, err)
		}
	}
	if p.Author == "" || p.Own {
		return false, nil
	}
	body := fmt.Sprintf("您在 %s 看板的文章「%s」已經恢復。\n", p.OnBoard, p.Title)
	if reason != "" {
		body += "原因: " + reason + "\n"
	}
	if err := f.BBS.Notify(p.Author, cut(actionRestorePost+": "+p.Title, maxPostTitle), body); err != nil {
		log.Printf("[bof.svc] mail of post %d of %s to %s: %v", id, p.OnBoard, p.Author, err)
		return false, nil
	}
	return true, nil
}

const (
	maxRemovedPosts = 255 // MAXTAGS of mbbsd
	// Removing more is cleaning up, where nobody waits for their posts.
	maxMailedPosts = 20
)

// RemovePosts removes many posts of a board at once, with one record in the
// modlog. Those pinned, marked or gone already are left out. Up to
// maxMailedPosts are mailed back to their authors, who keep what they earned.
func (f *Flows) RemovePosts(a Actor, board string, ids []PostKey, reason string) (removed, mailed int, err error) {
	b, err := f.moderated(a, board)
	if err != nil {
		return 0, 0, err
	}
	if len(ids) == 0 || len(ids) > maxRemovedPosts {
		return 0, 0, &Error{ErrInvalid.Name, fmt.Sprintf("1 to %d posts", maxRemovedPosts)}
	}
	reason = oneLine(reason)
	type back struct {
		Post
		file []byte
	}
	var files []string
	var posts []Post
	audit := ""
	for _, id := range ids {
		if id.ID != 0 {
			if id, err = f.BBS.PostKeyOf(id.ID); err != nil {
				continue
			}
		}
		p, err := f.BBS.Post(a, id)
		if err != nil || p.OnBoard != b.Name || p.mayGo() != nil {
			continue
		}
		files = append(files, id.File)
		posts = append(posts, p)
		audit += fmt.Sprintf("  文章: %s %s %s\n", p.Date, p.Owner, oneLine(p.Title))
	}
	if len(files) == 0 {
		return 0, 0, &Error{"couldnt_find_post", ""}
	}
	// As they are before a line of who removed them is added.
	var mails []back
	for _, p := range posts {
		if len(posts) > maxMailedPosts || p.Own || p.Author == "" {
			continue
		}
		file, err := f.BBS.PostFile(a, p.PostKey)
		if err != nil {
			log.Printf("[bof.svc] post %s of %s to mail back: %v", p.PostKey, b.Name, err)
			continue
		}
		mails = append(mails, back{p, file})
	}
	removed, err = f.BBS.RemovePosts(a, b.Name, files, reason,
		fmt.Sprintf("%s (%d 篇)", actionRemovePost, len(files)), audit)
	if err != nil || removed == 0 {
		return removed, 0, err
	}
	for _, m := range mails {
		if f.mailBack(m.Post, reason, m.file) {
			mailed++
		}
	}
	return removed, mailed, nil
}
