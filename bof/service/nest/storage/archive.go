// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"database/sql"
	"fmt"
	"time"

	"bof/lib/flags"
)

// Archived posts, as Reddit's: old posts out of the lists of their boards,
// still read and deleted, but taking no more comments, votes or edits (Reddit
// lets their authors edit).
// Reddit archives by age; here a board keeps its newest posts by number, as
// its .DIR has to stay small. Marked and pinned posts are never archived.
//
// The state is Post.ArchivedAt of a post that is not taken down; taking it
// down clears it, so that it goes to the recycle bin as any other.

// ArchiveMinRecent is how many of the newest posts of a board are never
// archived, however many marked posts it has.
const ArchiveMinRecent = 1000

// archiveBatch is how many posts are archived per transaction.
const archiveBatch = 5000

const (
	listedWhere = `deleted = 0 AND removed = 0 AND bbs_archived_at = 0`
	// What the archive may list: it has the marked and pinned posts of its
	// time too (up to newestArchived), which stay in the list of the board
	// (10: flags.PostBBSMarked | flags.PostFeatured, which an index needs as a
	// constant).
	archiveWhere  = `deleted = 0 AND removed = 0 AND (bbs_archived_at > 0 OR (filemode & 10) != 0)`
	archivedWhere = archiveWhere + ` AND bbs_archived_at > 0`
)

// newestArchived is when the newest archived post of a community was made; 0
// if there is none.
func (e *Engine) newestArchived(communityID int64) (int64, error) {
	var at int64
	err := e.metaDB.QueryRow(`SELECT created_at FROM posts WHERE community_id = ? AND `+archivedWhere+`
		ORDER BY created_at DESC LIMIT 1`, communityID).Scan(&at)
	if err == sql.ErrNoRows {
		err = nil
	}
	return at, err
}

// ArchivedYear is how many posts of a year (local time) the archive has.
type ArchivedYear struct {
	Year, Count int
}

// ArchivePosts archives the oldest posts of a community beyond the newest
// keep, and returns how many (with dryRun, how many it would). What is done
// stays done if it fails midway.
func (e *Engine) ArchivePosts(communityID int64, keep int, dryRun bool) (int, error) {
	if keep < ArchiveMinRecent {
		return 0, fmt.Errorf("keep %d: at least %d", keep, ArchiveMinRecent)
	}
	var total int
	if err := e.metaDB.QueryRow(`SELECT count(*) FROM posts WHERE community_id = ? AND `+listedWhere, communityID).Scan(&total); err != nil {
		return 0, err
	}
	excess := total - keep
	if excess <= 0 {
		return 0, nil
	}
	// The newest ArchiveMinRecent are never considered.
	rows, err := e.metaDB.Query(fmt.Sprintf(`SELECT id FROM (
		SELECT id, created_at, filemode, locked FROM posts WHERE community_id = ? AND %s
		ORDER BY created_at, id LIMIT ?)
		WHERE (filemode & %d) = 0 AND locked = 0 LIMIT ?`,
		listedWhere, flags.PostBBSMarked|flags.PostFeatured), communityID, total-ArchiveMinRecent, excess)
	if err != nil {
		return 0, err
	}
	var ids []uint64
	for rows.Next() {
		var id uint64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil || dryRun {
		return len(ids), err
	}
	done := 0
	for len(ids) > 0 {
		n := min(len(ids), archiveBatch)
		if err := e.setArchived(ids[:n], time.Now().Unix()); err != nil {
			return done, err
		}
		done += n
		ids = ids[n:]
	}
	return done, nil
}

// setArchived sets when the posts ids were archived (0: they are not).
func (e *Engine) setArchived(ids []uint64, at int64) error {
	b := e.postsDB.NewBatch()
	defer b.Close()
	for _, id := range ids {
		p, err := e.GetPost(id)
		if err != nil {
			return fmt.Errorf("archive post %d: %w", id, err)
		}
		p.ArchivedAt = at
		if err := putPostMeta(b, p); err != nil {
			return fmt.Errorf("archive post %d: %w", id, err)
		}
	}
	if err := b.Commit(nil); err != nil {
		return err
	}
	e.metaWriteMu.Lock()
	defer e.metaWriteMu.Unlock()
	tx, err := e.metaDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.Prepare(`UPDATE posts SET bbs_archived_at = ? WHERE id = ? AND deleted = 0 AND removed = 0`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, id := range ids {
		if _, err := st.Exec(at, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UnarchivePost puts an archived post back in the list of its board.
func (e *Engine) UnarchivePost(postID uint64) error {
	return e.setArchived([]uint64{postID}, 0)
}

// ArchivedFiles is the post files of the archived posts of a community.
func (e *Engine) ArchivedFiles(communityID int64) (map[string]bool, error) {
	rows, err := e.metaDB.Query(`SELECT post_file FROM posts WHERE community_id = ? AND `+archivedWhere, communityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := map[string]bool{}
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		files[f] = true
	}
	return files, rows.Err()
}

// ArchivedYears counts the archived posts of a community by year, the
// oldest first.
func (e *Engine) ArchivedYears(communityID int64) ([]ArchivedYear, error) {
	const where = ` FROM posts WHERE community_id = ? AND ` + archiveWhere + ` AND created_at <= ? AND created_at >= ?`
	newest, err := e.newestArchived(communityID)
	if err != nil || newest == 0 {
		return nil, err
	}
	var out []ArchivedYear
	// A range of the index per year: strftime() for each post is slow.
	for from := int64(0); ; {
		var first sql.NullInt64
		if err := e.metaDB.QueryRow(`SELECT min(created_at)`+where, communityID, newest, from).Scan(&first); err != nil || !first.Valid {
			return out, err
		}
		y := ArchivedYear{Year: time.Unix(first.Int64, 0).Year()}
		from = yearStart(y.Year + 1)
		if err := e.metaDB.QueryRow(`SELECT count(*)`+where+` AND created_at < ?`, communityID, newest, first.Int64, from).Scan(&y.Count); err != nil {
			return nil, err
		}
		out = append(out, y)
	}
}

func yearStart(year int) int64 {
	return time.Date(year, 1, 1, 0, 0, 0, 0, time.Local).Unix()
}
