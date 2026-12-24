// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"slices"
	"testing"
	"time"

	"pttbbs/nest/model"
)

func openTestModeration(t *testing.T) *ModerationStore {
	t.Helper()
	m, err := OpenModerationStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenModerationStore: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	return m
}

func TestModlogText(t *testing.T) {
	m := openTestModeration(t)
	add := func(cid int64, text, audit string) {
		t.Helper()
		if _, err := m.AddModlog(&ModlogEntry{CommunityID: cid, Action: "a", Text: text, AuditText: audit}); err != nil {
			t.Fatal(err)
		}
	}
	add(1, "pub1\n", "aud1\n  by: x (1.2.3.4)\n")
	add(2, "other\n", "other\n")
	add(1, "", "aud2")
	if s, n, _ := m.ModlogText(1, false); s != "pub1\n" || n != 1 {
		t.Errorf("public = %q, %d", s, n)
	}
	if s, n, _ := m.ModlogText(1, true); s != "aud1\n  by: x (1.2.3.4)\naud2\n" || n != 2 {
		t.Errorf("audit = %q, %d", s, n)
	}
	rows, err := m.ListModlog(1, 0, 0)
	if err != nil || len(rows) != 2 || rows[0].Kind != ModlogOther || rows[1].ID <= rows[0].ID {
		t.Errorf("ListModlog = %+v, %v", rows, err)
	}
	if _, err := m.AddModlog(&ModlogEntry{}); err == nil {
		t.Error("AddModlog without community succeeded")
	}
	all, _ := m.ListModlog(0, 1, 0)
	if len(all) != 2 || all[0].CommunityID != 2 || all[1].ID != 3 {
		t.Errorf("ListModlog(all, after 1) = %+v", all)
	}
}

