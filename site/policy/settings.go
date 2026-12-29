// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package policy

import (
	"bof-site/siteconst"
	"bof/siteapi"
)

// Required role labels for community settings, for UIs to show who may edit
// a read-only field.
const (
	SettingRoleModerator  = "moderator"
	SettingRoleGroupLead  = "group_lead"
	SettingRolePolice     = "police"
	SettingRoleBoardAdmin = "board_admin"
)

// CommunitySetting defines who may change one board setting.
type CommunitySetting = siteconst.CommunitySettingSpec

// SettingPermission tells a client whether the user may edit a setting.
type SettingPermission struct {
	Editable     bool   `json:"editable"`
	RequiredRole string `json:"required_role"`
}

// CommunitySettings is generated from site/include/site_settings.h.
var CommunitySettings = siteconst.CommunitySettings

var communitySettingsByKey = func() map[string]CommunitySetting {
	m := make(map[string]CommunitySetting, len(CommunitySettings))
	for _, s := range CommunitySettings {
		m[s.Key] = s
	}
	return m
}()

func askWithFacts(src Source, p *Person, a siteapi.Ability, t Target, f *Facts) Verdict {
	for {
		v := Can(p, a, t, f)
		if f.wanted == FactNone {
			return v
		}
		f.Set(f.wanted, src.Fact(f.wanted, p, t.Board))
	}
}

func checkSetting(src Source, p *Person, t Target, s CommunitySetting, f *Facts) Verdict {
	if s.AlsoModerate {
		if v := askWithFacts(src, p, siteapi.CanModerateCommunity, t, f); v.OK() {
			return v
		}
	}
	return askWithFacts(src, p, s.Ability, t, f)
}

// CanEditSetting tells whether p may change the named setting of b.
func CanEditSetting(src Source, p *Person, b *Board, key string) Verdict {
	s, ok := communitySettingsByKey[key]
	if !ok {
		return deny(siteapi.DeniedRole, ErrNotAllowed)
	}
	var f Facts
	return checkSetting(src, p, Target{Board: b}, s, &f)
}

// CheckCommunitySettings checks every changed setting key; returns the first
// denied key and its verdict, or ("", allowed) if all pass.
func CheckCommunitySettings(src Source, p *Person, b *Board, keys []string) (string, Verdict) {
	var f Facts
	t := Target{Board: b}
	for _, key := range keys {
		s, ok := communitySettingsByKey[key]
		if !ok {
			return key, deny(siteapi.DeniedRole, ErrNotAllowed)
		}
		if v := checkSetting(src, p, t, s, &f); !v.OK() {
			return key, v
		}
	}
	return "", allowed
}

// CommunitySettingPermissions returns per-field editability for web clients.
func CommunitySettingPermissions(src Source, p *Person, b *Board) map[string]SettingPermission {
	var f Facts
	t := Target{Board: b}
	mod := askWithFacts(src, p, siteapi.CanModerateCommunity, t, &f).OK()
	mgr := askWithFacts(src, p, siteapi.CanManageCommunitySettings, t, &f).OK()
	slow := askWithFacts(src, p, siteapi.CanSetCommunitySlowMode, t, &f).OK()
	adm := askWithFacts(src, p, siteapi.CanAdministerCommunity, t, &f).OK()

	out := make(map[string]SettingPermission, len(CommunitySettings))
	for _, s := range CommunitySettings {
		if !s.WebEditable {
			continue
		}
		var ok bool
		switch s.Ability {
		case siteapi.CanModerateCommunity:
			ok = mod
		case siteapi.CanManageCommunitySettings:
			ok = mgr || (s.AlsoModerate && mod)
		case siteapi.CanSetCommunitySlowMode:
			ok = slow
		case siteapi.CanAdministerCommunity:
			ok = adm
		}
		out[s.Key] = SettingPermission{Editable: ok, RequiredRole: s.RequiredRole}
	}
	return out
}
