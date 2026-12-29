// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package service_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	mailboxclient "bof/service/mailbox/client"
	nestproto "bof/service/nest/protocol"
	personclient "bof/service/person/client"
	persondaemon "bof/service/person/daemon"
	personproto "bof/service/person/protocol"
)

// TestStandaloneIntegration runs standalone person + nest + mailbox in an empty
// BBSHOME (no SHM, .BRD, .PASSWDS, or libcmbbs) and exercises account
// registration, login, community creation, posting, commenting, and private mail.
func TestStandaloneIntegration(t *testing.T) {
	binDir := t.TempDir()
	home := t.TempDir()
	env := append(os.Environ(), "BBSHOME="+home)

	build := func(name string) string {
		out := filepath.Join(binDir, name+".svc")
		cmd := exec.Command("go", "build", "-o", out, "./"+name)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if msg, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s.svc: %v\n%s", name, err, msg)
		}
		return out
	}

	startSvc := func(name string, args ...string) string {
		bin := build(name)
		sock := filepath.Join(home, "run", name+".svc.sock")
		cmd := exec.Command(bin, args...)
		cmd.Env = env
		logBuf := &syncBuf{}
		cmd.Stdout = logBuf
		cmd.Stderr = logBuf
		if err := cmd.Start(); err != nil {
			t.Fatalf("start %s.svc: %v", name, err)
		}
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		t.Cleanup(func() {
			_ = cmd.Process.Signal(os.Interrupt)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		})
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(sock); err == nil {
				if err := svcrpc.Ping(sock); err == nil {
					return sock
				}
			}
			select {
			case <-done:
				t.Fatalf("%s.svc exited early:\n%s", name, logBuf.String())
			default:
				time.Sleep(25 * time.Millisecond)
			}
		}
		t.Fatalf("%s.svc did not listen on %s:\n%s", name, sock, logBuf.String())
		return ""
	}

	// Start person first so nest and mailbox can resolve accounts via person.svc.
	personSock := startSvc("person", "-D", "-conf", "none")
	nestSock := startSvc("nest", "-D")
	mailboxSock := startSvc("mailbox", "-D")

	pc := personclient.New(personSock)

	// 1. Register two accounts (alice, bob) via person.svc using bcrypt hashes.
	register := func(name, pw string) int64 {
		bhash, err := persondaemon.HashPassword(pw)
		if err != nil {
			t.Fatalf("hash %s: %v", name, err)
		}
		m, err := pc.Call(personproto.CmdRegister, personclient.Fields(
			"name", name,
			"published_at", time.Now().Unix(),
			"bbs_userlevel", 1,
			"bbs_bhash", bhash,
			"ip", "127.0.0.1",
		))
		if err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
		id := m.Int("id")
		if id <= 0 {
			t.Fatalf("register %s: bad id %d", name, id)
		}
		return id
	}
	// Plaintext password must be refused by standalone person.svc.
	if _, err := pc.Call(personproto.CmdRegister, personclient.Fields(
		"name", "badplain",
		"published_at", time.Now().Unix(),
		"bbs_userlevel", 1,
		"bbs_bhash", "not-a-bcrypt-hash",
		"ip", "127.0.0.1",
	)); err == nil {
		t.Fatal("register accepted plaintext password")
	}
	aliceID := register("alice", "pass-alice-1")
	bobID := register("bob", "pass-bob-1")

	// 2. Login, Auth, and change password.
	tok, err := pc.Login("alice", "pass-alice-1", "", "127.0.0.1", "test")
	if err != nil || tok == "" {
		t.Fatalf("login alice: %v", err)
	}
	who, err := pc.Auth(tok)
	if err != nil || who.PersonID != aliceID || !strings.EqualFold(who.Name, "alice") {
		t.Fatalf("auth alice: who=%+v err=%v", who, err)
	}
	newHash, err := persondaemon.HashPassword("pass-alice-2")
	if err != nil {
		t.Fatalf("hash new password: %v", err)
	}
	if _, err := pc.Call(personproto.CmdSetPassword, personclient.Fields(
		"id", aliceID, "name", "alice", "bbs_fhash", "", "bbs_bhash", newHash,
	)); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if _, err := pc.Login("alice", "pass-alice-1", "", "127.0.0.1", "test"); err == nil {
		t.Fatal("old password still accepted")
	}
	if tok2, err := pc.Login("alice", "pass-alice-2", "", "127.0.0.1", "test"); err != nil || tok2 == "" {
		t.Fatalf("login with new password: %v", err)
	}

	// 3. Create a community in nest.svc.
	nestCall := func(cmd string, kv ...any) svcmsg.Msg {
		t.Helper()
		m, err := svcrpc.Call(nestSock, 5*time.Second, cmd, personclient.Fields(kv...))
		if err != nil {
			t.Fatalf("nest %s: %v", cmd, err)
		}
		return m
	}
	cm := nestCall(nestproto.CmdBBSSetCommunity,
		"community_name", "General",
		"text", "Title: General Discussion\n",
	)
	if cm.Int("community_id") <= 0 {
		t.Fatalf("set community: bad id %v", cm.Int("community_id"))
	}

	// 4. Create a post, add a comment, and read both back.
	postFile := fmt.Sprintf("M.%d.A.001", time.Now().Unix())
	pm := nestCall(nestproto.CmdCreatePost,
		"community_name", "General",
		"bbs_post_file", postFile,
		"name", "Hello Standalone BoF",
		"body", "First post without mbbsd!\n",
		"creator_name", "alice",
		"creator_id", aliceID,
	)
	postID := pm.Int("post_id")
	if postID <= 0 {
		t.Fatalf("create post: bad post_id %d", postID)
	}

	nestCall(nestproto.CmdCreateComment,
		"community_name", "General",
		"bbs_post_file", postFile,
		"content", "Welcome!",
		"creator_name", "bob",
		"creator_id", bobID,
		"bbs_type", 1,
	)

	gotPost := nestCall(nestproto.CmdGetPost, "post_id", postID)
	if gotPost.Text("name") != "Hello Standalone BoF" || !strings.Contains(gotPost.Text("body"), "First post without mbbsd!") {
		t.Fatalf("get post mismatch: name=%q body=%q", gotPost.Text("name"), gotPost.Text("body"))
	}
	gotComments := nestCall(nestproto.CmdGetComments, "post_id", postID)
	if !strings.Contains(gotComments.Text("content"), "Welcome!") {
		t.Fatalf("get comments missing comment: content=%q", gotComments.Text("content"))
	}

	// 5. Send a private message via mailbox.svc and read it back.
	mc := &mailboxclient.Client{Socket: mailboxSock}
	sent, err := mc.Create("bob", "alice", "bob", mailboxclient.Texts{
		Owner: "alice",
		Title: "Private Hello",
	}, []byte("Hi Bob, pure BoF mail!\n"), nil)
	if err != nil {
		t.Fatalf("mailbox Create: %v", err)
	}
	total, list, err := mc.List("bob", false, false, 0, 10)
	if err != nil || total != 1 || len(list) != 1 {
		t.Fatalf("mailbox List: total=%d len=%d err=%v", total, len(list), err)
	}
	gotMail, body, err := mc.Get("bob", sent.Filename())
	if err != nil {
		t.Fatalf("mailbox Get: %v", err)
	}
	if gotMail.Title != "Private Hello" || string(body) != "Hi Bob, pure BoF mail!\n" {
		t.Fatalf("mailbox Get mismatch: title=%q body=%q", gotMail.Title, body)
	}
}
