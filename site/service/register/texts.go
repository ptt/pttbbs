// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
)

// mailTexts are the files mailed for each purpose, in BBSHOME.
var mailTexts = map[string]string{
	"register":  "etc/reg/verification",
	"contact":   "etc/reg/verification",
	"verify":    "etc/reg/verification",
	"unlock":    "etc/reg/verification",
	"confirm":   "etc/reg/verification",
	"recover":   "etc/reg/recover",
	"forgot_id": "etc/reg/recover_id",
}

// mailText gives nil for a file that cannot be read.
func mailText(bbsHome string) func(purpose string) []byte {
	return func(purpose string) []byte {
		file := mailTexts[purpose]
		if file == "" {
			return nil
		}
		text, _ := os.ReadFile(filepath.Join(bbsHome, file))
		return text
	}
}
