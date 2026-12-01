// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"pttbbs/nest/storage"
)

// SearchPostsRequest is the JSON of SEARCH_POSTS, named after Lemmy's
// Search (type_ Posts). creator_name stands for Lemmy's creator_id, as
// admins know people by name; the bbs_ fields are not in Lemmy.
type SearchPostsRequest struct {
	Q             string `json:"q,omitempty"`
	CommunityName string `json:"community_name,omitempty"`
	CreatorName   string `json:"creator_name,omitempty"`
	TitleOnly     bool   `json:"title_only,omitempty"`
	Sort          string `json:"sort,omitempty"` // New (default), Old, TopAll, MostComments
	Page          int    `json:"page,omitempty"` // from 1
	Limit         int    `json:"limit,omitempty"`
	Since         int64  `json:"bbs_since,omitempty"` // published >= (Unix time)
	Until         int64  `json:"bbs_until,omitempty"` // published <
	ShowRemoved   bool   `json:"bbs_show_removed,omitempty"`
	Regexp        string `json:"bbs_regexp,omitempty"` // on the title or the body
}

const (
	searchDefaultLimit = 50
	searchMaxLimit     = 10000
	sqlDefaultLimit    = 1000
	sqlMaxLimit        = 100000
	sqlTimeout         = 2 * time.Minute
)

// readPayload reads the n bytes after the command line.
func readPayload(reader *bufio.Reader, arg string, max int) ([]byte, error) {
	n, err := strconv.Atoi(arg)
	if err != nil || n < 0 || n > max {
		return nil, fmt.Errorf("invalid length: %s", arg)
	}
	buf := make([]byte, n)
	_, err = io.ReadFull(reader, buf)
	return buf, err
}

// oneLine keeps a field of a TSV line on its line and column.
func oneLine(s string) string {
	return strings.NewReplacer("\\", "\\\\", "\t", "\\t", "\n", "\\n", "\r", "\\r").Replace(s)
}

// SEARCH_POSTS <json_bytes>\n<json of SearchPostsRequest>
// Replies OK <count>\n then a line per post:
// id community post_file creator published state score comments title
// (tab separated; state is -, deleted or removed).
func (s *Server) handleSearchPosts(conn net.Conn, reader *bufio.Reader, parts []string) {
	if len(parts) < 2 {
		conn.Write([]byte("ERR invalid arguments for SEARCH_POSTS\n"))
		return
	}
	payload, err := readPayload(reader, parts[1], 1<<16)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	var r SearchPostsRequest
	if err := json.Unmarshal(payload, &r); err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR invalid json: %v\n", err)))
		return
	}
	q := storage.PostSearch{
		PostQuery: storage.PostQuery{
			CreatorName: r.CreatorName,
			Since:       r.Since,
			Until:       r.Until,
			ShowRemoved: r.ShowRemoved,
			Sort:        storage.PostSort(r.Sort),
		},
		Keyword:   r.Q,
		TitleOnly: r.TitleOnly,
	}
	if r.CommunityName != "" {
		id, ok := s.storage.Communities().Lookup(r.CommunityName)
		if !ok {
			conn.Write([]byte("ERR couldnt_find_community\n"))
			return
		}
		q.CommunityIDs = []int64{id}
	}
	if r.Regexp != "" {
		if q.Pattern, err = regexp.Compile(r.Regexp); err != nil {
			conn.Write([]byte(fmt.Sprintf("ERR invalid regexp: %v\n", err)))
			return
		}
	}
	q.Limit = r.Limit
	if q.Limit <= 0 {
		q.Limit = searchDefaultLimit
	}
	q.Limit = min(q.Limit, searchMaxLimit)
	q.Offset = (max(r.Page, 1) - 1) * q.Limit

	posts, err := s.storage.SearchPosts(q)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "OK %d\n", len(posts))
	for _, p := range posts {
		state := "-"
		if p.Removed {
			state = "removed"
		} else if p.Deleted {
			state = "deleted"
		}
		fmt.Fprintf(&buf, "%d\t%s\t%s\t%s\t%d\t%s\t%d\t%d\t%s\n",
			p.ID, p.Community, p.PostFile, oneLine(p.CreatorName), p.CreatedAt,
			state, p.NetScore(), p.NumComments, oneLine(p.Title))
	}
	conn.Write(buf.Bytes())
}

// SearchCommentsRequest is the JSON of SEARCH_COMMENTS, named after Lemmy's
// Search (type_ Comments); bbs_ fields are BBS admin extensions.
type SearchCommentsRequest struct {
	Q             string `json:"q,omitempty"`
	CommunityName string `json:"community_name,omitempty"`
	CreatorName   string `json:"creator_name,omitempty"`
	Sort          string `json:"sort,omitempty"` // New (default), Old
	Page          int    `json:"page,omitempty"` // from 1
	Limit         int    `json:"limit,omitempty"`
	Since         int64  `json:"bbs_since,omitempty"`
	Until         int64  `json:"bbs_until,omitempty"`
	ShowRemoved   bool   `json:"bbs_show_removed,omitempty"`
	History       bool   `json:"bbs_history,omitempty"`
	Regexp        string `json:"bbs_regexp,omitempty"`
}

