// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"bof/service/nest/model"
)

// CommunitiesDBName is the file name of the community registry, kept in the
// base data directory (the DataDir of a single engine, or the DataDir of the
// first engine when sharded).
const CommunitiesDBName = "communities.db"

var (
	// ErrCommunityNotFound is returned when a name or ID is not registered.
	ErrCommunityNotFound = errors.New("community not found")
	// ErrCommunityExists is returned when a name is used by another
	// active community.
	ErrCommunityExists = errors.New("community name already in use")
)

// CommunityRegistry keeps the communities (model.Community) and their
// moderators, mirrored from .BRD (see daemon.Server.SyncBoards), and maps
// their names to IDs. It is shared by all shard engines and keeps a full
// copy of the tables in memory.
//
// A community taken down (removed, when its board is deleted; Lemmy's
// RemoveCommunity) keeps its ID and name, so its posts can still be found
// and purged, but its name is free to be used by a new community: BBS board
// names are reused, while Lemmy keeps the name of a removed community.
type CommunityRegistry struct {
	db  *sql.DB
	dir string // where communities.db is

	mu     sync.RWMutex
	byID   map[int64]*model.Community
	byName map[string]int64 // lower-cased name of active communities
	// byBID maps a board slot (BID) to the active community that last
	// mirrored it. It may be stale (see activeByBIDLocked), but a slot
	// that an active community mirrors is always there.
	byBID map[int]int64
	// shardCounts counts the communities (taken-down ones included) of
	// each shard, for assignShard.
	shardCounts map[int]int

	persons personTable // see persons.go

	locks map[int64]CommunityLock // see communitylock.go

	moderation *ModerationStore // moderation.pebble, next to communities.db

	// assignShard chooses the shard of a new community; nil means 0.
	assignShard ShardAssigner
}

func communityKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

const communitySchema = `
	CREATE TABLE IF NOT EXISTS community (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		title TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		category TEXT NOT NULL DEFAULT '',
		flags INTEGER NOT NULL DEFAULT 0,
		bid INTEGER NOT NULL DEFAULT 0,
		group_bid INTEGER NOT NULL DEFAULT 0,
		group_name TEXT NOT NULL DEFAULT '',
		level INTEGER NOT NULL DEFAULT 0,
		post_limit_logins INTEGER NOT NULL DEFAULT 0,
		post_limit_badpost INTEGER NOT NULL DEFAULT 0,
		petition_limit_logins INTEGER NOT NULL DEFAULT 0,
		petition_limit_badpost INTEGER NOT NULL DEFAULT 0,
		fastcomment_pause INTEGER NOT NULL DEFAULT 0,
		moderator_notes TEXT NOT NULL DEFAULT '',
		removed INTEGER NOT NULL DEFAULT 0,
		shard INTEGER NOT NULL DEFAULT 0,
		published INTEGER NOT NULL,
		updated INTEGER NOT NULL DEFAULT 0,
		deleted_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE UNIQUE INDEX IF NOT EXISTS idx_community_active_name
		ON community(name COLLATE NOCASE) WHERE deleted_at = 0;

	-- Lemmy's mod_remove_community: who removed (or restored) a community,
	-- and why, for the modlog.
	CREATE TABLE IF NOT EXISTS mod_remove_community (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		mod_person_id INTEGER NOT NULL DEFAULT 0,
		community_id INTEGER NOT NULL,
		reason TEXT NOT NULL DEFAULT '',
		removed INTEGER NOT NULL DEFAULT 1,
		published INTEGER NOT NULL
	);

	CREATE TABLE IF NOT EXISTS community_moderator (
		community_id INTEGER NOT NULL,
		person_id INTEGER NOT NULL,
		person_name TEXT NOT NULL DEFAULT '',
		published INTEGER NOT NULL,
		PRIMARY KEY (community_id, person_id)
	);

	-- BBS: symbolic links of boards into other groups, mirrored from .BRD.links.
	CREATE TABLE IF NOT EXISTS bbs_community_link (
		group_bid INTEGER NOT NULL,
		target_bid INTEGER NOT NULL,
		published INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (group_bid, target_bid)
	);

	CREATE TABLE IF NOT EXISTS community_follow (
		person_id INTEGER NOT NULL,
		community_id INTEGER NOT NULL,
		published INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (person_id, community_id)
	);
	CREATE INDEX IF NOT EXISTS idx_community_follow_person
		ON community_follow(person_id, published DESC);
`

