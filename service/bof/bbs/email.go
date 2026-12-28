// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include "shim.h"
*/
import "C"

import "bof/service/bof/flow"

func (b BBS) Contact(user string) (flow.Contact, error) {
	var out C.shim_contact_t
	err := b.callAs(flow.Actor{Name: user}, about{}, func(c []*C.char) C.int { return C.shim_contact(c[0], &out) }, user)
	return flow.Contact{Email: C.GoString(&out.email[0]), MayAccept: out.may_accept != 0}, err
}

func (BBS) EmailAccepts(email string) (bool, error) {
	var ok C.int
	err := call(func(c []*C.char) C.int { return C.shim_email_accepts(c[0], &ok) }, email)
	return ok != 0, err
}

func (b BBS) SetContact(a flow.Actor, email, justify string) error {
	return b.callAs(a, about{}, func(c []*C.char) C.int { return C.shim_set_contact(c[0], c[1], c[2], c[3]) },
		a.Name, a.From, email, justify)
}

func (BBS) ContactChanged(a flow.Actor, tag, old, email string) error {
	return call(func(c []*C.char) C.int { return C.shim_contact_changed(c[0], c[1], c[2], c[3], c[4]) },
		a.Name, a.From, tag, old, email)
}
