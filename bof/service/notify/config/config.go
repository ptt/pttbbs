// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package config

import "path/filepath"

const (
	DefaultMaxPerUser            = 500
	DefaultMaxAgeDays            = 90
	DefaultMaxMentionsPerComment = 5
	DefaultMaxMentionsPerPost    = 10
)

func Dir(bbsHome string) string {
	return filepath.Join(bbsHome, "db", "notify.db")
}

func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "notify.svc.sock")
}

func LogPath(bbsHome string) string {
	return filepath.Join(bbsHome, "log", "notify.svc.log")
}
