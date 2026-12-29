// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

import (
	"strings"
	"testing"

	"bof-site/big5uao"
	"bof/service/nest/storage"
)

func TestParseLegacyModlog(t *testing.T) {
	text := "old line from before the modlog\n" +
		"11/28/2026 03:39 板主 刪除文章: 廣告\n  文章: 11/28 a t\n  執行: mod1 (1.2.3.4)\n" +
		"11/29/2026 10:00 板主 編輯管理紀錄\n  執行: mod2 (5.6.7.8)\n" +
		"10/24/2010 15:57 管理人員 暫停發言: u 7天: x\n  執行: YU0121\n"
	got := ParseLegacyModlog(big5uao.Encode(text), true)
	if len(got) != 4 {
		t.Fatalf("got %d records: %+v", len(got), got)
	}
	if got[0].AuditText != "old line from before the modlog\n" || got[0].Published != 0 {
		t.Errorf("orphan = %+v", got[0])
	}
	if r := got[1]; r.Kind != storage.ModlogLegacy || r.ModRole != "板主" || r.Action != "刪除文章: 廣告" ||
		r.ModPersonName != "mod1" || r.From != "1.2.3.4" || r.Published == 0 ||
		r.AuditText != "11/28/2026 03:39 板主 刪除文章: 廣告\n  文章: 11/28 a t\n  執行: mod1 (1.2.3.4)\n" {
		t.Errorf("record = %+v", r)
	}
	if got[2].Kind != storage.ModlogEdit {
		t.Errorf("edit = %+v", got[2])
	}
	if r := got[3]; r.ModPersonName != "YU0121" || r.From != "" || r.Kind != storage.ModlogBanFromCommunity ||
		r.OtherPersonName != "u" || r.Undo || r.Expires != r.Published+7*86400 {
		t.Errorf("mute = %+v", r)
	}
	if ParseLegacyModlog(nil, true) != nil {
		t.Error("empty file has records")
	}
}

func TestParseLegacyReportsSize(t *testing.T) {
	if _, err := ParseLegacyReports(make([]byte, 577), true); err == nil {
		t.Error("a file of another size was read")
	}
	if r, err := ParseLegacyReports(make([]byte, 592), true); err != nil || len(r) != 0 {
		t.Errorf("an empty record = %+v, %v", r, err)
	}
	rec := make([]byte, 976)
	rec[20] = 1
	copy(rec[48:], "alice")
	copy(rec[80:], "M.1.A.001")
	long := strings.Repeat("x", 300)
	copy(rec[448:960], long)
	copy(rec[960:976], "Test")
	if r, err := ParseLegacyReports(rec, false); err != nil || len(r) != 1 || r[0].Reason != long {
		t.Errorf("a record with the longer reason = %+v, %v", r, err)
	}
	rec = append(rec, make([]byte, 2008-976)...)
	rec[976], rec[980] = 3, 4
	copy(rec[984:], "line 3\nline 4")
	if r, err := ParseLegacyReports(rec, false); err != nil || len(r) != 1 || r[0].LineFrom != 3 ||
		r[0].LineTo != 4 || r[0].OriginalPostBody != "line 3\nline 4" {
		t.Errorf("a record with lines = %+v, %v", r, err)
	}
}

func TestFillModlogBan(t *testing.T) {
	ban := func(person string) *storage.CommunityBan {
		if person == "now" {
			return &storage.CommunityBan{PersonName: "now", Published: 1000, Expires: 9999}
		}
		return nil
	}
	for _, c := range []struct {
		in      storage.ModlogEntry
		changed bool
		want    storage.ModlogEntry
	}{
		// The ban in effect made by this record gives the end.
		{storage.ModlogEntry{Kind: storage.ModlogBanFromCommunity, Published: 1001, OtherPersonName: "now", Action: "暫停發言: now 3天"},
			true, storage.ModlogEntry{Kind: storage.ModlogBanFromCommunity, Published: 1001, OtherPersonName: "now", Expires: 9999}},
		// A ban made long after this record does not.
		{storage.ModlogEntry{Kind: storage.ModlogLegacy, Published: 100, Action: "暫停發言: now 1天: 理由"},
			true, storage.ModlogEntry{Kind: storage.ModlogBanFromCommunity, Published: 100, OtherPersonName: "now", Expires: 100 + 86400}},
		{storage.ModlogEntry{Kind: storage.ModlogLegacy, Published: 100, Action: "開放發言: old 原剩-1天"},
			true, storage.ModlogEntry{Kind: storage.ModlogBanFromCommunity, Published: 100, OtherPersonName: "old", Undo: true}},
		// Filled already, or not about muting.
		{storage.ModlogEntry{Kind: storage.ModlogBanFromCommunity, Published: 100, OtherPersonName: "old", Expires: 5, Action: "暫停發言: old 1天"},
			false, storage.ModlogEntry{Kind: storage.ModlogBanFromCommunity, Published: 100, OtherPersonName: "old", Expires: 5}},
		{storage.ModlogEntry{Kind: storage.ModlogLegacy, Action: "刪除文章: 暫停發言: x 1天"}, false, storage.ModlogEntry{Kind: storage.ModlogLegacy}},
		{storage.ModlogEntry{Kind: storage.ModlogRemovePost, Action: "暫停發言: x 1天"}, false, storage.ModlogEntry{Kind: storage.ModlogRemovePost}},
	} {
		e := c.in
		changed := FillModlogBan(&e, ban)
		c.want.Action = c.in.Action
		if changed != c.changed || e != c.want {
			t.Errorf("FillModlogBan(%+v) = %v, %+v", c.in, changed, e)
		}
		if changed && FillModlogBan(&e, ban) {
			t.Errorf("FillModlogBan(%+v) changed it again", c.in)
		}
	}
}
