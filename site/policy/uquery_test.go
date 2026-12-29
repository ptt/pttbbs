// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package policy

import (
	"fmt"
	"testing"
	"time"

	"bof-site/siteconst"
	"bof/siteapi"
)

func TestQueryLoginsExhaustiveParity(t *testing.T) {
	const legacyMask = siteconst.PERM_SYSOP | siteconst.PERM_ACCOUNTS | siteconst.PERM_POLICE_MAN
	for _, ps := range everyPerms() {
		p := who(ps)
		want := ps&legacyMask != 0
		got := Ask(world{}, &p, siteapi.CanBBSQueryLogins, Target{}).OK()
		if got != want {
			t.Fatalf("mismatch perms=0x%x: got=%v want=%v", ps, got, want)
		}
	}
}

func TestNormalizeLoginQuery(t *testing.T) {
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)

	q := LoginQuery{UserIDs: []string{"alice"}}
	if err := NormalizeLoginQuery(&q, now); err != nil {
		t.Fatalf("valid query failed: %v", err)
	}
	if q.Year != 2026 || q.MDS != 101 || q.MDE != 1231 {
		t.Fatalf("unexpected defaults: %+v", q)
	}

	// Needs userid or ip.
	if err := NormalizeLoginQuery(&LoginQuery{Year: 2026}, now); err == nil {
		t.Fatal("expected error for empty userids and ips")
	}
	// Bad date range.
	if err := NormalizeLoginQuery(&LoginQuery{Year: 2026, MDS: 1201, MDE: 1101, UserIDs: []string{"a"}}, now); err == nil {
		t.Fatal("expected error for mds > mde")
	}
	// Too many userids (>16).
	var tooMany []string
	for i := range UQueryMaxTerms + 1 {
		tooMany = append(tooMany, fmt.Sprintf("user%02d", i))
	}
	if err := NormalizeLoginQuery(&LoginQuery{Year: 2026, UserIDs: tooMany}, now); err == nil {
		t.Fatal("expected error for >16 userids")
	}
	// Too many IPs (>16).
	var tooManyIPs []string
	for i := range UQueryMaxTerms + 1 {
		tooManyIPs = append(tooManyIPs, fmt.Sprintf("10.0.0.%d", i+1))
	}
	if err := NormalizeLoginQuery(&LoginQuery{Year: 2026, IPs: tooManyIPs}, now); err == nil {
		t.Fatal("expected error for >16 IPs")
	}
}
