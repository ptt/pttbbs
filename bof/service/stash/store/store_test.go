// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"path/filepath"
	"testing"

	"bof/service/stash/config"
)

func openTestStore(t *testing.T, opts Options) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "stash.pebble"), opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestValidateRootAndName(t *testing.T) {
	for _, ok := range []string{"site", "person:1", "person:4294967296", "community:42"} {
		if err := config.ValidateRoot(ok); err != nil {
			t.Errorf("ValidateRoot(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"", "user:1", "board:SYSOP", "person:0", "person:01", "person:-1", "community:abc"} {
		if err := config.ValidateRoot(bad); err == nil {
			t.Errorf("ValidateRoot(%q) = nil, want error", bad)
		}
	}
	if err := config.ValidateName("bookmark:123"); err != nil {
		t.Errorf("ValidateName valid: %v", err)
	}
	for _, bad := range []string{"", "has space", "bad\x00name"} {
		if err := config.ValidateName(bad); err == nil {
			t.Errorf("ValidateName(%q) = nil, want error", bad)
		}
	}
}

func TestCRUDAndY2038(t *testing.T) {
	now := int64(2500000000) // past 2038
	st := openTestStore(t, Options{Now: func() int64 { return now }})

	if _, found, err := st.Get("person:1", "bookmark:10"); err != nil || found {
		t.Fatalf("initial Get = (%v, %v), want not found", found, err)
	}

	item, err := st.Put("person:1", "bookmark:10", []byte(`{"post_id":10}`), 60, nil)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if item.Updated != now || item.Expires != now+60 {
		t.Fatalf("unexpected timestamps: %+v", item)
	}

	got, found, err := st.Get("person:1", "bookmark:10")
	if err != nil || !found || string(got.Value) != `{"post_id":10}` {
		t.Fatalf("Get = (%+v, %v, %v)", got, found, err)
	}

	// Optimistic concurrency conflict
	bad := int64(1)
	if _, err := st.Put("person:1", "bookmark:10", []byte(`x`), 0, &bad); !errors.Is(err, ErrConflict) {
		t.Fatalf("Put conflict = %v, want ErrConflict", err)
	}

	// Expiry
	now += 61
	if _, found, err := st.Get("person:1", "bookmark:10"); err != nil || found {
		t.Fatalf("expired Get = (%v, %v), want not found", found, err)
	}

	// Delete cleans up expired record
	if deleted, err := st.Delete("person:1", "bookmark:10"); err != nil || deleted {
		t.Fatalf("Delete expired = (%v, %v), want (false, nil)", deleted, err)
	}
}

func TestListQuotaAndPurge(t *testing.T) {
	now := int64(1700000000)
	st := openTestStore(t, Options{
		MaxValueBytes:     16,
		MaxEntriesPerRoot: 3,
		MaxBytesPerRoot:   32,
		Now:               func() int64 { return now },
	})

	for _, name := range []string{"bookmark:1", "bookmark:2", "prefs:ui"} {
		if _, err := st.Put("person:7", name, []byte("ok"), 0, nil); err != nil {
			t.Fatalf("Put %s: %v", name, err)
		}
	}
	if _, err := st.Put("person:7", "bookmark:3", []byte("ok"), 0, nil); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("quota Put = %v, want ErrQuotaExceeded", err)
	}
	if _, err := st.Put("person:7", "bookmark:1", []byte("this value is way too long"), 0, nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("too large Put = %v, want ErrTooLarge", err)
	}

	items, next, err := st.List("person:7", "bookmark:", "", 1, false)
	if err != nil || len(items) != 1 || items[0].Name != "bookmark:1" || next != "bookmark:1" {
		t.Fatalf("List page 1 = (%+v, %q, %v)", items, next, err)
	}
	items, next, err = st.List("person:7", "bookmark:", next, 10, true)
	if err != nil || len(items) != 1 || items[0].Name != "bookmark:2" || string(items[0].Value) != "ok" || next != "" {
		t.Fatalf("List page 2 = (%+v, %q, %v)", items, next, err)
	}

	n, err := st.Purge("person:7")
	if err != nil || n != 3 {
		t.Fatalf("Purge = (%d, %v), want (3, nil)", n, err)
	}
	items, _, err = st.List("person:7", "", "", 10, false)
	if err != nil || len(items) != 0 {
		t.Fatalf("List after Purge = (%+v, %v)", items, err)
	}
}
