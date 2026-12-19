// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestHasMX(t *testing.T) {
	calls := map[string]int{}
	now := time.Unix(1800000000, 0)
	c := &MXChecker{Now: func() time.Time { return now }, Lookup: func(_ context.Context, d string) ([]*net.MX, error) {
		calls[d]++
		switch d {
		case "mail.example":
			return []*net.MX{{Host: "mx.mail.example.", Pref: 10}}, nil
		case "null.example":
			return []*net.MX{{Host: ".", Pref: 0}}, nil
		case "flaky.example":
			return nil, errors.New("i/o timeout")
		}
		return nil, &net.DNSError{Err: "no such host", Name: d, IsNotFound: true}
	}}
	for e, want := range map[string]bool{"a@mail.example": true, "a@Mail.Example.": true,
		"a@null.example": false, "a@gone.example": false, "a@flaky.example": true} {
		if got := c.HasMX(e); got != want {
			t.Errorf("%s: %v", e, got)
		}
	}
	c.HasMX("b@gone.example")
	c.HasMX("b@flaky.example")
	if calls["mail.example"] != 1 || calls["gone.example"] != 1 || calls["flaky.example"] != 2 {
		t.Fatalf("not kept as it should: %v", calls)
	}
	now = now.Add(11 * time.Minute) // a domain without MX is looked up again
	c.HasMX("c@gone.example")
	c.HasMX("c@mail.example")
	if calls["gone.example"] != 2 || calls["mail.example"] != 1 {
		t.Fatalf("expiry: %v", calls)
	}
}

func TestSendNoMX(t *testing.T) {
	s, out, _ := testServer()
	s.MX = func(e string) bool { return e != "a@nomx.example" }
	if _, err := s.Send("register", 1, "", "a@nomx.example"); !errors.Is(err, ErrNoMX) {
		t.Fatal(err)
	}
	if _, err := s.Send("register", 1, "", "a@real.example"); err != nil {
		t.Fatal(err)
	}
	if len(*out) != 1 {
		t.Fatalf("mailed %d", len(*out))
	}
}
