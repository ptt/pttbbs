// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// WATCH keeps a connection open and pushes INVALIDATE messages whenever
// an account's password, permissions, role, 2FA, or sessions change, so web
// gateways can drop their auth cache immediately even for mbbsd changes.

import (
	"net"
	"time"

	"bof/lib/svcmsg"
)

const watchBufSize = 256

func (s *Server) notifyAuthChanged(id uint32, reason string) {
	var m svcmsg.Msg
	m.AddInt("person_id", int64(id))
	m.Add("reason", reason)
	msg := svcmsg.Encode("INVALIDATE", m)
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
	ch := make(chan []byte, watchBufSize)
	s.watchMu.Lock()
	if s.watchers == nil {
		s.watchers = map[chan []byte]struct{}{}
	}
	s.watchers[ch] = struct{}{}
	s.watchMu.Unlock()
	defer func() {
		s.watchMu.Lock()
		delete(s.watchers, ch)
		s.watchMu.Unlock()
	}()

	// Acknowledge so clients know the stream is active.
	if _, err := conn.Write(svcmsg.Encode("OK", nil)); err != nil {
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
			if _, err := conn.Write(msg); err != nil {
				return
			}
		}
	}
}
