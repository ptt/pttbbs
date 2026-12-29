// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/svctext"
	"bof/service/nest/model"
	"bof/service/nest/storage"
)

// Without -dir, dump asks nest.svc for a checkpoint, dumps it and removes it.
func TestDumpCheckpoint(t *testing.T) {
	tmp := t.TempDir()
	e, err := storage.OpenEngine(storage.Config{DataDir: filepath.Join(tmp, "db"), CacheDir: filepath.Join(tmp, "cache"),
		CacheSizeMB: 16, FlushSeconds: 3600, Codec: svctext.UTF8{}})
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer e.Close()
	if _, err := e.CreatePost(&model.Post{Community: "Test", PostFile: "M.1727800000.A.001", Title: "hello",
		CreatorName: "author", CreatedAt: 1727800000, Content: "body"}); err != nil {
		t.Fatalf("CreatePost: %v", err)
	}

	var backups []string
	fakeDaemon(t, func(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
		if cmd != "BACKUP" {
			t.Errorf("unexpected %s", cmd)
		}
		dirs, err := e.Backup(r.Text("name"))
		backups = append(backups, dirs...)
		return svcmsg.Fields("ms", 1, "path", dirs), err
	})

	var out bytes.Buffer
	if rc := runDump([]string{"Test"}, &out); rc != 0 {
		t.Fatalf("runDump = %d", rc)
	}
	if !strings.Contains(out.String(), `"type":"post","community":"Test"`) || strings.Count(out.String(), "\n") != 1 {
		t.Errorf("dump = %q", out.String())
	}
	if len(backups) != 1 || !strings.HasPrefix(filepath.Base(backups[0]), "dump-") {
		t.Fatalf("checkpoints = %v", backups)
	}
	if _, err := os.Stat(backups[0]); !os.IsNotExist(err) {
		t.Errorf("checkpoint %s not removed: %v", backups[0], err)
	}
}
