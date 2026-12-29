// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof-site/big5uao"
	"bof/lib/mdansi"
	"bof/service/nest/config"
	"bof/service/nest/daemon"
	"bof-site/service/nest/importer"
	"bof/service/nest/model"
	"bof/service/nest/storage"
)

func TestStorageEngineAllFeatures(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "nest_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	dataDir := filepath.Join(tmpDir, "data")
	cacheDir := filepath.Join(tmpDir, "cache")

	engine, err := storage.OpenEngine(storage.Config{
		BBSHome:        filepath.Join(tmpDir, "bbshome"),
		DataDir:        dataDir,
		CacheDir:       cacheDir,
		CacheSizeMB:    32,
		FlushSeconds:   1,
		FilterEncoding: "utf-8",
	})
	if err != nil {
		t.Fatalf("OpenEngine failed: %v", err)
	}
	defer engine.Close()

	// 1. Create a Post in "gossiping" with CreatorID
	p := &model.Post{
		Community:   "gossiping",
		PostFile:    "M.1727800000.A.001",
		Title:       "[爆卦] Reddit化架構測試成功",
		CreatorName: "piaip",
		CreatorID:   1112607986,
		CreatedAt:   time.Now().Unix(),
		Content:     "這是純粹 UTF-8 儲存的文章本文內容。\n支持多行與繁體中文。\n",
	}

	created, err := engine.CreatePost(p)
	if err != nil {
		t.Fatalf("CreatePost failed: %v", err)
	}
	if created.ID == 0 || created.CreatorID != 1112607986 {
		t.Fatalf("Expected non-zero PostID and valid CreatorID, got %+v", created)
	}

	// 2. Add Pure Comments (Decoupled from Votes, RFC 822 stored)
	c1, err := engine.AddComment(&model.Comment{
		PostID:      created.ID,
		CreatorName: "spammer123",
		CreatorID:   777666555,
		Content:     "買茶加LINE: abc12345 (廣告)",
		IP:          "1.2.3.4",
		CreatedAt:   time.Now().Unix(),
	})
	if err != nil || c1.Sequence != 1 || c1.CreatorID != 777666555 {
		t.Fatalf("AddComment 1 failed: %v, seq: %d, token: %d", err, c1.Sequence, c1.CreatorID)
	}

	c2, err := engine.AddComment(&model.Comment{
		PostID:      created.ID,
		CreatorName: "userB",
		Content:     "好棒的架構！",
		IP:          "127.0.0.2",
		CreatedAt:   time.Now().Unix(),
	})
	if err != nil || c2.Sequence != 2 {
		t.Fatalf("AddComment 2 failed: %v, seq: %d", err, c2.Sequence)
	}

	c3, err := engine.AddComment(&model.Comment{
		PostID:      created.ID,
		CreatorName: "spammer123",
		Content:     "高價收購帳號LINE (廣告2)",
		IP:          "1.2.3.4",
		CreatedAt:   time.Now().Unix(),
	})
	if err != nil || c3.Sequence != 3 {
		t.Fatalf("AddComment 3 failed: %v, seq: %d", err, c3.Sequence)
	}

	// 3. Test Votes (One Vote per user enforced in votes.pebble, tracks PersonID, IP, CreatedAt)
	// userB Upvotes
	up, down, err := engine.VotePost(created.ID, "userB", 10001, model.VoteUp, 1792778690, "192.168.1.50")
	if err != nil || up != 1 || down != 0 {
		t.Fatalf("Vote 1 failed: up=%d, down=%d, err=%v", up, down, err)
	}
	// userB duplicates Upvote -> should be no-op (0, 0)
	up, down, err = engine.VotePost(created.ID, "userB", 10001, model.VoteUp, 1792778690, "192.168.1.50")
	if err != nil || up != 0 || down != 0 {
		t.Fatalf("Duplicate Vote should be 0 delta, got up=%d, down=%d", up, down)
	}

	// userC Downvotes
	up, down, err = engine.VotePost(created.ID, "userC", 10002, model.VoteDown, 1792778691, "192.168.1.51")
	if err != nil || up != 0 || down != 1 {
		t.Fatalf("Vote Down failed: up=%d, down=%d", up, down)
	}

	// userC changes mind to Upvote -> upDelta = +1, downDelta = -1
	up, down, err = engine.VotePost(created.ID, "userC", 10002, model.VoteUp, 1792778692, "192.168.1.51")
	if err != nil || up != 1 || down != -1 {
		t.Fatalf("Change Vote failed: up=%d, down=%d", up, down)
	}

	vRecs, err := engine.GetVotes(created.ID)
	if err != nil || len(vRecs) != 2 {
		t.Fatalf("GetVotes failed: len=%d, err=%v", len(vRecs), err)
	}

	// 4. Test PurgeUserComments (Delete all comments from spammer123 within 7 days)
	purged, err := engine.PurgeUserComments("spammer123", 7*24*time.Hour)
	if err != nil {
		t.Fatalf("PurgeUserComments failed: %v", err)
	}
	if purged != 2 {
		t.Fatalf("Expected 2 comments purged, got %d", purged)
	}

	// Verify comments after purge: floor 1 and 3 should be marked deleted
	comments, err := engine.GetComments(created.ID, 1, 10)
	if err != nil || len(comments) != 3 {
		t.Fatalf("Expected 3 comments returned, got %d", len(comments))
	}
	if !comments[0].DeletedOrRemoved() || comments[1].DeletedOrRemoved() || !comments[2].DeletedOrRemoved() {
		t.Fatalf("Purge status mismatch: [0]=%v, [1]=%v, [2]=%v", comments[0].DeletedOrRemoved(), comments[1].DeletedOrRemoved(), comments[2].DeletedOrRemoved())
	}
	if comments[0].CreatorID != 777666555 {
		t.Fatalf("Expected comment[0] CreatorID 777666555, got %d", comments[0].CreatorID)
	}

	// 5. Test SGR 66 一字雙色 Conversion
	// Construct a split DBCS Big5 character: "中" (\xa4 \xa4) split by ANSI \x1b[31m
	splitDBCS := []byte{0xa4, 0x1b, '[', '3', '1', 'm', 0xa4}
	sgr66Converted := big5uao.DecodeSGR66(splitDBCS)
	expectedPrefix := "\x1b[66;31m中"
	if sgr66Converted != expectedPrefix {
		t.Fatalf("Expected SGR 66 conversion %q, got %q", expectedPrefix, sgr66Converted)
	}
	t.Logf("SGR 66 conversion verified: %q -> %q", splitDBCS, sgr66Converted)

	// 6. Test ParentID and Reply Posts (回文)
	reply1, err := engine.CreatePost(&model.Post{
		ParentID:    created.ID,
		Community:   "gossiping",
		PostFile:    "M.1727800000.A.002",
		Title:       "Re: [爆卦] Reddit化架構測試成功",
		CreatorName: "Mayaman",
		CreatorID:   222333444,
		CreatedAt:   time.Now().Unix(),
		Content:     "大家好，我是馬雅人。關於這個架構，我從馬雅曆法的角度補充幾點...\n",
	})
	if err != nil || reply1.ParentID != created.ID {
		t.Fatalf("Create reply 1 failed: %v, parent: %d", err, reply1.ParentID)
	}

	reply2, err := engine.CreatePost(&model.Post{
		ParentID:    created.ID,
		Community:   "gossiping",
		PostFile:    "M.1727800000.A.003",
		Title:       "Re: [爆卦] Reddit化架構測試成功",
		CreatorName: "expertDoc",
		CreatorID:   333444555,
		CreatedAt:   time.Now().Unix(),
		Content:     "身為系統工程師，我也來回文分析一下...\n",
	})
	if err != nil || reply2.ParentID != created.ID {
		t.Fatalf("Create reply 2 failed: %v", err)
	}

	// Test GetReplies
	replies, err := engine.GetReplies(created.ID, 10, 0)
	if err != nil || len(replies) != 2 {
		t.Fatalf("Expected 2 replies, got %d", len(replies))
	}

	// Test GetThread (root + 2 replies = 3)
	thread, err := engine.GetThread(created.ID)
	if err != nil || len(thread) != 3 {
		t.Fatalf("Expected 3 posts in thread, got %d", len(thread))
	}
	t.Logf("Thread verified! Root + %d replies", len(replies))

	// 6.5. Test Auto-Demotion of short 1-line reply into a comment
	spamReply, err := engine.CreatePost(&model.Post{
		ParentID:    created.ID,
		Community:   "gossiping",
		PostFile:    "M.1727800000.A.004",
		Title:       "Re: [爆卦] Reddit化架構測試成功",
		CreatorName: "oneLiner",
		CreatorID:   999888777,
		CreatedAt:   time.Now().Unix(),
		Content:     ": 引言好長好長...\n: 引言好長好長...\n真的。(只有這幾個字)\n",
	})
	if err != nil {
		t.Fatalf("Create spamReply failed: %v", err)
	}
	if !spamReply.DemotedToComment || spamReply.ID != 0 {
		t.Fatalf("Expected spam reply to be auto-demoted to comment, got %+v", spamReply)
	}
	t.Logf("Spam reply successfully auto-demoted to comment on parent post %d!", created.ID)

	// 6.8. Test PurgeUserPosts (Delete all posts from spammer123 within 7 days)
	spamPost, err := engine.CreatePost(&model.Post{
		Community:   "gossiping",
		PostFile:    "M.1727800000.A.099",
		Title:       "[廣告] 買帳號送現金LINE: spam999",
		CreatorName: "spammer123",
		CreatorID:   777666555,
		CreatedAt:   time.Now().Unix(),
		Content:     "大量收購PTT帳號與發文，意者加LINE...\n",
	})
	if err != nil {
		t.Fatalf("Create spamPost failed: %v", err)
	}

	purgedPosts, err := engine.PurgeUserPosts("spammer123", 7*24*time.Hour)
	if err != nil || purgedPosts != 1 {
		t.Fatalf("PurgeUserPosts failed: %v, purged: %d", err, purgedPosts)
	}

	// Verify spamPost is gone from SQLite
	_, err = engine.GetPost(spamPost.ID)
	if err == nil {
		t.Fatalf("Expected spamPost %d to be deleted from SQLite", spamPost.ID)
	}
	t.Logf("Spam post %d successfully purged!", spamPost.ID)

	// 7. Test Disaster Recovery Rebuild (Rebuild SQLite from Pebble)
	postsRebuilt, commentsRebuilt, err := engine.RebuildSQLiteFromPebble()
	if err != nil {
		t.Fatalf("RebuildSQLiteFromPebble failed: %v", err)
	}
	// Comments count tombstones too: c1, c2, c3 (purged as spam) and the
	// demoted reply.
	if postsRebuilt != 3 || commentsRebuilt != 4 {
		t.Fatalf("Rebuild count mismatch: posts=%d (expected 3), comments=%d (expected 4)", postsRebuilt, commentsRebuilt)
	}

	rebuiltPost, err := engine.GetPost(created.ID)
	if err != nil {
		t.Fatalf("GetPost failed: %v", err)
	}
	// userB (+1) and userC (+1) = 2 upvotes, 0 downvotes, 4 comments
	// (including the purged spam comment's tombstone and the demoted reply)
	if rebuiltPost.Upvotes != 2 || rebuiltPost.Downvotes != 0 || rebuiltPost.NumComments != 4 {
		t.Fatalf("Rebuilt post score mismatch: up=%d, down=%d, comments=%d", rebuiltPost.Upvotes, rebuiltPost.Downvotes, rebuiltPost.NumComments)
	}
	if rebuiltPost.CreatorID != 1112607986 {
		t.Fatalf("Rebuilt post CreatorID mismatch: %d", rebuiltPost.CreatorID)
	}

	// Verify reply ParentID is preserved after rebuild
	rebuiltReply, err := engine.GetPost(reply1.ID)
	if err != nil || rebuiltReply.ParentID != created.ID {
		t.Fatalf("Rebuilt reply ParentID mismatch: %d (expected %d)", rebuiltReply.ParentID, created.ID)
	}
	t.Logf("Disaster recovery verified! Rebuilt Root Post: %+v, Reply ParentID: %d", rebuiltPost, rebuiltReply.ParentID)

	// 8. Test Comment Cache formatting & RenderFullPostText (No ANSI, No Escape sequences)
	cachePost, err := engine.CreatePost(&model.Post{
		Community:   "testboard",
		PostFile:    "M.1727800000.A.888",
		Title:       "推文排版測試",
		CreatorName: "testuser",
		CreatedAt:   time.Now().Unix(),
		Content:     "文章本文第一行\n--\n※ 發信站: 批踢踢實業坊\n",
	})
	if err != nil {
		t.Fatalf("CreatePost failed: %v", err)
	}

	_, err = engine.AddComment(&model.Comment{
		PostID:      cachePost.ID,
		CreatorName: "commenter1",
		Content:     "\x1b[1;31m這是彩色推文\x1b[m第一行\n\x1b[32m第二行也是彩色\x1b[m",
		IP:          "192.168.1.1",
		CreatedAt:   time.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("AddComment with ANSI failed: %v", err)
	}

	// Verify Cache File on disk
	cachePath := engine.CacheFilePath(cachePost)
	cacheData, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("ReadFile cache failed: %v", err)
	}
	cacheStr := string(cacheData)

	// Cache must NOT contain ANSI escape \x1b
	if strings.Contains(cacheStr, "\x1b") {
		t.Fatalf("Cache file should not contain any ANSI escape characters, got: %q", cacheStr)
	}
	// Cache must contain the floor header of commenter1
	if !strings.Contains(cacheStr, "\x1ecommenter1|1|") || !strings.Contains(cacheStr, "192.168.1.1") || !strings.Contains(cacheStr, "這是彩色推文第一行") {
		t.Fatalf("Cache file header missing expected floor info, got: %s", cacheStr)
	}
	// Cache must contain further lines with the userid
	if !strings.Contains(cacheStr, "\x1e+commenter1|第二行也是彩色\n") {
		t.Fatalf("Cache file comment lines not properly indented, got: %s", cacheStr)
	}

	// Verify RenderFullPostText
	renderedBytes, err := engine.RenderFullPostText(cachePost.ID, false)
	if err != nil {
		t.Fatalf("RenderFullPostText failed: %v", err)
	}
	renderedStr := string(renderedBytes)
	if strings.Contains(renderedStr, "\x1b") {
		t.Fatalf("RenderFullPostText should not contain ANSI escape codes, got: %q", renderedStr)
	}
	if !strings.Contains(renderedStr, "\x1ecommenter1|1|") || !strings.Contains(renderedStr, "\x1e+commenter1|第二行也是彩色\n") {
		t.Fatalf("RenderFullPostText missing comment body: %s", renderedStr)
	}
	t.Logf("Cache file formatting and RenderFullPostText verified cleanly:\n%s", cacheStr)

	// 8. Verify Fallback when Content was initially empty in database
	emptyPost, err := engine.CreatePost(&model.Post{
		Community:   "testbrd",
		PostFile:    "M.1727800000.A.EMPTY",
		Title:       "空內文補讀測試",
		CreatorName: "testuser",
		CreatedAt:   time.Now().Unix(),
		Content:     "", // initially empty
	})
	if err != nil {
		t.Fatalf("CreatePost empty failed: %v", err)
	}
	// Write real content to BBS boards directory
	diskBrdDir := filepath.Join(tmpDir, "bbshome", "boards", "t", "testbrd")
	os.MkdirAll(diskBrdDir, 0755)
	os.WriteFile(filepath.Join(diskBrdDir, "M.1727800000.A.EMPTY"), []byte("這是磁碟上的補讀本文\n"), 0644)
	engine.AddComment(&model.Comment{
		PostID:      emptyPost.ID,
		CreatorName: "commenter2",
		Content:     "推文內容",
		CreatedAt:   time.Now().Unix(),
	})
	renderedEmpty, err := engine.RenderFullPostText(emptyPost.ID, false)
	if err != nil {
		t.Fatalf("RenderFullPostText fallback failed: %v", err)
	}
	if !strings.Contains(string(renderedEmpty), "這是磁碟上的補讀本文") ||
		!strings.Contains(string(renderedEmpty), "推文內容") {
		t.Fatalf("Fallback reload failed to recover body: %s", string(renderedEmpty))
	}
	t.Logf("Fallback reload recovered body and comment verified: %s", string(renderedEmpty))
}

