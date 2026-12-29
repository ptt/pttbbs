// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

import (
	"path/filepath"
	"strings"

	"bof-site/fhdr"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/storage"
)

// Files is daemon.LegacyFiles on the boards/, .BRD and home/ of a BBS.
type Files struct {
	BBSHome string
	IsBig5  bool
	AllPost string // see SyncDirOptions
}

func (f *Files) boards(users model.UserResolver, dry bool) ImportBoardsOptions {
	return ImportBoardsOptions{BBSHome: f.BBSHome, IsBig5: f.IsBig5, Users: users, DryRun: dry}
}

func (f *Files) ImportCommunities(st storage.Storage, users model.UserResolver, dry bool) (*ImportBoardsStats, error) {
	return ImportBoards(st, f.boards(users, dry))
}

func (f *Files) ImportCommunity(st storage.Storage, users model.UserResolver, bid int) (int64, error) {
	return ImportBoardHeader(st, f.boards(users, false), bid)
}

func (f *Files) ImportCommunityLinks(st storage.Storage) (int, error) {
	return ImportBoardLinks(st, f.BBSHome)
}

func (f *Files) ImportPosts(st storage.Storage, users model.UserResolver, o daemon.ImportOptions) (*ImportStats, error) {
	return ImportBoard(st, ImportBoardOptions{
		BBSHome: f.BBSHome, IsBig5: f.IsBig5, Users: users,
		Ctx: o.Ctx, Board: o.Community, RenderTarget: o.RenderTarget, Overwrite: o.Overwrite,
		Limit: o.Limit, Offset: o.Offset, NoMerge: o.NoMerge, CommentdDB: o.CommentdDB,
		LegacyFormat: o.LegacyFormat, DryRun: o.DryRun, Workers: o.Workers, ProgressFn: o.ProgressFn,
	})
}

func (f *Files) ImportPost(st storage.Storage, users model.UserResolver, community, postFile string, restored bool) (*model.Post, error) {
	return importPost(st, ImportBoardOptions{BBSHome: f.BBSHome, Board: community, IsBig5: f.IsBig5, Users: users}, postFile, restored)
}

func (f *Files) ReadPost(community, postFile string) []byte {
	dir, err := LocateBoardDir(f.BBSHome, community)
	if err != nil {
		return nil
	}
	b, err := ReadArticleFile(filepath.Join(dir, filepath.Base(postFile)))
	if err != nil || len(b) == 0 {
		return nil
	}
	return b
}

func (f *Files) PostTitle(file []byte) string {
	_, title := ArticleHeader(file, f.IsBig5)
	return title
}

func (f *Files) SyncRecords(st storage.Storage, users model.UserResolver, o daemon.SyncOptions) (*SyncDirStats, error) {
	return SyncDir(st, SyncDirOptions{
		BBSHome: f.BBSHome, IsBig5: f.IsBig5, AllPost: f.AllPost, Users: users,
		Board: o.Community, DryRun: o.DryRun, Full: o.Full, Prune: o.Prune, AddMissing: o.AddMissing,
		Rebuild: o.Rebuild, Discard: o.Discard, PruneMissing: o.PruneMissing,
	})
}

func (f *Files) MoveArchived(st storage.Storage, community string) (int, error) {
	return MoveArchived(st, f.BBSHome, community)
}

func (f *Files) TouchRecord(community, postFile string, modified int64) error {
	return TouchDirRecord(f.BBSHome, community, postFile, modified)
}

func (f *Files) ModlogPath(community string) string {
	return BoardFile(f.BBSHome, community, "modlog.audit")
}

func (f *Files) ImportModeration(st storage.Storage, community string, reset bool) (ModerationImport, error) {
	return ImportModeration(st, f.BBSHome, community, f.IsBig5, reset)
}

func (f *Files) BanPath(person, community string) string {
	return MutedFile(f.BBSHome, person, community)
}

func (f *Files) ScanBans(lookup func(community string) (int64, bool)) ([]storage.CommunityBan, int, error) {
	return ScanMutedBans(f.BBSHome, f.IsBig5, lookup)
}

// IsBig5 tells what filter_encoding of nest.svc.conf says.
func IsBig5(encoding string) bool {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "big5", "big5-uao", "uao":
		return true
	}
	return false
}

// Codec is of files and fileheader_t both in Big5 (UAO), or both in UTF-8.
func Codec(isBig5 bool) fhdr.Codec {
	return fhdr.Codec{StorageUTF8: !isBig5, MBUTF8: !isBig5}
}
