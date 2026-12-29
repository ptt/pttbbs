// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// The online conversion of posts hidden before dbe073bd7
// (storage.ConvertHiddenPosts), run in the background by nest.ctl
// convert-hidden.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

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

// handleConvertHidden: BBS_CONVERT_HIDDEN_POSTS <start|stop|status>
// [dry_run:0|1 | from]. status replies
// OK <state> <dry_run> <scanned> <hidden> <converted> <skipped> <failed>
// <started> <finished> <listed> <errors>, then the listed posts from index
// from (id, community, post_file, hider, title; tab separated), then the
// errors, a line each.
func (s *Server) handleConvertHidden(conn net.Conn, parts []string) {
	if len(parts) < 2 {
		conn.Write([]byte("ERR invalid arguments for BBS_CONVERT_HIDDEN_POSTS\n"))
		return
	}
	c := &s.hiddenConv
	switch strings.ToLower(parts[1]) {
	case "start":
		dry := len(parts) >= 3 && parts[2] == "1"
		if err := s.startConvertHidden(dry); err != nil {
			conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
			return
		}
		conn.Write([]byte("OK\n"))
	case "stop":
		c.mu.Lock()
		if c.state == "running" {
			c.state = "stopping"
			c.cancel()
		}
		state := c.state
		c.mu.Unlock()
		conn.Write([]byte(fmt.Sprintf("OK %s\n", orDash(state))))
	case "status":
		from := 0
		if len(parts) >= 3 {
			from, _ = strconv.Atoi(parts[2])
		}
		conn.Write(c.status(from))
	default:
		conn.Write([]byte("ERR invalid arguments for BBS_CONVERT_HIDDEN_POSTS\n"))
	}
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

func (c *hiddenConversion) status(from int) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	clean := strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace
	var buf bytes.Buffer
	t := c.total
	nerr := len(c.errors)
	if c.lastError != "" {
		nerr++
	}
	fmt.Fprintf(&buf, "OK %s %d %d %d %d %d %d %d %d %d %d\n", orDash(c.state), boolInt(c.dryRun),
		t.Scanned, t.Hidden, t.Converted, t.Skipped, t.Failed, c.started, c.finished,
		len(c.posts), nerr)
	for _, p := range c.posts[min(max(from, 0), len(c.posts)):] {
		fmt.Fprintf(&buf, "%d\t%s\t%s\t%s\t%s\n", p.ID, clean(p.Community), clean(p.PostFile),
			orDash(clean(p.Hider)), clean(p.Title))
	}
	for _, e := range c.errors {
		buf.WriteString(clean(e) + "\n")
	}
	if c.lastError != "" {
		buf.WriteString(clean(c.lastError) + "\n")
	}
	return buf.Bytes()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
