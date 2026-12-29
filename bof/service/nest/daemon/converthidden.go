// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// The online conversion of posts hidden before dbe073bd7
// (storage.ConvertHiddenPosts), run in the background by nest.ctl
// convert-hidden.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

// maxHiddenListed caps the posts (and errors) a run keeps for status.
const maxHiddenListed = 100000

type hiddenConversion struct {
	mu        sync.Mutex
	state     string // "", running, stopping, stopped, done, failed
	dryRun    bool
	cancel    context.CancelFunc
	started   int64
	finished  int64
	total     storage.ConvertHiddenStep // sums; Engine is the current one
	posts     []storage.HiddenPostInfo
	errors    []string
	lastError string
}

// convertHidden starts the conversion (do: start, dry to only list them),
// stops it, or gives its status, with the posts found from the index from.
func (s *Server) convertHidden(q *request) (svcmsg.Msg, error) {
	c := &s.hiddenConv
	dry, from := q.Bool("dry"), int(q.Int("from"))
	if err := q.Err(); err != nil {
		return nil, err
	}
	switch q.Text("do") {
	case "start":
		return done(s.startConvertHidden(dry))
	case "stop":
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.state == "running" {
			c.state = "stopping"
			c.cancel()
		}
		return fields(nil, "state", c.state)
	case "status":
		return c.status(from), nil
	}
	return nil, invalid("do")
}

func (s *Server) startConvertHidden(dry bool) error {
	c := &s.hiddenConv
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == "running" || c.state == "stopping" {
		return fmt.Errorf("already %s", c.state)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	c.state, c.dryRun, c.cancel = "running", dry, cancel
	c.started, c.finished = time.Now().Unix(), 0
	c.total, c.posts, c.errors, c.lastError = storage.ConvertHiddenStep{}, nil, nil, ""
	log.Printf("[nest.svc] convert-hidden started (dry run: %v)", dry)
	s.handlers.Add(1) // Stop waits for it before closing the storage.
	go func() {
		defer s.handlers.Done()
		defer cancel()
		err := s.storage.ConvertHiddenPosts(ctx, dry, c.add)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.finished = time.Now().Unix()
		switch {
		case err == nil:
			c.state = "done"
		case errors.Is(err, context.Canceled):
			c.state = "stopped"
		default:
			c.state, c.lastError = "failed", err.Error()
		}
		t := c.total
		log.Printf("[nest.svc] convert-hidden %s: scanned %d, hidden %d, converted %d, skipped %d, failed %d (dry run: %v) %s",
			c.state, t.Scanned, t.Hidden, t.Converted, t.Skipped, t.Failed, dry, c.lastError)
	}()
	return nil
}

func (c *hiddenConversion) add(st storage.ConvertHiddenStep) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &c.total
	t.Engine = st.Engine
	t.Scanned += st.Scanned
	t.Hidden += st.Hidden
	t.Converted += st.Converted
	t.Skipped += st.Skipped
	t.Failed += st.Failed
	for _, p := range st.Posts {
		if len(c.posts) < maxHiddenListed {
			c.posts = append(c.posts, p)
		}
	}
	for _, e := range st.Errors {
		log.Printf("[nest.svc] convert-hidden: %s", e)
		if len(c.errors) < maxHiddenListed {
			c.errors = append(c.errors, e)
		}
	}
}

func (c *hiddenConversion) status(from int) svcmsg.Msg {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.total
	m := svcmsg.Fields("state", c.state, "dry", c.dryRun, "scanned", t.Scanned, "hidden", t.Hidden,
		"converted", t.Converted, "skipped", t.Skipped, "failed", t.Failed,
		"started_at", c.started, "finished_at", c.finished, "problem", c.errors)
	if c.lastError != "" {
		m.Add("problem", c.lastError)
	}
	for _, p := range c.posts[min(max(from, 0), len(c.posts)):] {
		wire.Add(&m, protocol.HiddenPost{ID: p.ID, Community: p.Community, File: p.PostFile, Hider: p.Hider, Name: p.Title})
	}
	return m
}
