// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include "shim.h"
*/
import "C"

import "bof/service/bof/flow"

func (b BBS) SetPerms(a flow.Actor, person string, set, clear uint32, reason string) (uint64, uint32, error) {
	var id C.uint64_t
	var after C.uint32_t
	err := b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_set_perms(c[0], c[1], c[2], C.uint32_t(set), C.uint32_t(clear), c[3], &id, &after)
	}, a.Name, a.From, person, reason)
	return uint64(id), uint32(after), err
}

func (b BBS) PurgePerson(a flow.Actor, person, reason string) error {
	return b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_purge_person(c[0], c[1], c[2], c[3])
	}, a.Name, a.From, person, reason)
}

func (b BBS) RemovePerson(a flow.Actor, person, reason string) error {
	return b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_remove_person(c[0], c[1], c[2], c[3])
	}, a.Name, a.From, person, reason)
}

func (b BBS) RestorePerson(a flow.Actor, person string) error {
	return b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_restore_person(c[0], c[1], c[2])
	}, a.Name, a.From, person)
}

func (b BBS) AdminSetEmail(a flow.Actor, person, email, reason string) error {
	return b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_admin_set_email(c[0], c[1], c[2], c[3], c[4])
	}, a.Name, a.From, person, email, reason)
}

func (b BBS) AdminAdjust(a flow.Actor, person string, numLoginDays, numPosts *int, reason string) error {
	var setDays, days, setPosts, posts C.int
	if numLoginDays != nil {
		setDays, days = 1, C.int(*numLoginDays)
	}
	if numPosts != nil {
		setPosts, posts = 1, C.int(*numPosts)
	}
	return b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_admin_adjust(c[0], c[1], c[2], setDays, days, setPosts, posts, c[3])
	}, a.Name, a.From, person, reason)
}

func (b BBS) AdminDisable2FA(a flow.Actor, person, reason string) error {
	return b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_admin_disable_2fa(c[0], c[1], c[2], c[3])
	}, a.Name, a.From, person, reason)
}

func (b BBS) AdminResetPassword(a flow.Actor, person, fhash, bhash string, witnesses []string) error {
	return b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_admin_reset_password(c[0], c[1], c[2], c[3], c[4], c[5], c[6], c[7])
	}, a.Name, a.From, person, fhash, bhash, witnesses[0], witnesses[1], witnesses[2])
}

func (b BBS) ViolateLaw(a flow.Actor, person, reason string, kill bool) error {
	return b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_violate_law(c[0], c[1], c[2], c[3], asked(&kill))
	}, a.Name, a.From, person, reason)
}

func (b BBS) VerifySearch(a flow.Actor, email string) (flow.VerifySearchResult, error) {
	var list [C.SHIM_MAX_VERIFY_USERS]C.shim_verify_user_t
	var count, blocked C.int
	err := b.callAs(a, about{}, func(c []*C.char) C.int {
		return C.shim_verify_search(c[0], c[1], &list[0], C.int(len(list)), &count, &blocked)
	}, a.Name, email)
	out := flow.VerifySearchResult{Blocked: blocked != 0}
	for _, u := range list[:count] {
		out.Users = append(out.Users, flow.VerifyEmailUser{
			PersonID: uint32(u.person_id), UserID: C.GoString(&u.userid[0]),
			Time: int64(u.time), Current: u.current != 0, Deleted: u.deleted != 0,
		})
	}
	return out, err
}

// SearchUsers goes through all accounts, a page at a time: others have their
// turn in between.
func (b BBS) SearchUsers(a flow.Actor, query string, needApproval bool, limit int) (out []flow.UserSearchEntry, err error) {
	list := make([]C.shim_user_search_t, limit)
	for next := C.uint32_t(1); next != 0 && len(out) < limit; {
		var count C.int
		err = b.callAs(a, about{}, func(c []*C.char) C.int {
			return C.shim_search_users(c[0], c[1], asked(&needApproval), &next, &list[0], C.int(limit-len(out)), &count)
		}, a.Name, query)
		if err != nil {
			return nil, err
		}
		for _, u := range list[:count] {
			out = append(out, flow.UserSearchEntry{
				PersonID: uint32(u.person_id), UserID: C.GoString(&u.userid[0]),
				Nickname: C.GoString(&u.nickname[0]), Realname: C.GoString(&u.realname[0]),
				Email: C.GoString(&u.email[0]), Lasthost: C.GoString(&u.lasthost[0]),
				NumLoginDays: int(u.num_login_days), NumPosts: int(u.num_posts), Perms: uint32(u.perms),
			})
		}
	}
	return out, nil
}

func (b BBS) RemoveBoard(a flow.Actor, board, reason string) error {
	return b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_remove_board(c[0], c[1], c[2], c[3])
	}, a.Name, a.From, board, reason)
}

func (BBS) PasswordChanged(a flow.Actor, byEmail string) error {
	return call(func(c []*C.char) C.int {
		return C.shim_password_changed(c[0], c[1], c[2])
	}, a.Name, a.From, byEmail)
}
