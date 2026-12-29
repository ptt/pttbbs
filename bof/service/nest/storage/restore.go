// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Restore of one community from a backup (or any engine data dir nest.svc
// is not using): its posts become what the backup has, with their IDs,
// comments, votes, crossposts and revisions, as move-community copies
// them. The backup is read only, as by ExportCommunity.
//
// The posts of the community that the backup has (by ID or post file) are
// purged and written again from the backup; those it does not have
// (written or moved here since) are purged too, or kept with KeepNewer.
// Posts of the backup that are now in another community (merged or moved
// since) are left where they are. Crossposts to and from other communities
// are not fixed up.

import (
	"fmt"
	"path/filepath"

	"github.com/cockroachdb/pebble"

	"bof/service/nest/model"
)

// RestoreCommunityOptions are the options of RestoreCommunity.
type RestoreCommunityOptions struct {
	Dirs          []string // engine data dirs of the backup, see ExpandVerifyDirs
	CommunitiesDB string   // communities.db of the backup; may be "" with BackupID
	Community     string   // the (active) community to restore
	BackupID      int64    // its ID in the backup; 0: found by name
	KeepNewer     bool     // keep the posts that the backup does not have
	DryRun        bool
}

// RestoreCommunityResult tells what RestoreCommunity did (or would do).
type RestoreCommunityResult struct {
	CommunityID int64
	BackupID    int64
	Dir         string   // the backup dir that has the posts ("" if none)
	Restored    int      // posts written from the backup
	Purged      int      // posts removed (the restored ones included)
	Kept        int      // posts the backup does not have, kept
	Skipped     []uint64 // posts of the backup now in another community
}

// restoreBatch is the number of posts written at a time.
const restoreBatch = 200

// RestoreCommunity restores the posts of a community from a backup.
func (e *Engine) RestoreCommunity(opts RestoreCommunityOptions) (*RestoreCommunityResult, error) {
	cid, ok := e.reg.Lookup(opts.Community)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrCommunityNotFound, opts.Community)
	}
	return e.restoreCommunity(opts, cid, e.GetPost)
}

// RestoreCommunity restores into the engine of the community; see
// Engine.RestoreCommunity.
func (s *ShardedEngine) RestoreCommunity(opts RestoreCommunityOptions) (*RestoreCommunityResult, error) {
	cid, ok := s.reg.Lookup(opts.Community)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrCommunityNotFound, opts.Community)
	}
	return s.GetEngineByCommunityID(cid).restoreCommunity(opts, cid, s.GetPost)
}

// backupDBs are the databases of a backup engine dir, opened read only.
type backupDBs struct {
	posts, comments, votes, history *pebble.DB
	closers                         []func()
}

func openBackupDBs(dir string) (*backupDBs, error) {
	b := &backupDBs{}
	for _, d := range []struct {
		name string
		db   **pebble.DB
	}{
		{"posts.pebble", &b.posts},
		{"comments.pebble", &b.comments},
		{"votes.pebble", &b.votes},
		{"history.pebble", &b.history},
	} {
		db, closeDB, err := openReadOnlyPebble(filepath.Join(dir, d.name))
		if err != nil {
			b.close()
			return nil, fmt.Errorf("open %s: %w", d.name, err)
		}
		*d.db = db
		b.closers = append(b.closers, closeDB)
	}
	return b, nil
}

func (b *backupDBs) close() {
	for _, c := range b.closers {
		c()
	}
	b.closers = nil
}

