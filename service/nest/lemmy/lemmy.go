// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package lemmy serves nest.svc in the shapes of Lemmy's API (v3): the
// request and response types of its endpoints (GetPosts, GetPost,
// GetComments, GetComment), and the views (PostView,
// CommentView) they return, built from nest.svc's storage.
//
// nest.svc speaks it over its socket as
//
//	API <method> <json_bytes>\n<request json>
//
// replying "OK <json_bytes>\n<response json>", or "ERR <error>" where error
// is a Lemmy error name (such as couldnt_find_post). An HTTP gateway for
// Lemmy clients maps /api/v3/post/list to API GetPosts, and so on.
//
// There is no user (no auth) yet, so it only serves what every visitor of
// the BBS may read: communities that are hidden (BRD_HIDE) or need a
// permission to read are treated as not existing, and so are their posts
// and comments; unless the request says bbs_all, for a gateway that checks
// BoF's rules for its user itself. Lemmy fields about the user (my_vote, saved, read, ...)
// have their default values.
package lemmy

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"pttbbs/fhdr"
	"pttbbs/nest/model"
	"pttbbs/nest/storage"
)

// Error is a Lemmy error name, such as couldnt_find_post.
type Error string

func (e Error) Error() string { return string(e) }

const (
	ErrNotFound          Error = "not_found"
	ErrCouldntFindPost   Error = "couldnt_find_post"
	ErrCouldntFindCommun Error = "couldnt_find_community"
	ErrCouldntFindCommen Error = "couldnt_find_comment"
	ErrInvalidSort       Error = "invalid_default_post_listing_type"
	ErrBadRequest        Error = "invalid_body_field"
	ErrUnknownMethod     Error = "unknown_method"
)

// Lemmy limits listings to 50 items; PTT comment floors come in thousands.
const (
	maxPostLimit    = 50
	maxCommentLimit = 1000
)

// Service serves the API from a storage.
type Service struct {
	Storage storage.Storage
	// SiteURL (e.g. https://www.ptt.cc) makes the ActivityPub IDs (ap_id,
	// actor_id) of what is served; empty leaves them empty.
	SiteURL string
}

// Handle runs one API method on a JSON request and returns the JSON
// response.
func (s *Service) Handle(method string, req []byte) ([]byte, error) {
	var resp any
	var err error
	switch method {
	case "GetPosts":
		var r GetPosts
		if err = decode(req, &r); err == nil {
			resp, err = s.GetPosts(r)
		}
	case "GetPost":
		var r GetPost
		if err = decode(req, &r); err == nil {
			resp, err = s.GetPost(r)
		}
	case "GetComments":
		var r GetComments
		if err = decode(req, &r); err == nil {
			resp, err = s.GetComments(r)
		}
	case "GetComment":
		var r GetComment
		if err = decode(req, &r); err == nil {
			resp, err = s.GetComment(r)
		}
	case "GetPersonCounts":
		var r GetPersonCounts
		if err = decode(req, &r); err == nil {
			resp, err = s.GetPersonCounts(r)
		}
	case "CreateCommentLike":
		var r CreateCommentLike
		if err = decode(req, &r); err == nil {
			resp, err = s.CreateCommentLike(r)
		}
	case "FollowCommunity":
		var r FollowCommunity
		if err = decode(req, &r); err == nil {
			resp, err = s.FollowCommunity(r)
		}
	case "GetFollowedCommunities":
		var r GetFollowedCommunities
		if err = decode(req, &r); err == nil {
			resp, err = s.GetFollowedCommunities(r)
		}
	case "BBSGetPosts":
		var r BBSGetPosts
		if err = decode(req, &r); err == nil {
			resp, err = s.BBSGetPosts(r)
		}
	case "BBSGetCommunityIDs":
		resp = s.BBSGetCommunityIDs()
	case "BBSGetReportCounts":
		resp, err = s.BBSGetReportCounts()
	case "BBSGetPostAuthor":
		var r GetPost
		if err = decode(req, &r); err == nil {
			resp, err = s.BBSGetPostAuthor(r)
		}
	case "BBSGetCommentAuthor":
		var r GetComment
		if err = decode(req, &r); err == nil {
			resp, err = s.BBSGetCommentAuthor(r)
		}
	default:
		return nil, ErrUnknownMethod
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(resp)
}

func decode(req []byte, v any) error {
	if len(req) == 0 {
		return nil
	}
	if err := json.Unmarshal(req, v); err != nil {
		return ErrBadRequest
	}
	return nil
}

// Timestamp formats a Unix time as Lemmy does.
func Timestamp(t int64) string {
	return time.Unix(t, 0).UTC().Format("2006-01-02T15:04:05.000000Z")
}

func optTimestamp(t, published int64) *string {
	if t == 0 || t == published {
		return nil
	}
	s := Timestamp(t)
	return &s
}

// ---------------------------------------------------------------------------
// Views
// ---------------------------------------------------------------------------

// Person is Lemmy's Person.
type Person struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	DisplayName *string `json:"display_name,omitempty"`
	Banned      bool    `json:"banned"`
	Published   string  `json:"published"`
	Updated     *string `json:"updated,omitempty"`
	ActorID     string  `json:"actor_id"`
	Local       bool    `json:"local"`
	Deleted     bool    `json:"deleted"`
	BotAccount   bool    `json:"bot_account"`
	InstanceID   int     `json:"instance_id"`
	BBSAnonymous bool    `json:"bbs_anonymous,omitempty"`
}

