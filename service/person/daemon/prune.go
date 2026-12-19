// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// The accounts the upgrade leaves out (Import with Prune): accounts no
// longer expire, so those the old site was about to expire and that no
// email can unlock go once, freeing their IDs and emails.

import (
	"fmt"
	"os"
	"strings"
)

const (
	permLoginOK    = 000000000020
	permXempt      = 000000000400
	permSysop      = 000000040000
	permViolateLaw = 000000400000
)

// Prune tells the accounts Import leaves out.
type Prune struct {
	Now       int64           // unix time
	UnregDays int64           // unregistered accounts kept since their last login
	Pending   map[string]bool // lower-cased userids with a registration form waiting
	// OldEmail tells whether regmaild had an email of the account.
	OldEmail func(userid string, firstlogin uint32) bool
}

// Drop tells why account f goes, or "" if it stays: ones never
// registered not logged in for UnregDays or with no email; ones that ever
// registered (ever: even if unregistered since) with no email past PTT's
// keep days or a year. Exempt (PERM_XEMPT, sysops, guest), held by sysops,
// law-breaking and waiting ones stay.
func (p *Prune) Drop(f Fields, ever bool) string {
	name := strings.ToLower(f.UserID)
	if f.Userlevel&(permXempt|permSysop|permViolateLaw) != 0 || Reserved(f.Registration.Justify) ||
		name == "guest" || name == "sysop" || p.Pending[name] {
		return ""
	}
	days := (p.Now - f.Counters.LastLogin) / 86400
	email := HasEmail(string(f.Registration.Email)) ||
		(p.OldEmail != nil && p.OldEmail(f.UserID, f.Firstlogin))
	switch {
	case !ever && days > p.UnregDays:
		return fmt.Sprintf("never registered, %d days", days)
	case !ever && !email:
		return "never registered, no email"
	case ever && !email && days > min(keepDays(f.Counters.NumLoginDays), 365):
		return fmt.Sprintf("expired, %d days, no email", days)
	}
	return ""
}

// HasEmail tells whether e looks like an email (not the old "x").
func HasEmail(e string) bool {
	at := strings.LastIndexByte(e, '@')
	return at > 0 && at < len(e)-1 && !strings.ContainsAny(e, " \t\r\n")
}

// keepDays is how long PTT kept a registered account since its last login.
func keepDays(loginDays int64) int64 {
	if loginDays > 730 {
		return min(120+(loginDays-730)/5, 730)
	}
	return 120
}

// ReadPending reads the userids of a reg.wait file (none if missing).
func ReadPending(path string) (map[string]bool, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, l := range strings.Fields(string(b)) {
		m[strings.ToLower(l)] = true
	}
	return m, nil
}

// PrunedSuffix is added to LegacySlots for the list of the accounts left
// out: "slot userid reason" lines.
const PrunedSuffix = ".pruned"
