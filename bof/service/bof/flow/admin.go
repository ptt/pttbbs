// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

type adminBBS interface {
	// These also tell of it in BN_SECURITY and the logs, and the sessions
	// of the person.
	SetPerms(a Actor, person string, set, clear uint32, reason string) (id uint64, after uint32, err error)
	PurgePerson(a Actor, person, reason string) error
	RemovePerson(a Actor, person, reason string) error
	RestorePerson(a Actor, person string) error
	RemoveBoard(a Actor, board, reason string) error
	// PasswordChanged: byEmail is the email that proved who a is, if the
	// password was reset by one.
	PasswordChanged(a Actor, byEmail string) error
}

// SetPerms sets and clears permissions of a person. An admin says why.
func (f *Flows) SetPerms(a Actor, person string, set, clear uint32, reason string) (uint64, uint32, error) {
	if reason = oneLine(reason); reason == "" {
		return 0, 0, &Error{ErrInvalid.Name, "reason"}
	}
	return f.BBS.SetPerms(a, person, set, clear, reason)
}

// PurgePerson deletes an account, with its mails and what it moderates.
func (f *Flows) PurgePerson(a Actor, person, reason string) error {
	if reason = oneLine(reason); reason == "" {
		return &Error{ErrInvalid.Name, "reason"}
	}
	return f.BBS.PurgePerson(a, person, reason)
}

// RemovePerson marks an account removed (reversible via RestorePerson).
func (f *Flows) RemovePerson(a Actor, person, reason string) error {
	if reason = oneLine(reason); reason == "" {
		return &Error{ErrInvalid.Name, "reason"}
	}
	return f.BBS.RemovePerson(a, person, reason)
}

// RestorePerson restores a previously removed account.
func (f *Flows) RestorePerson(a Actor, person string) error {
	if person = oneLine(person); person == "" {
		return &Error{ErrInvalid.Name, "person_name"}
	}
	return f.BBS.RestorePerson(a, person)
}

// RemoveCommunity deletes a board, or a group without boards in it.
func (f *Flows) RemoveCommunity(a Actor, board, reason string) error {
	return f.BBS.RemoveBoard(a, board, oneLine(reason))
}

// PasswordChanged tells a, whose password was just changed.
func (f *Flows) PasswordChanged(a Actor, byEmail string) error {
	return f.BBS.PasswordChanged(a, oneLine(byEmail))
}
