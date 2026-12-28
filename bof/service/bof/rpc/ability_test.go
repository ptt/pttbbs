// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"errors"
	"reflect"
	"testing"

	"bof/service/bof/flow"
	"bof/siteapi"
)

type fakeRules struct {
	asked []siteapi.Ability
	of    flow.AbilityTarget
}

func (r *fakeRules) Check(a flow.Actor, abilities []siteapi.Ability, of flow.AbilityTarget) ([]flow.Verdict, error) {
	if a.Name != "abc" {
		return nil, errors.New("couldnt_find_person")
	}
	r.asked, r.of = abilities, of
	out := make([]flow.Verdict, len(abilities))
	out[0] = flow.Verdict{Error: "bbs_not_allowed", Why: siteapi.DeniedLevel}
	return out, nil
}

func (r *fakeRules) CommunityAccess(flow.Actor) ([]byte, bool, error) {
	return []byte{1, 0, 10}, true, nil
}

func TestAbilities(t *testing.T) {
	sock, s := start(t)
	rules := &fakeRules{}
	s.Flows.Rules = rules
	const check = "BBS_CHECK_ABILITIES"
	for req, want := range map[string]string{
		msg(check, "user", "abc", "ability", "create_post"):               msg("OK", "error", "bbs_not_allowed", "why", "level"),
		msg(check, "user", "abc", "ability", "a", "ability", "b"):         msg("OK", "error", "bbs_not_allowed", "why", "level", "error", "", "why", ""),
		msg(check, "user", "xyz", "ability", "a"):                         msg("ERR", "error", "couldnt_find_person"),
		msg(check, "user", "abc"):                                         msg("ERR", "error", "invalid_body_field", "message", "ability"),
		msg(check, "user", "abc", "ability", "a", "bbs_board_id", "nope"): msg("ERR", "error", "invalid_body_field", "message", "bbs_board_id"),
		msg("BBS_GET_COMMUNITY_ACCESS", "user", "abc"):                    msg("OK", "access", "\x01\x00\n", "complete", "1"),
	} {
		if out := ask(t, sock, req); out != want {
			t.Errorf("%q: %q, want %q", req, out, want)
		}
	}
	ask(t, sock, msg(check, "user", "abc", "ability", "delete_post", "bbs_board_id", "5", "creator_name", "me",
		"published_at", "4102444800", "locked", "1", "person_name", "other"))
	want := flow.AbilityTarget{BoardID: 5, Person: "other", Post: &flow.AbilityPost{Creator: "me", MadeAt: 4102444800, Locked: true}}
	if !reflect.DeepEqual(rules.of, want) || len(rules.asked) != 1 || rules.asked[0] != siteapi.CanDeletePost {
		t.Errorf("asked %v of %+v", rules.asked, rules.of)
	}
}
