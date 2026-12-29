// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"log"
	"regexp"
	"strings"

	"bof/lib/svcmsg"
	"bof/service/mailbox/store"
)

// searchMails answers BBS_SEARCH_PRIVATE_MESSAGES: "count" and "deleted", and
// the mails found, as they were.
func (s *Server) searchMails(r *store.SearchMailsRequest) (m svcmsg.Msg, err error) {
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
			return nil, boxBad("invalid regexp: %v", err)
		}
	}
	if ms.Limit <= 0 {
		ms.Limit = store.SearchDefaultLimit
	}
	ms.Limit = min(ms.Limit, store.SearchMaxLimit)
	ms.Offset = (max(r.Page, 1) - 1) * ms.Limit

	found, err := s.cfg.Store.Search(ms)
	if err != nil {
		return nil, err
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

	m.AddInt("count", int64(len(found)))
	m.AddInt("deleted", int64(deleted))
	for _, v := range found {
		v.AddTo(&m)
	}
	return m, nil
}
