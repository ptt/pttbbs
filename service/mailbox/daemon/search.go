// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"regexp"
	"strings"

	"pttbbs/mailbox/store"
)

// SearchMailsRequest is the JSON of BBS_SEARCH_PRIVATE_MESSAGES, shaped
// like nest's SEARCH_POSTS (Lemmy's Search fields, with bbs_ for PTT).
type SearchMailsRequest struct {
	Q         string `json:"q,omitempty"`
	Mailbox   string `json:"bbs_mailbox,omitempty"`
	Creator   string `json:"creator_name,omitempty"`
	TitleOnly bool   `json:"title_only,omitempty"`
	Sort      string `json:"sort,omitempty"` // New (default), Old
	Page      int    `json:"page,omitempty"` // from 1
	Limit     int    `json:"limit,omitempty"`
	Since     int64  `json:"bbs_since,omitempty"`
	Until     int64  `json:"bbs_until,omitempty"`
	ShowTrash bool   `json:"bbs_show_trash,omitempty"`
	Regexp    string `json:"bbs_regexp,omitempty"`
	DeleteBy  string `json:"bbs_delete_by,omitempty"` // non-empty: move matches to trash
}

func oneLine(s string) string {
	return strings.NewReplacer("\\", "\\\\", "\t", "\\t", "\n", "\\n", "\r", "\\r").Replace(s)
}

// searchMails answers BBS_SEARCH_PRIVATE_MESSAGES <bytes>\n<json>.
// Reply: OK <count> <deleted>\n followed by <count> tab-separated lines:
// id mailbox filename creator published state size title
func (s *Server) searchMails(q *boxRequest, a []string) error {
	n, err := boxAtoi(a[0])
	if err != nil || n < 0 || n > 1<<16 {
		return boxBad("invalid payload size %q", a[0])
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(q.r, payload); err != nil {
		return boxBad("short payload")
	}
	var r SearchMailsRequest
	if err := json.Unmarshal(payload, &r); err != nil {
		return boxBad("invalid json: %v", err)
	}
	ms := store.MailSearch{
		Mailbox:     r.Mailbox,
		Creator:     r.Creator,
		Keyword:     r.Q,
		TitleOnly:   r.TitleOnly,
		Since:       r.Since,
		Until:       r.Until,
		ShowTrash:   r.ShowTrash,
		OldestFirst: strings.EqualFold(r.Sort, "Old"),
		Limit:       r.Limit,
	}
	if r.Mailbox != "" {
		ms.Mailbox = s.userid(r.Mailbox)
	}
	if r.Creator != "" {
		ms.Creator = s.userid(r.Creator)
	}
	if r.Regexp != "" {
		if ms.Pattern, err = regexp.Compile(r.Regexp); err != nil {
			return boxBad("invalid regexp: %v", err)
		}
	}
	if ms.Limit <= 0 {
		ms.Limit = store.SearchDefaultLimit
	}
	ms.Limit = min(ms.Limit, store.SearchMaxLimit)
	ms.Offset = (max(r.Page, 1) - 1) * ms.Limit

	found, err := s.cfg.Store.Search(ms)
	if err != nil {
		return err
	}
	deleted := 0
	if r.DeleteBy != "" && len(found) > 0 {
		deleted, err = s.cfg.Store.DeleteMails(found, r.DeleteBy)
		if err != nil {
			log.Printf("[mailbox.svc] search-mails delete error: %v", err)
		}
	}
	log.Printf("[mailbox.svc] search-mails: mailbox=%q creator=%q since=%d until=%d q=%q re=%q title_only=%v -> %d found, %d deleted (by %q)",
		ms.Mailbox, ms.Creator, ms.Since, ms.Until, r.Q, r.Regexp, r.TitleOnly, len(found), deleted, r.DeleteBy)

	q.ok("%d %d", len(found), deleted)
	for _, m := range found {
		state := "-"
		if m.Deleted || (r.DeleteBy != "" && deleted > 0) {
			state = "trash"
		}
		creator := m.Creator
		if creator == "" {
			creator = "-"
		}
		fmt.Fprintf(q.w, "%d\t%s\t%s\t%s\t%d\t%s\t%d\t%s\n",
			m.ID, m.Mailbox, m.Filename(), creator, m.Published, state, m.FileSize, oneLine(m.Title))
	}
	return nil
}
