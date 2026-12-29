// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"fmt"
	"strings"
)

// Role is who reads, and so what of the areas they see. mbbsd and the tools
// read as RoleAll and check people themselves; the web (mand) reads as
// RolePublic, so that a page is one call however deep it is.
type Role int

const (
	RoleAll    Role = iota
	RoleFriend      // boards and site: hidden entries visible, mod-only hidden
	RolePublic      // the boards and the site, without hidden entries
)

// ParseRole reads a role of the protocol ("all", "friend", "public").
func ParseRole(s string) (Role, error) {
	switch s {
	case "all":
		return RoleAll, nil
	case "friend":
		return RoleFriend, nil
	case "public":
		return RolePublic, nil
	}
	return RoleAll, fmt.Errorf("bad role %q", s)
}

// canRead tells whether r may read root: not the mail folders of people or
// a trash in public.
func (r Role) canRead(root string) bool {
	return r == RoleAll || root == "site" || strings.HasPrefix(root, "board:")
}

// sees tells whether r sees e.
func (r Role) sees(e *Entry) bool {
	switch r {
	case RoleAll:
		return true
	case RoleFriend:
		return !e.Meta.ModeratorOnly()
	default:
		return !e.Meta.Hidden() && !e.Meta.ModeratorOnly()
	}
}

// filter returns l as r sees it: what is hidden is not there, so a path
// through it is not found and indexes are those r lists.
func (r Role) filter(l *Listing) *Listing {
	if r == RoleAll {
		return l
	}
	var out *Listing
	for i := range l.Entries {
		if r.sees(&l.Entries[i]) {
			if out != nil {
				out.Entries = append(out.Entries, l.Entries[i])
			}
			continue
		}
		if out == nil {
			out = &Listing{Entries: append([]Entry(nil), l.Entries[:i]...)}
		}
	}
	if out == nil {
		return l
	}
	out.Recount()
	return out
}