// Community is Lemmy's Community.
type Community struct {
	ID                      int64   `json:"id"`
	Name                    string  `json:"name"`
	Title                   string  `json:"title"`
	Description             *string `json:"description,omitempty"`
	Removed                 bool    `json:"removed"`
	Published               string  `json:"published"`
	Updated                 *string `json:"updated,omitempty"`
	Deleted                 bool    `json:"deleted"`
	NSFW                    bool    `json:"nsfw"`
	ActorID                 string  `json:"actor_id"`
	Local                   bool    `json:"local"`
	Hidden                  bool    `json:"hidden"`
	PostingRestrictedToMods bool    `json:"posting_restricted_to_mods"`
	InstanceID              int     `json:"instance_id"`
	Visibility              string  `json:"visibility"`
}

// Post is Lemmy's Post.
type Post struct {
	ID                int64   `json:"id"`
	Name              string  `json:"name"`
	Body              *string `json:"body,omitempty"`
	CreatorID         int64   `json:"creator_id"`
	CommunityID       int64   `json:"community_id"`
	Removed           bool    `json:"removed"`
	Locked            bool    `json:"locked"`
	Published         string  `json:"published"`
	Updated           *string `json:"updated,omitempty"`
	Deleted           bool    `json:"deleted"`
	NSFW              bool    `json:"nsfw"`
	APID              string  `json:"ap_id"`
	Local             bool    `json:"local"`
	LanguageID        int     `json:"language_id"`
	FeaturedCommunity bool    `json:"featured_community"`
	FeaturedLocal     bool    `json:"featured_local"`

	// PTT extensions (ignored by Lemmy clients).
	BBSPostFile string `json:"bbs_post_file,omitempty"` // M.<stamp>.A.<xxx>
	BBSParentID int64  `json:"bbs_parent_id,omitempty"` // the post replied to
	BBSMarked   bool   `json:"bbs_marked,omitempty"`    // FILE_MARKED
	BBSSolved   bool   `json:"bbs_solved,omitempty"`    // FILE_SOLVED
	BBSHidden   bool   `json:"bbs_hidden,omitempty"`    // FILE_HIDE
	// BBSBodyFormat: "markdown" if body is Markdown (as Lemmy's always
	// is); absent for BBS posts, whose body is the text the BBS shows.
	BBSBodyFormat string `json:"bbs_body_format,omitempty"`
}

// PostAggregates is Lemmy's PostAggregates.
type PostAggregates struct {
	PostID            int64  `json:"post_id"`
	Comments          int    `json:"comments"`
	Score             int    `json:"score"`
	Upvotes           int    `json:"upvotes"`
	Downvotes         int    `json:"downvotes"`
	Published         string `json:"published"`
	NewestCommentTime string `json:"newest_comment_time"`
}

// PostView is Lemmy's PostView.
type PostView struct {
	Post                       Post           `json:"post"`
	Creator                    Person         `json:"creator"`
	Community                  Community      `json:"community"`
	CreatorBannedFromCommunity bool           `json:"creator_banned_from_community"`
	Counts                     PostAggregates `json:"counts"`
	Subscribed                 string         `json:"subscribed"`
	Saved                      bool           `json:"saved"`
	Read                       bool           `json:"read"`
	CreatorBlocked             bool           `json:"creator_blocked"`
	MyVote                     *int           `json:"my_vote,omitempty"`
	UnreadComments             int            `json:"unread_comments"`
}

// Comment is Lemmy's Comment. Its ID is post_id << 16 | floor (see
// model.MakeCommentID): beyond int32, unlike Lemmy's, but exact in
// JavaScript.
type Comment struct {
	ID            int64   `json:"id"`
	CreatorID     int64   `json:"creator_id"`
	PostID        int64   `json:"post_id"`
	Content       string  `json:"content"`
	Removed       bool    `json:"removed"`
	Published     string  `json:"published"`
	Updated       *string `json:"updated,omitempty"`
	Deleted       bool    `json:"deleted"`
	APID          string  `json:"ap_id"`
	Local         bool    `json:"local"`
	Path          string  `json:"path"`
	Distinguished bool    `json:"distinguished"`
	LanguageID    int     `json:"language_id"`

	// PTT extensions (ignored by Lemmy clients).
	BBSFloor int    `json:"bbs_floor"` // the floor shown by mbbsd
	BBSType  string `json:"bbs_type"`  // push, boo, arrow or old
}

// CommentAggregates is Lemmy's CommentAggregates.
type CommentAggregates struct {
	CommentID  int64  `json:"comment_id"`
	Score      int    `json:"score"`
	Upvotes    int    `json:"upvotes"`
	Downvotes  int    `json:"downvotes"`
	Published  string `json:"published"`
	ChildCount int    `json:"child_count"`
}

// CommentView is Lemmy's CommentView.
type CommentView struct {
	Comment                    Comment           `json:"comment"`
	Creator                    Person            `json:"creator"`
	Post                       Post              `json:"post"`
	Community                  Community         `json:"community"`
	Counts                     CommentAggregates `json:"counts"`
	CreatorBannedFromCommunity bool              `json:"creator_banned_from_community"`
	Subscribed                 string            `json:"subscribed"`
	Saved                      bool              `json:"saved"`
	CreatorBlocked             bool              `json:"creator_blocked"`
	MyVote                     *int              `json:"my_vote,omitempty"`
}

// ---------------------------------------------------------------------------
// Building views
// ---------------------------------------------------------------------------

func (s *Service) url(kind string, id int64) string {
	if s.SiteURL == "" {
		return ""
	}
	return fmt.Sprintf("%s/%s/%d", s.SiteURL, kind, id)
}

