// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

import (
	"encoding/binary"
	"testing"
)

// PersonID must have the same bits as user_t { int unum; time4_t firstlogin; }
// in memory (little-endian), so that C can memcpy one into the other.
func TestPersonIDMatchesUserT(t *testing.T) {
	const unum, firstlogin = 123456, 1700000000
	var userT [8]byte
	binary.LittleEndian.PutUint32(userT[0:4], uint32(unum))
	binary.LittleEndian.PutUint32(userT[4:8], uint32(firstlogin))

	p := MakePersonID(unum, firstlogin)
	if got := PersonID(binary.LittleEndian.Uint64(userT[:])); got != p {
		t.Errorf("user_t bits %#x, PersonID %#x", uint64(got), uint64(p))
	}
	if p.Usernum() != unum || p.Firstlogin() != firstlogin {
		t.Errorf("PersonID %#x: usernum %d, firstlogin %d", uint64(p), p.Usernum(), p.Firstlogin())
	}
	if MakePersonID(0, firstlogin) != 0 {
		t.Error("unknown user must be 0")
	}
}

func TestPersonTag(t *testing.T) {
	tagged := uint32(0x80000000 | 1234)
	p := MakePersonID(int(int32(tagged)), 1700000000)
	if id, ok := p.Person(); !ok || id != 1234 || p.Usernum() != 0 || p.Firstlogin() != 0 {
		t.Fatalf("tagged %x: %d %v %d %d", uint64(p), id, ok, p.Usernum(), p.Firstlogin())
	}
	if p != PersonOf(1234) {
		t.Fatalf("PersonOf %x != %x", uint64(PersonOf(1234)), uint64(p))
	}
	old := MakePersonID(5, 1700000000)
	if _, ok := old.Person(); ok || old.Usernum() != 5 || old.Firstlogin() != 1700000000 {
		t.Fatalf("account %x", uint64(old))
	}
}

type mapForms map[PersonID]PersonID

func (m mapForms) Norm(p PersonID) PersonID {
	if n, ok := m[p]; ok {
		return n
	}
	return p
}
func (m mapForms) Old(PersonID) PersonID { return 0 }

func TestNormWritePerson(t *testing.T) {
	known := MakePersonID(5, 1600000000)
	unknown := MakePersonID(6, 1600000000)
	anon := MakePersonID(5, 0)
	pid := PersonOf(42)

	SetPersonForms(nil)
	if got := NormWritePerson(known); got != 0 {
		t.Fatalf("without forms: known old = %v, want 0", got)
	}
	if got := NormWritePerson(pid); got != pid {
		t.Fatalf("without forms: pid = %v, want %v", got, pid)
	}

	SetPersonForms(mapForms{known: pid})
	defer SetPersonForms(nil)
	if got := NormWritePerson(known); got != pid {
		t.Fatalf("with forms: known = %v, want %v", got, pid)
	}
	if got := NormWritePerson(unknown); got != 0 {
		t.Fatalf("with forms: unknown = %v, want 0", got)
	}
	if got := NormWritePerson(anon); got != 0 {
		t.Fatalf("with forms: anon(firstlogin=0) = %v, want 0", got)
	}
	if got := ParseWritePersonID(known.String()); got != pid {
		t.Fatalf("ParseWritePersonID(known) = %v, want %v", got, pid)
	}
	if got := ParseWritePersonID(unknown.String()); got != 0 {
		t.Fatalf("ParseWritePersonID(unknown) = %v, want 0", got)
	}
}
