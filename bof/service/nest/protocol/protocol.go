// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is what nest.svc sends and takes as the fields of messages
// (package wire), shared by the server and its clients; bof/backend/nest.c is
// the C one. The commands are in ../README.md. Text is UTF-8.
package protocol

// Post is a post without its body.
type Post struct {
	ID          uint64 `json:"post_id"`
	ParentID    uint64 `json:"bbs_parent_id"`
	Community   string `json:"community_name"`
	File        string `json:"bbs_post_file"`
	Creator     string `json:"creator_name"`
	CreatorID   uint64 `json:"creator_id"` // model.PersonID
	PublishedAt int64  `json:"published_at"`
	Modes       int    `json:"bbs_modes"` // fileheader_t.filemode
	Money       int    `json:"bbs_money"`
	Upvotes     int    `json:"upvotes"`
	Downvotes   int    `json:"downvotes"`
	Comments    int    `json:"comments"`
	Name        string `json:"name"`
	ArchivedAt  int64  `json:"bbs_archived_at"` // out of the list of the board; not of one taken down
	// Of one taken down.
	Removed   bool   `json:"removed"`
	Deleted   bool   `json:"deleted"`
	DeletedAt int64  `json:"deleted_at"`
	DeletedBy string `json:"bbs_deleted_by"`
}

// Comment is a comment.
type Comment struct {
	ID          uint64 `json:"comment_id"`
	PostID      uint64 `json:"post_id"`
	Floor       uint32 `json:"bbs_floor"`
	Creator     string `json:"creator_name"`
	IP          string `json:"bbs_ip"`
	PublishedAt int64  `json:"published_at"`
	UpdatedAt   int64  `json:"updated_at"` // 0 if never edited
	Type        int    `json:"bbs_type"`   // model.LegacyType*
	Removed     bool   `json:"removed"`
	Deleted     bool   `json:"deleted"`
	Reason      string `json:"reason"`
	Content     string `json:"content"`
	// In a search: where it is, and the revision found (0: as it is now).
	Community string `json:"community_name"`
	File      string `json:"bbs_post_file"`
	Revision  uint32 `json:"bbs_revision"`
}

// PostRevision is what a post was before an edit, without the text.
type PostRevision struct {
	Revision     uint32 `json:"bbs_revision"`
	EditedAt     int64  `json:"edited_at"`
	Editor       string `json:"editor_name"`
	Name         string `json:"name"`
	LinesAdded   int    `json:"bbs_lines_added"` // by the edit
	LinesRemoved int    `json:"bbs_lines_removed"`
}

// CommentRevision is what a comment was before a change.
type CommentRevision struct {
	Revision uint32 `json:"bbs_revision"`
	EditedAt int64  `json:"edited_at"`
	Editor   string `json:"editor_name"`
	Action   string `json:"bbs_action"` // edit, delete, ...
	Reason   string `json:"reason"`
	Content  string `json:"content"`
}

// PostLike is a vote on a post.
type PostLike struct {
	Person      string `json:"person_name"`
	PersonID    uint64 `json:"person_id"`
	Score       int    `json:"score"`
	PublishedAt int64  `json:"published_at"`
	IP          string `json:"bbs_ip"`
}

// Crosspost is a copy of a post.
type Crosspost struct {
	Community   string `json:"community_name"`
	File        string `json:"bbs_post_file"`
	Creator     string `json:"creator_name"`
	PublishedAt int64  `json:"published_at"`
}

// Report is of a post (Type 1), or of a comment at Floor (2).
type Report struct {
	Type                  int    `json:"bbs_report_type"`
	ID                    int64  `json:"report_id"`
	PublishedAt           int64  `json:"published_at"`
	UpdatedAt             int64  `json:"updated_at"`
	Resolved              bool   `json:"resolved"`
	Floor                 int    `json:"bbs_floor"`
	ViolatesInstanceRules bool   `json:"violates_instance_rules"`
	Size                  int64  `json:"bbs_size"` // the version reported
	Hash                  uint64 `json:"bbs_hash"`
	Creator               string `json:"creator_name"`
	Resolver              string `json:"resolver_name"`
	Community             string `json:"community_name"`
	File                  string `json:"bbs_post_file"`
	PostName              string `json:"original_post_name"`
	CommentText           string `json:"original_comment_text"`
	Reason                string `json:"reason"`
	LineFrom              int    `json:"bbs_line_from"` // the lines marked, 0: none
	LineTo                int    `json:"bbs_line_to"`
	Lines                 string `json:"original_post_body"`
}

