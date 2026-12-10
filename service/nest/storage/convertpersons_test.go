// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"testing"

	"pttbbs/nest/model"
)

// testForms knows the persons of a few accounts (old forms).
type testForms map[model.PersonID]model.PersonID

func (f testForms) Norm(p model.PersonID) model.PersonID {
	if n, ok := f[p]; ok {
		return n
	}
	return p
}

// NormAt tells firstlogin 0 as legacyslots.PersonAt does.
func (f testForms) NormAt(p model.PersonID, at int64) model.PersonID {
	if p.Firstlogin() != 0 {
		return f.Norm(p)
	}
	for old, n := range f {
		if old.Usernum() == p.Usernum() && int64(old.Firstlogin()) <= at {
			return n
		}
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

// Records of old forms read as person IDs, take votes over, and are
// rewritten by ConvertPersons; unknown accounts stay as they are.
func TestConvertPersons(t *testing.T) {
	alice, bob, gone := model.MakePersonID(3, 1600000000), model.MakePersonID(4, 1600000001),
		model.MakePersonID(5, 1500000000)
	alicePID, bobPID := model.PersonOf(42), model.PersonOf(43)
	e, _ := openTestEngine(t)

	// Written before person IDs.
	p, err := e.CreatePost(&model.Post{Community: "Board", PostFile: "M.1.A.001", Title: "t",
		CreatorName: "alice", CreatorID: alice, Content: "body"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddComment(&model.Comment{PostID: p.ID, CreatorName: "bob", CreatorID: bob,
		Content: "hi", CreatedAt: 1700000000}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddComment(&model.Comment{PostID: p.ID, CreatorName: "gone", CreatorID: gone,
		Content: "bye", CreatedAt: 1700000001}); err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		name string
		id   model.PersonID
	}{{"alice", alice}, {"bob", bob}} {
		if _, _, err := e.VotePost(p.ID, v.name, v.id, model.VoteUp, 0, ""); err != nil {
			t.Fatal(err)
		}
	}

	// Moderators: alice by both forms, gone unknown.
	if _, err := e.reg.Upsert(&model.Community{Name: "Board", BID: 7, Moderators: []model.CommunityModerator{
		{PersonID: alice, PersonName: "alice"}, {PersonID: alicePID, PersonName: "alice"},
		{PersonID: bob, PersonName: "bob"}, {PersonID: gone, PersonName: "gone"}}}); err != nil {
		t.Fatal(err)
	}

	model.SetPersonForms(testForms{alice: alicePID, bob: bobPID})
	defer model.SetPersonForms(nil)

	// Read as person IDs.
	if got, _ := e.GetPostMeta(p.ID); got.CreatorID != alicePID {
		t.Errorf("post creator %d, want %d", got.CreatorID, alicePID)
	}
	cs, _ := e.GetComments(p.ID, 0, 10)
	if len(cs) != 2 || cs[0].CreatorID != bobPID || cs[1].CreatorID != gone {
		t.Fatalf("comments %+v", cs)
	}
	// One vote per person: bob by person ID changes his old vote.
	if up, down, _ := e.VotePost(p.ID, "bob", bobPID, model.VoteDown, 0, ""); up != -1 || down != 1 {
		t.Errorf("bob's vote again = %d, %d; want -1, 1", up, down)
	}

	st, err := e.ConvertPersons(context.Background(), ConvertOptions{Batch: 2})
	if err != nil || !st.Done {
		t.Fatalf("ConvertPersons = %+v, %v", st, err)
	}
	if ok, _ := e.reg.PersonsConverted(); !ok {
		t.Error("not marked converted")
	}
	// Rewritten: read raw, without the forms.
	model.SetPersonForms(nil)
	if got, _ := e.GetPostMeta(p.ID); got.CreatorID != alicePID {
		t.Errorf("converted post creator %d", got.CreatorID)
	}
	cs, _ = e.GetComments(p.ID, 0, 10)
	if cs[0].CreatorID != bobPID || cs[1].CreatorID != gone {
		t.Errorf("converted comments %d %d", cs[0].CreatorID, cs[1].CreatorID)
	}
	votes, _ := e.GetVotes(p.ID)
	byName := map[string]*model.VoteRecord{}
	for _, v := range votes {
		byName[v.PersonName] = v
	}
	if len(votes) != 2 || byName["alice"].PersonID != alicePID || byName["bob"].PersonID != bobPID ||
		byName["bob"].Vote != model.VoteDown {
		t.Errorf("converted votes %+v %+v", byName["alice"], byName["bob"])
	}
	var creator int64
	if err := e.metaDB.QueryRow(`SELECT creator_id FROM posts WHERE id = ?`, p.ID).Scan(&creator); err != nil ||
		model.PersonID(uint64(creator)) != alicePID {
		t.Errorf("meta creator_id %d, %v", creator, err)
	}
	mods := map[model.PersonID]bool{}
	rows, err := e.reg.db.Query(`SELECT person_id FROM community_moderator`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var v int64
		rows.Scan(&v)
		mods[model.PersonID(uint64(v))] = true
	}
	rows.Close()
	if len(mods) != 3 || !mods[alicePID] || !mods[bobPID] || !mods[gone] {
		t.Errorf("converted moderators %v", mods)
	}
	// Again: nothing to do.
	if st, err := e.ConvertPersons(context.Background(), ConvertOptions{}); err != nil || !st.Done {
		t.Errorf("again = %+v, %v", st, err)
	}
}

func TestConvertText(t *testing.T) {
	model.SetPersonForms(testForms{model.MakePersonID(3, 1600000000): model.PersonOf(42)})
	defer model.SetPersonForms(nil)
	in := "CreatorName: a\nCreatorID: 6871947673600000003\nModPersonID: 0\n\nCreatorID: 6871947673600000003\n"
	out, changed, _ := convertText([]byte(in))
	want := "CreatorName: a\nCreatorID: 9223372036854775850\nModPersonID: 0\n\nCreatorID: 6871947673600000003\n"
	if !changed || string(out) != want {
		t.Errorf("convertText = %q, %v", out, changed)
	}
	if _, changed, _ := convertText([]byte(want)); changed {
		t.Error("converted twice")
	}
	// A legacy anonymous author, told by when the post was made.
	in = "CreatorID: 3\nCreatedAt: 1700000000\n\n"
	if out, changed, _ := convertText([]byte(in)); !changed || string(out) != "CreatorID: 9223372036854775850\nCreatedAt: 1700000000\n\n" {
		t.Errorf("convertText anonymous = %q, %v", out, changed)
	}
	if _, changed, _ := convertText([]byte("CreatorID: 3\nCreatedAt: 1500000000\n\n")); changed {
		t.Error("anonymous post made before the account converted")
	}
	j, changed, _ := convertJSON([]byte(`{"person_id":6871947673600000003,"x":1}`))
	if !changed || string(j) != `{"person_id":9223372036854775850,"x":1}` {
		t.Errorf("convertJSON = %s", j)
	}
}

// .DIR keeps the person ID of an anonymous author, never a bare slot.
func TestPackMultiAnonymous(t *testing.T) {
	model.SetPersonForms(testForms{model.MakePersonID(3, 1600000000): model.PersonOf(42)})
	defer model.SetPersonForms(nil)
	p := &model.Post{Filemode: model.FileAnonymous, CreatorID: model.MakePersonID(3, 0), CreatedAt: 1700000000}
	if got := p.PackMulti(); got != 0x80000000|42 {
		t.Errorf("PackMulti = %#x", got)
	}
	p.CreatedAt = 1500000000
	if got := p.PackMulti(); got != 0 {
		t.Errorf("PackMulti of an unknown author = %#x", got)
	}
}