// SEARCH_COMMENTS <json_bytes>\n<json of SearchCommentsRequest>
// Replies OK <count>\n then a line per hit:
// id community post_file floor creator created_at state ip rev content
// (tab separated; state is -, deleted or removed; rev is 0 or history revision).
func (s *Server) handleSearchComments(conn net.Conn, reader *bufio.Reader, parts []string) {
	if len(parts) < 2 {
		conn.Write([]byte("ERR invalid arguments for SEARCH_COMMENTS\n"))
		return
	}
	payload, err := readPayload(reader, parts[1], 1<<16)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	var r SearchCommentsRequest
	if err := json.Unmarshal(payload, &r); err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR invalid json: %v\n", err)))
		return
	}
	q := storage.CommentSearch{
		CreatorName: r.CreatorName,
		Since:       r.Since,
		Until:       r.Until,
		ShowRemoved: r.ShowRemoved,
		History:     r.History,
		Keyword:     r.Q,
		Sort:        storage.PostSort(r.Sort),
	}
	if r.CommunityName != "" {
		id, ok := s.storage.Communities().Lookup(r.CommunityName)
		if !ok {
			conn.Write([]byte("ERR couldnt_find_community\n"))
			return
		}
		q.CommunityIDs = []int64{id}
	}
	if r.Regexp != "" {
		if q.Pattern, err = regexp.Compile(r.Regexp); err != nil {
			conn.Write([]byte(fmt.Sprintf("ERR invalid regexp: %v\n", err)))
			return
		}
	}
	q.Limit = r.Limit
	if q.Limit <= 0 {
		q.Limit = searchDefaultLimit
	}
	q.Limit = min(q.Limit, searchMaxLimit)
	q.Offset = (max(r.Page, 1) - 1) * q.Limit

	hits, err := s.storage.SearchComments(q)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "OK %d\n", len(hits))
	for _, h := range hits {
		c := h.Comment
		state := "-"
		if c.Removed {
			state = "removed"
		} else if c.Deleted {
			state = "deleted"
		}
		ip := c.IP
		if ip == "" {
			ip = "-"
		}
		fmt.Fprintf(&buf, "%d\t%s\t%s\t%d\t%s\t%d\t%s\t%s\t%d\t%s\n",
			c.ID, h.Community, h.PostFile, c.Sequence, oneLine(c.CreatorName),
			c.CreatedAt, state, oneLine(ip), h.Revision, oneLine(c.Content))
	}
	conn.Write(buf.Bytes())
}

// REINDEX_COMMENTS [since_unix]
// Backfills the 't' time secondary index in comments.pebble.
// Replies OK <scanned> <indexed>\n.
func (s *Server) handleReindexComments(conn net.Conn, parts []string) {
	var since int64
	if len(parts) >= 2 && parts[1] != "" {
		v, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || v < 0 {
			conn.Write([]byte("ERR invalid since timestamp\n"))
			return
		}
		since = v
	}
	scanned, indexed, err := s.storage.ReindexComments(since)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	conn.Write([]byte(fmt.Sprintf("OK %d %d\n", scanned, indexed)))
}

// QUERY_SQL <limit> <query_bytes>\n<query>
// A read-only query on meta.sqlite3 of every engine, communities.db
// attached as "c" (see storage.QuerySQL). Replies
// OK <columns> <rows> <truncated:0|1>\n, a line of column names, then a
// line per row (tab separated; tabs and line breaks escaped).
func (s *Server) handleQuerySQL(conn net.Conn, reader *bufio.Reader, parts []string) {
	if len(parts) < 3 {
		conn.Write([]byte("ERR invalid arguments for QUERY_SQL\n"))
		return
	}
	limit, err := strconv.Atoi(parts[1])
	if err != nil || limit <= 0 {
		limit = sqlDefaultLimit
	}
	limit = min(limit, sqlMaxLimit)
	query, err := readPayload(reader, parts[2], 1<<16)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), sqlTimeout)
	defer cancel()
	res, err := s.storage.QuerySQL(ctx, string(query), limit)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %s\n", oneLine(err.Error()))))
		return
	}
	var buf bytes.Buffer
	truncated := 0
	if res.Truncated {
		truncated = 1
	}
	fmt.Fprintf(&buf, "OK %d %d %d\n", len(res.Columns), len(res.Rows), truncated)
	writeRow := func(row []string) {
		for i, v := range row {
			if i > 0 {
				buf.WriteByte('\t')
			}
			buf.WriteString(oneLine(v))
		}
		buf.WriteByte('\n')
	}
	writeRow(res.Columns)
	for _, row := range res.Rows {
		writeRow(row)
	}
	conn.Write(buf.Bytes())
}
