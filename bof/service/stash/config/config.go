// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"strconv"
	"strings"
)

const (
	DefaultMaxValueBytes     = 64 << 10 // 64 KiB
	DefaultMaxNameLen        = 128
	DefaultMaxEntriesPerRoot = 10000
	DefaultMaxBytesPerRoot   = 4 << 20 // 4 MiB
	DefaultListLimit         = 50
	MaxListLimit             = 500
)

var (
	ErrInvalidRoot = errors.New("invalid_root")
	ErrInvalidName = errors.New("invalid_name")
)

// ValidateRoot checks that root is "site", "person:<id>", or "community:<id>".
func ValidateRoot(root string) error {
	if root == "site" {
		return nil
	}
	if idStr, ok := strings.CutPrefix(root, "person:"); ok {
		return validatePositiveID(idStr)
	}
	if idStr, ok := strings.CutPrefix(root, "community:"); ok {
		return validatePositiveID(idStr)
	}
	return ErrInvalidRoot
}

func validatePositiveID(s string) error {
	if s == "" || strings.HasPrefix(s, "0") {
		return ErrInvalidRoot
	}
	id, err := strconv.ParseUint(s, 10, 64)
	if err != nil || id == 0 {
		return ErrInvalidRoot
	}
	return nil
}

// ValidateName checks that name is non-empty printable ASCII without spaces.
func ValidateName(name string) error {
	if name == "" || len(name) > DefaultMaxNameLen {
		return ErrInvalidName
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c <= 0x20 || c >= 0x7f {
			return ErrInvalidName
		}
	}
	return nil
}

// ValidatePrefix allows an empty prefix or a valid name prefix.
func ValidatePrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	return ValidateName(prefix)
}
