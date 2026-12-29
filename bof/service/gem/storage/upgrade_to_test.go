// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cockroachdb/pebble"
)

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	must0(filepath.Walk(from, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		q := filepath.Join(to, p[len(from):])
		if fi.IsDir() {
			return os.MkdirAll(q, 0755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(q)
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	}))
}

// tree is every entry of every root of s with its content.
func tree(t *testing.T, s *Store) map[string]any {
	t.Helper()
	out := map[string]any{}
	var walk func(root string, path []string)
	walk = func(root string, path []string) {
		l := must(s.List(root, path))
		out[root+"/"+filepath.Join(path...)] = l.Totals
		for _, e := range l.Entries {
			k := root + "/" + filepath.Join(append(append([]string(nil), path...), e.Name())...)
			e.Child = 0
			out[k] = e
			switch e.Kind {
			case KindFile:
				data, _ := must2(s.ReadFile(root, path, -1, e.Name()))
				out[k+"#"] = string(data)
			case KindDir:
				walk(root, append(append([]string(nil), path...), e.Name()))
			}
		}
	}
	for _, r := range must(s.Roots()) {
		walk(r, nil)
	}
	out["locks"] = s.RootLocks()
	return out
}

// UpgradeTo writes what Upgrade in place makes.
func TestUpgradeTo(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "a", "gem.pebble")
	s := must(Open(Options{Dir: dir, NoSync: true, NoReaper: true, CacheMB: 8}))
	must0(s.CreateRoot("board:Test"))
	must0(s.CreateRoot("board:Other"))
	must2(s.AddDir("board:Test", nil, -1, hdr("D1", "目錄")))
	must2(s.AddFile("board:Test", p("D1"), -1, Meta{Name: "M.1.A", Title: "標題", Owner: "alice"}, []byte("\xa4\xa4\xa4\xe5\n")))
	must2(s.AddFile("board:Test", p("D1"), -1, hdr("M.2.A", "bin"), []byte{'a', 0xff, 0x80}))
	must2(s.AddFile("board:Test", nil, -1, hdr("M.3.A", "ascii"), []byte("plain\n")))
	// Kept in UTF-8 already: the same as M.1.A once converted.
	must2(s.AddFile("board:Other", nil, -1, hdr("M.4.A", "utf8"), []byte("中文\n")))
	must2(s.Copy(Ref{"board:Test", nil, -1, "D1"}, "board:Other", nil, -1, nil))
	must0(s.LockRoot("board:Test", "SYSOP", "\xad\xd7\xb4_"))
	downgrade(t, s, "big5")
	s.Close()
	copyTree(t, filepath.Join(base, "a"), filepath.Join(base, "b"))

	in := must(Open(Options{Dir: dir, NoSync: true, NoReaper: true, CacheMB: 8, Upgrade: true}))
	must(Upgrade(in, UpgradeOptions{Records: testRecords{}}))
	want := tree(t, in)
	in.Close()

	src := must(Open(Options{Dir: filepath.Join(base, "b", "gem.pebble"), ReadOnly: true, CacheMB: 8, Upgrade: true}))
	defer src.Close()
	dst := must(Open(Options{Dir: filepath.Join(base, "c", "gem.pebble"), NoSync: true, NoReaper: true, CacheMB: 8}))
	st := must(UpgradeTo(src, dst, UpgradeOptions{Records: testRecords{}, ByRoot: ByRootOptions{Workers: 3}}))
	if st.Contents.Changed != 2 || st.Escaped != 1 || st.Locks != 1 || st.Contents.Merged != 1 {
		t.Fatalf("stats %s", st)
	}
	dst.Close()
	again := must(Open(Options{Dir: filepath.Join(base, "c", "gem.pebble"), NoSync: true, NoReaper: true, CacheMB: 8}))
	if _, err := UpgradeTo(src, again, UpgradeOptions{Records: testRecords{}}); err == nil {
		t.Fatal("written over a database")
	}
	again.Close()
	out := must(Open(Options{Dir: filepath.Join(base, "c", "gem.pebble"), NoSync: true, CacheMB: 8}))
	defer out.Close()
	verifyOK(t, out)
	if got := tree(t, out); !reflect.DeepEqual(got, want) {
		for k, v := range want {
			if !reflect.DeepEqual(got[k], v) {
				t.Errorf("%s:\n got %+v\nwant %+v", k, got[k], v)
			}
		}
		t.Fatalf("%d entries, want %d", len(got), len(want))
	}
}

// A content whose chunks are gone is kept as it is, logged, and found.
func TestUpgradeToMissing(t *testing.T) {
	base := t.TempDir()
	s := must(Open(Options{Dir: filepath.Join(base, "a", "gem.pebble"), NoSync: true, NoReaper: true, CacheMB: 8}))
	must0(s.CreateRoot("board:Test"))
	must2(s.AddDir("board:Test", nil, -1, hdr("D1", "dir")))
	must2(s.AddFile("board:Test", p("D1"), -1, hdr("M.1.A", "gone"), []byte("lost\n")))
	must2(s.AddFile("board:Test", nil, -1, hdr("M.2.A", "kept"), []byte("kept\n")))
	e, _ := must2(s.Stat("board:Test", p("D1"), -1, "M.1.A"))
	v, closer := must2(s.db.Get(blobKey(e.Blob)))
	m := must(decodeBlobMeta(v))
	closer.Close()
	must0(s.dropContents([]uint64{m.serial}, pebble.Sync))
	downgrade(t, s, "big5")
	s.Close()

	src := must(Open(Options{Dir: filepath.Join(base, "a", "gem.pebble"), ReadOnly: true, CacheMB: 8, Upgrade: true}))
	defer src.Close()
	dst := must(Open(Options{Dir: filepath.Join(base, "b", "gem.pebble"), NoSync: true, NoReaper: true, CacheMB: 8}))
	defer dst.Close()
	var log []string
	st := must(UpgradeTo(src, dst, UpgradeOptions{Records: testRecords{}, ByRoot: ByRootOptions{Progress: func(s string) { log = append(log, s) }}}))
	if st.Contents.Missing != 1 || st.Contents.Blobs != 1 {
		t.Fatalf("stats %s", st)
	}
	if !strings.Contains(strings.Join(log, "\n"), e.Blob.String()) {
		t.Errorf("not logged: %q", log)
	}
	var found []string
	must0(dst.FindBlobs(map[BlobID]bool{e.Blob: true}, func(places []Place, e *Entry) error {
		for _, pl := range places {
			found = append(found, pl.Root+"/"+strings.Join(append(pl.Path, e.Name()), "/"))
		}
		return nil
	}))
	if !reflect.DeepEqual(found, []string{"board:Test/D1/M.1.A"}) {
		t.Errorf("found %q", found)
	}
}
