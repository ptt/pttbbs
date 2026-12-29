// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bof/service/nest/model"
	"bof-site/service/person/legacyslots"
)

// personForms tells the person ID of an account kept in its old form
// (user_t: slot and firstlogin), and the old form of the account of a
// person ID, while records of both forms are kept (model.PersonForms):
// from the table of legacy slots person.svc wrote at its import.
type personForms struct {
	slots *legacyslots.Table
}

func newPersonForms(slots *legacyslots.Table) *personForms {
	return &personForms{slots: slots}
}

func (f *personForms) Norm(p model.PersonID) model.PersonID {
	n, _ := f.NormErr(p)
	return n
}

// NormErr is Norm; the table always answers.
func (f *personForms) NormErr(p model.PersonID) (model.PersonID, error) {
	usernum, firstlogin := p.Usernum(), p.Firstlogin()
	if !p.IsOld() || usernum <= 0 || firstlogin == 0 {
		return p, nil
	}
	if id, ok := f.slots.Person(usernum, firstlogin); ok {
		return model.PersonOf(id), nil
	}
	return p, nil
}

// NormAt is Norm, and tells firstlogin 0 by whoever held the slot at at.
func (f *personForms) NormAt(p model.PersonID, at int64) model.PersonID {
	if usernum := p.Usernum(); p.IsOld() && usernum > 0 && p.Firstlogin() == 0 && at > 0 {
		if id, ok := f.slots.PersonAt(usernum, at); ok {
			return model.PersonOf(id)
		}
		return p
	}
	return f.Norm(p)
}

func (f *personForms) Old(p model.PersonID) model.PersonID {
	id, ok := p.Person()
	if !ok {
		return 0
	}
	if slot, firstlogin, ok := f.slots.Slot(id); ok {
		return model.MakePersonID(slot, firstlogin)
	}
	return 0
}
