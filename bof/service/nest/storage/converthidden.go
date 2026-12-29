// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Posts hidden before dbe073bd7 kept their text (Hidden alone).
// ConvertHiddenPosts converts them online as hiding them again does: the
// text becomes the last revision, credited to whoever the modlog says hid
// it, and the body the placeholder. It walks meta.sqlite3 by ID (metadata
// only) and reads the records of hidden posts alone; each engine keeps its
// cursor in history.pebble (older nest.svc ignores M: keys), so a stopped
// run resumes. A finished one starts over when run again.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/pebble"

	"bof/service/nest/model"
)

// convertHiddenKey is "<last post ID scanned> <done 0|1>".
var convertHiddenKey = []byte("M:convert-hidden")

// convertHiddenBatch is how many rows of meta.sqlite3 a step reads.
var convertHiddenBatch = 10000

// convertHiddenPause lets the commands of users run between steps.
var convertHiddenPause = 5 * time.Millisecond

// HiddenPostInfo is a post hidden the old way.
type HiddenPostInfo struct {
	ID        uint64
	Community string
	PostFile  string
	Title     string
	Hider     string // who the modlog says hid it ("" if unknown)
}

// ConvertHiddenStep is what a step of ConvertHiddenPosts did.
type ConvertHiddenStep struct {
	Engine    int
	Scanned   int // rows of meta.sqlite3
	Hidden    int
	Converted int // hidden the old way: converted (or found, in a dry run)
	Skipped   int // in a locked community: run again later
	Failed    int
	Posts     []HiddenPostInfo // the converted (or found) ones
	Errors    []string
	Done      bool // the engine has no more
}

// ConvertHiddenPosts converts the posts hidden the old way of every
// engine, calling step after each batch, until done or ctx ends. A dry run
// changes nothing and starts from the first post.
func (e *Engine) ConvertHiddenPosts(ctx context.Context, dryRun bool, step func(ConvertHiddenStep)) error {
	return convertHiddenAll(ctx, e.allEngines(), dryRun, step)
}

func (s *ShardedEngine) ConvertHiddenPosts(ctx context.Context, dryRun bool, step func(ConvertHiddenStep)) error {
	return convertHiddenAll(ctx, s.allEngines(), dryRun, step)
}

func convertHiddenAll(ctx context.Context, engines []*Engine, dryRun bool, step func(ConvertHiddenStep)) error {
	for i, e := range engines {
		if err := e.convertHidden(ctx, i, dryRun, step); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) hiddenCursor() (after uint64, done bool) {
	v, closer, err := e.historyDB.Get(convertHiddenKey)
	if err != nil {
		return 0, false
	}
	defer closer.Close()
	f := strings.Fields(string(v))
	if len(f) >= 1 {
		after, _ = strconv.ParseUint(f[0], 10, 64)
	}
	return after, len(f) >= 2 && f[1] == "1"
}

func (e *Engine) convertHidden(ctx context.Context, idx int, dryRun bool, step func(ConvertHiddenStep)) error {
	var after uint64
	if !dryRun {
		if a, done := e.hiddenCursor(); !done {
			after = a
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ids, hidden, err := e.hiddenBatch(after)
		if err != nil {
			return fmt.Errorf("convert hidden posts: %w", err)
		}
		st := ConvertHiddenStep{Engine: idx, Scanned: len(ids), Hidden: len(hidden),
			Done: len(ids) < convertHiddenBatch}
		for _, id := range hidden {
			info, res, err := e.convertHiddenPost(id, dryRun)
			switch {
			case err != nil:
				st.Failed++
				st.Errors = append(st.Errors, fmt.Sprintf("post %d: %v", id, err))
			case res == hiddenSkipped:
				st.Skipped++
			case res == hiddenConverted:
				st.Converted++
				st.Posts = append(st.Posts, info)
			}
		}
		if len(ids) > 0 {
			after = ids[len(ids)-1]
		}
		if !dryRun {
			v := fmt.Sprintf("%d %d", after, boolToInt(st.Done))
			if err := e.historyDB.Set(convertHiddenKey, []byte(v), pebble.Sync); err != nil {
				return fmt.Errorf("convert hidden posts: %w", err)
			}
		}
		step(st)
		if st.Done {
			return nil
		}
		time.Sleep(convertHiddenPause)
	}
}

// hiddenBatch returns the IDs of the next rows after ID after, and those
// of them that are hidden.
func (e *Engine) hiddenBatch(after uint64) (ids, hidden []uint64, err error) {
	rows, err := e.metaDB.Query(`SELECT id, locked FROM posts WHERE id > ? ORDER BY id LIMIT ?`,
		after, convertHiddenBatch)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uint64
		var locked bool
		if err := rows.Scan(&id, &locked); err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		if locked {
			hidden = append(hidden, id)
		}
	}
	return ids, hidden, rows.Err()
}

const (
	hiddenNone = iota // not hidden the old way
	hiddenConverted
	hiddenSkipped
)

// convertHiddenPost converts post id if it is hidden the old way, under
// the locks of HidePost.
func (e *Engine) convertHiddenPost(id uint64, dryRun bool) (HiddenPostInfo, int, error) {
	e.hideMu.Lock()
	defer e.hideMu.Unlock()
	p, err := e.GetPost(id)
	if errors.Is(err, pebble.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
		return HiddenPostInfo{}, hiddenNone, nil // purged meanwhile
	}
	if err != nil {
		return HiddenPostInfo{}, hiddenNone, err
	}
	// The placeholder, or that of the site that an import kept.
	if !p.Hidden || model.IsHiddenPostText(p.Content) || p.Content == hiddenPostText(p.Content) {
		return HiddenPostInfo{}, hiddenNone, nil
	}
	// As HIDE_POST is refused there (restore-community runs).
	if e.reg != nil {
		if _, locked := e.reg.Locked(p.CommunityID); locked {
			return HiddenPostInfo{}, hiddenSkipped, nil
		}
	}
	name, pid := e.lastHider(p)
	info := HiddenPostInfo{ID: p.ID, Community: p.Community, PostFile: p.PostFile, Title: p.Title, Hider: name}
	if dryRun {
		return info, hiddenConverted, nil
	}
	if err := e.hidePost(p, true, false, name, pid); err != nil {
		return info, hiddenNone, err
	}
	return info, hiddenConverted, nil
}
