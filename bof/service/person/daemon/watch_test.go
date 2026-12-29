// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"net"
	"testing"
	"time"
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
	line, err := r.ReadString('\n')
	if err != nil || line != "OK 0\n" {
		t.Fatalf("ack = %q %v", line, err)
	}

	s.notifyAuthChanged(42, "password")
	_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err = r.ReadString('\n')
	if err != nil || line != "INVALIDATE 42 password\n" {
		t.Fatalf("event = %q %v", line, err)
	}

	close(s.stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handleWatch did not stop")
	}
}
