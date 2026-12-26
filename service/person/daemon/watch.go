// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// WATCH keeps a connection open and pushes auth invalidation events whenever
// an account's password, permissions, role, 2FA, or sessions change, so web
// gateways can drop their auth cache immediately even for mbbsd changes.

import (
	"fmt"
	"net"
	"time"
)

const watchBufSize = 256

func (s *Server) notifyAuthChanged(id uint32, reason string) {
	msg := fmt.Sprintf("INVALIDATE %d %s\n", id, reason)
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	for ch := range s.watchers {
		select {
		case ch <- msg:
		default:
			// Slow watcher: close it so it reconnects fresh.
			delete(s.watchers, ch)
			close(ch)
		}
	}
}

func (s *Server) handleWatch(conn net.Conn) {
	_ = conn.SetDeadline(time.Time{})
	ch := make(chan string, watchBufSize)
	s.watchMu.Lock()
	if s.watchers == nil {
		s.watchers = map[chan string]struct{}{}
	}
	s.watchers[ch] = struct{}{}
	s.watchMu.Unlock()
	defer func() {
		s.watchMu.Lock()
		delete(s.watchers, ch)
		s.watchMu.Unlock()
	}()

	// Acknowledge so clients know the stream is active.
	if _, err := conn.Write([]byte("OK 0\n")); err != nil {
		return
	}
	for {
		select {
		case <-s.stop:
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(ioTimeout))
			if _, err := conn.Write([]byte(msg)); err != nil {
				return
			}
		}
	}
}
