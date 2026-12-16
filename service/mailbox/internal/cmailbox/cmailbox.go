// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package cmailbox calls the C client of mailbox.svc (common/bbs/mailbox.c),
// for tests that it speaks the protocol of the daemon. Texts are in the
// memory and storage encodings of the BBS, as mbbsd has them.
package cmailbox

/*
#include <stdlib.h>
#include "cmbbs.h"
#include "common.h"
#include "mailbox.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

// Entry is a mail_entry_t.
type Entry struct {
	File, Owner, Title, Date string
	Modified                 uint32
	Money                    int32
	Filemode                 uint16
	ID, Bytes                uint64
	Published, Updated       int64
	DeletedAt                int64
	Creator, Recipient       string
	DeletedBy                string
}

func lastError() error { return errors.New(C.GoString(C.mailbox_last_error())) }

func entry(e *C.mail_entry_t) Entry {
	h := &e.header
	return Entry{
		File:      C.GoString(&h.filename[0]),
		Owner:     C.GoString(&h.owner[0]),
		Title:     C.GoString(&h.title[0]),
		Date:      C.GoStringN(&h.date[0], 5),
		Modified:  uint32(h.modified),
		Money:     int32(*(*C.int)(unsafe.Pointer(&h.multi))),
		Filemode:  uint16(h.filemode),
		ID:        uint64(e.id),
		Bytes:     uint64(e.bytes),
		Published: int64(e.published),
		Updated:   int64(e.updated),
		DeletedAt: int64(e.deleted_at),
		Creator:   C.GoString(&e.creator[0]),
		Recipient: C.GoString(&e.recipient[0]),
		DeletedBy: C.GoString(&e.deleted_by[0]),
	}
}

// SetSocket makes the client talk to mailbox.svc at path.
func SetSocket(path string) {
	C.mailbox_set_socket(C.CString(path)) // kept by the client
}

func header(owner, title string, mode uint16, money int32) *C.fileheader_t {
	var h C.fileheader_t
	co, ct := C.CString(owner), C.CString(title)
	defer C.free(unsafe.Pointer(co))
	defer C.free(unsafe.Pointer(ct))
	C.strlcpy(&h.owner[0], co, C.size_t(len(h.owner)))
	C.strlcpy(&h.title[0], ct, C.size_t(len(h.title)))
	h.filemode = C.uint16_t(mode)
	*(*C.int)(unsafe.Pointer(&h.multi)) = C.int(money)
	return &h
}

func cbytes(b []byte) (unsafe.Pointer, C.size_t) {
	if b == nil {
		return nil, 0
	}
	return C.CBytes(append(b, 0)), C.size_t(len(b))
}

// Create calls mailbox_create().
func Create(box, owner, title string, mode uint16, money int32, content []byte) (Entry, error) {
	var e C.mail_entry_t
	cb := C.CString(box)
	defer C.free(unsafe.Pointer(cb))
	p, n := cbytes(content)
	defer C.free(p)
	if C.mailbox_create(cb, nil, cb, header(owner, title, mode, money), p, n, nil, nil, &e) < 0 {
		return Entry{}, lastError()
	}
	return entry(&e), nil
}

// Edit calls mailbox_edit(); content nil keeps it.
func Edit(box, file, owner, title string, mode uint16, money int32, content []byte) (Entry, error) {
	var e C.mail_entry_t
	cb, cf := C.CString(box), C.CString(file)
	defer C.free(unsafe.Pointer(cb))
	defer C.free(unsafe.Pointer(cf))
	p, n := cbytes(content)
	defer C.free(p)
	if C.mailbox_edit(cb, cf, header(owner, title, mode, money), p, n, &e) < 0 {
		return Entry{}, lastError()
	}
	return entry(&e), nil
}

// Get calls mailbox_get().
func Get(box, file string) (Entry, []byte, error) {
	var e C.mail_entry_t
	var n C.size_t
	cb, cf := C.CString(box), C.CString(file)
	defer C.free(unsafe.Pointer(cb))
	defer C.free(unsafe.Pointer(cf))
	data := C.mailbox_get(cb, cf, &e, &n)
	if data == nil {
		return Entry{}, nil, lastError()
	}
	defer C.free(unsafe.Pointer(data))
	return entry(&e), C.GoBytes(unsafe.Pointer(data), C.int(n)), nil
}

// List calls mailbox_list() for up to 100 mails.
func List(box string, trash bool) ([]Entry, error) {
	var out [100]C.mail_entry_t
	cb := C.CString(box)
	defer C.free(unsafe.Pointer(cb))
	t := C.int(0)
	if trash {
		t = 1
	}
	n := C.mailbox_list(cb, t, 0, 0, C.int(len(out)), &out[0], nil)
	if n < 0 {
		return nil, lastError()
	}
	es := make([]Entry, n)
	for i := range es {
		es[i] = entry(&out[i])
	}
	return es, nil
}