// community returns the community id if it may be served: to anyone,
// or, with all (bbs_all of a request), whatever the caller has checked
// that its user may read (a gateway with BoF's rules), hidden boards and
// boards with a reading level too.
func (s *Service) community(id int64, all bool) (model.Community, bool) {
	c, ok := s.Storage.Communities().Get(id)
	if !ok || c.DeletedOrRemoved() || (!all && (c.Hidden || c.Level != 0)) {
		return model.Community{}, false
	}
	return c, true
}

func (s *Service) communityView(c model.Community) Community {
	v := Community{
		ID:         c.ID,
		Name:       c.Name,
		Title:      fhdr.Visible(c.Title),
		Removed:    c.Removed,
		Published:  Timestamp(c.Published),
		Updated:    optTimestamp(c.Updated, c.Published),
		Deleted:    c.Deleted,
		NSFW:       c.NSFW,
		ActorID:    s.url("c", c.ID),
		Local:      true,
		Hidden:     c.Hidden,
		InstanceID: 1,
		Visibility: "Public",
	}
	if c.Description != "" {
		v.Description = &c.Description
	}
	return v
}

// person returns the person shown as the creator of a post or comment.
// On anonymous boards (and for anonymous posts) only the shown name is
// known: the PersonID behind it must not be revealed.
func (s *Service) person(key model.PersonID, name string, anonymous bool) Person {
	reg := s.Storage.Communities()
	var p model.Person
	var err error
	if anonymous {
		p, err = reg.AnonymousPerson(name)
	} else {
		p, err = reg.Person(key, name)
	}
	if err != nil {
		return Person{Name: name, Local: true, InstanceID: 1, Published: Timestamp(0)}
	}
	v := Person{
		ID:         p.ID,
		Name:       p.Name,
		Published:  Timestamp(p.Published),
		Updated:    optTimestamp(p.Updated, p.Published),
		ActorID:    s.url("u", p.ID),
		Local:        true,
		Deleted:      p.Deleted,
		InstanceID:   1,
		BBSAnonymous: anonymous || p.Anonymous,
	}
	if p.DisplayName != "" {
		v.DisplayName = &p.DisplayName
	}
	return v
}

func (s *Service) postView(p *model.Post, c model.Community, withBody bool) PostView {
	anonymous := c.Anonymous || p.Filemode&model.FileAnonymous != 0
	creator := s.person(p.CreatorID, p.CreatorName, anonymous)
	post := Post{
		ID:                int64(p.ID),
		Name:              fhdr.Visible(p.Title),
		CreatorID:         creator.ID,
		CommunityID:       c.ID,
		Removed:           p.Removed || p.Hidden, // BBS: hidden (PTT's lock)
		Locked:            p.Locked(),
		Published:         Timestamp(p.CreatedAt),
		Updated:           optTimestamp(p.Modified, p.CreatedAt),
		Deleted:           p.Deleted,
		NSFW:              c.NSFW,
		APID:              s.url("post", int64(p.ID)),
		Local:             true,
		FeaturedCommunity: p.Filemode&model.FileBottom != 0,
		BBSPostFile:       p.PostFile,
		BBSParentID:       int64(p.ParentID),
		BBSMarked:         p.Filemode&model.FileMarked != 0,
		BBSSolved:         p.Filemode&model.FileSolved != 0,
		BBSHidden:         p.Hidden,
	}
	if p.BodyFormat != model.BodyFormatBBS {
		post.BBSBodyFormat = p.BodyFormat.Name()
	}
	// The content of hidden, deleted and removed posts is not shown.
	if withBody && !p.Hidden && !p.DeletedOrRemoved() {
		body := fhdr.Visible(p.Content)
		post.Body = &body
	}
	return PostView{
		Post:      post,
		Creator:   creator,
		Community: s.communityView(c),
		Counts: PostAggregates{
			PostID:    int64(p.ID),
			Comments:  p.NumComments,
			Score:     p.NetScore(),
			Upvotes:   p.Upvotes,
			Downvotes: p.Downvotes,
			Published: Timestamp(p.CreatedAt),
			// nest.svc does not keep the time of the newest comment yet.
			NewestCommentTime: Timestamp(max(p.LastCommentAt, p.Modified, p.CreatedAt)),
		},
		Subscribed: "NotSubscribed",
	}
}

var bbsTypes = map[uint8]string{
	model.LegacyTypeOldRecommend: "old",
	model.LegacyTypePush:         "push",
	model.LegacyTypeBoo:          "boo",
	model.LegacyTypeArrow:        "arrow",
}

func (s *Service) commentView(cm *model.Comment, pv PostView, c model.Community, votes model.CommentVoteCounts) CommentView {
	creator := s.person(cm.CreatorID, cm.CreatorName, c.Anonymous)
	content := fhdr.Visible(cm.Content)
	if cm.DeletedOrRemoved() {
		content = ""
	}
	published := Timestamp(cm.CreatedAt)
	return CommentView{
		Comment: Comment{
			ID:        int64(cm.ID),
			CreatorID: creator.ID,
			PostID:    int64(cm.PostID),
			Content:   content,
			Removed:   cm.Removed,
			Published: published,
			Updated:   optTimestamp(cm.ModifiedAt, cm.CreatedAt),
			Deleted:   cm.Deleted,
			APID:      s.url("comment", int64(cm.ID)),
			Local:     true,
			// PTT comments are flat: every comment is a top-level one.
			Path:     fmt.Sprintf("0.%d", cm.ID),
			BBSFloor: int(cm.Sequence),
			BBSType:  bbsTypes[cm.LegacyType],
		},
		Creator:   creator,
		Post:      pv.Post,
		Community: pv.Community,
		Counts: CommentAggregates{
			CommentID: int64(cm.ID),
			Score:     votes.Upvotes - votes.Downvotes,
			Upvotes:   votes.Upvotes,
			Downvotes: votes.Downvotes,
			Published: published,
		},
		Subscribed: "NotSubscribed",
		MyVote:     votes.MyVote,
	}
}

