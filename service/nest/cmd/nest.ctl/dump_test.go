// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pttbbs/nest/model"
	"pttbbs/nest/storage"
)

// Without -dir, dump asks nest.svc for a checkpoint, dumps it and removes it.
func TestDumpCheckpoint(t *testing.T) {
	tmp := t.TempDir()
	e, err := storage.OpenEngine(storage.Config{DataDir: filepath.Join(tmp, "db"), CacheDir: filepath.Join(tmp, "cache"),
		CacheSizeMB: 16, FlushSeconds: 3600, FilterEncoding: "utf-8"})
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer e.Close()
	if _, err := e.CreatePost(&model.Post{Community: "Test", PostFile: "M.1727800000.A.001", Title: "hello",
		CreatorName: "author", CreatedAt: 1727800000, Content: "body"}); err != nil {
		t.Fatalf("CreatePost: %v", err)
	}

	// A fake nest.svc answering PING and BACKUP <name> like daemon.Server.
	sock := filepath.Join(tmp, "nest.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var backups []string
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadString('\n')
			f := strings.Fields(line)
			switch {
			case len(f) == 1 && f[0] == "PING":
				c.Write([]byte("PONG\n"))
			case len(f) == 2 && f[0] == "BACKUP":
				dirs, err := e.Backup(f[1])
				if err != nil {
					fmt.Fprintf(c, "ERR %v\n", err)
				} else {
					backups = append(backups, dirs...)
					fmt.Fprintf(c, "OK 1 %d\n%s\n", len(dirs), strings.Join(dirs, "\n"))
				}
			}
			c.Close()
		}
	}()
	old := *flagSocket
	*flagSocket = sock
	defer func() { *flagSocket = old }()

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
