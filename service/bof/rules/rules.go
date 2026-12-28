// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package rules answers who may do what, for the flows (flow.Rules), by
// package policy. It reads the SHM, the files and person.svc, not libbof, so
// it does not wait for the lock of package bbs.
package rules

import (
	"bof-site/policy"
	"bof-site/read"
	"bof/service/bof/flow"
	"bof/siteapi"
)

type Rules struct{ BBS *read.Reader }

var _ flow.Rules = Rules{}

func (r Rules) Check(a flow.Actor, abilities []siteapi.Ability, of flow.AbilityTarget) ([]flow.Verdict, error) {
	p, err := r.BBS.PolicyPerson(a.Name)
	if err != nil {
		return nil, err
	}
	var t policy.Target
	if of.BoardID != 0 {
		// One that is not there is no board: the rules say so.
		if b, ok := r.BBS.PolicyBoard(int(of.BoardID)); ok {
			t.Board = &b
		}
	}
	if of.Post != nil {
		t.Post = &policy.Post{
			Creator: of.Post.Creator, MadeAt: of.Post.MadeAt,
			Hidden: of.Post.Hidden, Locked: of.Post.Locked, Deleted: of.Post.Deleted,
		}
	}
	if of.Person != "" {
		to, err := r.BBS.PolicyPerson(of.Person)
		if err != nil {
			return nil, err
		}
		t.Person = &to
	}
	out := make([]flow.Verdict, len(abilities))
	for i, ability := range abilities {
		v := policy.Ask(r.BBS, &p, ability, t)
		out[i] = flow.Verdict{Error: string(v.Err), Why: v.Why}
	}
	return out, nil
}

func (r Rules) CommunityAccess(a flow.Actor) (access []byte, complete bool, err error) {
	p, err := r.BBS.PolicyPerson(a.Name)
	if err != nil {
		return nil, false, err
	}
	access, complete = r.BBS.Access(&p)
	return access, complete, nil
}
