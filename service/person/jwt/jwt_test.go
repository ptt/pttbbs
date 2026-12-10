// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package jwt

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSignVerify(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	a, err := Sign(key, 42, "bbs", 1000)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Sign(key, 42, "bbs", 1000)
	if a == b {
		t.Fatal("two logins, one token")
	}
	id, c, err := Verify(key, a)
	if err != nil || id != 42 || c.Iss != "bbs" || c.Iat != 1000 {
		t.Fatalf("verify %d %+v %v", id, c, err)
	}
	if _, _, err := Verify([]byte(strings.Repeat("x", 32)), a); err == nil {
		t.Fatal("other key verified")
	}
	parts := strings.Split(a, ".")
	forged := parts[0] + "." + b64.EncodeToString([]byte(`{"sub":"1"}`)) + "." + parts[2]
	if _, _, err := Verify(key, forged); err == nil {
		t.Fatal("forged payload verified")
	}
	none := b64.EncodeToString([]byte(`{"alg":"none"}`)) + "." + parts[1] + "."
	if _, _, err := Verify(key, none); err == nil {
		t.Fatal("alg none verified")
	}
}

func TestLoadKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "etc", "key")
	k1, err := LoadKey(path)
	if err != nil || len(k1) != 32 {
		t.Fatalf("new key %v", err)
	}
	k2, err := LoadKey(path)
	if err != nil || string(k1) != string(k2) {
		t.Fatalf("again %v", err)
	}
}
