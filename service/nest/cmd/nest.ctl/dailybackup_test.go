// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyRoots(t *testing.T) {
	dest := t.TempDir()
	one := []string{"/d0/backup/x"}
	two := []string{"/d0/backup/x", "/d1/backup/x"}

	roots, err := copyRoots(dest, false, one)
	if err != nil || len(roots) != 1 || roots[0] != dest {
		t.Fatalf("one engine: %v %v, want [%s]", roots, err, dest)
	}
	roots, err = copyRoots(dest, false, two)
	if err != nil || roots[0] != filepath.Join(dest, "shard-0") || roots[1] != filepath.Join(dest, "shard-1") {
		t.Fatalf("two engines: %v %v", roots, err)
	}
	roots, err = copyRoots("", true, two)
	if err != nil || roots[0] != "/d1/backup/shard-0" || roots[1] != "/d0/backup/shard-1" {
		t.Fatalf("cross: %v %v", roots, err)
	}
	roots, err = copyRoots("", false, one)
	if err != nil || roots[0] != "" {
		t.Fatalf("none: %v %v", roots, err)
	}

	// Backups of the old layout must be moved first.
	if err := os.Mkdir(filepath.Join(dest, "shard-0"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := copyRoots(dest, false, one); err == nil {
		t.Fatal("one engine with dest/shard-0: want an error")
	}
	if _, err := copyRoots(dest, false, two); err != nil {
		t.Fatalf("two engines with dest/shard-0: %v", err)
	}
}
