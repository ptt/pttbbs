// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// The modlog and the reports (storage/moderation.go). Text comes and goes
// in UTF-8, as the other commands; the payloads are fields separated by
// NUL. A report goes over the wire as a line of tab-separated fields:
//
//	type id published updated resolved floor violates_instance_rules size
//	hash creator resolver community post_file title comment_text reason
//	line_from line_to lines (the lines marked, escaped as escapeLines does)

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"pttbbs/fhdr"
	"pttbbs/nest/importer"
	"pttbbs/nest/model"
	"pttbbs/nest/storage"
)

// readFields reads the payload of n bytes and splits it into k fields, which
// must be UTF-8 (fhdr.ErrEncoding) unless lenient: then bad bytes are '?'.
func readFields(reader *bufio.Reader, arg string, k int, lenient bool) ([]string, error) {
	n, err := strconv.Atoi(arg)
	if err != nil || n < 0 || n > 1<<20 {
		return nil, fmt.Errorf("invalid payload bytes: %s", arg)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(reader, b); err != nil {
		return nil, err
	}
	if !utf8.Valid(b) {
		if !lenient {
			return nil, fhdr.ErrEncoding
		}
		b = []byte(fhdr.EscapeUTF8(b))
	}
	f := strings.Split(string(b), "\x00")
	if len(f) != k {
		return nil, fmt.Errorf("want %d fields, got %d", k, len(f))
	}
	return f, nil
}

func dash(s string) string {
	if s == "-" {
		return ""
	}
	return s
}

// moderationError is the reply to err: Lemmy's (or bbs_) error name first.
func moderationError(err error) string {
	switch {
	case errors.Is(err, storage.ErrAlreadyReported), errors.Is(err, storage.ErrRateLimited),
		errors.Is(err, storage.ErrReportNotFound), errors.Is(err, storage.ErrAlreadyImported):
		return fmt.Sprintf("ERR %v\n", err)
	case errors.Is(err, storage.ErrCommunityNotFound):
		return fmt.Sprintf("ERR couldnt_find_community %v\n", err)
	}
	return fmt.Sprintf("ERR %v\n", err)
}

func tsvField(s string) string {
	return strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(s)
}

func (s *Server) reportLine(r storage.Report) string {
	return fmt.Sprintf("%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%d\t%s\n",
		r.Type, r.ID, r.Published, r.Updated, b2i(r.Resolved), r.Floor, b2i(r.ViolatesInstanceRules), r.Size, r.Hash,
		tsvField(r.CreatorName), tsvField(r.ResolverName), tsvField(s.storage.Communities().Name(r.CommunityID)),
		tsvField(r.PostFile), tsvField(r.OriginalPostName), tsvField(r.OriginalCommentText), escapeLines(r.Reason),
		r.LineFrom, r.LineTo, escapeLines(r.OriginalPostBody))
}

// escapeLines keeps lines in one field: a backslash, tab or line break is
// written as a backslash and a backslash, t or n.
func escapeLines(s string) string {
	return strings.NewReplacer("\\", "\\\\", "\t", "\\t", "\n", "\\n", "\r", "").Replace(s)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// handleModeration answers the commands of the modlog and the reports;
// false if cmd is not one of them.
func (s *Server) handleModeration(conn net.Conn, reader *bufio.Reader, cmd string, parts []string) bool {
	switch cmd {
	case "BBS_CREATE_MODLOG":
		s.handleCreateModlog(conn, reader, parts)
	case "BBS_RENDER_MODLOG":
		s.handleRenderModlog(conn, parts)
	case "GET_MODLOG":
		s.handleGetModlog(conn, parts)
	case "CREATE_POST_REPORT", "CREATE_COMMENT_REPORT":
		s.handleCreateReport(conn, reader, cmd, parts)
	case "RESOLVE_POST_REPORT", "RESOLVE_COMMENT_REPORT":
		s.handleResolveReport(conn, cmd, parts)
	case "BBS_RESOLVE_ITEM_REPORTS":
		s.handleResolveItemReports(conn, parts)
	case "LIST_REPORTS":
		s.handleListReports(conn, parts)
	case "BBS_IMPORT_MODERATION":
		s.handleImportModeration(conn, parts)
	case "BAN_FROM_COMMUNITY":
		s.handleBanFromCommunity(conn, reader, parts)
	case "LIST_COMMUNITY_BANS":
		s.handleListCommunityBans(conn, parts)
	case "BBS_IMPORT_BANS":
		s.handleImportBans(conn)
	case "BBS_RENDER_BANS":
		s.handleRenderBans(conn, parts)
	default:
		return false
	}
	return true
}

// BBS_CREATE_MODLOG <community> <kind> <post_file|-> <floor> <mod_person_id>
// <undo> <bytes>, then mod_name, role, other_person, action, reason, text,
// audit_text and from. Replies OK <id>. The post is only looked up: a
// post nest.svc does not have leaves post_id 0.
func (s *Server) handleCreateModlog(conn net.Conn, reader *bufio.Reader, parts []string) {
	if len(parts) < 8 {
		conn.Write([]byte("ERR invalid arguments for BBS_CREATE_MODLOG\n"))
		return
	}
	f, err := readFields(reader, parts[7], 8, true)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	cid, err := s.resolveCommunityRef(parts[1])
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	floor, _ := strconv.Atoi(parts[4])
	e := &storage.ModlogEntry{
		Kind:            storage.ModlogKind(dash(parts[2])),
		CommunityID:     cid,
		ModPersonID:     uint64(model.ParsePersonID(parts[5])),
		Undo:            parts[6] == "1",
		ModPersonName:   f[0],
		ModRole:         f[1],
		OtherPersonName: f[2],
		Action:          f[3],
		Reason:          f[4],
		Text:            f[5],
		AuditText:       f[6],
		From:            f[7],
	}
	if file := dash(parts[3]); file != "" {
		if p, err := s.storage.GetPostByCommunityFile(parts[1], file); err == nil && p != nil {
			e.PostID = p.ID
			if floor > 0 {
				e.CommentID = model.MakeCommentID(p.ID, uint32(floor))
			}
		}
	}
	m := s.storage.Communities().Moderation()
	// The end of a ban is that of the ban just made (BAN_FROM_COMMUNITY
	// comes first), as Lemmy's mod_ban_from_community.expires.
	if e.Kind == storage.ModlogBanFromCommunity && !e.Undo && e.OtherPersonName != "" {
		if b, err := m.GetCommunityBan(cid, e.OtherPersonName); err == nil && b != nil {
			e.Expires = b.Expires
		}
	}
	id, err := m.AddModlog(e)
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	conn.Write([]byte(fmt.Sprintf("OK %d\n", id)))
}

// BBS_RENDER_MODLOG <community>: writes the audit record of the board
// (modlog.audit, its cache) again from the modlog. Refused while the
// records of the file are not imported (bbs_modlog_not_imported), as they
// would be lost. The public modlog is the moderators' file: never written.
// Replies OK <records> <bytes>.
func (s *Server) handleRenderModlog(conn net.Conn, parts []string) {
	if len(parts) < 2 || parts[1] == "" {
		conn.Write([]byte("ERR invalid arguments for BBS_RENDER_MODLOG\n"))
		return
	}
	board := parts[1]
	cid, err := s.resolveCommunityRef(board)
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	m := s.storage.Communities().Moderation()
	path := importer.BoardFile(s.cfg.BBSHome, s.storage.Communities().Name(cid), "modlog.audit")
	if done, err := m.Imported(cid, "modlog"); err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	} else if _, serr := os.Stat(path); !done && serr == nil {
		conn.Write([]byte("ERR bbs_modlog_not_imported\n"))
		return
	}
	text, n, err := m.ModlogText(cid, true)
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	data := s.cfg.Codec().EncodeContent([]byte(text))
	if err := s.checkOutputPath(path, true); err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	tmp := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	conn.Write([]byte(fmt.Sprintf("OK %d %d\n", n, len(data))))
}

// GET_MODLOG <community|-> <kind|-> <mod_person_id> <other_person|-> <post_id>
// <comment_id> <before_id> <limit> <audit>: Lemmy's GetModlog (0 or -
// matches all), newest first, before_id paging back. Replies OK <n>, then
// a line each:
//
//	id kind published community undo mod_person_id mod_name role
//	other_person post_id comment_id action reason text audit_text from
//	expires
//
// texts escaped as escapeLines does. Without audit (who did it and from
// where, for moderators), audit_text and from are empty, and so is the mod:
// only the role is given (Lemmy's hide_modlog_mod_names).
func (s *Server) handleGetModlog(conn net.Conn, parts []string) {
	if len(parts) < 10 {
		conn.Write([]byte("ERR invalid arguments for GET_MODLOG\n"))
		return
	}
	q := storage.ModlogQuery{Kind: storage.ModlogKind(dash(parts[2])), OtherPersonName: dash(parts[4])}
	if parts[1] != "-" {
		var err error
		if q.CommunityID, err = s.resolveCommunityRef(parts[1]); err != nil {
			conn.Write([]byte(moderationError(err)))
			return
		}
	}
	q.ModPersonID = uint64(model.ParsePersonID(parts[3]))
	q.PostID, _ = strconv.ParseUint(parts[5], 10, 64)
	q.CommentID, _ = strconv.ParseUint(parts[6], 10, 64)
	q.BeforeID, _ = strconv.ParseInt(parts[7], 10, 64)
	q.Limit, _ = strconv.Atoi(parts[8])
	if q.Limit <= 0 || q.Limit > maxModlogLimit {
		q.Limit = maxModlogLimit
	}
	audit := parts[9] == "1"
	list, err := s.storage.Communities().Moderation().GetModlog(q)
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "OK %d\n", len(list))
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
		fmt.Fprintf(&b, "%d\t%s\t%d\t%s\t%d\t%d\t%s\t%s\t%s\t%d\t%d\t%s\t%s\t%s\t%s\t%s\t%d\n",
			e.ID, tsvField(e.Kind), e.Published, tsvField(s.storage.Communities().Name(e.CommunityID)),
			b2i(e.Undo), e.ModPersonID, tsvField(e.ModPersonName), tsvField(e.ModRole),
			tsvField(e.OtherPersonName), e.PostID, e.CommentID, tsvField(e.Action),
			escapeLines(e.Reason), escapeLines(e.Text), escapeLines(e.AuditText), tsvField(e.From), e.Expires)
	}
	conn.Write([]byte(b.String()))
}

