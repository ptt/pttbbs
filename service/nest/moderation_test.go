// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pttbbs/big5uao"
	"pttbbs/nest/daemon"
	"pttbbs/nest/model"
	"pttbbs/nest/storage"
)

// legacyReport is a bof_report_t as bof/fs/report.c wrote it before its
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
	tmpDir := t.TempDir()
	bbsHome := filepath.Join(tmpDir, "bbshome")
	boardDir := filepath.Join(bbsHome, "boards", "T", "Test")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}
	st, err := storage.OpenEngine(storage.Config{
		BBSHome:        bbsHome,
		DataDir:        filepath.Join(tmpDir, "data"),
		CacheDir:       "boards",
		CacheSizeMB:    16,
		FilterEncoding: "big5",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sockPath := filepath.Join(tmpDir, "nest.sock")
	srv := daemon.NewServer(daemon.ServerConfig{BBSHome: bbsHome, UnixSocket: sockPath, FilterEncoding: "big5"}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	ipc := func(cmd string, fields ...string) (string, string) {
		t.Helper()
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		payload := strings.Join(fields, "\x00")
		if fields != nil {
			cmd += fmt.Sprintf(" %d", len(payload))
		}
		conn.Write([]byte(cmd + "\n" + payload))
		conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		r := bufio.NewReader(conn)
		line, _ := r.ReadString('\n')
		rest, _ := io.ReadAll(r)
		return strings.TrimSpace(line), string(rest)
	}
	p, err := st.CreatePost(&model.Post{Community: "Test", PostFile: "M.1727800000.A.001", Title: "t",
		CreatorName: "author", CreatedAt: 1727800000, Content: "body\n"})
	if err != nil {
		t.Fatal(err)
	}

	// The files of the board before nest.svc kept them.
	legacyAudit := "11/28/2026 03:39 板主 修改看板設定「評分」不開放 => 開放\n  執行: mod1 (1.2.3.4)\n"
	os.WriteFile(filepath.Join(boardDir, "modlog.audit"), big5uao.Encode(legacyAudit), 0644)
	reports := append(legacyReport(1, 1, 1727800100, 1, 0, "alice", p.PostFile, "標題", "", "廣告"),
		legacyReport(2, 2, 1727800200, 0, 2, "bob", p.PostFile, "標題", "留言", "人身攻擊")...)
	os.WriteFile(filepath.Join(boardDir, "reports"), reports, 0644)

	// The older kind, from older clients, is stored as bbs_mod_hide_post.
	resp, _ := ipc("BBS_CREATE_MODLOG Test mod_lock_post "+p.PostFile+" 0 0 0",
		"mod1", "板主", "", "鎖定文章", "違規", "pub\n", "audit\n  執行: mod1 (5.6.7.8)\n", "5.6.7.8")
	if resp != "OK 1" {
		t.Fatalf("BBS_CREATE_MODLOG = %q", resp)
	}
	rows, _ := st.Communities().Moderation().ListModlog(0, 0, 0)
	if len(rows) != 1 || rows[0].PostID != p.ID || rows[0].Kind != storage.ModlogHidePost || rows[0].From != "5.6.7.8" {
		t.Errorf("modlog = %+v", rows)
	}
	if resp, _ := ipc("BBS_RENDER_MODLOG Test"); resp != "ERR bbs_modlog_not_imported" {
		t.Errorf("render before import = %q", resp)
	}

	if resp, _ := ipc("BBS_IMPORT_MODERATION Test"); resp != "OK 1 2 0" {
		t.Fatalf("BBS_IMPORT_MODERATION = %q", resp)
	}
	if resp, _ := ipc("BBS_IMPORT_MODERATION Test"); resp != "OK - - 0" {
		t.Errorf("second import = %q", resp)
	}
	if resp, _ := ipc("BBS_RENDER_MODLOG Test"); resp != "OK 2 "+fmt.Sprint(len(big5uao.Encode("audit\n  執行: mod1 (5.6.7.8)\n"+legacyAudit))) {
		t.Errorf("BBS_RENDER_MODLOG = %q", resp)
	}
	// The order of the IDs: the record made before the import comes first.
	if b, _ := os.ReadFile(filepath.Join(boardDir, "modlog.audit")); big5uao.Decode(b) != "audit\n  執行: mod1 (5.6.7.8)\n"+legacyAudit {
		t.Errorf("modlog.audit = %q", big5uao.Decode(b))
	}
	rows, _ = st.Communities().Moderation().ListModlog(0, 1, 0)
	if len(rows) != 1 || rows[0].Kind != storage.ModlogLegacy || rows[0].ModPersonName != "mod1" ||
		rows[0].From != "1.2.3.4" || rows[0].ModRole != "板主" || rows[0].Published == 0 {
		t.Errorf("legacy row = %+v", rows)
	}

	// GET_MODLOG, newest first; who and from where only for the audit.
	first, _ := st.Communities().Moderation().ListModlog(0, 0, 1)
	resp, body := ipc("GET_MODLOG Test - 0 - 0 0 0 10 1")
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	want := fmt.Sprintf("1\tbbs_mod_hide_post\t%d\tTest\t0\t0\tmod1\t板主\t\t%d\t0\t鎖定文章\t違規\tpub\\n\taudit\\n  執行: mod1 (5.6.7.8)\\n\t5.6.7.8\t0",
		first[0].Published, p.ID)
	if resp != "OK 2" || len(lines) != 2 || !strings.HasPrefix(lines[0], "2\tbbs_legacy\t") || lines[1] != want {
		t.Errorf("GET_MODLOG = %q, %q", resp, body)
	}
	resp, body = ipc(fmt.Sprintf("GET_MODLOG Test mod_lock_post 0 - %d 0 0 10 0", p.ID))
	if want := fmt.Sprintf("1\tbbs_mod_hide_post\t%d\tTest\t0\t0\t\t板主\t\t%d\t0\t鎖定文章\t違規\tpub\\n\t\t\t0\n", first[0].Published, p.ID); resp != "OK 1" || body != want {
		t.Errorf("GET_MODLOG public = %q, %q", resp, body)
	}
	if resp, body := ipc("GET_MODLOG - - 0 - 0 0 2 0 1"); resp != "OK 1" || !strings.HasPrefix(body, "1\t") {
		t.Errorf("GET_MODLOG before 2 = %q, %q", resp, body)
	}
	if resp, _ := ipc("GET_MODLOG Nowhere - 0 - 0 0 0 0 1"); !strings.HasPrefix(resp, "ERR couldnt_find_community") {
		t.Errorf("GET_MODLOG unknown board = %q", resp)
	}

	resp, body = ipc("LIST_REPORTS Test 0 0 0")
	lines = strings.Split(strings.TrimRight(body, "\n"), "\n")
	if resp != "OK 2 1" || len(lines) != 2 || !strings.HasPrefix(lines[0], "2\t1\t1727800200\t0\t0\t2\t0\t123\t456\tbob\t\tTest\t") ||
		!strings.HasSuffix(lines[0], "\t標題\t留言\t人身攻擊\t0\t0\t") {
		t.Errorf("LIST_REPORTS = %q, %q", resp, body)
	}

	resp, body = ipc("CREATE_COMMENT_REPORT Test "+p.PostFile+" 3 carol 0 1 7 8 5 3600", "t", "罵人", "理由")
	if resp != "OK" || !strings.HasPrefix(body, "2\t2\t") || !strings.Contains(body, "\t3\t1\t7\t8\tcarol\t") {
		t.Errorf("CREATE_COMMENT_REPORT = %q, %q", resp, body)
	}
	if resp, _ := ipc("CREATE_COMMENT_REPORT Test "+p.PostFile+" 3 CAROL 0 1 7 8 5 3600", "t", "罵人", "理由"); resp != "ERR bbs_already_reported" {
		t.Errorf("again = %q", resp)
	}
	if resp, body := ipc("CREATE_POST_REPORT Test "+p.PostFile+" carol 0 0 7 8 5 3600 2 3", "t", "理由", "第二行\n\t第三行"); resp != "OK" ||
		!strings.HasSuffix(body, "\t理由\t2\t3\t第二行\\n\\t第三行\n") {
		t.Errorf("CREATE_POST_REPORT = %q, %q", resp, body)
	}
	if resp, body := ipc("LIST_REPORTS - 1 0 10"); resp != "OK 1 1" || !strings.Contains(body, "\tcarol\t") {
		t.Errorf("site reports = %q, %q", resp, body)
	}
	if resp, body := ipc("RESOLVE_COMMENT_REPORT Test 1 1 mod1"); resp != "OK" || !strings.Contains(body, "\tbob\tmod1\t") {
		t.Errorf("RESOLVE_COMMENT_REPORT = %q, %q", resp, body)
	}
	if resp, _ := ipc("BBS_RESOLVE_ITEM_REPORTS Test " + p.PostFile + " 0 1 mod1"); resp != "OK 2" {
		t.Errorf("BBS_RESOLVE_ITEM_REPORTS = %q", resp)
	}
	if resp, _ := ipc("RESOLVE_POST_REPORT Test 99 1 mod1"); resp != "ERR couldnt_resolve_report" {
		t.Errorf("resolve unknown = %q", resp)
	}

	// Bans, with their cache in the homes.
	until := time.Now().Unix() + 86400
	os.MkdirAll(filepath.Join(bbsHome, "home", "s", "spammer"), 0755)
	os.MkdirAll(filepath.Join(bbsHome, "home", "o", "old", "muted"), 0755)
	os.WriteFile(filepath.Join(bbsHome, "home", "o", "old", "muted", "b_Test"),
		append([]byte(fmt.Sprintf("%d\n", until)), append(big5uao.Encode("舊的"), '\n')...), 0644)
	os.WriteFile(filepath.Join(bbsHome, "home", "o", "old", "muted", "b_Nowhere"), []byte(fmt.Sprintf("%d\n", until)), 0644)
	if resp, _ := ipc("BBS_IMPORT_BANS"); resp != "OK 1 1" {
		t.Errorf("BBS_IMPORT_BANS = %q", resp)
	}
	if resp, _ := ipc(fmt.Sprintf("BAN_FROM_COMMUNITY Test spammer 0 1 %d mod1", until), "廣告"); resp != "OK 0" {
		t.Fatalf("BAN_FROM_COMMUNITY = %q", resp)
	}
	muted := filepath.Join(bbsHome, "home", "s", "spammer", "muted", "b_Test")
	if b, err := os.ReadFile(muted); err != nil || big5uao.Decode(b) != fmt.Sprintf("%d\n廣告\n", until) {
		t.Errorf("muted file = %q, %v", b, err)
	}
	if resp, body := ipc("LIST_COMMUNITY_BANS Test"); resp != "OK 2" || !strings.Contains(body, "Test\tspammer\t0\t") ||
		!strings.Contains(body, "\tmod1\t廣告\n") || !strings.Contains(body, "\told\t") {
		t.Errorf("LIST_COMMUNITY_BANS = %q, %q", resp, body)
	}
	// A record of muting made before bof told the kind.
	if resp, _ := ipc("BBS_CREATE_MODLOG Test - - 0 0 0", "mod1", "板主", "", "暫停發言: older 3天", "x", "pub\n", "audit\n", ""); !strings.HasPrefix(resp, "OK ") {
		t.Fatalf("BBS_CREATE_MODLOG older = %q", resp)
	}
	// The record of the ban has its end, from the ban.
	if resp, _ := ipc("BBS_CREATE_MODLOG Test mod_ban_from_community - 0 0 0",
		"mod1", "板主", "spammer", "禁言", "廣告", "pub\n", "audit\n", ""); !strings.HasPrefix(resp, "OK ") {
		t.Fatalf("BBS_CREATE_MODLOG ban = %q", resp)
	}
	if resp, body := ipc("GET_MODLOG Test mod_ban_from_community 0 SPAMMER 0 0 0 1 0"); resp != "OK 1" ||
		!strings.HasSuffix(body, fmt.Sprintf("\t%d\n", until)) {
		t.Errorf("GET_MODLOG ban = %q, %q", resp, body)
	}
	// Importing again: old records moved into the file after the import come
	// in, those nest.svc has keep what it knew, older mutes get their ends.
	b, _ := os.ReadFile(filepath.Join(boardDir, "modlog.audit"))
	moved := "12/13/2011 12:16 管理人員 暫停發言: pcgay 3650天: 轉錄\n  執行: ply\n"
	os.WriteFile(filepath.Join(boardDir, "modlog.audit"), append(big5uao.Encode(moved), b...), 0644)
	for i := 0; i < 2; i++ {
		if resp, _ := ipc("BBS_IMPORT_MODERATION Test reset"); resp != "OK 5 - 0" {
			t.Errorf("import reset = %q", resp)
		}
	}
	all, _ := st.Communities().Moderation().ListModlog(0, 0, 0)
	byAction := map[string]storage.ModlogEntry{}
	for _, e := range all {
		byAction[e.Action] = e
	}
	if len(all) != 5 || all[0].OtherPersonName != "pcgay" || all[0].Expires != all[0].Published+3650*86400 {
		t.Errorf("reset = %+v", all)
	}
	if e := byAction["鎖定文章"]; e.Kind != storage.ModlogHidePost || e.PostID != p.ID || e.From != "5.6.7.8" {
		t.Errorf("kept = %+v", e)
	}
	if e := byAction["暫停發言: older 3天"]; e.Kind != storage.ModlogBanFromCommunity || e.OtherPersonName != "older" || e.Expires != e.Published+3*86400 {
		t.Errorf("older mute = %+v", e)
	}
	if e := byAction["禁言"]; e.Expires != until {
		t.Errorf("ban = %+v", e)
	}
	os.WriteFile(filepath.Join(boardDir, "modlog.audit"), b, 0644)
	if resp, _ := ipc("BAN_FROM_COMMUNITY Test ../x 0 1 1 mod1", "r"); !strings.HasPrefix(resp, "ERR") {
		t.Errorf("a path as the person = %q", resp)
	}
	if resp, _ := ipc("BAN_FROM_COMMUNITY Test spammer 0 0 0 mod1", "ok"); resp != "OK 1" {
		t.Errorf("lifting = %q", resp)
	}
	if _, err := os.Stat(muted); !os.IsNotExist(err) {
		t.Errorf("the cache of a lifted ban stays: %v", err)
	}
	os.Remove(filepath.Join(bbsHome, "home", "o", "old", "muted", "b_Test"))
	if resp, _ := ipc("BBS_RENDER_BANS -"); resp != "OK 1" {
		t.Errorf("BBS_RENDER_BANS = %q", resp)
	}
	if _, err := os.Stat(filepath.Join(bbsHome, "home", "o", "old", "muted", "b_Test")); err != nil {
		t.Errorf("not rendered again: %v", err)
	}

	if resp, _ := ipc("LOCK_COMMUNITY Test sysop test"); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("LOCK_COMMUNITY = %q", resp)
	}
	if resp, _ := ipc("CREATE_POST_REPORT Test "+p.PostFile+" dave 0 0 7 8 5 3600 0 0", "t", "r", ""); !strings.HasPrefix(resp, "ERR bbs_community_locked") {
		t.Errorf("report into a locked board = %q", resp)
	}

	// Without a role, the account is still only for the audit.
	ipc("BBS_CREATE_MODLOG Test mod_remove_post "+p.PostFile+" 0 77 0", "mod1", "", "", "remove post", "r", "pub\n", "audit\n", "5.6.7.8")
	for audit, want := range map[string]string{"0": "\t0\t\t管理人員\t", "1": "\t77\tmod1\t\t"} {
		if resp, body := ipc("GET_MODLOG Test mod_remove_post 0 - 0 0 0 1 " + audit); resp != "OK 1" || !strings.Contains(body, want) {
			t.Errorf("GET_MODLOG without a role, audit %s = %q, %q, want %q", audit, resp, body, want)
		}
	}
}
