// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
	"bof/service/nest/protocol"
)

// fakeDaemon makes handle the nest.svc that nest.ctl talks to.
func fakeDaemon(t *testing.T, handle func(cmd string, r *svcrpc.Request) (svcmsg.Msg, error)) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "nest.sock")
	srv := &svcrpc.Server{Name: "nest.svc", Handle: handle}
	if err := srv.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	old := *flagSocket
	*flagSocket = sock
	t.Cleanup(func() {
		*flagSocket = old
		srv.Stop()
	})
}

func TestConvertHiddenDryRun(t *testing.T) {
	posts := []protocol.HiddenPost{
		{ID: 7, Community: "B", File: "M.1.A.001", Hider: "mod1", Name: "t1"},
		{ID: 9, Community: "B", File: "M.2.A.002", Name: "t2"},
	}
	asked := 0
	fakeDaemon(t, func(cmd string, r *svcrpc.Request) (m svcmsg.Msg, _ error) {
		if cmd != "BBS_CONVERT_HIDDEN_POSTS" || r.Text("do") == "start" && !r.Bool("dry") {
			t.Errorf("unexpected %s %v", cmd, r.Msg)
		}
		if r.Text("do") == "start" {
			return nil, nil
		}
		// The first status is of a run that goes on, with one post.
		asked++
		if from := r.Int("from"); int(from) != asked-1 {
			t.Errorf("status %d from %d", asked, from)
		}
		if asked == 1 {
			m = svcmsg.Fields("state", "running", "dry", true, "scanned", 10, "hidden", 2, "converted", 1, "started_at", 1700000000)
		} else {
			m = svcmsg.Fields("state", "done", "dry", true, "scanned", 20, "hidden", 3, "converted", 2, "failed", 1,
				"started_at", 1700000000, "finished_at", 1700000001, "problem", "post 8: boom")
		}
		wire.Add(&m, posts[asked-1])
		return m, nil
	})
	var out bytes.Buffer
	if rc := runConvertHidden([]string{"start", "--dry-run"}, &out, 0); rc != 0 {
		t.Fatalf("rc = %d, out %q", rc, out.String())
	}
	got := out.String()
	for _, want := range []string{"7\tB\tM.1.A.001\tmod1\tt1\n", "9\tB\tM.2.A.002\t-\tt2\n",
		"error: post 8: boom\n", "done: scanned 20 posts, 3 hidden, 2 to convert (dry run), 0 skipped (community locked), 1 failed\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "M.1.A.001") != 1 {
		t.Errorf("listed twice:\n%s", got)
	}
}
