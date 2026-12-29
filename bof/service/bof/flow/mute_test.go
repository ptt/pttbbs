// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"strings"
	"testing"
)

func (b *bbs) MutedUntil(_, _ string) (int64, error) { return b.muted, nil }
func (b *bbs) SetMuted(_ Actor, _, _ string, until int64, _ string, r ModRecord) error {
	b.log = append(b.log, "set")
	b.muted, b.record = until, r
	return nil
}
func (b *bbs) NoteMuted(_, line string) error {
	b.log = append(b.log, "note")
	b.list = line
	return nil
}
func (b *bbs) Notify(_, title, body string) error {
	b.log = append(b.log, "notify")
	b.title, b.body = title, body
	if b.undoFail {
		return errors.New("full")
	}
	return nil
}

func TestMute(t *testing.T) {
	f, b, _ := setup()
	mod := Actor{Name: "mod"}
	m, err := f.Mute(mod, "Test", "abc", 3, "r\n\x1b[31m")
	if err != nil || !m.Notified || m.Until != b.muted || m.Until < now()+3*86400-2 {
		t.Errorf("%+v %v", m, err)
	}
	if strings.Join(b.log, " ") != "set note notify" || b.record.Action != "暫停發言: abc 3天" ||
		!strings.Contains(b.body, "原因: r [31m\n") || strings.Contains(b.body, "mod") {
		t.Errorf("%v %+v %q", b.log, b.record, b.body)
	}
	b.log = nil
	if _, err := f.Mute(mod, "Test", "abc", 3, "r"); err == nil || err.Error() != "bbs_already_muted" || b.log != nil {
		t.Errorf("again: %v %v", err, b.log)
	}
	b.undoFail = true // it cannot be told, but it is done
	if m, err := f.Unmute(mod, "Test", "abc", "r"); err != nil || m.Notified || b.muted != 0 || b.record.Action != "開放發言: abc 原剩3天" {
		t.Errorf("%+v %v %+v", m, err, b.record)
	}
	b.log = nil
	for name, err := range map[string]error{
		"not muted":    second(f.Unmute(mod, "Test", "abc", "r")),
		"no reason":    second(f.Mute(mod, "Test", "abc", 3, " ")),
		"no days":      second(f.Mute(mod, "Test", "abc", 0, "r")),
		"many days":    second(f.Mute(mod, "Test", "abc", maxMuteDays+1, "r")),
		"nobody":       second(f.Mute(mod, "Test", "nobody", 3, "r")),
		"by abc":       second(f.Mute(Actor{Name: "abc"}, "Test", "mod", 3, "r")),
		"unmute by it": second(f.Unmute(Actor{Name: "abc"}, "Test", "abc", "r")),
	} {
		if err == nil || b.log != nil {
			t.Errorf("%s: %v %v", name, err, b.log)
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestDaysLeft(t *testing.T) {
	for left, want := range map[int64]int{1: 1, 86399: 1, 86400: 1, 86401: 2, 3*86400 - 1: 3} {
		if got := daysLeft(1000+left, 1000); got != want {
			t.Errorf("%d: %d, want %d", left, got, want)
		}
	}
}