// Modlog is a record of the modlog. AuditText, From, ModPersonID and ModName
// are only for moderators.
type Modlog struct {
	ID          int64  `json:"id"`
	Kind        string `json:"kind"`
	PublishedAt int64  `json:"published_at"`
	Community   string `json:"community_name"`
	Undo        bool   `json:"bbs_undo"`
	ModPersonID uint64 `json:"mod_person_id"`
	ModName     string `json:"mod_person_name"`
	ModRole     string `json:"bbs_mod_role"`
	OtherPerson string `json:"other_person_name"`
	PostID      uint64 `json:"post_id"`
	CommentID   uint64 `json:"comment_id"`
	Action      string `json:"bbs_action"`
	Reason      string `json:"reason"`
	Text        string `json:"bbs_text"`
	AuditText   string `json:"bbs_audit_text"`
	From        string `json:"bbs_from"`
	ExpiresAt   int64  `json:"expires_at"`
}

// Ban is a ban from a community in effect.
type Ban struct {
	Community   string `json:"community_name"`
	Person      string `json:"person_name"`
	PersonID    uint64 `json:"person_id"`
	PublishedAt int64  `json:"published_at"`
	ExpiresAt   int64  `json:"expires_at"`
	ModName     string `json:"mod_person_name"`
	Reason      string `json:"reason"`
}

// Lock is a locked community.
type Lock struct {
	CommunityID int64  `json:"community_id"`
	Community   string `json:"community_name"`
	LockedBy    string `json:"locked_by"`
	LockedAt    int64  `json:"locked_at"`
	Reason      string `json:"reason"`
}

// Community is a community in a list.
type Community struct {
	ID          int64  `json:"community_id"`
	Name        string `json:"community_name"`
	PublishedAt int64  `json:"published_at"`
	DeletedAt   int64  `json:"deleted_at"`
	Attr        uint32 `json:"bbs_attr"` // boardheader_t.brdattr
	Category    string `json:"bbs_category"`
	Title       string `json:"title"`
	Moderators  string `json:"moderators"` // names (or person IDs), by commas
}

// DirRecord is a record of .DIR that BBS_SYNC_DIR removed.
type DirRecord struct {
	File    string `json:"bbs_post_file"`
	Creator string `json:"creator_name"`
	Name    string `json:"name"`
}

// HiddenPost is a post that BBS_CONVERT_HIDDEN_POSTS found.
type HiddenPost struct {
	ID        uint64 `json:"post_id"`
	Community string `json:"community_name"`
	File      string `json:"bbs_post_file"`
	Hider     string `json:"bbs_hidden_by"`
	Name      string `json:"name"`
}

// SearchPosts is the fields of BBS_SEARCH_POSTS, named after Lemmy's
// Search (type_ Posts). creator_name stands for Lemmy's creator_id, as
// admins know people by name; the bbs_ fields are not in Lemmy.
type SearchPosts struct {
	Q             string `json:"q"`
	CommunityName string `json:"community_name"`
	CreatorName   string `json:"creator_name"`
	TitleOnly     bool   `json:"title_only"`
	Sort          string `json:"sort"` // New (default), Old, TopAll, MostComments
	Page          int    `json:"page"` // from 1
	Limit         int    `json:"limit"`
	Since         int64  `json:"bbs_since"` // published >= (Unix time)
	Until         int64  `json:"bbs_until"` // published <
	ShowRemoved   bool   `json:"bbs_show_removed"`
	Regexp        string `json:"bbs_regexp"` // on the title or the body
}

// SearchComments is the fields of BBS_SEARCH_COMMENTS (type_ Comments).
type SearchComments struct {
	Q             string `json:"q"`
	CommunityName string `json:"community_name"`
	CreatorName   string `json:"creator_name"`
	Sort          string `json:"sort"` // New (default), Old
	Page          int    `json:"page"` // from 1
	Limit         int    `json:"limit"`
	Since         int64  `json:"bbs_since"`
	Until         int64  `json:"bbs_until"`
	ShowRemoved   bool   `json:"bbs_show_removed"`
	History       bool   `json:"bbs_history"`
	Regexp        string `json:"bbs_regexp"`
	// Not those of who had the name of creator_name before its account now.
	CurrentCreator bool `json:"bbs_current_creator"`
}

// Repair is the fields of REPAIR: the fixes run in this order on each text
// (UTF-8), on the texts Match picks.
type Repair struct {
	Comments bool   `json:"comments"`
	StripNUL bool   `json:"strip_nul"`
	Match    string `json:"match"`
	Filter   string `json:"filter"` // a command, see textfix
	DryRun   bool   `json:"dry"`
}
