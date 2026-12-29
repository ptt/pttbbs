// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"errors"
	"path/filepath"
	"testing"

	"bof/lib/svctext"
	"bof/service/nest/client"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
	"bof/siteapi/test"
)

// Every command answers, without the fields it needs too.
func TestCommandsWithoutFields(t *testing.T) {
	dir := t.TempDir()
	st, err := storage.OpenEngine(storage.Config{Codec: sitetest.Big5{}, BBSHome: dir, Files: sitetest.PostFiles(dir), DataDir: filepath.Join(dir, "data"), CacheDir: "boards", CacheSizeMB: 16})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := NewServer(ServerConfig{BBSHome: dir, UnixSocket: filepath.Join(dir, "nest.sock"), Legacy: noLegacy{dir}, Codec: svctext.UTF8{}}, st)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	c := &client.Client{Socket: s.cfg.UnixSocket}
	ask := func(cmd string) string {
		_, err := c.Call(cmd)
		var e *client.Error
		if err != nil && !errors.As(err, &e) {
			t.Errorf("%s: %v", cmd, err)
		}
		if e == nil {
			return ""
		}
		return e.Name
	}
	for cmd, spec := range commands {
		if got := ask(cmd); got == "unknown_command" || spec.need != nil && got != badField {
			t.Errorf("%s: %q", cmd, got)
		}
	}
	for cmd := range s.rpc.Streams {
		got := ask(cmd)
		if cmd == protocol.CmdBBSCountPersons {
			if got != "" {
				t.Errorf("%s: %q", cmd, got)
			}
			continue
		}
		if got != badField {
			t.Errorf("%s: %q", cmd, got)
		}
	}
	if got := ask("NO_SUCH"); got != "unknown_command" {
		t.Errorf("NO_SUCH: %q", got)
	}
}

// An archived post takes no comments, votes or edits, but is deleted.
func TestArchivedRefuses(t *testing.T) {
	refused := map[string]bool{
		protocol.CmdCreateComment: true, protocol.CmdEditComment: true, protocol.CmdEditPost: true,
		protocol.CmdCreatePostLike: true, // a vote for a comment: storage.ErrLocked
	}
	for cmd, spec := range commands {
		if spec.archivedRefuses != refused[cmd] {
			t.Errorf("%s: archivedRefuses = %v", cmd, spec.archivedRefuses)
		}
	}
}
