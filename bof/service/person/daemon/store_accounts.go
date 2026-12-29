// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"golang.org/x/crypto/bcrypt"

	"bof/service/person/store"
)

// MaxPasswordLength matches BOF_MAX_PASSWORD_LENGTH (bcrypt's 72-byte limit).
const MaxPasswordLength = 72

var (
	// ErrInvalidPasswordHash is returned when Register or SetPassword receives a
	// non-bcrypt hash (e.g. plaintext) in standalone StoreAccounts mode.
	ErrInvalidPasswordHash = errors.New("invalid bcrypt password hash")
	// ErrTwoFAUnsupported is returned when enabling 2FA or saving TOTP on
	// standalone StoreAccounts.
	ErrTwoFAUnsupported = errors.New("2fa not supported by standalone account store")
)

// HashPassword computes a bcrypt hash for plain, rejecting empty or >72-byte passwords.
func HashPassword(plain string) (string, error) {
	if len(plain) == 0 || len(plain) > MaxPasswordLength {
		return "", fmt.Errorf("password length must be 1..%d bytes", MaxPasswordLength)
	}
	h, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

func validateBHash(bhash string) error {
	if _, err := bcrypt.Cost([]byte(bhash)); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPasswordHash, err)
	}
	return nil
}

// StoreAccounts implements Accounts directly on person.db's local keyspace
// for standalone BoF sites without .PASSWDS or SHM.
type StoreAccounts struct {
	st *store.Store
	mu sync.Mutex
}

// NewStoreAccounts returns a StoreAccounts backed by st.
func NewStoreAccounts(st *store.Store) *StoreAccounts { return &StoreAccounts{st: st} }

// ParseStoreAccount decodes a JSON store.Account record into Fields.
func ParseStoreAccount(rec []byte) Fields {
	var a store.Account
	if err := json.Unmarshal(rec, &a); err != nil {
		return Fields{}
	}
	return Fields{
		UserID:       a.Name,
		Firstlogin:   uint32(a.Published),
		PersonID:     a.ID,
		Userlevel:    a.Userlevel,
		Role:         a.Role,
		TwoFA:        a.TwoFA,
		PasswordFP:   string(a.BHash),
		LastHost:     a.LastHost,
		Money:        int32(a.Money),
		Counters:     a.Counters,
		Registration: a.Registration,
		Settings:     a.Settings,
		Extra:        a.Extra,
	}
}

func (s *StoreAccounts) load(id uint32) (*store.Account, error) {
	rec, err := s.st.Local(id)
	if err != nil {
		return nil, err
	}
	var a store.Account
	if err := json.Unmarshal(rec, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *StoreAccounts) save(id uint32, a *store.Account) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return s.st.PutLocalSync(id, b)
}

func (s *StoreAccounts) modify(id uint32, fn func(*store.Account)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.load(id)
	if err != nil {
		return err
	}
	fn(a)
	return s.save(id, a)
}

func (s *StoreAccounts) Register(id uint32, a *store.Account) error {
	if err := validateBHash(string(a.BHash)); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *a
	cp.ID = id
	cp.FHash = store.Text("")
	return s.save(id, &cp)
}

func (*StoreAccounts) Account(rec []byte) *store.Account {
	var a store.Account
	if err := json.Unmarshal(rec, &a); err != nil {
		return &store.Account{}
	}
	return &a
}

func (s *StoreAccounts) Import(id uint32, rec []byte) error {
	return s.st.PutLocal(id, rec)
}

func (s *StoreAccounts) Read(id uint32) ([]byte, error) {
	return s.st.Local(id)
}

func (s *StoreAccounts) Scan(fn func(id uint32, rec []byte) error) error {
	var stopErr error
	if err := s.st.Locals(1, func(id uint32, rec []byte) bool {
		if err := fn(id, rec); err != nil {
			stopErr = err
			return false
		}
		return true
	}); err != nil {
		return err
	}
	return stopErr
}

func (s *StoreAccounts) List(from uint32, fn func(id uint32, rec []byte) bool) error {
	return s.st.Locals(from, fn)
}

func (*StoreAccounts) ScanDisk(func(int, []byte) error) error { return os.ErrNotExist }

func (s *StoreAccounts) SetPassword(id uint32, _ string, bhash string) error {
	if err := validateBHash(bhash); err != nil {
		return err
	}
	return s.modify(id, func(a *store.Account) {
		a.FHash = store.Text("")
		a.BHash = store.Text(bhash)
	})
}

func (s *StoreAccounts) SetMoney(id uint32, money int32) error {
	return s.modify(id, func(a *store.Account) { a.Money = int64(money) })
}

func (s *StoreAccounts) SetCounters(id uint32, c *store.Counters) error {
	return s.modify(id, func(a *store.Account) { a.Counters = *c })
}

func (s *StoreAccounts) SetUserlevel(id uint32, level uint32) error {
	return s.modify(id, func(a *store.Account) { a.Userlevel = level })
}

func (s *StoreAccounts) SetTwoFA(id uint32, mode uint8) error {
	if mode != 0 {
		return ErrTwoFAUnsupported
	}
	return s.modify(id, func(a *store.Account) { a.TwoFA = 0 })
}

func (s *StoreAccounts) SetRole(id uint32, role uint32) error {
	return s.modify(id, func(a *store.Account) { a.Role = role })
}

func (s *StoreAccounts) SetUserID(id uint32, userid string) error {
	return s.modify(id, func(a *store.Account) { a.Name = userid })
}

func (*StoreAccounts) Capacity() int            { return 1 << 20 }
func (*StoreAccounts) Count() int               { return 0 }
func (*StoreAccounts) ShmMake(int) error        { return nil }
func (*StoreAccounts) ShmPut([]byte) error      { return nil }
func (*StoreAccounts) ShmFill([]byte) error     { return nil }
func (*StoreAccounts) ShmReady()                {}
func (*StoreAccounts) ShmRetire()               {}
func (*StoreAccounts) ShmRemove(uint32)         {}
func (*StoreAccounts) ShmPrune() int            { return 0 }
func (*StoreAccounts) ShmRename(uint32, string) {}

func (s *StoreAccounts) SetRegistration(id uint32, r *store.Registration) error {
	return s.modify(id, func(a *store.Account) { a.Registration = *r })
}

func (s *StoreAccounts) SetSettings(id uint32, st *store.Settings, x *store.Extra) error {
	return s.modify(id, func(a *store.Account) {
		a.Settings = *st
		a.Extra = *x
	})
}

func (*StoreAccounts) CheckPassword(rec, password []byte) bool {
	if len(password) == 0 || len(password) > MaxPasswordLength {
		return false
	}
	var a store.Account
	if err := json.Unmarshal(rec, &a); err != nil || len(a.BHash) == 0 {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(a.BHash), password) == nil
}

func (*StoreAccounts) LoadTOTP(string) (*store.TOTP, bool) { return nil, false }
func (*StoreAccounts) SaveTOTP(string, *store.TOTP) error  { return ErrTwoFAUnsupported }
func (*StoreAccounts) CheckTOTP(string, []byte) bool       { return false }
func (*StoreAccounts) LogAttempt(string, bool, string)     {}
