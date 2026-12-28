// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import "bof/siteapi"

// Rules tell who may do what. They change nothing, and any number may be asked
// at a time.
type Rules interface {
	// Check gives a verdict for each of abilities.
	Check(a Actor, abilities []siteapi.Ability, of AbilityTarget) ([]Verdict, error)
	// CommunityAccess gives what a is to every board by its place, from the
	// first one; what a byte means is of the site. If it is not complete, it
	// is to be asked again soon.
	CommunityAccess(a Actor) (access []byte, complete bool, err error)
}

// AbilityTarget is what of; what an ability does not need is left out.
type AbilityTarget struct {
	BoardID int32 // 0: none
	Post    *AbilityPost
	Person  string
}

// AbilityPost is a post as the caller has it in its list.
type AbilityPost struct {
	Creator                 string
	MadeAt                  int64 // 0: not known
	Hidden, Locked, Deleted bool
}

// Verdict is allowed if Error is "". Why may tell more even then.
type Verdict struct {
	Error string
	Why   siteapi.Denial
}
