// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

import (
	"strings"
	"sync"
)

// UserResolver finds the accounts of the users named in legacy records,
// which only have user IDs (or, for anonymous posts, the old slot of the
// author in .PASSWDS).
type UserResolver interface {
	// LookupUserid returns the person ID and firstlogin of the account
	// that now has userid.
	LookupUserid(userid string) (id uint32, firstlogin uint32, ok bool)
	// LookupPersonName returns the userid of the live account of person
	// id.
	LookupPersonName(id uint32) (string, bool)
}

// PersonName returns the userid of who pid names now: a person ID, or an
// account in its old form (if users can tell it, with PersonOfAccount).
func PersonName(users UserResolver, pid PersonID) (string, bool) {
	if users == nil {
		return "", false
	}
	id, ok := pid.Person()
	if !ok {
		if id, ok = personOfOld(users, pid.Usernum(), pid.Firstlogin()); !ok {
			return "", false
		}
	}
	return users.LookupPersonName(id)
}

// personOfOld is the person of the account made in slot usernum at
// firstlogin, if users can tell it (PersonOfAccount).
func personOfOld(users UserResolver, usernum int, firstlogin uint32) (uint32, bool) {
	if r, ok := users.(interface {
		PersonOfAccount(usernum int, firstlogin uint32) (uint32, bool)
	}); ok && usernum > 0 && firstlogin != 0 {
		return r.PersonOfAccount(usernum, firstlogin)
	}
	return 0, false
}

// ResolvePersonID returns the person ID of whoever did something at time t
// as userid (or, when usernum > 0, as the account in that old slot, if users
// can tell it with PersonAt): the account that has that name now, if it
// already existed at t. Otherwise the account has been deleted (and maybe
// its name reused), so the person ID is unknown (0).
func ResolvePersonID(users UserResolver, userid string, usernum int, t int64) PersonID {
	if users == nil {
		return 0
	}
	if usernum > 0 {
		if r, ok := users.(interface {
			PersonAt(usernum int, t int64) (uint32, bool)
		}); ok {
			if id, ok := r.PersonAt(usernum, t); ok {
				return PersonOf(id)
			}
		}
		return 0
	}
	if userid == "" || strings.ContainsAny(userid, ".@ ") {
		return 0 // not a local user
	}
	id, firstlogin, ok := users.LookupUserid(userid)
	if !ok || id == 0 || (t > 0 && int64(firstlogin) > t) {
		return 0
	}
	return PersonOf(id)
}

type userEntry struct {
	id         uint32
	firstlogin uint32
	ok         bool
}

// cachedResolver remembers the lookups of a UserResolver, as the same users
// appear many times in a board. It is safe for concurrent use.
type cachedResolver struct {
	users    UserResolver
	mu       sync.Mutex
	byUserid map[string]userEntry
}

// NewCachedResolver wraps users (which may be nil) with a cache.
func NewCachedResolver(users UserResolver) UserResolver {
	if users == nil {
		return nil
	}
	if _, ok := users.(*cachedResolver); ok {
		return users
	}
	return &cachedResolver{users: users, byUserid: make(map[string]userEntry)}
}

func (c *cachedResolver) LookupUserid(userid string) (uint32, uint32, bool) {
	key := strings.ToLower(userid)
	c.mu.Lock()
	e, hit := c.byUserid[key]
	c.mu.Unlock()
	if !hit {
		e.id, e.firstlogin, e.ok = c.users.LookupUserid(userid)
		c.mu.Lock()
		c.byUserid[key] = e
		c.mu.Unlock()
	}
	return e.id, e.firstlogin, e.ok
}

// LookupPersonName passes on to the resolver it wraps; the person SHM needs
// no cache.
func (c *cachedResolver) LookupPersonName(id uint32) (string, bool) {
	return c.users.LookupPersonName(id)
}

// PersonOfAccount passes on to the resolver it wraps, if it has it.
func (c *cachedResolver) PersonOfAccount(usernum int, firstlogin uint32) (uint32, bool) {
	return personOfOld(c.users, usernum, firstlogin)
}

// PersonAt passes on to the resolver it wraps, if it has it.
func (c *cachedResolver) PersonAt(usernum int, t int64) (uint32, bool) {
	if r, ok := c.users.(interface {
		PersonAt(usernum int, t int64) (uint32, bool)
	}); ok {
		return r.PersonAt(usernum, t)
	}
	return 0, false
}