// maxModlogLimit is the most records GET_MODLOG gives at once.
const maxModlogLimit = 500

// CREATE_POST_REPORT <community> <post_file> <creator> <creator_id>
// <violates_instance_rules> <size> <hash> <rate_max> <rate_window>
// <line_from> <line_to> <bytes>, then title, reason and the lines marked.
// CREATE_COMMENT_REPORT has <floor> after <post_file>, no line range, and
// title, comment text and reason. Replies OK, then the report.
func (s *Server) handleCreateReport(conn net.Conn, reader *bufio.Reader, cmd string, parts []string) {
	comment := cmd == "CREATE_COMMENT_REPORT"
	a := parts
	r := storage.Report{Type: storage.ReportPost}
	bytesArg := 12
	if comment {
		if len(parts) < 12 {
			conn.Write([]byte("ERR invalid arguments for " + cmd + "\n"))
			return
		}
		r.Type = storage.ReportComment
		r.Floor, _ = strconv.Atoi(parts[3])
		a = append(append([]string{}, parts[:3]...), parts[4:]...)
		bytesArg = 10
	} else if len(parts) < 13 {
		conn.Write([]byte("ERR invalid arguments for " + cmd + "\n"))
		return
	}
	f, err := readFields(reader, a[bytesArg], 3, false)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	cid, err := s.resolveCommunityRef(a[1])
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	r.CommunityID = cid
	r.PostFile = a[2]
	r.CreatorName = a[3]
	r.CreatorID = uint64(model.ParsePersonID(a[4]))
	r.ViolatesInstanceRules = a[5] == "1"
	r.Size, _ = strconv.ParseInt(a[6], 10, 64)
	r.Hash, _ = strconv.ParseUint(a[7], 10, 64)
	rateMax, _ := strconv.Atoi(a[8])
	rateWindow, _ := strconv.ParseInt(a[9], 10, 64)
	r.OriginalPostName = f[0]
	if comment {
		r.OriginalCommentText, r.Reason = f[1], f[2]
	} else {
		r.Reason, r.OriginalPostBody = f[1], f[2]
		r.LineFrom, _ = strconv.Atoi(a[10])
		r.LineTo, _ = strconv.Atoi(a[11])
		if r.LineFrom <= 0 || r.LineTo < r.LineFrom {
			r.LineFrom, r.LineTo, r.OriginalPostBody = 0, 0, ""
		}
	}
	if p := s.autoImportPost(a[1], r.PostFile); p != nil {
		r.PostID = p.ID
		if comment {
			r.CommentID = model.MakeCommentID(p.ID, uint32(r.Floor))
		}
	}
	if err := s.storage.Communities().Moderation().CreateReport(&r, rateMax, rateWindow); err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	conn.Write([]byte("OK\n" + s.reportLine(r)))
}

