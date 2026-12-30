// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"sync"

	"bof-site/policy"
	"bof-site/read"
	"bof/service/bof/flow"
	"bof/siteapi"
)

// Rules is what the rules are asked with (policy.Source).
type Rules interface {
	policy.Source
	PolicyPerson(name string) (policy.Person, error)
	PolicyBoard(bid int) (policy.Board, bool)
	PolicyBoardByName(name string) (policy.Board, bool)
	Moderates(board, user string) bool
}

var _ Rules = (*read.Reader)(nil)

// about is what a call is about, for the rules: a board, or a post and its
// board. Without a person it is about who asks.
type about struct {
	board   string
	boardID int
	post    *C.shim_key_t
	person  string
}

func onBoard(name string) about { return about{board: name} }

func onPost(k *C.shim_key_t) about { return about{post: k} }

func onPostID(id int32) about { return onPost(&C.shim_key_t{id: C.int32_t(id)}) }

func cstring(s string) *C.char {
	if s == "" {
		return nil
	}
	return C.CString(s)
}

// callAs is call for what depends on the rules. It asks them first, about a
// and of; libbof then goes by what they said, and denies anything else. The
// first of ss is to be a.Name.
func (b BBS) callAs(a flow.Actor, of about, f func(c []*C.char) C.int, ss ...string) error {
	return call(func(c []*C.char) C.int {
		defer C.shim_done()
		person := of.person
		if person == "" {
			person = a.Name
		}
		names := [3]*C.char{C.CString(a.Name), cstring(of.board), cstring(person)}
		defer func() {
			for _, s := range names {
				C.free(ptr(s))
			}
		}()
		var facts C.shim_facts_t
		C.shim_facts(names[0], names[1], C.int(of.boardID), of.post, names[2], &facts)
		if facts.id != 0 {
			b.judge(&facts)
		}
		return f(c)
	}, ss...)
}

func (b BBS) textAs(a flow.Actor, of about, f func(c []*C.char, out *C.char, sz C.size_t) C.int, ss ...string) (string, error) {
	var out [256]C.char
	err := b.callAs(a, of, func(c []*C.char) C.int { return f(c, &out[0], C.size_t(len(out))) }, ss...)
	return C.GoString(&out[0]), err
}

func (b BBS) judge(facts *C.shim_facts_t) {
	p := policy.Person{
		ID: uint32(facts.id), Name: C.GoString(&facts.name[0]), Perms: uint32(facts.perms),
		ShowNSFW: facts.show_nsfw != 0, Published: int64(facts.published),
		NumLoginDays: int(facts.numlogindays), Badpost: int(facts.badpost),
	}
	var of policy.Target
	role := policy.RoleStaff
	if board, ok := b.Rules.PolicyBoard(int(facts.board)); ok {
		of.Board = &board
		role = policy.ModRoleOf(b.Rules, &p, &board)
	}
	if facts.has_post != 0 {
		of.Post = &policy.Post{
			Creator: C.GoString(&facts.post_creator[0]), MadeAt: int64(facts.post_made_at),
			Hidden: facts.post_hidden != 0, Locked: facts.post_locked != 0, Deleted: facts.post_deleted != 0,
		}
	}
	if facts.to_id != 0 {
		of.Person = &policy.Person{ID: uint32(facts.to_id), Perms: uint32(facts.to_perms)}
	}
	alone, all := verdicts(policy.AskAll(b.Rules, &p, policy.Target{})), verdicts(policy.AskAll(b.Rules, &p, of))
	C.shim_judge(&alone, &all, C.int(role))
}

// errorCodes has the bof_error_t of each name.
var errorCodes = sync.OnceValue(func() map[string]C.uint8_t {
	codes := map[string]C.uint8_t{"": 0}
	for i := C.int(1); ; i++ {
		name := C.GoString(C.shim_error_at(i))
		if name == "" {
			return codes
		}
		codes[name] = C.uint8_t(i)
	}
})

var denialCodes = func() map[siteapi.Denial]C.uint8_t {
	codes := map[siteapi.Denial]C.uint8_t{}
	for i, d := range siteapi.Denials {
		codes[d] = C.uint8_t(i)
	}
	return codes
}()

// verdicts are by bof_ability_t, which starts with that of nothing.
func verdicts(vs []policy.Verdict) (out C.shim_verdicts_t) {
	unknown := errorCodes()[string(policy.ErrUnknown)]
	out.err[0] = unknown
	for i, v := range vs {
		code, ok := errorCodes()[string(v.Err)]
		if !ok {
			code = unknown
		}
		out.err[i+1], out.why[i+1] = code, denialCodes[v.Why]
	}
	return out
}

// may is for what needs no libbof: no lock is waited for.
func (b BBS) may(a flow.Actor, ability siteapi.Ability) error {
	p, err := b.Rules.PolicyPerson(a.Name)
	if err != nil {
		return err
	}
	return policy.Ask(b.Rules, &p, ability, policy.Target{}).Error()
}

// mayMove: the rules look at both the board and the group, unlike callAs.
func (b BBS) mayMove(a flow.Actor, board string, groupID int) error {
	p, err := b.Rules.PolicyPerson(a.Name)
	if err != nil {
		return err
	}
	src, ok := b.Rules.PolicyBoardByName(board)
	if !ok {
		return policy.ErrNoCommunity
	}
	into := policy.Board{BID: groupID} // the root is no board
	if groupID > 1 {
		if into, ok = b.Rules.PolicyBoard(groupID); !ok {
			return policy.ErrNoCommunity
		}
	}
	return policy.CanMoveCommunity(b.Rules, &p, &src, &into).Error()
}