// post returns the post id with its community, if it may be served.
func (s *Service) post(id int64, all bool) (*model.Post, model.Community, error) {
	if id <= 0 {
		return nil, model.Community{}, ErrCouldntFindPost
	}
	p, err := s.Storage.GetPost(uint64(id))
	if err != nil || p == nil {
		return nil, model.Community{}, ErrCouldntFindPost
	}
	c, ok := s.community(p.CommunityID, all)
	if !ok {
		return nil, model.Community{}, ErrCouldntFindPost
	}
	return p, c, nil
}

// ---------------------------------------------------------------------------
// Methods
// ---------------------------------------------------------------------------

// GetPosts is Lemmy's GetPosts (GET /api/v3/post/list).
type GetPosts struct {
	Sort        string `json:"sort,omitempty"` // New (default), Old, TopAll, MostComments
	Page        int    `json:"page,omitempty"` // from 1
	Limit       int    `json:"limit,omitempty"`
	CommunityID int64  `json:"community_id,omitempty"`
	CommunityName string `json:"community_name,omitempty"`
	CreatorName   string `json:"creator_name,omitempty"`
	// BBS: the caller has checked who may read (see community()); without
	// a community, bbs_community_names limits the listing to those.
	BBSAll            bool     `json:"bbs_all,omitempty"`
	BBSCommunityNames []string `json:"bbs_community_names,omitempty"`
	BBSWindow         string   `json:"bbs_window,omitempty"` // "day" or "week"
	BBSSince          int64    `json:"bbs_since,omitempty"`
	BBSNewIDOnly      bool     `json:"bbs_new_id_only,omitempty"`
}

// GetPostsResponse is Lemmy's GetPostsResponse.
type GetPostsResponse struct {
	Posts []PostView `json:"posts"`
}

// Lemmy sorts that need what nest.svc does not keep yet (the time of the
// newest comment, hot ranks) list the newest posts instead.
var postSorts = map[string]storage.PostSort{
	"": storage.SortNew, "New": storage.SortNew, "Old": storage.SortOld,
	"TopAll": storage.SortTopAll, "TopHour": storage.SortTopAll,
	"TopSixHour": storage.SortTopAll, "TopTwelveHour": storage.SortTopAll,
	"TopDay": storage.SortTopAll, "TopWeek": storage.SortTopAll,
	"TopMonth": storage.SortTopAll, "TopThreeMonths": storage.SortTopAll,
	"TopSixMonths": storage.SortTopAll, "TopNineMonths": storage.SortTopAll,
	"TopYear": storage.SortTopAll, "MostComments": storage.SortMostComments,
	"Active": storage.SortActive, "Hot": storage.SortNew, "Scaled": storage.SortNew,
	"NewComments": storage.SortActive,
}

var sortWindows = map[string]time.Duration{
	"TopHour":        time.Hour,
	"TopSixHour":     6 * time.Hour,
	"TopTwelveHour":  12 * time.Hour,
	"TopDay":         24 * time.Hour,
	"TopWeek":        7 * 24 * time.Hour,
	"TopMonth":       30 * 24 * time.Hour,
	"TopThreeMonths": 90 * 24 * time.Hour,
	"TopSixMonths":   180 * 24 * time.Hour,
	"TopNineMonths":  270 * 24 * time.Hour,
	"TopYear":        365 * 24 * time.Hour,
	"Hot":            30 * 24 * time.Hour,
}

var bbsWindows = map[string]time.Duration{
	"day":  24 * time.Hour,
	"week": 7 * 24 * time.Hour,
}

func pageOffset(page, limit, maxLimit int) (int, int) {
	if limit <= 0 {
		limit = 10
	}
	limit = min(limit, maxLimit)
	return max(page-1, 0) * limit, limit
}

// BBSPostAuthor exposes the real author behind a post (including anonymous
// ones) for site sysops and account admins.
type BBSPostAuthor struct {
	PostID      uint64 `json:"post_id"`
	Community   string `json:"community"`
	CreatorID   int64  `json:"creator_id"`
	CreatorName string `json:"creator_name"`
	ShownName   string `json:"shown_name"`
	Anonymous   bool   `json:"anonymous"`
}

func (s *Service) BBSGetPostAuthor(r GetPost) (*BBSPostAuthor, error) {
	if r.ID <= 0 {
		return nil, ErrBadRequest
	}
	p, err := s.Storage.GetPost(uint64(r.ID))
	if err != nil || p == nil {
		return nil, ErrCouldntFindPost
	}
	reg := s.Storage.Communities()
	anon := p.Filemode&model.FileAnonymous != 0
	if c, ok := reg.Get(p.CommunityID); ok && c.Anonymous {
		anon = true
	}
	out := &BBSPostAuthor{
		PostID:      p.ID,
		Community:   p.Community,
		CreatorName: p.CreatorName,
		ShownName:   p.CreatorName,
		Anonymous:   anon,
	}
	if p.CreatorID != 0 {
		if person, err := reg.Person(p.CreatorID, ""); err == nil {
			out.CreatorID = person.ID
			out.CreatorName = person.Name
		}
	}
	return out, nil
}

