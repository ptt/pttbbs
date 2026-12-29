// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"bof/siteapi"
	"bof/siteapi/test"
)

// Of a site with short names, as the texts of the tests need.
func init() {
	siteapi.Legacy = sitetest.Big5{}
	siteapi.SiteLimits = siteapi.Limits{ActorNameMaxLength: 12, MaxPostTitleLength: 64, BBSCommunityTitleMaxLength: 41}
}
