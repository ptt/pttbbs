// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"bof/lib/svcrpc"
)

func TestUtmpDaemonIPCProtocol(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "utmp_daemon_test_*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	sockPath := filepath.Join(tempDir, "utmp.svc.sock")

	svc, err := NewService(tempDir, sockPath, WithInterval(100*time.Millisecond))
	if err != nil {
		t.Fatalf("Failed to create service: %v", err)
	}
	svc.shmClient = nil // mock / nil SHM mode

	go func() {
		_ = svc.Start()
	}()
	defer svc.Stop()

	for i := 0; svcrpc.Ping(sockPath) != nil; i++ {
		if i > 200 {
			t.Fatal("utmp.svc does not answer")
		}
		time.Sleep(10 * time.Millisecond)
	}

	ask := func(action string) *Response {
		t.Helper()
		resp, err := Ask(sockPath, Request{Action: action})
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		return resp
	}
	for _, action := range []string{"STATUS", "UPDATE", "RESET", "WATCH"} {
		if resp := ask(action); !resp.Success || resp.Status == nil || resp.Status.Now == "" || resp.Message == "" {
			t.Errorf("%s: %+v", action, resp)
		}
	}
	if resp := ask("NUM"); !resp.Success || resp.Number == nil || *resp.Number != 0 {
		t.Errorf("num: %+v", resp)
	}
	if resp := ask("FIX"); !resp.Success || resp.Fix == nil || resp.Status != nil { // nil SHM mode
		t.Errorf("fix: %+v", resp)
	}
	if resp := ask("REBUILD"); !resp.Success || resp.Fix != nil || resp.Status != nil {
		t.Errorf("rebuild: %+v", resp)
	}
	if resp := ask("KICK"); resp.Success || resp.Error != "bad_request" {
		t.Errorf("kick of nobody: %+v", resp)
	}
	if resp, err := Ask(sockPath, Request{Action: "KICK", Target: "abc"}); err != nil || resp.Error != "unavailable" {
		t.Errorf("kick without SHM: %+v %v", resp, err)
	}
	if resp := ask("NOPE"); resp.Success || resp.Error != "unknown_command" {
		t.Errorf("nope: %+v", resp)
	}
}

func TestDuplicateUtmpInstancePrevention(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "utmp_dup_test_*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	sockPath := filepath.Join(tempDir, "utmp.svc.sock")

	svc, err := NewService(tempDir, sockPath)
	if err != nil {
		t.Fatalf("Failed to create service: %v", err)
	}
	svc.shmClient = nil

	go func() {
		_ = svc.Start()
	}()
	defer svc.Stop()

	// Wait for socket
	for i := 0; i < 50; i++ {
		time.Sleep(10 * time.Millisecond)
		if svcrpc.IsSocketOccupied(sockPath) {
			break
		}
	}

	if !svcrpc.IsSocketOccupied(sockPath) {
		t.Fatalf("Expected socket %s to be occupied", sockPath)
	}
	svc2, err := NewService(tempDir, sockPath)
	if err != nil {
		t.Fatal(err)
	}
	svc2.shmClient = nil
	if err := svc2.Start(); err == nil {
		t.Fatal("a second utmp.svc started")
	}
}