// RESOLVE_POST_REPORT <community> <id> <0|1> <resolver> (and
// RESOLVE_COMMENT_REPORT): 1 resolves, 0 opens it again. Replies OK, then
// the report; couldnt_resolve_report if the community has no such report.
func (s *Server) handleResolveReport(conn net.Conn, cmd string, parts []string) {
	if len(parts) < 5 {
		conn.Write([]byte("ERR invalid arguments for " + cmd + "\n"))
		return
	}
	typ := storage.ReportPost
	if cmd == "RESOLVE_COMMENT_REPORT" {
		typ = storage.ReportComment
	}
	cid, err := s.resolveCommunityRef(parts[1])
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	id, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || id <= 0 {
		conn.Write([]byte(fmt.Sprintf("ERR invalid report id: %s\n", parts[2])))
		return
	}
	r, err := s.storage.Communities().Moderation().ResolveReport(typ, id, cid, parts[3] == "1", parts[4])
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	conn.Write([]byte("OK\n" + s.reportLine(r)))
}

// BBS_RESOLVE_ITEM_REPORTS <community> <post_file> <floor> <0|1>
// <resolver>: resolves (1) or opens again (0) every report of the post and
// its comments (floor 0), or of the comment at floor. Replies OK <n>.
func (s *Server) handleResolveItemReports(conn net.Conn, parts []string) {
	if len(parts) < 6 {
		conn.Write([]byte("ERR invalid arguments for BBS_RESOLVE_ITEM_REPORTS\n"))
		return
	}
	cid, err := s.resolveCommunityRef(parts[1])
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	floor, _ := strconv.Atoi(parts[3])
	n, err := s.storage.Communities().Moderation().ResolveItemReports(cid, parts[2], floor, parts[4] == "1", parts[5])
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	conn.Write([]byte(fmt.Sprintf("OK %d\n", n)))
}

