// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// Locks of communities (storage/communitylock.go) and restore-community.

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"time"

	"bof-site/service/nest/importer"
	"bof/service/nest/model"
	"bof/service/nest/storage"
)

// The write commands that a lock refuses, by where they name the
// community: an argument, or a post or comment ID in parts[1]. Maintenance
// commands (IMPORT_BOARD, SYNC_DIR, *_COMMUNITY, ...) are not refused.
var (
	lockCommunityArg = map[string][]int{
		"CREATE_POST_FILE": {1}, "CREATE_POST": {1}, "CREATE_COMMENT": {1},
		"CREATE_POST_LIKE_FILE": {1}, "CREATE_POST_LIKE": {1}, "RESET_POST_SCORE_FILE": {1},
		"SET_META_FILE": {1}, "EDIT_POST_FILE": {1}, "EDIT_POST_TITLE_FILE": {1},
		"EDIT_COMMENT_FILE": {1}, "PURGE_POST_FILE": {1}, "DELETE_POST_FILE": {1},
		"REMOVE_POST_FILE": {1}, "HIDE_POST_FILE": {1},
		"RECOVER_POST_FILE":   {1},
		"DELETE_COMMENT_FILE": {1}, "REMOVE_COMMENT_FILE": {1}, "RECOVER_COMMENT_FILE": {1},
		"CHECK_CROSSPOST": {3}, "CROSSPOST": {1, 3},
		"CREATE_POST_REPORT": {1}, "CREATE_COMMENT_REPORT": {1},
		"RESOLVE_POST_REPORT": {1}, "RESOLVE_COMMENT_REPORT": {1}, "BBS_RESOLVE_ITEM_REPORTS": {1},
		"BAN_FROM_COMMUNITY": {1},
	}
	lockPostArg = map[string]bool{
		"EDIT_POST": true, "SET_POST_CONTENT": true, "EDIT_POST_TITLE": true, "PURGE_POST": true,
		"DELETE_POST": true, "REMOVE_POST": true, "HIDE_POST": true,
		"RECOVER_POST": true,
	}
	lockCommentArg = map[string]bool{
		"EDIT_COMMENT": true, "DELETE_COMMENT": true, "REMOVE_COMMENT": true, "RECOVER_COMMENT": true,
	}
)

// lockedError is the reply to a write into a locked community.
func lockedError(name string, l storage.CommunityLock) string {
	return fmt.Sprintf("ERR bbs_community_locked %s by %s: %s\n", name, l.LockedBy, l.Reason)
}

// lockedWrite returns the reply refusing write command cmd, or "".
func (s *Server) lockedWrite(cmd string, parts []string) string {
	reg := s.storage.Communities()
	if !reg.AnyLocked() {
		return ""
	}
	byID := func(cid int64) string {
		if l, ok := reg.Locked(cid); ok {
			return lockedError(reg.Name(cid), l)
		}
		return ""
	}
	if args, ok := lockCommunityArg[cmd]; ok {
		for _, i := range args {
			if i < len(parts) {
				if cid, ok := reg.Lookup(parts[i]); ok {
					if r := byID(cid); r != "" {
						return r
					}
				}
			}
		}
		return ""
	}
	if len(parts) < 2 || (!lockPostArg[cmd] && !lockCommentArg[cmd]) {
		return ""
	}
	id, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		return ""
	}
	if lockCommentArg[cmd] {
		c, err := s.storage.GetComment(id)
		if err != nil || c == nil {
			return ""
		}
		id = c.PostID
	}
	return s.lockedPost(id)
}

// lockedPost returns the reply refusing a write to post id, or "".
func (s *Server) lockedPost(id uint64) string {
	p, err := s.storage.GetPost(id)
	if err != nil || p == nil {
		return ""
	}
	reg := s.storage.Communities()
	if l, ok := reg.Locked(p.CommunityID); ok {
		return lockedError(reg.Name(p.CommunityID), l)
	}
	return ""
}

