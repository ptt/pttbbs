// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"bof/lib/flags"
	"bof/service/nest/model"
)

// testForms knows the persons of a few accounts (old forms).
type testForms map[model.PersonID]model.PersonID

func (f testForms) Norm(p model.PersonID) model.PersonID {
	if n, ok := f[p]; ok {
		return n
	}
	return p
}

func (f testForms) Old(p model.PersonID) model.PersonID {
	for old, n := range f {
		if n == p {
			return old
		}
	}
	return 0
}

type failingForms struct{ err error }

func (f failingForms) Norm(p model.PersonID) model.PersonID            { return p }
func (f failingForms) Old(model.PersonID) model.PersonID               { return 0 }
func (f failingForms) NormErr(p model.PersonID) (model.PersonID, error) { return p, f.err }

// Known old forms become PersonOf(id), confirmed-unknown old forms and
// legacy anonymous (firstlogin 0) become 0 with a reversible gzip log.
func TestConvertPersons(t *testing.T) {
	alice := model.MakePersonID(3, 1600000000)
	bob := model.MakePersonID(4, 1600000001)
	gone1 := model.MakePersonID(5, 1500000000)
	gone2 := model.MakePersonID(6, 1500000002)
	anonOld := model.MakePersonID(7, 0)
	alicePID, bobPID := model.PersonOf(42), model.PersonOf(43)
	e, _ := openTestEngine(t)

	// Written before person IDs.
	p, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.1.A.001", Title: "t",
		CreatorName: "alice", CreatorID: alice, Content: "body"})
	if err != nil {
		t.Fatal(err)
	}
	pGone, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.2.A.002", Title: "gone",
		CreatorName: "gone1", CreatorID: gone1, Content: "body"})
	if err != nil {
		t.Fatal(err)
	}
	pAnon, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.3.A.003", Title: "anon",
		CreatorName: "Anonymous.", CreatorID: anonOld, Content: "body"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddComment(&model.Comment{PostID: p.ID, CreatorName: "bob", CreatorID: bob,
		Content: "hi", CreatedAt: 1700000000}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddComment(&model.Comment{PostID: p.ID, CreatorName: "gone1", CreatorID: gone1,
		Content: "bye", CreatedAt: 1700000001}); err != nil {
		t.Fatal(err)
	}
	// Multiple unrecognized voters on the same post must not overwrite each other.
	for _, v := range []struct {
		name string
		id   model.PersonID
	}{{"alice", alice}, {"bob", bob}, {"gone1", gone1}, {"gone2", gone2}} {
		if _, _, err := e.VotePost(p.ID, v.name, v.id, model.VoteUp, 1700000010, ""); err != nil {
			t.Fatal(err)
		}
	}

	// Moderators: alice by both forms, bob known, gone1 unknown.
	if _, err := e.reg.Upsert(&model.Community{Name: "Board", BID: 7, Moderators: []model.CommunityModerator{
		{PersonID: alice, PersonName: "alice"}, {PersonID: alicePID, PersonName: "alice"},
		{PersonID: bob, PersonName: "bob"}, {PersonID: gone1, PersonName: "gone1"}}}); err != nil {
		t.Fatal(err)
	}

	// Simulate a site that already completed stage 1 ("person_id").
	if err := e.reg.setMeta(metaPersons, personsConverted); err != nil {
		t.Fatal(err)
	}
	if _, err := e.metaDB.Exec(convertSchema); err != nil {
		t.Fatal(err)
	}
	if err := e.saveConvertProgress("meta", nil, true); err != nil {
		t.Fatal(err)
	}
	if ok, _ := e.reg.PersonsConverted(); ok {
		t.Fatal("stage 1 must not satisfy stage 2 PersonsConverted")
	}

	// Safety: missing PersonForms must fail and never write 0.
	model.SetPersonForms(nil)
	if _, err := e.ConvertPersons(context.Background(), ConvertOptions{Batch: 2}); err == nil {
		t.Fatal("ConvertPersons without PersonForms must fail")
	}
	// Safety: lookup error must fail and never write 0.
	model.SetPersonForms(failingForms{err: errors.New("person.svc unavailable")})
	if _, err := e.ConvertPersons(context.Background(), ConvertOptions{Batch: 2}); err == nil {
		t.Fatal("ConvertPersons with failing PersonForms must fail")
	}
	if got, _ := e.GetPostMeta(pGone.ID); got.CreatorID != gone1 {
		t.Fatalf("failed conversion must not zero post: got %d, want %d", got.CreatorID, gone1)
	}

	// CountPersons before conversion.
	before, err := e.CountPersons(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	findRow := func(rows []PersonCountRow, store, field string) PersonCountRow {
		for _, r := range rows {
			if r.Store == store && r.Field == field {
				return r
			}
		}
		return PersonCountRow{}
	}
	if r := findRow(before, "meta:posts", "creator_id"); r.OldWithFL != 2 || r.OldAnon != 1 {
		t.Fatalf("CountPersons before meta:posts = %+v", r)
	}

	model.SetPersonForms(testForms{alice: alicePID, bob: bobPID})
	defer model.SetPersonForms(nil)

	// One vote per person: bob by person ID changes his old vote.
	if up, down, _ := e.VotePost(p.ID, "bob", bobPID, model.VoteDown, 0, ""); up != -1 || down != 1 {
		t.Errorf("bob's vote again = %d, %d; want -1, 1", up, down)
	}

	// Pause mid-run via context cancel, then resume.
	ctx, cancel := context.WithCancel(context.Background())
	steps := 0
	st1, err := e.ConvertPersons(ctx, ConvertOptions{
		Batch: 1,
		Progress: func(ConvertStatus) {
			steps++
			if steps == 2 {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancel, got %+v, %v", st1, err)
	}

	// Resume to completion.
	st2, err := e.ConvertPersons(context.Background(), ConvertOptions{Batch: 2})
	if err != nil || !st2.Done {
		t.Fatalf("ConvertPersons resume = %+v, %v", st2, err)
	}
	if ok, _ := e.reg.PersonsConverted(); !ok {
		t.Error("not marked converted")
	}
	var logs []string
	for _, pth := range []string{st1.ZeroLog, st2.ZeroLog} {
		if pth != "" {
			if _, err := os.Stat(pth); err != nil {
				t.Fatalf("zero log missing %s: %v", pth, err)
			}
			logs = append(logs, pth)
		}
	}
	if len(logs) == 0 {
		t.Fatal("expected gzip zero log file")
	}

	// Verify converted values without PersonForms.
	model.SetPersonForms(nil)
	if got, _ := e.GetPostMeta(p.ID); got.CreatorID != alicePID {
		t.Errorf("converted post creator %d, want %d", got.CreatorID, alicePID)
	}
	if got, _ := e.GetPostMeta(pGone.ID); got.CreatorID != 0 {
		t.Errorf("gone post creator %d, want 0", got.CreatorID)
	}
	if got, _ := e.GetPostMeta(pAnon.ID); got.CreatorID != 0 {
		t.Errorf("anon post creator %d, want 0", got.CreatorID)
	}
	cs, _ := e.GetComments(p.ID, 0, 10)
	if len(cs) != 2 || cs[0].CreatorID != bobPID || cs[1].CreatorID != 0 {
		t.Errorf("converted comments %d %d", cs[0].CreatorID, cs[1].CreatorID)
	}
	votes, _ := e.GetVotes(p.ID)
	byName := map[string]*model.VoteRecord{}
	for _, v := range votes {
		byName[v.PersonName] = v
	}
	if len(votes) != 4 || byName["alice"].PersonID != alicePID || byName["bob"].PersonID != bobPID ||
		byName["bob"].Vote != model.VoteDown || byName["gone1"].PersonID != 0 || byName["gone2"].PersonID != 0 {
		t.Errorf("converted votes len=%d %+v", len(votes), byName)
	}

	// CountPersons after conversion: zero old-format remaining!
	after, err := e.CountPersons(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range after {
		if r.OldWithFL != 0 || r.OldAnon != 0 {
			t.Errorf("CountPersons after still has old format: %+v", r)
		}
	}

	// Restore from gzip logs and verify old values are back.
	restored, err := e.RestoreZeroedPersons(context.Background(), logs)
	if err != nil || restored == 0 {
		t.Fatalf("RestoreZeroedPersons = %d, %v", restored, err)
	}
	if ok, _ := e.reg.PersonsConverted(); ok {
		t.Error("restore should clear stage 2 done flag")
	}
	if got, _ := e.GetPostMeta(pGone.ID); got.CreatorID != gone1 {
		t.Errorf("restored gone post creator = %d, want %d", got.CreatorID, gone1)
	}
	// Legacy anonymous post must NEVER be logged or restored.
	if got, _ := e.GetPostMeta(pAnon.ID); got.CreatorID != 0 {
		t.Errorf("anon post creator must stay 0 after restore, got %d", got.CreatorID)
	}
	cs, _ = e.GetComments(p.ID, 0, 10)
	if cs[1].CreatorID != gone1 {
		t.Errorf("restored gone comment creator = %d, want %d", cs[1].CreatorID, gone1)
	}
	votes, _ = e.GetVotes(p.ID)
	byName = map[string]*model.VoteRecord{}
	for _, v := range votes {
		byName[v.PersonName] = v
	}
	if byName["gone1"].PersonID != gone1 || byName["gone2"].PersonID != gone2 {
		t.Errorf("restored votes = %+v %+v", byName["gone1"], byName["gone2"])
	}
}

func TestConvertText(t *testing.T) {
	model.SetPersonForms(testForms{model.MakePersonID(3, 1600000000): model.PersonOf(42)})
	defer model.SetPersonForms(nil)
	in := "CreatorName: a\nCreatorID: 6871947673600000003\nModPersonID: 0\n\nCreatorID: 6871947673600000003\n"
	out, changed, zrecs, err := convertText([]byte(in))
	want := "CreatorName: a\nCreatorID: 9223372036854775850\nModPersonID: 0\n\nCreatorID: 6871947673600000003\n"
	if err != nil || !changed || len(zrecs) != 0 || string(out) != want {
		t.Errorf("convertText = %q, %v, %v, %v", out, changed, zrecs, err)
	}
	if _, changed, _, _ := convertText([]byte(want)); changed {
		t.Error("converted twice")
	}
	// Legacy anonymous (firstlogin 0) becomes 0 and is NEVER logged in zrecs.
	in = "CreatorName: Anonymous.\nCreatorID: 3\nCreatedAt: 1700000000\n\n"
	if out, changed, zrecs, err := convertText([]byte(in)); err != nil || !changed || len(zrecs) != 0 ||
		string(out) != "CreatorName: Anonymous.\nCreatorID: 0\nCreatedAt: 1700000000\n\n" {
		t.Errorf("convertText anonymous = %q, %v, %+v, %v", out, changed, zrecs, err)
	}
	// Unrecognized old form becomes 0.
	in = "CreatorName: gone\nCreatorID: 6871947673600000099\n\n"
	if out, changed, zrecs, err := convertText([]byte(in)); err != nil || !changed || len(zrecs) != 1 ||
		string(out) != "CreatorName: gone\nCreatorID: 0\n\n" {
		t.Errorf("convertText unknown = %q, %v, %+v, %v", out, changed, zrecs, err)
	}
	j, changed, _, err := convertJSON([]byte(`{"person_id":6871947673600000003,"x":1}`))
	if err != nil || !changed || string(j) != `{"person_id":9223372036854775850,"x":1}` {
		t.Errorf("convertJSON = %s, %v", j, err)
	}
}

// Legacy anonymous posts no longer pack creator_id into .DIR multi.
func TestPackMultiAnonymous(t *testing.T) {
	p := &model.Post{CreatorID: model.MakePersonID(3, 0), CreatedAt: 1700000000, Money: 0}
	if got := p.PackMulti(); got != 0 {
		t.Errorf("PackMulti = %#x, want 0", got)
	}
}

// ConvertPersons scrubs anonymous real author IDs from Pebble and history
// (both post-sunset_anonymous SQLite-only state and pre-sunset 0x80 state),
// never logs anonymous author IDs, and prevents RebuildSQLiteFromPebble from
// bringing them back.
func TestConvertPersonsScrubsAnonymous(t *testing.T) {
	e, _ := openTestEngine(t)
	real1, real2 := model.PersonOf(999), model.PersonOf(888)
	gone := model.MakePersonID(5, 1500000000)

	// Case 1: sunset_anonymous.py already zeroed SQLite, but Pebble + history still leak real1.
	p1, err := e.CreatePost(&model.Post{
		Community: "Board", PostFile: "M.100.A.001", Title: "sunset-leaked",
		CreatorName: "foo", CreatorID: real1, Filemode: flags.PostBBSLegacyAnonymous,
		CreatedAt: 1700000100, Content: "v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.UpdatePost(p1.ID, "", "v2", "foo", real1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.metaDB.Exec(`UPDATE posts SET creator_id = 0, filemode = 0, creator_name = 'foo.' WHERE id = ?`, p1.ID); err != nil {
		t.Fatal(err)
	}

	// Case 2: site has not run sunset_anonymous.py yet (0x80 still in SQLite & Pebble & history).
	p2, err := e.CreatePost(&model.Post{
		Community: "Board", PostFile: "M.200.A.002", Title: "not-sunset",
		CreatorName: "bar", CreatorID: real2, Filemode: flags.PostBBSLegacyAnonymous,
		CreatedAt: 1700000200, Content: "v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.UpdatePost(p2.ID, "", "v2", "bar", real2, 0); err != nil {
		t.Fatal(err)
	}

	// Non-anonymous unknown old-format post (should still be logged in gzip).
	if _, err := e.CreatePost(&model.Post{
		Community: "Board", PostFile: "M.300.A.003", Title: "gone",
		CreatorName: "gone", CreatorID: gone, CreatedAt: 1700000300, Content: "body",
	}); err != nil {
		t.Fatal(err)
	}

	findRow := func(rows []PersonCountRow, store, field string) PersonCountRow {
		for _, r := range rows {
			if r.Store == store && r.Field == field {
				return r
			}
		}
		return PersonCountRow{}
	}

	// CountPersons before: detects both file_anonymous with ID and Pebble/SQLite mismatch.
	before, err := e.CountPersons(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := findRow(before, "meta:posts", "file_anonymous"); r.PersonID != 1 {
		t.Fatalf("before meta:posts file_anonymous = %+v, want PersonID=1", r)
	}
	if r := findRow(before, "posts.pebble", "file_anonymous"); r.PersonID != 2 {
		t.Fatalf("before posts.pebble file_anonymous = %+v, want PersonID=2", r)
	}
	if r := findRow(before, "posts.pebble", "anon_mismatch"); r.PersonID != 1 {
		t.Fatalf("before posts.pebble anon_mismatch = %+v, want PersonID=1", r)
	}
	if r := findRow(before, "history.pebble", "anon_mismatch"); r.PersonID != 1 {
		t.Fatalf("before history.pebble anon_mismatch = %+v, want PersonID=1", r)
	}

	model.SetPersonForms(testForms{})
	defer model.SetPersonForms(nil)

	st, err := e.ConvertPersons(context.Background(), ConvertOptions{Batch: 10})
	if err != nil || !st.Done {
		t.Fatalf("ConvertPersons = %+v, %v", st, err)
	}

	// Verify gzip zero log does NOT contain real1 or real2, only gone.
	if st.ZeroLog == "" {
		t.Fatal("expected gzip log for non-anon gone post")
	}
	f, err := os.Open(st.ZeroLog)
	if err != nil {
		t.Fatal(err)
	}
	gr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	logBytes, _ := io.ReadAll(gr)
	gr.Close()
	f.Close()
	logText := string(logBytes)
	if strings.Contains(logText, real1.String()) || strings.Contains(logText, real2.String()) {
		t.Fatalf("anonymous author ID leaked into zero log:\n%s", logText)
	}
	if !strings.Contains(logText, gone.String()) {
		t.Fatalf("non-anon gone ID missing from zero log:\n%s", logText)
	}

	// Verify Pebble, SQLite, and history are all scrubbed.
	for _, tc := range []struct {
		id   uint64
		name string
	}{{p1.ID, "foo."}, {p2.ID, "bar."}} {
		got, err := e.GetPost(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if got.CreatorID != 0 || got.Filemode&flags.PostBBSLegacyAnonymous != 0 || got.CreatorName != tc.name {
			t.Errorf("post %d after convert: id=%d fm=%d name=%q, want 0/0/%q", tc.id, got.CreatorID, got.Filemode, got.CreatorName, tc.name)
		}
		revs, err := e.ListPostHistory(tc.id)
		if err != nil || len(revs) == 0 {
			t.Fatalf("history of %d: %v, len=%d", tc.id, err, len(revs))
		}
		for _, r := range revs {
			if r.CreatorID != 0 || r.EditorID != 0 || r.CreatorName != tc.name || r.EditorName != tc.name {
				t.Errorf("rev %d of %d still leaks: creator=(%d,%q) editor=(%d,%q)",
					r.Revision, tc.id, r.CreatorID, r.CreatorName, r.EditorID, r.EditorName)
			}
		}
	}

	// CountPersons after: zero file_anonymous and zero creator_mismatch!
	after, err := e.CountPersons(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range [][2]string{
		{"meta:posts", "file_anonymous"},
		{"posts.pebble", "file_anonymous"},
		{"posts.pebble", "anon_mismatch"},
		{"posts.pebble", "valid_id_mismatch"},
		{"history.pebble", "anon_mismatch"},
		{"history.pebble", "valid_id_mismatch"},
	} {
		if r := findRow(after, k[0], k[1]); r.OldWithFL+r.OldAnon+r.Zero+r.PersonID != 0 {
			t.Errorf("after %s/%s = %+v, want all 0", k[0], k[1], r)
		}
	}

	// RebuildSQLiteFromPebble must NOT bring back any anonymous author ID or 0x80 flag.
	if _, _, err := e.RebuildSQLiteFromPebble(); err != nil {
		t.Fatalf("RebuildSQLiteFromPebble: %v", err)
	}
	for _, tc := range []struct {
		id   uint64
		name string
	}{{p1.ID, "foo."}, {p2.ID, "bar."}} {
		got, err := e.GetPostMeta(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if got.CreatorID != 0 || got.Filemode&flags.PostBBSLegacyAnonymous != 0 || got.CreatorName != tc.name {
			t.Errorf("post %d after rebuild: id=%d fm=%d name=%q", tc.id, got.CreatorID, got.Filemode, got.CreatorName)
		}
	}
}

// Non-anonymous valid-userid posts where SQLite creator_id=0 but Pebble has a
// person ID: repair SQLite when PersonHadName confirms the account held that
// name, otherwise log to the reversible gzip file before zeroing Pebble.
func TestConvertPersonsValidIDMismatch(t *testing.T) {
	e, _ := openTestEngine(t)
	alicePID, bobPID := model.PersonOf(501), model.PersonOf(502)

	pConfirm, err := e.CreatePost(&model.Post{
		Community: "Board", PostFile: "M.400.A.001", Title: "confirmed",
		CreatorName: "alice", CreatorID: alicePID, CreatedAt: 1700000400, Content: "body",
	})
	if err != nil {
		t.Fatal(err)
	}
	pUnconfirm, err := e.CreatePost(&model.Post{
		Community: "Board", PostFile: "M.500.A.002", Title: "unconfirmed",
		CreatorName: "charlie", CreatorID: bobPID, CreatedAt: 1700000500, Content: "body",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate SQLite creator_id=0 on both valid-userid posts (no 0x80 flag).
	if _, err := e.metaDB.Exec(`UPDATE posts SET creator_id = 0 WHERE id IN (?, ?)`, pConfirm.ID, pUnconfirm.ID); err != nil {
		t.Fatal(err)
	}

	before, err := e.CountPersons(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var validMismatch int64
	for _, r := range before {
		if r.Store == "posts.pebble" && r.Field == "valid_id_mismatch" {
			validMismatch = r.PersonID
		}
	}
	if validMismatch != 2 {
		t.Fatalf("CountPersons valid_id_mismatch = %d, want 2", validMismatch)
	}

	model.SetPersonForms(testForms{})
	defer model.SetPersonForms(nil)

	st, err := e.ConvertPersons(context.Background(), ConvertOptions{
		Batch: 10,
		PersonHadName: func(id uint32, name string) (bool, error) {
			return id == 501 && name == "alice", nil
		},
	})
	if err != nil || !st.Done {
		t.Fatalf("ConvertPersons = %+v, %v", st, err)
	}

	// Confirmed: SQLite repaired to alicePID, Pebble kept alicePID.
	if got, _ := e.GetPostMeta(pConfirm.ID); got.CreatorID != alicePID {
		t.Errorf("confirmed SQLite creator_id = %d, want %d", got.CreatorID, alicePID)
	}
	if got, _ := e.GetPost(pConfirm.ID); got.CreatorID != alicePID {
		t.Errorf("confirmed Pebble creator_id = %d, want %d", got.CreatorID, alicePID)
	}
	// Unconfirmed: Pebble zeroed AND logged to gzip so it is reversible.
	if got, _ := e.GetPost(pUnconfirm.ID); got.CreatorID != 0 {
		t.Errorf("unconfirmed Pebble creator_id = %d, want 0", got.CreatorID)
	}
	if st.ZeroLog == "" {
		t.Fatal("expected gzip log for unconfirmed valid-userid mismatch")
	}
	f, err := os.Open(st.ZeroLog)
	if err != nil {
		t.Fatal(err)
	}
	gr, _ := gzip.NewReader(f)
	logBytes, _ := io.ReadAll(gr)
	gr.Close()
	f.Close()
	if !strings.Contains(string(logBytes), bobPID.String()) {
		t.Fatalf("unconfirmed mismatch ID %d missing from zero log:\n%s", bobPID, string(logBytes))
	}
}

// posts.pebble scanning in CountPersons and ConvertPersons must skip 'n'
// (counts) and 'p' (post bodies) while still covering 'm', 'w', and 'x',
// including when resuming from an older cursor saved inside 'p'.
func TestPostsPebbleSkipsBodies(t *testing.T) {
	e, _ := openTestEngine(t)
	alice, alicePID := model.MakePersonID(1, 1600000000), model.PersonOf(601)
	p, err := e.CreatePost(&model.Post{
		Community: "Board", PostFile: "M.600.A.001", Title: "with body",
		CreatorName: "alice", CreatorID: alice, CreatedAt: 1700000600, Content: "huge body\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Populate 'n' (counts), 'w' (crosspost origin), and 'x' (crosspost).
	if err := putPostCounts(e.postsDB, p.ID, model.PostCounts{Upvotes: 1}); err != nil {
		t.Fatal(err)
	}
	origin := &model.CrosspostOrigin{TargetPostID: p.ID, SourceCommunity: "Src", SourcePostFile: "M.1.A.1", CreatorName: "alice", CreatorID: alice}
	if err := e.postsDB.Set(model.EncodeCrosspostOriginKey(p.ID), model.EncodeRFC822CrosspostOrigin(origin), nil); err != nil {
		t.Fatal(err)
	}
	cp := &model.CrosspostRecord{SourcePostID: p.ID, TargetCommunity: "Dst", TargetPostFile: "M.2.A.2", CreatorName: "alice", CreatorID: alice}
	if err := e.postsDB.Set(model.EncodeCrosspostKey(p.ID, 1), model.EncodeRFC822Crosspost(cp), nil); err != nil {
		t.Fatal(err)
	}

	var postsScanned int64
	rows, err := e.CountPersons(context.Background(), func(pr PersonCountProgress) {
		if pr.Phase == "posts.pebble" {
			postsScanned = pr.Scanned
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if postsScanned != 3 {
		t.Fatalf("CountPersons posts.pebble scanned = %d, want 3 (m+w+x)", postsScanned)
	}
	for _, r := range rows {
		if r.Store == "posts.pebble" && r.Field == "CreatorID" && r.OldWithFL != 3 {
			t.Fatalf("CountPersons posts.pebble CreatorID = %+v, want OldWithFL=3", r)
		}
	}

	// Fresh run with Batch=1 must jump over 'n' and 'p' via SeekGE('w'):
	// 3 batches total (m, w, x), never wasting batches on counts or bodies.
	model.SetPersonForms(testForms{alice: alicePID})
	defer model.SetPersonForms(nil)
	var postBatches int
	st, err := e.ConvertPersons(context.Background(), ConvertOptions{
		Batch: 1,
		Progress: func(s ConvertStatus) {
			if s.Phase == "zero:posts" {
				postBatches++
			}
		},
	})
	if err != nil || !st.Done {
		t.Fatalf("ConvertPersons = %+v, %v", st, err)
	}
	if postBatches != 3 {
		t.Fatalf("zero:posts batches = %d, want 3 (m, w, x; must skip n and p)", postBatches)
	}
	model.SetPersonForms(nil)
	for _, key := range [][]byte{model.EncodePostMetaKey(p.ID), model.EncodeCrosspostOriginKey(p.ID), model.EncodeCrosspostKey(p.ID, 1)} {
		val, closer, err := e.postsDB.Get(key)
		if err != nil {
			t.Fatal(err)
		}
		text := string(val)
		closer.Close()
		if !strings.Contains(text, "CreatorID: "+alicePID.String()) {
			t.Errorf("key %q not converted: %s", key, text)
		}
	}

	// Simulate resuming from an older cursor saved inside 'p' (post body):
	// must jump straight to 'w' and visit only w and x (2 batches).
	if err := e.postsDB.Set(model.EncodeCrosspostKey(p.ID, 1), model.EncodeRFC822Crosspost(cp), nil); err != nil {
		t.Fatal(err)
	}
	if err := e.reg.setMeta(metaPersons, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.saveConvertProgress("zero:posts", model.EncodePostKey(p.ID), false); err != nil {
		t.Fatal(err)
	}
	model.SetPersonForms(testForms{alice: alicePID})
	postBatches = 0
	st, err = e.ConvertPersons(context.Background(), ConvertOptions{
		Batch: 1,
		Progress: func(s ConvertStatus) {
			if s.Phase == "zero:posts" {
				postBatches++
			}
		},
	})
	if err != nil || !st.Done {
		t.Fatalf("ConvertPersons resume = %+v, %v", st, err)
	}
	if postBatches != 2 {
		t.Fatalf("zero:posts resume batches after 'p' = %d, want 2 (w and x)", postBatches)
	}
	model.SetPersonForms(nil)
	val, closer, err := e.postsDB.Get(model.EncodeCrosspostKey(p.ID, 1))
	if err != nil {
		t.Fatal(err)
	}
	text := string(val)
	closer.Close()
	if !strings.Contains(text, "CreatorID: "+alicePID.String()) {
		t.Errorf("resumed crosspost not converted: %s", text)
	}
}
