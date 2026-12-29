// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"bof/service/nest/storage"
)

// The records of archived posts move to .DIR.a<year>, in place of what they
// left there if they were archived before, and sync-dir puts none back.
func TestMoveArchived(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "boards", "ArcBoard")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	const old, total = 5, storage.ArchiveMinRecent + 5
	var list []byte
	for i := range total {
		f := dirFixture{filename: fmt.Sprintf("M.%d.A.001", 1728000001+i), owner: "userA", title: fmt.Sprint("t", i)}
		if err := os.WriteFile(filepath.Join(dir, f.filename), []byte("text\n--\n"), 0644); err != nil {
			t.Fatal(err)
		}
		list = append(list, f.record()...)
	}
	path := filepath.Join(dir, ".DIR")
	if err := os.WriteFile(path, list, 0644); err != nil {
		t.Fatal(err)
	}
	e := openImportEngine(t, home)
	if _, err := ImportBoard(e, ImportBoardOptions{BBSHome: home, Board: "ArcBoard", IsBig5: true}); err != nil {
		t.Fatal(err)
	}
	id, _ := e.Communities().Lookup("ArcBoard")
	if n, err := e.ArchivePosts(id, storage.ArchiveMinRecent, false); err != nil || n != old {
		t.Fatalf("ArchivePosts = %d, %v", n, err)
	}

	first := func(want string, n int) {
		t.Helper()
		if recs := readDirRecords(t, path); len(recs) != n || recFilename(recs[0]) != want {
			t.Errorf("%d records from %s, want %d from %s", len(recs), recFilename(recs[0]), n, want)
		}
	}
	// Deleted posts among them, and one after them.
	gone := func(name string) []byte { return dirFixture{filename: name, owner: "-", title: "gone"}.record() }
	at := func(i int) int { return i * FileHeaderSize }
	list = slices.Concat(list[:at(2)], gone(".deleted"), gone(".d1728000003.A.002"), list[at(2):at(old+2)],
		gone(".deleted"), list[at(old+2):])
	if err := os.WriteFile(path, list, 0644); err != nil {
		t.Fatal(err)
	}
	kept := fmt.Sprintf("M.%d.A.001", 1728000001+old)
	if n, err := MoveArchived(e, home, "ArcBoard"); err != nil || n != old+2 {
		t.Fatalf("MoveArchived = %d, %v", n, err)
	}
	if recs := readDirRecords(t, path); recFilename(recs[2]) != ".deleted" {
		t.Errorf("dropped a newer deleted record")
	}
	first(kept, total-old+1)
	if n, err := MoveArchived(e, home, "ArcBoard"); err != nil || n != 0 {
		t.Errorf("again: %d, %v", n, err)
	}
	p, err := e.GetPostByCommunityFile("ArcBoard", "M.1728000002.A.001")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.DeletePost(p.ID, "userA", 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncDir(e, SyncDirOptions{BBSHome: home, Board: "ArcBoard", IsBig5: true, Rebuild: true, Discard: true}); err != nil {
		t.Fatal(err)
	}
	if recs := readDirRecords(t, path); recFilename(recs[0]) != kept {
		t.Errorf("sync-dir put back %s", recFilename(recs[0]))
	}

	years := filepath.Join(dir, fmt.Sprint(".DIR.a", time.Unix(1728000001, 0).Year()))
	names := func() (out []string) {
		for _, r := range readDirRecords(t, years) {
			out = append(out, recFilename(r))
		}
		return out
	}
	// The rebuilt list has no deleted post.
	if got := names(); len(got) != old-1 || got[0] != "M.1728000001.A.001" || got[1] != "M.1728000003.A.001" {
		t.Errorf("archive: %v", got)
	}

	// A site without the files of the board.
	for _, gone := range []string{path, dir} {
		if err := os.RemoveAll(gone); err != nil {
			t.Fatal(err)
		}
		if n, err := MoveArchived(e, home, "ArcBoard"); err != nil || n != 0 {
			t.Errorf("without %s: %d, %v", gone, n, err)
		}
	}
}

// What is appended to the old list while it is replaced is taken over, but
// not half a record.
func TestAppendLate(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".DIR")
	rec := dirFixture{filename: "M.1728000001.A.001"}.record()
	late := dirFixture{filename: "M.1728000002.A.001"}.record()
	if err := os.WriteFile(path, rec, 0644); err != nil {
		t.Fatal(err)
	}
	old, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	old.Seek(int64(len(rec)), 0)
	w, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	os.Remove(path)
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	w.Write(append(late, rec[:10]...))
	if err := appendLate(old, path); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Size() != int64(FileHeaderSize) {
		t.Fatalf("size %d", fi.Size())
	}
	if recs := readDirRecords(t, path); recFilename(recs[0]) != "M.1728000002.A.001" {
		t.Errorf("got %s", recFilename(recs[0]))
	}
}

func TestAddArchived(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".DIR.a2024")
	rec := func(names ...string) (out [][]byte) {
		for _, n := range names {
			out = append(out, dirFixture{filename: n, title: "t"}.record())
		}
		return out
	}
	check := func(what string, want ...string) {
		t.Helper()
		var got []string
		for _, r := range readDirRecords(t, path) {
			got = append(got, recFilename(r))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	for _, c := range []struct {
		what      string
		add, want []string
	}{
		{"new", []string{"M.10.A.001", ".d20.A.001", "M.40.A.001"}, []string{"M.10.A.001", ".d20.A.001", "M.40.A.001"}},
		{"newer", []string{"M.50.A.001"}, []string{"M.10.A.001", ".d20.A.001", "M.40.A.001", "M.50.A.001"}},
		{"again", []string{"M.20.A.001", "M.50.A.001"}, []string{"M.10.A.001", "M.20.A.001", "M.40.A.001", "M.50.A.001"}},
		{"older", []string{"M.5.A.001", "M.30.A.001", "M.60.A.001"},
			[]string{"M.5.A.001", "M.10.A.001", "M.20.A.001", "M.30.A.001", "M.40.A.001", "M.50.A.001", "M.60.A.001"}},
	} {
		if err := addArchived(path, 0644, rec(c.add...)); err != nil {
			t.Fatal(err)
		}
		check(c.what, c.want...)
	}
}
