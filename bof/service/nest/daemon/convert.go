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
		o := storage.ConvertOptions{
			Batch: batch, Pause: time.Duration(pause) * time.Millisecond,
			PersonHadName: s.cfg.PersonHadName,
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
	case "restore":
		if c.running {
			c.mu.Unlock()
			return nil, invalid("upgrade-persons is running; stop it first")
		}
		paths := q.Texts("path")
		if len(paths) == 0 {
			c.mu.Unlock()
			return nil, invalid("path")
		}
		c.mu.Unlock()
		n, err := s.storage.RestoreZeroedPersons(s.ctx, paths)
		if err != nil {
			return nil, err
		}
		return fields(nil, "text", fmt.Sprintf("restored %d zeroed person fields", n))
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

func (s *Server) countPersons(ctx context.Context, q *request, progress func(current, total int)) (svcmsg.Msg, error) {
	var doneTotal, curPhase int64
	var lastPhase string
	rows, err := s.storage.CountPersons(ctx, func(p storage.PersonCountProgress) {
		if p.Scanned == 0 {
			return
		}
		key := fmt.Sprintf("%d:%s", p.Engine, p.Phase)
		if key != lastPhase {
			doneTotal += curPhase
			lastPhase = key
		}
		curPhase = p.Scanned
		if progress != nil {
			progress(int(doneTotal+curPhase), 0)
		}
	})
	if err != nil {
		return nil, err
	}
	var m svcmsg.Msg
	for _, r := range rows {
		m.Add("store", r.Store)
		m.Add("field", r.Field)
		m.AddInt("old_with_fl", r.OldWithFL)
		m.AddInt("old_anon", r.OldAnon)
		m.AddInt("zero", r.Zero)
		m.AddInt("person_id", r.PersonID)
	}
	return m, nil
}

func describeConvert(st storage.ConvertStatus, err error) string {
	if st.Done {
		s := fmt.Sprintf("done (scanned %d, changed %d, zeroed %d)", st.Scanned, st.Changed, st.Zeroed)
		if st.ZeroLog != "" {
			s += " log: " + st.ZeroLog
		}
		return s
	}
	s := fmt.Sprintf("engine %d phase %s: scanned %d, changed %d, zeroed %d", st.Engine, st.Phase, st.Scanned, st.Changed, st.Zeroed)
	if !st.Started.IsZero() {
		if sec := time.Since(st.Started).Seconds(); sec > 0 {
			s += fmt.Sprintf(" in %.0fs (%.0f/s)", sec, float64(st.Scanned)/sec)
		}
	}
	if st.ZeroLog != "" {
		s += " log: " + st.ZeroLog
	}
	if err != nil {
		s += ": " + err.Error()
	}
	return s
}
