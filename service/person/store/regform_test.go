// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"testing"
	"time"
)

func TestRegFormLifecycle(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Unix(2150000000, 0) // past 2038 (Y2038-safe)
	s.now = func() time.Time { return now }

	rf1, err := s.SubmitRegForm(10, RegForm{
		Realname: "王小明",
		Career:   "台大資工",
		Address:  "台北市大安區",
		Email:    "a@example.com",
		Lasthost: "1.2.3.4",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rf1.ID != 1 || rf1.Status != RegFormPending || rf1.SubmittedAt != 2150000000 {
		t.Fatalf("rf1 = %+v", rf1)
	}
	if n, err := s.CountPendingRegForms(); err != nil || n != 1 {
		t.Fatalf("count = %d %v", n, err)
	}

	// Resubmit replaces pending queue entry.
	now = now.Add(time.Minute)
	rf2, err := s.SubmitRegForm(10, RegForm{
		Realname: "王大明",
		Career:   "台大資工",
		Address:  "台北市大安區",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rf2.ID != 2 {
		t.Fatalf("rf2.ID = %d", rf2.ID)
	}
	if n, err := s.CountPendingRegForms(); err != nil || n != 1 {
		t.Fatalf("count after resubmit = %d %v", n, err)
	}

	// Second user submits.
	now = now.Add(time.Minute)
	rf3, err := s.SubmitRegForm(20, RegForm{
		Realname: "陳小華",
		Career:   "工程師",
		Address:  "新竹市",
	})
	if err != nil {
		t.Fatal(err)
	}
	list, next, err := s.ListRegForms(true, 1, "")
	if err != nil || len(list) != 1 || list[0].ID != rf2.ID || next == "" {
		t.Fatalf("page1 = %+v next=%q err=%v", list, next, err)
	}
	list2, next2, err := s.ListRegForms(true, 1, next)
	if err != nil || len(list2) != 1 || list2[0].ID != rf3.ID || next2 != "" {
		t.Fatalf("page2 = %+v next=%q err=%v", list2, next2, err)
	}

	// Deny rf2.
	now = now.Add(time.Minute)
	d, err := s.DecideRegForm(rf2.ID, 1, false, "地址不完整", "")
	if err != nil || d.Status != RegFormDenied || d.DenyReason != "地址不完整" || d.DecidedAt != now.Unix() {
		t.Fatalf("denied = %+v err=%v", d, err)
	}
	if _, err := s.DecideRegForm(rf2.ID, 1, true, "", ""); err != ErrRegFormDecided {
		t.Fatalf("re-decide err = %v", err)
	}
	// Approve rf3.
	a, err := s.DecideRegForm(rf3.ID, 1, true, "", "verified@example.com")
	if err != nil || a.Status != RegFormApproved {
		t.Fatalf("approved = %+v err=%v", a, err)
	}
	if n, err := s.CountPendingRegForms(); err != nil || n != 0 {
		t.Fatalf("final count = %d %v", n, err)
	}
	// List all returns both decided forms.
	all, _, err := s.ListRegForms(false, 10, "")
	if err != nil || len(all) != 2 {
		t.Fatalf("all = %+v err=%v", all, err)
	}
}