func (e *Engine) restoreCommunity(opts RestoreCommunityOptions, cid int64, lookup func(uint64) (*model.Post, error)) (*RestoreCommunityResult, error) {
	if len(opts.Dirs) == 0 {
		return nil, fmt.Errorf("restore: no backup dirs")
	}
	res := &RestoreCommunityResult{CommunityID: cid, BackupID: opts.BackupID}
	shard := -1
	if opts.CommunitiesDB != "" {
		c, err := lookupBackupCommunity(opts.CommunitiesDB, opts.Community, opts.BackupID)
		if err != nil {
			return nil, fmt.Errorf("backup: %w", err)
		}
		res.BackupID, shard = c.ID, c.Shard
	} else if opts.BackupID == 0 {
		return nil, fmt.Errorf("restore: no communities.db in the backup; give its community ID")
	}

	// The posts of the backup: their IDs and files only, as a board may
	// have millions.
	var src *backupDBs
	var ids []uint64
	backupFiles := make(map[string]bool)
	backupIDs := make(map[uint64]bool)
	for _, d := range shardFirst(opts.Dirs, shard) {
		b, err := openBackupDBs(d)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d, err)
		}
		found, err := forCommunityPosts(b.posts, res.BackupID, nil, func(id uint64, meta map[string]string) error {
			ids = append(ids, id)
			backupIDs[id] = true
			backupFiles[meta["PostFile"]] = true
			return nil
		})
		if err != nil {
			b.close()
			return nil, fmt.Errorf("%s: %w", d, err)
		}
		if found {
			src, res.Dir = b, d
			break
		}
		b.close()
	}
	if src != nil {
		defer src.close()
	}

	// The posts of the community now.
	e.FlushDirtyDeltas()
	rows, err := e.metaDB.Query(`SELECT id, post_file FROM posts WHERE community_id = ? ORDER BY id`, cid)
	if err != nil {
		return nil, err
	}
	var purge []uint64
	for rows.Next() {
		var id uint64
		var file string
		if err := rows.Scan(&id, &file); err != nil {
			rows.Close()
			return nil, err
		}
		if backupIDs[id] || backupFiles[file] || !opts.KeepNewer {
			purge = append(purge, id)
		} else {
			res.Kept++
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Posts of the backup that another community has now stay there.
	var restore []uint64
	for _, id := range ids {
		if p, err := lookup(id); err == nil && p != nil && p.CommunityID != cid {
			res.Skipped = append(res.Skipped, id)
			continue
		}
		restore = append(restore, id)
	}
	if opts.DryRun {
		res.Purged, res.Restored = len(purge), len(restore)
		return res, nil
	}

	for _, id := range purge {
		p, err := e.GetPost(id)
		if err != nil {
			continue // purged meanwhile
		}
		if err := e.purgePostRecord(p); err != nil {
			return res, fmt.Errorf("purge post %d: %w", id, err)
		}
		res.Purged++
	}
	if src == nil {
		return res, nil
	}

	comments, err := src.comments.NewIter(&pebble.IterOptions{LowerBound: []byte{'c'}, UpperBound: []byte{'d'}})
	if err != nil {
		return res, err
	}
	defer comments.Close()
	for off := 0; off < len(restore); off += restoreBatch {
		chunk := restore[off:min(off+restoreBatch, len(restore))]
		batch := make([]*ImportedPostData, 0, len(chunk))
		counts := make(map[uint64]int, len(chunk))
		for _, id := range chunk {
			item, err := readBackupPost(src, comments, id, cid)
			if err != nil {
				return res, fmt.Errorf("read post %d: %w", id, err)
			}
			counts[id] = item.Post.NumComments
			batch = append(batch, item)
		}
		if err := e.ImportPostBatch(batch, ""); err != nil {
			return res, err
		}
		if err := e.finishRestoredPosts(src, batch, counts, cid); err != nil {
			return res, err
		}
		res.Restored += len(batch)
	}
	return res, nil
}

// readBackupPost reads post id of the backup, for community cid.
func readBackupPost(src *backupDBs, comments *pebble.Iterator, id uint64, cid int64) (*ImportedPostData, error) {
	val, closer, err := src.posts.Get(model.EncodePostMetaKey(id))
	if err != nil {
		return nil, err
	}
	p := postFromMeta(id, model.DecodeRFC822PostMeta(val))
	closer.Close()
	if err := readPostExtras(src.posts, p); err != nil {
		return nil, err
	}
	p.CreatorID = model.NormWritePerson(p.CreatorID)
	p.ModPersonID = model.NormWritePerson(p.ModPersonID)
	p.CommunityID, p.Community = cid, ""
	cs, err := readAllComments(comments, id)
	if err != nil {
		return nil, err
	}
	for _, c := range cs {
		c.CreatorID = model.NormWritePerson(c.CreatorID)
		c.ModPersonID = model.NormWritePerson(c.ModPersonID)
	}
	votes, err := readVotes(src.votes, id)
	if err != nil {
		return nil, err
	}
	for _, v := range votes {
		v.PersonID = model.NormWritePerson(v.PersonID)
	}
	var crossposts []*model.CrosspostRecord
	prefix := model.EncodeCrosspostPrefix(id)
	it, err := src.posts.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: append(prefix, 0xff)})
	if err != nil {
		return nil, err
	}
	for it.First(); it.Valid(); it.Next() {
		if rec, err := model.DecodeRFC822Crosspost(it.Value()); err == nil {
			rec.CreatorID = model.NormWritePerson(rec.CreatorID)
			crossposts = append(crossposts, rec)
		}
	}
	if err := it.Close(); err != nil {
		return nil, err
	}
	origin, err := readCrosspostOrigin(src.posts, id)
	if err != nil {
		return nil, err
	}
	if origin != nil {
		origin.CreatorID = model.NormWritePerson(origin.CreatorID)
	}
	return &ImportedPostData{Post: p, Comments: cs, Crossposts: crossposts, Votes: votes, Origin: origin}, nil
}

// finishRestoredPosts puts back what ImportPostBatch does not keep (the
// numbers of comments as they were, the revisions) and renders the posts.
func (e *Engine) finishRestoredPosts(src *backupDBs, batch []*ImportedPostData, counts map[uint64]int, cid int64) error {
	e.metaWriteMu.Lock()
	var fix []uint64
	for _, item := range batch {
		p := item.Post
		if n := counts[p.ID]; n != p.NumComments {
			if _, err := e.metaDB.Exec(`UPDATE posts SET num_comments = ? WHERE id = ?`, n, p.ID); err != nil {
				e.metaWriteMu.Unlock()
				return err
			}
			fix = append(fix, p.ID)
		}
	}
	err := e.syncCounts(fix...)
	e.metaWriteMu.Unlock()
	if err != nil {
		return err
	}
	for _, item := range batch {
		id := item.Post.ID
		if err := e.copyPostHistoryFrom(src.history, src.comments, true, id, id, cid); err != nil {
			return fmt.Errorf("revisions of post %d: %w", id, err)
		}
		if p, err := e.GetPost(id); err == nil && !p.DeletedOrRemoved() {
			_ = e.RenderAndSave(p)
		}
	}
	return nil
}
