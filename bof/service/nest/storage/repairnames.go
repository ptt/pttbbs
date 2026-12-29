// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Repairing creator names that are not UTF-8 (nest.ctl repair-names):
// older BoF sent the owners of system posts (e.g. "[Ptt警察局]") as they
// are in .DIR, Big5 on a Big5 BBS, and nest.svc kept them so. Each name is
// decoded as Big5-UAO (model.ServiceName) in meta.sqlite3 and in the
// records of the Pebble databases, which stay the source of truth: posts
// (found by their row in meta.sqlite3), crossposts and their origins, and,
// with Comments, comments with their author index. The persons registered
// under such names are dropped, to be registered again by their UTF-8
// names. Online and safe to run again: a record is written only if it is
// still as read.

import (
	"bytes"
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/cockroachdb/pebble"

	"bof/service/nest/model"
)

// RepairNamesOptions control RepairNames.
type RepairNamesOptions struct {
	Comments bool // scan every comment too (slow: reads comments.pebble)
	DryRun   bool // only count
	Progress func(string)
	Ctx      context.Context // stops it between batches (nil: never)
}

func (o RepairNamesOptions) stopped() error {
	if o.Ctx == nil {
		return nil
	}
	return o.Ctx.Err()
}

// RepairNamesStats tells what RepairNames found (and fixed, without DryRun).
type RepairNamesStats struct {
	Posts, Crossposts, Origins, Comments, Persons uint64
	Skipped                                       uint64 // changed meanwhile
}

func (s RepairNamesStats) String() string {
	return fmt.Sprintf("posts=%d crossposts=%d origins=%d comments=%d persons=%d skipped=%d",
		s.Posts, s.Crossposts, s.Origins, s.Comments, s.Persons, s.Skipped)
}

func (s *RepairNamesStats) add(o RepairNamesStats) {
	s.Posts += o.Posts
	s.Crossposts += o.Crossposts
	s.Origins += o.Origins
	s.Comments += o.Comments
	s.Persons += o.Persons
	s.Skipped += o.Skipped
}

// fixNameHeader returns the RFC 822 record val with its CreatorName fixed,
// and whether it was not UTF-8.
func fixNameHeader(val []byte) ([]byte, bool) {
	const key = "CreatorName: "
	start := 0
	if !bytes.HasPrefix(val, []byte(key)) {
		i := bytes.Index(val, []byte("\n"+key))
		if i < 0 {
			return val, false
		}
		start = i + 1
	}
	// Only in the headers, before the blank line.
	if end := bytes.Index(val, []byte("\n\n")); end >= 0 && end < start {
		return val, false
	}
	from := start + len(key)
	to := bytes.IndexByte(val[from:], '\n')
	if to < 0 {
		to = len(val)
	} else {
		to += from
	}
	name := val[from:to]
	if utf8.Valid(name) {
		return val, false
	}
	fixed := model.HeaderValue(model.ServiceName(string(name)))
	out := make([]byte, 0, len(val)+len(fixed))
	out = append(append(append(out, val[:from]...), fixed...), val[to:]...)
	return out, true
}

// RepairNames fixes the names of this engine (see the top of the file),
// then the persons.
func (e *Engine) RepairNames(o RepairNamesOptions) (RepairNamesStats, error) {
	st, err := e.repairNames(o)
	if err != nil {
		return st, err
	}
	return st, repairPersons(e.reg, o, &st)
}

func (e *Engine) repairNames(o RepairNamesOptions) (RepairNamesStats, error) {
	var st RepairNamesStats
	say := func(format string, args ...any) {
		if o.Progress != nil {
			o.Progress(fmt.Sprintf(format, args...))
		}
	}
	start := time.Now()
	if err := e.repairPostNames(o, &st, say); err != nil {
		return st, err
	}
	if err := e.repairCrosspostNames(o, &st); err != nil {
		return st, err
	}
	say("posts and crossposts done (%s, %v)", st, time.Since(start).Round(time.Second))
	if o.Comments {
		if err := e.repairCommentNames(o, &st, say); err != nil {
			return st, err
		}
	}
	return st, nil
}

