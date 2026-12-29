// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package svcmsg is the messages of services over their UNIX domain
// sockets, for requests and replies alike; include/svcmsg.h is the same in C.
//
// A message is a head (a command, or OK or ERR) with the size of what
// follows, and that many bytes of fields, each with its own size:
//
//	<head> <size>\n
//	<key> <length>\n<value>\n
//	...
//
// Values are any bytes. A key may repeat, and one that is not known can be
// passed over, so fields can be added without breaking who reads them. It is
// easily read, and written by hand, e.g. with nc -U.
package svcmsg

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

var (
	// ErrFrame: where the next message starts cannot be told.
	ErrFrame = errors.New("svcmsg: bad head")
	// ErrFields: the fields are bad, but the next message can be read.
	ErrFields = errors.New("svcmsg: bad fields")
)

type Field struct {
	Key   string
	Value []byte
}

// Msg is the fields of a message, in their order.
type Msg []Field

func (m *Msg) AddBytes(key string, v []byte) { *m = append(*m, Field{key, v}) }
func (m *Msg) Add(key, v string)             { m.AddBytes(key, []byte(v)) }
func (m *Msg) AddInt(key string, v int64)    { m.Add(key, strconv.FormatInt(v, 10)) }

// Get is the value of a key (the first), and whether it is there.
func (m Msg) Get(key string) ([]byte, bool) {
	for _, f := range m {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

// Text is Get as valid UTF-8, "" if it is not there.
func (m Msg) Text(key string) string {
	v, _ := m.Get(key)
	return strings.ToValidUTF8(string(v), "?")
}

// Texts is the values of a key that repeats.
func (m Msg) Texts(key string) (out []string) {
	for _, f := range m {
		if f.Key == key {
			out = append(out, strings.ToValidUTF8(string(f.Value), "?"))
		}
	}
	return out
}

// Encode makes the message. The head and the keys must have no space.
func Encode(head string, m Msg) []byte {
	var b bytes.Buffer
	for _, f := range m {
		fmt.Fprintf(&b, "%s %d\n", f.Key, len(f.Value))
		b.Write(f.Value)
		b.WriteByte('\n')
	}
	return append(fmt.Appendf(nil, "%s %d\n", head, b.Len()), b.Bytes()...)
}

// size splits a line "<word> <size>".
func size(line []byte) (word string, n int, ok bool) {
	w, s, _ := bytes.Cut(line, []byte(" "))
	n, err := strconv.Atoi(string(s))
	return string(w), n, err == nil && n >= 0 && len(w) > 0
}

// Read reads a message of at most limit bytes. io.EOF is an end before it.
func Read(r *bufio.Reader, limit int) (head string, m Msg, err error) {
	line, err := r.ReadSlice('\n')
	if err != nil {
		if err == io.EOF && len(line) == 0 {
			return "", nil, io.EOF
		}
		return "", nil, ErrFrame
	}
	head, n, ok := size(line[:len(line)-1])
	if !ok || n > limit {
		return head, nil, ErrFrame
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return head, nil, ErrFrame
	}
	for len(buf) > 0 {
		line, rest, _ := bytes.Cut(buf, []byte("\n"))
		key, n, ok := size(line)
		if !ok || n >= len(rest) || rest[n] != '\n' {
			return head, nil, ErrFields
		}
		m.AddBytes(key, rest[:n:n])
		buf = rest[n+1:]
	}
	return head, m, nil
}
