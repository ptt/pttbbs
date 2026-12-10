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
	post := &Post{Filemode: FileAnonymous, CreatorID: p}
	if m := post.PackMulti(); m != 0x80000000|1234 {
		t.Fatalf("multi %x", m)
	}
}
