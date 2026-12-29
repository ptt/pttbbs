// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"testing"

	"bof/service/nest/model"
)

// Sync syncs only the DBs written since the last sync, and its own sync
// record does not count as a write.
func TestEngineSync(t *testing.T) {
	e, err := OpenEngine(testEngineConfig(t.TempDir()))
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer e.Close()
	if _, err := e.CreatePost(&model.Post{
		Community: "testboard", PostFile: "M.1.A.001", Title: "t",
		CreatorName: "author", CreatedAt: 1727800000, Content: "body",
	}); err != nil {
		t.Fatalf("CreatePost: %v", err)
	}
	wal := func() uint64 { return e.postsDB.Metrics().WAL.BytesIn }
	before := wal()
	if err := e.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	synced := wal()
	if synced == before || e.syncedWAL[0] != synced {
		t.Fatalf("posts not synced: WAL %d -> %d, synced %d", before, synced, e.syncedWAL[0])
	}
	if err := e.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if wal() != synced {
		t.Fatalf("idle Sync wrote to the WAL: %d -> %d", synced, wal())
	}
	e.Close()
	if err := e.Sync(); err != nil {
		t.Fatalf("Sync after Close: %v", err)
	}
}
