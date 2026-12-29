// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"bof/lib/svcmsg"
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

// convertPersons runs the conversion of the persons kept before person IDs in
// the background, from where it stopped (do: start; seconds > 0 ends it then,
// to measure or spread it), or ends it after the current batch (stop). It
// gives the status.
func (s *Server) convertPersons(q *request) (svcmsg.Msg, error) {
	c := &s.conv
	batch, pause, seconds := int(q.Int("batch")), q.Int("pause_ms"), q.Int("seconds")
	if err := q.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	switch q.Text("do") {
	case "start":
		if c.running {
			break
		}
		o := storage.ConvertOptions{Batch: batch, Pause: time.Duration(pause) * time.Millisecond,
			Progress: func(st storage.ConvertStatus) {
				c.mu.Lock()
				c.status = st
				c.mu.Unlock()
			}}
		var ctx context.Context
		var cancel context.CancelFunc
		if seconds > 0 {
			ctx, cancel = context.WithTimeout(s.ctx, time.Duration(seconds)*time.Second)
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
		return nil, invalid("do")
	}
	text := describeConvert(c.status, c.err)
	if c.running {
		text = "running: " + text
	}
	c.mu.Unlock()
	return fields(nil, "text", text)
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
