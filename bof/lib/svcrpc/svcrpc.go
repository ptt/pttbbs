// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package svcrpc is how the services answer, and are asked, with the
// messages of package svcmsg over their UNIX domain sockets.
//
// A connection takes any number of requests, one after another. A request is
// a command and its fields. The reply is OK with what came of it, or ERR with
// "error", a name, and maybe "message", why, for people. Texts are UTF-8. A
// field for each is a simple value, and one that repeats a list of them; what
// is nested is JSON in the field "json", and binary data is as it is.
//
// Commands are in upper case, by the words of Lemmy where it has them
// (CREATE_POST for its CreatePost), and with BBS_ if only a BBS has it.
//
// Every service takes PING, and STATUS, which gives a "text" for people:
// what commands were done and their times, and what the service adds.
package svcrpc

import (
	"errors"
	"strconv"
	"strings"

	"bof/lib/svcmsg"
	"bof/lib/wire"
)

// Error is an error by its name on the wire, and maybe why.
type Error struct{ Name, Message string }

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Name
	}
	return e.Name + ": " + e.Message
}

// Names of errors of any service.
const (
	BadRequest = "bad_request"
	Overloaded = "overloaded"
	Unknown    = "unknown"
)

// ErrUnknownCommand is of a Handle that has no such command. It is logged: the
// client is of another version, or wrong.
var ErrUnknownCommand = &Error{Name: "unknown_command"}

func isName(s string) bool { return s != "" && !strings.ContainsAny(s, " \t\r\n:") }

// AsError is err as it is sent: an *Error, or one whose text is a name; any
// other is Unknown, with its text as the message.
func AsError(err error) *Error {
	var e *Error
	switch {
	case !errors.As(err, &e) && isName(err.Error()):
		return &Error{Name: err.Error()}
	case e == nil:
		return &Error{Unknown, err.Error()}
	case !isName(e.Name):
		return &Error{Name: Unknown}
	}
	return e
}

// Request is the fields of a request. The first that is not what it should
// be is kept, for Err.
type Request struct {
	svcmsg.Msg
	invalid string // the name of Err
	err     *Error
}

// Err is what is wrong with the fields read so far, or nil.
func (r *Request) Err() error {
	if r.err == nil {
		return nil
	}
	return r.err
}

// Bad tells that a field is not what it should be.
func (r *Request) Bad(key string) {
	if r.err == nil {
		r.err = &Error{r.invalid, key}
	}
}

// Need tells that fields must be there.
func (r *Request) Need(keys ...string) {
	for _, k := range keys {
		if _, ok := r.Get(k); !ok {
			r.Bad(k)
		}
	}
}

// Int is a number; 0 if it is not there.
func (r *Request) Int(key string) int64 {
	v, ok := r.Get(key)
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(string(v), 10, 64)
	if err != nil {
		r.Bad(key)
	}
	return n
}

// Uint is a number not below 0, of at most so many bits; 0 if it is not
// there.
func (r *Request) Uint(key string, bits int) uint64 {
	v, ok := r.Get(key)
	if !ok {
		return 0
	}
	n, err := strconv.ParseUint(string(v), 10, bits)
	if err != nil {
		r.Bad(key)
	}
	return n
}

// Ints is the numbers of a key that repeats.
func (r *Request) Ints(key string) (out []int64) {
	for _, v := range r.Texts(key) {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			r.Bad(key)
		}
		out = append(out, n)
	}
	return out
}

// ID is a number that must be there, of at most so many bits.
func (r *Request) ID(key string, bits int) int64 {
	v, _ := r.Get(key)
	n, err := strconv.ParseInt(string(v), 10, bits)
	if err != nil || n <= 0 {
		r.Bad(key)
	}
	return n
}

// Raw is the bytes of a field, as a string; "" if it is not there.
func (r *Request) Raw(key string) string {
	v, _ := r.Get(key)
	return string(v)
}

// Word is a text that must be there, without spaces.
func (r *Request) Word(key string) string {
	s := r.Raw(key)
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		r.Bad(key)
	}
	return s
}

// Into sets v, a pointer to a struct, from the fields (package wire).
func (r *Request) Into(v any) {
	if err := wire.Get(r.Msg, v); err != nil {
		r.Bad("")
	}
}

// Bool is 1, or 0 or not there.
func (r *Request) Bool(key string) bool {
	n := r.Int(key)
	if n != 0 && n != 1 {
		r.Bad(key)
	}
	return n == 1
}
