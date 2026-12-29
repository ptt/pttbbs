// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/base32"
	"encoding/binary"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof/service/person/client"
	"bof/service/person/store"
)

func testTOTPCode(secret string, now time.Time) string {
	norm := strings.ToUpper(strings.TrimRight(strings.TrimSpace(secret), "="))
	key, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(norm)
	return string(totpAt(key, now.Unix()/30))
}

func loginServer(t *testing.T) (*Server, *fakeAccounts, *time.Time) {
	s, f, _ := newServer(t, 4)
	f.totp = map[string]bool{}
	f.slots[0] = fakeRec("alice", 100)
	f.slots[1] = fakeRec("root", 200)
	binary.LittleEndian.PutUint32(f.slots[1][24:], 1|040000) // PERM_SYSOP
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(2000000000, 0)
	s.JWTKey = []byte(strings.Repeat("k", 32))
	s.Issuer = "bbs"
	s.TOTPPerms = 040000
	s.Now = func() time.Time { return now }
	return s, f, &now
}

func TestLoginAuthLogout(t *testing.T) {
	s, f, now := loginServer(t)
	if _, err := s.Login(Login{UserID: "nobody", Password: "x"}); !errors.Is(err, errIncorrectLogin) {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := s.Login(Login{UserID: "alice", Password: "wrong", IP: "1.2.3.4"}); !errors.Is(err, errIncorrectLogin) {
		t.Fatalf("wrong password: %v", err)
	}
	tok, err := s.Login(Login{UserID: "ALICE", Password: "pw-alice", IP: "1.2.3.4", UserAgent: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.attempts) != 2 || f.attempts[0] != "alice false 1.2.3.4" || f.attempts[1] != "alice true 1.2.3.4" {
		t.Fatalf("attempts %v", f.attempts)
	}
	who, err := s.Auth(tok)
	if err != nil || who.PersonID != 1 || who.Name != "alice" || who.Firstlogin != 100 {
		t.Fatalf("auth %+v %v", who, err)
	}
	if ls, _ := s.ListLogins(1); len(ls) != 1 || ls[0].IP != "1.2.3.4" || ls[0].UserAgent != "test" {
		t.Fatalf("logins %+v", ls)
	}
	if _, err := s.Auth(tok + "x"); !errors.Is(err, errNotLoggedIn) {
		t.Fatalf("bad signature: %v", err)
	}
	if err := s.Logout(tok); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Auth(tok); !errors.Is(err, errNotLoggedIn) {
		t.Fatalf("after logout: %v", err)
	}

	// A changed password, a ban, or idling ends a login.
	tok, _ = s.Login(Login{UserID: "alice", Password: "pw-alice"})
	if err := s.store.SetAuth(1, store.Auth{FHash: store.Text("pw-new")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Auth(tok); !errors.Is(err, errNotLoggedIn) {
		t.Fatalf("password changed: %v", err)
	}
	tok, _ = s.Login(Login{UserID: "alice", Password: "pw-new"})
	*now = now.Add(TokenIdle + time.Hour)
	if _, err := s.Auth(tok); !errors.Is(err, errNotLoggedIn) {
		t.Fatalf("idle: %v", err)
	}
	tok, _ = s.Login(Login{UserID: "alice", Password: "pw-new"})
	if _, _, err := s.ChangeUserlevel(1, 0, ^uint32(0), "ban"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Auth(tok); !errors.Is(err, errNotLoggedIn) {
		t.Fatalf("banned: %v", err)
	}
	if _, err := s.Login(Login{UserID: "alice", Password: "pw-new"}); !errors.Is(err, errSiteBan) {
		t.Fatalf("banned login: %v", err)
	}
}

func TestLoginTOTPAndLock(t *testing.T) {
	s, f, now := loginServer(t)
	// An admin must have 2FA.
	if _, err := s.Login(Login{UserID: "root", Password: "pw-root"}); !errors.Is(err, errTOTPRequired) {
		t.Fatalf("admin without 2FA: %v", err)
	}
	if err := s.store.SetTwoFA(2, 2); err != nil { // U_2FA_NEWIP: always asked on the web
		t.Fatal(err)
	}
	f.totp["root"] = true
	if _, err := s.Login(Login{UserID: "root", Password: "pw-root"}); !errors.Is(err, errMissingTOTP) {
		t.Fatalf("no code: %v", err)
	}
	if _, err := s.Login(Login{UserID: "root", Password: "pw-root", TOTP: "000000"}); !errors.Is(err, errIncorrectTOTP) {
		t.Fatalf("wrong code: %v", err)
	}
	code := testTOTPCode("JBSWY3DPEHPK3PXP", *now)
	if _, err := s.Login(Login{UserID: "root", Password: "pw-root", TOTP: code}); err != nil {
		t.Fatalf("with code: %v", err)
	}

	// -dev-skip-2fa skips both staff 2FA requirement and TOTP verification.
	s.DevSkip2FA = true
	if _, err := s.Login(Login{UserID: "root", Password: "pw-root"}); err != nil {
		t.Fatalf("dev-skip-2fa with 2FA enabled: %v", err)
	}
	if err := s.SetTwoFA(2, 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(Login{UserID: "root", Password: "pw-root"}); err != nil {
		t.Fatalf("dev-skip-2fa admin without 2FA: %v", err)
	}
	s.DevSkip2FA = false

	for i := 0; i < MaxFailures; i++ {
		s.Login(Login{UserID: "alice", Password: "wrong"})
	}
	if _, err := s.Login(Login{UserID: "alice", Password: "pw-alice"}); !errors.Is(err, errLocked) {
		t.Fatalf("locked: %v", err)
	}
	*now = now.Add(LockFor + time.Second)
	if _, err := s.Login(Login{UserID: "alice", Password: "pw-alice"}); err != nil {
		t.Fatalf("after the lock: %v", err)
	}
	if n, _ := s.sess.DeleteTokens(1); n != 1 {
		t.Fatalf("revoke %d", n)
	}
}

func TestTelnetLogin(t *testing.T) {
	s, f, now := loginServer(t)
	if _, _, err := s.CheckLogin("alice", "wrong", "1.1.1.1"); !errors.Is(err, errIncorrectLogin) {
		t.Fatalf("wrong: %v", err)
	}
	id, nonce, err := s.CheckLogin("alice", "pw-alice", "1.1.1.1")
	if err != nil || id != 1 || nonce != "" {
		t.Fatalf("ok: %d %q %v", id, nonce, err)
	}
	// The staff log in without 2FA on telnet.
	if id, _, err = s.CheckLogin("root", "pw-root", "1.1.1.1"); err != nil || id != 2 {
		t.Fatalf("root: %d %v", id, err)
	}

	// U_2FA_NEWIP: a code only from another host.
	f.totp["alice"] = true
	if err := s.store.SetTwoFA(1, 2); err != nil {
		t.Fatal(err)
	}
	host := "1.1.1.1"
	adj := &store.Adjustment{}
	adj.Set.LastHost = &host
	if _, err := s.Adjust(1, adj); err != nil {
		t.Fatal(err)
	}
	if _, nonce, _ = s.CheckLogin("alice", "pw-alice", "1.1.1.1"); nonce != "" {
		t.Fatal("asked a code from the last host")
	}
	_, nonce, err = s.CheckLogin("alice", "pw-alice", "2.2.2.2")
	if err != nil || nonce == "" {
		t.Fatalf("no code asked: %v", err)
	}
	if _, err := s.CheckTOTP(nonce, "000000"); !errors.Is(err, errIncorrectTOTP) {
		t.Fatalf("wrong code: %v", err)
	}
	code := testTOTPCode("JBSWY3DPEHPK3PXP", *now)
	if id, err := s.CheckTOTP(nonce, code); err != nil || id != 1 {
		t.Fatalf("code: %d %v", id, err)
	}
	if _, err := s.CheckTOTP(nonce, code); !errors.Is(err, errNotLoggedIn) {
		t.Fatalf("nonce used twice: %v", err)
	}
	_, nonce, _ = s.CheckLogin("alice", "pw-alice", "2.2.2.2")
	*now = now.Add(nonceTTL + time.Second)
	if _, err := s.CheckTOTP(nonce, testTOTPCode("JBSWY3DPEHPK3PXP", *now)); !errors.Is(err, errNotLoggedIn) {
		t.Fatalf("expired nonce: %v", err)
	}

	// Failures on telnet and the web lock the same account.
	for i := 0; i < MaxFailures-1; i++ {
		s.CheckLogin("alice", "wrong", "3.3.3.3")
	}
	s.Login(Login{UserID: "alice", Password: "wrong"})
	if _, _, err := s.CheckLogin("alice", "pw-alice", "1.1.1.1"); !errors.Is(err, errLocked) {
		t.Fatalf("locked: %v", err)
	}
}

func TestRegistrationLimits(t *testing.T) {
	s, f, now := loginServer(t)
	s.RegisterDailyMax, s.RegisterHourlyMax, s.RegisterIPDailyMax = 3, 2, 1
	if _, err := s.Register(acct(fakeRec("r1", 1)), "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(acct(fakeRec("r2", 2)), "1.1.1.1"); !errors.Is(err, errRegLimit) {
		t.Fatalf("second from one IP: %v", err)
	}
	if _, err := s.Register(acct(fakeRec("r2", 2)), "2.2.2.2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(acct(fakeRec("r3", 3)), "3.3.3.3"); !errors.Is(err, errRegLimit) {
		t.Fatalf("over the hour: %v", err)
	}
	*now = now.Add(2 * time.Hour)
	f.capacity += 2
	if _, err := s.Register(acct(fakeRec("r3", 3)), "3.3.3.3"); err != nil {
		t.Fatalf("next hour: %v", err)
	}
	if _, err := s.Register(acct(fakeRec("r4", 4)), "4.4.4.4"); !errors.Is(err, errRegLimit) {
		t.Fatalf("over the day: %v", err)
	}
}

func TestSetPassword(t *testing.T) {
	s, _, _ := loginServer(t)
	tok, err := s.Login(Login{UserID: "alice", Password: "pw-alice"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPassword(1, "bob", "x", ""); err == nil {
		t.Fatal("wrong userid")
	}
	if err := s.SetPassword(1, "alice", "newpw", ""); err != nil {
		t.Fatalf("set %v", err)
	}
	if _, err := s.Auth(tok); !errors.Is(err, errNotLoggedIn) {
		t.Fatalf("old login: %v", err)
	}
	if _, err := s.Login(Login{UserID: "alice", Password: "newpw"}); err != nil {
		t.Fatalf("new password: %v", err)
	}
}

func TestMoney(t *testing.T) {
	s, _, _ := loginServer(t)
	if _, _, err := s.SetMoney(1, 500, "init"); err != nil {
		t.Fatal(err)
	}
	if m, err := s.Money(1); err != nil || m != 500 {
		t.Fatalf("first balance %d %v", m, err)
	}
	if b, a, err := s.AddMoney(1, -200, false); err != nil || b != 500 || a != 300 {
		t.Fatalf("debit %d %d %v", b, a, err)
	}
	if a, err := s.Account(1); err != nil || a.Money != 300 {
		t.Fatalf("account %+v %v", a, err)
	}
	if _, _, err := s.AddMoney(1, -1000, false); !errors.Is(err, store.ErrInsufficient) {
		t.Fatalf("short: %v", err)
	}
	if _, a, _ := s.SetMoney(1, 42, "admin"); a != 42 {
		t.Fatalf("set %d", a)
	}
	if _, err := s.Money(3); err == nil {
		t.Fatal("empty slot has money")
	}
}

func TestMoneyRequestOnce(t *testing.T) {
	s, _, _ := loginServer(t)
	sock := filepath.Join(t.TempDir(), "p.sock")
	if err := s.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	defer s.Stop()
	c := client.New(sock)
	s.SetMoney(1, 100, "start")
	for i := 0; i < 2; i++ {
		out, err := c.Call("ADD_MONEY", client.Fields("id", 1, "money", -30, "request_id", "req-1"))
		if err != nil || out.Text("before") != "100" || out.Text("after") != "70" {
			t.Fatalf("try %d: %q %v", i, out, err)
		}
	}
	if m, _ := s.Money(1); m != 70 {
		t.Fatalf("paid twice: %d", m)
	}
	if _, err := c.Call("ADD_MONEY", client.Fields("id", 1, "money", -100, "request_id", "req-2")); err == nil ||
		err.Error() != "bbs_insufficient_money" {
		t.Fatalf("short: %v", err)
	}
}

func TestAdjustCounters(t *testing.T) {
	s, _, _ := loginServer(t)
	s.SetMoney(1, 300, "init")
	a := &store.Adjustment{Money: -100, Badpost: 1, NumPosts: -1}
	c, err := s.Adjust(1, a)
	if err != nil || c.Money != 200 || c.Badpost != 1 {
		t.Fatalf("adjust %+v %v", c, err)
	}
	if got, _ := s.Money(1); got != 200 {
		t.Fatalf("money %d", got)
	}
	if _, err := s.Adjust(1, &store.Adjustment{Money: -1000, Badpost: 1}); !errors.Is(err, store.ErrInsufficient) {
		t.Fatalf("short: %v", err)
	}
	if c, _ := s.Counters(1); c.Badpost != 1 {
		t.Fatalf("after short %+v", c)
	}
}

func TestChangeUserlevel(t *testing.T) {
	s, _, _ := loginServer(t)
	b, a, err := s.ChangeUserlevel(1, 020|010, 0, "registered")
	if err != nil || b != 1 || a != 1|020|010 {
		t.Fatalf("set %o %o %v", b, a, err)
	}
	if _, a, _ = s.ChangeUserlevel(1, 0, 010, "no posting"); a != 1|020 {
		t.Fatalf("clear %o", a)
	}
}

func TestSetTwoFA(t *testing.T) {
	s, f, now := loginServer(t)
	tok, _ := s.Login(Login{UserID: "alice", Password: "pw-alice"})
	if err := s.SetTwoFA(1, 1, nil); !errors.Is(err, errNo2FA) {
		t.Fatalf("2FA without a secret: %v", err)
	}
	secret := &store.TOTP{Secret: "JBSWY3DPEHPK3PXP", Backup: []store.BackupCode{{Code: "11112222"}}}
	if err := s.SetTwoFA(1, 1, secret); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.store.Perms(1); p.TwoFA != 1 || !f.totp["alice"] {
		t.Fatal("u_2fa or .otpauth copy")
	}
	if _, err := s.Auth(tok); !errors.Is(err, errNotLoggedIn) {
		t.Fatalf("login from before 2FA: %v", err)
	}
	if _, err := s.Login(Login{UserID: "alice", Password: "pw-alice"}); !errors.Is(err, errMissingTOTP) {
		t.Fatalf("2FA not asked: %v", err)
	}
	code := testTOTPCode("JBSWY3DPEHPK3PXP", *now)
	if _, err := s.Login(Login{UserID: "alice", Password: "pw-alice", TOTP: code}); err != nil {
		t.Fatalf("TOTP code: %v", err)
	}
	// A backup code works once.
	if err := s.Verify2FA(1, []byte("11112222")); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify2FA(1, []byte("11112222")); !errors.Is(err, errIncorrectTOTP) {
		t.Fatalf("backup code twice: %v", err)
	}
	if err := s.SetTwoFA(1, 2, nil); err != nil {
		t.Fatalf("mode: %v", err)
	}
	if p, _ := s.store.Perms(1); p.TwoFA != 2 {
		t.Fatalf("mode %d", p.TwoFA)
	}
	if err := s.SetTwoFA(1, 0, nil); err != nil || f.totp["alice"] {
		t.Fatalf("off: %v", err)
	}
	if err := s.Verify2FA(1, []byte(code)); !errors.Is(err, errIncorrectTOTP) {
		t.Fatalf("secret kept: %v", err)
	}
}

func TestTOTPFromOtpauth(t *testing.T) {
	s, f, _ := loginServer(t)
	f.totp["alice"] = true
	if err := s.Verify2FA(1, []byte("87654321")); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify2FA(1, []byte("87654321")); err == nil {
		t.Fatal("backup code from .otpauth used twice")
	}
}

func TestChangeRegistration(t *testing.T) {
	s, _, _ := loginServer(t)
	j := store.Text("SYSOP 2026/12/08")
	b, a, err := s.ChangeRegistration(1, &store.RegistrationChange{Justify: &j, Set: 030}, "accepted")
	if err != nil || b != 1 || a != 1|030 {
		t.Fatalf("accept %o %o %v", b, a, err)
	}
	if acct, _ := s.Account(1); string(acct.Justify) != string(j) || acct.Userlevel != a {
		t.Fatalf("account %+v", acct)
	}
	e := store.Text("x@example.tw")
	if _, a, _ = s.ChangeRegistration(1, &store.RegistrationChange{Email: &e}, ""); a != 1|030 {
		t.Fatalf("level changed %o", a)
	}
	if r, _ := s.store.Registration(1); string(r.Email) != string(e) || string(r.Justify) != string(j) {
		t.Fatalf("kept %+v", r)
	}
}

func TestChangeSettings(t *testing.T) {
	s, _, _ := loginServer(t)
	n := store.Text("nick")
	sig := uint8(2)
	c := &store.SettingsChange{DisplayName: &n, UFlagSet: 0x10, Signature: &sig,
		ExMailbox: 5, Five: store.Chess{Win: 1, Lose: -1}}
	if err := s.ChangeSettings(1, c); err != nil {
		t.Fatal(err)
	}
	st, x, _ := s.store.Settings(1)
	if string(st.DisplayName) != string(n) || st.UFlag != 0x10 || st.Signature != 2 ||
		x.ExMailbox != 5 || x.Five != (store.Chess{Win: 1}) {
		t.Fatalf("settings %+v %+v", st, x)
	}
	if err := s.ChangeSettings(1, &store.SettingsChange{UFlagClear: 0x10, ExMailbox: -2}); err != nil {
		t.Fatal(err)
	}
	if st, x, _ = s.store.Settings(1); st.UFlag != 0 || x.ExMailbox != 3 || st.Signature != 2 {
		t.Fatalf("second %+v %+v", st, x)
	}
}

func TestChangeRole(t *testing.T) {
	s, _, _ := loginServer(t)
	if b, a, err := s.ChangeRole(1, 3, 0); err != nil || b != 0 || a != 3 {
		t.Fatalf("set %x %x %v", b, a, err)
	}
	if _, a, _ := s.ChangeRole(1, 0, 1); a != 2 {
		t.Fatalf("clear %x", a)
	}
	if p, _ := s.store.Perms(1); p.Role != 2 {
		t.Fatalf("role %x", p.Role)
	}
}

func TestTransfer(t *testing.T) {
	s, _, _ := loginServer(t)
	s.SetMoney(1, 100, "init")
	s.SetMoney(2, 5, "init")
	if _, _, err := s.Transfer(1, 101, []uint32{2}, 91, ""); !errors.Is(err, store.ErrInsufficient) {
		t.Fatalf("short: %v", err)
	}
	before, after, err := s.Transfer(1, 100, []uint32{2}, 90, "red envelope")
	if err != nil || before[0] != 100 || after[0] != 0 || before[1] != 5 || after[1] != 95 {
		t.Fatalf("transfer %v %v %v", before, after, err)
	}
	if m, _ := s.Money(2); m != 95 {
		t.Fatalf("money %d", m)
	}
	if _, _, err := s.Transfer(1, 0, []uint32{1}, 0, ""); err == nil {
		t.Fatal("to oneself")
	}
}

func TestPendingTOTP(t *testing.T) {
	s, f, now := loginServer(t)
	token, err := s.Login(Login{UserID: "alice", Password: "pw-alice"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTwoFA(1, 0, &store.TOTP{Secret: "JBSWY3DPEHPK3PXP"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Auth(token); err != nil {
		t.Fatalf("logged out by a secret not on: %v", err)
	}
	if p, _ := s.store.Perms(1); p.TwoFA != 0 || !f.totp["alice"] {
		t.Fatal("copies")
	}
	if _, err := s.Login(Login{UserID: "alice", Password: "pw-alice"}); err != nil {
		t.Fatalf("asked before on: %v", err)
	}
	if err := s.Verify2FA(1, []byte(testTOTPCode("JBSWY3DPEHPK3PXP", *now))); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTwoFA(1, 1, nil); err != nil {
		t.Fatalf("on: %v", err)
	}
	if _, err := s.Auth(token); err == nil {
		t.Fatal("still logged in without 2FA")
	}
}

func TestRestore(t *testing.T) {
	s, _, _ := loginServer(t)
	backup := fakeRec("alice", 100)
	binary.LittleEndian.PutUint32(backup[24:], 1|020)
	binary.LittleEndian.PutUint32(backup[61:], 777)
	if err := s.Restore(1, acct(backup)); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.Money(1); m != 777 {
		t.Fatalf("money %d", m)
	}
	if ul, _ := s.store.Userlevel(1); ul != 1|020 {
		t.Fatalf("userlevel %o", ul)
	}
	other := fakeRec("mallory", 1)
	if err := s.Restore(1, acct(other)); !errors.Is(err, errNotSame) {
		t.Fatalf("another account: %v", err)
	}
}

func TestRestoreKeepsEmail(t *testing.T) {
	s, _, _ := loginServer(t)
	e := store.Text("alice@example.com")
	if _, _, err := s.ChangeRegistration(1, &store.RegistrationChange{Email: &e, EmailVerified: true}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.store.UseEmail("bob@example.com", 2); err != nil {
		t.Fatal(err)
	}
	for _, old := range []string{"x", "", "bob@example.com"} {
		if err := s.Restore(1, acct(fakeRecEmail("alice", 100, old))); err != nil {
			t.Fatal(err)
		}
		if r, _ := s.store.Registration(1); string(r.Email) != string(e) {
			t.Fatalf("backup %q: email %q", old, r.Email)
		}
	}
	if err := s.Restore(1, acct(fakeRecEmail("alice", 100, "old@example.com"))); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.store.Registration(1); string(r.Email) != "old@example.com" {
		t.Fatalf("a usable one: %q", r.Email)
	}
}

func TestBuildShm(t *testing.T) {
	s, f, _ := loginServer(t)
	if err := s.BuildShm(); err != nil {
		t.Fatal(err)
	}
	if !f.shmReady || !f.shm[1] {
		t.Fatalf("built %v %v", f.shmReady, f.shm)
	}
	if _, err := s.Rename(1, "alice", "alicia", store.RenameOptions{}); err != nil || f.shmRenamed != "alicia" {
		t.Fatalf("rename %v %q", err, f.shmRenamed)
	}
}
