// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func (b *bbs) Staff(a Actor, _ string) (Staff, error) {
	if a.Name != "admin" {
		return Staff{}, errors.New("not_an_admin")
	}
	return Staff{"Test", []string{"old"}, "n"}, nil
}
func (b *bbs) SetStaff(_ Actor, _ string, ids []uint64, notes string) error {
	b.log = append(b.log, "set")
	b.staff, b.list = ids, notes
	return nil
}
func (b *bbs) GrantModerator(_ Actor, _, person string) (bool, error) {
	b.log = append(b.log, "grant "+person)
	if person == "locked" {
		return false, errors.New("unknown")
	}
	return person != "old", nil
}
func (b *bbs) ModlogModerators(_ Actor, was, is Staff, reason string) error {
	b.log = append(b.log, "modlog")
	b.changes, b.reason = [2]Staff{was, is}, reason
	return nil
}

func TestSetModerators(t *testing.T) {
	f, b, _ := setup()
	admin, notes := Actor{Name: "admin"}, "新\n的"
	got, err := f.SetModerators(admin, "test", []string{"old", " abc", "locked"}, &notes, "why")
	if err != nil || !reflect.DeepEqual(got, []string{"abc"}) || len(b.staff) != 3 || b.list != "新 的" {
		t.Errorf("%v %v %v %q", got, err, b.staff, b.list)
	}
	if strings.Join(b.log, ",") != "set,modlog,grant old,grant abc,grant locked" ||
		!reflect.DeepEqual(b.changes, [2]Staff{{"Test", []string{"old"}, "n"}, {"Test", []string{"old", "abc", "locked"}, "新 的"}}) || b.reason != "why" {
		t.Errorf("%v %v", b.log, b.changes)
	}
	// The same again: nothing for the modlog, but the permission is seen to.
	b.log = nil
	if _, err := f.SetModerators(admin, "test", []string{"old"}, nil, ""); err != nil || strings.Join(b.log, ",") != "set,grant old" || b.list != "n" {
		t.Errorf("%v %v %q", err, b.log, b.list)
	}
	b.log = nil
	if _, err := f.SetModerators(admin, "test", nil, nil, ""); err != nil || len(b.staff) != 0 || strings.Join(b.log, ",") != "set,modlog" {
		t.Errorf("none: %v %v", err, b.log)
	}
	b.log = nil
	long := "一二三四五六七"
	for name, err := range map[string]error{
		"by a moderator": second(f.SetModerators(Actor{Name: "mod"}, "test", []string{"abc"}, nil, "")),
		"five":           second(f.SetModerators(admin, "test", []string{"a", "b", "c", "d", "e"}, nil, "")),
		"nobody":         second(f.SetModerators(admin, "test", []string{"old", "nobody"}, nil, "")),
		"twice":          second(f.SetModerators(admin, "test", []string{"abc", "abc"}, nil, "")),
		"long notes":     second(f.SetModerators(admin, "test", []string{"abc"}, &long, "")),
	} {
		if err == nil || b.log != nil {
			t.Errorf("%s: %v %v", name, err, b.log)
		}
	}
}
