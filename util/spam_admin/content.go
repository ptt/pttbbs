// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
	"bof/service/mailbox/protocol"
	"bof/service/nest/model"
	nest "bof/service/nest/protocol"
)

const (
	pageSize  = 10000 // the most a search gives
	recent    = 1000  // how far back the titles are looked for
	maxTitles = 10
	titleCols = 60
	operator  = "sysop"
)

// kind is a kind of content: posts, comments or mails.
type kind struct {
	label, unit string
	// find gives a page (from 1) of what q asks for, newest first.
	find func(t *tool, q query, page, limit int) ([]item, error)
	// total counts all a person ever sent, with what is gone already.
	total func(t *tool, a *account) (int, error)
	// remove takes items down and gives how many it did.
	remove func(t *tool, q query, items []item) (int, error)
}

// query is whose content is meant, and which.
type query struct {
	who     *account // nil: anyone
	since   int64    // 0: all
	keyword string
	board   string
}

type item struct {
	title, creator string
	board          string
	post           uint64
	floor          uint32
	at             int64
}

func (t *tool) nest(cmd string, m svcmsg.Msg) (svcmsg.Msg, error) {
	r, err := svcrpc.Call(filepath.Join(t.home, "run", "nest.svc.sock"), 0, cmd, m)
	if err != nil {
		return nil, fmt.Errorf("nest.svc: %w", err)
	}
	return r, nil
}

func (t *tool) mailbox(cmd string, m svcmsg.Msg) (svcmsg.Msg, error) {
	r, err := svcrpc.Call(filepath.Join(t.home, "run", "mailbox.svc.sock"), 0, cmd, m)
	if err != nil {
		return nil, fmt.Errorf("mailbox.svc: %w", err)
	}
	return r, nil
}

// name and from are the person asked for: not what an earlier account of the
// same name sent.
func (q query) name() string {
	if q.who == nil {
		return ""
	}
	return q.who.Name
}

func (q query) from() int64 {
	if q.who != nil {
		return max(q.since, q.who.Published)
	}
	return q.since
}

var postKind = &kind{
	label: "文章", unit: "篇",
	find: func(t *tool, q query, page, limit int) (out []item, _ error) {
		m, err := t.nest(nest.CmdBBSSearchPosts, wire.Msg(nest.SearchPosts{
			Q: q.keyword, CommunityName: q.board, CreatorName: q.name(), Since: q.from(), Page: page, Limit: limit}))
		if err != nil {
			return nil, err
		}
		posts, err := wire.List[nest.Post](m, "post_id")
		for _, p := range posts {
			// Each that names a person names this one.
			id, known := model.PersonID(p.CreatorID).Person()
			it := item{title: p.Name, creator: p.Creator, board: p.Community, post: p.ID, at: p.PublishedAt}
			if q.who != nil && q.who.ID != 0 && known && id != q.who.ID {
				it.post = 0 // counts for the page, but is not wanted
			}
			out = append(out, it)
		}
		return out, err
	},
	total: func(t *tool, a *account) (int, error) { return t.personCount(a, "post_count") },
	remove: func(t *tool, _ query, items []item) (n int, _ error) {
		boards := map[string]bool{}
		var failed error
		for _, it := range items {
			_, err := t.nest(nest.CmdRemovePost, svcmsg.Fields("post_id", it.post, "person_name", operator, "reason", t.reason))
			if err != nil {
				failed = fmt.Errorf("%s 的 #%d: %w", it.board, it.post, err)
				continue
			}
			boards[it.board] = true
			n++
		}
		// The lists (.DIR) still show the titles until then.
		for _, b := range sorted(boards) {
			if _, err := t.nest(nest.CmdBBSSyncDIR, svcmsg.Fields("community_name", b, "full", true)); err != nil {
				failed = fmt.Errorf("更新看板 %s 的列表: %w", b, err)
			}
		}
		return n, failed
	},
}

var commentKind = &kind{
	label: "推文", unit: "則",
	find: func(t *tool, q query, page, limit int) (out []item, _ error) {
		m, err := t.nest(nest.CmdBBSSearchComments, wire.Msg(nest.SearchComments{
			Q: q.keyword, CommunityName: q.board, CreatorName: q.name(), CurrentCreator: q.who != nil,
			Since: q.from(), Page: page, Limit: limit}))
		if err != nil {
			return nil, err
		}
		comments, err := wire.List[nest.Comment](m, "comment_id")
		for _, c := range comments {
			out = append(out, item{title: c.Content, creator: c.Creator, board: c.Community, post: c.PostID, floor: c.Floor, at: c.PublishedAt})
		}
		return out, err
	},
	total: func(t *tool, a *account) (int, error) { return t.personCount(a, "comment_count") },
	remove: func(t *tool, _ query, items []item) (n int, failed error) {
		floors := map[uint64][]string{}
		var posts []uint64
		for _, it := range items {
			if floors[it.post] == nil {
				posts = append(posts, it.post)
			}
			floors[it.post] = append(floors[it.post], fmt.Sprint(it.floor))
		}
		for _, id := range posts {
			m, err := t.nest(nest.CmdBBSRemoveComments, svcmsg.Fields("post_id", id, "bbs_floor", floors[id],
				"person_name", operator, "reason", t.reason))
			if err != nil {
				failed = fmt.Errorf("文章 #%d: %w", id, err)
				continue
			}
			n += int(m.Int("removed"))
		}
		return n, failed
	},
}

