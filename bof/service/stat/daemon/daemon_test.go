// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"bof/lib/svcrpc"
	"bof/service/stat/model"
	"bof/service/stat/storage"
)

func TestDaemonServerE2E(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "stat_daemon_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	sockPath := filepath.Join(tempDir, "stat.svc.sock")
	dbPath := filepath.Join(tempDir, "stat.db")

	store := storage.NewStorage(dbPath)
	srv := NewServer(sockPath, store, 1*time.Second)

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start()
	}()

	for i := 0; svcrpc.Ping(sockPath) != nil; i++ {
		if i > 100 {
			t.Fatal("stat.svc does not answer")
		}
		time.Sleep(20 * time.Millisecond)
	}

	sendReq := func(req model.Request) *model.Response {
		t.Helper()
		resp, err := model.Ask(sockPath, req)
		if err != nil {
			t.Fatalf("%s: %v", req.Action, err)
		}
		return resp
	}

	// 1. Initial status
	statusResp := sendReq(model.Request{Action: "STATUS"})
	if !statusResp.Success || statusResp.Status == nil {
		t.Errorf("status failed: %+v", statusResp)
	}

	// 2. Increment post
	postResp := sendReq(model.Request{Action: "INC_POST", UserID: "alice"})
	if !postResp.Success || postResp.PostCount != 1 {
		t.Errorf("inc_post failed: %+v", postResp)
	}

	postResp2 := sendReq(model.Request{Action: "INC_POST", UserID: "alice"})
	if !postResp2.Success || postResp2.PostCount != 2 {
		t.Errorf("inc_post 2 failed: %+v", postResp2)
	}

	// 3. Add mail
	mailResp := sendReq(model.Request{Action: "ADD_MAIL", UserID: "alice", Count: 5})
	if !mailResp.Success || mailResp.MailCount != 5 {
		t.Errorf("add_mail failed: %+v", mailResp)
	}

	// 3.1 Inc song
	songResp := sendReq(model.Request{Action: "INC_SONG", UserID: "alice"})
	if !songResp.Success || songResp.SongCount != 1 {
		t.Errorf("inc_song failed: %+v", songResp)
	}

	// 3.2 Test generic action with Key and Value
	keyPostResp := sendReq(model.Request{Action: "INC", Key: "post", UserID: "alice"})
	if !keyPostResp.Success || keyPostResp.Value != 3 {
		t.Errorf("inc post failed: %+v", keyPostResp)
	}

	keyGetPostResp := sendReq(model.Request{Action: "GET", Key: "post", UserID: "alice"})
	if !keyGetPostResp.Success || keyGetPostResp.Value != 3 {
		t.Errorf("get post failed: %+v", keyGetPostResp)
	}

	keyAddMailResp := sendReq(model.Request{Action: "ADD", Key: "mail", UserID: "alice", Count: 2})
	if !keyAddMailResp.Success || keyAddMailResp.Value != 7 {
		t.Errorf("add mail failed: %+v", keyAddMailResp)
	}

	// 4. Query stats
	getResp := sendReq(model.Request{Action: "GET", UserID: "Alice"})
	if !getResp.Success || getResp.PostCount != 3 || getResp.MailCount != 7 || getResp.SongCount != 1 {
		t.Errorf("get failed: %+v", getResp)
	}

	// 5. Trigger save
	saveResp := sendReq(model.Request{Action: "SAVE"})
	if !saveResp.Success {
		t.Errorf("save failed: %+v", saveResp)
	}

	if r := sendReq(model.Request{Action: "GET", UserID: "alice"}); r.Stats == nil || r.Stats.PostCount != 3 || r.LastSongTime == 0 {
		t.Errorf("get: %+v", r)
	}
	zero := int32(0)
	if r := sendReq(model.Request{Action: "SET", UserID: "alice", PostCount: &zero}); !r.Success || r.Message != "updated" {
		t.Errorf("set: %+v", r)
	}
	if r := sendReq(model.Request{Action: "GET", UserID: "alice"}); r.PostCount != 0 || r.MailCount != 7 {
		t.Errorf("get after set: %+v", r)
	}
	for _, c := range []struct {
		req  model.Request
		want string
	}{
		{model.Request{Action: "GET", UserID: "alice", Key: "x"}, "bad_request"},
		{model.Request{Action: "INC_POST"}, "bad_request"},
		{model.Request{Action: "NOPE"}, "unknown_command"},
	} {
		if r := sendReq(c.req); r.Success || r.Error != c.want || r.Message == "" {
			t.Errorf("%+v: %+v", c.req, r)
		}
	}

	// Shutdown, which saves.
	sendReq(model.Request{Action: "INC_POST", UserID: "bob"})
	srv.Stop()
	if err := <-errCh; err != nil {
		t.Error(err)
	}
	saved := storage.NewStorage(dbPath)
	if _, err := saved.Load(); err != nil || saved.Get("bob").PostCount != 1 {
		t.Errorf("not saved at the end: %+v %v", saved.Get("bob"), err)
	}
}
