// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package cgem calls the C client of gem.svc (bof/client/gem.c), for tests
// that it speaks the protocol of the daemon. Texts are in the memory and
// storage encodings of the BBS, as mbbsd has them.
package cgem

/*
#include <stdlib.h>
#include "cmbbs.h"
#include "site_common.h"
#include "gem_svc.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

// Entry is a gem_entry_t.
type Entry struct {
	Name, Owner, Date, Title string
	Modified                 uint32
	Money                    int32
	Filemode                 uint16
	Kind                     int
	Bytes                    uint64
}

func lastError() error { return errors.New(C.GoString(C.gem_last_error())) }

func entry(e *C.gem_entry_t) Entry {
	h := &e.header
	return Entry{
		Name:     C.GoString(&h.bbs_post_file[0]),
		Owner:    C.GoString(&h.creator_name[0]),
		Date:     C.GoStringN(&h.bbs_date[0], 5),
		Title:    C.GoString(&h.name[0]),
		Modified: uint32(h.updated_at),
		Money:    int32(h.bbs_money),
		Filemode: uint16(h.bbs_modes),
		Kind:     int(e.kind),
		Bytes:    uint64(e.bytes),
	}
}

// SetSocket makes the client talk to gem.svc at path.
func SetSocket(path string) { C.gem_set_socket(C.CString(path)) } // kept

func header(name, owner, title string, mode uint16) *C.bof_post_t {
	var h C.bof_post_t
	for _, f := range []struct {
		dst *C.char
		n   int
		s   string
	}{{&h.bbs_post_file[0], len(h.bbs_post_file), name}, {&h.creator_name[0], len(h.creator_name), owner}, {&h.name[0], len(h.name), title}} {
		cs := C.CString(f.s)
		C.strlcpy(f.dst, cs, C.size_t(f.n))
		C.free(unsafe.Pointer(cs))
	}
	h.bbs_modes = C.uint16_t(mode)
	return &h
}

func cstr(s string) *C.char { return C.CString(s) }

// AddFile calls gem_add() of a file.
func AddFile(root, name, owner, title string, content []byte) (Entry, error) {
	var e C.gem_entry_t
	cr, cs := cstr(root), cstr("")
	defer C.free(unsafe.Pointer(cr))
	defer C.free(unsafe.Pointer(cs))
	p := C.CBytes(append(content, 0))
	defer C.free(p)
	if C.gem_add(C.GEM_KIND_FILE, cr, cs, -1, header(name, owner, title, 0), p, C.size_t(len(content)), &e) < 0 {
		return Entry{}, lastError()
	}
	return entry(&e), nil
}

// List calls gem_list() of the top of root, up to 100 entries.
func List(root string) ([]Entry, error) {
	var out [100]C.gem_entry_t
	var count C.int
	cr, cs := cstr(root), cstr("")
	defer C.free(unsafe.Pointer(cr))
	defer C.free(unsafe.Pointer(cs))
	n := C.gem_list(cr, cs, 0, C.int(len(out)), &out[0], &count, nil)
	if n < 0 {
		return nil, lastError()
	}
	es := make([]Entry, n)
	for i := range es {
		es[i] = entry(&out[i])
	}
	return es, nil
}

// Get calls gem_get().
func Get(root, name string) ([]byte, error) {
	var n C.size_t
	cr, cs, cn := cstr(root), cstr(""), cstr(name)
	defer C.free(unsafe.Pointer(cr))
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(cn))
	data := C.gem_get(cr, cs, -1, cn, &n)
	if data == nil {
		return nil, lastError()
	}
	defer C.free(unsafe.Pointer(data))
	return C.GoBytes(unsafe.Pointer(data), C.int(n)), nil
}

// SetHeader calls gem_set_header() with e's texts and mode.
func SetHeader(root string, e Entry) (Entry, error) {
	var out C.gem_entry_t
	cr, cs, cn := cstr(root), cstr(""), cstr(e.Name)
	defer C.free(unsafe.Pointer(cr))
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(cn))
	if C.gem_set_header(cr, cs, -1, cn, header(e.Name, e.Owner, e.Title, e.Filemode), &out) < 0 {
		return Entry{}, lastError()
	}
	return entry(&out), nil
}

// Put calls gem_put().
func Put(root, name string, content []byte) error {
	cr, cs, cn := cstr(root), cstr(""), cstr(name)
	defer C.free(unsafe.Pointer(cr))
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(cn))
	p := C.CBytes(append(content, 0))
	defer C.free(p)
	if C.gem_put(cr, cs, -1, cn, p, C.size_t(len(content))) < 0 {
		return lastError()
	}
	return nil
}
