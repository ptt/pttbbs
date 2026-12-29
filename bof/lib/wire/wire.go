// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package wire puts structs into the fields of messages (package svcmsg) and
// back, by their json tags:
//
//   - numbers are decimal, a bool is 1 or 0, strings and bytes are as they are;
//   - a zero value is left out, but not the first field of a struct, nor what
//     a pointer that is not nil points to;
//   - the fields of an embedded struct are as those of the outer one; one with
//     a tag, embedded or not, puts its name and "_" before those of its fields;
//   - strings of a slice repeat the field; any other slice or map is JSON.
//
// A list repeats the fields of its items; each begins with the first field.
package wire

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"bof/lib/svcmsg"
)

// ErrField is a field that is not what it should be.
var ErrField = errors.New("invalid_body_field")

// Marshaler and Unmarshaler let a field type convert itself on the wire
// without changing its JSON representation.
type Marshaler interface {
	MarshalWire() []byte
}

type Unmarshaler interface {
	UnmarshalWire([]byte) error
}

// tagOf is the key of a struct field; "-" if it is not one.
func tagOf(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if name == "" && !f.Anonymous || !f.IsExported() {
		return "-"
	}
	return name
}

func prefixOf(prefix, name string) string {
	if name == "" {
		return prefix
	}
	return prefix + name + "_"
}

// Msg gives the fields of v, a struct or a pointer to one.
func Msg(v any) (m svcmsg.Msg) {
	Add(&m, v)
	return m
}

// Add adds the fields of v to m.
func Add(m *svcmsg.Msg, v any) {
	rv := reflect.Indirect(reflect.ValueOf(v))
	first := true
	add(m, "", rv, &first)
}

// field is a field of a struct that is sent.
type field struct {
	name string
	i    int
}

var fieldsOf sync.Map // reflect.Type to []field: lists are of many structs

func fields(t reflect.Type) []field {
	if v, ok := fieldsOf.Load(t); ok {
		return v.([]field)
	}
	var out []field
	for i := range t.NumField() {
		if name := tagOf(t.Field(i)); name != "-" {
			out = append(out, field{name, i})
		}
	}
	fieldsOf.Store(t, out)
	return out
}

func add(m *svcmsg.Msg, prefix string, v reflect.Value, first *bool) {
	for _, fd := range fields(v.Type()) {
		name, f := fd.name, v.Field(fd.i)
		keep := *first
		if f.Kind() == reflect.Pointer {
			if f.IsNil() {
				continue
			}
			f, keep = f.Elem(), true
		}
		if f.Kind() == reflect.Struct {
			add(m, prefixOf(prefix, name), f, first)
			continue
		}
		*first = false
		if f.IsZero() && !keep {
			continue
		}
		key := prefix + name
		if tm, ok := f.Interface().(Marshaler); ok {
			m.AddBytes(key, tm.MarshalWire())
			continue
		}
		switch f.Kind() {
		case reflect.Bool:
			m.AddBool(key, f.Bool())
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			m.AddInt(key, f.Int())
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			m.Add(key, strconv.FormatUint(f.Uint(), 10))
		case reflect.String:
			m.Add(key, f.String())
		default:
			if f.Kind() == reflect.Slice && f.Type().Elem().Kind() == reflect.Uint8 {
				m.AddBytes(key, f.Bytes())
				continue
			}
			if s, ok := f.Interface().([]string); ok {
				for _, v := range s {
					m.Add(key, v)
				}
				continue
			}
			b, _ := json.Marshal(f.Interface())
			m.AddBytes(key, b)
		}
	}
}

// Get sets the fields of v, a pointer to a struct, that m has. It gives
// ErrField for one that is no number, or too large for the field.
func Get(m svcmsg.Msg, v any) error {
	return get(m, "", reflect.ValueOf(v).Elem())
}

func get(m svcmsg.Msg, prefix string, v reflect.Value) error {
	for _, fd := range fields(v.Type()) {
		name, f := fd.name, v.Field(fd.i)
		t := f.Type()
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() == reflect.Struct {
			if f.Kind() == reflect.Pointer {
				if !hasPrefix(m, prefixOf(prefix, name)) {
					continue
				}
				f.Set(reflect.New(t))
				f = f.Elem()
			}
			if err := get(m, prefixOf(prefix, name), f); err != nil {
				return err
			}
			continue
		}
		b, ok := m.Get(prefix + name)
		if !ok {
			continue
		}
		if f.Kind() == reflect.Pointer {
			f.Set(reflect.New(t))
			f = f.Elem()
		}
		if s, ok := f.Addr().Interface().(*[]string); ok {
			*s = m.Texts(prefix + name)
			continue
		}
		if err := set(f, b); err != nil {
			return err
		}
	}
	return nil
}

func hasPrefix(m svcmsg.Msg, prefix string) bool {
	for _, f := range m {
		if strings.HasPrefix(f.Key, prefix) {
			return true
		}
	}
	return false
}

func set(f reflect.Value, b []byte) error {
	if tu, ok := f.Addr().Interface().(Unmarshaler); ok {
		return tu.UnmarshalWire(b)
	}
	bits := func() int { return f.Type().Bits() }
	switch f.Kind() {
	case reflect.Bool:
		if s := string(b); s != "0" && s != "1" {
			return ErrField
		}
		f.SetBool(b[0] == '1')
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(string(b), 10, bits())
		if err != nil {
			return ErrField
		}
		f.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(string(b), 10, bits())
		if err != nil {
			return ErrField
		}
		f.SetUint(n)
	case reflect.String:
		f.SetString(string(b))
	default:
		if f.Kind() == reflect.Slice && f.Type().Elem().Kind() == reflect.Uint8 {
			f.SetBytes(b)
			return nil
		}
		if json.Unmarshal(b, f.Addr().Interface()) != nil {
			return ErrField
		}
	}
	return nil
}

// Items splits m into the items of a list, each beginning with the field
// first; what comes before the first of them is left out.
func Items(m svcmsg.Msg, first string) (out []svcmsg.Msg) {
	start := -1
	for i, f := range m {
		if f.Key == first {
			if start >= 0 {
				out = append(out, m[start:i])
			}
			start = i
		}
	}
	if start >= 0 {
		out = append(out, m[start:])
	}
	return out
}

// List gives the items of m, a list whose items begin with the field first.
func List[T any](m svcmsg.Msg, first string) ([]T, error) {
	items := Items(m, first)
	out := make([]T, len(items))
	for i := range items {
		if err := Get(items[i], &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}