func TestServerIPC(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "post_server_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	sockPath := filepath.Join(tmpDir, "post.sock")
	st, err := storage.OpenEngine(storage.Config{
		DataDir:     filepath.Join(tmpDir, "data"),
		CacheDir:    filepath.Join(tmpDir, "cache"),
		CacheSizeMB: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := daemon.NewServer(daemon.ServerConfig{
		BBSHome:    filepath.Join(tmpDir, "bbshome"),
		UnixSocket: sockPath,
	}, st)

	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	// 1. Send Ping
	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("Dial unix socket failed: %v", err)
	}
	defer conn.Close()

	conn.Write([]byte("PING\n"))
	r := bufio.NewReader(conn)
	resp, _ := r.ReadString('\n')
	if strings.TrimSpace(resp) != "PONG" {
		t.Fatalf("Expected PONG, got %q", resp)
	}

	// 2. Create Post via IPC (Protocol A: CREATE_POST)
	conn2, _ := net.Dial("unix", sockPath)
	defer conn2.Close()
	titleB := []byte("[閒聊] 新世代 nest.svc 上線")
	contentB := []byte("全站 Reddit 化與 Pebble+SQLite 混合儲存測試。\n")
	hdr := fmt.Sprintf("CREATE_POST c_chat M.1727800000.A.002 hungte 12345678 0 0 0 0 %d %d\n", len(titleB), len(contentB))
	conn2.Write([]byte(hdr))
	conn2.Write(titleB)
	conn2.Write(contentB)

	r2 := bufio.NewReader(conn2)
	pResp, _ := r2.ReadString('\n')
	if !strings.HasPrefix(pResp, "OK") {
		t.Fatalf("create_post failed: %s", pResp)
	}
	t.Logf("Create post via IPC succeeded: %s", strings.TrimSpace(pResp))

	// Verify post 1 in database has correct UTF-8 title and content
	p1, err := st.GetPost(1)
	if err != nil {
		t.Fatalf("GetPost(1) failed: %v", err)
	}
	if p1.Title != "[閒聊] 新世代 nest.svc 上線" {
		t.Fatalf("Expected UTF-8 title, got: %q", p1.Title)
	}

	// 3. Test create_post_file (Protocol A: CREATE_POST_FILE)
	boardDir := filepath.Join(tmpDir, "bbshome", "boards", "g", "gossiping")
	os.MkdirAll(boardDir, 0755)
	filePath := filepath.Join(boardDir, "M.1727800000.A.003")
	os.WriteFile(filePath, big5uao.Encode("這是由 mbbsd 寫入磁碟的文章檔案內容。\n--\n※ 發信站: 批踢踢實業坊\n"), 0644)

	conn3, _ := net.Dial("unix", sockPath)
	defer conn3.Close()
	title3B := []byte("[爆卦] 檔案直入 nest.svc 測試")
	hdr3 := fmt.Sprintf("CREATE_POST_FILE gossiping M.1727800000.A.003 hungte 888999 0 0 0 %d\n", len(title3B))
	conn3.Write([]byte(hdr3))
	conn3.Write(title3B)

	r3 := bufio.NewReader(conn3)
	fResp, _ := r3.ReadString('\n')
	if !strings.HasPrefix(fResp, "OK") {
		t.Fatalf("create_post_file failed: %s", fResp)
	}
	t.Logf("create_post_file via IPC succeeded: %s", strings.TrimSpace(fResp))

	// Verify post in database has correct UTF-8 title
	p2, err := st.GetPostByCommunityFile("gossiping", "M.1727800000.A.003")
	if err != nil {
		t.Fatalf("GetPostByCommunityFile failed: %v", err)
	}
	if p2.Title != "[爆卦] 檔案直入 nest.svc 測試" {
		t.Fatalf("Expected UTF-8 title, got: %q", p2.Title)
	}

	// 4. Test add_comment (Protocol A: CREATE_COMMENT)
	conn4, _ := net.Dial("unix", sockPath)
	defer conn4.Close()
	commentB := []byte("這是純推文，完全不帶 vote 資訊")
	hdr4 := fmt.Sprintf("CREATE_COMMENT gossiping M.1727800000.A.003 piaip 777111 140.112.1.1 0 %d\n", len(commentB))
	conn4.Write([]byte(hdr4))
	conn4.Write(commentB)

	r4 := bufio.NewReader(conn4)
	cResp, _ := r4.ReadString('\n')
	if !strings.HasPrefix(cResp, "OK") {
		t.Fatalf("add_comment by file failed: %s", cResp)
	}
	t.Logf("add_comment via IPC succeeded: %s", strings.TrimSpace(cResp))
	firstCommentID := p2.ID<<16 | 1 // post ID and floor
	if f := strings.Fields(cResp); len(f) != 6 || f[4] != "NEW" || f[5] != fmt.Sprint(firstCommentID) {
		t.Fatalf("CREATE_COMMENT reply should end with NEW <comment_id>: %s", cResp)
	}
	{
		gc, _ := net.Dial("unix", sockPath)
		gc.Write([]byte(fmt.Sprintf("GET_COMMENT %d\n", firstCommentID)))
		gr := bufio.NewReader(gc)
		hdr, _ := gr.ReadString('\n')
		line, _ := gr.ReadString('\n')
		gc.Close()
		if hdr != fmt.Sprintf("OK %d 1\n", p2.ID) || !strings.Contains(line, "piaip") {
			t.Fatalf("GET_COMMENT %d: %q %q", firstCommentID, hdr, line)
		}
	}

	// Verify comment in database
	comments, err := st.GetComments(p2.ID, 1, 10)
	if err != nil || len(comments) != 1 {
		t.Fatalf("Expected 1 comment, got: %v (err: %v)", comments, err)
	}
	if comments[0].Content != "這是純推文，完全不帶 vote 資訊" {
		t.Fatalf("Expected comment content '這是純推文，完全不帶 vote 資訊', got: %q", comments[0].Content)
	}
	if comments[0].Sequence != 1 {
		t.Fatalf("Expected comment Sequence 1, got: %d", comments[0].Sequence)
	}
	if comments[0].CreatorID != 777111 {
		t.Fatalf("Expected CreatorID 777111, got: %d", comments[0].CreatorID)
	}

	// 5. Test vote_post (Protocol A: CREATE_POST_LIKE_FILE and CREATE_POST_LIKE by ID with IP and timestamp)
	conn5, _ := net.Dial("unix", sockPath)
	defer conn5.Close()
	conn5.Write([]byte("CREATE_POST_LIKE_FILE gossiping M.1727800000.A.003 voter_user 999123 1 1.2.3.4 1792778695\n"))

	r5 := bufio.NewReader(conn5)
	vResp, _ := r5.ReadString('\n')
	if !strings.HasPrefix(vResp, "OK") {
		t.Fatalf("vote_post by file failed: %s", vResp)
	}
	t.Logf("CREATE_POST_LIKE_FILE via IPC succeeded: %s", strings.TrimSpace(vResp))

	conn5b, _ := net.Dial("unix", sockPath)
	defer conn5b.Close()
	conn5b.Write([]byte("CREATE_POST_LIKE gossiping 2 voter_user2 999124 -1 5.6.7.8 1792778696\n"))
	r5b := bufio.NewReader(conn5b)
	vResp2, _ := r5b.ReadString('\n')
	if !strings.HasPrefix(vResp2, "OK") {
		t.Fatalf("CREATE_POST_LIKE by ID failed: %s", vResp2)
	}
	t.Logf("CREATE_POST_LIKE by ID via IPC succeeded: %s", strings.TrimSpace(vResp2))

	// Verify LIST_POST_LIKES_FILE
	conn5c, _ := net.Dial("unix", sockPath)
	defer conn5c.Close()
	conn5c.Write([]byte("LIST_POST_LIKES_FILE gossiping M.1727800000.A.003\n"))
	r5c := bufio.NewReader(conn5c)
	status5c, _ := r5c.ReadString('\n')
	if !strings.HasPrefix(status5c, "OK 2") {
		t.Fatalf("LIST_POST_LIKES_FILE failed: %s", status5c)
	}
	line1, _ := r5c.ReadString('\n')
	line2, _ := r5c.ReadString('\n')
	if !strings.Contains(line1, "voter_user") && !strings.Contains(line2, "voter_user") {
		t.Fatalf("LIST_POST_LIKES_FILE output missing voter_user: %s %s", line1, line2)
	}
	if !strings.Contains(line1, "1.2.3.4") && !strings.Contains(line2, "1.2.3.4") {
		t.Fatalf("LIST_POST_LIKES_FILE output missing IP: %s %s", line1, line2)
	}

	// Verify RESET_POST_SCORE_FILE
	connReset, _ := net.Dial("unix", sockPath)
	defer connReset.Close()
	connReset.Write([]byte("RESET_POST_SCORE_FILE gossiping M.1727800000.A.003\n"))
	rReset := bufio.NewReader(connReset)
	statusReset, _ := rReset.ReadString('\n')
	if !strings.HasPrefix(statusReset, "OK") {
		t.Fatalf("RESET_POST_SCORE_FILE failed: %s", statusReset)
	}

	connAfterReset, _ := net.Dial("unix", sockPath)
	defer connAfterReset.Close()
	connAfterReset.Write([]byte("LIST_POST_LIKES_FILE gossiping M.1727800000.A.003\n"))
	rAfterReset := bufio.NewReader(connAfterReset)
	statusAfterReset, _ := rAfterReset.ReadString('\n')
	if !strings.HasPrefix(statusAfterReset, "OK 0") {
		t.Fatalf("LIST_POST_LIKES_FILE after reset expected OK 0, got: %s", statusAfterReset)
	}

	// 6. Test GET_POSTS community posts (GET_POSTS <community> [count [start]])
	conn6, _ := net.Dial("unix", sockPath)
	defer conn6.Close()
	conn6.Write([]byte("GET_POSTS gossiping 10 0\n"))
	r6 := bufio.NewReader(conn6)
	listResp, _ := r6.ReadString('\n')
	if !strings.HasPrefix(listResp, "OK 1") {
		t.Fatalf("GET_POSTS gossiping failed: %s", listResp)
	}
	itemLine, _ := r6.ReadString('\n')
	cols := strings.Split(strings.TrimRight(itemLine, "\r\n"), "\t")
	if len(cols) < 10 {
		t.Fatalf("Expected at least 10 columns in GET_POSTS output, got: %v", cols)
	}
	if cols[1] != "M.1727800000.A.003" || cols[2] != "hungte" || cols[9] != "[爆卦] 檔案直入 nest.svc 測試" {
		t.Fatalf("GET_POSTS columns mismatch: %v", cols)
	}
	t.Logf("GET_POSTS via IPC succeeded: %s -> %s", strings.TrimSpace(listResp), strings.TrimSpace(itemLine))

	// 7. Test RENDER by ID to stdout (RENDER <post_id> -)
	conn7, _ := net.Dial("unix", sockPath)
	defer conn7.Close()
	conn7.Write([]byte("RENDER 2 -\n"))
	r7 := bufio.NewReader(conn7)
	renderResp, _ := r7.ReadString('\n')
	if !strings.HasPrefix(renderResp, "OK") {
		t.Fatalf("RENDER stdout failed: %s", renderResp)
	}
	renderedBytes, _ := io.ReadAll(r7)
	decodedRendered := big5uao.DecodeSGR66(renderedBytes)
	if !strings.Contains(decodedRendered, "這是由 mbbsd 寫入磁碟的文章檔案內容。") ||
		!strings.Contains(decodedRendered, "這是純推文，完全不帶 vote 資訊") {
		t.Fatalf("Rendered content missing post or comment: %q", decodedRendered)
	}
	t.Logf("RENDER by ID to stdout succeeded, length=%d bytes", len(renderedBytes))

	// 8. Test RENDER by ID to disk file (RENDER <post_id> <output_path>)
	renderedOutPath := filepath.Join(tmpDir, "rendered_output_id.txt")
	conn8, _ := net.Dial("unix", sockPath)
	defer conn8.Close()
	conn8.Write([]byte(fmt.Sprintf("RENDER 2 %s\n", renderedOutPath)))
	r8 := bufio.NewReader(conn8)
	renderFileResp, _ := r8.ReadString('\n')
	if !strings.HasPrefix(renderFileResp, "OK") {
		t.Fatalf("RENDER by ID to file failed: %s", renderFileResp)
	}
	fileBytes, err := os.ReadFile(renderedOutPath)
	if err != nil {
		t.Fatalf("Failed to read rendered file from disk: %v", err)
	}
	decodedFile := big5uao.DecodeSGR66(fileBytes)
	if !strings.Contains(decodedFile, "這是由 mbbsd 寫入磁碟的文章檔案內容。") ||
		!strings.Contains(decodedFile, "這是純推文，完全不帶 vote 資訊") {
		t.Fatalf("Rendered file content mismatch: %q", decodedFile)
	}
	t.Logf("RENDER by ID to disk file succeeded: %s (%d bytes)", renderedOutPath, len(fileBytes))

	// 9. Test RENDER_FILE by community and post_file (RENDER_FILE <community> <post_file> <output_path>)
	renderedFileOutPath := filepath.Join(tmpDir, "rendered_output_file.txt")
	conn9, _ := net.Dial("unix", sockPath)
	defer conn9.Close()
	conn9.Write([]byte(fmt.Sprintf("RENDER_FILE gossiping M.1727800000.A.003 %s\n", renderedFileOutPath)))
	r9 := bufio.NewReader(conn9)
	rfResp, _ := r9.ReadString('\n')
	if !strings.HasPrefix(rfResp, "OK") {
		t.Fatalf("RENDER_FILE to file failed: %s", rfResp)
	}
	rfBytes, err := os.ReadFile(renderedFileOutPath)
	if err != nil {
		t.Fatalf("Failed to read rendered_file file from disk: %v", err)
	}
	decodedRF := big5uao.DecodeSGR66(rfBytes)
	if !strings.Contains(decodedRF, "這是由 mbbsd 寫入磁碟的文章檔案內容。") ||
		!strings.Contains(decodedRF, "這是純推文，完全不帶 vote 資訊") {
		t.Fatalf("Rendered file content mismatch: %q", decodedRF)
	}
	t.Logf("RENDER_FILE to disk file succeeded: %s (%d bytes)", renderedFileOutPath, len(rfBytes))

	// 10. Test EDIT_POST and GET_POST_REVISIONS (history.pebble)
	conn10, _ := net.Dial("unix", sockPath)
	defer conn10.Close()
	newTitleB := []byte("[閒聊] 新世代 nest.svc 上線 (已修改)")
	newContentB := []byte("修改後的新內文。\n")
	hdr10 := fmt.Sprintf("EDIT_POST 1 sysop 0 %d %d\n", len(newTitleB), len(newContentB))
	conn10.Write([]byte(hdr10))
	conn10.Write(newTitleB)
	conn10.Write(newContentB)
	r10 := bufio.NewReader(conn10)
	editResp, _ := r10.ReadString('\n')
	if !strings.HasPrefix(editResp, "OK 1") {
		t.Fatalf("EDIT_POST failed: %s", editResp)
	}

	// Query post history list
	conn11, _ := net.Dial("unix", sockPath)
	defer conn11.Close()
	conn11.Write([]byte("GET_POST_REVISIONS 1 0\n"))
	r11 := bufio.NewReader(conn11)
	histListResp, _ := r11.ReadString('\n')
	if !strings.HasPrefix(histListResp, "OK 1") {
		t.Fatalf("GET_POST_REVISIONS list failed: %s", histListResp)
	}
	histLine, _ := r11.ReadString('\n')
	if !strings.Contains(histLine, "[閒聊] 新世代 nest.svc 上線") {
		t.Fatalf("Expected original title in history: %s", histLine)
	}

	// Query specific revision 1
	conn12, _ := net.Dial("unix", sockPath)
	defer conn12.Close()
	conn12.Write([]byte("GET_POST_REVISIONS 1 1\n"))
	r12 := bufio.NewReader(conn12)
	rev1Resp, _ := r12.ReadString('\n')
	if !strings.HasPrefix(rev1Resp, "OK 1 1") {
		t.Fatalf("GET_POST_REVISIONS rev 1 failed: %s", rev1Resp)
	}
	rev1Payload, _ := io.ReadAll(r12)
	if !strings.Contains(string(rev1Payload), "全站 Reddit 化與 Pebble+SQLite 混合儲存測試。") {
		t.Fatalf("History revision 1 content missing original text: %s", string(rev1Payload))
	}
	t.Logf("EDIT_POST and GET_POST_REVISIONS verified: %s", strings.TrimSpace(histLine))

	// 10b. Test GET_POST_REVISIONS_FILE with target file path
	targetHistPath := filepath.Join(tmpDir, "post_rev1_out.txt")
	connHistFile, _ := net.Dial("unix", sockPath)
	connHistFile.Write([]byte(fmt.Sprintf("GET_POST_REVISIONS_FILE c_chat M.1727800000.A.002 1 %s\n", targetHistPath)))
	rHistFile := bufio.NewReader(connHistFile)
	respHistFile, _ := rHistFile.ReadString('\n')
	connHistFile.Close()
	if !strings.HasPrefix(respHistFile, "OK 1 1") {
		t.Fatalf("GET_POST_REVISIONS_FILE with target failed: %s", respHistFile)
	}
	contentOnDisk, err := os.ReadFile(targetHistPath)
	if err != nil || !strings.Contains(big5uao.Decode(contentOnDisk), "全站 Reddit 化與 Pebble+SQLite 混合儲存測試。") {
		t.Fatalf("GET_POST_REVISIONS_FILE on disk verification failed: %s, err: %v", string(contentOnDisk), err)
	}

	// 11. Test EDIT_COMMENT and GET_COMMENT_REVISIONS (history.pebble)
	conn13, _ := net.Dial("unix", sockPath)
	defer conn13.Close()
	newCommentB := []byte("修改後的推文內容")
	hdr13 := fmt.Sprintf("EDIT_COMMENT %d sysop 0 %d\n", firstCommentID, len(newCommentB))
	conn13.Write([]byte(hdr13))
	conn13.Write(newCommentB)
	r13 := bufio.NewReader(conn13)
	editCResp, _ := r13.ReadString('\n')
	if !strings.HasPrefix(editCResp, "OK 1") {
		t.Fatalf("EDIT_COMMENT failed: %s", editCResp)
	}

	conn14, _ := net.Dial("unix", sockPath)
	defer conn14.Close()
	conn14.Write([]byte(fmt.Sprintf("GET_COMMENT_REVISIONS %d 1\n", firstCommentID)))
	r14 := bufio.NewReader(conn14)
	cHistResp, _ := r14.ReadString('\n')
	if !strings.HasPrefix(cHistResp, "OK 2 1 1") {
		t.Fatalf("GET_COMMENT_REVISIONS rev 1 failed: %s", cHistResp)
	}
	cHistPayload, _ := io.ReadAll(r14)
	if !strings.Contains(string(cHistPayload), "這是純推文，完全不帶 vote 資訊") {
		t.Fatalf("Comment history missing original text: %s", string(cHistPayload))
	}
	t.Logf("EDIT_COMMENT and GET_COMMENT_REVISIONS verified: %s", string(cHistPayload))

	// Posts are hidden (what PTT calls locked) by ID or by their name in
	// .DIR.
	for _, tc := range []struct{ cmd, want string }{
		{"HIDE_POST_FILE gossiping M.1727800000.A.003 1", "OK"},
		{"HIDE_POST_FILE gossiping M.1727800000.A.003 0", "OK"},
		{fmt.Sprintf("HIDE_POST %d 1", p2.ID), "OK"},
		{fmt.Sprintf("HIDE_POST %d 0", p2.ID), "OK"},
		{"HIDE_POST_FILE gossiping M.1727800000.A.003 1", "OK"},
		// A hidden post takes no votes, whatever the caller checked.
		{"CREATE_POST_LIKE_FILE gossiping M.1727800000.A.003 userX 0 1", "ERR locked"},
		{"HIDE_POST_FILE gossiping M.1727800000.A.003 0", "OK"},
		{"HIDE_POST_FILE gossiping M.1.A.404 1", "ERR"},
	} {
		c, _ := net.Dial("unix", sockPath)
		c.Write([]byte(tc.cmd + "\n"))
		resp, _ := bufio.NewReader(c).ReadString('\n')
		c.Close()
		if !strings.HasPrefix(resp, tc.want) {
			t.Fatalf("%s: %s", tc.cmd, resp)
		}
	}

	// Lemmy's API.
	{
		c, _ := net.Dial("unix", sockPath)
		req := fmt.Sprintf(`{"id":%d}`, p2.ID)
		c.Write([]byte(fmt.Sprintf("API GetPost %d\n%s", len(req), req)))
		r := bufio.NewReader(c)
		hdr, _ := r.ReadString('\n')
		body, _ := io.ReadAll(r)
		c.Close()
		if !strings.HasPrefix(hdr, fmt.Sprintf("OK %d", len(body))) || !strings.Contains(string(body), `"post_view"`) {
			t.Fatalf("API GetPost: %q %s", hdr, body)
		}
		c, _ = net.Dial("unix", sockPath)
		c.Write([]byte("API GetPost 10\n{\"id\":404}"))
		resp, _ := bufio.NewReader(c).ReadString('\n')
		c.Close()
		if resp != "ERR couldnt_find_post\n" {
			t.Fatalf("API GetPost 404: %q", resp)
		}
	}

	// Comments are removed and recovered by their comment ID; only their
	// creators delete them (Lemmy's DeleteComment).
	for _, tc := range []struct{ cmd, want string }{
		{fmt.Sprintf("DELETE_COMMENT %d sysop 0", firstCommentID), "ERR no_comment_edit_allowed"},
		{fmt.Sprintf("REMOVE_COMMENT %d sysop 0 spam", firstCommentID), "OK"},
		{fmt.Sprintf("RECOVER_COMMENT %d", firstCommentID), "OK"},
		// A moderator restores only what a moderator removed.
		{fmt.Sprintf("RECOVER_COMMENT %d sysop 0", firstCommentID), "ERR couldnt_find_comment"},
		{fmt.Sprintf("REMOVE_COMMENT %d sysop 0 spam", firstCommentID), "OK"},
		{fmt.Sprintf("RECOVER_COMMENT %d sysop 0 appeal", firstCommentID), "OK"},
		{fmt.Sprintf("DELETE_COMMENT %d piaip 777111", firstCommentID), "OK"},
		{fmt.Sprintf("RECOVER_COMMENT %d sysop 0", firstCommentID), "ERR couldnt_find_comment"},
		{fmt.Sprintf("RECOVER_COMMENT %d", firstCommentID), "OK"},
		{"REMOVE_COMMENT 999 sysop 0 spam", "ERR"},
		{"RECOVER_COMMENT x", "ERR"},
		// Blank text, as Lemmy's invalid_body_field.
		{"CREATE_COMMENT gossiping M.1727800000.A.003 piaip 777111 140.112.1.1 0 2\n ", "ERR invalid_body_field"},
		{fmt.Sprintf("EDIT_COMMENT %d piaip 777111 3\n \n", firstCommentID), "ERR invalid_body_field"},
	} {
		c, _ := net.Dial("unix", sockPath)
		c.Write([]byte(tc.cmd + "\n"))
		resp, _ := bufio.NewReader(c).ReadString('\n')
		c.Close()
		if !strings.HasPrefix(resp, tc.want) {
			t.Fatalf("%s: %s", tc.cmd, resp)
		}
	}

	// 15. CROSSPOST via IPC
	conn15, _ := net.Dial("unix", sockPath)
	defer conn15.Close()
	conn15.Write([]byte("CROSSPOST gossiping M.1727800000.A.003 test M.1727800000.A.999 operator1 12345 1791048300\n"))
	r15 := bufio.NewReader(conn15)
	cpResp, _ := r15.ReadString('\n')
	if !strings.HasPrefix(cpResp, "OK 1 1") {
		t.Fatalf("CROSSPOST failed: %s", cpResp)
	}

	// 16. GET_CROSSPOSTS query via IPC
	conn16, _ := net.Dial("unix", sockPath)
	defer conn16.Close()
	conn16.Write([]byte("GET_CROSSPOSTS gossiping M.1727800000.A.003\n"))
	r16 := bufio.NewReader(conn16)
	cpListHdr, _ := r16.ReadString('\n')
	if !strings.HasPrefix(cpListHdr, "OK 1") {
		t.Fatalf("GET_CROSSPOSTS query failed: %s", cpListHdr)
	}
	cpListBody, _ := io.ReadAll(r16)
	if !strings.Contains(string(cpListBody), "test\tM.1727800000.A.999\toperator1") {
		t.Fatalf("GET_CROSSPOSTS list missing record: %s", string(cpListBody))
	}

	// 17. GET_CROSSPOST_PARENT query via IPC
	conn17, _ := net.Dial("unix", sockPath)
	defer conn17.Close()
	conn17.Write([]byte("GET_CROSSPOST_PARENT test M.1727800000.A.999\n"))
	r17 := bufio.NewReader(conn17)
	originResp, _ := r17.ReadString('\n')
	if !strings.HasPrefix(originResp, "OK gossiping\tM.1727800000.A.003") {
		t.Fatalf("GET_CROSSPOST_PARENT query failed: %s", originResp)
	}
	t.Logf("CROSSPOST, GET_CROSSPOSTS, and GET_CROSSPOST_PARENT IPC verified: %s", strings.TrimSpace(originResp))

	// 18. FETCH_POST_FILE via IPC
	pulledTarget := filepath.Join(tmpDir, "bbshome", "tmp", "pulled_post.txt")
	conn18, _ := net.Dial("unix", sockPath)
	defer conn18.Close()
	conn18.Write([]byte(fmt.Sprintf("FETCH_POST_FILE gossiping M.1727800000.A.003 %s\n", pulledTarget)))
	r18 := bufio.NewReader(conn18)
	pullResp, _ := r18.ReadString('\n')
	if !strings.HasPrefix(pullResp, "OK ") {
		t.Fatalf("FETCH_POST_FILE failed: %s", pullResp)
	}
	var origModified int64
	var titleLen int
	fmt.Sscanf(pullResp, "OK %d %d", &origModified, &titleLen)
	if origModified <= 0 {
		t.Fatalf("Expected positive modified timestamp from FETCH_POST_FILE, got %d", origModified)
	}
	pulledBytes, err := os.ReadFile(pulledTarget)
	if err != nil || len(pulledBytes) == 0 {
		t.Fatalf("Read pulled file failed: %v", err)
	}
	t.Logf("FETCH_POST_FILE verified: %d bytes pulled, modified=%d", len(pulledBytes), origModified)

	// 19. EDIT_POST_FILE with no change returns OK 0 NO_CHANGE
	conn19, _ := net.Dial("unix", sockPath)
	defer conn19.Close()
	noChangeContent := string(big5uao.Decode(pulledBytes))
	noChangeHdr := fmt.Sprintf("EDIT_POST_FILE gossiping M.1727800000.A.003 sysop 0 %d 0 %d\n%s", origModified, len(noChangeContent), noChangeContent)
	conn19.Write([]byte(noChangeHdr))
	r19 := bufio.NewReader(conn19)
	noChangeResp, _ := r19.ReadString('\n')
	if !strings.HasPrefix(noChangeResp, "OK 0") {
		t.Fatalf("Expected OK 0 for no change, got: %s", noChangeResp)
	}
	t.Logf("EDIT_POST_FILE no-change verified: %s", strings.TrimSpace(noChangeResp))

	// 20. OCC Test: First edit updates post and bumps modified timestamp
	conn20a, _ := net.Dial("unix", sockPath)
	defer conn20a.Close()
	editedContent1 := string(big5uao.Decode(pulledBytes)) + "\n這是第一個編輯者追加的內容\n"
	edit1Hdr := fmt.Sprintf("EDIT_POST_FILE gossiping M.1727800000.A.003 bob 0 %d 0 %d\n%s", origModified, len(editedContent1), editedContent1)
	conn20a.Write([]byte(edit1Hdr))
	r20a := bufio.NewReader(conn20a)
	edit1Resp, _ := r20a.ReadString('\n')
	if !strings.HasPrefix(edit1Resp, "OK 1 ") {
		t.Fatalf("Expected OK 1 for first edit, got: %s", edit1Resp)
	}
	var rev1 int
	var newModified int64
	fmt.Sscanf(edit1Resp, "OK %d %d", &rev1, &newModified)
	if newModified <= origModified {
		t.Fatalf("Expected newModified (%d) > origModified (%d)", newModified, origModified)
	}

	// Concurrent edit with stale origModified must return ERR CONFLICT <newModified>
	conn20b, _ := net.Dial("unix", sockPath)
	defer conn20b.Close()
	editedContent2 := string(big5uao.Decode(pulledBytes)) + "\n這是衝突的第二個編輯者內容\n"
	edit2Hdr := fmt.Sprintf("EDIT_POST_FILE gossiping M.1727800000.A.003 alice 0 %d 0 %d\n%s", origModified, len(editedContent2), editedContent2)
	conn20b.Write([]byte(edit2Hdr))
	r20b := bufio.NewReader(conn20b)
	conflictResp, _ := r20b.ReadString('\n')
	expectedConflict := fmt.Sprintf("ERR CONFLICT %d\n", newModified)
	if conflictResp != expectedConflict {
		t.Fatalf("Expected conflict '%s', got: '%s'", expectedConflict, conflictResp)
	}
	t.Logf("OCC Conflict verified: %s", strings.TrimSpace(conflictResp))

	// Retrying with latest modified timestamp must succeed (force overwrite)
	conn20c, _ := net.Dial("unix", sockPath)
	defer conn20c.Close()
	retryHdr := fmt.Sprintf("EDIT_POST_FILE gossiping M.1727800000.A.003 alice 0 %d 0 %d\n%s", newModified, len(editedContent2), editedContent2)
	conn20c.Write([]byte(retryHdr))
	r20c := bufio.NewReader(conn20c)
	retryResp, _ := r20c.ReadString('\n')
	if !strings.HasPrefix(retryResp, "OK 2 ") {
		t.Fatalf("Expected OK 2 for retry edit, got: %s", retryResp)
	}
	t.Logf("OCC Overwrite retry verified: %s", strings.TrimSpace(retryResp))

	// 21. REMOVE_COMMENT_FILE via IPC
	conn21, _ := net.Dial("unix", sockPath)
	defer conn21.Close()
	conn21.Write([]byte("REMOVE_COMMENT_FILE gossiping M.1727800000.A.003 1 sysop 0 違規廣告\n"))
	r21 := bufio.NewReader(conn21)
	delCommentResp, _ := r21.ReadString('\n')
	if !strings.HasPrefix(delCommentResp, "OK ") {
		t.Fatalf("REMOVE_COMMENT_FILE failed: %s", delCommentResp)
	}

	// 22. RENDER_FILE to check deleted comment notice
	conn22, _ := net.Dial("unix", sockPath)
	defer conn22.Close()
	conn22.Write([]byte("RENDER_FILE gossiping M.1727800000.A.003 -\n"))
	r22 := bufio.NewReader(conn22)
	delCommentRenderHdr, _ := r22.ReadString('\n')
	if !strings.HasPrefix(delCommentRenderHdr, "OK") {
		t.Fatalf("RENDER_FILE after delete comment failed: %s", delCommentRenderHdr)
	}
	delCommentRenderBody, _ := io.ReadAll(r22)
	decodedDelComment := big5uao.DecodeSGR66(delCommentRenderBody)
	if !strings.Contains(decodedDelComment, "違規廣告") {
		t.Fatalf("RENDER_FILE missing deleted comment reason: %s", decodedDelComment)
	}
	t.Logf("REMOVE_COMMENT_FILE and tombstone render verified: %s", decodedDelComment)

	// 23. RECOVER_COMMENT_FILE via IPC
	conn23, _ := net.Dial("unix", sockPath)
	defer conn23.Close()
	conn23.Write([]byte("RECOVER_COMMENT_FILE gossiping M.1727800000.A.003 1\n"))
	r23 := bufio.NewReader(conn23)
	undelCommentResp, _ := r23.ReadString('\n')
	if strings.TrimSpace(undelCommentResp) != "OK" {
		t.Fatalf("RECOVER_COMMENT_FILE failed: %s", undelCommentResp)
	}

	// 24. DELETE_POST_FILE is the creator's only; REMOVE_POST_FILE is for
	// moderators (Lemmy's DeletePost and RemovePost).
	connNotMine, _ := net.Dial("unix", sockPath)
	connNotMine.Write([]byte("DELETE_POST_FILE gossiping M.1727800000.A.003 sysop 0\n"))
	notMine, _ := bufio.NewReader(connNotMine).ReadString('\n')
	connNotMine.Close()
	if notMine != "ERR no_post_edit_allowed\n" {
		t.Fatalf("DELETE_POST_FILE by another person: %q", notMine)
	}
	conn24, _ := net.Dial("unix", sockPath)
	defer conn24.Close()
	conn24.Write([]byte("REMOVE_POST_FILE gossiping M.1727800000.A.003 sysop 0 板規刪除\n"))
	r24 := bufio.NewReader(conn24)
	delPostResp, _ := r24.ReadString('\n')
	if !strings.HasPrefix(delPostResp, "OK ") {
		t.Fatalf("REMOVE_POST_FILE failed: %s", delPostResp)
	}

	// 25. GET_POSTS should not include deleted post
	conn25, _ := net.Dial("unix", sockPath)
	defer conn25.Close()
	conn25.Write([]byte("GET_POSTS gossiping 10 0\n"))
	r25 := bufio.NewReader(conn25)
	listHdr25, _ := r25.ReadString('\n')
	listBody25, _ := io.ReadAll(r25)
	if strings.Contains(string(listBody25), "M.1727800000.A.003") {
		t.Fatalf("GET_POSTS should not contain deleted post: %s\n%s", listHdr25, string(listBody25))
	}

	// 26. GET_POSTS gossiping 10 0 deleted should include deleted post
	conn26, _ := net.Dial("unix", sockPath)
	defer conn26.Close()
	conn26.Write([]byte("GET_POSTS gossiping 10 0 deleted\n"))
	r26 := bufio.NewReader(conn26)
	listHdr26, _ := r26.ReadString('\n')
	listBody26, _ := io.ReadAll(r26)
	if !strings.Contains(string(listBody26), "M.1727800000.A.003") {
		t.Fatalf("GET_POSTS deleted should contain deleted post: %s\n%s", listHdr26, string(listBody26))
	}
	t.Logf("GET_POSTS deleted verified: %s\n%s", listHdr26, string(listBody26))

	// 27. RECOVER_POST_FILE via IPC
	conn27, _ := net.Dial("unix", sockPath)
	defer conn27.Close()
	conn27.Write([]byte("RECOVER_POST_FILE gossiping M.1727800000.A.003\n"))
	r27 := bufio.NewReader(conn27)
	undelPostResp, _ := r27.ReadString('\n')
	if strings.TrimSpace(undelPostResp) != "OK" {
		t.Fatalf("RECOVER_POST_FILE failed: %s", undelPostResp)
	}

	// 28. GET_POSTS should now contain undeleted post again
	conn28, _ := net.Dial("unix", sockPath)
	defer conn28.Close()
	conn28.Write([]byte("GET_POSTS gossiping 10 0\n"))
	r28 := bufio.NewReader(conn28)
	r28.ReadString('\n')
	listBody28, _ := io.ReadAll(r28)
	if !strings.Contains(string(listBody28), "M.1727800000.A.003") {
		t.Fatalf("GET_POSTS should contain restored post: %s", string(listBody28))
	}
	t.Logf("RECOVER_POST_FILE and GET_POSTS restore verified: %s", string(listBody28))

	// 29. EDIT_POST_TITLE_FILE via IPC
	conn29, _ := net.Dial("unix", sockPath)
	defer conn29.Close()
	newTitleB = []byte("[爆卦] 標題修改測試成功")
	hdr29 := fmt.Sprintf("EDIT_POST_TITLE_FILE gossiping M.1727800000.A.003 sysop 0 %d\n", len(newTitleB))
	conn29.Write([]byte(hdr29))
	conn29.Write(newTitleB)
	r29 := bufio.NewReader(conn29)
	upTitleResp, _ := r29.ReadString('\n')
	if !strings.HasPrefix(upTitleResp, "OK ") {
		t.Fatalf("EDIT_POST_TITLE_FILE failed: %s", upTitleResp)
	}
	t.Logf("EDIT_POST_TITLE_FILE verified: %s", strings.TrimSpace(upTitleResp))

	// 30. GET_COMMENTS_FILE query via IPC
	conn30, _ := net.Dial("unix", sockPath)
	defer conn30.Close()
	conn30.Write([]byte("GET_COMMENTS_FILE gossiping M.1727800000.A.003 1 10\n"))
	r30 := bufio.NewReader(conn30)
	cmtsHdr, _ := r30.ReadString('\n')
	if !strings.HasPrefix(cmtsHdr, "OK ") {
		t.Fatalf("GET_COMMENTS_FILE failed: %s", cmtsHdr)
	}
	cmtsBody, _ := io.ReadAll(r30)
	if !strings.Contains(string(cmtsBody), "piaip") {
		t.Fatalf("GET_COMMENTS_FILE list missing piaip: %s", string(cmtsBody))
	}
	t.Logf("GET_COMMENTS_FILE verified: %s\n%s", strings.TrimSpace(cmtsHdr), string(cmtsBody))

	// 30b. GET_COMMENTS_FILE query filtered by author
	conn30b, _ := net.Dial("unix", sockPath)
	defer conn30b.Close()
	conn30b.Write([]byte("GET_COMMENTS_FILE gossiping M.1727800000.A.003 1 10 piaip -\n"))
	r30b := bufio.NewReader(conn30b)
	cmtsHdrB, _ := r30b.ReadString('\n')
	if !strings.HasPrefix(cmtsHdrB, "OK 1 1") {
		t.Fatalf("GET_COMMENTS_FILE filtered by author failed: %s", cmtsHdrB)
	}

	// 30c. GET_COMMENTS_FILE query filtered by non-existent author
	conn30c, _ := net.Dial("unix", sockPath)
	defer conn30c.Close()
	conn30c.Write([]byte("GET_COMMENTS_FILE gossiping M.1727800000.A.003 1 10 non_existent_user -\n"))
	r30c := bufio.NewReader(conn30c)
	cmtsHdrC, _ := r30c.ReadString('\n')
	if !strings.HasPrefix(cmtsHdrC, "OK 0 0") {
		t.Fatalf("GET_COMMENTS_FILE filtered by non-existent author failed: %s", cmtsHdrC)
	}

	// 30d. Multiline comment and GET_COMMENTS_FILE single-line TSV escaping test
	conn30d, _ := net.Dial("unix", sockPath)
	defer conn30d.Close()
	multilineB := []byte("第一行留言\n第二行留言\n第三行留言")
	hdr30d := fmt.Sprintf("CREATE_COMMENT gossiping M.1727800000.A.003 hungte 12345 127.0.0.1 0 %d 1\n", len(multilineB))
	conn30d.Write([]byte(hdr30d))
	conn30d.Write(multilineB)
	r30d := bufio.NewReader(conn30d)
	cmtRespD, _ := r30d.ReadString('\n')
	if !strings.HasPrefix(cmtRespD, "OK 2") {
		t.Fatalf("Add multiline comment failed: %s", cmtRespD)
	}

	conn30e, _ := net.Dial("unix", sockPath)
	defer conn30e.Close()
	conn30e.Write([]byte("GET_COMMENTS_FILE gossiping M.1727800000.A.003 2 1 hungte -\n"))
	r30e := bufio.NewReader(conn30e)
	cmtsHdrE, _ := r30e.ReadString('\n')
	if !strings.HasPrefix(cmtsHdrE, "OK 1 1") {
		t.Fatalf("GET_COMMENTS_FILE multiline query header failed: %s", cmtsHdrE)
	}
	cmtsBodyE, _ := io.ReadAll(r30e)
	bodyStr := strings.TrimRight(string(cmtsBodyE), "\n")
	tsvLines := strings.Split(bodyStr, "\n")
	if len(tsvLines) != 1 {
		t.Fatalf("Expected exactly 1 TSV line for multiline comment, got %d lines: %q", len(tsvLines), bodyStr)
	}
	if !strings.Contains(tsvLines[0], "第一行留言\t第二行留言\t第三行留言") {
		t.Fatalf("Expected escaped newlines in TSV, got: %s", tsvLines[0])
	}

	// 30f. Test EDIT_COMMENT_FILE with multiline and verify GET_COMMENTS_FILE returns \r
	conn30f, _ := net.Dial("unix", sockPath)
	defer conn30f.Close()
	multilineUpdateB := []byte("修改第一行\n修改第二行\n修改第三行")
	hdr30f := fmt.Sprintf("EDIT_COMMENT_FILE gossiping M.1727800000.A.003 1 piaip 0 %d\n", len(multilineUpdateB))
	conn30f.Write([]byte(hdr30f))
	conn30f.Write(multilineUpdateB)
	r30f := bufio.NewReader(conn30f)
	upRespF, _ := r30f.ReadString('\n')
	if !strings.HasPrefix(upRespF, "OK") {
		t.Fatalf("EDIT_COMMENT_FILE with multiline failed: %s", upRespF)
	}

	conn30g, _ := net.Dial("unix", sockPath)
	defer conn30g.Close()
	conn30g.Write([]byte("GET_COMMENTS_FILE gossiping M.1727800000.A.003 1 1 piaip -\n"))
	r30g := bufio.NewReader(conn30g)
	cmtsHdrG, _ := r30g.ReadString('\n')
	if !strings.HasPrefix(cmtsHdrG, "OK 1 1") {
		t.Fatalf("GET_COMMENTS_FILE after multiline update failed: %s", cmtsHdrG)
	}
	cmtsBodyG, _ := io.ReadAll(r30g)
	bodyStrG := strings.TrimRight(string(cmtsBodyG), "\n")
	if !strings.Contains(bodyStrG, "修改第一行	修改第二行	修改第三行") {
		t.Fatalf("Expected \\r multiline in GET_COMMENTS_FILE after update, got: %s", bodyStrG)
	}

	// 31. COMMENT_COUNT_FILE query via IPC
	conn31, _ := net.Dial("unix", sockPath)
	defer conn31.Close()
	conn31.Write([]byte("COMMENT_COUNT_FILE gossiping M.1727800000.A.003\n"))
	r31 := bufio.NewReader(conn31)
	cmtCountResp, _ := r31.ReadString('\n')
	// Two comment records: the deleted one (kept as a tombstone) and the multiline one.
	if strings.TrimSpace(cmtCountResp) != "OK 2" {
		t.Fatalf("COMMENT_COUNT_FILE failed: %s", cmtCountResp)
	}
	t.Logf("COMMENT_COUNT_FILE verified: %s", strings.TrimSpace(cmtCountResp))

	// 32. CREATE_POST with money, then SET_META_FILE as mbbsd changes filemode/money
	connMeta1, _ := net.Dial("unix", sockPath)
	defer connMeta1.Close()
	metaTitle, metaBody := "money post", "body"
	fmt.Fprintf(connMeta1, "CREATE_POST gossiping M.1727800099.A.099 hungte 528280978408 0 123 0 0 %d %d\n%s%s", len(metaTitle), len(metaBody), metaTitle, metaBody)
	if resp, _ := bufio.NewReader(connMeta1).ReadString('\n'); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("CREATE_POST with money failed: %s", resp)
	}
	if p, err := st.GetPostByCommunityFile("gossiping", "M.1727800099.A.099"); err != nil || p.Money != 123 || p.CreatorID != model.MakePersonID(1000, 123) {
		t.Fatalf("CREATE_POST with money: post=%+v err=%v", p, err)
	}
	connMeta2, _ := net.Dial("unix", sockPath)
	defer connMeta2.Close()
	// FILE_MARKED (0x02), and money changed
	connMeta2.Write([]byte("SET_META_FILE gossiping M.1727800099.A.099 2 77\n"))
	if resp, _ := bufio.NewReader(connMeta2).ReadString('\n'); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("SET_META_FILE failed: %s", resp)
	}
	if p, err := st.GetPostByCommunityFile("gossiping", "M.1727800099.A.099"); err != nil || p.Filemode != 2 || p.Money != 77 {
		t.Fatalf("SET_META_FILE: post=%+v err=%v", p, err)
	}
	connMeta3, _ := net.Dial("unix", sockPath)
	defer connMeta3.Close()
	connMeta3.Write([]byte("SET_META_FILE gossiping M.0000000000.A.000 0 0\n"))
	if resp, _ := bufio.NewReader(connMeta3).ReadString('\n'); !strings.HasPrefix(resp, "ERR") {
		t.Fatalf("SET_META_FILE of an unknown post: %s", resp)
	}
	t.Logf("CREATE_POST money and SET_META_FILE verified")

	// 33. The site signature apart from the content, and an edit shown in it
	ask := func(req string) string {
		c, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.Write([]byte(req))
		resp, _ := bufio.NewReader(c).ReadString('\n')
		return resp
	}
	hx := func(s string) string { return hex.EncodeToString([]byte(s)) }
	sigBody, sig := "body\n", "※ 發信站: x, 來自: 1.2.3.4\n"
	if resp := ask(fmt.Sprintf("CREATE_POST gossiping M.1727800100.A.100 hungte 0 0 0 0 0 2 %d %s\nhi%s",
		len(sigBody), hx(sig), sigBody)); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("CREATE_POST with a site signature: %s", resp)
	}
	p, err := st.GetPostByCommunityFile("gossiping", "M.1727800100.A.100")
	if err != nil || p.Content != sigBody || p.BBSSiteSig != sig {
		t.Fatalf("CREATE_POST with a site signature: %+v %v", p, err)
	}
	edited, mark := "body2\n", "※ 編輯: hungte (5.6.7.8), 12/01/2026 00:00:00"
	if resp := ask(fmt.Sprintf("EDIT_POST_FILE gossiping M.1727800100.A.100 hungte 0 %d 2 %d %s\nhi%s",
		p.Modified, len(edited), hx(mark), edited)); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("EDIT_POST_FILE with edit_mark: %s", resp)
	}
	if p, _ = st.GetPostByCommunityFile("gossiping", "M.1727800100.A.100"); p.Content != edited ||
		p.BBSSiteSig != sig || p.BBSEditMark != mark {
		t.Fatalf("after EDIT_POST_FILE: %+v", p)
	}
	if resp := ask("SPLIT_SITE_SIG gossiping 1\n"); !strings.HasPrefix(resp, "OK ") {
		t.Fatalf("SPLIT_SITE_SIG: %s", resp)
	}
	t.Logf("site signature verified")
}

