// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bof/siteapi"
)

// Of a site with short names, as the texts of the tests need.
func init() {
	siteapi.SiteLimits = siteapi.Limits{ActorNameMaxLength: 12, MaxPostTitleLength: 64, BBSCommunityTitleMaxLength: 41}
}
