// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Account is an account as person.svc gives and takes it (package wire).
// Its texts are UTF-8. Fields the record has beyond
// these stay as they are.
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
