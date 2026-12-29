// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// MaxPasswordLength matches BOF_MAX_PASSWORD_LENGTH (bcrypt's 72-byte limit).
const MaxPasswordLength = 72

// ErrInvalidPasswordHash is returned when Register or SetPassword receives a
// non-bcrypt hash (e.g. plaintext) in standalone mode.
var ErrInvalidPasswordHash = errors.New("invalid bcrypt password hash")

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

func checkBcrypt(bhash string, plain []byte) bool {
	if len(plain) == 0 || len(plain) > MaxPasswordLength || bhash == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(bhash), plain) == nil
}

// checkTOTPCode validates a 6-digit RFC 6238 TOTP code (HMAC-SHA1, 30s step,
// +/-1 time step window) against a base32 secret.
func checkTOTPCode(secret string, code []byte, now time.Time) bool {
	if len(code) != 6 || secret == "" {
		return false
	}
	norm := strings.ToUpper(strings.TrimRight(strings.TrimSpace(secret), "="))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(norm)
	if err != nil || len(key) == 0 {
		return false
	}
	step := now.Unix() / 30
	for delta := int64(-1); delta <= 1; delta++ {
		if subtle.ConstantTimeCompare(code, totpAt(key, step+delta)) == 1 {
			return true
		}
	}
	return false
}

func totpAt(key []byte, counter int64) []byte {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(counter))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := (uint32(sum[off]&0x7f) << 24) |
		(uint32(sum[off+1]) << 16) |
		(uint32(sum[off+2]) << 8) |
		uint32(sum[off+3])
	return fmt.Appendf(nil, "%06d", bin%1000000)
}