const communityColumns = `id, name, title, description, category, flags, bid, group_bid, group_name,
	level, post_limit_logins, post_limit_badpost, petition_limit_logins, petition_limit_badpost,
	fastcomment_pause, moderator_notes, removed, shard, published, updated, deleted_at`

// OpenCommunityRegistry opens (or creates) the registry in dataDir.
func OpenCommunityRegistry(dataDir string) (*CommunityRegistry, error) {
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create data dir: %w", err)
	}
	path := filepath.Join(dataDir, CommunitiesDBName)
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, fmt.Errorf("open community registry failed: %w", err)
	}
	// All writes go through r.mu; a single connection avoids SQLITE_BUSY.
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(communitySchema + personSchema + communityLockSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("init community registry schema failed: %w", err)
	}

	r := &CommunityRegistry{
		db:          db,
		dir:         dataDir,
		byID:        make(map[int64]*model.Community),
		byName:      make(map[string]int64),
		byBID:       make(map[int]int64),
		shardCounts: make(map[int]int),
		locks:       make(map[int64]CommunityLock),
	}
	if err := r.load(); err != nil {
		db.Close()
		return nil, fmt.Errorf("load community registry failed: %w", err)
	}
	if r.moderation, err = OpenModerationStore(dataDir); err != nil {
		db.Close()
		return nil, err
	}
	return r, nil
}

