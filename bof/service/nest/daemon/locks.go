// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// Locks of communities (storage/communitylock.go), and the restore of one.

import (
	"log"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

// lockedWrite refuses a write to a community that is locked: one of those in
// the fields keys, or that of post_id or comment_id. Maintenance commands are
// not refused.
func (s *Server) lockedWrite(q *request, keys []string) error {
	reg := s.storage.Communities()
	if !reg.AnyLocked() {
		return nil
	}
	check := func(id int64) error {
		if l, ok := reg.Locked(id); ok {
			return fail(errLocked, "%s by %s: %s", reg.Name(id), l.LockedBy, l.Reason)
		}
		return nil
	}
	for _, k := range keys {
		if id, ok := reg.Lookup(q.Text(k)); ok {
			if err := check(id); err != nil {
				return err
			}
		}
	}
	if q.has("post_id") || q.has("comment_id") {
		if p := s.written(q); p != nil {
			return check(p.CommunityID)
		}
	}
	return nil
}

// written is the post that a write is to, or whose comment it is; nil if
// nest.svc does not have it.
func (s *Server) written(q *request) *model.Post {
	if id := q.Uint("comment_id", 64); id != 0 {
		c, err := s.storage.GetComment(id)
		if err != nil || c == nil {
			return nil
		}
		p, _ := s.storage.GetPostMeta(c.PostID)
		return p
	}
	return s.metaHere(q)
}

// hiddenWrite refuses a write to a hidden post (PTT: locked), whatever the
// caller checked; it must be shown before it is purged.
func (s *Server) hiddenWrite(q *request) error {
	if p := s.written(q); p != nil && p.Hidden {
		return fail(errHidden, "")
	}
	return nil
}

// archivedWrite refuses a comment on, a vote for or an edit of an archived
// post (or of its comments), unless the caller asks for it (one that charges
// for it, as mbbsd).
func (s *Server) archivedWrite(q *request) error {
	if q.Bool("bbs_allow_archived") {
		return nil
	}
	if p := s.written(q); p != nil && p.Archived() {
		return fail(errHidden, "archived")
	}
	return nil
}

// lockCommunity locks a community, or with "*" every one there is.
func (s *Server) lockCommunity(q *request) (svcmsg.Msg, error) {
	reg := s.storage.Communities()
	name, by, reason := q.Text("community_name"), q.Text("locked_by"), s.reason(q)
	if name == "*" {
		n := 0
		for _, c := range reg.List() {
			if _, locked := reg.Locked(c.ID); locked {
				continue
			}
			if err := reg.Lock(c.ID, by, reason); err != nil {
				return nil, err
			}
			n++
		}
		log.Printf("[nest.svc] %d communities locked by %s: %s", n, by, reason)
		return fields(nil, "count", n)
	}
	id, ok := reg.Lookup(name)
	if !ok {
		return nil, fail(errCommun, "%s", name)
	}
	if err := reg.Lock(id, by, reason); err != nil {
		return nil, err
	}
	log.Printf("[nest.svc] Community %s (#%d) locked by %s: %s", name, id, by, reason)
	return fields(nil, "community_id", id)
}

// unlockCommunity gives how many were locked.
func (s *Server) unlockCommunity(q *request) (svcmsg.Msg, error) {
	reg := s.storage.Communities()
	name, n := q.Text("community_name"), 0
	if name == "*" {
		for _, l := range reg.Locks() {
			was, err := reg.Unlock(l.CommunityID)
			if err != nil {
				return nil, err
			}
			if was {
				n++
			}
		}
		log.Printf("[nest.svc] %d communities unlocked", n)
		return fields(nil, "count", n)
	}
	id, err := s.resolveCommunityRef(name)
	if err != nil {
		return nil, err
	}
	was, err := reg.Unlock(id)
	if was {
		n = 1
		log.Printf("[nest.svc] Community %s (#%d) unlocked", name, id)
	}
	return fields(err, "count", n, "community_id", id)
}

func (s *Server) listCommunityLocks(*request) (m svcmsg.Msg, _ error) {
	reg := s.storage.Communities()
	for _, l := range reg.Locks() {
		wire.Add(&m, protocol.Lock{CommunityID: l.CommunityID, Community: reg.Name(l.CommunityID),
			LockedBy: l.LockedBy, LockedAt: l.Published, Reason: l.Reason})
	}
	return m, nil
}

// restoreCommunity makes the posts of a community what the backup in the
// directories dir has (storage.RestoreCommunity), locked meanwhile, then
// writes its .DIR from them.
func (s *Server) restoreCommunity(q *request) (svcmsg.Msg, error) {
	name := q.Text("community_name")
	keep, dry, backupID := q.Bool("keep_newer"), q.Bool("dry"), q.Int("backup_id")
	if err := q.Err(); err != nil {
		return nil, err
	}
	dirs, err := storage.ExpandVerifyDirs(q.Texts("dir"))
	if err != nil {
		return nil, err
	}
	reg := s.storage.Communities()
	cid, ok := reg.Lookup(name)
	if !ok {
		return nil, fail(errCommun, "%s", name)
	}
	done, err := s.importing(name)
	if err != nil {
		return nil, err
	}
	defer done()

	if !dry {
		if _, ok := reg.Locked(cid); !ok {
			if err := reg.Lock(cid, "restore-community", "restoring from a backup"); err != nil {
				return nil, err
			}
			defer reg.Unlock(cid)
			// Let the writes that passed the lock just before finish.
			time.Sleep(time.Second)
		}
	}

	start := time.Now()
	res, err := s.storage.RestoreCommunity(storage.RestoreCommunityOptions{
		Dirs: dirs, CommunitiesDB: storage.FindCommunitiesDB(dirs), Community: name,
		BackupID: backupID, KeepNewer: keep, DryRun: dry,
	})
	if err != nil {
		log.Printf("[nest.svc] Restore of %s failed: %v", name, err)
		return nil, err
	}
	records := 0
	if !dry {
		stats, err := s.cfg.Legacy.SyncRecords(s.storage, s.users, SyncOptions{Community: name, Rebuild: true, Discard: true})
		if err != nil {
			log.Printf("[nest.svc] Restore of %s: posts restored, .DIR not written: %v", name, err)
			return nil, fail("unknown", "posts restored but .DIR not written (run sync-dir --rebuild): %v", err)
		}
		records = stats.Updated
		log.Printf("[nest.svc] Restored %s from %s in %v: %d posts restored, %d purged, %d kept, %d skipped, %d records",
			name, res.Dir, time.Since(start).Round(time.Second), res.Restored, res.Purged, res.Kept, len(res.Skipped), records)
	}
	m := svcmsg.Fields("restored", res.Restored, "purged", res.Purged, "kept", res.Kept,
		"backup_id", res.BackupID, "dir", res.Dir, "records", records)
	for _, id := range res.Skipped {
		m = append(m, svcmsg.Fields("skipped_post_id", id)...)
	}
	return m, nil
}
