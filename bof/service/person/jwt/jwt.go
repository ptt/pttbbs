// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package jwt makes and checks the JWTs of logins (HS256), as Lemmy's:
// sub is the person ID (Lemmy has its local_user ID there), iss the site,
// iat when it was made; jti makes each login's token its own.
package jwt

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var ErrInvalid = errors.New("not_logged_in")

type Claims struct {
	Sub string `json:"sub"`
	Iss string `json:"iss"`
	Iat int64  `json:"iat"`
	Jti string `json:"jti"`
}

var b64 = base64.RawURLEncoding

const header = `{"alg":"HS256","typ":"JWT"}`

// Sign makes the token of person id.
func Sign(key []byte, id uint32, iss string, iat int64) (string, error) {
	jti := make([]byte, 16)
	if _, err := rand.Read(jti); err != nil {
		return "", err
	}
	payload, err := json.Marshal(Claims{Sub: strconv.FormatUint(uint64(id), 10), Iss: iss,
		Iat: iat, Jti: hex.EncodeToString(jti)})
	if err != nil {
		return "", err
	}
	msg := b64.EncodeToString([]byte(header)) + "." + b64.EncodeToString(payload)
	return msg + "." + b64.EncodeToString(mac(key, msg)), nil
}

func mac(key []byte, msg string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}

// Verify checks token and returns the person ID in it.
func Verify(key []byte, token string) (uint32, *Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0, nil, ErrInvalid
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil || !hmac.Equal(sig, mac(key, parts[0]+"."+parts[1])) {
		return 0, nil, ErrInvalid
	}
	h, err := b64.DecodeString(parts[0])
	if err != nil {
		return 0, nil, ErrInvalid
	}
	var hdr struct{ Alg string }
	if json.Unmarshal(h, &hdr) != nil || hdr.Alg != "HS256" {
		return 0, nil, ErrInvalid
	}
	p, err := b64.DecodeString(parts[1])
	if err != nil {
		return 0, nil, ErrInvalid
	}
	var c Claims
	if json.Unmarshal(p, &c) != nil {
		return 0, nil, ErrInvalid
	}
	id, err := strconv.ParseUint(c.Sub, 10, 32)
	if err != nil || id == 0 {
		return 0, nil, ErrInvalid
	}
	return uint32(id), &c, nil
}

// Hash is what the store keeps of a token.
func Hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// LoadKey reads the signing key at path (hex), making one if there is none.
func LoadKey(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil {
		key, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(key) < 32 {
			return nil, errors.New(path + ": not a key of 32 bytes or more in hex")
		}
		return key, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		return nil, err
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	return key, nil
}
