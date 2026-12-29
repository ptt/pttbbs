// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"net"
	"testing"
	"time"

	"bof/lib/svcmsg"
)

func TestWatchReceivesInvalidate(t *testing.T) {
	s := &Server{stop: make(chan struct{})}
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.handleWatch(c1)
	}()

	r := bufio.NewReader(c2)
	head, _, err := svcmsg.Read(r, 100)
	if err != nil || head != "OK" {
		t.Fatalf("ack = %q %v", head, err)
	}

	s.notifyAuthChanged(42, "password")
	_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
	head, m, err := svcmsg.Read(r, 100)
	if err != nil || head != "INVALIDATE" || m.Text("person_id") != "42" || m.Text("reason") != "password" {
		t.Fatalf("event = %q %q %v", head, m, err)
	}

	close(s.stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handleWatch did not stop")
	}
}
