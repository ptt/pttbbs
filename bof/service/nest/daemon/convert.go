// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"fmt"
	"log"
	"net"
	"strconv"
	"sync"
	"time"

	"bof/service/nest/storage"
)

// converter runs storage.ConvertPersons in the background (one at a time).
type converter struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	running bool
	status  storage.ConvertStatus
	err     error
	ended   time.Time
}

// CONVERT_PERSONS start [batch [pause_ms [seconds]]] | stop | status
//
// start runs the conversion of the persons kept before person IDs in the
// background, from where it stopped (seconds > 0 ends it then, to measure
// or spread it); stop ends it after the current batch. Each replies OK <n>
// and the status in n bytes.
func (s *Server) handleConvertPersons(conn net.Conn, parts []string) {
	c := &s.conv
	if len(parts) < 2 {
		conn.Write([]byte("ERR usage: CONVERT_PERSONS start [batch [pause_ms [seconds]]] | stop | status\n"))
		return
	}
	num := func(i int) int {
		if i < len(parts) {
			n, _ := strconv.Atoi(parts[i])
			return n
		}
		return 0
	}
	c.mu.Lock()
	switch parts[1] {
	case "start":
		if c.running {
			break
		}
		o := storage.ConvertOptions{Batch: num(2), Pause: time.Duration(num(3)) * time.Millisecond,
			Progress: func(st storage.ConvertStatus) {
				c.mu.Lock()
				c.status = st
				c.mu.Unlock()
			}}
		var ctx context.Context
		var cancel context.CancelFunc
		if sec := num(4); sec > 0 {
			ctx, cancel = context.WithTimeout(s.ctx, time.Duration(sec)*time.Second)
		} else {
			ctx, cancel = context.WithCancel(s.ctx)
		}
		c.cancel, c.running, c.err = cancel, true, nil
		c.status = storage.ConvertStatus{Started: time.Now()}
		go func() {
			st, err := s.storage.ConvertPersons(ctx, o)
			cancel()
			c.mu.Lock()
			c.status, c.running, c.ended = st, false, time.Now()
			if err != nil && err != context.Canceled && err != context.DeadlineExceeded {
				c.err = err
			}
			c.mu.Unlock()
			log.Printf("[nest.svc] convert persons: %s", describeConvert(st, err))
		}()
	case "stop":
		if c.cancel != nil {
			c.cancel()
		}
	case "status":
	default:
		c.mu.Unlock()
		conn.Write([]byte("ERR usage: CONVERT_PERSONS start [batch [pause_ms [seconds]]] | stop | status\n"))
		return
	}
	text := describeConvert(c.status, c.err)
	if c.running {
		text = "running: " + text
	}
	c.mu.Unlock()
	conn.Write([]byte(fmt.Sprintf("OK %d\n%s\n", len(text)+1, text)))
}

func describeConvert(st storage.ConvertStatus, err error) string {
	if st.Done {
		return "done"
	}
	s := fmt.Sprintf("engine %d phase %s: scanned %d, changed %d", st.Engine, st.Phase, st.Scanned, st.Changed)
	if !st.Started.IsZero() {
		if sec := time.Since(st.Started).Seconds(); sec > 0 {
			s += fmt.Sprintf(" in %.0fs (%.0f/s)", sec, float64(st.Scanned)/sec)
		}
	}
	if err != nil {
		s += ": " + err.Error()
	}
	return s
}
