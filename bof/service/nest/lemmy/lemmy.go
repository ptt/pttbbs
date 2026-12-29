// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package lemmy is what nest.svc answers readers with: the endpoints of
// Lemmy's API (v3) that list posts and comments, on nest.svc's storage. It
// gives protocol.PostView and the like, from which a gateway makes Lemmy's
// views; errors are Lemmy's names (such as couldnt_find_post).
//
// It does not know who asks, so it only serves what every visitor of the BBS
// may read: communities that are hidden (BRD_HIDE) or need a permission to
// read are treated as not existing, and so are their posts and comments;
// unless the request says bbs_all, for a gateway that checks BoF's rules for
// its user itself.
package lemmy

import (
	"errors"
	"strings"
	"time"

	"bof/lib/flags"
	"bof/lib/svctext"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

// Error is a Lemmy error name, such as couldnt_find_post.
type Error string

func (e Error) Error() string { return string(e) }

const (
	ErrCouldntFindPost   Error = "couldnt_find_post"
	ErrCouldntFindCommun Error = "couldnt_find_community"
	ErrCouldntFindCommen Error = "couldnt_find_comment"
	ErrInvalidSort       Error = "invalid_default_post_listing_type"
	ErrBadRequest        Error = "invalid_body_field"
	ErrLocked            Error = "locked" // or archived
)

// Lemmy limits listings to 50 items; BBS comments come in thousands.
const (
	maxPostLimit    = 50
	maxCommentLimit = 1000
)

// Service serves the API from a storage.
type Service struct {
	Storage storage.Storage
	Users   model.UserResolver // optional: active user lookup for CreatorName queries
}

// updated is t, or 0 if it is not after published.
func updated(t, published int64) int64 {
	if t == published {
		return 0
	}
	return t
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

// creator is who is shown as the creator of a post or a comment. On anonymous
// boards only the shown name is known. PersonID 0 (non-anonymous) means no
// existing account: return id 0 and deleted=true without touching person.svc.
func (s *Service) creator(key model.PersonID, name string, anonymous bool) protocol.Creator {
	if !anonymous && key == 0 {
		return protocol.Creator{CreatorID: 0, Creator: strings.TrimSpace(model.ServiceName(name)), Deleted: true}
	}
	reg := s.Storage.Communities()
	var p model.Person
	var err error
	if anonymous {
		p, err = reg.AnonymousPerson(name)
	} else {
		p, err = reg.Person(key, name)
	}
	if err != nil {
		return protocol.Creator{Creator: name}
	}
	return protocol.Creator{
		CreatorID: p.ID, Creator: p.Name, DisplayName: p.DisplayName,
		Anonymous: anonymous || p.Anonymous, Deleted: p.Deleted,
	}
}

// activeCreator returns the active account's PersonID and firstlogin for name,
// or (0, 0) if no live account holds name.
func (s *Service) activeCreator(name string) (model.PersonID, int64) {
	if s.Users == nil || name == "" {
		return 0, 0
	}
	if id, firstlogin, ok := s.Users.LookupUserid(name); ok && id != 0 {
		return model.PersonOf(id), int64(firstlogin)
	}
	return 0, 0
}

func (s *Service) postView(p *model.Post, c model.Community, withBody bool) protocol.PostView {
	v := protocol.PostView{
		ID: int64(p.ID), File: p.PostFile, CommunityID: c.ID, Community: c.Name,
		Creator: s.creator(p.CreatorID, p.CreatorName, c.Anonymous),
		Name:    svctext.Visible(p.Title), ParentID: int64(p.ParentID),
		PublishedAt: p.CreatedAt, UpdatedAt: updated(p.Modified, p.CreatedAt), NewestCommentAt: p.LastCommentAt,
		Removed: p.Removed, Deleted: p.Deleted, Hidden: p.Hidden, Locked: p.Locked() || p.Archived(),
		FeaturedCommunity: p.Filemode&flags.PostFeatured != 0,
		Marked:            p.Filemode&flags.PostBBSMarked != 0,
		Solved:            p.Filemode&flags.PostSolved != 0,
		Upvotes:           p.Upvotes, Downvotes: p.Downvotes, Comments: p.NumComments,
	}
	if p.Archived() {
		v.ArchivedAt = p.ArchivedAt
	}
	if p.BodyFormat != model.BodyFormatBBS {
		v.BodyFormat = p.BodyFormat.Name()
	}
	if withBody && !p.Hidden && !p.DeletedOrRemoved() {
		body := svctext.Visible(p.Content)
		v.Body = &body
		v.RenderHeaders, v.HeaderNickname = p.RenderHeaders, svctext.Visible(p.HeaderNickname)
	}
	return v
}

func (s *Service) commentView(cm *model.Comment, c model.Community, votes model.CommentVoteCounts) protocol.CommentView {
	v := protocol.CommentView{
		ID: int64(cm.ID), Floor: cm.Sequence, Creator: s.creator(cm.CreatorID, cm.CreatorName, c.Anonymous),
		Type: int(cm.LegacyType), PublishedAt: cm.CreatedAt, UpdatedAt: updated(cm.ModifiedAt, cm.CreatedAt),
		Removed: cm.Removed, Deleted: cm.Deleted,
		Upvotes: votes.Upvotes, Downvotes: votes.Downvotes, MyVote: votes.MyVote,
	}
	if !cm.DeletedOrRemoved() {
		v.Content = svctext.Visible(cm.Content)
	}
	return v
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

// Lemmy's Scaled lists the newest posts instead: it needs what nest.svc does
// not keep.
var postSorts = map[string]storage.PostSort{
	"": storage.SortNew, "New": storage.SortNew, "Old": storage.SortOld,
	"TopAll": storage.SortTopAll, "TopHour": storage.SortTopAll,
	"TopSixHour": storage.SortTopAll, "TopTwelveHour": storage.SortTopAll,
	"TopDay": storage.SortTopAll, "TopWeek": storage.SortTopAll,
	"TopMonth": storage.SortTopAll, "TopThreeMonths": storage.SortTopAll,
	"TopSixMonths": storage.SortTopAll, "TopNineMonths": storage.SortTopAll,
	"TopYear": storage.SortTopAll, "MostComments": storage.SortMostComments,
	"Active": storage.SortActive, "Hot": storage.SortHot, "Scaled": storage.SortNew,
	"NewComments": storage.SortActive, "BBSEngaged": storage.SortBBSEngaged,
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

func (s *Service) GetPosts(r protocol.GetPosts) ([]protocol.PostView, error) {
	sortType, ok := postSorts[r.Sort]
	if !ok {
		return nil, ErrInvalidSort
	}
	offset, limit := pageOffset(r.Page, r.Limit, maxPostLimit)
	q := storage.PostQuery{Sort: sortType, Limit: limit, Offset: offset, Now: time.Now().Unix()}
	// Limit Hot/Active/Top<window> rankings to their time windows so old
	// archived posts stay accessible via New/Old/GetPost without scanning history.
	if w, ok := sortWindows[r.Sort]; ok {
		q.Since = time.Now().Add(-w).Unix()
	}
	if w, ok := bbsWindows[r.Window]; ok {
		q.Since = time.Now().Add(-w).Unix()
	}
	if r.Since > q.Since {
		q.Since = r.Since
	}
	q.CreatorName = r.CreatorName
	if r.CreatorName != "" {
		q.CreatorID, _ = s.activeCreator(r.CreatorName)
	}
	q.Archived = r.CreatorName != ""
	q.NewIDOnly = r.NewIDOnly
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
		c, ok := s.community(id, r.All)
		if !ok {
			return nil, ErrCouldntFindCommun
		}
		if skipAnon && c.Anonymous {
			return nil, nil
		}
		communities[id] = c
		q.CommunityIDs = []int64{id}
		q.FeaturedFirst = r.CreatorName == ""
		if r.ArchiveYear > 0 {
			q.FeaturedFirst, q.ArchiveYear = false, r.ArchiveYear
		}
	case r.All && len(r.CommunityNames) > 0:
		for _, name := range r.CommunityNames {
			if id, ok := reg.Lookup(name); ok {
				if c, ok := s.community(id, true); ok && (!skipAnon || !c.Anonymous) {
					communities[c.ID] = c
					q.CommunityIDs = append(q.CommunityIDs, c.ID)
				}
			}
		}
		if len(q.CommunityIDs) == 0 {
			return nil, nil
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
			return nil, nil
		}
	}

	posts, err := s.Storage.QueryPosts(q)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.PostView, 0, len(posts))
	for _, p := range posts {
		out = append(out, s.postView(p, communities[p.CommunityID], false))
	}
	return out, nil
}

// BBSGetPosts gives posts with their bodies by ID (at most maxPostLimit),
// without those it may not serve.
func (s *Service) BBSGetPosts(ids []int64, all bool) []protocol.PostView {
	var out []protocol.PostView
	for _, id := range ids[:min(len(ids), maxPostLimit)] {
		if p, c, err := s.post(id, all); err == nil {
			out = append(out, s.postView(p, c, true))
		}
	}
	return out
}

func (s *Service) GetPost(r protocol.GetPost) (protocol.PostView, error) {
	id := r.ID
	if id == 0 && r.CommentID != 0 {
		cm, err := s.Storage.GetComment(uint64(r.CommentID))
		if err != nil {
			return protocol.PostView{}, ErrCouldntFindPost
		}
		id = int64(cm.PostID)
	}
	p, c, err := s.post(id, r.All)
	if err != nil {
		return protocol.PostView{}, err
	}
	return s.postView(p, c, true), nil
}

// GetComments gives comments, and if they are of a person (not of a post),
// their posts, once each.
func (s *Service) GetComments(r protocol.GetComments) ([]protocol.CommentView, []protocol.PostView, error) {
	if r.PostID == 0 {
		return s.getPersonComments(r)
	}
	p, c, err := s.post(r.PostID, r.All)
	if err != nil {
		return nil, nil, err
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
			return nil, nil, cerr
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
		return nil, nil, ErrInvalidSort
	}
	if err != nil {
		return nil, nil, err
	}
	cids := make([]uint64, len(comments))
	for i, cm := range comments {
		cids[i] = cm.ID
	}
	votes, _ := s.Storage.GetCommentVotes(cids, model.PersonID(r.ViewerPersonID))
	out := make([]protocol.CommentView, 0, len(comments))
	for _, cm := range comments {
		out = append(out, s.commentView(cm, c, votes[cm.ID]))
	}
	return out, nil, nil
}

func (s *Service) getPersonComments(r protocol.GetComments) ([]protocol.CommentView, []protocol.PostView, error) {
	if r.CreatorName == "" {
		return nil, nil, nil
	}
	var sortType storage.PostSort
	switch r.Sort {
	case "", "New":
		sortType = storage.SortNew
	case "Old":
		sortType = storage.SortOld
	default:
		return nil, nil, ErrInvalidSort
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
				return nil, nil, ErrCouldntFindCommun
			}
		}
		c, ok := s.community(id, r.All)
		if !ok {
			return nil, nil, ErrCouldntFindCommun
		}
		if c.Anonymous {
			return nil, nil, nil
		}
		communities[id] = c
		commIDs = []int64{id}
	case r.All && len(r.CommunityNames) > 0:
		for _, name := range r.CommunityNames {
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
		return nil, nil, nil
	}
	offset, limit := pageOffset(r.Page, r.Limit, maxPostLimit)
	pid, firstlogin := s.activeCreator(r.CreatorName)
	hits, err := s.Storage.SearchComments(storage.CommentSearch{
		CommunityIDs: commIDs,
		CreatorName:  r.CreatorName,
		CreatorID:    pid,
		Since:        max(r.Since, firstlogin),
		Sort:         sortType,
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		return nil, nil, err
	}
	posts := map[uint64]*model.Post{}
	var kept []*model.Comment
	var cids []uint64
	var views []protocol.PostView
	for _, h := range hits {
		p, seen := posts[h.Comment.PostID]
		if !seen {
			p, _ = s.Storage.GetPostMeta(h.Comment.PostID)
			if p != nil && (p.Hidden || p.DeletedOrRemoved()) {
				p = nil
			}
			if p != nil {
				if c, ok := communities[p.CommunityID]; ok {
					views = append(views, s.postView(p, c, false))
				} else {
					p = nil
				}
			}
			posts[h.Comment.PostID] = p
		}
		if p != nil {
			kept = append(kept, h.Comment)
			cids = append(cids, h.Comment.ID)
		}
	}
	votes, _ := s.Storage.GetCommentVotes(cids, model.PersonID(r.ViewerPersonID))
	out := make([]protocol.CommentView, 0, len(kept))
	for _, cm := range kept {
		out = append(out, s.commentView(cm, communities[posts[cm.PostID].CommunityID], votes[cm.ID]))
	}
	return out, views, nil
}

// comment is a comment with its community, if it may be served.
func (s *Service) comment(id int64, all bool) (*model.Comment, model.Community, error) {
	if id <= 0 {
		return nil, model.Community{}, ErrCouldntFindCommen
	}
	cm, err := s.Storage.GetComment(uint64(id))
	if err != nil && !errors.Is(err, storage.ErrCommentNotFound) {
		return nil, model.Community{}, err
	}
	if err != nil {
		return nil, model.Community{}, ErrCouldntFindCommen
	}
	_, c, err := s.post(int64(cm.PostID), all)
	if err != nil {
		return nil, model.Community{}, ErrCouldntFindCommen
	}
	return cm, c, nil
}

func (s *Service) GetComment(r protocol.GetComment) (protocol.CommentView, error) {
	cm, c, err := s.comment(r.ID, r.All)
	if err != nil {
		return protocol.CommentView{}, err
	}
	votes, _ := s.Storage.GetCommentVotes([]uint64{cm.ID}, model.PersonID(r.ViewerPersonID))
	return s.commentView(cm, c, votes[cm.ID]), nil
}

func (s *Service) CreateCommentLike(r protocol.CreateCommentLike) (protocol.CommentView, error) {
	if r.CommentID <= 0 || r.PersonID <= 0 || r.Score < -1 || r.Score > 1 {
		return protocol.CommentView{}, ErrBadRequest
	}
	cm, c, err := s.comment(r.CommentID, r.All)
	if err != nil {
		return protocol.CommentView{}, err
	}
	if p, err := s.Storage.GetPostMeta(cm.PostID); err != nil {
		return protocol.CommentView{}, err
	} else if p.Archived() {
		return protocol.CommentView{}, ErrLocked
	}
	up, down, err := s.Storage.VoteComment(cm.ID, model.PersonID(r.PersonID), model.VoteType(r.Score), time.Now().Unix())
	if err != nil {
		return protocol.CommentView{}, err
	}
	votes := model.CommentVoteCounts{Upvotes: up, Downvotes: down}
	if r.Score != 0 {
		votes.MyVote = &r.Score
	}
	return s.commentView(cm, c, votes), nil
}

// BBSGetPostAuthor gives the real author of a post, also of an anonymous one.
func (s *Service) BBSGetPostAuthor(id int64) (protocol.Author, error) {
	if id <= 0 {
		return protocol.Author{}, ErrBadRequest
	}
	p, err := s.Storage.GetPost(uint64(id))
	if err != nil || p == nil {
		return protocol.Author{}, ErrCouldntFindPost
	}
	a := protocol.Author{PostID: id, ShownName: p.CreatorName}
	s.author(&a, p, p.CreatorID)
	return a, nil
}

// BBSGetCommentAuthor is BBSGetPostAuthor of a comment.
func (s *Service) BBSGetCommentAuthor(id int64) (protocol.Author, error) {
	if id <= 0 {
		return protocol.Author{}, ErrBadRequest
	}
	cm, err := s.Storage.GetComment(uint64(id))
	if err != nil || cm == nil {
		return protocol.Author{}, ErrCouldntFindCommen
	}
	a := protocol.Author{CommentID: id, PostID: int64(cm.PostID), ShownName: cm.CreatorName}
	p, _ := s.Storage.GetPost(cm.PostID)
	s.author(&a, p, cm.CreatorID)
	return a, nil
}

func (s *Service) author(a *protocol.Author, p *model.Post, id model.PersonID) {
	reg := s.Storage.Communities()
	a.Creator = a.ShownName
	if p != nil {
		c, ok := reg.Get(p.CommunityID)
		a.Community, a.Anonymous = p.Community, ok && c.Anonymous
	}
	if id != 0 {
		if person, err := reg.Person(id, ""); err == nil {
			a.CreatorID, a.Creator = person.ID, person.Name
		}
	}
}

// BBSGetCommunityIDs gives the active communities, for gateways, which list
// the boards of the BBS themselves.
func (s *Service) BBSGetCommunityIDs() (out []protocol.CommunityRef) {
	for _, c := range s.Storage.Communities().List() {
		if s.Storage.Communities().Active(c.ID) {
			out = append(out, protocol.CommunityRef{c.ID, c.Name})
		}
	}
	return out
}

// BBSGetReportCounts gives every community with unresolved reports at once,
// for a gateway to share among its users rather than ask for each moderator
// and board. The caller checks who may see them.
func (s *Service) BBSGetReportCounts() (out []protocol.ReportCount, _ error) {
	reg := s.Storage.Communities()
	if reg == nil || reg.Moderation() == nil {
		return nil, nil
	}
	list, err := reg.Moderation().ListOpenReports()
	if err != nil {
		return nil, err
	}
	for _, o := range list {
		if name := reg.Name(o.CommunityID); name != "" {
			out = append(out, protocol.ReportCount{o.CommunityID, name, o.Posts, o.Comments, o.SitePosts, o.SiteComments})
		}
	}
	return out, nil
}

// GetPersonCounts counts the posts and the comments of a person since a time
// (Lemmy's person_aggregates), by the indexes: also those hidden, taken down,
// or on anonymous boards.
func (s *Service) GetPersonCounts(name string, since int64) (posts, comments int, err error) {
	if name == "" {
		return 0, 0, nil
	}
	pid, firstlogin := s.activeCreator(name)
	posts, err = s.Storage.CountPostsQuery(storage.PostQuery{CreatorName: name, CreatorID: pid, Since: since, ShowRemoved: true})
	if err == nil {
		comments, err = s.Storage.CountCommentsQuery(storage.CommentSearch{CreatorName: name, CreatorID: pid, Since: max(since, firstlogin), ShowRemoved: true})
	}
	return posts, comments, err
}

// FollowCommunity gives the community.
func (s *Service) FollowCommunity(r protocol.FollowCommunity) (protocol.CommunityRef, error) {
	if r.PersonID <= 0 {
		return protocol.CommunityRef{}, ErrBadRequest
	}
	reg := s.Storage.Communities()
	id := r.CommunityID
	if id == 0 && r.CommunityName != "" {
		id, _ = reg.Lookup(r.CommunityName)
	}
	c, ok := s.community(id, r.All)
	if !ok {
		return protocol.CommunityRef{}, ErrCouldntFindCommun
	}
	return protocol.CommunityRef{c.ID, c.Name}, reg.Follow(r.PersonID, id, r.Follow, time.Now().Unix())
}

func (s *Service) GetFollowedCommunities(person int64, all bool) (out []protocol.CommunityRef, _ error) {
	if person <= 0 {
		return nil, nil
	}
	ids, err := s.Storage.Communities().ListFollows(person)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if c, ok := s.community(id, all); ok {
			out = append(out, protocol.CommunityRef{c.ID, c.Name})
		}
	}
	return out, nil
}