func TestGetModlog(t *testing.T) {
	m := openTestModeration(t)
	for _, e := range []ModlogEntry{
		{CommunityID: 1, Kind: ModlogRemovePost, ModPersonID: 7, PostID: 10},
		{CommunityID: 2, Kind: "mod_ban_from_community", OtherPersonName: "Spammer"},
		{CommunityID: 1, Kind: ModlogHidePost, PostID: 10},
		{CommunityID: 1, Kind: ModlogHidePost, PostID: 11},
		{CommunityID: 1, Kind: "mod_ban_from_community", OtherPersonName: "spammer", Undo: true},
	} {
		if _, err := m.AddModlog(&e); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(q ModlogQuery) []int64 {
		t.Helper()
		rows, err := m.GetModlog(q)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, e := range rows {
			out = append(out, e.ID)
		}
		return out
	}
	for _, c := range []struct {
		q    ModlogQuery
		want string
	}{
		{ModlogQuery{}, "[5 4 3 2 1]"},
		{ModlogQuery{Limit: 2}, "[5 4]"},
		{ModlogQuery{BeforeID: 4, Limit: 2}, "[3 2]"},
		{ModlogQuery{CommunityID: 1}, "[5 4 3 1]"},
		{ModlogQuery{CommunityID: 1, BeforeID: 3}, "[1]"},
		{ModlogQuery{Kind: ModlogHidePost}, "[4 3]"},
		{ModlogQuery{OtherPersonName: "SPAMMER"}, "[5 2]"},
		{ModlogQuery{CommunityID: 1, PostID: 10}, "[3 1]"},
		{ModlogQuery{ModPersonID: 7}, "[1]"},
		{ModlogQuery{CommunityID: 3}, "[]"},
	} {
		if got := fmt.Sprint(ids(c.q)); got != c.want {
			t.Errorf("GetModlog(%+v) = %s, want %s", c.q, got, c.want)
		}
	}
}

// Records of mod_lock_post become bbs_mod_hide_post once, at the first open.
func TestConvertLockPost(t *testing.T) {
	dir := t.TempDir()
	m, err := OpenModerationStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.AddModlog(&ModlogEntry{CommunityID: 1, Kind: ModlogRemovePost, PostID: 9})
	m.AddModlog(&ModlogEntry{CommunityID: 1, Kind: ModlogHidePost, PostID: 10, ModPersonName: "mod1"})
	m.AddModlog(&ModlogEntry{CommunityID: 1, Kind: ModlogHidePost, PostID: 10, Undo: true})
	// As older nest.svc wrote them, before the mark.
	old := `{"id":2,"kind":"mod_lock_post","published":1,"community_id":1,"mod_person_name":"mod1","post_id":10,"bbs_text":"x"}`
	m.db.Set(modlogKey(1, 2), []byte(old), nil)
	m.db.Set(modlogKey(1, 3), []byte(`{"id":3,"kind":"mod_lock_post","published":2,"community_id":1,"post_id":10,"bbs_undo":true}`), nil)
	m.db.Delete(key('M', ModlogHidePost), nil)
	m.Close()

	if m, err = OpenModerationStore(dir); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.get(modlogKey(1, 2)); string(v) != strings.Replace(old, "mod_lock_post", ModlogHidePost, 1) {
		t.Errorf("converted = %s", v)
	}
	if rows, _ := m.GetModlog(ModlogQuery{Kind: ModlogHidePost}); len(rows) != 2 {
		t.Errorf("hidden = %+v", rows)
	}
	if v, _ := m.get(modlogKey(1, 1)); !strings.Contains(string(v), `"kind":"mod_remove_post"`) {
		t.Errorf("other = %s", v)
	}
	// Only once: a later one stays (no client writes it any more).
	m.db.Set(modlogKey(1, 3), []byte(`{"id":3,"kind":"mod_lock_post","community_id":1}`), nil)
	m.Close()
	if m, err = OpenModerationStore(dir); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if v, _ := m.get(modlogKey(1, 3)); !strings.Contains(string(v), "mod_lock_post") {
		t.Errorf("converted again = %s", v)
	}
	if ModlogKind("mod_lock_post") != ModlogHidePost || ModlogKind("x") != "x" {
		t.Error("ModlogKind")
	}
}

// A record not yet converted is listed, and found, by the person ID.
func TestGetModlogOldPerson(t *testing.T) {
	old, pid := model.MakePersonID(3, 1600000000), model.PersonOf(42)
	model.SetPersonForms(testForms{old: pid})
	defer model.SetPersonForms(nil)
	m := openTestModeration(t)
	if _, err := m.AddModlog(&ModlogEntry{CommunityID: 1, Kind: ModlogRemovePost, ModPersonID: uint64(old)}); err != nil {
		t.Fatal(err)
	}
	rows, err := m.GetModlog(ModlogQuery{ModPersonID: uint64(pid)})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ModPersonID != uint64(pid) {
		t.Errorf("GetModlog by person ID = %+v, want the record with %d", rows, uint64(pid))
	}
}

// The IDs go on after a restart.
func TestModlogReopen(t *testing.T) {
	dir := t.TempDir()
	m, err := OpenModerationStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.AddModlog(&ModlogEntry{CommunityID: 1})
	m.CreateReport(&Report{Type: ReportPost, CommunityID: 1, CreatorName: "a", PostFile: "M.1.A.001", Reason: "x"}, 0, 0)
	m.Close()
	if m, err = OpenModerationStore(dir); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if id, _ := m.AddModlog(&ModlogEntry{CommunityID: 1}); id != 2 {
		t.Errorf("ID after reopen = %d", id)
	}
	r := &Report{Type: ReportPost, CommunityID: 1, CreatorName: "b", PostFile: "M.1.A.001", Reason: "x"}
	if err := m.CreateReport(r, 0, 0); err != nil || r.ID != 2 {
		t.Errorf("report after reopen = %d, %v", r.ID, err)
	}
}

func TestResolveItemReports(t *testing.T) {
	m := openTestModeration(t)
	add := func(typ int, who, file string, floor int) {
		t.Helper()
		r := &Report{Type: typ, CommunityID: 1, CreatorName: who, PostFile: file, Floor: floor, Reason: "x"}
		if err := m.CreateReport(r, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	add(ReportPost, "a", "M.1.A.001", 0)
	add(ReportPost, "b", "M.1.A.001", 0)
	add(ReportComment, "a", "M.1.A.001", 2)
	add(ReportComment, "a", "M.1.A.001", 3)
	add(ReportPost, "a", "M.2.A.002", 0)
	if n, err := m.ResolveItemReports(1, "M.1.A.001", 3, true, "mod"); err != nil || n != 1 {
		t.Errorf("one comment = %d, %v", n, err)
	}
	if n, _ := m.ResolveItemReports(1, "M.1.A.001", 0, true, "mod"); n != 3 {
		t.Errorf("the post = %d", n)
	}
	if n, _ := m.ResolveItemReports(2, "M.2.A.002", 0, true, "mod"); n != 0 {
		t.Errorf("another community = %d", n)
	}
	_, open, _ := m.ListReports(1, false, 0, 0)
	if open != 1 {
		t.Errorf("open = %d", open)
	}
	if n, _ := m.ResolveItemReports(1, "M.1.A.001", 2, false, "mod"); n != 1 {
		t.Errorf("reopened = %d", n)
	}
}

func TestReports(t *testing.T) {
	m := openTestModeration(t)
	post := func(cid int64, who, file string, at int64, siteRule bool) (*Report, error) {
		r := &Report{Type: ReportPost, CommunityID: cid, CreatorName: who, PostFile: file,
			Reason: "spam", Published: at, ViolatesInstanceRules: siteRule}
		return r, m.CreateReport(r, 3, 3600)
	}
	r1, err := post(1, "alice", "M.1.A.001", 1000, false)
	if err != nil || r1.ID != 1 {
		t.Fatalf("CreateReport = %+v, %v", r1, err)
	}
	if _, err := post(1, "ALICE", "M.1.A.001", 1001, false); !errors.Is(err, ErrAlreadyReported) {
		t.Errorf("second open report: %v", err)
	}
	c := &Report{Type: ReportComment, CommunityID: 1, CreatorName: "alice", PostFile: "M.1.A.001",
		Floor: 3, OriginalCommentText: "hi", Reason: "rude", Published: 1002}
	if err := m.CreateReport(c, 3, 3600); err != nil || c.ID != 1 {
		t.Fatalf("comment report = %+v, %v", c, err)
	}
	if _, err := post(1, "alice", "M.2.A.002", 1003, true); err != nil {
		t.Fatal(err)
	}
	if _, err := post(1, "alice", "M.3.A.003", 1004, false); !errors.Is(err, ErrRateLimited) {
		t.Errorf("rate limit: %v", err)
	}
	if _, err := post(1, "alice", "M.3.A.003", 1000+3601, false); err != nil {
		t.Errorf("after the window: %v", err)
	}
	if _, err := post(2, "bob", "M.9.A.009", 1005, true); err != nil {
		t.Fatal(err)
	}

	list, unresolved, err := m.ListReports(1, false, 0, 0)
	// The one against the rules of the site is only for the site.
	if err != nil || len(list) != 3 || unresolved != 3 {
		t.Fatalf("ListReports = %d, %d, %v", len(list), unresolved, err)
	}
	if list[0].PostFile != "M.3.A.003" || list[2].ID != 1 || list[2].Type != ReportPost {
		t.Errorf("order: %+v", list)
	}
	if list[1].Type != ReportComment || list[1].Floor != 3 || list[1].OriginalCommentText != "hi" {
		t.Errorf("comment report: %+v", list[1])
	}
	site, _, _ := m.ListReports(0, false, 0, 0)
	if len(site) != 2 || site[0].CommunityID != 2 {
		t.Errorf("site reports: %+v", site)
	}
	if page, _, _ := m.ListReports(1, false, 1, 2); len(page) != 2 || page[0].Type != ReportComment {
		t.Errorf("page: %+v", page)
	}

	counts, err := m.ListOpenReports()
	if want := []OpenReports{{CommunityID: 1, Posts: 2, Comments: 1, SitePosts: 1}, {CommunityID: 2, SitePosts: 1}}; err != nil ||
		!slices.Equal(counts, want) {
		t.Errorf("ListOpenReports = %+v, %v", counts, err)
	}

	if _, err := m.ResolveReport(ReportPost, 1, 2, true, "mod"); !errors.Is(err, ErrReportNotFound) {
		t.Errorf("resolve in another community: %v", err)
	}
	r, err := m.ResolveReport(ReportPost, 1, 1, true, "mod")
	if err != nil || !r.Resolved || r.ResolverName != "mod" || r.Updated == 0 {
		t.Errorf("ResolveReport = %+v, %v", r, err)
	}
	if counts, _ := m.ListOpenReports(); len(counts) != 2 || counts[0].Posts != 1 {
		t.Errorf("ListOpenReports after resolving = %+v", counts)
	}
	open, unresolved, _ := m.ListReports(1, true, 0, 0)
	if len(open) != 2 || unresolved != 2 {
		t.Errorf("unresolved = %d, %d", len(open), unresolved)
	}
	// Resolved, so it may be reported again.
	if _, err := post(1, "alice", "M.1.A.001", 9000, false); err != nil {
		t.Errorf("report again: %v", err)
	}
	if r, _ := m.ResolveReport(ReportPost, 1, 1, false, "mod"); r.Resolved || r.ResolverName != "" {
		t.Errorf("reopened: %+v", r)
	}
}

func TestModerationImportOnce(t *testing.T) {
	m := openTestModeration(t)
	if err := m.ImportModlog(1, []ModlogEntry{{Kind: ModlogLegacy, AuditText: "x\n"}}); err != nil {
		t.Fatal(err)
	}
	if err := m.ImportModlog(1, nil); !errors.Is(err, ErrAlreadyImported) {
		t.Errorf("second import: %v", err)
	}
	reports := []Report{{Type: ReportPost, CreatorName: "a", PostFile: "M.1.A.001", Reason: "r",
		Published: 5, Resolved: true, ResolverName: "m"}}
	if err := m.ImportReports(1, reports); err != nil {
		t.Fatal(err)
	}
	if ok, _ := m.Imported(1, "reports"); !ok {
		t.Error("not marked imported")
	}
	if r, err := m.GetReport(ReportPost, reports[0].ID); err != nil || !r.Resolved || r.Published != 5 {
		t.Errorf("imported report = %+v, %v", r, err)
	}
	st, _ := m.Stats()
	if st.Modlog != 1 || st.PostReports != 1 || st.Unresolved != 0 {
		t.Errorf("Stats = %+v", st)
	}
}

func TestBackupHasModeration(t *testing.T) {
	e, dir := openTestEngine(t)
	if _, err := e.Communities().Moderation().AddModlog(&ModlogEntry{CommunityID: 1, AuditText: "x"}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "bk")
	if _, err := e.Backup(dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, ModerationDBName)); err != nil {
		t.Errorf("no %s in the backup: %v", ModerationDBName, err)
	}
	m, err := OpenModerationStore(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if st, _ := m.Stats(); st.Modlog != 1 {
		t.Errorf("backup has %d modlog rows", st.Modlog)
	}
}

func TestCommunityBans(t *testing.T) {
	m := openTestModeration(t)
	future := time.Now().Unix() + 3600
	if had, err := m.BanFromCommunity(CommunityBan{CommunityID: 1, PersonName: "Spam", Expires: future, Reason: "ad"}, true); err != nil || had {
		t.Fatalf("ban = %v, %v", had, err)
	}
	m.BanFromCommunity(CommunityBan{CommunityID: 2, PersonName: "spam", Expires: future}, true)
	m.BanFromCommunity(CommunityBan{CommunityID: 1, PersonName: "old", Expires: time.Now().Unix() - 1}, true)
	if b, _ := m.GetCommunityBan(1, "SPAM"); b == nil || b.Reason != "ad" {
		t.Errorf("GetCommunityBan = %+v", b)
	}
	if b, _ := m.GetCommunityBan(1, "old"); b != nil {
		t.Errorf("an ended ban is in effect: %+v", b)
	}
	if l, _ := m.ListCommunityBans(1, ""); len(l) != 1 || l[0].PersonName != "Spam" {
		t.Errorf("bans of 1 = %+v", l)
	}
	if l, _ := m.ListCommunityBans(0, "spam"); len(l) != 2 {
		t.Errorf("bans of spam = %+v", l)
	}
	if had, _ := m.BanFromCommunity(CommunityBan{CommunityID: 1, PersonName: "spam"}, false); !had {
		t.Error("lifting did not see the ban")
	}
	if l, _ := m.ListCommunityBans(0, "spam"); len(l) != 1 || l[0].CommunityID != 2 {
		t.Errorf("after lifting = %+v", l)
	}
	if _, err := m.BanFromCommunity(CommunityBan{CommunityID: 1, PersonName: "x"}, true); err == nil {
		t.Error("a ban without an end")
	}
	if err := m.ImportBans([]CommunityBan{{CommunityID: 3, PersonName: "imp", Expires: future}, {CommunityID: 3, PersonName: "gone", Expires: 5}}); err != nil {
		t.Fatal(err)
	}
	if err := m.ImportBans(nil); !errors.Is(err, ErrAlreadyImported) {
		t.Errorf("second import: %v", err)
	}
	if l, _ := m.ListCommunityBans(3, ""); len(l) != 1 {
		t.Errorf("imported = %+v", l)
	}
}
