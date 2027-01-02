// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strings"
	"time"

	"bof/lib/wire"
	"bof/service/person/client"
	"bof/service/person/protocol"
	"bof/service/person/store"
	"bof/service/register/daemon"
)

// verifyPhone records that userid verified phone, as register.svc does for
// those who type the code themselves: one phone serves one account for good,
// even if that is deleted.
func (c ctlClient) verifyPhone(userid, phone string, now time.Time) error {
	if rest, ok := strings.CutPrefix(phone, "8869"); ok {
		phone = "09" + rest // as it is kept and shown
	}
	e164, ok := daemon.ValidatePhone(phone)
	if !ok {
		return fmt.Errorf("bad phone %q (09 and 8 digits)", phone)
	}
	id, err := c.account(userid)
	if err != nil {
		return err
	}
	pc := client.New(c.sock)
	m, err := pc.Call(protocol.CmdVerifiedBy, client.Fields("method", client.VerifiedByPhone, "key", e164))
	if err != nil {
		return err
	}
	vs, err := wire.List[store.Verification](m, "person")
	if err != nil {
		return err
	}
	for _, v := range vs {
		if int64(v.Person) != id {
			return fmt.Errorf("the phone is of person %d already (person.ctl get %d)", v.Person, v.Person)
		}
	}
	// A new one would free the old one for another account.
	if old, err := pc.VerifiedKey(id, client.VerifiedByPhone); err != nil {
		return err
	} else if old != "" && old != e164 {
		return fmt.Errorf("%s verified another phone already (%s)", userid, old)
	}
	if err := pc.SetVerification(id, client.VerifiedByPhone, e164); err != nil {
		return err
	}
	_, err = pc.Call(protocol.CmdSetRegistration, client.Fields("id", id, "reason", "person.ctl accept-user -phone",
		"bbs_justify", "<SMS>: "+now.Format("01/02/2006 15:04:05 Mon")))
	return err
}
