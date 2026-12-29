// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"errors"
	"time"

	"bof/service/nest/model"
	"bof/service/nest/storage"
)

// LegacyFiles are the communities and posts as files, as the site had them
// before nest.svc: it knows where they are, their records and encoding.
type LegacyFiles interface {
	// ImportCommunities mirrors every community of the site.
	ImportCommunities(st storage.Storage, users model.UserResolver, dry bool) (*CommunitiesStats, error)
	// ImportCommunity mirrors the one of BBSBoardID bid; id is 0 if none.
	ImportCommunity(st storage.Storage, users model.UserResolver, bid int) (id int64, err error)
	// ImportCommunityLinks mirrors the links to communities.
	ImportCommunityLinks(st storage.Storage) (int, error)

	// ImportPosts imports the posts of o.Community.
	ImportPosts(st storage.Storage, users model.UserResolver, o ImportOptions) (*ImportStats, error)
	// ImportPost imports one, or gives ErrPostNotFound. restored tells that
	// its file was put back, whatever its record says.
	ImportPost(st storage.Storage, users model.UserResolver, community, postFile string, restored bool) (*model.Post, error)
	// ReadPost is the file of a post, nil if none.
	ReadPost(community, postFile string) []byte
	// PostTitle is the title that such a file says, "" if none.
	PostTitle(file []byte) string

	// SyncRecords writes the list of posts of o.Community from st.
	SyncRecords(st storage.Storage, users model.UserResolver, o SyncOptions) (*SyncStats, error)
	// MoveArchived moves the records of archived posts out of that list, and
	// tells how many left it.
	MoveArchived(st storage.Storage, community string) (int, error)
	// TouchRecord sets when a post was modified in that list.
	TouchRecord(community, postFile string, modified int64) error

	// ModlogPath is where the text of the modlog of community is.
	ModlogPath(community string) string
	// ImportModeration imports the modlog and the reports of community,
	// each once; with reset, the modlog again.
	ImportModeration(st storage.Storage, community string, reset bool) (ModerationStats, error)
	// BanPath is where the site reads the ban of person from community.
	BanPath(person, community string) string
	// ScanBans are the bans in effect in those files; skipped are those of
	// communities that lookup does not know.
	ScanBans(lookup func(community string) (int64, bool)) (bans []storage.CommunityBan, skipped int, err error)
}

var (
	// ErrPostNotFound is of a post neither listed nor with a file.
	ErrPostNotFound = errors.New("post not found")
	// ErrUnknownCommunity is of a community that nest.svc does not have,
	// whose files it must not touch.
	ErrUnknownCommunity = errors.New("unknown community")
	// ErrNoLegacyFiles is returned by NoLegacyFiles for legacy import/sync ops.
	ErrNoLegacyFiles = errors.New("no legacy files backend configured")
)

// NoLegacyFiles is a LegacyFiles for standalone sites without BBS files.
type NoLegacyFiles struct{}

func (NoLegacyFiles) ImportCommunities(storage.Storage, model.UserResolver, bool) (*CommunitiesStats, error) {
	return nil, ErrNoLegacyFiles
}
func (NoLegacyFiles) ImportCommunity(storage.Storage, model.UserResolver, int) (int64, error) {
	return 0, ErrNoLegacyFiles
}
func (NoLegacyFiles) ImportCommunityLinks(storage.Storage) (int, error) { return 0, ErrNoLegacyFiles }
func (NoLegacyFiles) ImportPosts(storage.Storage, model.UserResolver, ImportOptions) (*ImportStats, error) {
	return nil, ErrNoLegacyFiles
}
func (NoLegacyFiles) ImportPost(storage.Storage, model.UserResolver, string, string, bool) (*model.Post, error) {
	return nil, ErrPostNotFound
}
func (NoLegacyFiles) ReadPost(string, string) []byte { return nil }
func (NoLegacyFiles) PostTitle([]byte) string        { return "" }
func (NoLegacyFiles) SyncRecords(storage.Storage, model.UserResolver, SyncOptions) (*SyncStats, error) {
	return nil, ErrNoLegacyFiles
}
func (NoLegacyFiles) MoveArchived(storage.Storage, string) (int, error) { return 0, ErrNoLegacyFiles }
func (NoLegacyFiles) TouchRecord(string, string, int64) error           { return nil }
func (NoLegacyFiles) ModlogPath(string) string                          { return "" }
func (NoLegacyFiles) ImportModeration(storage.Storage, string, bool) (ModerationStats, error) {
	return ModerationStats{}, ErrNoLegacyFiles
}
func (NoLegacyFiles) BanPath(string, string) string { return "" }
func (NoLegacyFiles) ScanBans(func(string) (int64, bool)) ([]storage.CommunityBan, int, error) {
	return nil, 0, nil
}

// CommunitiesStats tells what ImportCommunities did.
type CommunitiesStats struct {
	Records  int // of the site
	Upserted int // communities upserted (or that would be, in a dry run)
	Skipped  int // empty records
	Failed   int // that could not be upserted (see Errors)
	Errors   []string
}

// ImportOptions are those of BBS_IMPORT_BOARD.
type ImportOptions struct {
	Ctx          context.Context
	Community    string
	RenderTarget string
	Overwrite    bool
	Limit        int
	Offset       int
	NoMerge      bool
	CommentdDB   string
	LegacyFormat bool
	DryRun       bool
	Workers      int
	ProgressFn   func(current, total int)
}

// ImportStats tells what ImportPosts did.
type ImportStats struct {
	TotalRecords     int
	ValidPosts       int
	PostsImported    int
	CommentsImported int
	CrosspostsLogged int
	DeletedImported  int // records of deleted posts imported as such
	DeletedMarked    int // posts of nest.svc marked deleted, as their records are
	MissingFiles     int // records whose file is gone, skipped
	Errors           int
	ErrorDetails     []string
	Elapsed          time.Duration
}

// SyncOptions tell what SyncRecords writes; without any, only the votes and
// comments of the records of posts that nest.svc knows.
type SyncOptions struct {
	Community    string
	DryRun       bool
	Full         bool // rewrite those records from the posts alone
	Prune        bool // remove the records of deleted posts
	AddMissing   bool // add records of posts that have none
	Rebuild      bool // all purely from nest.svc, the missing files too
	Discard      bool // with Rebuild: drop the records nest.svc has no post of
	PruneMissing bool // remove records with neither a post nor a file
}

// SyncStats tells what SyncRecords did (or, in a dry run, would do).
type SyncStats struct {
	Records     int // that there were
	Matched     int // of posts known by nest.svc
	Updated     int
	Pruned      int
	Added       int
	AddedNoFile int // added whose file is not there
	Rendered    int // files rendered (Rebuild)
	Imported    int // posts imported from old records (Rebuild)
	Kept        int // records kept as their posts could not be imported (Rebuild)
	// The records removed by PruneMissing.
	PrunedMissing []PrunedRecord
}

// PrunedRecord is a record removed by PruneMissing; owner and title in UTF-8.
type PrunedRecord struct {
	File, Owner, Title string
}

// ModerationStats tells what ImportModeration did. Modlog and Reports are -1
// if they had been imported before.
type ModerationStats struct {
	Modlog        int
	Reports       int
	ReportsNoPost int // reports whose post nest.svc does not have
}
