// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bof-site/siteconst"
	"bof/siteapi"
)

// As main does.
func init() { siteapi.SiteLimits = siteconst.Limits() }
