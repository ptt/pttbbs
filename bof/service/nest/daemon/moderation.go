// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// The modlog, the reports and the bans (storage/moderation.go).

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
	"bof/siteapi"
)

// maxModlogLimit is the most records GET_MODLOG gives at once.
const maxModlogLimit = 500

func (s *Server) moderation() *storage.ModerationStore { return s.storage.Communities().Moderation() }

// communityOrAll is the ID of community_name; 0 (all) if none is sent.
func (s *Server) communityOrAll(q *request) (int64, error) {
	if !q.has("community_name") {
		return 0, nil
	}
	return s.resolveCommunityRef(q.Text("community_name"))
}

// createModlog adds a record. Its post is only looked up: one nest.svc does
// not have leaves post_id 0. Texts are lenient (decodeText).
func (s *Server) createModlog(q *request) (svcmsg.Msg, error) {
	var r protocol.Modlog
	q.Into(&r)
	floor := uint32(q.Uint("bbs_floor", 32))
	if err := q.Err(); err != nil {
		return nil, err
	}
	cid, err := s.resolveCommunityRef(r.Community)
	if err != nil {
		return nil, err
	}
	e := &storage.ModlogEntry{
		Kind: r.Kind, CommunityID: cid, Undo: r.Undo,
		ModPersonID:     uint64(model.NormPerson(model.PersonID(r.ModPersonID))),
		ModPersonName:   s.decodeText(r.ModName),
		ModRole:         s.decodeText(r.ModRole),
		OtherPersonName: s.decodeText(r.OtherPerson),
		Action:          s.decodeText(r.Action),
		Reason:          s.decodeText(r.Reason),
		Text:            s.decodeText(r.Text),
		AuditText:       s.decodeText(r.AuditText),
		From:            s.decodeText(r.From),
	}
	if p := s.metaHere(q); p != nil {
		e.PostID = p.ID
		if floor > 0 {
			e.CommentID = model.MakeCommentID(p.ID, floor)
		}
	}
	m := s.moderation()
	// The end of a ban is that of the ban just made (BAN_FROM_COMMUNITY
	// comes first), as Lemmy's mod_ban_from_community.expires.
	if e.Kind == storage.ModlogBanFromCommunity && !e.Undo && e.OtherPersonName != "" {
		if b, err := m.GetCommunityBan(cid, e.OtherPersonName); err == nil && b != nil {
			e.Expires = b.Expires
		}
	}
	id, err := m.AddModlog(e)
	return fields(err, "id", id)
}

// renderModlog writes the audit record of the board (modlog.audit, its cache)
// again from the modlog. Refused while the records of the file are not
// imported, as they would be lost. The public modlog is the moderators' file:
// never written.
func (s *Server) renderModlog(q *request) (svcmsg.Msg, error) {
	cid, err := s.resolveCommunityRef(q.Text("community_name"))
	if err != nil {
		return nil, err
	}
	m := s.moderation()
	path := s.cfg.Legacy.ModlogPath(s.storage.Communities().Name(cid))
	if done, err := m.Imported(cid, "modlog"); err != nil {
		return nil, err
	} else if _, serr := os.Stat(path); !done && serr == nil {
		return nil, fail("bbs_modlog_not_imported", "")
	}
	text, n, err := m.ModlogText(cid, true)
	if err != nil {
		return nil, err
	}
	data := s.cfg.Codec.EncodeContent([]byte(text))
	if err := s.checkOutputPath(path, true); err != nil {
		return nil, err
	}
	return fields(writeFile(path, data), "records", n, "bbs_bytes", len(data))
}

// getModlog is Lemmy's GetModlog, the newest first, before_id paging back.
// Without audit (who did it and from where, for moderators), only the role of
// the mod is given (Lemmy's hide_modlog_mod_names).
func (s *Server) getModlog(q *request) (out svcmsg.Msg, err error) {
	mq := storage.ModlogQuery{
		Kind: q.Text("kind"), OtherPersonName: q.Text("other_person_name"),
		ModPersonID: uint64(model.ParseWritePersonID(q.Text("mod_person_id"))),
		PostID:      q.Uint("post_id", 64), CommentID: q.Uint("comment_id", 64),
		BeforeID: q.Int("before_id"), Limit: int(q.Int("limit")),
	}
	audit := q.Bool("audit")
	if err := q.Err(); err != nil {
		return nil, err
	}
	if mq.CommunityID, err = s.communityOrAll(q); err != nil {
		return nil, err
	}
	if mq.Limit <= 0 || mq.Limit > maxModlogLimit {
		mq.Limit = maxModlogLimit
	}
	list, err := s.moderation().GetModlog(mq)
	if err != nil {
		return nil, err
	}
	for _, e := range list {
		if !audit {
			e.AuditText, e.From = "", ""
			// Some records of the web have no role: they must not tell the
			// account instead.
			if e.ModRole == "" && (e.ModPersonName != "" || e.ModPersonID != 0) {
				e.ModRole = "管理人員"
			}
			e.ModPersonName, e.ModPersonID = "", 0
		}
		wire.Add(&out, protocol.Modlog{
			ID: e.ID, Kind: e.Kind, PublishedAt: e.Published, Community: s.storage.Communities().Name(e.CommunityID),
			Undo: e.Undo, ModPersonID: e.ModPersonID, ModName: e.ModPersonName, ModRole: e.ModRole,
			OtherPerson: e.OtherPersonName, PostID: e.PostID, CommentID: e.CommentID, Action: e.Action,
			Reason: e.Reason, Text: e.Text, AuditText: e.AuditText, From: e.From, ExpiresAt: e.Expires,
		})
	}
	return out, nil
}

