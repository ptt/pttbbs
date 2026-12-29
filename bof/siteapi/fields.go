// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package siteapi

// Field is a long text of a community, post tag, or the site, not read with
// bof_community_t. The site decides where each lives; what it does not keep
// goes to stash.svc. Its name never changes; identity is (scope, name).
// Those of C are the same (BOF_FIELDS in bof_site.h); a test compares them.
type Field string

const (
	CommunitySidebar          Field = "sidebar"
	CommunitySubmitText       Field = "submit_text"
	CommunityPostTags         Field = "post_tags"
	PostTagTopicTemplate      Field = "topic_template"
	CommunityAllowedUsers     Field = "allowed_users"
	CommunityPollAllowedUsers Field = "poll_allowed_users"
	CommunityBBSModlogText    Field = "bbs_modlog_text"
	SiteRegistrationMode      Field = "registration_mode"
	SiteReservedUsernames     Field = "reserved_usernames"
)

// Scope is what a field is kept for: the root of it in stash.svc.
type Scope string

const (
	ScopeSite      Scope = "site"
	ScopeCommunity Scope = "community"
	ScopePostTag   Scope = "post_tag"
)

// FieldKey identifies a field by its scope and name.
type FieldKey struct {
	Scope Scope
	Field Field
}

// FieldType is what the text of a field is.
type FieldType string

const (
	FieldText  FieldType = "text"
	FieldList  FieldType = "list"  // one in a line
	FieldUsers FieldType = "users" // a list of accounts
)

// Fields has all of them, in the order of C.
var Fields = []struct {
	Name  Field
	Scope Scope
	Type  FieldType
}{
	{CommunitySidebar, ScopeCommunity, FieldText},
	{CommunitySubmitText, ScopeCommunity, FieldText},
	{CommunityPostTags, ScopeCommunity, FieldList},
	{PostTagTopicTemplate, ScopePostTag, FieldText},
	{CommunityAllowedUsers, ScopeCommunity, FieldUsers},
	{CommunityPollAllowedUsers, ScopeCommunity, FieldUsers},
	{CommunityBBSModlogText, ScopeCommunity, FieldText},
	{SiteRegistrationMode, ScopeSite, FieldText},
	{SiteReservedUsernames, ScopeSite, FieldList},
}

// TypeIn is the type of f in scope, or "" if it is not defined there.
func (f Field) TypeIn(scope Scope) FieldType {
	for _, c := range Fields {
		if c.Name == f && c.Scope == scope {
			return c.Type
		}
	}
	return ""
}