var mailKind = &kind{
	label: "信件", unit: "封",
	find: func(t *tool, q query, page, limit int) (out []item, _ error) {
		m, err := t.searchMails(q, page, limit, "")
		if err != nil {
			return nil, err
		}
		mails, err := wire.List[struct {
			ID          uint64 `json:"id"`
			Title       string `json:"name"`
			Creator     string `json:"creator_name"`
			PublishedAt int64  `json:"published_at"`
		}](m, "id")
		for _, v := range mails {
			out = append(out, item{title: v.Title, creator: v.Creator, post: v.ID, at: v.PublishedAt})
		}
		return out, err
	},
	// By the same search: mailbox.svc deletes what it finds.
	remove: func(t *tool, q query, _ []item) (n int, _ error) {
		for {
			m, err := t.searchMails(q, 1, pageSize, operator)
			if err != nil {
				return n, err
			}
			deleted := int(m.Int("deleted"))
			n += deleted
			if deleted == 0 || m.Int("count") < pageSize {
				return n, nil
			}
		}
	},
}

func init() {
	// It looks at mailKind itself.
	mailKind.total = func(t *tool, a *account) (int, error) {
		all, err := mailKind.all(t, query{who: a})
		return len(all), err
	}
}

func (t *tool) searchMails(q query, page, limit int, deleteBy string) (svcmsg.Msg, error) {
	m := svcmsg.Fields("q", q.keyword, "creator_name", q.name(), "bbs_since", q.from(), "page", page, "limit", limit)
	if deleteBy != "" {
		m.Add("bbs_delete_by", deleteBy)
	}
	return t.mailbox(protocol.CmdBBSSearchPrivateMessages, m)
}

func (t *tool) personCount(a *account, field string) (int, error) {
	m, err := t.nest(nest.CmdBBSGetPersonCounts, svcmsg.Fields("creator_name", a.Name))
	return int(m.Int(field)), err
}

// all gives everything q asks for.
func (k *kind) all(t *tool, q query) (out []item, _ error) {
	for page := 1; ; page++ {
		got, err := k.find(t, q, page, pageSize)
		if err != nil {
			return nil, err
		}
		out = append(out, wanted(got)...)
		if len(got) < pageSize {
			return out, nil
		}
	}
}

func wanted(items []item) (out []item) {
	for _, it := range items {
		if it.post != 0 {
			out = append(out, it)
		}
	}
	return out
}

// titles are the last different titles of items (newest first), with how many
// of each there are.
func titles(items []item) []string {
	n := map[string]int{}
	var order []string
	for _, it := range items {
		s := oneLine(it.title)
		if n[s]++; n[s] == 1 {
			order = append(order, s)
		}
	}
	var out []string
	for _, s := range order[:min(len(order), maxTitles)] {
		times := ""
		if n[s] > 1 {
			times = fmt.Sprintf("  (x%d)", n[s])
		}
		if s == "" {
			s = "(沒有標題)"
		}
		out = append(out, s+times)
	}
	if more := len(order) - maxTitles; more > 0 {
		out = append(out, fmt.Sprintf("... 還有 %d 種", more))
	}
	return out
}

// oneLine is s without what moves the cursor, cut to titleCols columns.
func oneLine(s string) string {
	var b strings.Builder
	cols, escape := 0, false
	for _, r := range s {
		switch {
		case escape:
			escape = !(r >= '@' && r <= '~' && r != '[')
			continue
		case r == 0x1b:
			escape = true
			continue
		case r < ' ' || r == 0x7f:
			r = ' '
		}
		w := 1
		if r >= 0x1100 {
			w = 2
		}
		if cols+w > titleCols {
			b.WriteString("…")
			break
		}
		cols += w
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func sorted(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// down tells that a service does not run (e.g. a site without nest.svc),
// rather than refusing something.
func down(err error) bool {
	var e *svcrpc.Error
	return err != nil && !errors.As(err, &e)
}
