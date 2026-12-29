// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"path/filepath"

	"bof/service/nest/model"
	"bof/service/nest/storage"
)

// noLegacy is of a site without files, with a directory for those written.
type noLegacy struct{ dir string }

func (noLegacy) ImportCommunities(storage.Storage, model.UserResolver, bool) (*CommunitiesStats, error) {
	return &CommunitiesStats{}, nil
}

func (noLegacy) ImportCommunity(storage.Storage, model.UserResolver, int) (int64, error) {
	return 0, ErrUnknownCommunity
}

func (noLegacy) ImportCommunityLinks(storage.Storage) (int, error) { return 0, nil }

func (noLegacy) ImportPosts(storage.Storage, model.UserResolver, ImportOptions) (*ImportStats, error) {
	return nil, ErrUnknownCommunity
}

func (noLegacy) ImportPost(storage.Storage, model.UserResolver, string, string, bool) (*model.Post, error) {
	return nil, ErrPostNotFound
}

func (noLegacy) ReadPost(string, string) []byte { return nil }
func (noLegacy) PostTitle([]byte) string        { return "" }

func (noLegacy) SyncRecords(storage.Storage, model.UserResolver, SyncOptions) (*SyncStats, error) {
	return nil, ErrUnknownCommunity
}

func (noLegacy) MoveArchived(storage.Storage, string) (int, error) { return 0, nil }
func (noLegacy) TouchRecord(string, string, int64) error           { return ErrPostNotFound }

func (l noLegacy) ModlogPath(community string) string {
	return filepath.Join(l.dir, community, "modlog")
}

func (noLegacy) ImportModeration(storage.Storage, string, bool) (ModerationStats, error) {
	return ModerationStats{}, ErrUnknownCommunity
}

func (l noLegacy) BanPath(person, community string) string {
	return filepath.Join(l.dir, person, "bans", community)
}

func (noLegacy) ScanBans(func(string) (int64, bool)) ([]storage.CommunityBan, int, error) {
	return nil, 0, nil
}
