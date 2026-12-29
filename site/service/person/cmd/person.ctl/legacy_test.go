// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bof-site/fhdr"
	"bof/siteapi"
)

// As main does.
func init() { siteapi.Legacy = fhdr.NewLegacy() }