// LIST_REPORTS <community|-> <unresolved_only> <offset> <limit>: the
// reports of the board (- for those that violate the rules of the site),
// newest first. Replies OK <count> <unresolved>, then the reports.
func (s *Server) handleListReports(conn net.Conn, parts []string) {
	if len(parts) < 5 {
		conn.Write([]byte("ERR invalid arguments for LIST_REPORTS\n"))
		return
	}
	var cid int64
	if parts[1] != "-" {
		var err error
		if cid, err = s.resolveCommunityRef(parts[1]); err != nil {
			conn.Write([]byte(moderationError(err)))
			return
		}
	}
	offset, _ := strconv.Atoi(parts[3])
	limit, _ := strconv.Atoi(parts[4])
	list, unresolved, err := s.storage.Communities().Moderation().ListReports(cid, parts[2] == "1", offset, limit)
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "OK %d %d\n", len(list), unresolved)
	for _, r := range list {
		b.WriteString(s.reportLine(r))
	}
	conn.Write([]byte(b.String()))
}

// BBS_IMPORT_MODERATION <community> [reset]: imports modlog.audit and
// reports of the board, each once; with reset, the modlog again from
// modlog.audit (storage.ResetModlog), e.g. for old records moved into it
// after the import. Replies OK <modlog> <reports> <reports_without_post>,
// - for what was imported before.
func (s *Server) handleImportModeration(conn net.Conn, parts []string) {
	if len(parts) < 2 || parts[1] == "" {
		conn.Write([]byte("ERR invalid arguments for BBS_IMPORT_MODERATION\n"))
		return
	}
	res, err := importer.ImportModeration(s.storage, s.cfg.BBSHome, parts[1], s.cfg.IsBig5(),
		len(parts) > 2 && parts[2] == "reset")
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	count := func(n int) string {
		if n < 0 {
			return "-"
		}
		return strconv.Itoa(n)
	}
	conn.Write([]byte(fmt.Sprintf("OK %s %s %d\n", count(res.Modlog), count(res.Reports), res.ReportsNoPost)))
}

