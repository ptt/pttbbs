// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"bof/service/nest/model"
	"bof/service/notify/config"
	"bof/service/notify/store"
)

// Match @userid not preceded by email/identifier characters.
var mentionRE = regexp.MustCompile(`(?:^|[^A-Za-z0-9._-])@([A-Za-z][A-Za-z0-9]{1,15})`)
var floorRefRE = regexp.MustCompile(`>>(\d+)`)

func extractMentions(text string, limit int) []string {
	if text == "" || limit <= 0 || !strings.ContainsRune(text, '@') {
		return nil
	}
	plain := model.StripANSI(text)
	seen := make(map[string]bool)
	var out []string
	for _, m := range mentionRE.FindAllStringSubmatch(plain, -1) {
		name := m[1]
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func extractFloorRefs(text string, curFloor uint32, limit int) []uint32 {
	if text == "" || limit <= 0 || !strings.Contains(text, ">>") {
		return nil
	}
	plain := model.StripANSI(text)
	seen := make(map[uint32]bool)
	var out []uint32
	for _, m := range floorRefRE.FindAllStringSubmatch(plain, -1) {
		v, err := strconv.ParseUint(m[1], 10, 32)
		if err != nil || v == 0 {
			continue
		}
		f := uint32(v)
		if curFloor > 0 && f >= curFloor {
			continue
		}
		if seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func notifSnippet(text string, maxRunes int) string {
	s := strings.Join(strings.Fields(model.StripANSI(text)), " ")
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes-1]) + "…"
}

func (s *Server) resolvePersonID(pid model.PersonID, _ string) uint32 {
	if pid == 0 {
		return 0
	}
	if id, ok := model.NormPerson(pid).Person(); ok && id != 0 {
		return id
	}
	return 0
}

func (s *Server) isAnonymousCommunity(communityID int64) bool {
	c, ok := s.storage.Communities().Get(communityID)
	return ok && c.Anonymous
}

func (s *Server) notifyPostAsync(p *model.Post) {
	if s.cfg.NotifyClient == nil || p == nil || p.ID == 0 {
		return
	}
	cp := *p
	go s.notifyPost(&cp)
}

func (s *Server) notifyPost(p *model.Post) {
	anon := s.isAnonymousCommunity(p.CommunityID)
	actorID := s.resolvePersonID(p.CreatorID, p.CreatorName)
	var creatorID uint32
	creatorName := p.CreatorName
	if anon {
		creatorName = "Anonymous."
	} else {
		creatorID = actorID
	}
	sent := map[uint32]bool{}
	if actorID != 0 {
		sent[actorID] = true
	}
	snippet := notifSnippet(p.Title, 120)
	add := func(recipient uint32, kind uint8) {
		if recipient == 0 || sent[recipient] {
			return
		}
		sent[recipient] = true
		_, _, _ = s.cfg.NotifyClient.Add(store.Notification{
			RecipientID: recipient,
			Kind:        kind,
			TargetKind:  store.TargetPost,
			CommunityID: p.CommunityID,
			PostID:      p.ID,
			CreatorID:   creatorID,
			CreatorName: creatorName,
			Anonymous:   anon,
			CreatedAt:   p.CreatedAt,
			Snippet:     snippet,
		})
	}

	if p.ParentID > 0 {
		if parent, err := s.storage.GetPost(p.ParentID); err == nil && parent != nil && !parent.DeletedOrRemoved() {
			add(s.resolvePersonID(parent.CreatorID, parent.CreatorName), store.KindReply)
		}
	}
	for _, name := range extractMentions(p.Content, config.DefaultMaxMentionsPerPost) {
		if s.cfg.LookupPerson != nil {
			if uid, ok := s.cfg.LookupPerson(name); ok && uid != 0 {
				add(uid, store.KindMention)
			}
		}
	}
}

func (s *Server) notifyCommentAsync(p *model.Post, added *model.Comment, newContent string) {
	if s.cfg.NotifyClient == nil || p == nil || added == nil || added.ID == 0 {
		return
	}
	pCopy := *p
	cCopy := *added
	go s.notifyComment(&pCopy, &cCopy, newContent)
}

func (s *Server) notifyComment(p *model.Post, added *model.Comment, newContent string) {
	anon := s.isAnonymousCommunity(p.CommunityID)
	actorID := s.resolvePersonID(added.CreatorID, added.CreatorName)
	var creatorID uint32
	creatorName := added.CreatorName
	if anon {
		creatorName = "Anonymous."
	} else {
		creatorID = actorID
	}
	sent := map[uint32]bool{}
	if actorID != 0 {
		sent[actorID] = true
	}
	snippet := notifSnippet(newContent, 120)
	add := func(recipient uint32, kind uint8) {
		if recipient == 0 || sent[recipient] {
			return
		}
		sent[recipient] = true
		_, _, _ = s.cfg.NotifyClient.Add(store.Notification{
			RecipientID: recipient,
			Kind:        kind,
			TargetKind:  store.TargetComment,
			CommunityID: p.CommunityID,
			PostID:      p.ID,
			CommentID:   added.ID,
			Floor:       added.Sequence,
			CreatorID:   creatorID,
			CreatorName: creatorName,
			Anonymous:   anon,
			CreatedAt:   added.CreatedAt,
			Snippet:     snippet,
		})
	}

	// Only notify OP on a new floor, not when merging additional lines into the same floor.
	if !added.IsMerged {
		add(s.resolvePersonID(p.CreatorID, p.CreatorName), store.KindReply)
	}
	for _, floor := range extractFloorRefs(newContent, added.Sequence, 5) {
		if cs, err := s.storage.GetComments(p.ID, floor, 1); err == nil && len(cs) > 0 && !cs[0].DeletedOrRemoved() {
			add(s.resolvePersonID(cs[0].CreatorID, cs[0].CreatorName), store.KindReply)
		}
	}
	for _, name := range extractMentions(newContent, config.DefaultMaxMentionsPerComment) {
		if s.cfg.LookupPerson != nil {
			if uid, ok := s.cfg.LookupPerson(name); ok && uid != 0 {
				add(uid, store.KindMention)
			}
		}
	}
}

func (s *Server) notifyTargetDeletedAsync(targetKind uint8, targetID uint64, deleted bool) {
	if s.cfg.NotifyClient == nil || targetID == 0 {
		return
	}
	go func() {
		_, _ = s.cfg.NotifyClient.MarkTargetDeleted(targetKind, targetID, deleted)
	}()
}

func (s *Server) notifyCommentsDeletedAsync(postID uint64, floors []uint32) {
	if s.cfg.NotifyClient == nil || len(floors) == 0 {
		return
	}
	go func() {
		for _, floor := range floors {
			_, _ = s.cfg.NotifyClient.MarkTargetDeleted(store.TargetComment, model.MakeCommentID(postID, floor), true)
		}
	}()
}
