// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bof-site/big5uao"
	"bof-site/fhdr"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

// legacyReport is a bof_report_t as common/bof/fs/report.c wrote it before its
// reason grew to 512 bytes (the importer reads both).
func legacyReport(id, typ, published, resolved, floor int32, creator, file, title, comment, reason string) []byte {
	b := make([]byte, 592)
	le := binary.LittleEndian
	le.PutUint64(b[0:], 123)
	le.PutUint64(b[8:], 456)
	le.PutUint32(b[16:], uint32(id))
	le.PutUint32(b[20:], uint32(typ))
	le.PutUint32(b[24:], uint32(published))
	le.PutUint32(b[32:], uint32(resolved))
	le.PutUint32(b[36:], uint32(floor))
	copy(b[48:64], creator)
	copy(b[80:112], file)
	copy(b[112:192], big5uao.Encode(title))
	copy(b[192:448], big5uao.Encode(comment))
	copy(b[448:576], big5uao.Encode(reason))
	copy(b[576:592], "Test")
	return b
}

func TestServerModeration(t *testing.T) {
	s := start(t, storage.Config{CacheDir: "boards", Codec: fhdr.Codec{}}, daemon.ServerConfig{Codec: fhdr.Codec{}})
	st, boardDir := s.st, s.boardDir("Test")
	p, err := st.CreatePost(&model.Post{Community: "Test", PostFile: "M.1727800000.A.001", Title: "t",
		CreatorName: "author", CreatedAt: 1727800000, Content: "body\n"})
	if err != nil {
		t.Fatal(err)
	}

	// The files of the board before nest.svc kept them.
	legacyAudit := "11/28/2026 03:39 板主 修改看板設定「評分」不開放 => 開放\n  執行: mod1 (1.2.3.4)\n"
	auditFile := filepath.Join(boardDir, "modlog.audit")
	write(t, auditFile, big5uao.Encode(legacyAudit))
	write(t, filepath.Join(boardDir, "reports"), append(legacyReport(1, 1, 1727800100, 1, 0, "alice", p.PostFile, "標題", "", "廣告"),
		legacyReport(2, 2, 1727800200, 0, 2, "bob", p.PostFile, "標題", "留言", "人身攻擊")...))

	// mod_lock_post is stored as itself (bbs_mod_hide_post is separate).
	const audit = "audit\n  執行: mod1 (5.6.7.8)\n"
	s.replies("id=1", "BBS_CREATE_MODLOG", of("Test", p.PostFile, "kind", "mod_lock_post", "mod_person_name", "mod1", "bbs_mod_role", "板主",
		"bbs_action", "鎖定文章", "reason", "違規", "bbs_text", "pub\n", "bbs_audit_text", audit, "bbs_from", "5.6.7.8")...)
	rows, _ := st.Communities().Moderation().ListModlog(0, 0, 0)
	if len(rows) != 1 || rows[0].PostID != p.ID || rows[0].Kind != "mod_lock_post" || rows[0].From != "5.6.7.8" {
		t.Fatalf("modlog = %+v", rows)
	}
	s.fails("bbs_modlog_not_imported", "BBS_RENDER_MODLOG", "community_name", "Test")

	s.replies("reports_without_post=0 modlog=1 reports=2", "BBS_IMPORT_MODERATION", "community_name", "Test")
	s.replies("reports_without_post=0", "BBS_IMPORT_MODERATION", "community_name", "Test")
	s.replies(fmt.Sprintf("records=2 bbs_bytes=%d", len(big5uao.Encode(audit+legacyAudit))), "BBS_RENDER_MODLOG", "community_name", "Test")
	// The order of the IDs: the record made before the import comes first.
	if b, _ := os.ReadFile(auditFile); big5uao.Decode(b) != audit+legacyAudit {
		t.Errorf("modlog.audit = %q", big5uao.Decode(b))
	}
	legacy, _ := st.Communities().Moderation().ListModlog(0, 1, 0)
	if len(legacy) != 1 || legacy[0].Kind != storage.ModlogLegacy || legacy[0].ModPersonName != "mod1" ||
		legacy[0].From != "1.2.3.4" || legacy[0].ModRole != "板主" || legacy[0].Published == 0 {
		t.Errorf("legacy row = %+v", legacy)
	}

	// GET_MODLOG, newest first; who and from where only for the audit.
	modlog := func(kv ...any) []protocol.Modlog {
		t.Helper()
		return list[protocol.Modlog](s, "id", "GET_MODLOG", kv...)
	}
	want := protocol.Modlog{ID: 1, Kind: "mod_lock_post", PublishedAt: rows[0].Published, Community: "Test", ModName: "mod1", ModRole: "板主",
		PostID: p.ID, Action: "鎖定文章", Reason: "違規", Text: "pub\n", AuditText: audit, From: "5.6.7.8"}
	if l := modlog("community_name", "Test", "limit", 10, "audit", true); len(l) != 2 || l[0].ID != 2 || l[0].Kind != "bbs_legacy" || l[1] != want {
		t.Errorf("GET_MODLOG = %+v", l)
	}
	want.ModName, want.AuditText, want.From = "", "", ""
	if l := modlog("community_name", "Test", "kind", "mod_lock_post", "post_id", p.ID, "limit", 10); len(l) != 1 || l[0] != want {
		t.Errorf("GET_MODLOG public = %+v", l)
	}
	if l := modlog("before_id", 2, "audit", true); len(l) != 1 || l[0].ID != 1 {
		t.Errorf("GET_MODLOG before 2 = %+v", l)
	}
	s.fails("couldnt_find_community", "GET_MODLOG", "community_name", "Nowhere", "audit", true)

	// reports checks how many are unresolved, too.
	reports := func(unresolved int64, kv ...any) []protocol.Report {
		t.Helper()
		if m := s.call("BBS_LIST_REPORTS", kv...); m.Int("unresolved") != unresolved {
			t.Errorf("unresolved = %d, want %d", m.Int("unresolved"), unresolved)
		}
		return list[protocol.Report](s, "bbs_report_type", "BBS_LIST_REPORTS", kv...)
	}
	if l := reports(1, "community_name", "Test"); len(l) != 2 || l[0] != (protocol.Report{Type: 2, ID: 1, PublishedAt: 1727800200, Floor: 2,
		Size: 123, Hash: 456, Creator: "bob", Community: "Test", File: p.PostFile, PostName: "標題", CommentText: "留言", Reason: "人身攻擊"}) {
		t.Errorf("BBS_LIST_REPORTS = %+v", l)
	}

	// report is the fields of a report of the post.
	report := func(creator, reason string, kv ...any) []any {
		return append(of("Test", p.PostFile, "creator_name", creator, "bbs_size", 7, "bbs_hash", 8, "original_post_name", "t",
			"reason", reason, "rate_max", 5, "rate_window", 3600), kv...)
	}
	comment := []any{"bbs_floor", 3, "violates_instance_rules", true, "original_comment_text", "罵人"}
	got := list[protocol.Report](s, "bbs_report_type", "CREATE_COMMENT_REPORT", report("carol", "理由", comment...)...)
	if len(got) != 1 || got[0] != (protocol.Report{Type: 2, ID: 2, PublishedAt: got[0].PublishedAt, Floor: 3, ViolatesInstanceRules: true,
		Size: 7, Hash: 8, Creator: "carol", Community: "Test", File: p.PostFile, PostName: "t", CommentText: "罵人", Reason: "理由"}) {
		t.Errorf("CREATE_COMMENT_REPORT = %+v", got)
	}
	s.fails("bbs_already_reported", "CREATE_COMMENT_REPORT", report("CAROL", "理由", comment...)...)
	got = list[protocol.Report](s, "bbs_report_type", "CREATE_POST_REPORT", report("carol", "理由",
		"bbs_line_from", 2, "bbs_line_to", 3, "original_post_body", "第二行\n\t第三行")...)
	if len(got) != 1 || got[0].Type != 1 || got[0].Reason != "理由" || got[0].LineFrom != 2 || got[0].LineTo != 3 || got[0].Lines != "第二行\n\t第三行" {
		t.Errorf("CREATE_POST_REPORT = %+v", got)
	}
	if l := reports(1, "unresolved_only", true, "limit", 10); len(l) != 1 || l[0].Creator != "carol" {
		t.Errorf("site reports = %+v", l)
	}
	if m := s.call("RESOLVE_COMMENT_REPORT", "community_name", "Test", "report_id", 1, "resolved", true, "person_name", "mod1"); m.Text("creator_name") != "bob" ||
		m.Text("resolver_name") != "mod1" || m.Int("resolved") != 1 {
		t.Errorf("RESOLVE_COMMENT_REPORT = %s", m)
	}
	s.replies("count=2", "BBS_RESOLVE_ITEM_REPORTS", of("Test", p.PostFile, "resolved", true, "person_name", "mod1")...)
	s.fails("couldnt_resolve_report", "RESOLVE_POST_REPORT", "community_name", "Test", "report_id", 99, "resolved", true, "person_name", "mod1")

	// Bans, with their cache in the homes.
	until := time.Now().Unix() + 86400
	muted := filepath.Join(s.home, "home", "s", "spammer", "muted", "b_Test")
	mkdir(t, filepath.Dir(filepath.Dir(muted)))
	oldMuted := mkdir(t, filepath.Join(s.home, "home", "o", "old", "muted"))
	write(t, filepath.Join(oldMuted, "b_Test"), big5uao.Encode(fmt.Sprintf("%d\n舊的\n", until)))
	write(t, filepath.Join(oldMuted, "b_Nowhere"), []byte(fmt.Sprintf("%d\n", until)))
	s.replies("count=1 skipped=1", "BBS_IMPORT_BANS")
	ban := func(person string, ban bool, expires int64, reason string) []any {
		return []any{"community_name", "Test", "person_name", person, "ban", ban, "expires_at", expires, "mod_person_name", "mod1", "reason", reason}
	}
	s.replies("bbs_banned=0", "BAN_FROM_COMMUNITY", ban("spammer", true, until, "廣告")...)
	if b, err := os.ReadFile(muted); err != nil || big5uao.Decode(b) != fmt.Sprintf("%d\n廣告\n", until) {
		t.Errorf("muted file = %q, %v", b, err)
	}
	bans := map[string]protocol.Ban{}
	for _, b := range list[protocol.Ban](s, "community_name", "BBS_LIST_COMMUNITY_BANS", "community_name", "Test") {
		bans[b.Person] = b
	}
	if b := bans["spammer"]; len(bans) != 2 || bans["old"].Community != "Test" || b.Community != "Test" || b.PersonID != 0 ||
		b.ExpiresAt != until || b.ModName != "mod1" || b.Reason != "廣告" {
		t.Errorf("BBS_LIST_COMMUNITY_BANS = %+v", bans)
	}
	// A record of muting made before bof told the kind.
	record := []any{"community_name", "Test", "mod_person_name", "mod1", "bbs_mod_role", "板主", "bbs_text", "pub\n", "bbs_audit_text", "audit\n"}
	s.call("BBS_CREATE_MODLOG", append(record, "bbs_action", "暫停發言: older 3天", "reason", "x")...)
	// The record of the ban has its end, from the ban.
	s.call("BBS_CREATE_MODLOG", append(record, "kind", "mod_ban_from_community", "other_person_name", "spammer",
		"bbs_action", "禁言", "reason", "廣告")...)
	if l := modlog("community_name", "Test", "kind", "mod_ban_from_community", "other_person_name", "SPAMMER", "limit", 1); len(l) != 1 ||
		l[0].ExpiresAt != until {
		t.Errorf("GET_MODLOG ban = %+v", l)
	}
	// Importing again: old records moved into the file after the import come
	// in, those nest.svc has keep what it knew, older mutes get their ends.
	b, _ := os.ReadFile(auditFile)
	write(t, auditFile, append(big5uao.Encode("12/13/2011 12:16 管理人員 暫停發言: pcgay 3650天: 轉錄\n  執行: ply\n"), b...))
	for range 2 {
		s.replies("reports_without_post=0 modlog=5", "BBS_IMPORT_MODERATION", "community_name", "Test", "reset", true)
	}
	all, _ := st.Communities().Moderation().ListModlog(0, 0, 0)
	byAction := map[string]storage.ModlogEntry{}
	for _, e := range all {
		byAction[e.Action] = e
	}
	if len(all) != 5 || all[0].OtherPersonName != "pcgay" || all[0].Expires != all[0].Published+3650*86400 {
		t.Errorf("reset = %+v", all)
	}
	if e := byAction["鎖定文章"]; e.Kind != "mod_lock_post" || e.PostID != p.ID || e.From != "5.6.7.8" {
		t.Errorf("kept = %+v", e)
	}
	if e := byAction["暫停發言: older 3天"]; e.Kind != storage.ModlogBanFromCommunity || e.OtherPersonName != "older" || e.Expires != e.Published+3*86400 {
		t.Errorf("older mute = %+v", e)
	}
	if e := byAction["禁言"]; e.Expires != until {
		t.Errorf("ban = %+v", e)
	}
	write(t, auditFile, b)
	if msg := s.fails("invalid_body_field", "BAN_FROM_COMMUNITY", ban("../x", true, 1, "r")...); msg != "person_name" {
		t.Errorf("a path as the person = %q", msg)
	}
	s.replies("bbs_banned=1", "BAN_FROM_COMMUNITY", ban("spammer", false, 0, "ok")...)
	if _, err := os.Stat(muted); !os.IsNotExist(err) {
		t.Errorf("the cache of a lifted ban stays: %v", err)
	}
	os.Remove(filepath.Join(oldMuted, "b_Test"))
	s.replies("count=1", "BBS_RENDER_BANS")
	if _, err := os.Stat(filepath.Join(oldMuted, "b_Test")); err != nil {
		t.Errorf("not rendered again: %v", err)
	}

	s.call("BBS_LOCK_COMMUNITY", "community_name", "Test", "locked_by", "sysop", "reason", "test")
	s.fails("bbs_community_locked", "CREATE_POST_REPORT", report("dave", "r")...)

	// Without a role, the account is still only for the audit.
	s.call("BBS_CREATE_MODLOG", of("Test", p.PostFile, "kind", "mod_remove_post", "mod_person_id", 77, "mod_person_name", "mod1",
		"bbs_action", "remove post", "reason", "r", "bbs_text", "pub\n", "bbs_audit_text", "audit\n", "bbs_from", "5.6.7.8")...)
	for audit, want := range map[bool]protocol.Modlog{false: {ModRole: "管理人員"}, true: {ModPersonID: 77, ModName: "mod1"}} {
		l := modlog("community_name", "Test", "kind", "mod_remove_post", "limit", 1, "audit", audit)
		if len(l) != 1 || l[0].ModPersonID != want.ModPersonID || l[0].ModName != want.ModName || l[0].ModRole != want.ModRole {
			t.Errorf("GET_MODLOG without a role, audit %v = %+v", audit, l)
		}
	}
}