func (s *Server) report(r storage.Report) protocol.Report {
	return protocol.Report{
		Type: r.Type, ID: r.ID, PublishedAt: r.Published, UpdatedAt: r.Updated, Resolved: r.Resolved, Floor: r.Floor,
		ViolatesInstanceRules: r.ViolatesInstanceRules, Size: r.Size, Hash: r.Hash,
		Creator: r.CreatorName, Resolver: r.ResolverName, Community: s.storage.Communities().Name(r.CommunityID),
		File: r.PostFile, PostName: r.OriginalPostName, CommentText: r.OriginalCommentText, Reason: r.Reason,
		LineFrom: r.LineFrom, LineTo: r.LineTo, Lines: r.OriginalPostBody,
	}
}

func reportType(cmd string) int {
	if strings.Contains(cmd, "COMMENT") {
		return storage.ReportComment
	}
	return storage.ReportPost
}

// createReport takes the fields of protocol.Report, and gives the report.
// A person makes at most rate_max in rate_window seconds.
func (s *Server) createReport(q *request) (svcmsg.Msg, error) {
	if _, err := q.texts("original_post_name", "original_comment_text", "original_post_body", "reason"); err != nil {
		return nil, err
	}
	var in protocol.Report
	q.Into(&in)
	_, creatorID := q.person("creator_name", "creator_id")
	rateMax, rateWindow := int(q.Int("rate_max")), q.Int("rate_window")
	if err := q.Err(); err != nil {
		return nil, err
	}
	cid, err := s.resolveCommunityRef(in.Community)
	if err != nil {
		return nil, err
	}
	r := storage.Report{
		Type: reportType(q.cmd), CommunityID: cid, PostFile: in.File,
		CreatorName: in.Creator, CreatorID: uint64(creatorID), ViolatesInstanceRules: in.ViolatesInstanceRules,
		Size: in.Size, Hash: in.Hash, OriginalPostName: in.PostName, Reason: in.Reason,
	}
	comment := r.Type == storage.ReportComment
	if comment {
		r.Floor, r.OriginalCommentText = in.Floor, in.CommentText
	} else if in.LineFrom > 0 && in.LineTo >= in.LineFrom {
		r.LineFrom, r.LineTo, r.OriginalPostBody = in.LineFrom, in.LineTo, in.Lines
	}
	if p, err := s.postByFile(in.Community, r.PostFile); err == nil {
		r.PostID = p.ID
		if comment {
			r.CommentID = model.MakeCommentID(p.ID, uint32(r.Floor))
		}
	}
	if err := s.moderation().CreateReport(&r, rateMax, rateWindow); err != nil {
		return nil, err
	}
	return wire.Msg(s.report(r)), nil
}

// resolveReport resolves a report, or opens it again, and gives it.
func (s *Server) resolveReport(q *request) (svcmsg.Msg, error) {
	id, resolved := q.ID("report_id", 64), q.Bool("resolved")
	if err := q.Err(); err != nil {
		return nil, err
	}
	cid, err := s.resolveCommunityRef(q.Text("community_name"))
	if err != nil {
		return nil, err
	}
	r, err := s.moderation().ResolveReport(reportType(q.cmd), id, cid, resolved, q.Text("person_name"))
	if err != nil {
		return nil, err
	}
	return wire.Msg(s.report(r)), nil
}

// resolveItemReports does so with every report of a post and its comments, or
// of the comment at bbs_floor.
func (s *Server) resolveItemReports(q *request) (svcmsg.Msg, error) {
	floors, resolved := q.floors(), q.Bool("resolved")
	if err := q.Err(); err != nil {
		return nil, err
	}
	cid, err := s.resolveCommunityRef(q.Text("community_name"))
	if err != nil {
		return nil, err
	}
	if len(floors) == 0 {
		floors = []uint32{0} // the post and its comments
	}
	total := 0
	for _, floor := range floors {
		n, err := s.moderation().ResolveItemReports(cid, q.Text("bbs_post_file"), int(floor), resolved, q.Text("person_name"))
		if err != nil {
			return nil, err
		}
		total += n
	}
	return fields(nil, "count", total)
}

// listReports gives the reports of a board (without one, those that violate
// the rules of the site), the newest first, and how many are unresolved.
func (s *Server) listReports(q *request) (m svcmsg.Msg, _ error) {
	unresolvedOnly, offset, limit := q.Bool("unresolved_only"), int(q.Int("offset")), int(q.Int("limit"))
	if err := q.Err(); err != nil {
		return nil, err
	}
	cid, err := s.communityOrAll(q)
	if err != nil {
		return nil, err
	}
	list, unresolved, err := s.moderation().ListReports(cid, unresolvedOnly, offset, limit)
	if err != nil {
		return nil, err
	}
	m.AddInt("unresolved", int64(unresolved))
	for _, r := range list {
		wire.Add(&m, s.report(r))
	}
	return m, nil
}

