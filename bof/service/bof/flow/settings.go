// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"log"
)

const (
	errIncorrectLogin   = "incorrect_login"
	errInvalidPassword  = "invalid_password"
	errPasswordMismatch = "passwords_dont_match"
)

const maxBio = 64 << 10 // bytes

// TotpSecret is a new secret of 2FA, for the authenticator of the person.
type TotpSecret struct {
	URL, Secret string
	BackupCodes []string
}

type settingsBBS interface {
	// Hashing is slow: these do not keep others from the BBS meanwhile.
	CheckPassword(user, plain string) (bool, error)
	HashPassword(plain string) (fhash, bhash string, err error)

	SetPassword(a Actor, fhash, bhash string) error
	GenerateTotp(a Actor) (TotpSecret, error)
	UpdateTotp(a Actor, token string, enabled bool) error
	VerifyTotp(a Actor, token string) error
	// SaveSettings and the like keep what is nil.
	SaveSettings(a Actor, displayName *string, showNSFW *bool) error
	SetBio(a Actor, bio string) error
	SetAgreement(a Actor, version int) error
	// SetEmail sets a contact email that nobody verified.
	SetEmail(a Actor, email string) error
	LogUnlocked(a Actor) error
	CheckNewName(name string) error
}

// Settings are what a person changes of oneself; nil keeps it.
type Settings struct {
	DisplayName *string
	ShowNSFW    *bool
	Bio         *string
}

func (f *Flows) SaveSettings(a Actor, s Settings) error {
	if s.Bio != nil && len(*s.Bio) > maxBio {
		return &Error{ErrInvalid.Name, "bio"}
	}
	if s.DisplayName != nil || s.ShowNSFW != nil {
		if err := f.BBS.SaveSettings(a, s.DisplayName, s.ShowNSFW); err != nil {
			return err
		}
	}
	if s.Bio != nil {
		return f.BBS.SetBio(a, *s.Bio)
	}
	return nil
}

// VerifyPassword tells whether plain is the password of a.
func (f *Flows) VerifyPassword(a Actor, plain string) error {
	if plain == "" {
		return &Error{Name: errIncorrectLogin}
	}
	ok, err := f.BBS.CheckPassword(a.Name, plain)
	if err == nil && !ok {
		err = &Error{Name: errIncorrectLogin}
	}
	return err
}

func (f *Flows) setPassword(a Actor, plain string) error {
	fhash, bhash, err := f.BBS.HashPassword(plain)
	if err != nil {
		return err
	}
	return f.BBS.SetPassword(a, fhash, bhash)
}

// ChangePassword also tells a of it.
func (f *Flows) ChangePassword(a Actor, old, plain, again string) error {
	if !f.PasswordAllowed(a.Name, plain) {
		return &Error{Name: errInvalidPassword}
	}
	if plain != again {
		return &Error{Name: errPasswordMismatch}
	}
	if err := f.VerifyPassword(a, old); err != nil {
		return err
	}
	return f.changePassword(a, plain, "")
}

// ResetPassword is for who proved to be a by a code mailed to email.
func (f *Flows) ResetPassword(a Actor, plain, email string) error {
	if email == "" {
		return &Error{ErrInvalid.Name, "email"}
	}
	if !f.PasswordAllowed(a.Name, plain) {
		return &Error{Name: errInvalidPassword}
	}
	return f.changePassword(a, plain, email)
}

func (f *Flows) changePassword(a Actor, plain, byEmail string) error {
	if err := f.setPassword(a, plain); err != nil {
		return err
	}
	// It is changed already.
	if err := f.PasswordChanged(a, byEmail); err != nil {
		log.Printf("[bof.svc] password of %s changed from %s, not told: %v", a.Name, a.From, err)
	}
	return nil
}

// SetPassword is for tools: any password, and nobody is told.
func (f *Flows) SetPassword(a Actor, plain string) error {
	if plain == "" {
		return ErrInvalid
	}
	return f.setPassword(a, plain)
}

// GenerateTotp makes a secret, which UpdateTotp turns on.
func (f *Flows) GenerateTotp(a Actor, password string) (TotpSecret, error) {
	if err := f.VerifyPassword(a, password); err != nil {
		return TotpSecret{}, err
	}
	return f.BBS.GenerateTotp(a)
}

// UpdateTotp turns 2FA on or off by a code of it; off by the password too.
func (f *Flows) UpdateTotp(a Actor, password, token string, enabled bool) error {
	if !enabled {
		if err := f.VerifyPassword(a, password); err != nil {
			return err
		}
	}
	return f.BBS.UpdateTotp(a, token, enabled)
}