// The writes that a hidden post (PTT: locked) refuses, whatever the caller
// checked; it must be shown before it is deleted: by its community and file name (the arguments), by its ID (the
// argument), or by a comment ID in parts[1].
var (
	hiddenFileArg = map[string]bool{
		"CREATE_COMMENT": true, "CREATE_POST_LIKE_FILE": true, "EDIT_POST_FILE": true,
		"EDIT_POST_TITLE_FILE": true, "EDIT_COMMENT_FILE": true,
		"PURGE_POST_FILE": true,
	}
	hiddenPostArg = map[string]int{
		"CREATE_POST_LIKE": 2, "EDIT_POST": 1, "SET_POST_CONTENT": 1, "EDIT_POST_TITLE": 1,
		"PURGE_POST": 1,
	}
	hiddenCommentArg = map[string]bool{"EDIT_COMMENT": true}
)

// hiddenWrite returns the reply refusing write command cmd to a hidden
// post, or "".
func (s *Server) hiddenWrite(cmd string, parts []string) string {
	var p *model.Post
	switch {
	case hiddenFileArg[cmd] && len(parts) > 2:
		p, _ = s.storage.GetPostMetaByCommunityFile(parts[1], parts[2])
	case hiddenPostArg[cmd] > 0 && len(parts) > hiddenPostArg[cmd]:
		if id, err := strconv.ParseUint(parts[hiddenPostArg[cmd]], 10, 64); err == nil {
			p, _ = s.storage.GetPostMeta(id)
		}
	case hiddenCommentArg[cmd] && len(parts) > 1:
		if id, err := strconv.ParseUint(parts[1], 10, 64); err == nil {
			if c, err := s.storage.GetComment(id); err == nil && c != nil {
				p, _ = s.storage.GetPostMeta(c.PostID)
			}
		}
	}
	if p != nil && p.Hidden {
		return "ERR locked\n"
	}
	return ""
}

// lockedAPI returns the reply refusing a write of the Lemmy API, or "".
func (s *Server) lockedAPI(method string, req []byte) string {
	if method != "LockPost" || !s.storage.Communities().AnyLocked() {
		return ""
	}
	var r struct {
		PostID int64 `json:"post_id"`
	}
	if json.Unmarshal(req, &r) != nil || r.PostID <= 0 {
		return ""
	}
	return s.lockedPost(uint64(r.PostID))
}

// handleLockCommunity: LOCK_COMMUNITY <community> <locked_by> [reason...]
// -> OK <id>; <community> * locks every community there is (OK <n>).
func (s *Server) handleLockCommunity(conn net.Conn, parts []string) {
	if len(parts) < 3 {
		conn.Write([]byte("ERR invalid arguments for LOCK_COMMUNITY\n"))
		return
	}
	reg := s.storage.Communities()
	if parts[1] == "*" {
		reason := s.decodeText(strings.Join(parts[3:], " "))
		n := 0
		for _, c := range reg.List() {
			if _, locked := reg.Locked(c.ID); locked {
				continue
			}
			if err := reg.Lock(c.ID, parts[2], reason); err != nil {
				conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
				return
			}
			n++
		}
		log.Printf("[nest.svc] %d communities locked by %s: %s", n, parts[2], reason)
		conn.Write([]byte(fmt.Sprintf("OK %d\n", n)))
		return
	}
	cid, ok := reg.Lookup(parts[1])
	if !ok {
		conn.Write([]byte(fmt.Sprintf("ERR couldnt_find_community %s\n", parts[1])))
		return
	}
	reason := s.decodeText(strings.Join(parts[3:], " "))
	if err := reg.Lock(cid, parts[2], reason); err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	log.Printf("[nest.svc] Community %s (#%d) locked by %s: %s", parts[1], cid, parts[2], reason)
	conn.Write([]byte(fmt.Sprintf("OK %d\n", cid)))
}

// handleUnlockCommunity: UNLOCK_COMMUNITY <community> -> OK <id> <was 0|1>;
// <community> * unlocks every one (OK <n unlocked>).
func (s *Server) handleUnlockCommunity(conn net.Conn, parts []string) {
	if len(parts) < 2 {
		conn.Write([]byte("ERR invalid arguments for UNLOCK_COMMUNITY\n"))
		return
	}
	if parts[1] == "*" {
		reg := s.storage.Communities()
		n := 0
		for _, l := range reg.Locks() {
			if was, err := reg.Unlock(l.CommunityID); err != nil {
				conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
				return
			} else if was {
				n++
			}
		}
		log.Printf("[nest.svc] %d communities unlocked", n)
		conn.Write([]byte(fmt.Sprintf("OK %d\n", n)))
		return
	}
	cid, err := s.resolveCommunityRef(parts[1])
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR couldnt_find_community %s\n", parts[1])))
		return
	}
	was, err := s.storage.Communities().Unlock(cid)
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	if was {
		log.Printf("[nest.svc] Community %s (#%d) unlocked", parts[1], cid)
	}
	conn.Write([]byte(fmt.Sprintf("OK %d %d\n", cid, boolInt(was))))
}

