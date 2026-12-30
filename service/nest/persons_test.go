// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"path/filepath"
	"testing"

	"bof-site/legacyslots"
	"bof/lib/svctext"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

func TestPersonForms(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy_slots")
	if err := legacyslots.Write(path, []legacyslots.Entry{{}, {PersonID: 42, Firstlogin: 1600000000}}); err != nil {
		t.Fatal(err)
	}
	tb, err := legacyslots.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	f := newPersonForms(tb)
	old := model.MakePersonID(2, 1600000000)
	if got := f.Norm(old); got != model.PersonOf(42) {
		t.Errorf("norm %d", got)
	}
	// Another account of the slot, made later, is not that one.
	if other := model.MakePersonID(2, 1700000000); f.Norm(other) != other {
		t.Error("another firstlogin")
	}
	if got := f.Old(model.PersonOf(42)); got != old {
		t.Errorf("old %d", got)
	}
	if got := f.Old(model.PersonOf(43)); got != 0 {
		t.Errorf("old of none %d", got)
	}
	ids := personIDs{slots: tb}
	if id, err := ids.Account(old, "x"); err != nil || id != 42 {
		t.Errorf("account %d %v", id, err)
	}
}

func TestCountPersonsProgressPhases(t *testing.T) {
	s := start(t, storage.Config{Codec: svctext.UTF8{}}, daemon.ServerConfig{})
	if _, err := s.st.CreatePost(&model.Post{
		Community: "Test", PostFile: "M.1700000001.A.001", Title: "hello",
		CreatorName: "alice", CreatorID: model.PersonOf(1), Content: "body\n",
	}); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	_, err := s.WatchPhase(func(phase string, current, total int64) {
		if total != 0 {
			t.Errorf("count-persons total = %d, want 0", total)
		}
		got[phase] = current
	}, protocol.CmdBBSCountPersons)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"engine 0 meta:posts", "engine 0 posts.pebble"} {
		if got[want] != 1 {
			t.Errorf("phase %q = %d, want 1 (all: %v)", want, got[want], got)
		}
	}
}
