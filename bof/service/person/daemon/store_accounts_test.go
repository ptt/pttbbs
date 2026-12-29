// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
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

func TestStoreAccountsLifecycle(t *testing.T) {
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

	accts := NewStoreAccounts(st)
	srv := NewServer(st, sess, accts, ParseStoreAccount)
	srv.JWTKey, srv.Issuer = key, "test.local"

	// Password length bounds on HashPassword.
	if _, err := HashPassword(""); err == nil {
		t.Fatal("HashPassword accepted empty password")
	}
	if _, err := HashPassword(strings.Repeat("a", MaxPasswordLength+1)); err == nil {
		t.Fatal("HashPassword accepted >72-byte password")
	}

	// Plaintext password in Register must be rejected and leave nothing stored.
	if _, err := srv.Register(&store.Account{
		Name:      "plainuser",
		Published: time.Now().Unix(),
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
		Published: time.Now().Unix(),
		Userlevel: 1,
		BHash:     store.Text(hash1),
	}, "127.0.0.1")
	if err != nil || id == 0 {
		t.Fatalf("Register: id=%d err=%v", id, err)
	}

	// Plaintext must not appear in the stored record or on disk in person.db.
	rec, err := st.Local(id)
	if err != nil {
		t.Fatalf("st.Local: %v", err)
	}
	if bytes.Contains(rec, []byte(plain1)) {
		t.Fatal("plaintext password found in stored account record")
	}
	if fp := ParseStoreAccount(rec).PasswordFP; fp != hash1 {
		t.Fatalf("PasswordFP = %q, want bhash %q", fp, hash1)
	}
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

	// SetPassword with plaintext must be rejected without modifying the record.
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
	rec2, _ := st.Local(id)
	if ParseStoreAccount(rec2).PasswordFP == ParseStoreAccount(rec).PasswordFP {
		t.Fatal("PasswordFP did not change after SetPassword")
	}
	if _, err := srv.Login(Login{UserID: "alice", Password: plain1, IP: "127.0.0.1"}); err == nil {
		t.Fatal("Login with old password succeeded")
	}
	if tok2, err := srv.Login(Login{UserID: "alice", Password: plain2, IP: "127.0.0.1"}); err != nil || tok2 == "" {
		t.Fatalf("Login with new password: %v", err)
	}

	// 2FA is not supported yet and must fail loudly.
	if err := accts.SetTwoFA(id, 1); !errors.Is(err, ErrTwoFAUnsupported) {
		t.Fatalf("SetTwoFA(1): got %v, want ErrTwoFAUnsupported", err)
	}
	if err := accts.SaveTOTP("alice", &store.TOTP{Secret: "JBSWY3DPEHPK3PXP"}); !errors.Is(err, ErrTwoFAUnsupported) {
		t.Fatalf("SaveTOTP: got %v, want ErrTwoFAUnsupported", err)
	}

	// Concurrent modify() calls must be race-free.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = accts.SetMoney(id, int32(100+i))
			_ = accts.SetRole(id, uint32(i))
		}()
	}
	wg.Wait()
}
