// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package storage

import (
	"errors"
	"fmt"

	"github.com/cockroachdb/pebble"

	"pttbbs/nest/model"
)

// oldRemovalsKey marks history.pebble once markOldRemovals has run.
var oldRemovalsKey = []byte("M:old-removals")

// markOldRemovals turns comment revisions kept as "delete" into "remove",
// once: before creators could delete their comments, every takedown was a
// removal, kept as "delete" all the same.
func (e *Engine) markOldRemovals() error {
	if _, closer, err := e.historyDB.Get(oldRemovalsKey); err == nil {
		closer.Close()
		return nil
	} else if !errors.Is(err, pebble.ErrNotFound) {
		return err
	}
	iter, err := e.historyDB.NewIter(&pebble.IterOptions{LowerBound: []byte{'c'}, UpperBound: []byte{'d'}})
	if err != nil {
		return err
	}
	defer iter.Close()
	batch := e.historyDB.NewBatch()
	defer batch.Close()
	for iter.First(); iter.Valid(); iter.Next() {
		if _, _, _, err := model.DecodeCommentHistoryKey(iter.Key()); err != nil {
			continue
		}
		r, err := model.DecodeRFC822CommentRevision(iter.Value())
		if err != nil || r.Action != "delete" {
			continue
		}
		r.Action = "remove"
		if err := batch.Set(append([]byte(nil), iter.Key()...), model.EncodeRFC822CommentRevision(r), nil); err != nil {
			return err
		}
	}
	if err := iter.Error(); err != nil {
		return err
	}
	if err := batch.Set(oldRemovalsKey, []byte("1"), nil); err != nil {
		return err
	}
	if err := batch.Commit(pebble.Sync); err != nil {
		return fmt.Errorf("mark old removals: %w", err)
	}
	return nil
}
