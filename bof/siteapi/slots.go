// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package siteapi

// LegacySlot is an account as values of before person.svc name it: by its
// slot, which others may have had, and when it was made.
type LegacySlot struct {
	PersonID   uint32 // 0: nobody
	Firstlogin uint32
}

// LegacySlotHolder is another account that Slot (from 1) had.
type LegacySlotHolder struct {
	Slot int
	LegacySlot
}
