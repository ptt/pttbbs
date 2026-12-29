// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Repairing the text of posts and comments (nest.ctl repair): an operator's
// fix run over every body (and comment) of some communities or all, as
// admins overwrite content (nest.ctl overwrite-content): no revision, edit
// mark nor modlog, and the modified times stay; the files mbbsd reads are
// rendered again. Lemmy, Reddit and Discourse have no such bulk tool: PTT
// specific. Each text is written only if it is still as read (an edit in
// between wins).

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cockroachdb/pebble"

	"bof/service/nest/model"
)

// RepairOptions control Repair.
type RepairOptions struct {
	Communities []string // nil: all
	Comments    bool     // the comments too
	DryRun      bool     // only count
	// Fix returns text fixed and whether it changed.
	Fix      func(text string) (string, bool, error)
	Progress func(string)
}

// RepairStats tells what Repair found and did.
type RepairStats struct {
	Posts, PostsFixed       uint64
	Comments, CommentsFixed uint64
	Skipped                 uint64 // changed meanwhile, left as they were
}

func (s RepairStats) String() string {
	return fmt.Sprintf("posts=%d fixed=%d comments=%d fixed=%d skipped=%d",
		s.Posts, s.PostsFixed, s.Comments, s.CommentsFixed, s.Skipped)
}

func (s *RepairStats) add(o RepairStats) {
	s.Posts += o.Posts
	s.PostsFixed += o.PostsFixed
	s.Comments += o.Comments
	s.CommentsFixed += o.CommentsFixed
	s.Skipped += o.Skipped
}

// Repair runs o.Fix over the posts (and comments) of this engine.
func (e *Engine) Repair(o RepairOptions) (RepairStats, error) {
	var st RepairStats
	say := func(format string, args ...any) {
		if o.Progress != nil {
			o.Progress(fmt.Sprintf(format, args...))
		}
	}
	where, args := "", []any{}
	if o.Communities != nil {
		var ids []string
		for _, name := range o.Communities {
			if cid, ok := e.reg.Lookup(name); ok {
				ids = append(ids, "?")
				args = append(args, cid)
			}
		}
		if len(ids) == 0 {
			return st, nil
		}
		where = " AND community_id IN (" + strings.Join(ids, ",") + ")"
	}
	start := time.Now()
	var last uint64
	for {
		rows, err := e.metaDB.Query("SELECT id FROM posts WHERE id > ?"+where+" ORDER BY id LIMIT 10000", append([]any{last}, args...)...)
		if err != nil {
			return st, err
		}
		var ids []uint64
		for rows.Next() {
			var id uint64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return st, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return st, err
		}
		if len(ids) == 0 {
			break
		}
		for _, id := range ids {
			if err := e.repairPost(id, o, &st); err != nil {
				return st, fmt.Errorf("post %d: %w", id, err)
			}
		}
		last = ids[len(ids)-1]
		say("%d posts (%s, %v)", st.Posts, st, time.Since(start).Round(time.Second))
	}
	return st, nil
}

// repairPost fixes the body and the comments of post id.
func (e *Engine) repairPost(id uint64, o RepairOptions, st *RepairStats) error {
	key := model.EncodePostKey(id)
	body, err := e.get(e.postsDB, key)
	if err != nil || body == nil {
		return err
	}
	st.Posts++
	render := false
	if fixed, ok, err := o.Fix(string(body)); err != nil {
		return err
	} else if ok && fixed != string(body) {
		st.PostsFixed++
		if !o.DryRun {
			wrote, err := e.setIf(e.postsDB, key, body, []byte(fixed))
			if err != nil {
				return err
			}
			if wrote {
				render = true
			} else {
				st.Skipped++
			}
		}
	}
	if o.Comments {
		var keys, vals [][]byte
		p := model.EncodeCommentPrefix(id)
		it, err := e.commentsDB.NewIter(&pebble.IterOptions{LowerBound: p, UpperBound: append(append([]byte{}, p...), 0xff, 0xff, 0xff, 0xff, 0xff)})
		if err != nil {
			return err
		}
		for it.First(); it.Valid(); it.Next() {
			if len(it.Key()) == 13 {
				keys = append(keys, bytes.Clone(it.Key()))
				vals = append(vals, bytes.Clone(it.Value()))
			}
		}
		if err := it.Close(); err != nil {
			return err
		}
		for i, k := range keys {
			_, seq, err := model.DecodeCommentKey(k)
			if err != nil {
				return err
			}
			c, err := model.DecodeRFC822Comment(id, seq, vals[i])
			if err != nil {
				return err
			}
			st.Comments++
			fixed, ok, err := o.Fix(c.Content)
			if err != nil {
				return err
			}
			if !ok || fixed == c.Content {
				continue
			}
			st.CommentsFixed++
			if o.DryRun {
				continue
			}
			c.Content = fixed // ModifiedAt stays
			wrote, err := e.setIf(e.commentsDB, k, vals[i], model.EncodeRFC822Comment(c))
			if err != nil {
				return err
			}
			if wrote {
				render = true
			} else {
				st.Skipped++
			}
		}
		if render {
			e.forgetCommentLines(id)
		}
	}
	if render {
		p, err := e.GetPost(id)
		if err != nil {
			return err
		}
		if p != nil {
			_ = e.RenderAndSave(p)
		}
	}
	return nil
}

func (e *Engine) get(db *pebble.DB, key []byte) ([]byte, error) {
	v, closer, err := db.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	return bytes.Clone(v), nil
}

// setIf writes v to key if it is still old.
func (e *Engine) setIf(db *pebble.DB, key, old, v []byte) (bool, error) {
	e.repairMu.Lock()
	defer e.repairMu.Unlock()
	cur, err := e.get(db, key)
	if err != nil || !bytes.Equal(cur, old) {
		return false, err
	}
	return true, db.Set(key, v, pebble.NoSync)
}

// Repair runs o.Fix over the posts (and comments) of every engine.
func (s *ShardedEngine) Repair(o RepairOptions) (RepairStats, error) {
	var total RepairStats
	for i, e := range s.engines {
		st, err := e.Repair(o)
		total.add(st)
		if err != nil {
			return total, fmt.Errorf("engine %d: %w", i, err)
		}
	}
	return total, nil
}
