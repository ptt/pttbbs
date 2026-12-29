// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package siteconst has the constants of the C headers of the BBS for Go: the
// bits of accounts, boards and posts, the names of files, sizes, and the
// settings of the site (pttbbs.conf). They are in consts_gen.go, made by
// gen/consts.c, so a program must be built with the tree of its site.
package siteconst

import "bof/siteapi"

// Limits is what programs of the site set siteapi.SiteLimits to.
func Limits() siteapi.Limits {
	return siteapi.Limits{
		ActorNameMaxLength:         IDLEN,
		MaxPostTitleLength:         TTLEN,
		BBSCommunityTitleMaxLength: BTLEN,
	}
}
