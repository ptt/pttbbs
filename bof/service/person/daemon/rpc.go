// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"errors"
	"fmt"
	"log"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/person/profile"
	"bof/service/person/store"
)

const (
	// The largest request, e.g. a chunk of lines of person.ctl.
	maxRequest = 2 << 20
	// The largest list of accounts; C clients take replies up to 4 MB.
	maxAccounts = 7 << 19
)

// request is a command as it came.
type request struct {
	*svcrpc.Request
	cmd string
}

var errBadField = errors.New(svcrpc.BadRequest)

// U32 is a number of 32 bits; 0 if it is not there.
func (r *request) U32(key string) uint32 { return uint32(r.Uint(key, 32)) }

// ID is one that must be there and not 0.
func (r *request) ID(key string) uint32 {
	id := r.U32(key)
	if id == 0 {
		r.Bad(key)
	}
	return id
}

// about names a request for the logs, without what is private in it.
func (r *request) about() string {
	s := r.cmd
	for _, k := range []string{"id", "name", "new_name"} {
		if v, ok := r.Get(k); ok {
			s += fmt.Sprintf(" %.32q", v)
		}
	}
	return s
}

// A command reads its fields, checks r.Err, and gives those of the reply.
type command struct {
	run func(s *Server, r *request) (svcmsg.Msg, error)
}

var commands = map[string]command{}

func register(cmds map[string]command) {
	for k, c := range cmds {
		commands[k] = c
	}
}

func one(key, v string) (m svcmsg.Msg) {
	m.Add(key, v)
	return m
}

func number(key string, v int64) (m svcmsg.Msg) {
	m.AddInt(key, v)
	return m
}

func change(before, after int64) (m svcmsg.Msg) {
	m.AddInt("before", before)
	m.AddInt("after", after)
	return m
}

var (
	errTooManyUsers = errors.New("bbs_too_many_users")
	errNotSame      = errors.New("bbs_account_changed")
	errRegLimit     = errors.New("bbs_registration_limit")
	errUnknown      = errors.New("unknown_command")
)

// What users do wrong every day: not logged. ErrNameAmbiguous is also
// ErrNameTaken, so it comes first.
var usualErrors = []error{errBadField, store.ErrNotFound, store.ErrNameAmbiguous, store.ErrNameTaken, store.ErrInsufficient,
	errIncorrectLogin, errMissingTOTP, errIncorrectTOTP, errSiteBan, errLocked, errTOTPRequired,
	errNotLoggedIn, errInactive, errNo2FA, store.ErrRegFormNotFound}

var otherErrors = []error{store.ErrDeleted, store.ErrFull, store.ErrBadName,
	errTooManyUsers, errNotSame, errRegLimit, store.ErrEmailTaken, store.ErrEmailBlocked,
	store.ErrBadVerification, errBadRequest, errBusy, store.ErrRegFormDecided,
	errUnknown, errBackupExists, errBackup}

// reason names err for the wire, as Lemmy's errors, and tells whether it is
// an usual one.
func reason(err error) (string, bool) {
	var pe *profile.Error
	if errors.As(err, &pe) {
		return pe.Name, false
	}
	for i, list := range [][]error{usualErrors, otherErrors} {
		for _, e := range list {
			if errors.Is(err, e) {
				return e.Error(), i == 0
			}
		}
	}
	return "bbs_person_unavailable", false
}

func (s *Server) handle(cmd string, req *svcrpc.Request) (svcmsg.Msg, error) {
	start := time.Now()
	r := &request{req, cmd}
	c, ok := commands[cmd]
	if !ok {
		cmd = "UNKNOWN"
		c.run = func(*Server, *request) (svcmsg.Msg, error) { return nil, errUnknown }
	}
	out, err := c.run(s, r)
	d := time.Since(start)
	s.stats.Observe(cmd, d, err != nil)
	if s.Verbose {
		log.Printf("[person.svc] %s (%s)", r.about(), d)
	}
	if err == nil {
		return out, nil
	}
	if err == r.Err() {
		err = errBadField
	}
	name, usual := reason(err)
	if !usual || s.Verbose {
		log.Printf("[person.svc] %s: %v", r.about(), err)
	}
	return nil, &svcrpc.Error{Name: name}
}
