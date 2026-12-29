// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"os/exec"
	"path/filepath"
	"testing"

	"bof-site/fhdr/fhdrtest"
	"bof-site/service/gem/legacy"
	"bof/service/gem/storage"
)

// testdata/layout3.tar.gz has two databases gem.svc made before layout 4,
// with texts of all kinds: they upgrade to the same area as they did then.
func TestGoldenUpgrade(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("tar", "-C", dir, "-xzf", "testdata/layout3.tar.gz").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	open := func(o storage.Options) *storage.Store {
		t.Helper()
		o.NoSync, o.NoReaper, o.CacheMB = true, true, 8
		st, err := storage.Open(o)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	check := func(st *storage.Store, stats storage.UpgradeStats, want string) {
		t.Helper()
		l, err := st.List("board:Test", nil)
		if err != nil || len(l.Entries) != 100 {
			t.Fatal(err)
		}
		sum := fhdrtest.NewSum()
		lock, _ := st.RootLocked("board:Test")
		sum.Add(stats.Escaped, lock.Reason)
		for i := range l.Entries {
			m := &l.Entries[i].Meta
			data, _, err := st.ReadFile("board:Test", nil, i, m.Name)
			if err != nil {
				t.Fatal(err)
			}
			sum.Add(m.Name, m.Owner, m.Title, m.Date, m.Filemode, m.Modified, m.Multi, m.Published, data)
		}
		sum.Check(t, want)
	}
	for _, tc := range []struct{ name, to, inPlace string }{
		{"layout3-big5", "9164a2fbad915bf974788b522ee46e34", "013b3d0385f2b543af70fb5b4c6aaec2"},
		{"layout3-utf8", "5bf9f195554e49ba878db8eb8dcbb4f3", "d85bbff5a9b5d72838d5d65d55f6ba19"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := filepath.Join(dir, tc.name, "gem.pebble")
			src := open(storage.Options{Dir: old, Upgrade: true, ReadOnly: true})
			dst := open(storage.Options{Dir: filepath.Join(t.TempDir(), "gem.pebble")})
			stats, err := storage.UpgradeTo(src, dst, storage.UpgradeOptions{Records: legacy.Records{}})
			if err != nil {
				t.Fatal(err)
			}
			check(dst, stats, tc.to)
			src.Close()
			dst.Close()

			st := open(storage.Options{Dir: old, Upgrade: true})
			defer st.Close()
			if stats, err = storage.Upgrade(st, storage.UpgradeOptions{Records: legacy.Records{}}); err != nil {
				t.Fatal(err)
			}
			check(st, stats, tc.inPlace)
		})
	}
}
