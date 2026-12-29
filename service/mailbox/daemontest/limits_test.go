// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemontest

import (
	"bof-site/siteconst"
	"bof-site/fhdr"
	"bof/siteapi"
)

// As main does.
func init() { siteapi.SiteLimits, siteapi.Legacy = siteconst.Limits(), fhdr.NewLegacy() }
