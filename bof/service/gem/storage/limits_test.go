// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bof/siteapi"
	"bof/siteapi/test"
)

// As main does.
func init() {
	siteapi.Legacy = sitetest.Big5{}
	siteapi.SiteLimits = siteapi.Limits{ActorNameMaxLength: 12, MaxPostTitleLength: 64}
}
