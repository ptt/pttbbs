// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package protocol

// What readers get, with who made it as they may know (never the account of
// an anonymous one), and the requests for it, by the names of Lemmy's API. A
// gateway makes Lemmy's views of them. Person IDs here are those of Lemmy's
// persons (int32, model.Person), not model.PersonID.

// Creator is who made a post or a comment.
type Creator struct {
	CreatorID   int64  `json:"creator_id"`
	Creator     string `json:"creator_name"`
	DisplayName string `json:"creator_display_name"`
	Anonymous   bool   `json:"bbs_anonymous"` // Creator is only what is shown
	Deleted     bool   `json:"creator_deleted,omitempty"`
}

// PostView is a post as readers get it.
type PostView struct {
	ID          int64  `json:"post_id"`
	File        string `json:"bbs_post_file"`
	CommunityID int64  `json:"community_id"`
	Community   string `json:"community_name"`
	Creator
	Name       string  `json:"name"`
	Body       *string `json:"body"`            // not in lists, nor of one taken down or hidden
	BodyFormat string  `json:"bbs_body_format"` // "": the text that the BBS shows
	// The BBS shows header lines over the body, which has none.
	RenderHeaders     bool   `json:"bbs_render_headers"`
	HeaderNickname    string `json:"bbs_header_nickname"`
	ParentID          int64  `json:"bbs_parent_id"`
	PublishedAt       int64  `json:"published_at"`
	UpdatedAt         int64  `json:"updated_at"`        // 0 if never
	NewestCommentAt   int64  `json:"newest_comment_at"` // 0 if none is known
	Removed           bool   `json:"removed"`
	Deleted           bool   `json:"deleted"`
	Hidden            bool   `json:"bbs_hidden"` // Lemmy has no such thing: removed for its clients
	Locked            bool   `json:"locked"`
	ArchivedAt        int64  `json:"bbs_archived_at"` // locked by age, out of the lists
	FeaturedCommunity bool   `json:"featured_community"`
	Marked            bool   `json:"bbs_marked"`
	Solved            bool   `json:"bbs_solved"`
	Upvotes           int    `json:"upvotes"`
	Downvotes         int    `json:"downvotes"`
	Comments          int    `json:"comments"`
}

// CommentView is a comment as readers get it. Its ID is post_id << 16 | floor
// (model.MakeCommentID).
type CommentView struct {
	ID    int64  `json:"comment_id"`
	Floor uint32 `json:"bbs_floor"`
	Creator
	Type        int    `json:"bbs_type"` // model.LegacyType*
	Content     string `json:"content"`  // not of one taken down
	PublishedAt int64  `json:"published_at"`
	UpdatedAt   int64  `json:"updated_at"` // 0 if never
	Removed     bool   `json:"removed"`
	Deleted     bool   `json:"deleted"`
	Upvotes     int    `json:"upvotes"`
	Downvotes   int    `json:"downvotes"`
	MyVote      *int   `json:"my_vote"`
}

// PostID is the post of the comment.
func (c *CommentView) PostID() int64 { return c.ID >> 16 }

// GetPosts is Lemmy's GetPosts.
type GetPosts struct {
	Sort          string `json:"sort"` // New (default), Old, TopAll, MostComments, ...
	Page          int    `json:"page"` // from 1
	Limit         int    `json:"limit"`
	CommunityID   int64  `json:"community_id"`
	CommunityName string `json:"community_name"`
	CreatorName   string `json:"creator_name"`
	// All: the caller has checked who may read; else only what every visitor
	// may. Without a community, CommunityNames limits the list to those.
	All            bool     `json:"bbs_all"`
	CommunityNames []string `json:"bbs_community_name"`
	Window         string   `json:"bbs_window"` // "day" or "week"
	Since          int64    `json:"bbs_since"`
	NewIDOnly      bool     `json:"bbs_new_id_only"`
	// ArchiveYear lists the archived posts of a community of that year
	// instead.
	ArchiveYear int `json:"bbs_archive_year"`
}

// GetPost is Lemmy's GetPost, by the ID of a post or of a comment of it.
type GetPost struct {
	ID        int64 `json:"post_id"`
	CommentID int64 `json:"comment_id"`
	All       bool  `json:"bbs_all"`
}

// GetComments is Lemmy's GetComments: of a post by floor (Old, the default)
// or the newest first (New), or of a person across posts (New, the default,
// or Old).
type GetComments struct {
	PostID         int64    `json:"post_id"`
	CommunityID    int64    `json:"community_id"`
	CommunityName  string   `json:"community_name"`
	CreatorName    string   `json:"creator_name"`
	Sort           string   `json:"sort"`
	Page           int      `json:"page"`
	Limit          int      `json:"limit"`
	All            bool     `json:"bbs_all"`
	CommunityNames []string `json:"bbs_community_name"`
	Since          int64    `json:"bbs_since"`
	ViewerPersonID int64    `json:"viewer_person_id"` // whose votes are my_vote
}

// GetComment is Lemmy's GetComment.
type GetComment struct {
	ID             int64 `json:"comment_id"`
	All            bool  `json:"bbs_all"`
	ViewerPersonID int64 `json:"viewer_person_id"`
}

// CreateCommentLike is Lemmy's CreateCommentLike.
type CreateCommentLike struct {
	CommentID int64 `json:"comment_id"`
	PersonID  int64 `json:"person_id"`
	Score     int   `json:"score"`
	All       bool  `json:"bbs_all"`
}

// FollowCommunity is Lemmy's FollowCommunity.
type FollowCommunity struct {
	PersonID      int64  `json:"person_id"`
	CommunityID   int64  `json:"community_id"`
	CommunityName string `json:"community_name"`
	Follow        bool   `json:"follow"`
	All           bool   `json:"bbs_all"`
}

// CommunityRef is a community in a list of only their names.
type CommunityRef struct {
	ID   int64  `json:"community_id"`
	Name string `json:"community_name"`
}

// ReportCount is the unresolved reports of a community (Lemmy's
// GetReportCount). BBS: those against the rules of the site are apart, as
// moderators do not get them.
type ReportCount struct {
	CommunityID  int64  `json:"community_id"`
	Community    string `json:"community_name"`
	Posts        int    `json:"post_reports"`
	Comments     int    `json:"comment_reports"`
	SitePosts    int    `json:"bbs_site_post_reports"`
	SiteComments int    `json:"bbs_site_comment_reports"`
}

// Author is the real author of a post or a comment, for the admins of the
// site.
type Author struct {
	PostID    int64  `json:"post_id"`
	CommentID int64  `json:"comment_id"`
	Community string `json:"community_name"`
	CreatorID int64  `json:"creator_id"`
	Creator   string `json:"creator_name"`
	ShownName string `json:"bbs_shown_name"`
	Anonymous bool   `json:"bbs_anonymous"`
}
