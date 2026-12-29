// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"errors"
	"os"
	"testing"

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
	if got, _ := e.GetPostMeta(pAnon.ID); got.CreatorID != anonOld {
		t.Errorf("restored anon post creator = %d, want %d", got.CreatorID, anonOld)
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
	// Legacy anonymous (firstlogin 0) becomes 0 and is recorded in zrecs.
	in = "CreatorName: Anonymous.\nCreatorID: 3\nCreatedAt: 1700000000\n\n"
	if out, changed, zrecs, err := convertText([]byte(in)); err != nil || !changed || len(zrecs) != 1 ||
		zrecs[0].oldID != 3 || zrecs[0].name != "Anonymous." ||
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
