// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package svcconf

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0755)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestParseFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "search.svc.conf")
	write(t, path, `
# Sample search config
max-entries = 8192
max-indices: 67108864
max_aid_entries = 131072
aid_table_min_reqs = 100
srexpire_grace = 5s
gcpercent 100
pprof-addr = 127.0.0.1:6060
daemon = false
debug

# Flag styles
-v
-cache-ttl=2h
-log /tmp/x.log
`)
	args, err := ParseFile(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"-max-entries=8192",
		"-max-indices=67108864",
		"-max-aid-entries=131072",
		"-aid-table-min-reqs=100",
		"-srexpire-grace=5s",
		"-gcpercent=100",
		"-pprof-addr=127.0.0.1:6060",
		"-d=false",
		"-D",
		"-v",
		"-cache-ttl=2h",
		"-log", "/tmp/x.log",
	}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("got %v, want %v", args, want)
	}
}

func TestParseFileFix(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.conf")
	write(t, path, "interval = 60\nother = 60\n")
	fix := func(key, val string) string {
		if key == "interval" {
			return val + "s"
		}
		return val
	}
	args, err := ParseFile(path, fix)
	if err != nil || !reflect.DeepEqual(args, []string{"-interval=60s", "-other=60"}) {
		t.Fatalf("got %v %v", args, err)
	}
}

func TestLoad(t *testing.T) {
	home := t.TempDir()
	// None there: nothing read.
	if c, err := Load(home, "readmark.svc", nil, nil); err != nil || c.Path != "" || c.Loaded {
		t.Fatalf("none: %+v %v", c, err)
	}
	def := filepath.Join(home, "etc", "readmark.svc.conf")
	write(t, def, "cache-users = 5\n")
	c, err := Load(home, "readmark.svc", []string{"-v"}, nil)
	if err != nil || c.Path != def || !c.Loaded || !reflect.DeepEqual(c.Args, []string{"-cache-users=5"}) {
		t.Fatalf("default: %+v %v", c, err)
	}
	other := filepath.Join(home, "other.conf")
	write(t, other, "cache-users = 7\n")
	for _, cli := range [][]string{{"-conf", other}, {"-c=" + other}, {"--conf=" + other}} {
		if c, err := Load(home, "readmark.svc", cli, nil); err != nil || c.Path != other ||
			!reflect.DeepEqual(c.Args, []string{"-cache-users=7"}) {
			t.Fatalf("%v: %+v %v", cli, c, err)
		}
	}
	if c, err := Load(home, "readmark.svc", []string{"-conf", "none"}, nil); err != nil || c.Loaded {
		t.Fatalf("none: %+v %v", c, err)
	}
	// Missing: no error, nothing read.
	if c, err := Load(home, "readmark.svc", []string{"-conf", other + ".x"}, nil); err != nil || c.Loaded {
		t.Fatalf("missing: %+v %v", c, err)
	}
}

func TestExpandVerbose(t *testing.T) {
	got := ExpandVerbose([]string{"-vvv", "-v", "-verbose", "--vv", "x"})
	want := []string{"-v", "-v", "-v", "-v", "-verbose", "--vv", "x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestParseFileStopsAtSection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "readmark.svc.conf")
	write(t, path, "cache-mb = 64\n[backup]\ndest = ~/backup/readmark\n")
	args, err := ParseFile(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"-cache-mb=64"}; !reflect.DeepEqual(args, want) {
		t.Errorf("got %v, want %v", args, want)
	}
}
