// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package bbs is the BBS for the flows (flow.BBS), through libbof. Each flow
// has its file here too, and one in C. libbof is not thread-safe: one call
// at a time.
package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"fmt"
	"os"
	"sync"
	"unsafe"

	"bof/service/bof/flow"
)

var mu sync.Mutex

// BBS asks Rules before each call that depends on them (judge.go).
type BBS struct{ Rules Rules }

var _ flow.BBS = BBS{}

func check(rc C.int) error {
	if rc == 0 {
		return nil
	}
	return &flow.Error{Name: C.GoString(C.shim_error_name(rc))}
}

// call holds the lock while f runs, with ss as C strings.
func call(f func(c []*C.char) C.int, ss ...string) error {
	return callWith(&mu, f, ss...)
}

func callWith(mu *sync.Mutex, f func(c []*C.char) C.int, ss ...string) error {
	c := make([]*C.char, len(ss))
	for i, s := range ss {
		c[i] = C.CString(s)
		defer C.free(unsafe.Pointer(c[i]))
	}
	mu.Lock()
	defer mu.Unlock()
	return check(f(c))
}

func ptr(s *C.char) unsafe.Pointer { return unsafe.Pointer(s) }

// text calls f, which writes a text too.
func text(f func(c []*C.char, out *C.char, sz C.size_t) C.int, ss ...string) (string, error) {
	var out [256]C.char
	err := call(func(c []*C.char) C.int { return f(c, &out[0], C.size_t(len(out))) }, ss...)
	return C.GoString(&out[0]), err
}

// Open enters BBSHOME (as built) and attaches the SHM of the running BBS.
func Open() (home string, err error) {
	if err := check(C.shim_open()); err != nil {
		return "", fmt.Errorf("libbof: %w (is the BBS running?)", err)
	}
	return os.Getwd()
}

func (BBS) Person(name string) (flow.Person, error) {
	var id C.uint64_t
	n, err := text(func(c []*C.char, out *C.char, sz C.size_t) C.int {
		return C.shim_person(c[0], &id, out, sz)
	}, name)
	return flow.Person{ID: uint64(id), Name: n}, err
}

func (BBS) PersonName(id uint64) (string, error) {
	return text(func(_ []*C.char, out *C.char, sz C.size_t) C.int {
		return C.shim_person_name(C.uint64_t(id), out, sz)
	})
}

func (b BBS) Board(a flow.Actor, name string) (flow.Board, error) {
	var out C.shim_board_t
	err := b.callAs(a, onBoard(name), func(c []*C.char) C.int { return C.shim_board(c[0], c[1], &out) }, a.Name, name)
	return flow.Board{
		ID:                 int32(out.id),
		Name:               C.GoString(&out.name[0]),
		CanModerate:        out.can_moderate != 0,
		Petition:           out.petition != 0,
		PetitionMinLogins:  int(out.petition_min_logins),
		PetitionMaxBadpost: int(out.petition_max_badpost),
	}, err
}

func (BBS) PostID(board, file string) (int32, error) {
	var id C.int32_t
	err := call(func(c []*C.char) C.int { return C.shim_post_id(c[0], c[1], &id) }, board, file)
	return int32(id), err
}
