// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package config

import (
	"os"
	"path/filepath"
	"testing"

	"pttbbs/gem/storage"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "gem.svc.conf")
	os.WriteFile(p, []byte(`
[global]
cache_size_mb = 64   # comment
data_dir = ~/db/elsewhere

[board C_Chat]
nodes = 0
bytes = 20G

[quota]
nodes = 50000
bytes = 512M
`), 0644)
	c, err := Load(p, "/home/bbs")
	if err != nil {
		t.Fatal(err)
	}
	if c.CacheMB != 64 || c.DataDir != "/home/bbs/db/elsewhere" || c.UnixSocket != "/home/bbs/run/gem.svc.sock" {
		t.Fatalf("%+v", c)
	}
	if c.Quota.Nodes != 50000 || c.Quota.Bytes != 512<<20 || c.Quota.Width != storage.DefaultLimits.Width {
		t.Fatalf("quota %+v", c.Quota)
	}
	// Boards start from [quota] even when it comes later.
	l := c.LimitsFor("board:c_chat")
	if l.Nodes != 0 || l.Bytes != 20<<30 || l.Dirs != storage.DefaultLimits.Dirs {
		t.Fatalf("C_Chat %+v", l)
	}
	if c.LimitsFor("board:Other") != c.Quota || c.LimitsFor("user:x") != c.UserQuota || c.LimitsFor("site") != (storage.Limits{}) {
		t.Fatal("other boards")
	}
	os.WriteFile(p, []byte("[quota]\nfoo = 1\n"), 0644)
	if _, err := Load(p, "/home/bbs"); err == nil {
		t.Fatal("unknown key accepted")
	}
}

func TestLinks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "gem.svc.conf")
	os.WriteFile(p, []byte("[board Note]\nlinks = ~/etc/ some_dir/sub\n"), 0644)
	c, err := Load(p, "/home/bbs")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		root, target, want string
	}{
		{"board:Note", "etc/Welcome", "/home/bbs/etc/Welcome"},
		{"board:note", "some_dir/sub/a/b", "/home/bbs/some_dir/sub/a/b"},
		{"Note", "etc/Welcome", ""}, // not a root
		{"board:Note", "etc", ""},
		{"board:Note", "etcx/a", ""},
		{"board:Note", "etc/../bin/mbbsd", ""},
		{"board:Note", "/home/bbs/etc/Welcome", ""},
		{"board:Other", "etc/Welcome", ""},
		{"site", "etc/Welcome", ""},
	} {
		got, ok := c.LinkFile(x.root, x.target)
		if got != x.want || ok != (x.want != "") {
			t.Errorf("LinkFile(%s, %s) = %q %v, want %q", x.root, x.target, got, ok, x.want)
		}
	}
	if l := c.LimitsFor("board:Note"); l != c.Quota {
		t.Errorf("links changed the quotas: %+v", l)
	}
	for _, bad := range []string{"../etc/", "~", "~/", "$BBSHOME/etc/"} {
		os.WriteFile(p, []byte("[board Note]\nlinks = "+bad+"\n"), 0644)
		c, err := Load(p, "/home/bbs")
		if err == nil && bad[0] != '$' {
			t.Errorf("links = %s accepted", bad)
		}
		if err == nil {
			if _, ok := c.LinkFile("board:Note", "etc/Welcome"); ok {
				t.Errorf("links = %s allows etc/", bad)
			}
		}
	}
}

func TestBackup(t *testing.T) {
	p := filepath.Join(t.TempDir(), "gem.svc.conf")
	os.WriteFile(p, []byte("[backup]\ndest = backup/gem\nkeep = 7\nverify = sun\nlog = ~/log/gem.backup.log\n"), 0644)
	c, err := Load(p, "/home/bbs")
	if err != nil {
		t.Fatal(err)
	}
	b := c.Backup
	if b.Dest != "/home/bbs/backup/gem" || b.Keep != 7 || b.KeepLocal != 2 || b.Verify != "sun" || b.Log != "/home/bbs/log/gem.backup.log" {
		t.Fatalf("%+v", b)
	}
	for _, bad := range []string{"cross = yes", "keep = 0", "verify = weekly"} {
		os.WriteFile(p, []byte("[backup]\n"+bad+"\n"), 0644)
		if _, err := Load(p, "/home/bbs"); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
