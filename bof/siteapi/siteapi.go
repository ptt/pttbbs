// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package siteapi has what the services of bof and the site that runs them
// say to each other. A service declares the interface that it needs; the site
// implements it and gives it to the service in main. bof never imports the
// site.
package siteapi

// Limits are what the records of the site have room for, in bytes of its
// encoding (bof_site_limits_t in C).
type Limits struct {
	ActorNameMaxLength         int // Lemmy's, of persons and communities
	MaxPostTitleLength         int // Discourse's, of its topics
	BBSCommunityTitleMaxLength int
}

// SiteLimits is set by main before anything else starts. Without it no name
// is valid, so that a program that forgets does not go unnoticed.
var SiteLimits Limits

// DefaultLimits are standalone BoF limits when no BBS site overrides them.
var DefaultLimits = Limits{
	ActorNameMaxLength:         32,
	MaxPostTitleLength:         200,
	BBSCommunityTitleMaxLength: 80,
}

// OnlineSession is a session of a person who is logged in.
type OnlineSession struct {
	SID    int
	PID    int
	Person int
	UserID string
}

type SessionDetail struct {
	SID          int
	PID          int
	Person       int
	UserID       string
	FriendTotal  int
	FriendOnline []uint32
}

type Community struct {
	BBSBoardID int
	Name       string
	BBSAttr    uint32
}
