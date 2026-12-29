// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package svcmsg is the messages of services over their UNIX domain
// sockets, for requests and replies alike; bof/include/svcmsg.h is the same in C.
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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"unsafe"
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

// Add does not copy v: the value must not be written to.
func (m *Msg) Add(key, v string) {
	if v == "" {
		m.AddBytes(key, []byte{})
		return
	}
	m.AddBytes(key, unsafe.Slice(unsafe.StringData(v), len(v)))
}

func (m *Msg) AddInt(key string, v int64) { m.Add(key, strconv.FormatInt(v, 10)) }

// AddBool adds 1 or 0.
func (m *Msg) AddBool(key string, v bool) {
	if v {
		m.Add(key, "1")
	} else {
		m.Add(key, "0")
	}
}

// Fields is a message of keys and their values, by turns. A slice of strings
// repeats its key.
func Fields(kv ...any) (m Msg) {
	for i := 0; i < len(kv); i += 2 {
		k := kv[i].(string)
		switch v := kv[i+1].(type) {
		case string:
			m.Add(k, v)
		case []byte:
			m.AddBytes(k, v)
		case []string:
			for _, s := range v {
				m.Add(k, s)
			}
		case bool:
			m.AddBool(k, v)
		case int:
			m.AddInt(k, int64(v))
		case int64:
			m.AddInt(k, v)
		case uint32:
			m.AddInt(k, int64(v))
		case uint64:
			m.Add(k, strconv.FormatUint(v, 10))
		default:
			panic(fmt.Sprintf("svcmsg: %s: %T", k, v))
		}
	}
	return m
}

// AddJSON adds v, what is nested, as the field "json". It must be of types
// that JSON can have.
func (m *Msg) AddJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	m.AddBytes("json", b)
}

// JSON reads the field "json" into v.
func (m Msg) JSON(v any) error {
	b, _ := m.Get("json")
	return json.Unmarshal(b, v)
}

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

// Int is Get as a number, 0 if it is not there or not one.
func (m Msg) Int(key string) int64 {
	v, _ := m.Get(key)
	n, _ := strconv.ParseInt(string(v), 10, 64)
	return n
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

func digits(n int) int {
	d := 1
	for ; n >= 10; n /= 10 {
		d++
	}
	return d
}

func (m Msg) size() (n int) {
	for _, f := range m {
		n += len(f.Key) + digits(len(f.Value)) + len(f.Value) + 3
	}
	return n
}

func appendHead(b []byte, word string, n int) []byte {
	b = append(append(b, word...), ' ')
	return append(strconv.AppendInt(b, int64(n), 10), '\n')
}

// Encode makes the message. The head and the keys must have no space.
func Encode(head string, m Msg) []byte {
	n := m.size()
	b := appendHead(make([]byte, 0, len(head)+digits(n)+2+n), head, n)
	for _, f := range m {
		b = append(append(appendHead(b, f.Key, len(f.Value)), f.Value...), '\n')
	}
	return b
}

// large is a value that is not worth copying.
const large = 32 << 10

// Write is w.Write of Encode, without copying large values.
func Write(w io.Writer, head string, m Msg) error {
	n := m.size()
	if n < large {
		_, err := w.Write(Encode(head, m))
		return err
	}
	small := len(head) + digits(n) + 2 + n
	for _, f := range m {
		if len(f.Value) >= large {
			small -= len(f.Value)
		}
	}
	b := appendHead(make([]byte, 0, small), head, n)
	var out net.Buffers
	for _, f := range m {
		b = appendHead(b, f.Key, len(f.Value))
		if len(f.Value) >= large {
			out = append(out, b, f.Value)
			b = make([]byte, 0, 256)
		} else {
			b = append(b, f.Value...)
		}
		b = append(b, '\n')
	}
	out = append(out, b)
	_, err := out.WriteTo(w)
	return err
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