// writeMutedFile writes the cache of a ban (muted/b_<board> in the home of
// the person, as mbbsd/acl.c reads it), or removes it if b is nil. A home
// that is not there (no such account) is left alone.
func (s *Server) writeMutedFile(board, person string, b *storage.CommunityBan) error {
	path := importer.MutedFile(s.cfg.BBSHome, person, board)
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
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	reason := tsvField(b.Reason)
	data := s.cfg.Codec().EncodeContent([]byte(fmt.Sprintf("%d\n%s\n", b.Expires, reason)))
	tmp := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// BAN_FROM_COMMUNITY <community> <person> <person_id> <0|1> <expires>
// <mod_name> <bytes>, then the reason: Lemmy's BanFromCommunity, 1 bans
// until expires, 0 lifts the ban. Writes the cache in the home of the
// person. Replies OK <1 if a ban was in effect before>.
func (s *Server) handleBanFromCommunity(conn net.Conn, reader *bufio.Reader, parts []string) {
	if len(parts) < 8 || !isUserID(parts[2]) {
		conn.Write([]byte("ERR invalid arguments for BAN_FROM_COMMUNITY\n"))
		return
	}
	f, err := readFields(reader, parts[7], 1, true)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	cid, err := s.resolveCommunityRef(parts[1])
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	expires, _ := strconv.ParseInt(parts[5], 10, 64)
	b := storage.CommunityBan{
		CommunityID: cid, PersonName: parts[2],
		PersonID: uint64(model.ParsePersonID(parts[3])), Expires: expires,
		Reason: f[0], ModName: dash(parts[6]),
	}
	ban := parts[4] == "1"
	had, err := s.storage.Communities().Moderation().BanFromCommunity(b, ban)
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	var cache *storage.CommunityBan
	if ban {
		cache = &b
	}
	if err := s.writeMutedFile(s.storage.Communities().Name(cid), b.PersonName, cache); err != nil {
		log.Printf("[nest.svc] Cannot write the ban of %s in %s: %v", b.PersonName, parts[1], err)
	}
	conn.Write([]byte(fmt.Sprintf("OK %d\n", b2i(had))))
}

// isUserID tells whether s may be a BBS userid (a name for a path).
func isUserID(s string) bool {
	if s == "" || len(s) > fhdr.IDLen {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// LIST_COMMUNITY_BANS <community|-> [person]: the bans in effect. Replies
// OK <n>, then a line each: community, person, person_id, published,
// expires, mod, reason (tab-separated).
func (s *Server) handleListCommunityBans(conn net.Conn, parts []string) {
	var cid int64
	if len(parts) >= 2 && parts[1] != "-" {
		var err error
		if cid, err = s.resolveCommunityRef(parts[1]); err != nil {
			conn.Write([]byte(moderationError(err)))
			return
		}
	}
	person := ""
	if len(parts) >= 3 {
		person = dash(parts[2])
	}
	bans, err := s.storage.Communities().Moderation().ListCommunityBans(cid, person)
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "OK %d\n", len(bans))
	for _, x := range bans {
		fmt.Fprintf(&b, "%s\t%s\t%d\t%d\t%d\t%s\t%s\n", s.storage.Communities().Name(x.CommunityID),
			x.PersonName, x.PersonID, x.Published, x.Expires, tsvField(x.ModName), tsvField(x.Reason))
	}
	conn.Write([]byte(b.String()))
}

// BBS_IMPORT_BANS: the bans in the homes (muted/b_<board>), once for the
// site. Replies OK <bans> <of unknown boards>.
func (s *Server) handleImportBans(conn net.Conn) {
	reg := s.storage.Communities()
	bans, skipped, err := importer.ScanMutedBans(s.cfg.BBSHome, s.cfg.IsBig5(), reg.Lookup)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	if err := reg.Moderation().ImportBans(bans); err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	conn.Write([]byte(fmt.Sprintf("OK %d %d\n", len(bans), skipped)))
}

// BBS_RENDER_BANS <community|->: writes the cache of the bans in effect
// in the homes again. Lifted bans are not removed from the homes (an
// unknown file there is a ban that ended or was lifted while it was not
// written; it expires). Replies OK <n>.
func (s *Server) handleRenderBans(conn net.Conn, parts []string) {
	var cid int64
	if len(parts) >= 2 && parts[1] != "-" {
		var err error
		if cid, err = s.resolveCommunityRef(parts[1]); err != nil {
			conn.Write([]byte(moderationError(err)))
			return
		}
	}
	reg := s.storage.Communities()
	bans, err := reg.Moderation().ListCommunityBans(cid, "")
	if err != nil {
		conn.Write([]byte(moderationError(err)))
		return
	}
	n := 0
	for i := range bans {
		if err := s.writeMutedFile(reg.Name(bans[i].CommunityID), bans[i].PersonName, &bans[i]); err != nil {
			conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
			return
		}
		n++
	}
	conn.Write([]byte(fmt.Sprintf("OK %d\n", n)))
}
