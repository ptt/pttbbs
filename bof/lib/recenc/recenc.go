// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package recenc writes and reads the records the services keep in Pebble:
// uvarints, varints (encoding/binary), strings and bytes with a uvarint
// length before them, bools as a byte.
package recenc

import (
	"encoding/binary"
	"errors"
)

// ErrShort is a record that ends before what it should hold.
var ErrShort = errors.New("short record")

// AppendString appends the length of s and s.
func AppendString(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

// AppendBool appends v as a byte.
func AppendBool(b []byte, v bool) []byte {
	if v {
		return append(b, 1)
	}
	return append(b, 0)
}

// Decoder reads a record; the first error sticks in Err and later reads
// give zero values.
type Decoder struct {
	b   []byte
	s   string // string of all b (Shared): strings are cut from it
	Err error
}

// New reads b; its strings are copies.
func New(b []byte) *Decoder { return &Decoder{b: b} }

// Shared reads b; its strings share one copy of b (one allocation for a
// record of many strings).
func Shared(b []byte) *Decoder { return &Decoder{b: b, s: string(b)} }

// Rest is what is left to read.
func (d *Decoder) Rest() []byte { return d.b }

func (d *Decoder) fail() {
	if d.Err == nil {
		d.Err = ErrShort
	}
}

// Uvarint reads a uvarint.
func (d *Decoder) Uvarint() uint64 {
	if d.Err != nil {
		return 0
	}
	v, n := binary.Uvarint(d.b)
	if n <= 0 {
		d.fail()
		return 0
	}
	d.b = d.b[n:]
	return v
}

// Varint reads a varint.
func (d *Decoder) Varint() int64 {
	if d.Err != nil {
		return 0
	}
	v, n := binary.Varint(d.b)
	if n <= 0 {
		d.fail()
		return 0
	}
	d.b = d.b[n:]
	return v
}

// Bytes reads n bytes (not copied).
func (d *Decoder) Bytes(n int) []byte {
	if d.Err != nil {
		return nil
	}
	if n < 0 || n > len(d.b) {
		d.fail()
		return nil
	}
	v := d.b[:n]
	d.b = d.b[n:]
	return v
}

// String reads a string of AppendString.
func (d *Decoder) String() string {
	n := d.Uvarint()
	if n > uint64(len(d.b)) {
		d.fail()
		return ""
	}
	at := len(d.s) - len(d.b)
	v := d.Bytes(int(n))
	if d.Err != nil {
		return ""
	}
	if d.s != "" {
		return d.s[at : at+int(n)]
	}
	return string(v)
}

// Bool reads a bool of AppendBool.
func (d *Decoder) Bool() bool {
	v := d.Bytes(1)
	return len(v) == 1 && v[0] != 0
}