// fixRecord fixes the CreatorName of the record at key, if it is bad.
func (e *Engine) fixRecord(db *pebble.DB, key []byte, st *RepairNamesStats) error {
	val, err := e.get(db, key)
	if err != nil || val == nil {
		return err
	}
	fixed, bad := fixNameHeader(val)
	if !bad {
		return nil
	}
	wrote, err := e.setIf(db, key, val, fixed)
	if err == nil && !wrote {
		st.Skipped++
	}
	return err
}

// updateNames runs q (args: fixed name, id, old name) for each of bad, in
// one transaction.
func (e *Engine) updateNames(q string, bad map[int64]string) error {
	if len(bad) == 0 {
		return nil
	}
	e.metaWriteMu.Lock()
	defer e.metaWriteMu.Unlock()
	tx, err := e.metaDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, old := range bad {
		if _, err := tx.Exec(q, model.ServiceName(old), id, old); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// badNames returns the rows of query (id, name) whose names are not UTF-8.
func (e *Engine) badNames(query string, args ...any) (map[int64]string, []int64, error) {
	rows, err := e.metaDB.Query(query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	bad := make(map[int64]string)
	var ids []int64
	for rows.Next() {
		var id int64
		var name []byte
		if err := rows.Scan(&id, &name); err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		if !utf8.Valid(name) {
			bad[id] = string(name)
		}
	}
	return bad, ids, rows.Err()
}

func (e *Engine) repairPostNames(o RepairNamesOptions, st *RepairNamesStats, say func(string, ...any)) error {
	var last, seen int64
	for {
		if err := o.stopped(); err != nil {
			return err
		}
		bad, ids, err := e.badNames(`SELECT id, creator_name FROM posts WHERE id > ? ORDER BY id LIMIT 50000`, last)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		last = ids[len(ids)-1]
		seen += int64(len(ids))
		st.Posts += uint64(len(bad))
		if !o.DryRun && len(bad) > 0 {
			// Pebble first: a run cut short finds the rest by meta.sqlite3.
			for id := range bad {
				if err := e.fixRecord(e.postsDB, model.EncodePostMetaKey(uint64(id)), st); err != nil {
					return fmt.Errorf("post %d: %w", id, err)
				}
			}
			if err := e.postsDB.LogData(nil, pebble.Sync); err != nil {
				return err
			}
			if err := e.updateNames(`UPDATE posts SET creator_name = ? WHERE id = ? AND creator_name = ?`, bad); err != nil {
				return err
			}
		}
		if seen%1000000 < 50000 {
			say("%d posts read, %d names", seen, st.Posts)
		}
	}
}

func (e *Engine) repairCrosspostNames(o RepairNamesOptions, st *RepairNamesStats) error {
	// Crossposts: the rows tell the posts whose 'x' records to fix.
	rows, err := e.metaDB.Query(`SELECT id, source_post_id, creator_name FROM crossposts`)
	if err != nil {
		return err
	}
	bad := make(map[int64]string)
	sources := make(map[uint64]bool)
	for rows.Next() {
		var id int64
		var src uint64
		var name []byte
		if err := rows.Scan(&id, &src, &name); err != nil {
			rows.Close()
			return err
		}
		if !utf8.Valid(name) {
			bad[id] = string(name)
			sources[src] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	st.Crossposts += uint64(len(bad))
	if !o.DryRun {
		for src := range sources {
			entries, err := e.crosspostEntries(src)
			if err != nil {
				return err
			}
			for _, x := range entries {
				if err := e.fixRecord(e.postsDB, model.EncodeCrosspostKey(src, x.seq), st); err != nil {
					return err
				}
			}
		}
		if err := e.updateNames(`UPDATE crossposts SET creator_name = ? WHERE id = ? AND creator_name = ?`, bad); err != nil {
			return err
		}
	}

	// Origins: one 'w' record per row.
	bad, _, err = e.badNames(`SELECT target_post_id, creator_name FROM bbs_crosspost_origins`)
	if err != nil {
		return err
	}
	st.Origins += uint64(len(bad))
	if o.DryRun {
		return nil
	}
	for id := range bad {
		if err := e.fixRecord(e.postsDB, model.EncodeCrosspostOriginKey(uint64(id)), st); err != nil {
			return err
		}
	}
	if err := e.postsDB.LogData(nil, pebble.Sync); err != nil {
		return err
	}
	return e.updateNames(`UPDATE bbs_crosspost_origins SET creator_name = ? WHERE target_post_id = ? AND creator_name = ?`, bad)
}

// repairCommentNames fixes comments and their 'u' keys, and renders the
// posts again (the files show who commented).
func (e *Engine) repairCommentNames(o RepairNamesOptions, st *RepairNamesStats, say func(string, ...any)) error {
	type fix struct{ key, val []byte }
	var fixes []fix
	var scanned uint64
	flush := func() error {
		posts := make(map[uint64]bool)
		for _, f := range fixes {
			postID, seq, err := model.DecodeCommentKey(f.key)
			if err != nil {
				return err
			}
			c, err := model.DecodeRFC822Comment(postID, seq, f.val)
			if err != nil {
				return err
			}
			fixed, _ := fixNameHeader(f.val)
			wrote, err := e.setIf(e.commentsDB, f.key, f.val, fixed)
			if err != nil {
				return err
			}
			if !wrote {
				st.Skipped++
				continue
			}
			b := e.commentsDB.NewBatch()
			_ = b.Delete(model.EncodeAuthorCommentKey(c.CreatorName, c.CreatedAt, postID, seq), nil)
			_ = b.Set(model.EncodeAuthorCommentKey(model.ServiceName(c.CreatorName), c.CreatedAt, postID, seq), []byte{}, nil)
			if err := b.Commit(pebble.Sync); err != nil {
				b.Close()
				return err
			}
			b.Close()
			posts[postID] = true
		}
		fixes = fixes[:0]
		for id := range posts {
			e.forgetCommentLines(id)
			if p, err := e.GetPost(id); err == nil && p != nil {
				_ = e.RenderAndSave(p)
			}
		}
		return nil
	}

	lower := []byte{'c'}
	for {
		if err := o.stopped(); err != nil {
			return err
		}
		it, err := e.commentsDB.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: []byte{'d'}})
		if err != nil {
			return err
		}
		n := 0
		for it.First(); it.Valid() && n < 100000; it.Next() {
			n++
			lower = append(bytes.Clone(it.Key()), 0)
			if len(it.Key()) != 13 {
				continue // revisions
			}
			scanned++
			if _, bad := fixNameHeader(it.Value()); bad {
				st.Comments++
				if !o.DryRun {
					fixes = append(fixes, fix{bytes.Clone(it.Key()), bytes.Clone(it.Value())})
				}
			}
		}
		done := !it.Valid()
		if err := it.Close(); err != nil {
			return err
		}
		if err := flush(); err != nil {
			return err
		}
		if scanned%10000000 < 100000 {
			say("%d comments read, %d names", scanned, st.Comments)
		}
		if done {
			return nil
		}
	}
}

// DropBadPersons drops the persons whose names are not UTF-8 (see
// RepairNames); they are registered again by their UTF-8 names as shown.
func (r *CommunityRegistry) DropBadPersons(dryRun bool) (int, error) {
	t := &r.persons
	t.mu.Lock()
	defer t.mu.Unlock()
	rows, err := r.db.Query(`SELECT id, name, display_name FROM person`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var name, display []byte
		if err := rows.Scan(&id, &name, &display); err != nil {
			rows.Close()
			return 0, err
		}
		if !utf8.Valid(name) || !utf8.Valid(display) {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil || dryRun || len(ids) == 0 {
		return len(ids), err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		for _, q := range []string{`DELETE FROM local_user WHERE person_id = ?`, `DELETE FROM person WHERE id = ?`} {
			if _, err := tx.Exec(q, id); err != nil {
				return 0, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(ids), r.loadPersons()
}

func repairPersons(reg *CommunityRegistry, o RepairNamesOptions, st *RepairNamesStats) error {
	n, err := reg.DropBadPersons(o.DryRun)
	st.Persons += uint64(n)
	return err
}

// RepairNames fixes the names of every engine, then the persons.
func (s *ShardedEngine) RepairNames(o RepairNamesOptions) (RepairNamesStats, error) {
	var total RepairNamesStats
	for i, e := range s.engines {
		st, err := e.repairNames(o)
		total.add(st)
		if err != nil {
			return total, fmt.Errorf("engine %d: %w", i, err)
		}
	}
	return total, repairPersons(s.Communities(), o, &total)
}
