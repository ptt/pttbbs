// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// The 2FA of an account, in core/:
//
//	'z' id -> TOTP (JSON): the secret (Lemmy's local_user.totp_2fa_secret)
//	          and the BBS-only backup codes; synced
//
// An account gets it from its .otpauth the first time it is used; the
// 2FA mode (u_2fa) is in 'w' and changes with it.

import (
	"encoding/json"
	"errors"

	"github.com/cockroachdb/pebble"
)

// BackupCode is a code that logs in once without the authenticator.
type BackupCode struct {
	Code string `json:"code"`
	Used bool   `json:"used,omitempty"`
}

// TOTP is the 2FA secret of an account (base32) and its backup codes.
type TOTP struct {
	Secret string       `json:"totp_2fa_secret"`
	Backup []BackupCode `json:"bbs_backup_codes,omitempty"`
}

// TOTP returns the 2FA of person id, and whether one is kept.
func (s *Store) TOTP(id uint32) (*TOTP, bool, error) {
	var t TOTP
	ok, err := getJSON(s.db, idKey('z', id), &t)
	if err != nil || !ok {
		return nil, false, err
	}
	return &t, true, nil
}

// PutTOTP keeps t as the 2FA of person id (from its .otpauth).
func (s *Store) PutTOTP(id uint32, t *TOTP) error {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	v, _ := json.Marshal(t)
	return s.db.Set(idKey('z', id), v, pebble.Sync)
}

// SetTOTP sets the 2FA of person id and its mode at once; nil t (with mode
// 0) drops it.
func (s *Store) SetTOTP(id uint32, t *TOTP, mode uint8) error {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	p, err := s.perms(id)
	if err != nil {
		return err
	}
	p.TwoFA = &mode
	b := s.db.NewBatch()
	defer b.Close()
	w, _ := json.Marshal(p)
	b.Set(idKey('w', id), w, nil)
	if t == nil {
		b.Delete(idKey('z', id), nil)
	} else {
		v, _ := json.Marshal(t)
		b.Set(idKey('z', id), v, nil)
	}
	return b.Commit(pebble.Sync)
}

var ErrNoTOTP = errors.New("bbs_no_2fa")

// UseBackupCode uses up code of person id, if it is one not used yet; the
// 2FA after is returned for its copy.
func (s *Store) UseBackupCode(id uint32, code string) (*TOTP, bool, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	var t TOTP
	ok, err := getJSON(s.db, idKey('z', id), &t)
	if err != nil || !ok {
		return nil, false, err
	}
	for i := range t.Backup {
		if !t.Backup[i].Used && t.Backup[i].Code == code && code != "" {
			t.Backup[i].Used = true
			v, _ := json.Marshal(&t)
			return &t, true, s.db.Set(idKey('z', id), v, pebble.Sync)
		}
	}
	return &t, false, nil
}
