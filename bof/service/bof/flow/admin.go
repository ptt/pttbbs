// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import "strings"

// VerifyEmailUser is an account that once verified an email.
type VerifyEmailUser struct {
	PersonID uint32
	UserID   string
	Time     int64
	Current  bool
	Deleted  bool
}

type VerifySearchResult struct {
	Blocked bool // for new accounts
	Users   []VerifyEmailUser
}

type UserSearchEntry struct {
	PersonID     uint32
	UserID       string
	Nickname     string
	Realname     string
	Email        string
	Lasthost     string
	NumLoginDays int
	NumPosts     int
	Perms        uint32
}

type adminBBS interface {
	// These also tell of it in BN_SECURITY and the logs, and the sessions
	// of the person.
	SetPerms(a Actor, person string, set, clear uint32, reason string) (id uint64, after uint32, err error)
	AdminSetEmail(a Actor, person, email, reason string) error
	AdminAdjust(a Actor, person string, numLoginDays, numPosts *int, reason string) error
	AdminDisable2FA(a Actor, person, reason string) error
	AdminResetPassword(a Actor, person, fhash, bhash string, witnesses []string) error
	// ViolateLaw gives a ticket, or removes the account.
	ViolateLaw(a Actor, person, reason string, kill bool) error
	VerifySearch(a Actor, email string) (VerifySearchResult, error)
	SearchUsers(a Actor, query string, needApproval bool, limit int) ([]UserSearchEntry, error)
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

func (f *Flows) AdminSetEmail(a Actor, person, email, reason string) error {
	if email = oneLine(email); !strings.Contains(email, "@") {
		return &Error{ErrInvalid.Name, "email"}
	}
	if reason = oneLine(reason); reason == "" {
		return &Error{ErrInvalid.Name, "reason"}
	}
	return f.BBS.AdminSetEmail(a, person, email, reason)
}

func (f *Flows) AdminAdjust(a Actor, person string, numLoginDays, numPosts *int, reason string) error {
	if reason = oneLine(reason); reason == "" {
		return &Error{ErrInvalid.Name, "reason"}
	}
	if numLoginDays == nil && numPosts == nil {
		return &Error{ErrInvalid.Name, "nothing_to_change"}
	}
	if numLoginDays != nil && *numLoginDays < 0 {
		return &Error{ErrInvalid.Name, "num_login_days"}
	}
	if numPosts != nil && *numPosts < 0 {
		return &Error{ErrInvalid.Name, "num_posts"}
	}
	return f.BBS.AdminAdjust(a, person, numLoginDays, numPosts, reason)
}

func (f *Flows) AdminDisable2FA(a Actor, person, reason string) error {
	if reason = oneLine(reason); reason == "" {
		return &Error{ErrInvalid.Name, "reason"}
	}
	return f.BBS.AdminDisable2FA(a, person, reason)
}

const passwordWitnesses = 3

// AdminResetPassword needs others who vouch for the person, as in mbbsd.
func (f *Flows) AdminResetPassword(a Actor, person, newPassword string, witnesses []string) error {
	if len(witnesses) != passwordWitnesses {
		return &Error{ErrInvalid.Name, "witnesses"}
	}
	for i, w := range witnesses {
		for _, before := range witnesses[:i] {
			if strings.EqualFold(w, before) {
				return &Error{ErrInvalid.Name, "witnesses"}
			}
		}
	}
	if f.PasswordAllowed != nil && !f.PasswordAllowed(person, newPassword) {
		return &Error{ErrInvalid.Name, "password"}
	}
	fhash, bhash, err := f.BBS.HashPassword(newPassword)
	if err != nil {
		return err
	}
	return f.BBS.AdminResetPassword(a, person, fhash, bhash, witnesses)
}

func (f *Flows) ViolateLaw(a Actor, person, action, reason string) error {
	if action != "ticket" && action != "kill" {
		return &Error{ErrInvalid.Name, "action"}
	}
	if reason = oneLine(reason); reason == "" {
		return &Error{ErrInvalid.Name, "reason"}
	}
	return f.BBS.ViolateLaw(a, person, reason, action == "kill")
}

func (f *Flows) VerifySearch(a Actor, email string) (VerifySearchResult, error) {
	email = oneLine(email)
	if !strings.Contains(email, "@") {
		return VerifySearchResult{}, &Error{ErrInvalid.Name, "email"}
	}
	return f.BBS.VerifySearch(a, email)
}

const maxUserSearch = 100

// SearchUsers finds query in what admins see of accounts.
func (f *Flows) SearchUsers(a Actor, query string, needApproval bool, limit int) ([]UserSearchEntry, error) {
	query = oneLine(query)
	if query == "" && !needApproval {
		return nil, &Error{ErrInvalid.Name, "query"}
	}
	if limit <= 0 || limit > maxUserSearch {
		limit = maxUserSearch
	}
	return f.BBS.SearchUsers(a, query, needApproval, limit)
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