func TestFilterEncodingBig5(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "post_big5_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	dataDir := filepath.Join(tmpDir, "data")
	cacheDir := filepath.Join(tmpDir, "cache")

	engine, err := storage.OpenEngine(storage.Config{
		DataDir:        dataDir,
		CacheDir:       cacheDir,
		CacheSizeMB:    16,
		FlushSeconds:   1,
		FilterEncoding: "big5", // Default
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	// 1. Create a Post with UTF-8 content
	p, err := engine.CreatePost(&model.Post{
		Community:   "gossiping",
		PostFile:    "M.1727800000.A.999",
		Title:       "繁體中文字串",
		CreatorName: "hungte",
		Content:     "繁體中文測試內容。\n",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. Add Comment with UTF-8
	_, err = engine.AddComment(&model.Comment{
		PostID:      p.ID,
		CreatorName: "piaip",
		Content:     "推推繁體推文",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. Verify Cache File on disk is converted to Big5-UAO!
	cachePath := engine.CacheFilePath(p)
	cacheBytes, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}

	// Decoding it with big5uao.Decode MUST yield the original UTF-8 text!
	decoded := string(big5uao.Decode(cacheBytes))
	if !strings.Contains(decoded, "繁體中文測試內容") || !strings.Contains(decoded, "推推繁體推文") {
		t.Fatalf("Expected decoded Big5 cache to contain original UTF-8 content, got: %s", decoded)
	}

	// 4. Verify DB (Pebble) is ALWAYS strictly UTF-8!
	fetchedPost, err := engine.GetPost(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fetchedPost.Content != "繁體中文測試內容。\n" {
		t.Fatalf("Database content should be strictly UTF-8, got: %q", fetchedPost.Content)
	}
	t.Logf("FilterEncoding=big5 verified: Cache file is Big5-UAO, DB is strictly UTF-8!")
}

func TestCrosspostTracking(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "post_crosspost_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	cfg := storage.Config{
		BBSHome:      tempDir,
		DataDir:      filepath.Join(tempDir, "db"),
		CacheDir:     filepath.Join(tempDir, "cache"),
		CacheSizeMB:  16,
		FlushSeconds: 1,
	}

	engine, err := storage.OpenEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	// 1. Create source post in Gossiping
	srcPost, err := engine.CreatePost(&model.Post{
		Community:   "Gossiping",
		PostFile:    "M.1727800000.A.001",
		Title:       "[爆卦] 原創好文",
		CreatorName: "alice",
		CreatedAt:   1727800000,
		Content:     "這是一篇原創好文本文內容。",
	})
	if err != nil {
		t.Fatal(err)
	}
	if srcPost.NumCrossposts != 0 {
		t.Fatalf("expected 0 crossposts initially, got %d", srcPost.NumCrossposts)
	}

	// 2. Add crosspost to "Test"
	rec1, count1, err := engine.AddCrosspost("Gossiping", "M.1727800000.A.001", "Test", "M.1727800000.A.002", "bob", 12345, 1727800100, false)
	if err != nil {
		t.Fatal(err)
	}
	if count1 != 1 || rec1.TargetCommunity != "Test" {
		t.Fatalf("unexpected crosspost result: count=%d, rec=%+v", count1, rec1)
	}

	// 3. Add second crosspost to "HatePolitics"
	rec2, count2, err := engine.AddCrosspost("Gossiping", "M.1727800000.A.001", "HatePolitics", "M.1727800000.A.003", "charlie", 67890, 1727800200, false)
	if err != nil {
		t.Fatal(err)
	}
	if count2 != 2 || rec2.TargetCommunity != "HatePolitics" {
		t.Fatalf("unexpected second crosspost result: count=%d, rec=%+v", count2, rec2)
	}

	// Verify updated source post has NumCrossposts == 2
	refetched, err := engine.GetPost(srcPost.ID)
	if err != nil {
		t.Fatal(err)
	}
	if refetched.NumCrossposts != 2 {
		t.Fatalf("expected 2 crossposts on refetched post, got %d", refetched.NumCrossposts)
	}

	// 4. Query crossposts list
	list, err := engine.GetCrossposts("Gossiping", "M.1727800000.A.001")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 crossposts in list, got %d", len(list))
	}
	if list[0].TargetCommunity != "Test" || list[1].TargetCommunity != "HatePolitics" {
		t.Fatalf("unexpected crosspost targets: %+v, %+v", list[0], list[1])
	}

	// 5. Query origin of crossposted post
	originPost, originRec, err := engine.GetOriginPost("Test", "M.1727800000.A.002")
	if err != nil {
		t.Fatal(err)
	}
	if originPost == nil || originPost.ID != srcPost.ID {
		t.Fatalf("expected origin post ID %d, got %+v", srcPost.ID, originPost)
	}
	if originRec.CreatorName != "bob" {
		t.Fatalf("expected operator bob, got %s", originRec.CreatorName)
	}

	// 6. Non-crosspost origin query returns nil
	nonOrigin, _, err := engine.GetOriginPost("Gossiping", "M.1727800000.A.001")
	if err != nil {
		t.Fatal(err)
	}
	if nonOrigin != nil {
		t.Fatalf("expected nil for non-crosspost post, got %+v", nonOrigin)
	}

	// 7. Disaster Recovery Rebuild Test: Rebuild SQLite from Pebble
	rebuiltPosts, _, err := engine.RebuildSQLiteFromPebble()
	if err != nil {
		t.Fatal(err)
	}
	if rebuiltPosts != 1 {
		t.Fatalf("expected 1 rebuilt post, got %d", rebuiltPosts)
	}

	postAfterRebuild, err := engine.GetPost(srcPost.ID)
	if err != nil {
		t.Fatal(err)
	}
	if postAfterRebuild.NumCrossposts != 2 {
		t.Fatalf("expected 2 crossposts after rebuild, got %d", postAfterRebuild.NumCrossposts)
	}

	rebuiltList, err := engine.GetCrossposts("Gossiping", "M.1727800000.A.001")
	if err != nil {
		t.Fatal(err)
	}
	if len(rebuiltList) != 2 {
		t.Fatalf("expected 2 crossposts after rebuild, got %d", len(rebuiltList))
	}

	rebuiltOrigin, _, err := engine.GetOriginPost("HatePolitics", "M.1727800000.A.003")
	if err != nil {
		t.Fatal(err)
	}
	if rebuiltOrigin == nil || rebuiltOrigin.ID != srcPost.ID {
		t.Fatalf("expected origin post ID %d after rebuild, got %+v", srcPost.ID, rebuiltOrigin)
	}

	t.Logf("Crosspost tracking, Pebble persistence, and Disaster Recovery verified cleanly!")
}

func TestPostAndCommentDeletion(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "post_delete_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	dataDir := filepath.Join(tmpDir, "data")
	cacheDir := filepath.Join(tmpDir, "cache")
	bbsHome := filepath.Join(tmpDir, "bbs")

	engine, err := storage.OpenEngine(storage.Config{
		DataDir:        dataDir,
		CacheDir:       cacheDir,
		CacheSizeMB:    16,
		BBSHome:        bbsHome,
		FilterEncoding: "utf-8",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	// 1. Create a post with comments
	post, err := engine.CreatePost(&model.Post{
		Community:   "Gossiping",
		PostFile:    "M.1727800000.A.001",
		Title:       "[問卦] 刪除與軟刪除機制測試",
		CreatorName: "testuser",
		CreatorID:   12345,
		CreatedAt:   1791000000,
		Content:     "這是一篇測試刪除的文章本文內容。\n第二行內容。",
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _ = engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "commenter1",
		CreatedAt:   1791000010,
		Content:     "推文第一則",
	})
	_, _ = engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "spammer",
		CreatedAt:   1791000020,
		Content:     "廣告推文：買點數卡加Line",
	})
	_, _ = engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "commenter3",
		CreatedAt:   1791000030,
		Content:     "推文第三則",
	})

	// Verify initial state
	engine.FlushDirtyDeltas()
	initialPost, _ := engine.GetPost(post.ID)
	if initialPost.NumComments != 3 {
		t.Fatalf("expected 3 comments, got %d", initialPost.NumComments)
	}

	// 2. Delete Comment #2 (spammer)
	cRev, err := engine.DeleteComment(post.ID, 2, "sysop", 0, "違規廣告推文")
	if err != nil {
		t.Fatalf("DeleteComment failed: %v", err)
	}
	if cRev != 1 {
		t.Fatalf("expected comment revision 1, got %d", cRev)
	}

	// Verify comment history created
	cHist, err := engine.GetCommentHistory(post.ID, 2, 1)
	if err != nil {
		t.Fatalf("GetCommentHistory failed: %v", err)
	}
	if cHist.Content != "廣告推文：買點數卡加Line" {
		t.Fatalf("expected original comment in history, got %s", cHist.Content)
	}
	if cHist.Action != "remove" || cHist.Reason != "違規廣告推文" {
		t.Fatalf("expected action=remove, reason=違規廣告推文, got %+v", cHist)
	}

	// Verify rendered text shows tombstone and preserves sequence
	rendered, err := engine.RenderFullPostText(post.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	rStr := string(rendered)
	if !strings.Contains(rStr, "\x1ecommenter1|") || !strings.Contains(rStr, "\x1e!spammer|") || !strings.Contains(rStr, "\x1ecommenter3|") {
		t.Fatalf("rendered output broke comment sequence:\n%s", rStr)
	}
	if strings.Contains(rStr, "買點數卡") {
		t.Fatalf("rendered output still contains deleted spam content:\n%s", rStr)
	}
	if !strings.Contains(rStr, "違規廣告推文") {
		t.Fatalf("rendered output missing tombstone reason:\n%s", rStr)
	}
	t.Logf("Rendered text with deleted comment:\n%s", rStr)

	// num_comments is unchanged: the deleted comment stays as a tombstone
	updatedPost, _ := engine.GetPost(post.ID)
	if updatedPost.NumComments != 3 {
		t.Fatalf("expected num_comments=3 (with tombstone) after comment deletion, got %d", updatedPost.NumComments)
	}

	// 3. Undelete Comment #2
	if err := engine.UndeleteComment(post.ID, 2); err != nil {
		t.Fatalf("UndeleteComment failed: %v", err)
	}
	restoredRender, _ := engine.RenderFullPostText(post.ID, false)
	if !strings.Contains(string(restoredRender), "買點數卡加Line") {
		t.Fatalf("undeleted comment content not restored:\n%s", string(restoredRender))
	}

	// Re-delete comment for subsequent tests
	_, _ = engine.DeleteComment(post.ID, 2, "sysop", 0, "違規廣告推文")

	// 4. Delete Post
	pRev, err := engine.DeletePost(post.ID, "sysop", 0, "板規違規刪除")
	if err != nil {
		t.Fatalf("DeletePost failed: %v", err)
	}
	if pRev != 1 {
		t.Fatalf("expected post revision 1, got %d", pRev)
	}

	// Verify post history created
	pHist, err := engine.GetPostHistory(post.ID, 1)
	if err != nil {
		t.Fatalf("GetPostHistory failed: %v", err)
	}
	if !strings.Contains(pHist.Content, "這是一篇測試刪除的文章本文內容") {
		t.Fatalf("expected original post content in history, got %s", pHist.Content)
	}
	if pHist.Action != "delete" || pHist.Reason != "板規違規刪除" {
		t.Fatalf("expected action=delete, reason=板規違規刪除, got %+v", pHist)
	}

	// Check post state
	delPost, err := engine.GetPost(post.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !delPost.DeletedOrRemoved() || delPost.ModPersonName != "sysop" || delPost.Reason != "板規違規刪除" {
		t.Fatalf("post not marked deleted properly: %+v", delPost)
	}

	// Check ListPosts: should NOT return deleted post
	activePosts, err := engine.ListPosts("Gossiping", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(activePosts) != 0 {
		t.Fatalf("expected 0 active posts, got %d", len(activePosts))
	}

	// Check ListDeletedPosts: SHOULD return deleted post
	deletedPosts, err := engine.ListDeletedPosts("Gossiping", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(deletedPosts) != 1 || deletedPosts[0].ID != post.ID {
		t.Fatalf("expected 1 deleted post, got %+v", deletedPosts)
	}

	// Check rendered output for deleted post
	delRendered, err := engine.RenderFullPostText(post.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(delRendered), "板規違規刪除") {
		t.Fatalf("expected deletion notice in render, got: %s", string(delRendered))
	}

	// 5. Test Disaster Recovery Rebuild
	rebuiltPosts, rebuiltComments, err := engine.RebuildSQLiteFromPebble()
	if err != nil {
		t.Fatal(err)
	}
	// rebuiltPosts counts non-deleted posts (0 active posts), and rebuiltComments counts all comments including tombstones (3)
	if rebuiltPosts != 0 {
		t.Fatalf("expected 0 active rebuilt posts, got %d", rebuiltPosts)
	}
	if rebuiltComments != 3 {
		t.Fatalf("expected 3 comments (with tombstone) after rebuild, got %d", rebuiltComments)
	}

	// Verify post can still be queried from SQLite as deleted after rebuild
	postAfterRebuild, err := engine.GetPost(post.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !postAfterRebuild.DeletedOrRemoved() || postAfterRebuild.Reason != "板規違規刪除" {
		t.Fatalf("expected post to remain deleted after rebuild, got %+v", postAfterRebuild)
	}

	// 6. Undelete Post
	if err := engine.UndeletePost(post.ID); err != nil {
		t.Fatalf("UndeletePost failed: %v", err)
	}
	undelPost, err := engine.GetPost(post.ID)
	if err != nil {
		t.Fatal(err)
	}
	if undelPost.DeletedOrRemoved() {
		t.Fatalf("post should not be deleted after undelete: %+v", undelPost)
	}

	restoredActive, err := engine.ListPosts("Gossiping", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(restoredActive) != 1 {
		t.Fatalf("expected 1 restored post in ListPosts, got %d", len(restoredActive))
	}

	t.Logf("Post and Comment soft-deletion, history archiving, and undeletion verified successfully!")
}

func TestUpdateTitleAndCommentManagement(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "post_title_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	dataDir := filepath.Join(tmpDir, "data")
	cacheDir := filepath.Join(tmpDir, "cache")
	bbsHome := filepath.Join(tmpDir, "bbs")

	engine, err := storage.OpenEngine(storage.Config{
		DataDir:        dataDir,
		CacheDir:       cacheDir,
		CacheSizeMB:    16,
		BBSHome:        bbsHome,
		FilterEncoding: "utf-8",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	// 1. Create post
	p, err := engine.CreatePost(&model.Post{
		Community:   "TestBoard",
		PostFile:    "M.1727800000.A.001",
		Title:       "[舊標題] 原始文章標題",
		CreatorName: "author1",
		CreatorID:   1234,
		CreatedAt:   1791000000,
		Content:     "這是文章本文內容。",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. Update post title
	rev, err := engine.UpdatePostTitle(p.ID, "[新標題] 已修改文章標題", "mod1", 0)
	if err != nil {
		t.Fatalf("UpdatePostTitle failed: %v", err)
	}
	if rev != 1 {
		t.Fatalf("expected revision 1, got %d", rev)
	}

	// Verify title updated in DB
	updatedP, err := engine.GetPost(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedP.Title != "[新標題] 已修改文章標題" {
		t.Fatalf("expected updated title, got: %s", updatedP.Title)
	}

	// Verify previous title saved in history
	hist, err := engine.GetPostHistory(p.ID, 1)
	if err != nil {
		t.Fatalf("GetPostHistory failed: %v", err)
	}
	if hist.Title != "[舊標題] 原始文章標題" {
		t.Fatalf("expected old title in history, got: %s", hist.Title)
	}
	if hist.Action != "update_title" || hist.EditorName != "mod1" {
		t.Fatalf("expected action=update_title, editor=mod1, got %+v", hist)
	}

	// Update with same title should be no-op (revision 0)
	revNoChange, err := engine.UpdatePostTitle(p.ID, "[新標題] 已修改文章標題", "mod1", 0)
	if err != nil || revNoChange != 0 {
		t.Fatalf("expected rev=0 for identical title, got %d (err: %v)", revNoChange, err)
	}

	// 3. Comment Management: add 5 comments
	for i := 1; i <= 5; i++ {
		_, _ = engine.AddComment(&model.Comment{
			PostID:      p.ID,
			CreatorName: fmt.Sprintf("user%d", i),
			CreatedAt:   int64(1791000000 + i*10),
			Content:     fmt.Sprintf("第 %d 則推文內容", i),
		})
	}
	engine.FlushDirtyDeltas()

	// Query comments
	cmts, err := engine.GetComments(p.ID, 1, 10)
	if err != nil || len(cmts) != 5 {
		t.Fatalf("expected 5 comments, got %d (err: %v)", len(cmts), err)
	}

	cnt, err := engine.GetCommentCount(p.ID)
	if err != nil || cnt != 5 {
		t.Fatalf("expected comment count 5, got %d", cnt)
	}

	// 4. Delete comment #3
	cRev, err := engine.DeleteComment(p.ID, 3, "mod1", 0, "洗板水桶")
	if err != nil || cRev != 1 {
		t.Fatalf("DeleteComment failed: rev=%d, err=%v", cRev, err)
	}

	// Verify comment #3 is marked deleted with reason
	cmtsAfterDel, err := engine.GetComments(p.ID, 1, 10)
	if err != nil || len(cmtsAfterDel) != 5 {
		t.Fatalf("expected 5 comments after delete, got %d", len(cmtsAfterDel))
	}
	if !cmtsAfterDel[2].DeletedOrRemoved() || cmtsAfterDel[2].Reason != "洗板水桶" {
		t.Fatalf("expected comment #3 to be deleted with reason, got %+v", cmtsAfterDel[2])
	}
	if cmtsAfterDel[0].DeletedOrRemoved() || cmtsAfterDel[1].DeletedOrRemoved() || cmtsAfterDel[3].DeletedOrRemoved() {
		t.Fatalf("other comments should not be deleted")
	}

	// 5. Undelete comment #3
	if err := engine.UndeleteComment(p.ID, 3); err != nil {
		t.Fatalf("UndeleteComment failed: %v", err)
	}
	cmtsAfterUndel, _ := engine.GetComments(p.ID, 1, 10)
	if cmtsAfterUndel[2].DeletedOrRemoved() {
		t.Fatalf("expected comment #3 to be restored")
	}

	t.Logf("UpdateTitle and Comment Management verified successfully!")
}

func TestDeleteCommunity(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "delete_comm_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	cfg := storage.Config{
		DataDir:        tempDir,
		CacheDir:       filepath.Join(tempDir, "cache"),
		CacheSizeMB:    16,
		FlushSeconds:   1,
		FilterEncoding: "utf-8",
	}

	engine, err := storage.OpenEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	// 1. Create posts and comments in "trashboard"
	p1, err := engine.CreatePost(&model.Post{
		Community:   "trashboard",
		PostFile:    "M.111.A.001",
		Title:       "文章一",
		CreatorName: "user1",
		Content:     "內文一",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = engine.AddComment(&model.Comment{PostID: p1.ID, CreatorName: "c1", Content: "推文一"})
	_, _ = engine.AddComment(&model.Comment{PostID: p1.ID, CreatorName: "c2", Content: "推文二"})

	p2, err := engine.CreatePost(&model.Post{
		Community:   "trashboard",
		PostFile:    "M.111.A.002",
		Title:       "文章二",
		CreatorName: "user2",
		Content:     "內文二",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = engine.AddComment(&model.Comment{PostID: p2.ID, CreatorName: "c3", Content: "推文三"})

	// 2. Create post in "keepboard"
	pKeep, err := engine.CreatePost(&model.Post{
		Community:   "keepboard",
		PostFile:    "M.222.A.001",
		Title:       "保留文章",
		CreatorName: "user3",
		Content:     "保留內文",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = engine.AddComment(&model.Comment{PostID: pKeep.ID, CreatorName: "c4", Content: "保留推文"})

	// 3. Remove community "trashboard": its posts stay under its ID
	trashID, err := engine.RemoveCommunity("trashboard", 0, "")
	if err != nil || trashID == 0 {
		t.Fatalf("RemoveCommunity failed: id=%d, err=%v", trashID, err)
	}
	if kept, err := engine.GetPost(p1.ID); err != nil || kept.CommunityID != trashID || kept.Community != "trashboard" {
		t.Fatalf("expected p1 to be kept under #%d after removal, got %+v, err=%v", trashID, kept, err)
	}
	if list, _ := engine.ListPosts("trashboard", 10, 0); len(list) != 0 {
		t.Fatalf("expected no posts listed for the deleted name, got %d", len(list))
	}

	// A new board with the same name gets a new ID and none of the old posts.
	pNew, err := engine.CreatePost(&model.Post{
		Community:   "TrashBoard",
		PostFile:    "M.111.A.001",
		Title:       "新板文章",
		CreatorName: "user4",
		Content:     "新板內文",
	})
	if err != nil {
		t.Fatal(err)
	}
	if pNew.CommunityID == trashID || pNew.ID == p1.ID {
		t.Fatalf("expected the re-created board to get a new ID, got #%d (post %d)", pNew.CommunityID, pNew.ID)
	}
	if list, _ := engine.ListPosts("trashboard", 10, 0); len(list) != 1 || list[0].ID != pNew.ID {
		t.Fatalf("expected only the new post listed for the re-created board, got %+v", list)
	}

	// 4. Purge the deleted community by ID
	postsDel, commentsDel, err := engine.PurgeCommunity(trashID)
	if err != nil {
		t.Fatalf("PurgeCommunity failed: %v", err)
	}
	if postsDel != 2 || commentsDel != 3 {
		t.Fatalf("expected 2 posts and 3 comments deleted, got posts=%d, comments=%d", postsDel, commentsDel)
	}
	if _, ok := engine.Communities().Get(trashID); ok {
		t.Fatalf("expected #%d to be unregistered after purge", trashID)
	}

	// 5. Verify the old trashboard posts are gone
	if _, err := engine.GetPost(p1.ID); err == nil {
		t.Fatalf("expected p1 to be deleted")
	}
	if _, err := engine.GetPost(p2.ID); err == nil {
		t.Fatalf("expected p2 to be deleted")
	}
	cmts1, _ := engine.GetComments(p1.ID, 1, 10)
	if len(cmts1) != 0 {
		t.Fatalf("expected p1 comments to be deleted, got %d", len(cmts1))
	}
	cmts2, _ := engine.GetComments(p2.ID, 1, 10)
	if len(cmts2) != 0 {
		t.Fatalf("expected p2 comments to be deleted, got %d", len(cmts2))
	}

	// 6. Verify keepboard and the new trashboard are intact
	keptPost, err := engine.GetPost(pKeep.ID)
	if err != nil || keptPost == nil {
		t.Fatalf("expected pKeep to remain, got err: %v", err)
	}
	keptCmts, _ := engine.GetComments(pKeep.ID, 1, 10)
	if len(keptCmts) != 1 {
		t.Fatalf("expected 1 comment for keepboard, got %d", len(keptCmts))
	}
	if p, err := engine.GetPostByCommunityFile("trashboard", "M.111.A.001"); err != nil || p.ID != pNew.ID {
		t.Fatalf("expected the new trashboard post to remain, got %+v, err=%v", p, err)
	}

	t.Logf("Soft delete and purge of communities verified successfully!")
}

func TestPurgePost(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "purge_post_test_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	cfg := storage.Config{
		DataDir:        tempDir,
		CacheDir:       filepath.Join(tempDir, "cache"),
		CacheSizeMB:    16,
		FlushSeconds:   1,
		FilterEncoding: "utf-8",
	}

	engine, err := storage.OpenEngine(cfg)
	if err != nil {
		t.Fatalf("failed to create engine: %v", err)
	}
	defer engine.Close()

	p, err := engine.CreatePost(&model.Post{
		Community:   "testboard",
		PostFile:    "M.111.A.001",
		Title:       "To be purged",
		CreatorName: "tester",
		CreatedAt:   1727800000,
		Content:     "This post will be purged",
	})
	if err != nil {
		t.Fatalf("CreatePost failed: %v", err)
	}

	_, err = engine.AddComment(&model.Comment{
		PostID:      p.ID,
		CreatorName: "commenter",
		Content:     "A comment",
		CreatedAt:   1727800001,
	})
	if err != nil {
		t.Fatalf("AddComment failed: %v", err)
	}

	// Purge post
	if err := engine.PurgePostByCommunityFile("testboard", "M.111.A.001"); err != nil {
		t.Fatalf("PurgePostByCommunityFile failed: %v", err)
	}

	// Verify post is gone
	if _, err := engine.GetPost(p.ID); err == nil {
		t.Fatalf("expected post to be deleted from DB")
	}
	cmts, _ := engine.GetComments(p.ID, 1, 10)
	if len(cmts) != 0 {
		t.Fatalf("expected comments to be deleted, got %d", len(cmts))
	}

	// Re-create should succeed with same community and post_file (unique constraint not violated)
	p2, err := engine.CreatePost(&model.Post{
		Community:   "testboard",
		PostFile:    "M.111.A.001",
		Title:       "Re-created post",
		CreatorName: "tester",
		CreatedAt:   1727800000,
		Content:     "This is new content",
	})
	if err != nil {
		t.Fatalf("Re-creating post after purge failed: %v", err)
	}
	if p2.ID == 0 {
		t.Fatalf("expected positive ID on recreated post")
	}
	t.Logf("PurgePost and recreation verified successfully!")
}

func TestImportBoardCancellationAndWorkers(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "post_import_cancel_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	sockPath := filepath.Join(tmpDir, "post.sock")
	dbDir := filepath.Join(tmpDir, "db")
	cacheDir := filepath.Join(tmpDir, "cache")
	bbsHome := filepath.Join(tmpDir, "bbshome")

	cfg := config.DefaultConfig(bbsHome)
	cfg.Engines = []config.EngineLocation{
		{
			Index:    0,
			DataDir:  dbDir,
			CacheDir: cacheDir,
		},
	}
	cfg.UnixSocket = sockPath
	cfg.ImportWorkers = 2

	st, err := storage.OpenStorage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := daemon.NewServer(daemon.ServerConfig{
		BBSHome:        bbsHome,
		UnixSocket:     sockPath,
		FilterEncoding: "utf-8",
		ImportWorkers:  cfg.ImportWorkers,
	}, st)

	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	// Create test board with 50 posts
	boardDir := filepath.Join(bbsHome, "boards", "t", "testboard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}

	var dirBuf []byte
	for i := 1; i <= 50; i++ {
		fn := fmt.Sprintf("M.1728000000.A.%03d", i)
		content := fmt.Sprintf("Article content %d\n--\n※ 發信站: 批踢踢實業坊\n推 user: 推文 %d 10/01 12:00\n", i, i)
		if err := os.WriteFile(filepath.Join(boardDir, fn), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}

		hdr := make([]byte, importer.FileHeaderSize)
		copy(hdr[0:28], fn)
		binary.LittleEndian.PutUint32(hdr[28:32], uint32(1728000000+i))
		hdr[33] = 1
		copy(hdr[34:48], "tester")
		copy(hdr[48:54], "10/01")
		copy(hdr[54:119], fmt.Sprintf("Test post %d", i))
		dirBuf = append(dirBuf, hdr...)
	}
	if err := os.WriteFile(filepath.Join(boardDir, ".DIR"), dirBuf, 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Test Cancellation on Disconnect: start import with workers=2, read 1 byte, then close conn immediately!
	conn1, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("Dial unix socket failed: %v", err)
	}
	// IMPORT_BOARD testboard - 0 0 0 0 - 0 0 2
	conn1.Write([]byte("IMPORT_BOARD testboard - 0 0 0 0 - 0 0 2\n"))
	buf := make([]byte, 16)
	conn1.Read(buf)
	conn1.Close() // Disconnect abruptly!

	// Give a few ms for cancel to propagate
	time.Sleep(50 * time.Millisecond)

	// 2. Server should remain responsive and healthy after client dropped
	conn2, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("Dial unix socket failed after disconnect: %v", err)
	}
	defer conn2.Close()
	conn2.Write([]byte("PING\n"))
	r2 := bufio.NewReader(conn2)
	pingResp, err := r2.ReadString('\n')
	if err != nil || strings.TrimSpace(pingResp) != "PONG" {
		t.Fatalf("Server not responsive after cancellation, ping got: %q, err: %v", pingResp, err)
	}

	// 3. Perform a full migration with custom workers=4
	conn3, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("Dial unix socket failed: %v", err)
	}
	defer conn3.Close()
	conn3.Write([]byte("IMPORT_BOARD testboard - 1 0 0 0 - 0 0 4\n"))
	r3 := bufio.NewReader(conn3)
	var finalResp string
	for {
		line, err := r3.ReadString('\n')
		if err != nil {
			break
		}
		if strings.HasPrefix(line, "OK") {
			finalResp = strings.TrimSpace(line)
			break
		}
	}
	if !strings.HasPrefix(finalResp, "OK") {
		t.Fatalf("Expected OK response, got: %q", finalResp)
	}
	t.Logf("Import finished successfully with workers=4: %s", finalResp)
}

func TestImportBoardDuplicateFilenamesAndUpsert(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "post_import_dup_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	sockPath := filepath.Join(tmpDir, "post.sock")
	dbDir := filepath.Join(tmpDir, "db")
	cacheDir := filepath.Join(tmpDir, "cache")
	bbsHome := filepath.Join(tmpDir, "bbshome")

	cfg := config.DefaultConfig(bbsHome)
	cfg.Engines = []config.EngineLocation{
		{
			Index:    0,
			DataDir:  dbDir,
			CacheDir: cacheDir,
		},
	}
	cfg.UnixSocket = sockPath
	cfg.ImportWorkers = 2

	st, err := storage.OpenStorage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := daemon.NewServer(daemon.ServerConfig{
		BBSHome:        bbsHome,
		UnixSocket:     sockPath,
		FilterEncoding: "utf-8",
		ImportWorkers:  cfg.ImportWorkers,
	}, st)

	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	boardDir := filepath.Join(bbsHome, "boards", "d", "dupboard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Create 2 post files on disk
	fn1 := "M.1004284007.A"
	fn2 := "M.1004284008.A"
	if err := os.WriteFile(filepath.Join(boardDir, fn1), []byte("Article 1\n--\n※ 發信站: 批踢踢實業坊\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(boardDir, fn2), []byte("Article 2\n--\n※ 發信站: 批踢踢實業坊\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Pack .DIR with fn1, fn2, AND fn1 again (duplicate entry in .DIR!)
	var dirBuf []byte
	packHdr := func(fn, title string) {
		hdr := make([]byte, importer.FileHeaderSize)
		copy(hdr[0:28], fn)
		binary.LittleEndian.PutUint32(hdr[28:32], uint32(1004284007))
		hdr[33] = 1
		copy(hdr[34:48], "tester")
		copy(hdr[48:54], "10/01")
		copy(hdr[54:119], title)
		dirBuf = append(dirBuf, hdr...)
	}

	packHdr(fn1, "Title 1")
	packHdr(fn2, "Title 2")
	packHdr(fn1, "Title 1 Duplicate In DIR") // Duplicate!

	// Add more posts to make board substantial
	for i := 3; i <= 2500; i++ {
		fn := fmt.Sprintf("M.1004284%03d.A", i)
		if err := os.WriteFile(filepath.Join(boardDir, fn), []byte("Article\n--\n※ 發信站: 批踢踢實業坊\n"), 0644); err != nil {
			t.Fatal(err)
		}
		packHdr(fn, fmt.Sprintf("Title %d", i))
	}
	if err := os.WriteFile(filepath.Join(boardDir, ".DIR"), dirBuf, 0644); err != nil {
		t.Fatal(err)
	}

	// 1. First import: must succeed without unique constraint failure
	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("Dial unix socket failed: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("IMPORT_BOARD dupboard - 0 0 0 0 - 0 0 2\n")); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	var finalResp string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			break
		}
		if strings.HasPrefix(line, "OK") {
			finalResp = strings.TrimSpace(line)
			break
		}
	}
	if !strings.HasPrefix(finalResp, "OK") {
		t.Fatalf("First import failed with duplicate in .DIR: %q", finalResp)
	}

	// 2. Second import without --overwrite: must also succeed via UPSERT without unique constraint error!
	conn2, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("Dial unix socket failed: %v", err)
	}
	defer conn2.Close()
	if _, err := conn2.Write([]byte("IMPORT_BOARD dupboard - 0 0 0 0 - 0 0 2\n")); err != nil {
		t.Fatal(err)
	}
	r2 := bufio.NewReader(conn2)
	var finalResp2 string
	for {
		line, err := r2.ReadString('\n')
		if err != nil {
			break
		}
		if strings.HasPrefix(line, "OK") {
			finalResp2 = strings.TrimSpace(line)
			break
		}
	}
	if !strings.HasPrefix(finalResp2, "OK") {
		t.Fatalf("Second re-import failed without overwrite: %q", finalResp2)
	}
	t.Logf("Both imports with duplicate filenames succeeded: %s, %s", finalResp, finalResp2)

	// 3. Test concurrent import on the same board: should reject immediately
	connA, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = connA.Write([]byte("IMPORT_BOARD dupboard - 0 0 0 0 - 0 0 1\n"))
		rA := bufio.NewReader(connA)
		_, _ = rA.ReadString('\n')
		close(started)
		for {
			if _, err := rA.ReadString('\n'); err != nil {
				return
			}
		}
	}()

	<-started
	var respB string
	for attempt := 0; attempt < 50; attempt++ {
		connB, err := net.Dial("unix", sockPath)
		if err == nil {
			_, _ = connB.Write([]byte("IMPORT_BOARD dupboard - 0 0 0 0 - 0 0 1\n"))
			rB := bufio.NewReader(connB)
			resp, _ := rB.ReadString('\n')
			connB.Close()
			if strings.Contains(resp, "already being imported") {
				respB = resp
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(respB, "already being imported") {
		t.Fatalf("Expected already being imported error, got: %q", respB)
	}
	t.Logf("Concurrent import rejection verified: %s", strings.TrimSpace(respB))

	connA.Close()
	<-done
}

func TestUTF8CommentSubmissionAndLegacyRender(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "post_utf8_cmt_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	dataDir := filepath.Join(tmpDir, "data")
	sockPath := filepath.Join(tmpDir, "post.sock")

	st, err := storage.OpenEngine(storage.Config{
		DataDir:        dataDir,
		BBSHome:        tmpDir,
		CacheSizeMB:    16,
		FlushSeconds:   1,
		FilterEncoding: "big5",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := daemon.NewServer(daemon.ServerConfig{
		UnixSocket:     sockPath,
		BBSHome:        tmpDir,
		FilterEncoding: "big5",
	}, st)
	if err := srv.Start(); err != nil {
		t.Fatalf("Server start failed: %v", err)
	}
	defer srv.Stop()

	// 1. Create Post
	post, err := st.CreatePost(&model.Post{
		Community:   "SYSOP",
		PostFile:    "M.1700000001.A.001",
		Title:       "推文編碼測試文章",
		CreatorName: "sysop",
		Content:     "文章本文內容\n",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. Submit comment via IPC using raw UTF-8 bytes (as mbbsd does with MB_IS_UTF8=1)
	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	commentUTF8 := []byte("這是由 UTF-8 mbbsd 發送的繁體推文第一則")
	hdr := fmt.Sprintf("CREATE_COMMENT SYSOP M.1700000001.A.001 testuser 12345 127.0.0.1 0 %d 1\n", len(commentUTF8))
	conn.Write([]byte(hdr))
	conn.Write(commentUTF8)
	r := bufio.NewReader(conn)
	resp, _ := r.ReadString('\n')
	conn.Close()
	if !strings.HasPrefix(resp, "OK") {
		t.Fatalf("CREATE_COMMENT failed: %s", resp)
	}

	// 3. Verify comment in Pebble storage is clean UTF-8 (NO MOJIBAKE)
	cmts, err := st.GetComments(post.ID, 1, 10)
	if err != nil || len(cmts) != 1 {
		t.Fatalf("GetComments failed: %v, count=%d", err, len(cmts))
	}
	if cmts[0].Content != "這是由 UTF-8 mbbsd 發送的繁體推文第一則" {
		t.Fatalf("Comment content corrupted in DB! Expected original UTF-8, got: %q", cmts[0].Content)
	}
	if strings.Contains(cmts[0].Content, "伨") {
		t.Fatalf("Comment contains mojibake: %s", cmts[0].Content)
	}

	// 4. RENDER_FILE to stdout (defaulting to legacy format)
	connR, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	connR.Write([]byte("RENDER_FILE SYSOP M.1700000001.A.001 -\n"))
	rR := bufio.NewReader(connR)
	renderHdr, _ := rR.ReadString('\n')
	if !strings.HasPrefix(renderHdr, "OK") {
		t.Fatalf("RENDER_FILE failed: %s", renderHdr)
	}
	renderBytes, _ := io.ReadAll(rR)
	connR.Close()

	// Decoding Big5-UAO rendered output MUST contain legacy push tag "推" and original comment!
	renderedDecoded := big5uao.Decode(renderBytes)
	if !strings.Contains(renderedDecoded, "testuser") || !strings.Contains(renderedDecoded, "這是由 UTF-8 mbbsd 發送的繁體推文第一則") {
		t.Fatalf("RENDER_FILE missing legacy formatted push comment: %s", renderedDecoded)
	}
}

func TestCommentModifiedAndDeletedRendering(t *testing.T) {
	p := &model.Post{
		ID:        100,
		Community: "test",
		Content:   "文章本文內容\n--\n",
	}

	comments := []*model.Comment{
		{
			PostID:      100,
			Sequence:    1,
			CreatorName: "user1",
			IP:          "1.1.1.1",
			CreatedAt:   1700000000,
			Content:     "未修改留言",
			LegacyType:  1,
		},
		{
			PostID:      100,
			Sequence:    2,
			CreatorName: "user2",
			IP:          "2.2.2.2",
			CreatedAt:   1700000000,
			ModifiedAt:  1700000050,
			Content:     "已修改留言 (帶 IP)",
			LegacyType:  1,
		},
		{
			PostID:      100,
			Sequence:    3,
			CreatorName: "user3",
			CreatedAt:   1700000000,
			ModifiedAt:  1700000060,
			Content:     "已修改留言 (無 IP)",
			LegacyType:  1,
		},
		{
			PostID:      100,
			Sequence:    4,
			CreatorName: "user4",
			CreatedAt:   1700000000,
			Deletion:    model.Deletion{Deleted: true},
		},
		{
			PostID:      100,
			Sequence:    5,
			CreatorName: "user5",
			CreatedAt:   1700000000,
			Deletion:    model.Deletion{Removed: true, Reason: "違規水桶"},
		},
		{
			PostID:      100,
			Sequence:    6,
			CreatorName: "user6",
			CreatedAt:   1700000000,
			Deletion:    model.Deletion{Removed: true, ModPersonName: "sysop"},
		},
	}

	rendered := string(storage.RenderPostWithComments(p, comments, false))

	// Verify user1: standard IP and Date
	if !strings.Contains(rendered, "\x1euser1|1|11/15/2023 06:13|1.1.1.1|未修改留言\n") {
		t.Errorf("user1 unedited format mismatch:\n%s", rendered)
	}
	// Verify user2: ~ IP DATE
	if !strings.Contains(rendered, "\x1euser2|~2|11/15/2023 06:13|2.2.2.2|已修改留言 (帶 IP)\n") {
		t.Errorf("user2 edited with IP format mismatch:\n%s", rendered)
	}
	// Verify user3: ~ DATE
	if !strings.Contains(rendered, "\x1euser3|~3|11/15/2023 06:13||已修改留言 (無 IP)\n") {
		t.Errorf("user3 edited without IP format mismatch:\n%s", rendered)
	}
	// Verify user4: 自刪 -> "\x1e-user4|4|11/15/2023 06:13||留言已刪除\n"
	if !strings.Contains(rendered, "\x1e-user4|4|11/15/2023 06:13||留言已刪除\n") {
		t.Errorf("user4 self-deleted format mismatch:\n%s", rendered)
	}
	// Verify user5: custom reason -> "\x1e!user5|5|11/15/2023 06:13||留言已移除 (違規水桶)\n"
	if !strings.Contains(rendered, "\x1e!user5|5|11/15/2023 06:13||留言已移除 (違規水桶)\n") {
		t.Errorf("user5 admin-deleted format mismatch:\n%s", rendered)
	}
	// Verify user6: admin deletion without reason -> "\x1e!user6|6|11/15/2023 06:13||留言已移除\n"
	if !strings.Contains(rendered, "\x1e!user6|6|11/15/2023 06:13||留言已移除\n") {
		t.Errorf("user6 admin-deleted without reason format mismatch:\n%s", rendered)
	}
}

func TestConsecutiveCommentAutoMerge(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "post_merge_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	dataDir := filepath.Join(tmpDir, "data")
	cacheDir := filepath.Join(tmpDir, "cache")
	bbsHome := filepath.Join(tmpDir, "bbshome")

	engine, err := storage.OpenEngine(storage.Config{
		BBSHome:        bbsHome,
		DataDir:        dataDir,
		CacheDir:       cacheDir,
		CacheSizeMB:    32,
		FlushSeconds:   1,
		FilterEncoding: "utf-8",
	})
	if err != nil {
		t.Fatalf("OpenEngine failed: %v", err)
	}
	defer engine.Close()

	// Create test post
	post, err := engine.CreatePost(&model.Post{
		Community:   "test",
		PostFile:    "M.1700000000.A.001",
		Title:       "測試自動合併留言",
		CreatorName: "op",
		Content:     "文章本文內容",
	})
	if err != nil {
		t.Fatalf("CreatePost failed: %v", err)
	}

	baseTime := int64(1700000000)

	// 1. userA: First comment
	c1, err := engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "userA",
		CreatorID:   1001,
		IP:          "1.1.1.1",
		Content:     "第一句",
		CreatedAt:   baseTime,
	})
	if err != nil || c1.IsMerged || c1.Sequence != 1 {
		t.Fatalf("c1 failed: err=%v, merged=%v, seq=%d", err, c1.IsMerged, c1.Sequence)
	}

	// 2. userA: Second comment at +60s (< 180s) -> should merge
	c2, err := engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "userA",
		CreatorID:   1001,
		IP:          "1.1.1.1",
		Content:     "第二句",
		CreatedAt:   baseTime + 60,
	})
	if err != nil || !c2.IsMerged || c2.Sequence != 1 {
		t.Fatalf("c2 merge failed: err=%v, merged=%v, seq=%d", err, c2.IsMerged, c2.Sequence)
	}
	if c2.Content != "第一句\n第二句" {
		t.Fatalf("c2 content mismatch: %q", c2.Content)
	}

	// 3. userA: Third comment at +160s (100s after c2, < 180s) -> should merge
	c3, err := engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "userA",
		CreatorID:   1001,
		IP:          "1.1.1.1",
		Content:     "第三句",
		CreatedAt:   baseTime + 160,
	})
	if err != nil || !c3.IsMerged || c3.Sequence != 1 {
		t.Fatalf("c3 merge failed: err=%v, merged=%v, seq=%d", err, c3.IsMerged, c3.Sequence)
	}
	if c3.Content != "第一句\n第二句\n第三句" {
		t.Fatalf("c3 content mismatch: %q", c3.Content)
	}

	// 4. userB: Intervening comment at +200s
	c4, err := engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "userB",
		CreatorID:   1002,
		IP:          "2.2.2.2",
		Content:     "路人甲插話",
		CreatedAt:   baseTime + 200,
	})
	if err != nil || c4.IsMerged || c4.Sequence != 2 {
		t.Fatalf("c4 failed: err=%v, merged=%v, seq=%d", err, c4.IsMerged, c4.Sequence)
	}

	// 5. userA: Interrupted comment at +220s (< 180s from c3, but userB intervened) -> should NOT merge
	c5, err := engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "userA",
		CreatorID:   1001,
		IP:          "1.1.1.1",
		Content:     "我又來了",
		CreatedAt:   baseTime + 220,
	})
	if err != nil || c5.IsMerged || c5.Sequence != 3 {
		t.Fatalf("c5 should not merge: err=%v, merged=%v, seq=%d", err, c5.IsMerged, c5.Sequence)
	}

	// 6. userA: Comment at +450s (450 - 220 = 230s >= 180s) -> should NOT merge (timeout)
	c6, err := engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "userA",
		CreatorID:   1001,
		IP:          "1.1.1.1",
		Content:     "超時新留言",
		CreatedAt:   baseTime + 450,
	})
	if err != nil || c6.IsMerged || c6.Sequence != 4 {
		t.Fatalf("c6 should not merge (timeout): err=%v, merged=%v, seq=%d", err, c6.IsMerged, c6.Sequence)
	}

	// 7. userA: Add 3 lines to c6 -> 1 + 3 = 4 lines <= 5 lines -> should merge
	c7, err := engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "userA",
		CreatorID:   1001,
		IP:          "1.1.1.1",
		Content:     "第二行\n第三行\n第四行",
		CreatedAt:   baseTime + 460,
	})
	if err != nil || !c7.IsMerged || c7.Sequence != 4 {
		t.Fatalf("c7 merge failed: err=%v, merged=%v, seq=%d", err, c7.IsMerged, c7.Sequence)
	}
	if model.CountCommentLines(c7.Content) != 4 {
		t.Fatalf("c7 expected 4 lines, got %d", model.CountCommentLines(c7.Content))
	}

	// 8. userA: Add lines up to the cap (MaxCommentLines) -> should merge
	var fill []string
	for i := 5; i <= model.MaxCommentLines; i++ {
		fill = append(fill, fmt.Sprintf("第%d行", i))
	}
	c8, err := engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "userA",
		CreatorID:   1001,
		IP:          "1.1.1.1",
		Content:     strings.Join(fill, "\n"),
		CreatedAt:   baseTime + 470,
	})
	if err != nil || !c8.IsMerged || c8.Sequence != 4 {
		t.Fatalf("c8 merge failed: err=%v, merged=%v, seq=%d", err, c8.IsMerged, c8.Sequence)
	}
	if model.CountCommentLines(c8.Content) != model.MaxCommentLines {
		t.Fatalf("c8 expected %d lines, got %d", model.MaxCommentLines, model.CountCommentLines(c8.Content))
	}

	// 9. userA: Add 1 line within 180s -> over MaxCommentLines -> should NOT merge into seq 4! Must create seq 5
	c9, err := engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "userA",
		CreatorID:   1001,
		IP:          "1.1.1.1",
		Content:     "第六行 (超過上限新起一則)",
		CreatedAt:   baseTime + 480,
	})
	if err != nil || c9.IsMerged || c9.Sequence != 5 {
		t.Fatalf("c9 should NOT merge: err=%v, merged=%v, seq=%d", err, c9.IsMerged, c9.Sequence)
	}

	// 10. userA: Add 1 line to seq 5 -> 1 + 1 = 2 lines <= 5 -> should merge into seq 5
	c10, err := engine.AddComment(&model.Comment{
		PostID:      post.ID,
		CreatorName: "userA",
		CreatorID:   1001,
		IP:          "1.1.1.1",
		Content:     "第七行 (併入第六行之新樓層)",
		CreatedAt:   baseTime + 490,
	})
	if err != nil || !c10.IsMerged || c10.Sequence != 5 {
		t.Fatalf("c10 merge failed: err=%v, merged=%v, seq=%d", err, c10.IsMerged, c10.Sequence)
	}

	// Verify all comments from storage
	comments, err := engine.GetComments(post.ID, 1, 10)
	if err != nil || len(comments) != 5 {
		t.Fatalf("Expected 5 comments, got %d (err: %v)", len(comments), err)
	}
	if comments[0].Content != "第一句\n第二句\n第三句" || comments[0].Sequence != 1 {
		t.Fatalf("Floor 1 mismatch: %v", comments[0])
	}
	if comments[1].Content != "路人甲插話" || comments[1].Sequence != 2 {
		t.Fatalf("Floor 2 mismatch: %v", comments[1])
	}
	if comments[2].Content != "我又來了" || comments[2].Sequence != 3 {
		t.Fatalf("Floor 3 mismatch: %v", comments[2])
	}
	if comments[3].Content != "超時新留言\n第二行\n第三行\n第四行\n"+strings.Join(fill, "\n") || comments[3].Sequence != 4 {
		t.Fatalf("Floor 4 mismatch: %v", comments[3])
	}
	if comments[4].Content != "第六行 (超過上限新起一則)\n第七行 (併入第六行之新樓層)" || comments[4].Sequence != 5 {
		t.Fatalf("Floor 5 mismatch: %v", comments[4])
	}

	// Verify rendered post text
	renderedBytes, err := engine.RenderFullPostText(post.ID, false)
	if err != nil {
		t.Fatalf("RenderFullPostText failed: %v", err)
	}
	rendered := string(renderedBytes)
	if !strings.Contains(rendered, "\x1euserA|1|11/15/2023 06:13|1.1.1.1|第一句\n\x1e+userA|第二句\n\x1e+userA|第三句\n") {
		t.Fatalf("Rendered text mismatch for merged comment:\n%s", rendered)
	}
	if !strings.Contains(rendered, "\x1euserB|2|11/15/2023 06:16|2.2.2.2|路人甲插話\n") {
		t.Fatalf("Rendered text mismatch for floor 2:\n%s", rendered)
	}
	if !strings.Contains(rendered, "\x1euserA|3|11/15/2023 06:17|1.1.1.1|我又來了\n") {
		t.Fatalf("Rendered text mismatch for floor 3:\n%s", rendered)
	}

	// Verify disk file directly (produced via AppendCommentCache and AppendMergedCommentCache)
	diskBytes, err := os.ReadFile(engine.BoardFilePath(post))
	if err != nil {
		t.Fatalf("ReadFile from BoardFilePath failed: %v", err)
	}
	diskContent := string(diskBytes)
	if !strings.Contains(diskContent, "\x1euserA|1|11/15/2023 06:13|1.1.1.1|第一句\n\x1e+userA|第二句\n\x1e+userA|第三句\n") {
		t.Fatalf("Disk file mismatch for merged comment:\n%s", diskContent)
	}

	// 7. Verify IPC protocol returns MERGED
	sockPath := filepath.Join(tmpDir, "merge_test.sock")
	srv := daemon.NewServer(daemon.ServerConfig{
		BBSHome:    bbsHome,
		UnixSocket: sockPath,
	}, engine)
	if err := srv.Start(); err != nil {
		t.Fatalf("srv.Start failed: %v", err)
	}
	defer srv.Stop()

	// Add comment 1 via IPC: userC at baseTime
	conn1, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	msg1 := []byte("IPC第一行")
	hdr1 := fmt.Sprintf("CREATE_COMMENT test M.1700000000.A.001 userC 2001 3.3.3.3 %d %d 1\n", baseTime+500, len(msg1))
	conn1.Write([]byte(hdr1))
	conn1.Write(msg1)
	r1 := bufio.NewReader(conn1)
	resp1, _ := r1.ReadString('\n')
	conn1.Close()

	if !strings.HasPrefix(resp1, "OK 6 ") || strings.Contains(resp1, "MERGED") {
		t.Fatalf("IPC comment 1 expected new floor 6 without MERGED, got: %s", resp1)
	}

	// Add comment 2 via IPC: userC at baseTime+550 (< 180s) -> should be MERGED
	conn2, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	msg2 := []byte("IPC第二行")
	hdr2 := fmt.Sprintf("CREATE_COMMENT test M.1700000000.A.001 userC 2001 3.3.3.3 %d %d 1\n", baseTime+550, len(msg2))
	conn2.Write([]byte(hdr2))
	conn2.Write(msg2)
	r2 := bufio.NewReader(conn2)
	resp2, _ := r2.ReadString('\n')
	conn2.Close()

	if !strings.HasPrefix(resp2, "OK 6 ") || !strings.Contains(resp2, "MERGED") {
		t.Fatalf("IPC comment 2 expected floor 6 with MERGED, got: %s", resp2)
	}

	// Add comment 3 via IPC: userD at baseTime+560 -> should NOT be MERGED
	conn3, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	msg3 := []byte("IPC第三行插話")
	hdr3 := fmt.Sprintf("CREATE_COMMENT test M.1700000000.A.001 userD 2002 4.4.4.4 %d %d 1\n", baseTime+560, len(msg3))
	conn3.Write([]byte(hdr3))
	conn3.Write(msg3)
	r3 := bufio.NewReader(conn3)
	resp3, _ := r3.ReadString('\n')
	conn3.Close()

	if !strings.HasPrefix(resp3, "OK 7 ") || strings.Contains(resp3, "MERGED") {
		t.Fatalf("IPC comment 3 expected floor 7 without MERGED, got: %s", resp3)
	}
}

func TestServerIPCBackup(t *testing.T) {
	tmpDir := t.TempDir()
	sockPath := filepath.Join(tmpDir, "post.sock")
	st, err := storage.OpenEngine(storage.Config{
		DataDir:     filepath.Join(tmpDir, "data"),
		CacheDir:    filepath.Join(tmpDir, "cache"),
		CacheSizeMB: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := daemon.NewServer(daemon.ServerConfig{
		BBSHome:    filepath.Join(tmpDir, "bbshome"),
		UnixSocket: sockPath,
	}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	request := func(line string) string {
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatalf("Dial unix socket failed: %v", err)
		}
		defer conn.Close()
		conn.Write([]byte(line + "\n"))
		resp, _ := bufio.NewReader(conn).ReadString('\n')
		return strings.TrimSpace(resp)
	}

	if resp := request("BACKUP relative/dir"); !strings.HasPrefix(resp, "ERR") {
		t.Errorf("BACKUP with a relative path = %q, want ERR", resp)
	}

	if resp := request("BACKUP"); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("BACKUP with the default name = %q, want OK", resp)
	}
	if named, _ := filepath.Glob(filepath.Join(tmpDir, "data", "backup", "*", "posts.pebble")); len(named) != 1 {
		t.Errorf("default named backup not found under the data dir: %v", named)
	}

	dest := filepath.Join(tmpDir, "my backups", "today")
	if resp := request("BACKUP " + dest); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("BACKUP = %q, want OK", resp)
	}
	if _, err := os.Stat(filepath.Join(dest, "posts.pebble")); err != nil {
		t.Errorf("backup is missing posts.pebble: %v", err)
	}
	if resp := request("BACKUP " + dest); !strings.HasPrefix(resp, "ERR") {
		t.Errorf("BACKUP to an existing destination = %q, want ERR", resp)
	}
}

// TestRebuildMatchesLiveCounters checks that RebuildSQLiteFromPebble reproduces
// what the live engine keeps in SQLite for imported legacy posts and edited
// comments.
func TestRebuildMatchesLiveCounters(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := storage.OpenEngine(storage.Config{
		DataDir:        filepath.Join(tmpDir, "data"),
		CacheDir:       filepath.Join(tmpDir, "cache"),
		CacheSizeMB:    16,
		FilterEncoding: "utf-8",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Legacy pushes: 推 counts one comment and one (per-user) upvote, 噓 one
	// comment and one downvote, → only a comment.
	comments, votes, up, down := importer.ConvertParsedComments([]*importer.ParsedComment{
		{CreatorName: "a", CommentType: "推", LegacyType: model.LegacyTypePush, CTime: 1727800001},
		{CreatorName: "a", CommentType: "推", LegacyType: model.LegacyTypePush, CTime: 1727800002},
		{CreatorName: "b", CommentType: "噓", LegacyType: model.LegacyTypeBoo, CTime: 1727800003},
		{CreatorName: "c", CommentType: "→", LegacyType: 3, CTime: 1727800004},
		{CreatorName: "d", CommentType: "推", LegacyType: model.LegacyTypePush, CTime: 1727800005},
	}, nil)
	if up != 2 || down != 1 || len(comments) != 5 {
		t.Fatalf("ConvertParsedComments = %d up, %d down, %d comments; want 2, 1, 5", up, down, len(comments))
	}
	legacy := &model.Post{
		Community: "testboard", PostFile: "M.1727800000.A.001", Title: "legacy",
		CreatorName: "author", CreatedAt: 1727800000, Modified: 1727800000,
		Upvotes: up, Downvotes: down, Content: "body",
	}
	if err := st.ImportPostBatch([]*storage.ImportedPostData{{Post: legacy, Comments: comments, Votes: votes}}, ""); err != nil {
		t.Fatalf("ImportPostBatch: %v", err)
	}

	// Editing a comment only bumps the post's modified time in SQLite; the
	// rebuild must recover it from the comment's ModifiedAt.
	if _, err := st.UpdateComment(legacy.ID, 3, "edited", "b", 0); err != nil {
		t.Fatalf("UpdateComment: %v", err)
	}
	st.FlushDirtyDeltas()

	live, err := st.GetPost(legacy.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.RebuildSQLiteFromPebble(); err != nil {
		t.Fatalf("RebuildSQLiteFromPebble: %v", err)
	}
	rebuilt, err := st.GetPost(legacy.ID)
	if err != nil {
		t.Fatal(err)
	}
	if live.Upvotes != 2 || live.Downvotes != 1 || live.NumComments != 5 {
		t.Errorf("live counters = %d/%d/%d, want 2/1/5", live.Upvotes, live.Downvotes, live.NumComments)
	}
	if rebuilt.Upvotes != live.Upvotes || rebuilt.Downvotes != live.Downvotes || rebuilt.NumComments != live.NumComments {
		t.Errorf("rebuilt counters = %d/%d/%d, live = %d/%d/%d",
			rebuilt.Upvotes, rebuilt.Downvotes, rebuilt.NumComments, live.Upvotes, live.Downvotes, live.NumComments)
	}
	if rebuilt.Modified != live.Modified || live.Modified == legacy.Modified {
		t.Errorf("modified: live=%d rebuilt=%d imported=%d; want rebuilt == live > imported", live.Modified, rebuilt.Modified, legacy.Modified)
	}
}

func TestServerCommunityCommands(t *testing.T) {
	tmpDir := t.TempDir()
	sockPath := filepath.Join(tmpDir, "post.sock")
	st, err := storage.OpenEngine(storage.Config{
		DataDir:     filepath.Join(tmpDir, "data"),
		CacheDir:    filepath.Join(tmpDir, "cache"),
		CacheSizeMB: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := daemon.NewServer(daemon.ServerConfig{
		BBSHome:    filepath.Join(tmpDir, "bbshome"),
		UnixSocket: sockPath,
	}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	ipc := func(cmd string) (string, string) {
		t.Helper()
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write([]byte(cmd + "\n"))
		r := bufio.NewReader(conn)
		line, _ := r.ReadString('\n')
		rest, _ := io.ReadAll(r)
		return strings.TrimSpace(line), string(rest)
	}

	for _, p := range []struct{ community, file string }{
		{"OldBoard", "M.1.A.001"}, {"OldBoard", "M.1.A.002"}, {"Other", "M.1.A.002"},
	} {
		if _, err := st.CreatePost(&model.Post{Community: p.community, PostFile: p.file, Title: "t", CreatorName: "a", Content: "c"}); err != nil {
			t.Fatal(err)
		}
	}
	oldID, _ := st.Communities().Lookup("OldBoard")

	if resp, _ := ipc("RENAME_COMMUNITY oldboard NewBoard"); resp != fmt.Sprintf("OK %d", oldID) {
		t.Fatalf("RENAME_COMMUNITY: %s", resp)
	}
	if resp, _ := ipc("RENAME_COMMUNITY NoSuchBoard X"); resp != "OK 0" {
		t.Fatalf("RENAME_COMMUNITY of an unknown board: %s", resp)
	}
	if resp, _ := ipc("RENAME_COMMUNITY NewBoard other"); !strings.HasPrefix(resp, "ERR") {
		t.Fatalf("RENAME_COMMUNITY to a taken name: %s", resp)
	}
	if resp, _ := ipc("GET_POSTS NewBoard"); !strings.HasPrefix(resp, "OK 2 2") {
		t.Fatalf("GET_POSTS after rename: %s", resp)
	}

	if resp, _ := ipc("MERGE_COMMUNITY NewBoard Other"); resp != "OK 1 1" {
		t.Fatalf("MERGE_COMMUNITY: %s", resp)
	}
	if resp, _ := ipc("GET_POSTS Other"); !strings.HasPrefix(resp, "OK 2 2") {
		t.Fatalf("GET_POSTS after merge: %s", resp)
	}
	if resp, _ := ipc("MOVE_COMMUNITY Other 0"); resp != "OK 0" {
		t.Fatalf("MOVE_COMMUNITY to the only engine: %s", resp)
	}
	if resp, _ := ipc("MOVE_COMMUNITY Other 1"); !strings.HasPrefix(resp, "ERR") {
		t.Fatalf("MOVE_COMMUNITY to an engine that does not exist: %s", resp)
	}

	if resp, _ := ipc("REMOVE_COMMUNITY newboard 4294968296 board closed"); resp != fmt.Sprintf("OK %d", oldID) {
		t.Fatalf("REMOVE_COMMUNITY: %s", resp)
	}
	if c, ok := st.Communities().Get(oldID); !ok || !c.Removed || c.Deleted {
		t.Fatalf("removed community: %+v", c)
	}
	if log, err := st.Communities().ModRemoveCommunities(oldID); err != nil || len(log) != 1 ||
		log[0].ModPersonID != 4294968296 || log[0].Reason != "board closed" {
		t.Fatalf("mod_remove_community: %+v, %v", log, err)
	}
	if resp, _ := ipc("REMOVE_COMMUNITY NewBoard"); resp != "OK 0" {
		t.Fatalf("REMOVE_COMMUNITY of a removed board: %s", resp)
	}
	resp, body := ipc("LIST_COMMUNITIES")
	if first := strings.Split(strings.SplitN(body, "\n", 2)[0], "\t"); resp != "OK 2" || len(first) != 8 ||
		first[0] != fmt.Sprint(oldID) || first[1] != "NewBoard" || first[3] == "0" {
		t.Fatalf("LIST_COMMUNITIES: %s\n%s", resp, body)
	}
	if resp, _ := ipc("PURGE_COMMUNITY NewBoard"); !strings.HasPrefix(resp, "ERR") {
		t.Fatalf("PURGE_COMMUNITY by the name of a deleted board: %s", resp)
	}
	// UPSERT_COMMUNITY mirrors a board header (text may be in Big5).
	header := "Title: " + string(big5uao.Encode("八卦板")) + "\nFlags: 16777216\nModerator: 4294967297 sysop\n"
	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	conn.Write([]byte(fmt.Sprintf("UPSERT_COMMUNITY other %d\n%s", len(header), header)))
	upResp, _ := bufio.NewReader(conn).ReadString('\n')
	conn.Close()
	otherID, _ := st.Communities().Lookup("Other")
	if strings.TrimSpace(upResp) != fmt.Sprintf("OK %d", otherID) {
		t.Fatalf("UPSERT_COMMUNITY: %s", upResp)
	}
	resp, body = ipc("GET_COMMUNITY Other")
	got, err := model.DecodeRFC822Community([]byte(body), nil)
	if !strings.HasPrefix(resp, "OK ") || err != nil || got.ID != otherID || got.Name != "Other" || got.Title != "八卦板" ||
		!got.NSFW || len(got.Moderators) != 1 || got.Moderators[0].PersonName != "sysop" {
		t.Fatalf("GET_COMMUNITY: %s %+v %v", resp, got, err)
	}

	if resp, _ := ipc(fmt.Sprintf("PURGE_COMMUNITY #%d", oldID)); resp != fmt.Sprintf("OK %d 1 0", oldID) {
		t.Fatalf("PURGE_COMMUNITY #id: %s", resp)
	}
	if resp, _ := ipc("LIST_COMMUNITIES"); resp != "OK 1" {
		t.Fatalf("LIST_COMMUNITIES after purge: %s", resp)
	}
}

// The communities follow .BRD as BoF writes it: EDIT_COMMUNITY mirrors the
// slot BoF wrote, and SyncBoards (when nest.svc starts) all of it, without
// rewriting what did not change.
func TestServerSyncBoards(t *testing.T) {
	tmpDir := t.TempDir()
	bbsHome := filepath.Join(tmpDir, "bbshome")
	if err := os.MkdirAll(bbsHome, 0755); err != nil {
		t.Fatal(err)
	}
	st, err := storage.OpenEngine(storage.Config{
		DataDir:     filepath.Join(tmpDir, "data"),
		CacheDir:    filepath.Join(tmpDir, "cache"),
		CacheSizeMB: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	record := func(name, desc string, attr uint32) []byte {
		b := make([]byte, importer.BoardHeaderSize)
		copy(b[0:13], name)
		copy(b[20:62], desc)
		binary.LittleEndian.PutUint32(b[104:], attr)
		return b
	}
	brd := filepath.Join(bbsHome, ".BRD")
	write := func(recs ...[]byte) {
		t.Helper()
		var data []byte
		for _, r := range recs {
			data = append(data, r...)
		}
		if err := os.WriteFile(brd, data, 0644); err != nil {
			t.Fatal(err)
		}
	}

	// What was written while nest.svc was down: mirrored when it starts.
	write(record("Alpha", "first", 0), make([]byte, importer.BoardHeaderSize))
	sockPath := filepath.Join(tmpDir, "post.sock")
	srv := daemon.NewServer(daemon.ServerConfig{
		BBSHome: bbsHome, UnixSocket: sockPath, SyncBoardsAtStart: true,
	}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	ipc := func(cmd string) string {
		t.Helper()
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write([]byte(cmd + "\n"))
		line, _ := bufio.NewReader(conn).ReadString('\n')
		return strings.TrimSpace(line)
	}
	c, ok := st.Communities().GetByName("Alpha")
	if !ok || c.Title != "first" || c.BID != 1 {
		t.Fatalf("Alpha after start: %+v", c)
	}

	// Nothing changed: nothing is rewritten.
	updated := c.Updated
	time.Sleep(1100 * time.Millisecond)
	if _, err := srv.SyncBoards(); err != nil {
		t.Fatal(err)
	}
	if c, _ := st.Communities().GetByName("Alpha"); c.Updated != updated {
		t.Fatalf("an unchanged board was rewritten: updated %d -> %d", updated, c.Updated)
	}

	// The slot BoF tells of is mirrored, and that slot only.
	write(record("Alpha", "changed", 0), record("Beta", "second", 0))
	if resp := ipc("EDIT_COMMUNITY 1"); resp != fmt.Sprintf("OK %d", c.ID) {
		t.Fatalf("EDIT_COMMUNITY 1: %s", resp)
	}
	if c, _ := st.Communities().GetByName("Alpha"); c.Title != "changed" {
		t.Fatalf("Alpha not mirrored by EDIT_COMMUNITY: %+v", c)
	}
	if _, ok := st.Communities().GetByName("Beta"); ok {
		t.Fatalf("EDIT_COMMUNITY mirrored another slot")
	}
	if resp := ipc("EDIT_COMMUNITY 2"); !strings.HasPrefix(resp, "OK ") || resp == "OK 0" {
		t.Fatalf("EDIT_COMMUNITY 2: %s", resp)
	}
	if c, ok := st.Communities().GetByName("Beta"); !ok || c.BID != 2 {
		t.Fatalf("Beta not mirrored: %+v", c)
	}
	if resp := ipc("EDIT_COMMUNITY 9"); resp != "OK 0" {
		t.Fatalf("EDIT_COMMUNITY of no slot: %s", resp)
	}
	if resp := ipc("EDIT_COMMUNITY x"); !strings.HasPrefix(resp, "ERR") {
		t.Fatalf("EDIT_COMMUNITY x: %s", resp)
	}
}

// CHECK_CROSSPOST tells mbbsd whether a crosspost may be made; CROSSPOST
// records it with the original, exempt if asked or if the original is in
// an exempt board.
func TestServerCrosspostLimits(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := storage.OpenEngine(storage.Config{
		DataDir:     filepath.Join(tmpDir, "data"),
		CacheDir:    filepath.Join(tmpDir, "cache"),
		CacheSizeMB: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, p := range []*model.Post{
		{Community: "Src", PostFile: "M.1.A.001", Title: "t", CreatorName: "op", Content: "x"},
		{Community: "Free", PostFile: "M.1.A.001", Title: "t", CreatorName: "op", Content: "x"},
		{Community: "A", PostFile: "M.2.A.001", Title: "t", CreatorName: "alice", Content: "x"},
	} {
		if _, err := st.CreatePost(p); err != nil {
			t.Fatal(err)
		}
	}
	sockPath := filepath.Join(tmpDir, "nest.sock")
	srv := daemon.NewServer(daemon.ServerConfig{
		BBSHome: tmpDir, UnixSocket: sockPath,
		Crosspost: storage.CrosspostLimits{Window: 86400, PersonMax: 1, PostMax: 2, ExemptBoards: []string{"Free"}},
	}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	ipc := func(cmd string) string {
		t.Helper()
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write([]byte(cmd + "\n"))
		line, _ := bufio.NewReader(conn).ReadString('\n')
		return strings.TrimSpace(line)
	}
	now := time.Now().Unix()
	for _, tc := range []struct{ cmd, want string }{
		{"CHECK_CROSSPOST Src M.1.A.001 A alice 0 0", "OK"},
		{fmt.Sprintf("CROSSPOST Src M.1.A.001 A M.2.A.001 alice 0 %d 0", now), "OK 1 1"},
		{"CHECK_CROSSPOST Src M.1.A.001 A bob 0 1", "ERR bbs_already_crossposted"},
		{"CHECK_CROSSPOST A M.2.A.001 Src bob 0 0", "ERR bbs_crosspost_back_to_origin"},
		{"CHECK_CROSSPOST A M.2.A.001 B alice 0 0", "ERR bbs_crosspost_person_limit 1"},
		{"CHECK_CROSSPOST A M.2.A.001 B alice 0 1", "OK"},
		// A crosspost of the copy is recorded with the original.
		{fmt.Sprintf("CROSSPOST A M.2.A.001 B M.3.A.001 bob 0 %d", now), "OK 2 2"},
		{"CHECK_CROSSPOST Src M.1.A.001 C carol 0 0", "ERR bbs_crosspost_post_limit 2"},
		{"CHECK_CROSSPOST Src M.9.A.009 C carol 0 0", "ERR"},
		// Originals in an exempt board are not limited, and not counted.
		{fmt.Sprintf("CROSSPOST Free M.1.A.001 A M.4.A.001 alice 0 %d", now), "OK 3 1"},
		{"CHECK_CROSSPOST Free M.1.A.001 B alice 0 0", "OK"},
	} {
		if got := ipc(tc.cmd); got != tc.want && !(tc.want == "ERR" && strings.HasPrefix(got, "ERR")) {
			t.Errorf("%s: %q, want %q", tc.cmd, got, tc.want)
		}
	}
	cps, _ := st.GetCrossposts("Free", "M.1.A.001")
	if len(cps) != 1 || !cps[0].BBSExempt {
		t.Fatalf("crosspost of an exempt board: %+v", cps)
	}
}

func TestServerSetPostContent(t *testing.T) {
	tmpDir := t.TempDir()
	bbsHome := filepath.Join(tmpDir, "bbshome")
	sockPath := filepath.Join(tmpDir, "nest.sock")
	st, err := storage.OpenEngine(storage.Config{
		BBSHome:     bbsHome,
		DataDir:     filepath.Join(tmpDir, "data"),
		CacheDir:    filepath.Join(tmpDir, "cache"),
		CacheSizeMB: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := daemon.NewServer(daemon.ServerConfig{BBSHome: bbsHome, UnixSocket: sockPath}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	const file = "M.1700000000.A.001"
	p, err := st.CreatePost(&model.Post{Community: "Test", PostFile: file, Title: "t",
		CreatorName: "author", Content: "old body\n", CreatedAt: 1700000000})
	if err != nil {
		t.Fatal(err)
	}
	boardDir := filepath.Join(bbsHome, "boards", "T", "Test")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}
	rec := make([]byte, importer.FileHeaderSize)
	copy(rec, file)
	if err := os.WriteFile(filepath.Join(boardDir, ".DIR"), rec, 0644); err != nil {
		t.Fatal(err)
	}

	request := func(header string, body []byte) string {
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write(append([]byte(header+"\n"), body...))
		resp, _ := bufio.NewReader(conn).ReadString('\n')
		return strings.TrimSpace(resp)
	}

	body := []byte("new body\n")
	if resp := request(fmt.Sprintf("SET_POST_CONTENT %d 0 %d", p.ID, len(body)), body); resp != fmt.Sprintf("OK %d", p.Modified) {
		t.Fatalf("SET_POST_CONTENT = %q; want modified %d kept", resp, p.Modified)
	}
	got, _ := st.GetPost(p.ID)
	if got.Content != "new body\n" {
		t.Errorf("content = %q", got.Content)
	}
	if revs, _ := st.ListPostHistory(p.ID); len(revs) != 0 {
		t.Errorf("%d revisions", len(revs))
	}

	body = []byte("touched body\n")
	resp := request(fmt.Sprintf("SET_POST_CONTENT %d 1 %d", p.ID, len(body)), body)
	var modified int64
	if _, err := fmt.Sscanf(resp, "OK %d", &modified); err != nil || modified <= p.Modified {
		t.Fatalf("SET_POST_CONTENT touch = %q; want modified after %d", resp, p.Modified)
	}
	dir, _ := os.ReadFile(filepath.Join(boardDir, ".DIR"))
	if m := binary.LittleEndian.Uint32(dir[28:]); int64(m) != modified {
		t.Errorf(".DIR modified = %d; want %d", m, modified)
	}
	if rendered, _ := os.ReadFile(filepath.Join(boardDir, file)); !strings.Contains(string(rendered), "touched body") {
		t.Errorf("board file not rendered again: %q", rendered)
	}

	if resp := request(fmt.Sprintf("SET_POST_CONTENT %d 0 2", p.ID), []byte{0xa4, 0x40}); !strings.HasPrefix(resp, "ERR") {
		t.Errorf("non-UTF-8 content = %q; want ERR", resp)
	}
}

func TestServerSearchPostsAndSQL(t *testing.T) {
	tmpDir := t.TempDir()
	sockPath := filepath.Join(tmpDir, "nest.sock")
	st, err := storage.OpenEngine(storage.Config{
		BBSHome:     filepath.Join(tmpDir, "bbshome"),
		DataDir:     filepath.Join(tmpDir, "data"),
		CacheDir:    filepath.Join(tmpDir, "cache"),
		CacheSizeMB: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := daemon.NewServer(daemon.ServerConfig{BBSHome: filepath.Join(tmpDir, "bbshome"), UnixSocket: sockPath}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	for i, author := range []string{"SomeOne", "other", "someone"} {
		if _, err := st.CreatePost(&model.Post{Community: "Test", PostFile: fmt.Sprintf("M.%d.A.001", 1700000000+i),
			Title: "t\tab", CreatorName: author, Content: "body\n", CreatedAt: int64(1700000000 + i)}); err != nil {
			t.Fatal(err)
		}
	}
	request := func(header string, body []byte) (string, string) {
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write(append([]byte(header+"\n"), body...))
		r := bufio.NewReader(conn)
		resp, _ := r.ReadString('\n')
		rest, _ := io.ReadAll(r)
		return strings.TrimSpace(resp), string(rest)
	}

	req := []byte(`{"creator_name":"someone","community_name":"Test","sort":"Old","bbs_since":1700000000}`)
	resp, rows := request(fmt.Sprintf("SEARCH_POSTS %d", len(req)), req)
	want := "1\tTest\tM.1700000000.A.001\tSomeOne\t1700000000\t-\t0\t0\tt\\tab\n" +
		"3\tTest\tM.1700000002.A.001\tsomeone\t1700000002\t-\t0\t0\tt\\tab\n"
	if resp != "OK 2" || rows != want {
		t.Fatalf("SEARCH_POSTS = %q %q, want %q", resp, rows, want)
	}
	req = []byte(`{"community_name":"Nope"}`)
	if resp, _ := request(fmt.Sprintf("SEARCH_POSTS %d", len(req)), req); resp != "ERR couldnt_find_community" {
		t.Fatalf("SEARCH_POSTS of an unknown community = %q", resp)
	}

	q := []byte("SELECT creator_name, count(*) AS n FROM posts GROUP BY creator_name COLLATE NOCASE ORDER BY n DESC")
	resp, rows = request(fmt.Sprintf("QUERY_SQL 10 %d", len(q)), q)
	if resp != "OK 2 2 0" || !strings.HasPrefix(rows, "creator_name\tn\n") || !strings.Contains(rows, "\t2\n") {
		t.Fatalf("QUERY_SQL = %q %q", resp, rows)
	}
	q = []byte("UPDATE posts SET title = 'x'")
	if resp, _ := request(fmt.Sprintf("QUERY_SQL 10 %d", len(q)), q); !strings.HasPrefix(resp, "ERR ") {
		t.Fatalf("QUERY_SQL ran an UPDATE: %q", resp)
	}

	// SEARCH_COMMENTS and REINDEX_COMMENTS
	p1, err := st.GetPostByCommunityFile("Test", "M.1700000000.A.001")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddComment(&model.Comment{PostID: p1.ID, CreatorName: "SomeOne", CreatedAt: 1700001000, IP: "1.2.3.4", Content: "old\tmsg"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateComment(p1.ID, 1, "new msg", "SomeOne", 0); err != nil {
		t.Fatal(err)
	}
	req = []byte(`{"q":"old","bbs_since":1700000000,"bbs_history":true}`)
	resp, rows = request(fmt.Sprintf("SEARCH_COMMENTS %d", len(req)), req)
	wantCmt := fmt.Sprintf("%d\tTest\tM.1700000000.A.001\t1\tSomeOne\t1700001000\t-\t1.2.3.4\t1\told\\tmsg\n", model.MakeCommentID(p1.ID, 1))
	if resp != "OK 1" || rows != wantCmt {
		t.Fatalf("SEARCH_COMMENTS = %q %q, want %q", resp, rows, wantCmt)
	}
	req = []byte(`{"community_name":"Nope"}`)
	if resp, _ := request(fmt.Sprintf("SEARCH_COMMENTS %d", len(req)), req); resp != "ERR couldnt_find_community" {
		t.Fatalf("SEARCH_COMMENTS of an unknown community = %q", resp)
	}
	if resp, _ := request("REINDEX_COMMENTS 1700000000", nil); resp != "OK 1 1" {
		t.Fatalf("REINDEX_COMMENTS = %q, want OK 1 1", resp)
	}
}

func TestServerRepair(t *testing.T) {
	tmpDir := t.TempDir()
	bbsHome := filepath.Join(tmpDir, "bbshome")
	sockPath := filepath.Join(tmpDir, "nest.sock")
	st, err := storage.OpenEngine(storage.Config{
		BBSHome:     bbsHome,
		DataDir:     filepath.Join(tmpDir, "data"),
		CacheDir:    filepath.Join(tmpDir, "cache"),
		CacheSizeMB: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := daemon.NewServer(daemon.ServerConfig{BBSHome: bbsHome, UnixSocket: sockPath}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	const file = "M.1700000000.A.001"
	p, err := st.CreatePost(&model.Post{Community: "Test", PostFile: file, Title: "t",
		CreatorName: "author", Content: "a\x00b old\n", CreatedAt: 1700000000})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bbsHome, "boards", "T", "Test"), 0755); err != nil {
		t.Fatal(err)
	}
	request := func(header string, body []byte) string {
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write(append([]byte(header+"\n"), body...))
		resp, _ := bufio.NewReader(conn).ReadString('\n')
		return strings.TrimSpace(resp)
	}
	// A filter replacing old with new (see textfix).
	script := filepath.Join(tmpDir, "filter.py")
	os.WriteFile(script, []byte("import sys, struct\n"+
		"i, o = sys.stdin.buffer, sys.stdout.buffer\n"+
		"while True:\n"+
		"    h = i.read(4)\n"+
		"    if len(h) < 4:\n"+
		"        break\n"+
		"    d = i.read(struct.unpack('>I', h)[0]).replace(b'old', b'new')\n"+
		"    o.write(b'\\x01' + struct.pack('>I', len(d)) + d)\n"+
		"    o.flush()\n"), 0644)
	spec := []byte(fmt.Sprintf(`{"strip_nul":true,"filter":"python3 %s"}`, script))
	if resp := request(fmt.Sprintf("REPAIR 1 %d", len(spec)), spec); !strings.Contains(resp, "fixed=1") {
		t.Fatalf("dry run = %q", resp)
	}
	if got, _ := st.GetPost(p.ID); got.Content != "a\x00b old\n" {
		t.Fatalf("a dry run changed it: %q", got.Content)
	}
	if resp := request(fmt.Sprintf("REPAIR 0 %d", len(spec)), spec); !strings.HasPrefix(resp, "OK posts=1 fixed=1") {
		t.Fatalf("REPAIR = %q", resp)
	}
	got, _ := st.GetPost(p.ID)
	if got.Content != "ab new\n" || got.Modified != p.Modified {
		t.Errorf("content %q modified %d (was %d)", got.Content, got.Modified, p.Modified)
	}
	if revs, _ := st.ListPostHistory(p.ID); len(revs) != 0 {
		t.Errorf("%d revisions", len(revs))
	}
	if resp := request("REPAIR 0 2", []byte("{}")); !strings.HasPrefix(resp, "ERR") {
		t.Errorf("nothing to do = %q", resp)
	}
}

// TestServerMarkdownPosts checks the body format of CREATE_POST and the
// edits: Markdown kept as the source, rendered into the board file, kept
// by edits that do not name it, and FETCH_POST_FILE giving the source.
func TestServerMarkdownPosts(t *testing.T) {
	tmpDir := t.TempDir()
	bbsHome := filepath.Join(tmpDir, "bbshome")
	sockPath := filepath.Join(tmpDir, "nest.sock")
	st, err := storage.OpenEngine(storage.Config{
		BBSHome:        bbsHome,
		DataDir:        filepath.Join(tmpDir, "data"),
		CacheDir:       filepath.Join(tmpDir, "cache"),
		CacheSizeMB:    16,
		FilterEncoding: "utf-8",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := daemon.NewServer(daemon.ServerConfig{BBSHome: bbsHome, UnixSocket: sockPath}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	request := func(header string, body string) string {
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write([]byte(header + "\n" + body))
		resp, _ := bufio.NewReader(conn).ReadString('\n')
		return strings.TrimSpace(resp)
	}

	const file = "M.1700000000.A.0MD"
	title, md := "md 😀", "# Title\n\n**hi** 😀\n"
	if resp := request(fmt.Sprintf("CREATE_POST Test %s alice 0 0 0 1700000000 0 %d %d - markdown", file, len(title), len(md)), title+md); !strings.HasPrefix(resp, "OK ") {
		t.Fatalf("CREATE_POST: %s", resp)
	}
	p, err := st.GetPostByCommunityFile("Test", file)
	if err != nil || p.BodyFormat != model.BodyFormatMarkdown || p.Content != md {
		t.Fatalf("created %+v %v", p, err)
	}
	board, _ := os.ReadFile(filepath.Join(bbsHome, "boards", "T", "Test", file))
	if !strings.HasPrefix(string(board), "作者: alice () 看板: Test\n標題: md 😀\n") || !strings.Contains(string(board), "\x1b[1mhi\x1b[m 😀") {
		t.Errorf("board file: %q", board)
	}
	if resp := request(fmt.Sprintf("CREATE_POST Test M.1700000001.A.0MD alice 0 0 0 0 0 1 1 - html"), "tb"); !strings.HasPrefix(resp, "ERR") {
		t.Errorf("unknown format: %s", resp)
	}

	// FETCH_POST_FILE gives the source to edit, and its format.
	target := filepath.Join(bbsHome, "tmp", "edit")
	os.MkdirAll(filepath.Dir(target), 0755)
	if resp := request(fmt.Sprintf("FETCH_POST_FILE Test %s %s", file, target), ""); !strings.HasPrefix(resp, "OK ") || !strings.HasSuffix(resp, " markdown") {
		t.Fatalf("FETCH_POST_FILE: %s", resp)
	}
	// In Big5, where the emoji is lost.
	if b, _ := os.ReadFile(target); big5uao.Decode(b) != "# Title\n\n**hi** ?\n" {
		t.Errorf("fetched %q", b)
	}

	// An edit without a format keeps it.
	md2 := "## Edited\n"
	if resp := request(fmt.Sprintf("EDIT_POST_FILE Test %s alice 0 0 %d %d", file, len(title), len(md2)), title+md2); !strings.HasPrefix(resp, "OK 1 ") {
		t.Fatalf("EDIT_POST_FILE: %s", resp)
	}
	p, _ = st.GetPost(p.ID)
	if p.BodyFormat != model.BodyFormatMarkdown || p.Content != md2 {
		t.Fatalf("after edit: %q %q", p.BodyFormat, p.Content)
	}
	// One naming it changes it.
	if resp := request(fmt.Sprintf("EDIT_POST %d alice 0 0 %d %d bbs", p.ID, len(title), len(md2)), title+md2); !strings.HasPrefix(resp, "OK 2 ") {
		t.Fatalf("EDIT_POST bbs: %s", resp)
	}
	if p, _ = st.GetPost(p.ID); p.BodyFormat != model.BodyFormatBBS {
		t.Fatalf("after EDIT_POST bbs: %q", p.BodyFormat)
	}
	if resp := request(fmt.Sprintf("EDIT_POST_FILE Test %s alice 0 0 %d %d - markdown", file, len(title), len(md2)), title+md2); !strings.HasPrefix(resp, "OK 3 ") {
		t.Fatalf("EDIT_POST_FILE markdown: %s", resp)
	}
	if p, _ = st.GetPost(p.ID); p.BodyFormat != model.BodyFormatMarkdown {
		t.Fatalf("after EDIT_POST_FILE markdown: %q", p.BodyFormat)
	}
	// Revisions for the BBS are rendered.
	rev := filepath.Join(bbsHome, "tmp", "rev")
	if resp := request(fmt.Sprintf("GET_POST_REVISIONS_FILE Test %s 1 %s", file, rev), ""); !strings.HasPrefix(resp, "OK") {
		t.Fatalf("GET_POST_REVISIONS_FILE: %s", resp)
	}
	if b, _ := os.ReadFile(rev); !strings.HasPrefix(big5uao.Decode(b), "作者: alice ()") || strings.Contains(string(b), "**hi**") {
		t.Errorf("revision file: %q", b)
	}
}

// TestServerRenderMarkdown checks RENDER_MARKDOWN: the mdansi rendering
// of the text sent, alone.
func TestServerRenderMarkdown(t *testing.T) {
	tmpDir := t.TempDir()
	bbsHome := filepath.Join(tmpDir, "bbshome")
	sockPath := filepath.Join(tmpDir, "nest.sock")
	st, err := storage.OpenEngine(storage.Config{BBSHome: bbsHome, DataDir: filepath.Join(tmpDir, "data"),
		CacheDir: filepath.Join(tmpDir, "cache"), CacheSizeMB: 16})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := daemon.NewServer(daemon.ServerConfig{BBSHome: bbsHome, UnixSocket: sockPath}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	request := func(header, body string) string {
		conn, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.Write([]byte(header + "\n" + body))
		b, _ := io.ReadAll(conn)
		return string(b)
	}
	md := "# Hi\n\n**中文** text"
	want := mdansi.Render(md)
	if got := request(fmt.Sprintf("RENDER_MARKDOWN %d", len(md)), md); got != fmt.Sprintf("OK %d\n%s", len(want), want) {
		t.Errorf("got %q, want %q", got, want)
	}
	long := strings.Repeat("word ", 20)
	want = mdansi.RenderWidth(long, 40)
	if got := request(fmt.Sprintf("RENDER_MARKDOWN %d 40", len(long)), long); got != fmt.Sprintf("OK %d\n%s", len(want), want) {
		t.Errorf("width 40: got %q", got)
	}
	if got := request("RENDER_MARKDOWN x", ""); !strings.HasPrefix(got, "ERR") {
		t.Errorf("bad length: %q", got)
	}
	if got := request("RENDER_MARKDOWN 2", "\xa4\x40"); !strings.HasPrefix(got, "ERR") {
		t.Errorf("not UTF-8: %q", got)
	}
}
