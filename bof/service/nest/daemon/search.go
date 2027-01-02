// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"regexp"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

const (
	searchDefaultLimit = 50
	searchMaxLimit     = 10000
	sqlDefaultLimit    = 1000
	sqlMaxLimit        = 100000
	sqlTimeout         = 2 * time.Minute
)

// searchScope is what both searches take: the communities, the pattern, and
// the page.
func (s *Server) searchScope(community, pattern string, page, limit int) (ids []int64, re *regexp.Regexp, offset, n int, err error) {
	if community != "" {
		id, ok := s.storage.Communities().Lookup(community)
		if !ok {
			return nil, nil, 0, 0, fail(errCommun, "%s", community)
		}
		ids = []int64{id}
	}
	if pattern != "" {
		if re, err = regexp.Compile(pattern); err != nil {
			return nil, nil, 0, 0, invalid("%v", err)
		}
	}
	if limit <= 0 {
		limit = searchDefaultLimit
	}
	limit = min(limit, searchMaxLimit)
	return ids, re, (max(page, 1) - 1) * limit, limit, nil
}

func (s *Server) searchPosts(q *request) (m svcmsg.Msg, _ error) {
	var r protocol.SearchPosts
	q.Into(&r)
	if err := q.Err(); err != nil {
		return nil, err
	}
	ids, re, offset, limit, err := s.searchScope(r.CommunityName, r.Regexp, r.Page, r.Limit)
	if err != nil {
		return nil, err
	}
	posts, err := s.storage.SearchPosts(storage.PostSearch{
		PostQuery: storage.PostQuery{
			Archived:     true,
			CommunityIDs: ids,
			CreatorName:  r.CreatorName,
			Since:        r.Since,
			Until:        r.Until,
			ShowRemoved:  r.ShowRemoved,
			Sort:         storage.PostSort(r.Sort),
			Offset:       offset,
			Limit:        limit,
		},
		Keyword:   r.Q,
		TitleOnly: r.TitleOnly,
		Pattern:   re,
	})
	if err != nil {
		return nil, err
	}
	for _, p := range posts {
		wire.Add(&m, postRecord(p))
	}
	return m, nil
}

func (s *Server) searchComments(q *request) (m svcmsg.Msg, _ error) {
	var r protocol.SearchComments
	q.Into(&r)
	if err := q.Err(); err != nil {
		return nil, err
	}
	ids, re, offset, limit, err := s.searchScope(r.CommunityName, r.Regexp, r.Page, r.Limit)
	if err != nil {
		return nil, err
	}
	var creator model.PersonID
	if r.CurrentCreator {
		creator = s.currentPerson(r.CreatorName)
	}
	hits, err := s.storage.SearchComments(storage.CommentSearch{
		CommunityIDs: ids,
		CreatorName:  r.CreatorName,
		CreatorID:    creator,
		Since:        r.Since,
		Until:        r.Until,
		ShowRemoved:  r.ShowRemoved,
		History:      r.History,
		Keyword:      r.Q,
		Sort:         storage.PostSort(r.Sort),
		Pattern:      re,
		Offset:       offset,
		Limit:        limit,
	})
	if err != nil {
		return nil, err
	}
	for _, h := range hits {
		c := s.commentRecord(h.Comment)
		c.Content = h.Comment.Content
		c.Community, c.File, c.Revision = h.Community, h.PostFile, h.Revision
		wire.Add(&m, c)
	}
	return m, nil
}

// reindexComments fills the index of comments by time ('t' in
// comments.pebble) from since.
func (s *Server) reindexComments(q *request) (svcmsg.Msg, error) {
	since := q.Int("since")
	if since < 0 {
		q.Bad("since")
	}
	if err := q.Err(); err != nil {
		return nil, err
	}
	scanned, indexed, err := s.storage.ReindexComments(since)
	return fields(err, "scanned", scanned, "indexed", indexed)
}

// querySQL runs a read-only query on meta.sqlite3 of every engine,
// communities.db attached as "c" (storage.QuerySQL). It gives the names as
// column, and the values of all rows one after another as value.
func (s *Server) querySQL(q *request) (svcmsg.Msg, error) {
	limit := int(q.Int("limit"))
	if err := q.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = sqlDefaultLimit
	}
	ctx, cancel := context.WithTimeout(context.Background(), sqlTimeout)
	defer cancel()
	res, err := s.storage.QuerySQL(ctx, q.Raw("query"), min(limit, sqlMaxLimit))
	if err != nil {
		return nil, err
	}
	m := svcmsg.Fields("truncated", res.Truncated, "column", res.Columns)
	for _, row := range res.Rows {
		for _, v := range row {
			m.Add("value", v)
		}
	}
	return m, nil
}
