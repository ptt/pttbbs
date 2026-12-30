// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"fmt"
	"log"
	"slices"
	"strings"
)

type moderatorsBBS interface {
	// Staff is who runs a board (or a group of boards), for a who may
	// change it: an admin, or an operator of a group it is in.
	Staff(a Actor, board string) (Staff, error)
	SetStaff(a Actor, board string, persons []uint64, notes string) error
	// GrantModerator gives a person the permission that moderators of the
	// board need, and tells their sessions; false if they had it.
	GrantModerator(a Actor, board, person string) (bool, error)
	// ModlogModerators records what changed.
	ModlogModerators(a Actor, was, is Staff, reason string) error
}

type Staff struct {
	Board      string
	Moderators []string // but for those whose accounts are gone
	Notes      string   // shown with them
}

const (
	maxModerators     = 4 // MAX_BMs
	maxModeratorNotes = 12
)

// SetModerators sets who moderates a board, in that order, and the notes
// (nil: as they are); the reason, if any, is for the modlog. Those who lack the permission get it, and are
// returned; taking it back is for util/check_moderators, which knows of all
// the boards they moderate.
func (f *Flows) SetModerators(a Actor, board string, names []string, notes *string, reason string) (granted []string, err error) {
	was, err := f.BBS.Staff(a, board)
	if err != nil {
		return nil, err
	}
	is := Staff{Board: was.Board, Notes: was.Notes}
	if notes != nil {
		is.Notes = oneLine(*notes)
		if err := fits("notes", is.Notes, maxModeratorNotes); err != nil {
			return nil, err
		}
	}
	if len(names) > maxModerators {
		return nil, &Error{ErrInvalid.Name, fmt.Sprintf("at most %d moderators", maxModerators)}
	}
	var ids []uint64
	for _, n := range names {
		p, err := f.BBS.Person(strings.TrimSpace(n))
		if err != nil {
			return nil, &Error{AsError(err).Name, n}
		}
		if slices.Contains(ids, p.ID) {
			return nil, &Error{ErrInvalid.Name, p.Name + " is there twice"}
		}
		ids = append(ids, p.ID)
		is.Moderators = append(is.Moderators, p.Name)
	}
	if err := f.BBS.SetStaff(a, is.Board, ids, is.Notes); err != nil {
		return nil, err
	}

	// Set now: what fails from here on is logged.
	if !slices.Equal(was.Moderators, is.Moderators) || was.Notes != is.Notes {
		if err := f.BBS.ModlogModerators(a, was, is, oneLine(reason)); err != nil {
			log.Printf("[bof.svc] modlog of %s: moderators %v by %s: %v", is.Board, is.Moderators, a.Name, err)
		}
	}
	return f.grantModerators(a, is), nil
}

func (f *Flows) grantModerators(a Actor, s Staff) (granted []string) {
	for _, n := range s.Moderators {
		if ok, err := f.BBS.GrantModerator(a, s.Board, n); err != nil {
			log.Printf("[bof.svc] permission of %s, moderator of %s: %v", n, s.Board, err)
		} else if ok {
			granted = append(granted, n)
		}
	}
	return granted
}