// BBSCommentAuthor exposes the real author behind a comment (including
// anonymous ones) for site sysops and account admins.
type BBSCommentAuthor struct {
	CommentID   uint64 `json:"comment_id"`
	PostID      uint64 `json:"post_id"`
	Community   string `json:"community"`
	CreatorID   int64  `json:"creator_id"`
	CreatorName string `json:"creator_name"`
	ShownName   string `json:"shown_name"`
	Anonymous   bool   `json:"anonymous"`
}

func (s *Service) BBSGetCommentAuthor(r GetComment) (*BBSCommentAuthor, error) {
	if r.ID <= 0 {
		return nil, ErrBadRequest
	}
	cm, err := s.Storage.GetComment(uint64(r.ID))
	if err != nil || cm == nil {
		return nil, ErrCouldntFindCommen
	}
	reg := s.Storage.Communities()
	out := &BBSCommentAuthor{
		CommentID:   cm.ID,
		PostID:      cm.PostID,
		CreatorName: cm.CreatorName,
		ShownName:   cm.CreatorName,
	}
	if p, err := s.Storage.GetPost(cm.PostID); err == nil && p != nil {
		out.Community = p.Community
		if c, ok := reg.Get(p.CommunityID); ok && c.Anonymous {
			out.Anonymous = true
		}
	}
	if cm.CreatorID != 0 {
		if person, err := reg.Person(cm.CreatorID, ""); err == nil {
			out.CreatorID = person.ID
			out.CreatorName = person.Name
		}
	}
	return out, nil
}

func (s *Service) GetPosts(r GetPosts) (*GetPostsResponse, error) {
	sortType, ok := postSorts[r.Sort]
	if !ok {
		return nil, ErrInvalidSort
	}
	offset, limit := pageOffset(r.Page, r.Limit, maxPostLimit)
	q := storage.PostQuery{Sort: sortType, Limit: limit, Offset: offset}
	// Limit Hot/Active/Top<window> rankings to their time windows so old
	// archived posts stay accessible via New/Old/GetPost without scanning history.
	if w, ok := sortWindows[r.Sort]; ok {
		if r.Sort == "Hot" {
			q.Sort = storage.SortTopAll
		}
		q.Since = time.Now().Add(-w).Unix()
	}
	if w, ok := bbsWindows[r.BBSWindow]; ok {
		q.Since = time.Now().Add(-w).Unix()
	}
	if r.BBSSince > q.Since {
		q.Since = r.BBSSince
	}
	q.CreatorName = r.CreatorName
	q.NewIDOnly = r.BBSNewIDOnly
	skipAnon := r.CreatorName != ""
	q.ExcludeAnonymous = skipAnon

	reg := s.Storage.Communities()
	communities := map[int64]model.Community{}
	switch {
	case r.CommunityID != 0 || r.CommunityName != "":
		id := r.CommunityID
		if id == 0 {
			if id, ok = reg.Lookup(r.CommunityName); !ok {
				return nil, ErrCouldntFindCommun
			}
		}
		c, ok := s.community(id, r.BBSAll)
		if !ok {
			return nil, ErrCouldntFindCommun
		}
		if skipAnon && c.Anonymous {
			return &GetPostsResponse{Posts: []PostView{}}, nil
		}
		communities[id] = c
		q.CommunityIDs = []int64{id}
		q.FeaturedFirst = r.CreatorName == ""
	case r.BBSAll && len(r.BBSCommunityNames) > 0:
		for _, name := range r.BBSCommunityNames {
			if id, ok := reg.Lookup(name); ok {
				if c, ok := s.community(id, true); ok && (!skipAnon || !c.Anonymous) {
					communities[c.ID] = c
					q.CommunityIDs = append(q.CommunityIDs, c.ID)
				}
			}
		}
		if len(q.CommunityIDs) == 0 {
			return &GetPostsResponse{Posts: []PostView{}}, nil
		}
	default:
		// Every community that may be served.
		for _, c := range reg.List() {
			if c, ok := s.community(c.ID, false); ok && (!skipAnon || !c.Anonymous) {
				communities[c.ID] = c
				q.CommunityIDs = append(q.CommunityIDs, c.ID)
			}
		}
		if len(q.CommunityIDs) == 0 {
			return &GetPostsResponse{Posts: []PostView{}}, nil
		}
	}

	posts, err := s.Storage.QueryPosts(q)
	if err != nil {
		return nil, err
	}
	resp := &GetPostsResponse{Posts: make([]PostView, 0, len(posts))}
	for _, p := range posts {
		if skipAnon && p.Filemode&model.FileAnonymous != 0 {
			continue
		}
		resp.Posts = append(resp.Posts, s.postView(p, communities[p.CommunityID], false))
	}
	return resp, nil
}

// BBSGetPosts fetches posts with their bodies by ID (at most maxPostLimit),
// skipping missing ones and, without bbs_all, hidden communities.
type BBSGetPosts struct {
	IDs    []int64 `json:"ids"`
	BBSAll bool    `json:"bbs_all,omitempty"` // as in GetPosts
}

func (s *Service) BBSGetPosts(r BBSGetPosts) (*GetPostsResponse, error) {
	n := min(len(r.IDs), maxPostLimit)
	resp := &GetPostsResponse{Posts: make([]PostView, 0, n)}
	for _, id := range r.IDs[:n] {
		if id <= 0 {
			continue
		}
		p, c, err := s.post(id, r.BBSAll)
		if err != nil {
			continue
		}
		resp.Posts = append(resp.Posts, s.postView(p, c, true))
	}
	return resp, nil
}

