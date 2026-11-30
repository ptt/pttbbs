// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "mailbox.svc.conf")
	c, err := Load(path, home)
	if err != nil || len(c.Flags) != 0 || c.Backup.Keep != 14 {
		t.Fatalf("missing file: %v %+v", err, c)
	}
	os.WriteFile(path, []byte(`# comment
cache_mb = 128
datadir = ~/db/mailbox.db

[backup]
dest = ~/backup/mailbox
keep = 7
keep-local = 3
verify = sun
`), 0644)
	c, err = Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Flags) != 2 || c.Flags[0] != (Flag{"cache-mb", "128"}) ||
		c.Flags[1] != (Flag{"datadir", filepath.Join(home, "db", "mailbox.db")}) {
		t.Errorf("flags %+v", c.Flags)
	}
	b := c.Backup
	if b.Dest != filepath.Join(home, "backup", "mailbox") || b.Keep != 7 || b.KeepLocal != 3 || b.Verify != "sun" {
		t.Errorf("backup %+v", b)
	}

	for _, bad := range []string{"nope = 1\n", "[gem]\n", "[backup]\nkeep = 0\n", "[backup]\ncross = maybe\nwhat = 1\n", "word\n"} {
		os.WriteFile(path, []byte(bad), 0644)
		if _, err := Load(path, home); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
