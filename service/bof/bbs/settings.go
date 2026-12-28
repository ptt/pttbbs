// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include "shim.h"
*/
import "C"

import (
	"sync"

	"bof/service/bof/flow"
)

// hashMu is for the hashes of passwords, which need no BBS but are not
// thread-safe (fcrypt), and slow.
var hashMu sync.Mutex

func (BBS) CheckPassword(user, plain string) (bool, error) {
	var h C.shim_hashes_t
	if err := call(func(c []*C.char) C.int { return C.shim_password_hashes(c[0], &h) }, user); err != nil {
		return false, err
	}
	ok := false
	err := callWith(&hashMu, func(c []*C.char) C.int {
		ok = C.shim_check_password(&h, c[0]) != 0
		return 0
	}, plain)
	return ok, err
}

func (BBS) HashPassword(plain string) (fhash, bhash string, err error) {
	var h C.shim_hashes_t
	err = callWith(&hashMu, func(c []*C.char) C.int { return C.shim_hash_password(c[0], &h) }, plain)
	return C.GoString(&h.fhash[0]), C.GoString(&h.bhash[0]), err
}

func (BBS) SetPassword(a flow.Actor, fhash, bhash string) error {
	return call(func(c []*C.char) C.int { return C.shim_set_password(c[0], c[1], c[2], c[3]) },
		a.Name, a.From, fhash, bhash)
}

func (b BBS) GenerateTotp(a flow.Actor) (flow.TotpSecret, error) {
	var t C.shim_totp_t
	err := b.callAs(a, about{}, func(c []*C.char) C.int { return C.shim_generate_totp(c[0], c[1], &t) }, a.Name, a.From)
	if err != nil {
		return flow.TotpSecret{}, err
	}
	out := flow.TotpSecret{URL: C.GoString(&t.url[0]), Secret: C.GoString(&t.secret[0])}
	for i := range t.backup_codes {
		out.BackupCodes = append(out.BackupCodes, C.GoString(&t.backup_codes[i][0]))
	}
	return out, nil
}

func (b BBS) UpdateTotp(a flow.Actor, token string, enabled bool) error {
	return b.callAs(a, about{}, func(c []*C.char) C.int { return C.shim_update_totp(c[0], c[1], c[2], cbool(enabled)) },
		a.Name, a.From, token)
}

func (b BBS) VerifyTotp(a flow.Actor, token string) error {
	return b.callAs(a, about{}, func(c []*C.char) C.int { return C.shim_verify_totp(c[0], c[1], c[2]) }, a.Name, a.From, token)
}

func (b BBS) SaveSettings(a flow.Actor, displayName *string, showNSFW *bool) error {
	var name string
	nsfw := C.int(-1)
	if displayName != nil {
		name = *displayName
	}
	if showNSFW != nil {
		nsfw = cbool(*showNSFW)
	}
	return b.callAs(a, about{}, func(c []*C.char) C.int {
		if displayName == nil {
			return C.shim_save_settings(c[0], c[1], nil, nsfw)
		}
		return C.shim_save_settings(c[0], c[1], c[2], nsfw)
	}, a.Name, a.From, name)
}

func (BBS) SetBio(a flow.Actor, bio string) error {
	return call(func(c []*C.char) C.int { return C.shim_set_bio(c[0], c[1]) }, a.Name, bio)
}

func (BBS) SetAgreement(a flow.Actor, version int) error {
	return call(func(c []*C.char) C.int { return C.shim_set_agreement(c[0], c[1], C.int(version)) }, a.Name, a.From)
}

func (BBS) SetEmail(a flow.Actor, email string) error {
	return call(func(c []*C.char) C.int { return C.shim_set_email(c[0], c[1], c[2]) }, a.Name, a.From, email)
}

func (BBS) LogUnlocked(a flow.Actor) error {
	return call(func(c []*C.char) C.int { return C.shim_log_unlocked(c[0], c[1]) }, a.Name, a.From)
}

func (BBS) CheckNewName(name string) error {
	return call(func(c []*C.char) C.int { return C.shim_check_new_name(c[0]) }, name)
}