// GetPost is Lemmy's GetPost (GET /api/v3/post).
type GetPost struct {
	ID        int64 `json:"id,omitempty"`
	CommentID int64 `json:"comment_id,omitempty"`
	BBSAll    bool  `json:"bbs_all,omitempty"` // as in GetPosts
}

// GetPostResponse is Lemmy's GetPostResponse (without community_view and
// moderators yet).
type GetPostResponse struct {
	PostView   PostView   `json:"post_view"`
	CrossPosts []PostView `json:"cross_posts"`
}

func (s *Service) GetPost(r GetPost) (*GetPostResponse, error) {
	id := r.ID
	if id == 0 && r.CommentID != 0 {
		cm, err := s.Storage.GetComment(uint64(r.CommentID))
		if err != nil {
			return nil, ErrCouldntFindPost
		}
		id = int64(cm.PostID)
	}
	p, c, err := s.post(id, r.BBSAll)
	if err != nil {
		return nil, err
	}
	return &GetPostResponse{PostView: s.postView(p, c, true), CrossPosts: []PostView{}}, nil
}

// GetComments is Lemmy's GetComments (GET /api/v3/comment/list). PTT
// comments are listed by floor (Old, the default) or newest first (New),
// or across posts by creator_name (New, the default, or Old).
type GetComments struct {
	PostID            int64    `json:"post_id,omitempty"`
	CommunityID       int64    `json:"community_id,omitempty"`
	CommunityName     string   `json:"community_name,omitempty"`
	CreatorName       string   `json:"creator_name,omitempty"`
	Sort              string   `json:"sort,omitempty"`
	Page              int      `json:"page,omitempty"`
	Limit             int      `json:"limit,omitempty"`
	BBSAll            bool     `json:"bbs_all,omitempty"` // as in GetPosts
	BBSCommunityNames []string `json:"bbs_community_names,omitempty"`
	BBSSince          int64    `json:"bbs_since,omitempty"`
	ViewerPersonID    int64    `json:"viewer_person_id,omitempty"`
}

// GetCommentsResponse is Lemmy's GetCommentsResponse.
type GetCommentsResponse struct {
	Comments []CommentView `json:"comments"`
}

func (s *Service) GetComments(r GetComments) (*GetCommentsResponse, error) {
	if r.PostID == 0 {
		return s.getPersonComments(r)
	}
	p, c, err := s.post(r.PostID, r.BBSAll)
	if err != nil {
		return nil, err
	}
	offset, limit := pageOffset(r.Page, r.Limit, maxCommentLimit)
	var comments []*model.Comment
	switch r.Sort {
	case "", "Old":
		comments, err = s.Storage.GetComments(p.ID, uint32(offset+1), uint32(limit))
	case "New":
		// Floors offset+1.. counted from the last one.
		total, cerr := s.Storage.GetCommentCount(p.ID)
		if cerr != nil {
			return nil, cerr
		}
		last := total - offset
		first := max(last-limit+1, 1)
		if last >= 1 {
			comments, err = s.Storage.GetComments(p.ID, uint32(first), uint32(last-first+1))
		}
		for i, j := 0, len(comments)-1; i < j; i, j = i+1, j-1 {
			comments[i], comments[j] = comments[j], comments[i]
		}
	default:
		return nil, ErrInvalidSort
	}
	if err != nil {
		return nil, err
	}
	pv := s.postView(p, c, false)
	cids := make([]uint64, len(comments))
	for i, cm := range comments {
		cids[i] = cm.ID
	}
	votesMap, _ := s.Storage.GetCommentVotes(cids, model.PersonID(r.ViewerPersonID))
	resp := &GetCommentsResponse{Comments: make([]CommentView, 0, len(comments))}
	for _, cm := range comments {
		resp.Comments = append(resp.Comments, s.commentView(cm, pv, c, votesMap[cm.ID]))
	}
	return resp, nil
}

