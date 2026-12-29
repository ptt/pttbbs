// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/base32"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bof/lib/svctext"
	"bof/service/person/jwt"
	"bof/service/person/store"
	"bof/siteapi"
)

func TestStandaloneLifecycleAndTOTP(t *testing.T) {
	siteapi.Legacy = svctext.UTF8{}
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sess, err := store.OpenSessions(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	key, err := jwt.LoadKey(filepath.Join(dir, "key"))
	if err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1700000000, 0)
	srv := NewServer(st, sess, SiteHooks{})
	srv.JWTKey, srv.Issuer = key, "test.local"
	srv.Now = func() time.Time { return now }

	if _, err := HashPassword(""); err == nil {
		t.Fatal("HashPassword accepted empty password")
	}
	if _, err := HashPassword(strings.Repeat("a", MaxPasswordLength+1)); err == nil {
		t.Fatal("HashPassword accepted >72-byte password")
	}

	// Plaintext password in Register must be rejected and leave nothing stored.
	if _, err := srv.Register(&store.Account{
		Name:      "plainuser",
		Published: now.Unix(),
		Userlevel: 1,
		BHash:     store.Text("plaintext-not-bcrypt"),
	}, "127.0.0.1"); !errors.Is(err, ErrInvalidPasswordHash) {
		t.Fatalf("Register plaintext: got %v, want ErrInvalidPasswordHash", err)
	}
	if id, err := st.ByName("plainuser"); err == nil && id != 0 {
		t.Fatalf("plainuser was stored despite invalid hash (id=%d)", id)
	}

	plain1 := "secret-pass-unique-1"
	hash1, err := HashPassword(plain1)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	id, err := srv.Register(&store.Account{
		Name:      "alice",
		Published: now.Unix(),
		Userlevel: 1,
		BHash:     store.Text(hash1),
	}, "127.0.0.1")
	if err != nil || id == 0 {
		t.Fatalf("Register: id=%d err=%v", id, err)
	}

	// Plaintext must not appear on disk in person.db.
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if b, rerr := os.ReadFile(path); rerr == nil && bytes.Contains(b, []byte(plain1)) {
			t.Errorf("plaintext password found in %s", path)
		}
		return nil
	})

	tok, err := srv.Login(Login{UserID: "alice", Password: plain1, IP: "127.0.0.1"})
	if err != nil || tok == "" {
		t.Fatalf("Login: %v", err)
	}
	if _, err := srv.Login(Login{UserID: "alice", Password: "wrong", IP: "127.0.0.1"}); err == nil {
		t.Fatal("Login with wrong password succeeded")
	}

	// SetPassword with plaintext must be rejected.
	if err := srv.SetPassword(id, "alice", "", "plaintext-new"); !errors.Is(err, ErrInvalidPasswordHash) {
		t.Fatalf("SetPassword plaintext: got %v, want ErrInvalidPasswordHash", err)
	}

	plain2 := "newpass-unique-456"
	hash2, err := HashPassword(plain2)
	if err != nil {
		t.Fatalf("HashPassword 2: %v", err)
	}
	if err := srv.SetPassword(id, "alice", "", hash2); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	if _, err := srv.Auth(tok); !errors.Is(err, errNotLoggedIn) {
		t.Fatalf("old token after SetPassword: %v", err)
	}
	if _, err := srv.Login(Login{UserID: "alice", Password: plain1, IP: "127.0.0.1"}); err == nil {
		t.Fatal("Login with old password succeeded")
	}
	if tok2, err := srv.Login(Login{UserID: "alice", Password: plain2, IP: "127.0.0.1"}); err != nil || tok2 == "" {
		t.Fatalf("Login with new password: %v", err)
	}

	// Pure-Go RFC 6238 TOTP works natively in standalone mode.
	secret := "JBSWY3DPEHPK3PXP"
	if err := srv.SetTwoFA(id, 1, &store.TOTP{
		Secret: secret,
		Backup: []store.BackupCode{{Code: "87654321"}},
	}); err != nil {
		t.Fatalf("SetTwoFA: %v", err)
	}
	if _, err := srv.Login(Login{UserID: "alice", Password: plain2}); !errors.Is(err, errMissingTOTP) {
		t.Fatalf("missing TOTP: %v", err)
	}
	if _, err := srv.Login(Login{UserID: "alice", Password: plain2, TOTP: "000000"}); !errors.Is(err, errIncorrectTOTP) {
		t.Fatalf("wrong TOTP: %v", err)
	}
	rawKey, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	goodCode := string(totpAt(rawKey, now.Unix()/30))
	if tok3, err := srv.Login(Login{UserID: "alice", Password: plain2, TOTP: goodCode}); err != nil || tok3 == "" {
		t.Fatalf("Login with valid RFC 6238 TOTP: %v", err)
	}
	if err := srv.Verify2FA(id, []byte("87654321")); err != nil {
		t.Fatalf("backup code: %v", err)
	}
	if err := srv.Verify2FA(id, []byte("87654321")); !errors.Is(err, errIncorrectTOTP) {
		t.Fatalf("reused backup code: %v", err)
	}

	// Concurrent updates must be race-free.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = srv.SetMoney(id, int64(100+i), "test")
			_, _, _ = srv.ChangeRole(id, uint32(i), 0)
		}()
	}
	wg.Wait()
}