// handleListCommunityLocks: LIST_COMMUNITY_LOCKS -> OK <n>, then n lines:
// id TAB name TAB locked_by TAB published TAB reason.
func (s *Server) handleListCommunityLocks(conn net.Conn) {
	reg := s.storage.Communities()
	locks := reg.Locks()
	var b strings.Builder
	fmt.Fprintf(&b, "OK %d\n", len(locks))
	for _, l := range locks {
		fmt.Fprintf(&b, "%d\t%s\t%s\t%d\t%s\n", l.CommunityID, reg.Name(l.CommunityID), l.LockedBy, l.Published,
			strings.NewReplacer("\t", " ", "\n", " ").Replace(l.Reason))
	}
	conn.Write([]byte(b.String()))
}

// handleRestoreCommunity:
//
//	RESTORE_COMMUNITY <community> <keep_newer:0|1> <dryrun:0|1> <backup_id> <backup_dir>...
//
// makes the posts of the community what the backup has (see
// storage.RestoreCommunity), locked meanwhile, then writes its .DIR from
// them. Replies OK <restored> <purged> <kept> <skipped> <backup_id>
// <records>, then the backup dir and the IDs of the skipped posts, a line
// each.
func (s *Server) handleRestoreCommunity(conn net.Conn, parts []string) {
	if len(parts) < 6 {
		conn.Write([]byte("ERR invalid arguments for RESTORE_COMMUNITY\n"))
		return
	}
	name := parts[1]
	keep, dry := parts[2] == "1", parts[3] == "1"
	backupID, _ := strconv.ParseInt(parts[4], 10, 64)
	dirs, err := storage.ExpandVerifyDirs(parts[5:])
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	reg := s.storage.Communities()
	cid, ok := reg.Lookup(name)
	if !ok {
		conn.Write([]byte(fmt.Sprintf("ERR couldnt_find_community %s\n", name)))
		return
	}

	norm := strings.ToLower(strings.TrimSpace(name))
	s.activeImportsMu.Lock()
	if s.activeImports[norm] {
		s.activeImportsMu.Unlock()
		conn.Write([]byte(fmt.Sprintf("ERR board '%s' is already being imported or restored\n", name)))
		return
	}
	s.activeImports[norm] = true
	s.activeImportsMu.Unlock()
	defer func() {
		s.activeImportsMu.Lock()
		delete(s.activeImports, norm)
		s.activeImportsMu.Unlock()
	}()

	if !dry {
		if _, ok := reg.Locked(cid); !ok {
			if err := reg.Lock(cid, "restore-community", "restoring from a backup"); err != nil {
				conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
				return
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
		conn.Write([]byte(fmt.Sprintf("ERR %v\n", err)))
		return
	}
	records := 0
	if !dry {
		stats, err := importer.SyncDir(s.storage, importer.SyncDirOptions{
			BBSHome: s.cfg.BBSHome, Board: name, IsBig5: s.cfg.IsBig5(),
			Rebuild: true, Discard: true, Users: s.users,
		})
		if err != nil {
			log.Printf("[nest.svc] Restore of %s: posts restored, .DIR not written: %v", name, err)
			conn.Write([]byte(fmt.Sprintf("ERR posts restored but .DIR not written (run sync-dir --rebuild): %v\n", err)))
			return
		}
		records = stats.Updated
		log.Printf("[nest.svc] Restored %s from %s in %v: %d posts restored, %d purged, %d kept, %d skipped, %d records",
			name, res.Dir, time.Since(start).Round(time.Second), res.Restored, res.Purged, res.Kept, len(res.Skipped), records)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "OK %d %d %d %d %d %d\n", res.Restored, res.Purged, res.Kept, len(res.Skipped), res.BackupID, records)
	fmt.Fprintf(&b, "%s\n", res.Dir)
	for _, id := range res.Skipped {
		fmt.Fprintf(&b, "%d\n", id)
	}
	conn.Write([]byte(b.String()))
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