func (s *Service) getPersonComments(r GetComments) (*GetCommentsResponse, error) {
	if r.CreatorName == "" {
		return &GetCommentsResponse{Comments: []CommentView{}}, nil
	}
	var sortType storage.PostSort
	switch r.Sort {
	case "", "New":
		sortType = storage.SortNew
	case "Old":
		sortType = storage.SortOld
	default:
		return nil, ErrInvalidSort
	}
	reg := s.Storage.Communities()
	communities := map[int64]model.Community{}
	var commIDs []int64
	switch {
	case r.CommunityID != 0 || r.CommunityName != "":
		id := r.CommunityID
		if id == 0 {
			var ok bool
			if id, ok = reg.Lookup(r.CommunityName); !ok {
				return nil, ErrCouldntFindCommun
			}
		}
		c, ok := s.community(id, r.BBSAll)
		if !ok {
			return nil, ErrCouldntFindCommun
		}
		if c.Anonymous {
			return &GetCommentsResponse{Comments: []CommentView{}}, nil
		}
		communities[id] = c
		commIDs = []int64{id}
	case r.BBSAll && len(r.BBSCommunityNames) > 0:
		for _, name := range r.BBSCommunityNames {
			if id, ok := reg.Lookup(name); ok {
				if c, ok := s.community(id, true); ok && !c.Anonymous {
					communities[c.ID] = c
					commIDs = append(commIDs, c.ID)
				}
			}
		}
	default:
		for _, c := range reg.List() {
			if c, ok := s.community(c.ID, false); ok && !c.Anonymous {
				communities[c.ID] = c
				commIDs = append(commIDs, c.ID)
			}
		}
	}
	if len(commIDs) == 0 {
		return &GetCommentsResponse{Comments: []CommentView{}}, nil
	}
	offset, limit := pageOffset(r.Page, r.Limit, maxPostLimit)
	hits, err := s.Storage.SearchComments(storage.CommentSearch{
		CommunityIDs: commIDs,
		CreatorName:  r.CreatorName,
		Since:        r.BBSSince,
		Sort:         sortType,
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		return nil, err
	}
	posts := map[uint64]*model.Post{}
	var kept []*storage.CommentSearchHit
	var cids []uint64
	for _, h := range hits {
		p, ok := posts[h.Comment.PostID]
		if !ok {
			p, _ = s.Storage.GetPostMeta(h.Comment.PostID)
			posts[h.Comment.PostID] = p
		}
		if p == nil || p.Hidden || p.DeletedOrRemoved() || p.Filemode&model.FileAnonymous != 0 {
			continue
		}
		if _, ok := communities[p.CommunityID]; !ok {
			continue
		}
		kept = append(kept, h)
		cids = append(cids, h.Comment.ID)
	}
	votesMap, _ := s.Storage.GetCommentVotes(cids, model.PersonID(r.ViewerPersonID))
	resp := &GetCommentsResponse{Comments: make([]CommentView, 0, len(kept))}
	for _, h := range kept {
		p := posts[h.Comment.PostID]
		c := communities[p.CommunityID]
		pv := s.postView(p, c, false)
		resp.Comments = append(resp.Comments, s.commentView(h.Comment, pv, c, votesMap[h.Comment.ID]))
	}
	return resp, nil
}

// GetComment is Lemmy's GetComment (GET /api/v3/comment).
type GetComment struct {
	ID             int64 `json:"id"`
	BBSAll         bool  `json:"bbs_all,omitempty"` // as in GetPosts
	ViewerPersonID int64 `json:"viewer_person_id,omitempty"`
}

// CommentResponse is Lemmy's CommentResponse.
type CommentResponse struct {
	CommentView CommentView `json:"comment_view"`
}

func (s *Service) GetComment(r GetComment) (*CommentResponse, error) {
	if r.ID <= 0 {
		return nil, ErrCouldntFindCommen
	}
	cm, err := s.Storage.GetComment(uint64(r.ID))
	if err != nil {
		if errors.Is(err, storage.ErrCommentNotFound) {
			return nil, ErrCouldntFindCommen
		}
		return nil, err
	}
	p, c, err := s.post(int64(cm.PostID), r.BBSAll)
	if err != nil {
		return nil, ErrCouldntFindCommen
	}
	votesMap, _ := s.Storage.GetCommentVotes([]uint64{cm.ID}, model.PersonID(r.ViewerPersonID))
	return &CommentResponse{CommentView: s.commentView(cm, s.postView(p, c, false), c, votesMap[cm.ID])}, nil
}

// ReportCount is Lemmy's GetReportCountResponse of a community. BBS: the
// reports against the rules of the site are apart, as moderators do not get
// them.
type ReportCount struct {
	CommunityID           int64  `json:"community_id"`
	BBSCommunityName      string `json:"bbs_community_name"`
	PostReports           int    `json:"post_reports"`
	CommentReports        int    `json:"comment_reports"`
	BBSSitePostReports    int    `json:"bbs_site_post_reports,omitempty"`
	BBSSiteCommentReports int    `json:"bbs_site_comment_reports,omitempty"`
}

type BBSReportCountsResponse struct {
	Counts []ReportCount `json:"counts"`
}

// BBSCommunityIDsResponse has the IDs of the communities by their names.
type BBSCommunityIDsResponse struct {
	IDs map[string]int64 `json:"ids"`
}

// BBSGetCommunityIDs is for gateways, which list the boards of the BBS
// themselves and need the IDs of all.
func (s *Service) BBSGetCommunityIDs() *BBSCommunityIDsResponse {
	list := s.Storage.Communities().List()
	r := &BBSCommunityIDsResponse{IDs: make(map[string]int64, len(list))}
	for _, c := range list {
		if s.Storage.Communities().Active(c.ID) {
			r.IDs[c.Name] = c.ID
		}
	}
	return r
}

// BBSGetReportCounts is Lemmy's GetReportCount for every community with
// unresolved reports at once, for a gateway to share among its users
// rather than ask for each moderator and board. The caller checks who may
// see them.
func (s *Service) BBSGetReportCounts() (*BBSReportCountsResponse, error) {
	reg := s.Storage.Communities()
	resp := &BBSReportCountsResponse{Counts: []ReportCount{}}
	if reg == nil || reg.Moderation() == nil {
		return resp, nil
	}
	list, err := reg.Moderation().ListOpenReports()
	if err != nil {
		return nil, err
	}
	for _, o := range list {
		if name := reg.Name(o.CommunityID); name != "" {
			resp.Counts = append(resp.Counts, ReportCount{o.CommunityID, name, o.Posts, o.Comments, o.SitePosts, o.SiteComments})
		}
	}
	return resp, nil
}

// PersonAggregates is Lemmy's person_aggregates.
type PersonAggregates struct {
	PersonID     int64 `json:"person_id"`
	PostCount    int   `json:"post_count"`
	CommentCount int   `json:"comment_count"`
}

// GetPersonCounts returns Lemmy's person_aggregates (post_count, comment_count)
// for CreatorName across visible non-anonymous communities.
type GetPersonCounts struct {
	CreatorName       string   `json:"creator_name"`
	BBSSince          int64    `json:"bbs_since,omitempty"`
	BBSAll            bool     `json:"bbs_all,omitempty"`
	BBSCommunityNames []string `json:"bbs_community_names,omitempty"`
}

func (s *Service) GetPersonCounts(r GetPersonCounts) (*PersonAggregates, error) {
	if r.CreatorName == "" {
		return &PersonAggregates{}, nil
	}
	reg := s.Storage.Communities()
	var commIDs []int64
	switch {
	case r.BBSAll && len(r.BBSCommunityNames) > 0:
		for _, name := range r.BBSCommunityNames {
			if id, ok := reg.Lookup(name); ok {
				if c, ok := s.community(id, true); ok && !c.Anonymous {
					commIDs = append(commIDs, c.ID)
				}
			}
		}
	default:
		for _, c := range reg.List() {
			if c, ok := s.community(c.ID, false); ok && !c.Anonymous {
				commIDs = append(commIDs, c.ID)
			}
		}
	}
	if len(commIDs) == 0 {
		return &PersonAggregates{}, nil
	}
	postCount, err := s.Storage.CountPostsQuery(storage.PostQuery{
		CommunityIDs:     commIDs,
		CreatorName:      r.CreatorName,
		Since:            r.BBSSince,
		ExcludeAnonymous: true,
	})
	if err != nil {
		return nil, err
	}
	commentCount, err := s.Storage.CountCommentsQuery(storage.CommentSearch{
		CommunityIDs: commIDs,
		CreatorName:  r.CreatorName,
		Since:        r.BBSSince,
	})
	if err != nil {
		return nil, err
	}
	return &PersonAggregates{
		PostCount:    postCount,
		CommentCount: commentCount,
	}, nil
}

// CreateCommentLike is Lemmy's CreateCommentLike (POST /api/v3/comment/like).
type CreateCommentLike struct {
	CommentID int64 `json:"comment_id"`
	PersonID  int64 `json:"person_id"`
	Score     int   `json:"score"`
	BBSAll    bool  `json:"bbs_all,omitempty"`
}

func (s *Service) CreateCommentLike(r CreateCommentLike) (*CommentResponse, error) {
	if r.CommentID <= 0 || r.PersonID <= 0 || r.Score < -1 || r.Score > 1 {
		return nil, ErrBadRequest
	}
	cm, err := s.Storage.GetComment(uint64(r.CommentID))
	if err != nil {
		if errors.Is(err, storage.ErrCommentNotFound) {
			return nil, ErrCouldntFindCommen
		}
		return nil, err
	}
	p, c, err := s.post(int64(cm.PostID), r.BBSAll)
	if err != nil {
		return nil, ErrCouldntFindCommen
	}
	up, down, err := s.Storage.VoteComment(cm.ID, model.PersonID(r.PersonID), model.VoteType(r.Score), time.Now().Unix())
	if err != nil {
		return nil, err
	}
	var mv *int
	if r.Score != 0 {
		v := r.Score
		mv = &v
	}
	votes := model.CommentVoteCounts{Upvotes: up, Downvotes: down, MyVote: mv}
	return &CommentResponse{CommentView: s.commentView(cm, s.postView(p, c, false), c, votes)}, nil
}

// FollowCommunity is Lemmy's FollowCommunity (POST /api/v3/community/follow).
type FollowCommunity struct {
	PersonID      int64  `json:"person_id"`
	CommunityID   int64  `json:"community_id,omitempty"`
	CommunityName string `json:"community_name,omitempty"`
	Follow        bool   `json:"follow"`
	BBSAll        bool   `json:"bbs_all,omitempty"`
}

type CommunityResponse struct {
	Community  Community `json:"community"`
	Subscribed string    `json:"subscribed"`
}

func (s *Service) FollowCommunity(r FollowCommunity) (*CommunityResponse, error) {
	if r.PersonID <= 0 {
		return nil, ErrBadRequest
	}
	reg := s.Storage.Communities()
	id := r.CommunityID
	if id == 0 && r.CommunityName != "" {
		id, _ = reg.Lookup(r.CommunityName)
	}
	c, ok := s.community(id, r.BBSAll)
	if !ok {
		return nil, ErrCouldntFindCommun
	}
	if err := reg.Follow(r.PersonID, id, r.Follow, time.Now().Unix()); err != nil {
		return nil, err
	}
	sub := "NotSubscribed"
	if r.Follow {
		sub = "Subscribed"
	}
	return &CommunityResponse{Community: s.communityView(c), Subscribed: sub}, nil
}

type GetFollowedCommunities struct {
	PersonID int64 `json:"person_id"`
	BBSAll   bool  `json:"bbs_all,omitempty"`
}

type GetFollowedCommunitiesResponse struct {
	Communities []Community `json:"communities"`
}

func (s *Service) GetFollowedCommunities(r GetFollowedCommunities) (*GetFollowedCommunitiesResponse, error) {
	if r.PersonID <= 0 {
		return &GetFollowedCommunitiesResponse{Communities: []Community{}}, nil
	}
	reg := s.Storage.Communities()
	ids, err := reg.ListFollows(r.PersonID)
	if err != nil {
		return nil, err
	}
	out := make([]Community, 0, len(ids))
	for _, id := range ids {
		if c, ok := s.community(id, r.BBSAll); ok {
			out = append(out, s.communityView(c))
		}
	}
	return &GetFollowedCommunitiesResponse{Communities: out}, nil
}