func (r *CommunityRegistry) load() error {
	rows, err := r.db.Query(`SELECT ` + communityColumns + ` FROM community`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		c := &model.Community{}
		var removed int
		if err := rows.Scan(&c.ID, &c.Name, &c.Title, &c.Description, &c.Category, &c.Flags, &c.BID, &c.GroupBID, &c.Group,
			&c.Level, &c.PostLimitLogins, &c.PostLimitBadpost, &c.PetitionLimitLogins, &c.PetitionLimitBadpost,
			&c.FastCommentPause, &c.ModeratorNotes, &removed, &c.Shard, &c.Published, &c.Updated, &c.DeletedAt); err != nil {
			return err
		}
		// deleted_at is when it was taken down either way; removed tells
		// which.
		c.Removed = removed != 0
		c.Deleted = c.DeletedAt != 0 && !c.Removed
		c.Derive()
		r.byID[c.ID] = c
		r.shardCounts[c.Shard]++
		if !c.DeletedOrRemoved() {
			r.byName[communityKey(c.Name)] = c.ID
			if c.BID != 0 {
				r.byBID[c.BID] = c.ID
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	mrows, err := r.db.Query(`SELECT community_id, person_id, person_name, published FROM community_moderator ORDER BY community_id, person_id`)
	if err != nil {
		return err
	}
	defer mrows.Close()
	for mrows.Next() {
		var m model.CommunityModerator
		var pid int64
		if err := mrows.Scan(&m.CommunityID, &pid, &m.PersonName, &m.Published); err != nil {
			return err
		}
		m.PersonID = model.NormPerson(model.PersonID(uint64(pid)))
		if c, ok := r.byID[m.CommunityID]; ok {
			c.Moderators = append(c.Moderators, m)
		}
	}
	for _, c := range r.byID {
		model.SortModerators(c.Moderators)
	}
	if err := mrows.Err(); err != nil {
		return err
	}
	if err := r.loadLocks(); err != nil {
		return err
	}
	return r.loadPersons()
}

// Close closes the registry database.
func (r *CommunityRegistry) Close() error {
	err := r.moderation.Close()
	if cerr := r.db.Close(); cerr != nil {
		err = cerr
	}
	return err
}

// Moderation returns the modlog and the reports (moderation.pebble).
func (r *CommunityRegistry) Moderation() *ModerationStore {
	return r.moderation
}

// Dir returns the directory that holds communities.db.
func (r *CommunityRegistry) Dir() string {
	return r.dir
}

// Backup writes a consistent copy of communities.db to path (VACUUM INTO,
// safe while the service runs). Holding r.mu keeps registry writes out.
func (r *CommunityRegistry) Backup(path string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.db.Exec(`VACUUM INTO ?`, path)
	return err
}

func copyCommunity(c *model.Community) model.Community {
	cp := *c
	cp.Moderators = append([]model.CommunityModerator(nil), c.Moderators...)
	return cp
}

// Lookup returns the ID of the active community with the given name
// (case-insensitive).
func (r *CommunityRegistry) Lookup(name string) (int64, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.byName[communityKey(name)]
	return id, ok
}

// ShardAssigner chooses the shard of a new community from its name and ID,
// given the number of communities (taken-down ones included) already on
// each shard.
type ShardAssigner func(name string, id int64, communities map[int]int) int

// SetShardAssigner sets how the shard of a new community is chosen. The
// shard is stored with the community and only changes when the community
// is moved, so renaming a community, or changing how new ones are
// assigned, does not move it. Without an assigner, communities are on
// shard 0.
func (r *CommunityRegistry) SetShardAssigner(assign ShardAssigner) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.assignShard = assign
}

// Shard returns the shard of the community id (including taken-down
// ones).
func (r *CommunityRegistry) Shard(id int64) (int, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if c, ok := r.byID[id]; ok {
		return c.Shard, true
	}
	return 0, false
}

// SetShard records that the community id is now on shard; the caller moves
// its posts.
func (r *CommunityRegistry) SetShard(id int64, shard int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.byID[id]
	if !ok {
		return fmt.Errorf("%w: #%d", ErrCommunityNotFound, id)
	}
	now := time.Now().Unix()
	if _, err := r.db.Exec(`UPDATE community SET shard = ?, updated = ? WHERE id = ?`, shard, now, id); err != nil {
		return fmt.Errorf("set shard of community #%d failed: %w", id, err)
	}
	r.shardCounts[c.Shard]--
	r.shardCounts[shard]++
	c.Shard = shard
	c.Updated = now
	return nil
}

// activeByBIDLocked returns the active community that mirrors the board
// slot bid, or nil; r.mu must be held. byBID is kept up to date when a
// community mirrors a slot, but not when it is taken down, purged or moves
// to another slot, so such a stale entry is checked here, and the
// communities scanned then for another one on the same slot (which can
// only happen while .BRD and nest.svc disagree).
func (r *CommunityRegistry) activeByBIDLocked(bid int) *model.Community {
	id, ok := r.byBID[bid]
	if !ok {
		return nil
	}
	if c := r.byID[id]; c != nil && c.BID == bid && !c.DeletedOrRemoved() {
		return c
	}
	delete(r.byBID, bid)
	for _, c := range r.byID {
		if c.BID == bid && !c.DeletedOrRemoved() {
			r.byBID[bid] = c.ID
			return c
		}
	}
	return nil
}

// insertLocked registers a new community named name, on the shard that
// assignShard chooses; r.mu must be held.
func (r *CommunityRegistry) insertLocked(name string, now int64) (*model.Community, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO community (name, published) VALUES (?, ?)`, name, now)
	if err != nil {
		return nil, fmt.Errorf("register community %s failed: %w", name, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	shard := 0
	if r.assignShard != nil {
		counts := make(map[int]int, len(r.shardCounts))
		for s, n := range r.shardCounts {
			counts[s] = n
		}
		shard = r.assignShard(name, id, counts)
	}
	if _, err := tx.Exec(`UPDATE community SET shard = ? WHERE id = ?`, shard, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	c := &model.Community{ID: id, Name: name, Shard: shard, Published: now}
	r.byID[id] = c
	r.byName[communityKey(name)] = id
	r.shardCounts[shard]++
	return c, nil
}

// Ensure returns the ID of the active community with the given name,
// registering a new community if there is none.
func (r *CommunityRegistry) Ensure(name string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, fmt.Errorf("community name required")
	}
	if id, ok := r.Lookup(name); ok {
		return id, nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if id, ok := r.byName[communityKey(name)]; ok {
		return id, nil
	}
	c, err := r.insertLocked(name, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return c.ID, nil
}

// Upsert mirrors a board header: it sets the fields of the active
// community named in.Name (registering it if needed) from in, and replaces
// its moderators with in.Moderators, and returns its ID. The name keeps
// the case it is registered with (renaming is done by Rename), and the
// description is only changed if in.Description is not empty, as .BRD has
// none. It does not register a new community for a board (in.BID) that
// another active community mirrors.
func (r *CommunityRegistry) Upsert(in *model.Community) (int64, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return 0, fmt.Errorf("community name required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now().Unix()
	var c *model.Community
	if id, ok := r.byName[communityKey(name)]; ok {
		c = r.byID[id]
	} else {
		// A board renamed in .BRD but not in nest.svc must not become a
		// second community: the board (bid) already has one.
		if in.BID != 0 {
			if other := r.activeByBIDLocked(in.BID); other != nil {
				return 0, fmt.Errorf("%w: board #%d is community %s (#%d); rename or remove it first",
					ErrCommunityExists, in.BID, other.Name, other.ID)
			}
		}
		var err error
		if c, err = r.insertLocked(name, now); err != nil {
			return 0, err
		}
	}

	updated := copyCommunity(c)
	updated.Title = in.Title
	if in.Description != "" {
		updated.Description = in.Description
	}
	updated.Category = in.Category
	updated.Flags = in.Flags
	updated.BID = in.BID
	updated.GroupBID = in.GroupBID
	updated.Group = in.Group
	updated.Level = in.Level
	updated.PostLimitLogins = in.PostLimitLogins
	updated.PostLimitBadpost = in.PostLimitBadpost
	updated.PetitionLimitLogins = in.PetitionLimitLogins
	updated.PetitionLimitBadpost = in.PetitionLimitBadpost
	updated.FastCommentPause = in.FastCommentPause
	updated.ModeratorNotes = in.ModeratorNotes
	updated.Updated = now
	updated.Derive()

	// Moderators keep when nest.svc first saw them.
	since := make(map[model.PersonID]int64, len(c.Moderators))
	for _, m := range c.Moderators {
		since[m.PersonID] = m.Published
	}
	seen := make(map[model.PersonID]bool)
	updated.Moderators = nil
	for _, m := range in.Moderators {
		if m.PersonID == 0 || seen[m.PersonID] {
			continue
		}
		seen[m.PersonID] = true
		m.CommunityID = c.ID
		if p, ok := since[m.PersonID]; ok {
			m.Published = p
		} else {
			m.Published = now
		}
		updated.Moderators = append(updated.Moderators, m)
	}
	model.SortModerators(updated.Moderators)

	// Nothing to write if the board header has not changed: all of .BRD is
	// mirrored again whenever it is written (see daemon.Server.SyncBoards).
	if sameMirror(c, &updated) {
		return c.ID, nil
	}

	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE community SET title = ?, description = ?, category = ?, flags = ?, bid = ?, group_bid = ?,
		group_name = ?, level = ?, post_limit_logins = ?, post_limit_badpost = ?, petition_limit_logins = ?,
		petition_limit_badpost = ?, fastcomment_pause = ?, moderator_notes = ?, updated = ? WHERE id = ?`,
		updated.Title, updated.Description, updated.Category, updated.Flags, updated.BID, updated.GroupBID,
		updated.Group, updated.Level, updated.PostLimitLogins, updated.PostLimitBadpost, updated.PetitionLimitLogins,
		updated.PetitionLimitBadpost, updated.FastCommentPause, updated.ModeratorNotes, updated.Updated, c.ID); err != nil {
		return 0, fmt.Errorf("update community %s failed: %w", name, err)
	}
	if _, err := tx.Exec(`DELETE FROM community_moderator WHERE community_id = ?`, c.ID); err != nil {
		return 0, err
	}
	for _, m := range updated.Moderators {
		if _, err := tx.Exec(`INSERT INTO community_moderator (community_id, person_id, person_name, published) VALUES (?, ?, ?, ?)`,
			c.ID, int64(m.PersonID), m.PersonName, m.Published); err != nil {
			return 0, fmt.Errorf("set moderators of %s failed: %w", name, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	*c = updated
	if c.BID != 0 && !c.DeletedOrRemoved() {
		r.byBID[c.BID] = c.ID
	}
	return c.ID, nil
}

// sameMirror reports whether a and b have the same fields that Upsert
// mirrors from the board header.
func sameMirror(a, b *model.Community) bool {
	if a.Title != b.Title || a.Description != b.Description || a.Category != b.Category ||
		a.Flags != b.Flags || a.BID != b.BID || a.GroupBID != b.GroupBID || a.Group != b.Group ||
		a.Level != b.Level || a.PostLimitLogins != b.PostLimitLogins ||
		a.PostLimitBadpost != b.PostLimitBadpost || a.PetitionLimitLogins != b.PetitionLimitLogins ||
		a.PetitionLimitBadpost != b.PetitionLimitBadpost || a.FastCommentPause != b.FastCommentPause ||
		a.ModeratorNotes != b.ModeratorNotes || len(a.Moderators) != len(b.Moderators) {
		return false
	}
	for i := range a.Moderators {
		if a.Moderators[i].PersonID != b.Moderators[i].PersonID ||
			a.Moderators[i].PersonName != b.Moderators[i].PersonName {
			return false
		}
	}
	return true
}

// Name returns the name of the community with the given ID, including
// taken-down ones, or "" if the ID is unknown.
func (r *CommunityRegistry) Name(id int64) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if c, ok := r.byID[id]; ok {
		return c.Name
	}
	return ""
}

// Get returns a copy of the community id (with its moderators).
func (r *CommunityRegistry) Get(id int64) (model.Community, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if c, ok := r.byID[id]; ok {
		return copyCommunity(c), true
	}
	return model.Community{}, false
}

// GetByName returns a copy of the active community with the given name.
func (r *CommunityRegistry) GetByName(name string) (model.Community, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if id, ok := r.byName[communityKey(name)]; ok {
		return copyCommunity(r.byID[id]), true
	}
	return model.Community{}, false
}

// Active reports whether id is a registered community that is not taken
// down (deleted or removed).
func (r *CommunityRegistry) Active(id int64) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.byID[id]
	return ok && !c.DeletedOrRemoved()
}

// LowerPublished moves the creation time of community id back to ts if ts
// is earlier (and set), e.g. to its oldest post for a community imported
// from a board (.BRD has no creation time); it reports whether it did.
func (r *CommunityRegistry) LowerPublished(id, ts int64) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.byID[id]
	if !ok || ts <= 0 || ts >= c.Published {
		return false, nil
	}
	if _, err := r.db.Exec(`UPDATE community SET published = ? WHERE id = ?`, ts, id); err != nil {
		return false, fmt.Errorf("set published of community %s failed: %w", c.Name, err)
	}
	c.Published = ts
	return true, nil
}

// Rename changes the name of the active community oldName to newName and
// returns its ID. It fails if newName is used by another active community.
// Changing only the case of the name is allowed.
func (r *CommunityRegistry) Rename(oldName, newName string) (int64, error) {
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return 0, fmt.Errorf("new community name required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	oldKey, newKey := communityKey(oldName), communityKey(newName)
	id, ok := r.byName[oldKey]
	if !ok {
		return 0, fmt.Errorf("%w: %s", ErrCommunityNotFound, oldName)
	}
	if other, taken := r.byName[newKey]; taken && other != id {
		return 0, fmt.Errorf("%w: %s", ErrCommunityExists, newName)
	}
	now := time.Now().Unix()
	if _, err := r.db.Exec(`UPDATE community SET name = ?, updated = ? WHERE id = ?`, newName, now, id); err != nil {
		return 0, fmt.Errorf("rename community %s failed: %w", oldName, err)
	}
	delete(r.byName, oldKey)
	r.byName[newKey] = id
	r.byID[id].Name = newName
	r.byID[id].Updated = now
	return id, nil
}

// RemoveCommunity takes the active community name down as the site does
// (Lemmy's RemoveCommunity, by an admin, as mbbsd does when a board is
// deleted), recording mod and reason as Lemmy's modlog does
// (mod_remove_community), and returns its ID. Its posts keep the ID, and
// the name can be registered again by a new community (with a new ID).
// Unlike Lemmy, it cannot be restored (removed: false), as the name may
// have been taken by then.
func (r *CommunityRegistry) RemoveCommunity(name string, mod model.PersonID, reason string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := communityKey(name)
	id, ok := r.byName[key]
	if !ok {
		return 0, fmt.Errorf("%w: %s", ErrCommunityNotFound, name)
	}
	now := time.Now().Unix()
	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE community SET removed = 1, deleted_at = ?, updated = ? WHERE id = ?`, now, now, id); err != nil {
		return 0, fmt.Errorf("remove community %s failed: %w", name, err)
	}
	if _, err := tx.Exec(`INSERT INTO mod_remove_community (mod_person_id, community_id, reason, removed, published) VALUES (?, ?, ?, 1, ?)`,
		int64(mod), id, reason, now); err != nil {
		return 0, fmt.Errorf("remove community %s failed: %w", name, err)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	delete(r.byName, key)
	r.byID[id].Removed = true
	r.byID[id].Deleted = false
	r.byID[id].DeletedAt = now
	r.byID[id].Updated = now
	return id, nil
}

// ModRemoveCommunity is a row of Lemmy's mod_remove_community: who removed
// a community, when and why.
type ModRemoveCommunity struct {
	ID          int64
	ModPersonID model.PersonID
	CommunityID int64
	Reason      string
	Removed     bool
	Published   int64
}

// ModRemoveCommunities returns the removals of the community id, oldest
// first.
func (r *CommunityRegistry) ModRemoveCommunities(id int64) ([]ModRemoveCommunity, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rows, err := r.db.Query(`SELECT id, mod_person_id, community_id, reason, removed, published
		FROM mod_remove_community WHERE community_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []ModRemoveCommunity
	for rows.Next() {
		var m ModRemoveCommunity
		var mod int64
		var removed int
		if err := rows.Scan(&m.ID, &mod, &m.CommunityID, &m.Reason, &removed, &m.Published); err != nil {
			return nil, err
		}
		m.ModPersonID = model.NormPerson(model.PersonID(mod))
		m.Removed = removed != 0
		list = append(list, m)
	}
	return list, rows.Err()
}

// Purge permanently removes the community id (and its moderators and its
// modlog) from the registry (Lemmy's PurgeCommunity). The caller is
// responsible for removing its posts first.
func (r *CommunityRegistry) Purge(id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	c, ok := r.byID[id]
	if !ok {
		return fmt.Errorf("%w: #%d", ErrCommunityNotFound, id)
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM community_moderator WHERE community_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM mod_remove_community WHERE community_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM bbs_community_lock WHERE community_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM community WHERE id = ?`, id); err != nil {
		return fmt.Errorf("remove community #%d failed: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if !c.DeletedOrRemoved() {
		delete(r.byName, communityKey(c.Name))
	}
	delete(r.byID, id)
	delete(r.locks, id)
	r.shardCounts[c.Shard]--
	return nil
}

// List returns all registered communities (including taken-down ones)
// ordered by ID.
func (r *CommunityRegistry) List() []model.Community {
	r.mu.RLock()
	defer r.mu.RUnlock()
	list := make([]model.Community, 0, len(r.byID))
	for _, c := range r.byID {
		list = append(list, copyCommunity(c))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

// CommunityLink is a board link (group_bid -> target_bid), mirrored from
// $BBSHOME/.BRD.links.
type CommunityLink struct {
	GroupBID  int
	TargetBID int
	Published int64
}

// ReplaceLinks replaces all mirrored board links in one transaction.
func (r *CommunityRegistry) ReplaceLinks(links []CommunityLink) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM bbs_community_link`); err != nil {
		return err
	}
	for _, l := range links {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO bbs_community_link (group_bid, target_bid, published) VALUES (?, ?, ?)`,
			l.GroupBID, l.TargetBID, l.Published); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListLinks returns all mirrored board links ordered by (group_bid, target_bid).
func (r *CommunityRegistry) ListLinks() ([]CommunityLink, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	rows, err := r.db.Query(`SELECT group_bid, target_bid, published FROM bbs_community_link ORDER BY group_bid, target_bid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []CommunityLink
	for rows.Next() {
		var l CommunityLink
		if err := rows.Scan(&l.GroupBID, &l.TargetBID, &l.Published); err != nil {
			return nil, err
		}
		list = append(list, l)
	}
	return list, rows.Err()
}

// Follow records or removes a person's follow on a community.
func (r *CommunityRegistry) Follow(personID, communityID int64, follow bool, now int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if follow {
		_, err := r.db.Exec(
			`INSERT INTO community_follow (person_id, community_id, published) VALUES (?, ?, ?)
			 ON CONFLICT(person_id, community_id) DO UPDATE SET published = excluded.published`,
			personID, communityID, now,
		)
		return err
	}
	_, err := r.db.Exec(`DELETE FROM community_follow WHERE person_id = ? AND community_id = ?`, personID, communityID)
	return err
}

// ListFollows returns community IDs followed by personID, newest first.
func (r *CommunityRegistry) ListFollows(personID int64) ([]int64, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rows, err := r.db.Query(
		`SELECT community_id FROM community_follow WHERE person_id = ? ORDER BY published DESC`,
		personID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// FixCommunityPublished moves the creation time (published) of the named
// communities (all if none) back to their oldest post: .BRD keeps no time
// a board was created, so imported communities had the import time. It
// returns how many communities it checked and how many it changed.
func FixCommunityPublished(st Storage, names ...string) (checked, fixed int, err error) {
	reg := st.Communities()
	var ids []int64
	if len(names) == 0 {
		for _, c := range reg.List() {
			ids = append(ids, c.ID)
		}
	}
	for _, name := range names {
		if id, ok := reg.Lookup(name); ok {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		posts, err := st.QueryPosts(PostQuery{CommunityIDs: []int64{id}, Sort: SortOld, Archived: true, Limit: 1})
		if err != nil {
			return checked, fixed, err
		}
		checked++
		if len(posts) == 0 {
			continue
		}
		changed, err := reg.LowerPublished(id, posts[0].CreatedAt)
		if err != nil {
			return checked, fixed, err
		}
		if changed {
			fixed++
		}
	}
	return checked, fixed, nil
}
