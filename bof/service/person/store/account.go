// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"crypto/sha256"
	"encoding/hex"
)

// Auth holds the password hashes of an account, stored at 'p'+id+'a'.
type Auth struct {
	FHash Text `json:"bbs_fhash,omitempty"`
	BHash Text `json:"bbs_bhash,omitempty"`
}

// Fingerprint identifies the current password hashes for JWT invalidation.
func (a Auth) Fingerprint() string {
	h := sha256.New()
	h.Write(a.FHash)
	h.Write([]byte{0})
	h.Write(a.BHash)
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// Perms holds the permission bits, role, and 2FA mode, stored at 'p'+id+'w'.
type Perms struct {
	Userlevel uint32 `json:"userlevel,omitempty"`
	Role      uint32 `json:"bbs_role,omitempty"`
	TwoFA     uint8  `json:"u_2fa,omitempty"`
}

// ShmEntry is the minimal per-account snapshot needed to populate person SHM.
type ShmEntry struct {
	PersonID     uint32
	UserID       string
	Published    int64
	Userlevel    uint32
	Role         uint32
	ShowNSFW     bool
	Badpost      uint8
	NumLoginDays uint32
}

// AuthInfo is the minimal subset read on AUTH / LOGIN / CHECK_LOGIN.
type AuthInfo struct {
	Person   *Person
	Auth     Auth
	Perms    Perms
	LastHost string
}

// Account is an account as person.svc gives and takes it (package wire).
// Its texts are UTF-8.
type Account struct {
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	Published int64  `json:"published_at"` // the BBS's firstlogin
	Userlevel uint32 `json:"bbs_userlevel"`
	Role      uint32 `json:"bbs_role"`
	FHash     Text   `json:"bbs_fhash"` // of the password, by DES and bcrypt
	BHash     Text   `json:"bbs_bhash"`
	TwoFA     uint8  `json:"bbs_2fa"`
	Registration
	Settings
	Extra
	Counters `json:"bbs"`
}