// importModeration imports modlog.audit and the reports of the board, each
// once (not in the reply if done before); with reset, the modlog again from
// modlog.audit (storage.ResetModlog), e.g. for old records moved into it
// after the import.
func (s *Server) importModeration(q *request) (svcmsg.Msg, error) {
	res, err := s.cfg.Legacy.ImportModeration(s.storage, q.Text("community_name"), q.Bool("reset"))
	if err != nil {
		return nil, err
	}
	m := svcmsg.Fields("reports_without_post", res.ReportsNoPost)
	if res.Modlog >= 0 {
		m.AddInt("modlog", int64(res.Modlog))
	}
	if res.Reports >= 0 {
		m.AddInt("reports", int64(res.Reports))
	}
	return m, nil
}

// writeMutedFile writes the cache of a ban (muted/b_<board> in the home of
// the person, as mbbsd/acl.c reads it), or removes it if b is nil. A home
// that is not there (no such account) is left alone.
func (s *Server) writeMutedFile(board, person string, b *storage.CommunityBan) error {
	path := s.cfg.Legacy.BanPath(person, board)
	if b == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	home := filepath.Dir(filepath.Dir(path))
	if fi, err := os.Stat(home); err != nil || !fi.IsDir() {
		return nil
	}
	reason := strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(b.Reason)
	data := s.cfg.Codec.EncodeContent([]byte(fmt.Sprintf("%d\n%s\n", b.Expires, reason)))
	return writeFile(path, data)
}

// banFromCommunity is Lemmy's BanFromCommunity, until expires_at; it writes
// the cache in the home of the person. bbs_banned tells whether a ban was in
// effect before.
func (s *Server) banFromCommunity(q *request) (svcmsg.Msg, error) {
	name, id := q.actor()
	if !isUserID(name) {
		q.Bad("person_name")
	}
	ban, expires := q.Bool("ban"), q.Int("expires_at")
	if err := q.Err(); err != nil {
		return nil, err
	}
	cid, err := s.resolveCommunityRef(q.Text("community_name"))
	if err != nil {
		return nil, err
	}
	b := storage.CommunityBan{
		CommunityID: cid, PersonName: name, PersonID: uint64(id), Expires: expires,
		Reason: s.reason(q), ModName: q.Text("mod_person_name"),
	}
	had, err := s.moderation().BanFromCommunity(b, ban)
	if err != nil {
		return nil, err
	}
	var cache *storage.CommunityBan
	if ban {
		cache = &b
	}
	board := s.storage.Communities().Name(cid)
	if err := s.writeMutedFile(board, name, cache); err != nil {
		log.Printf("[nest.svc] Cannot write the ban of %s in %s: %v", name, board, err)
	}
	return fields(nil, "bbs_banned", had)
}

// isUserID tells whether s may be a BBS userid (a name for a path).
func isUserID(s string) bool {
	if s == "" || len(s) > siteapi.SiteLimits.ActorNameMaxLength {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// listCommunityBans lists the bans in effect, of a community or a person if
// sent.
func (s *Server) listCommunityBans(q *request) (m svcmsg.Msg, _ error) {
	cid, err := s.communityOrAll(q)
	if err != nil {
		return nil, err
	}
	bans, err := s.moderation().ListCommunityBans(cid, q.Text("person_name"))
	if err != nil {
		return nil, err
	}
	for _, b := range bans {
		wire.Add(&m, protocol.Ban{Community: s.storage.Communities().Name(b.CommunityID), Person: b.PersonName,
			PersonID: b.PersonID, PublishedAt: b.Published, ExpiresAt: b.Expires, ModName: b.ModName, Reason: b.Reason})
	}
	return m, nil
}

// importBans takes the bans in the homes (muted/b_<board>), once for the
// site; skipped are those of unknown boards.
func (s *Server) importBans(*request) (svcmsg.Msg, error) {
	bans, skipped, err := s.cfg.Legacy.ScanBans(s.storage.Communities().Lookup)
	if err != nil {
		return nil, err
	}
	return fields(s.moderation().ImportBans(bans), "count", len(bans), "skipped", skipped)
}

// renderBans writes the cache of the bans in effect in the homes again.
// Lifted bans are not removed from the homes (an unknown file there is a ban
// that ended or was lifted while it was not written; it expires).
func (s *Server) renderBans(q *request) (svcmsg.Msg, error) {
	cid, err := s.communityOrAll(q)
	if err != nil {
		return nil, err
	}
	bans, err := s.moderation().ListCommunityBans(cid, "")
	if err != nil {
		return nil, err
	}
	for i := range bans {
		if err := s.writeMutedFile(s.storage.Communities().Name(bans[i].CommunityID), bans[i].PersonName, &bans[i]); err != nil {
			return nil, err
		}
	}
	return fields(nil, "count", len(bans))
}
