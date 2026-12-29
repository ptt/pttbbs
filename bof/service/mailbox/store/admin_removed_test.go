// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"testing"
)

// TestVerifyKeepsRemovedAccountMailbox ensures Verify(fix=true) preserves a
// removed (reversible) account's mailbox and only drops it once purged.
func TestVerifyKeepsRemovedAccountMailbox(t *testing.T) {
	state := "active"
	e := newEnv(t)
	e.s.opts.Published = func(box string) (uint32, error) {
		if state == "active" || state == "removed" {
			return 100, nil
		}
		return 0, errorf(ErrNoMailbox, "%s", box)
	}

	e.create(t, "Alice", "hello", "body")

	// Account removed: Verify(fix=true) must keep its mail intact.
	state = "removed"
	rep, err := e.s.Verify(true)
	if err != nil || !rep.OK || rep.Records != 1 {
		t.Fatalf("Verify(removed): rep=%+v err=%v", rep, err)
	}
	if n, _, err := e.s.List("Alice", false, false, 0, 10); err != nil || n != 1 {
		t.Fatalf("mails after remove+verify: n=%d err=%v", n, err)
	}

	// Account restored: mail is still there.
	state = "active"
	if n, _, err := e.s.List("Alice", false, false, 0, 10); err != nil || n != 1 {
		t.Fatalf("mails after restore: n=%d err=%v", n, err)
	}

	// Account purged: Verify(fix=true) cleans up orphaned mails.
	state = "purged"
	rep, err = e.s.Verify(true)
	if err != nil || rep.Records != 1 || len(rep.Problems) == 0 {
		t.Fatalf("Verify(purged): rep=%+v err=%v", rep, err)
	}
	rep2, err := e.s.Verify(false)
	if err != nil || !rep2.OK || rep2.Records != 0 {
		t.Fatalf("Verify after purge fix: rep=%+v err=%v", rep2, err)
	}
}
