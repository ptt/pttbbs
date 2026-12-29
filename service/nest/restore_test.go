// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pttbbs/nest/importer"
	"bof/lib/svctext"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

// A locked board refuses writes; BBS_RESTORE_COMMUNITY makes a board what a
// backup has, .DIR and article files included.
func TestServerLockAndRestoreCommunity(t *testing.T) {
	s := start(t, storage.Config{CacheDir: "boards", Codec: svctext.UTF8{}}, daemon.ServerConfig{Codec: svctext.UTF8{}})
	st, boardDir := s.st, s.boardDir("Test")
	mk := func(file, body string) *model.Post {
		t.Helper()
		p, err := st.CreatePost(&model.Post{Community: "Test", PostFile: file, Title: "t " + file,
			CreatorName: "author", CreatedAt: 1727800000, Content: body})
		if err != nil {
			t.Fatalf("CreatePost: %v", err)
		}
		return p
	}
	p1 := mk("M.1727800001.A.001", "first")
	mk("M.1727800002.A.002", "second")
	comment := func(text string) []any {
		return of("Test", p1.PostFile, "creator_name", "userB", "bbs_ip", "1.2.3.4", "published_at", 1727800100, "content", text)
	}
	s.call("CREATE_COMMENT", comment("kept")...)
	s.call("BBS_SYNC_DIR", "community_name", "Test", "rebuild", true)
	backup := filepath.Join(s.dir, "backup")
	s.call("BACKUP", "name", backup)

	// Since the backup: a comment and a new post.
	s.call("CREATE_COMMENT", comment("later")...)
	p3 := mk("M.1727800003.A.003", "third")

	// Locked: writes are refused, reads are not.
	const locked = "bbs_community_locked"
	s.call("BBS_LOCK_COMMUNITY", "community_name", "Test", "locked_by", "sysop", "reason", "maintenance now")
	if msg := s.fails(locked, "CREATE_COMMENT", comment("refused")...); msg != "Test by sysop: maintenance now" {
		t.Errorf("why locked: %q", msg)
	}
	s.fails(locked, "DELETE_POST", "post_id", p3.ID, "person_name", "author")
	s.fails(locked, "REMOVE_COMMENT", "comment_id", model.MakeCommentID(p1.ID, 1), "person_name", "sysop", "reason", "spam")
	s.call("BBS_GET_POST_RECORD", of("Test", p1.PostFile, "with_body", true)...)
	if l := list[protocol.Lock](s, "community_id", "BBS_LIST_COMMUNITY_LOCKS"); len(l) != 1 || l[0].Community != "Test" ||
		l[0].LockedBy != "sysop" || l[0].LockedAt == 0 || l[0].Reason != "maintenance now" {
		t.Errorf("locks: %+v", l)
	}

	// A lock taken by hand stays after the restore.
	restore := func(purged, records int64, kv ...any) {
		t.Helper()
		m := s.call("BBS_RESTORE_COMMUNITY", append(kv, "community_name", "Test", "dir", backup)...)
		if m.Int("restored") != 2 || m.Int("purged") != purged || m.Int("kept") != 0 || len(m.Texts("skipped_post_id")) != 0 ||
			m.Int("records") != records {
			t.Fatalf("restore %v: %s", kv, m)
		}
	}
	restore(3, 0, "dry", true)
	restore(3, 2)
	if _, ok := st.Communities().Locked(p1.CommunityID); !ok {
		t.Errorf("lock taken by hand released by the restore")
	}
	s.replies(fmt.Sprintf("count=1 community_id=%d", p1.CommunityID), "BBS_UNLOCK_COMMUNITY", "community_name", "Test")
	// Every community at once.
	s.replies("count=1", "BBS_LOCK_COMMUNITY", "community_name", "*", "locked_by", "sysop", "reason", "upgrading")
	if _, ok := st.Communities().Locked(p1.CommunityID); !ok {
		t.Errorf("not locked by *")
	}
	s.replies("count=1", "BBS_UNLOCK_COMMUNITY", "community_name", "*")

	data, err := os.ReadFile(filepath.Join(boardDir, ".DIR"))
	var names []string
	for rec := range slices.Chunk(data, importer.FileHeaderSize) {
		names = append(names, strings.TrimRight(string(rec[:22]), "\x00"))
	}
	if err != nil || !slices.Equal(names, []string{"M.1727800001.A.001", "M.1727800002.A.002"}) {
		t.Errorf(".DIR = %q, %v", names, err)
	}
	if n, err := st.GetCommentCount(p1.ID); err != nil || n != 1 {
		t.Errorf("comments of post 1 = %d, %v", n, err)
	}
	body, err := os.ReadFile(filepath.Join(boardDir, p1.PostFile))
	if err != nil || !strings.Contains(string(body), "kept") || strings.Contains(string(body), "later") {
		t.Errorf("article of post 1 = %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(boardDir, p3.PostFile)); err == nil {
		t.Errorf("article of post 3 left")
	}

	// Unlocked by the restore that locked it.
	restore(2, 2, "keep_newer", true)
	if st.Communities().AnyLocked() {
		t.Errorf("restore left the board locked")
	}
	s.call("CREATE_COMMENT", comment("after")...)
}

type restoreTestForms map[model.PersonID]model.PersonID

func (f restoreTestForms) Norm(p model.PersonID) model.PersonID {
	if n, ok := f[p]; ok {
		return n
	}
	return p
}
func (f restoreTestForms) Old(model.PersonID) model.PersonID { return 0 }

func TestRestoreCommunityNormalizesOldPersons(t *testing.T) {
	s := start(t, storage.Config{CacheDir: "boards", Codec: svctext.UTF8{}}, daemon.ServerConfig{Codec: svctext.UTF8{}})
	st := s.st
	known := model.MakePersonID(3, 1600000000)
	unknown := model.MakePersonID(4, 1600000001)
	knownPID := model.PersonOf(42)

	// Write old-format records directly to storage (as a pre-conversion backup has).
	p1, err := st.CreatePost(&model.Post{Community: "Test", PostFile: "M.1727800101.A.001", Title: "known", CreatorName: "alice", CreatorID: known, Content: "body"})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := st.CreatePost(&model.Post{Community: "Test", PostFile: "M.1727800102.A.002", Title: "unknown", CreatorName: "gone", CreatorID: unknown, Content: "body"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.VotePost(p1.ID, "alice", known, model.VoteUp, 1727800105, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.VotePost(p1.ID, "gone", unknown, model.VoteUp, 1727800106, ""); err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(t.TempDir(), "bak")
	if _, err := st.Backup(backupDir); err != nil {
		t.Fatal(err)
	}

	model.SetPersonForms(restoreTestForms{known: knownPID})
	defer model.SetPersonForms(nil)
	if m := s.call("BBS_RESTORE_COMMUNITY", "community_name", "Test", "dir", backupDir); m.Int("restored") != 2 || m.Int("purged") != 2 {
		t.Fatalf("BBS_RESTORE_COMMUNITY: %s", m)
	}

	model.SetPersonForms(nil)
	if got, err := st.GetPostMeta(p1.ID); err != nil || got.CreatorID != knownPID {
		t.Fatalf("restored known post CreatorID = %d, want %d (%v)", got.CreatorID, knownPID, err)
	}
	if got, err := st.GetPostMeta(p2.ID); err != nil || got.CreatorID != 0 {
		t.Fatalf("restored unknown post CreatorID = %d, want 0 (%v)", got.CreatorID, err)
	}
	votes, err := st.GetVotes(p1.ID)
	if err != nil || len(votes) != 2 {
		t.Fatalf("restored votes = %+v, %v", votes, err)
	}
	byName := map[string]model.PersonID{}
	for _, v := range votes {
		byName[v.PersonName] = v.PersonID
	}
	if byName["alice"] != knownPID || byName["gone"] != 0 {
		t.Fatalf("restored vote PersonIDs = %v, want alice=%d gone=0", byName, knownPID)
	}
}
