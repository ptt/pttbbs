// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bof-site/big5uao"
	"bof-site/fhdr"
	"pttbbs/nest/importer"
	"bof/lib/mdansi"
	"bof/lib/svcmsg"
	"bof/lib/svctext"
	"bof/service/nest/config"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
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
		BBSHome: filepath.Join(tmpDir, "bbshome"), Files: importer.BoardFiles(filepath.Join(tmpDir, "bbshome")),
		DataDir:      dataDir,
		CacheDir:     cacheDir,
		CacheSizeMB:  32,
		FlushSeconds: 1,
		Codec:        svctext.UTF8{},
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

	// 4. Test RemoveComments (the comments of spammer123)
	purged, err := engine.RemoveComments(created.ID, []uint32{1, 3}, "mod", 0, "spam")
	if err != nil {
		t.Fatalf("RemoveComments failed: %v", err)
	}
	if len(purged) != 2 {
		t.Fatalf("Expected 2 comments purged, got %v", purged)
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

	// 6.8. Test RemoveUserPosts (mark all posts from spammer123 within 7 days as removed)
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

	removedPosts, err := engine.RemoveUserPosts("spammer123", 0, 7*24*time.Hour)
	if err != nil || removedPosts != 1 {
		t.Fatalf("RemoveUserPosts failed: %v, removed: %d", err, removedPosts)
	}

	// Verify spamPost is marked removed in both SQLite and Pebble, keeping its body.
	gotSpam, err := engine.GetPost(spamPost.ID)
	if err != nil {
		t.Fatalf("Expected spamPost %d to stay in storage: %v", spamPost.ID, err)
	}
	if !gotSpam.Removed || gotSpam.ModPersonName != storage.SystemTakedownName {
		t.Fatalf("Expected spamPost %d to be removed by system, got %+v", spamPost.ID, gotSpam)
	}
	if gotSpam.Content == "" {
		t.Fatalf("Expected spamPost %d body to be kept", spamPost.ID)
	}
	t.Logf("Spam post %d successfully removed!", spamPost.ID)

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
	renderedBytes, err := engine.RenderFullPostText(cachePost.ID, svctext.UTF8{})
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
	renderedEmpty, err := engine.RenderFullPostText(emptyPost.ID, svctext.UTF8{})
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
	s := start(t, storage.Config{Codec: fhdr.Codec{}}, daemon.ServerConfig{})
	st := s.st
	s.call("PING")

	// A post with its text sent.
	const chatFile, file = "M.1727800000.A.002", "M.1727800000.A.003"
	title1, body1 := "[閒聊] 新世代 nest.svc 上線", "全站 Reddit 化與 Pebble+SQLite 混合儲存測試。\n"
	s.replies("post_id=1", "CREATE_POST", of("c_chat", chatFile, "creator_name", "hungte", "creator_id", 12345678, "name", title1, "body", body1)...)
	if p, err := st.GetPost(1); err != nil || p.Title != title1 || p.Content != body1 {
		t.Fatalf("GetPost(1) = %+v, %v", p, err)
	}

	// One whose file mbbsd has written on the board.
	title2, body2 := "[爆卦] 檔案直入 nest.svc 測試", "這是由 mbbsd 寫入磁碟的文章檔案內容。"
	write(t, filepath.Join(s.boardDir("gossiping"), file), big5uao.Encode(body2+"\n--\n※ 發信站: 批踢踢實業坊\n"))
	hungteID := model.PersonOf(888999)
	piaipID := model.PersonOf(777111)
	voter1ID := model.PersonOf(999123)
	voter2ID := model.PersonOf(999124)
	post := func(kv ...any) []any { return of("gossiping", file, kv...) }
	s.replies("post_id=2", "CREATE_POST", post("creator_name", "hungte", "creator_id", uint64(hungteID), "name", title2)...)
	p2, err := st.GetPostByCommunityFile("gossiping", file)
	if err != nil || p2.ID != 2 || p2.Title != title2 {
		t.Fatalf("GetPostByCommunityFile = %+v, %v", p2, err)
	}

	comment := "這是純推文，完全不帶 vote 資訊"
	cid := p2.ID<<16 | 1 // post ID and floor
	if m := s.call("CREATE_COMMENT", post("creator_name", "piaip", "creator_id", uint64(piaipID), "bbs_ip", "140.112.1.1", "content", comment)...); m.Int("comment_id") != int64(cid) || m.Int("bbs_floor") != 1 || m.Int("published_at") == 0 || m.Int("bbs_merged") != 0 {
		t.Fatalf("CREATE_COMMENT: %s", m)
	}
	if c := list[protocol.Comment](s, "comment_id", "BBS_GET_COMMENT_RECORD", "comment_id", cid); len(c) != 1 || c[0].PostID != p2.ID ||
		c[0].Floor != 1 || c[0].Creator != "piaip" {
		t.Fatalf("BBS_GET_COMMENT_RECORD: %+v", c)
	}
	comments, err := st.GetComments(p2.ID, 1, 10)
	if err != nil || len(comments) != 1 || comments[0].Content != comment || comments[0].Sequence != 1 || comments[0].CreatorID != piaipID {
		t.Fatalf("GetComments: %+v, %v", comments, err)
	}

	// Votes, by the file and by the ID.
	s.replies("bbs_upvotes_change=1 bbs_downvotes_change=0", "CREATE_POST_LIKE", post("creator_name", "voter_user", "creator_id", uint64(voter1ID),
		"score", 1, "bbs_ip", "1.2.3.4", "published_at", 1792778695)...)
	s.replies("bbs_upvotes_change=0 bbs_downvotes_change=1", "CREATE_POST_LIKE", "post_id", 2, "creator_name", "voter_user2", "creator_id", uint64(voter2ID),
		"score", -1, "bbs_ip", "5.6.7.8", "published_at", 1792778696)
	likes := func() []protocol.PostLike {
		return list[protocol.PostLike](s, "person_name", "LIST_POST_LIKES", post()...)
	}
	if l := likes(); len(l) != 2 || !slices.Contains(l, protocol.PostLike{Person: "voter_user", PersonID: uint64(voter1ID), Score: 1, PublishedAt: 1792778695, IP: "1.2.3.4"}) {
		t.Fatalf("LIST_POST_LIKES: %+v", l)
	}
	s.replies("", "BBS_RESET_POST_SCORE", post()...)
	if l := likes(); len(l) != 0 {
		t.Fatalf("LIST_POST_LIKES after the reset: %+v", l)
	}

	posts := func(kv ...any) []protocol.Post {
		t.Helper()
		return list[protocol.Post](s, "post_id", "BBS_GET_POST_RECORDS", append(kv, "community_name", "gossiping", "limit", 10)...)
	}
	if l := posts(); len(l) != 1 || l[0].File != file || l[0].Creator != "hungte" || l[0].Name != title2 {
		t.Fatalf("BBS_GET_POST_RECORDS: %+v", l)
	}

	// Renders: in the reply, and to files, by the ID and by the file.
	byID, byFile := filepath.Join(s.dir, "by_id.txt"), filepath.Join(s.dir, "by_file.txt")
	renderReply, _ := s.call("BBS_RENDER_POST", "post_id", 2).Get("content")
	s.call("BBS_RENDER_POST", "post_id", 2, "path", byID)
	s.call("BBS_RENDER_POST", post("path", byFile)...)
	for _, path := range []string{"", byID, byFile} {
		data := renderReply
		if path != "" {
			data, _ = os.ReadFile(path)
		}
		if text := big5uao.DecodeSGR66(data); !strings.Contains(text, body2) || !strings.Contains(text, comment) {
			t.Fatalf("render to %q without the post or the comment: %q", path, text)
		}
	}

	// Edits, and the revisions of the posts and comments (history.pebble).
	m := s.call("EDIT_POST", "post_id", 1, "person_name", "sysop", "name", title1+" (已修改)", "body", "修改後的新內文。\n")
	if m.Int("bbs_revision") != 1 || m.Int("updated_at") == 0 {
		t.Fatalf("EDIT_POST: %s", m)
	}
	if l := list[protocol.PostRevision](s, "bbs_revision", "BBS_GET_POST_REVISIONS", "post_id", 1); len(l) != 1 || l[0].Revision != 1 || l[0].Name != title1 {
		t.Fatalf("BBS_GET_POST_REVISIONS: %+v", l)
	}
	if m := s.call("BBS_GET_POST_REVISION", "post_id", 1, "bbs_revision", 1); m.Int("bbs_revision") != 1 || !strings.Contains(m.Text("body"), body1) {
		t.Fatalf("BBS_GET_POST_REVISION: %s", m)
	}
	revFile := filepath.Join(s.dir, "post_rev1_out.txt")
	if m := s.call("BBS_GET_POST_REVISION", of("c_chat", chatFile, "bbs_revision", 1, "path", revFile)...); m.Int("bbs_revision") != 1 {
		t.Fatalf("BBS_GET_POST_REVISION to a file: %s", m)
	}
	if b, err := os.ReadFile(revFile); err != nil || !strings.Contains(big5uao.Decode(b), body1) {
		t.Fatalf("revision file: %q, %v", b, err)
	}
	s.replies("bbs_revision=1", "EDIT_COMMENT", "comment_id", cid, "person_name", "sysop", "content", "修改後的推文內容")
	if m := s.call("BBS_GET_COMMENT_REVISION", "comment_id", cid, "bbs_revision", 1); m.Int("bbs_revision") != 1 || m.Text("content") != comment {
		t.Fatalf("BBS_GET_COMMENT_REVISION: %s", m)
	}

	// Posts are hidden (what PTT calls locked) by ID or by their name in
	// .DIR.
	for _, kv := range [][]any{post(), {"post_id", p2.ID}} {
		for _, hidden := range []bool{true, false} {
			s.replies("", "BBS_HIDE_POST", append(kv, "hidden", hidden)...)
			if p, _ := st.GetPost(p2.ID); p.Hidden != hidden {
				t.Fatalf("BBS_HIDE_POST %v: hidden %v", kv, p.Hidden)
			}
		}
	}
	// A hidden post takes no votes, whatever the caller checked.
	s.call("BBS_HIDE_POST", post("hidden", true)...)
	s.fails("locked", "CREATE_POST_LIKE", post("creator_name", "userX", "score", 1)...)
	s.call("BBS_HIDE_POST", post("hidden", false)...)
	s.fails("couldnt_find_post", "BBS_HIDE_POST", of("gossiping", "M.1.A.404", "hidden", true)...)

	// Lemmy's API.
	if m := s.call("GET_POST", "post_id", p2.ID); m.Text("name") != p2.Title {
		t.Errorf("GET_POST = %v", m)
	}
	s.fails("couldnt_find_post", "GET_POST", "post_id", 404)

	// Comments are removed and restored by their comment ID; only their
	// creators delete them (Lemmy's DeleteComment).
	do := func(want, cmd string, kv ...any) {
		t.Helper()
		if kv = append([]any{"comment_id", cid}, kv...); want != "" {
			s.fails(want, cmd, kv...)
		} else {
			s.call(cmd, kv...)
		}
	}
	const noComment = "couldnt_find_comment"
	do("no_comment_edit_allowed", "DELETE_COMMENT", "person_name", "sysop")
	do("", "REMOVE_COMMENT", "person_name", "sysop", "reason", "spam")
	do("", "BBS_RESTORE_COMMENT")
	// A moderator restores only what a moderator removed.
	do(noComment, "BBS_RESTORE_COMMENT", "person_name", "sysop")
	do("", "REMOVE_COMMENT", "person_name", "sysop", "reason", "spam")
	do("", "BBS_RESTORE_COMMENT", "person_name", "sysop", "reason", "appeal")
	do("", "DELETE_COMMENT", "person_name", "piaip", "person_id", uint64(piaipID))
	do(noComment, "BBS_RESTORE_COMMENT", "person_name", "sysop")
	do("", "BBS_RESTORE_COMMENT")
	s.fails(noComment, "REMOVE_COMMENT", "comment_id", 999, "person_name", "sysop", "reason", "spam")
	s.fails("invalid_body_field", "BBS_RESTORE_COMMENT", "comment_id", "x")
	// Blank text, as Lemmy's invalid_body_field.
	s.fails("invalid_body_field", "CREATE_COMMENT", post("creator_name", "piaip", "creator_id", uint64(piaipID), "content", "\n ")...)
	do("invalid_body_field", "EDIT_COMMENT", "person_name", "piaip", "person_id", uint64(piaipID), "content", " \n\n")

	const copyFile = "M.1727800000.A.999"
	s.replies("id=1 count=1", "BBS_CREATE_CROSSPOST", post("to_community_name", "test", "to_bbs_post_file", copyFile,
		"creator_name", "operator1", "creator_id", 12345, "published_at", 1791048300)...)
	if l := list[protocol.Crosspost](s, "community_name", "BBS_GET_CROSSPOSTS", post()...); len(l) != 1 ||
		l[0] != (protocol.Crosspost{Community: "test", File: copyFile, Creator: "operator1", PublishedAt: 1791048300}) {
		t.Fatalf("BBS_GET_CROSSPOSTS: %+v", l)
	}
	if m := s.call("BBS_GET_CROSSPOST_PARENT", of("test", copyFile)...); m.Text("community_name") != "gossiping" || m.Text("bbs_post_file") != file {
		t.Fatalf("BBS_GET_CROSSPOST_PARENT: %s", m)
	}

	fetched := filepath.Join(s.home, "tmp", "pulled_post.txt")
	modified := s.call("BBS_FETCH_POST", post("path", fetched)...).Int("updated_at")
	b, err := os.ReadFile(fetched)
	if modified <= 0 || err != nil || len(b) == 0 {
		t.Fatalf("BBS_FETCH_POST: modified %d, %q, %v", modified, b, err)
	}
	text := big5uao.Decode(b)

	// edit changes the body of what was fetched when it was as of expected.
	edit := func(editor, text string, expected int64) (svcmsg.Msg, error) {
		return s.Call("EDIT_POST", post("person_name", editor, "body", text, "bbs_expected_updated_at", expected)...)
	}
	if m, err := edit("sysop", text, modified); err != nil || m.Int("bbs_revision") != 0 {
		t.Fatalf("an edit without a change: %s, %v", m, err)
	}
	m, err = edit("bob", text+"\n這是第一個編輯者追加的內容\n", modified)
	newer := m.Int("updated_at")
	if err != nil || m.Int("bbs_revision") != 1 || newer <= modified {
		t.Fatalf("the first edit (of %d): %s, %v", modified, m, err)
	}
	// Another of the same version is a conflict, which tells the newer one.
	text += "\n這是衝突的第二個編輯者內容\n"
	if m, err := edit("alice", text, modified); err == nil || err.Error() != fmt.Sprintf("bbs_edit_conflict: %d", newer) {
		t.Fatalf("a conflict: %s, %v", m, err)
	}
	if m, err := edit("alice", text, newer); err != nil || m.Int("bbs_revision") != 2 {
		t.Fatalf("the edit again: %s, %v", m, err)
	}

	// A comment by its floor; the reason is shown in its place.
	s.call("REMOVE_COMMENT", post("bbs_floor", 1, "person_name", "sysop", "reason", "違規廣告")...)
	data, _ := s.call("BBS_RENDER_POST", post()...).Get("content")
	if text := big5uao.DecodeSGR66(data); !strings.Contains(text, "違規廣告") {
		t.Fatalf("render without the reason: %s", text)
	}
	s.replies("", "BBS_RESTORE_COMMENT", post("bbs_floor", 1)...)

	// DELETE_POST is the creator's only; REMOVE_POST is for moderators
	// (Lemmy's DeletePost and RemovePost).
	s.fails("no_post_edit_allowed", "DELETE_POST", post("person_name", "sysop")...)
	s.call("REMOVE_POST", post("person_name", "sysop", "reason", "板規刪除")...)
	has := func(l []protocol.Post) bool {
		return slices.ContainsFunc(l, func(p protocol.Post) bool { return p.File == file })
	}
	if l := posts(); has(l) {
		t.Fatalf("a removed post listed: %+v", l)
	}
	if l := posts("deleted", true); !has(l) {
		t.Fatalf("a removed post not among those deleted: %+v", l)
	}
	s.replies("", "BBS_RESTORE_POST", post()...)
	if l := posts(); !has(l) {
		t.Fatalf("a restored post not listed: %+v", l)
	}

	if m := s.call("EDIT_POST", post("person_name", "sysop", "name", "[爆卦] 標題修改測試成功")...); m.Int("bbs_revision") == 0 {
		t.Fatalf("EDIT_POST of the title: %s", m)
	}

	// commentsOf checks the total too.
	commentsOf := func(start, limit int, creator string, total int64) []protocol.Comment {
		t.Helper()
		kv := post("bbs_start", start, "limit", limit, "creator_name", creator)
		if m := s.call("BBS_GET_COMMENT_RECORDS", kv...); m.Int("total") != total {
			t.Fatalf("comments of %q: total %d, want %d", creator, m.Int("total"), total)
		}
		return list[protocol.Comment](s, "comment_id", "BBS_GET_COMMENT_RECORDS", kv...)
	}
	for _, creator := range []string{"", "piaip"} {
		if l := commentsOf(1, 10, creator, 1); len(l) != 1 || l[0].Creator != "piaip" {
			t.Fatalf("comments of %q: %+v", creator, l)
		}
	}
	if l := commentsOf(1, 10, "non_existent_user", 0); len(l) != 0 {
		t.Fatalf("comments of nobody: %+v", l)
	}

	// Comments of more lines.
	lines := "第一行留言\n第二行留言\n第三行留言"
	if m := s.call("CREATE_COMMENT", post("creator_name", "hungte", "creator_id", 12345, "bbs_ip", "127.0.0.1", "bbs_type", 1, "content", lines)...); m.Int("bbs_floor") != 2 {
		t.Fatalf("CREATE_COMMENT of more lines: %s", m)
	}
	if l := commentsOf(2, 1, "hungte", 1); len(l) != 1 || l[0].Content != lines || l[0].Type != 1 {
		t.Fatalf("comment of more lines: %+v", l)
	}
	lines = "修改第一行\n修改第二行\n修改第三行"
	s.call("EDIT_COMMENT", post("bbs_floor", 1, "person_name", "piaip", "content", lines)...)
	if l := commentsOf(1, 1, "piaip", 1); len(l) != 1 || l[0].Content != lines {
		t.Fatalf("comment edited to more lines: %+v", l)
	}
	s.replies("count=2", "BBS_GET_COMMENT_COUNT", post()...)

	// Money and modes, as mbbsd sets them (2: FILE_MARKED).
	const moneyFile = "M.1727800099.A.099"
	s.call("CREATE_POST", of("gossiping", moneyFile, "creator_name", "hungte", "creator_id", uint64(model.PersonOf(1000)), "bbs_money", 123, "name", "money post", "body", "body")...)
	if p, err := st.GetPostByCommunityFile("gossiping", moneyFile); err != nil || p.Money != 123 || p.CreatorID != model.PersonOf(1000) {
		t.Fatalf("CREATE_POST with money: post=%+v err=%v", p, err)
	}
	// Old-format creator_id over IPC is never written raw.
	const oldFile = "M.1727800099.A.09A"
	s.call("CREATE_POST", of("gossiping", oldFile, "creator_name", "gone", "creator_id", "528280978408", "name", "old fmt", "body", "body")...)
	if p, err := st.GetPostByCommunityFile("gossiping", oldFile); err != nil || p.CreatorID != 0 {
		t.Fatalf("CREATE_POST old format: CreatorID=%d err=%v, want 0", p.CreatorID, err)
	}
	s.replies("", "BBS_SET_POST_META", of("gossiping", moneyFile, "bbs_modes", 2, "bbs_money", 77)...)
	if p, err := st.GetPostByCommunityFile("gossiping", moneyFile); err != nil || p.Filemode != 2 || p.Money != 77 {
		t.Fatalf("BBS_SET_POST_META: post=%+v err=%v", p, err)
	}
	s.fails("couldnt_find_post", "BBS_SET_POST_META", of("gossiping", "M.0000000000.A.000", "bbs_modes", 0, "bbs_money", 0)...)

	// The site signature apart from the content, and an edit shown in it.
	const sigFile = "M.1727800100.A.100"
	sigBody, from := "body\n", model.BBSOrigin{BBSFrom: "1.2.3.4", BBSURL: "https://x/y.html"}
	s.call("CREATE_POST", of("gossiping", sigFile, "creator_name", "hungte", "name", "hi", "body", sigBody, "bbs_from", from.BBSFrom, "bbs_url", from.BBSURL, "bbs_render_headers", true, "bbs_nickname", "a\n標題: b")...)
	p, err := st.GetPostByCommunityFile("gossiping", sigFile)
	if err != nil || p.Content != sigBody || p.BBSOrigin != from || strings.Count(p.BBSContent(), "\n") != 5 {
		t.Fatalf("CREATE_POST with a site signature: %+v %v", p, err)
	}
	edited, mark := "body2\n", "※ 編輯: hungte (5.6.7.8), 12/01/2026 00:00:00"
	s.call("EDIT_POST", of("gossiping", sigFile, "person_name", "hungte", "bbs_expected_updated_at", p.Modified, "name", "hi", "body", edited, "bbs_edit_mark", mark)...)
	if p, _ = st.GetPostByCommunityFile("gossiping", sigFile); p.Content != edited || p.BBSOrigin != from || p.BBSEditMark != mark {
		t.Fatalf("after EDIT_POST: %+v", p)
	}
	s.call("BBS_SPLIT_SITE_SIG", "community_name", "gossiping", "dry", true)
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
		DataDir:      dataDir,
		CacheDir:     cacheDir,
		CacheSizeMB:  16,
		FlushSeconds: 1,
		Codec:        fhdr.Codec{}, // Default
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
		Codec:   fhdr.Codec{},
		BBSHome: tempDir, Files: importer.BoardFiles(tempDir),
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
		DataDir:     dataDir,
		CacheDir:    cacheDir,
		CacheSizeMB: 16,
		BBSHome:     bbsHome, Files: importer.BoardFiles(bbsHome),
		Codec: svctext.UTF8{},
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
	rendered, err := engine.RenderFullPostText(post.ID, svctext.UTF8{})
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
	restoredRender, _ := engine.RenderFullPostText(post.ID, svctext.UTF8{})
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

	// Verify post history tag created without duplicating the body.
	pHist, err := engine.GetPostHistory(post.ID, 1)
	if err != nil {
		t.Fatalf("GetPostHistory failed: %v", err)
	}
	if !pHist.MetaOnly || pHist.Content != "" {
		t.Fatalf("expected meta-only delete history tag, got %+v", pHist)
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
	delRendered, err := engine.RenderFullPostText(post.ID, svctext.UTF8{})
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
		DataDir:     dataDir,
		CacheDir:    cacheDir,
		CacheSizeMB: 16,
		BBSHome:     bbsHome, Files: importer.BoardFiles(bbsHome),
		Codec: svctext.UTF8{},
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
		DataDir:      tempDir,
		CacheDir:     filepath.Join(tempDir, "cache"),
		CacheSizeMB:  16,
		FlushSeconds: 1,
		Codec:        svctext.UTF8{},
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
		DataDir:      tempDir,
		CacheDir:     filepath.Join(tempDir, "cache"),
		CacheSizeMB:  16,
		FlushSeconds: 1,
		Codec:        svctext.UTF8{},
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

// startImports is start with the storage of a config file, which has the board
// of the records dir, each with the article text.
func startImports(t *testing.T, board string, dir []importRecord) *site {
	t.Helper()
	tmp := t.TempDir()
	home := filepath.Join(tmp, "bbshome")
	cfg := config.DefaultConfig(home)
	cfg.Engines = []config.EngineLocation{{DataDir: filepath.Join(tmp, "db"), CacheDir: filepath.Join(tmp, "cache")}}
	st, err := storage.OpenStorage(cfg, fhdr.Codec{}, importer.BoardFiles(cfg.BBSHome))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := serve(t, tmp, st, daemon.ServerConfig{BBSHome: home, Codec: svctext.UTF8{}, ImportWorkers: 2})
	boardDir := s.boardDir(board)
	var recs []byte
	for _, r := range dir {
		write(t, filepath.Join(boardDir, r.file), []byte(r.text))
		hdr := make([]byte, importer.FileHeaderSize)
		copy(hdr[0:28], r.file)
		binary.LittleEndian.PutUint32(hdr[28:32], r.modified)
		hdr[33] = 1
		copy(hdr[34:48], "tester")
		copy(hdr[48:54], "10/01")
		copy(hdr[54:119], r.title)
		recs = append(recs, hdr...)
	}
	write(t, filepath.Join(boardDir, ".DIR"), recs)
	return s
}

type importRecord struct {
	file, title, text string
	modified          uint32
}

func TestImportBoardCancellationAndWorkers(t *testing.T) {
	var dir []importRecord
	for i := 1; i <= 50; i++ {
		dir = append(dir, importRecord{fmt.Sprintf("M.1728000000.A.%03d", i), fmt.Sprintf("Test post %d", i),
			fmt.Sprintf("Article content %d\n--\n※ 發信站: 批踢踢實業坊\n推 user: 推文 %d 10/01 12:00\n", i, i), uint32(1728000000 + i)})
	}
	s := startImports(t, "testboard", dir)

	// A client that goes away in the middle: the import is cancelled, and
	// the server still answers.
	conn, err := net.Dial("unix", s.Socket)
	if err != nil {
		t.Fatal(err)
	}
	svcmsg.Write(conn, "BBS_IMPORT_BOARD", svcmsg.Fields("community_name", "testboard", "workers", 2))
	conn.Read(make([]byte, 16))
	conn.Close()
	time.Sleep(50 * time.Millisecond)
	s.call("PING")

	// All of it, with other workers.
	var current, total int64
	m, err := s.Watch(func(c, n int64) { current, total = c, n }, "BBS_IMPORT_BOARD", "community_name", "testboard", "overwrite", true, "workers", 4)
	if err != nil || m.Int("errors") != 0 || total == 0 || current != total {
		t.Fatalf("import: %s, %v, progress %d of %d", m, err, current, total)
	}
}

func TestImportBoardDuplicateFilenamesAndUpsert(t *testing.T) {
	const text, modified = "Article\n--\n※ 發信站: 批踢踢實業坊\n", 1004284007
	// The first file is twice in .DIR, of a board of some size.
	dir := []importRecord{
		{"M.1004284007.A", "Title 1", text, modified},
		{"M.1004284008.A", "Title 2", text, modified},
		{"M.1004284007.A", "Title 1 Duplicate In DIR", text, modified},
	}
	for i := 3; i <= 2500; i++ {
		dir = append(dir, importRecord{fmt.Sprintf("M.1004284%03d.A", i), fmt.Sprintf("Title %d", i), text, modified})
	}
	s := startImports(t, "dupboard", dir)
	imp := func(progress func(current, total int64), workers int) error {
		_, err := s.Watch(progress, "BBS_IMPORT_BOARD", "community_name", "dupboard", "workers", workers)
		return err
	}

	// Importing again without overwrite updates what is there.
	for i := range 2 {
		if err := imp(nil, 2); err != nil {
			t.Fatalf("import %d: %v", i, err)
		}
	}

	// Another import of the board while one runs is refused.
	started, done := make(chan struct{}), make(chan struct{})
	conn, err := net.Dial("unix", s.Socket)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(done)
		svcmsg.Write(conn, "BBS_IMPORT_BOARD", svcmsg.Fields("community_name", "dupboard", "workers", 1))
		conn.Read(make([]byte, 16))
		close(started)
		io.Copy(io.Discard, conn)
	}()
	<-started
	for range 50 {
		if err = imp(nil, 1); err != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err == nil || !strings.Contains(err.Error(), "already being imported") {
		t.Fatalf("an import while another runs: %v", err)
	}
	conn.Close()
	<-done
}

func TestUTF8CommentSubmissionAndLegacyRender(t *testing.T) {
	s := start(t, storage.Config{Codec: fhdr.Codec{}}, daemon.ServerConfig{Codec: fhdr.Codec{}})
	const file = "M.1700000001.A.001"
	post, err := s.st.CreatePost(&model.Post{
		Community:   "SYSOP",
		PostFile:    file,
		Title:       "推文編碼測試文章",
		CreatorName: "sysop",
		Content:     "文章本文內容\n",
	})
	if err != nil {
		t.Fatal(err)
	}

	// As mbbsd sends it with MB_IS_UTF8=1; it stays UTF-8 in the storage.
	comment := "這是由 UTF-8 mbbsd 發送的繁體推文第一則"
	s.call("CREATE_COMMENT", of("SYSOP", file, "creator_name", "testuser", "creator_id", 12345, "bbs_ip", "127.0.0.1", "bbs_type", 1, "content", comment)...)
	cmts, err := s.st.GetComments(post.ID, 1, 10)
	if err != nil || len(cmts) != 1 || cmts[0].Content != comment {
		t.Fatalf("GetComments: %+v, %v", cmts, err)
	}

	data, _ := s.call("BBS_RENDER_POST", of("SYSOP", file)...).Get("content")
	if text := big5uao.Decode(data); !strings.Contains(text, "testuser") || !strings.Contains(text, comment) {
		t.Fatalf("render without the comment: %s", text)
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

	rendered := string(storage.RenderPostWithComments(p, comments, svctext.UTF8{}))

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
		BBSHome: bbsHome, Files: importer.BoardFiles(bbsHome),
		DataDir:      dataDir,
		CacheDir:     cacheDir,
		CacheSizeMB:  32,
		FlushSeconds: 1,
		Codec:        svctext.UTF8{},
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
	renderedBytes, err := engine.RenderFullPostText(post.ID, svctext.UTF8{})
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

	// The reply tells whether it was merged.
	s := serve(t, tmpDir, engine, daemon.ServerConfig{BBSHome: bbsHome})
	for i, tc := range []struct {
		creator       string
		id, at        int64
		floor, merged int64
	}{
		{"userC", 2001, baseTime + 500, 6, 0},
		{"userC", 2001, baseTime + 550, 6, 1},
		{"userD", 2002, baseTime + 560, 7, 0},
	} {
		m := s.call("CREATE_COMMENT", of("test", "M.1700000000.A.001", "creator_name", tc.creator, "creator_id", tc.id,
			"bbs_ip", "3.3.3.3", "published_at", tc.at, "bbs_type", 1, "content", fmt.Sprintf("IPC第%d行", i+1))...)
		if m.Int("bbs_floor") != tc.floor || m.Int("bbs_merged") != tc.merged {
			t.Fatalf("comment %d by %s: %s, want floor %d, merged %d", i+1, tc.creator, m, tc.floor, tc.merged)
		}
	}
}

func TestServerIPCBackup(t *testing.T) {
	s := start(t, storage.Config{Codec: fhdr.Codec{}}, daemon.ServerConfig{})
	s.fails("invalid_body_field", "BACKUP", "name", "relative/dir")

	s.call("BACKUP")
	if named, _ := filepath.Glob(filepath.Join(s.dir, "data", "backup", "*", "posts.pebble")); len(named) != 1 {
		t.Errorf("default named backup not found under the data dir: %v", named)
	}

	dest := filepath.Join(s.dir, "my backups", "today")
	if m := s.call("BACKUP", "name", dest); !slices.Equal(m.Texts("path"), []string{dest}) {
		t.Errorf("BACKUP: %s", m)
	}
	if _, err := os.Stat(filepath.Join(dest, "posts.pebble")); err != nil {
		t.Errorf("backup is missing posts.pebble: %v", err)
	}
	s.fails("", "BACKUP", "name", dest) // it is there
}

// TestRebuildMatchesLiveCounters checks that RebuildSQLiteFromPebble reproduces
// what the live engine keeps in SQLite for imported legacy posts and edited
// comments.
func TestRebuildMatchesLiveCounters(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := storage.OpenEngine(storage.Config{
		DataDir:     filepath.Join(tmpDir, "data"),
		CacheDir:    filepath.Join(tmpDir, "cache"),
		CacheSizeMB: 16,
		Codec:       svctext.UTF8{},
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
	s := start(t, storage.Config{Codec: fhdr.Codec{}}, daemon.ServerConfig{})
	st := s.st
	for _, p := range []struct{ community, file string }{
		{"OldBoard", "M.1.A.001"}, {"OldBoard", "M.1.A.002"}, {"Other", "M.1.A.002"},
	} {
		if _, err := st.CreatePost(&model.Post{Community: p.community, PostFile: p.file, Title: "t", CreatorName: "a", Content: "c"}); err != nil {
			t.Fatal(err)
		}
	}
	oldID, _ := st.Communities().Lookup("OldBoard")
	idOf := func(id int64) string { return fmt.Sprintf("community_id=%d", id) }
	posts := func(board string, want int) {
		t.Helper()
		m := s.call("BBS_GET_POST_RECORDS", "community_name", board)
		if n := len(m.Texts("post_id")); n != want || m.Int("total") != int64(want) {
			t.Fatalf("%s: %d posts of %d, want %d", board, n, m.Int("total"), want)
		}
	}

	const rename = "BBS_RENAME_COMMUNITY"
	s.replies(idOf(oldID), rename, "community_name", "oldboard", "new_community_name", "NewBoard")
	s.replies(idOf(0), rename, "community_name", "NoSuchBoard", "new_community_name", "X")
	s.fails("", rename, "community_name", "NewBoard", "new_community_name", "other") // taken
	posts("NewBoard", 2)

	s.replies("moved=1 collisions=1", "BBS_MERGE_COMMUNITY", "community_name", "NewBoard", "to_community_name", "Other")
	posts("Other", 2)
	s.replies("moved=0", "BBS_MOVE_COMMUNITY", "community_name", "Other", "shard", 0) // the only engine
	s.fails("", "BBS_MOVE_COMMUNITY", "community_name", "Other", "shard", 1)

	modID := model.PersonOf(1000)
	s.replies(idOf(oldID), "REMOVE_COMMUNITY", "community_name", "newboard", "person_id", uint64(modID), "reason", "board closed")
	if c, ok := st.Communities().Get(oldID); !ok || !c.Removed || c.Deleted {
		t.Fatalf("removed community: %+v", c)
	}
	if log, err := st.Communities().ModRemoveCommunities(oldID); err != nil || len(log) != 1 ||
		log[0].ModPersonID != modID || log[0].Reason != "board closed" {
		t.Fatalf("mod_remove_community: %+v, %v", log, err)
	}
	s.replies(idOf(0), "REMOVE_COMMUNITY", "community_name", "NewBoard") // removed already
	communities := func() []protocol.Community {
		t.Helper()
		return list[protocol.Community](s, "community_id", "LIST_COMMUNITIES")
	}
	if l := communities(); len(l) != 2 || l[0].ID != oldID || l[0].Name != "NewBoard" || l[0].DeletedAt == 0 {
		t.Fatalf("LIST_COMMUNITIES: %+v", l)
	}
	s.fails("couldnt_find_community", "PURGE_COMMUNITY", "community_name", "NewBoard") // only by its ID

	// BBS_SET_COMMUNITY mirrors a board header (texts in UTF-8).
	otherID, _ := st.Communities().Lookup("Other")
	s.replies(idOf(otherID), "BBS_SET_COMMUNITY", "community_name", "other",
		"text", "Title: 八卦板\nFlags: 16777216\nModerator: 4294967297 sysop\n")
	m := s.call("GET_COMMUNITY", "community_name", "Other")
	got, err := model.DecodeRFC822Community([]byte(m.Text("text")), nil)
	if m.Int("community_id") != otherID || err != nil || got.ID != otherID || got.Name != "Other" || got.Title != "八卦板" ||
		!got.NSFW || len(got.Moderators) != 1 || got.Moderators[0].PersonName != "sysop" {
		t.Fatalf("GET_COMMUNITY: %s %+v %v", m, got, err)
	}

	s.replies(idOf(oldID)+" posts=1 comments=0", "PURGE_COMMUNITY", "community_name", fmt.Sprintf("#%d", oldID))
	if l := communities(); len(l) != 1 {
		t.Fatalf("LIST_COMMUNITIES after purge: %+v", l)
	}
}

// The communities follow .BRD as BoF writes it: BBS_SYNC_BOARD mirrors the
// slot BoF wrote, and SyncBoards (when nest.svc starts) all of it, without
// rewriting what did not change.
func TestServerSyncBoards(t *testing.T) {
	tmpDir := t.TempDir()
	bbsHome := mkdir(t, filepath.Join(tmpDir, "bbshome"))
	st, err := storage.OpenEngine(storage.Config{
		Codec:       fhdr.Codec{},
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

	// What was written while nest.svc was down: mirrored when it starts.
	write(t, brd, append(record("Alpha", "first", 0), make([]byte, importer.BoardHeaderSize)...))
	s := serve(t, tmpDir, st, daemon.ServerConfig{BBSHome: bbsHome, SyncBoardsAtStart: true})
	defer s.srv.Stop()
	c, ok := st.Communities().GetByName("Alpha")
	if !ok || c.Title != "first" || c.BID != 1 {
		t.Fatalf("Alpha after start: %+v", c)
	}

	// Nothing changed: nothing is rewritten.
	updated := c.Updated
	time.Sleep(1100 * time.Millisecond)
	if _, err := s.srv.SyncBoards(); err != nil {
		t.Fatal(err)
	}
	if c, _ := st.Communities().GetByName("Alpha"); c.Updated != updated {
		t.Fatalf("an unchanged board was rewritten: updated %d -> %d", updated, c.Updated)
	}

	// The slot BoF tells of is mirrored, and that slot only.
	write(t, brd, append(record("Alpha", "changed", 0), record("Beta", "second", 0)...))
	s.replies(fmt.Sprintf("community_id=%d", c.ID), "BBS_SYNC_BOARD", "bbs_board_id", 1)
	if c, _ := st.Communities().GetByName("Alpha"); c.Title != "changed" {
		t.Fatalf("Alpha not mirrored by BBS_SYNC_BOARD: %+v", c)
	}
	if _, ok := st.Communities().GetByName("Beta"); ok {
		t.Fatalf("BBS_SYNC_BOARD mirrored another slot")
	}
	id := s.call("BBS_SYNC_BOARD", "bbs_board_id", 2).Int("community_id")
	if c, ok := st.Communities().GetByName("Beta"); !ok || c.BID != 2 || c.ID != id {
		t.Fatalf("Beta not mirrored: %+v, community_id %d", c, id)
	}
	s.replies("community_id=0", "BBS_SYNC_BOARD", "bbs_board_id", 9) // no slot
	s.fails("invalid_body_field", "BBS_SYNC_BOARD", "bbs_board_id", "x")
}

// BBS_CHECK_CROSSPOST tells mbbsd whether a crosspost may be made;
// BBS_CREATE_CROSSPOST records it with the original, exempt if asked or if the
// original is in an exempt board.
func TestServerCrosspostLimits(t *testing.T) {
	s := start(t, storage.Config{Codec: fhdr.Codec{}}, daemon.ServerConfig{
		Crosspost: storage.CrosspostLimits{Window: 86400, PersonMax: 1, PostMax: 2, ExemptBoards: []string{"Free"}},
	})
	for _, p := range []*model.Post{
		{Community: "Src", PostFile: "M.1.A.001", Title: "t", CreatorName: "op", Content: "x"},
		{Community: "Free", PostFile: "M.1.A.001", Title: "t", CreatorName: "op", Content: "x"},
		{Community: "A", PostFile: "M.2.A.001", Title: "t", CreatorName: "alice", Content: "x"},
	} {
		if _, err := s.st.CreatePost(p); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want, board, file, to, person string, kv ...any) {
		t.Helper()
		s.replies(want, "BBS_CHECK_CROSSPOST", of(board, file, append(kv, "to_community_name", to, "creator_name", person)...)...)
	}
	crosspost := func(want, board, file, to, toFile, person string) {
		t.Helper()
		s.replies(want, "BBS_CREATE_CROSSPOST", of(board, file, "to_community_name", to, "to_bbs_post_file", toFile,
			"creator_name", person, "published_at", time.Now().Unix())...)
	}
	check("", "Src", "M.1.A.001", "A", "alice")
	crosspost("id=1 count=1", "Src", "M.1.A.001", "A", "M.2.A.001", "alice")
	check("bbs_already_crossposted", "Src", "M.1.A.001", "A", "bob", "bbs_exempt", true)
	check("bbs_crosspost_back_to_origin", "A", "M.2.A.001", "Src", "bob")
	check("bbs_crosspost_person_limit: 1", "A", "M.2.A.001", "B", "alice")
	check("", "A", "M.2.A.001", "B", "alice", "bbs_exempt", true)
	// A crosspost of the copy is recorded with the original.
	crosspost("id=2 count=2", "A", "M.2.A.001", "B", "M.3.A.001", "bob")
	check("bbs_crosspost_post_limit: 2", "Src", "M.1.A.001", "C", "carol")
	check("couldnt_find_post: Src/M.9.A.009", "Src", "M.9.A.009", "C", "carol")
	// Originals in an exempt board are not limited, and not counted.
	crosspost("id=3 count=1", "Free", "M.1.A.001", "A", "M.4.A.001", "alice")
	check("", "Free", "M.1.A.001", "B", "alice")
	cps, _ := s.st.GetCrossposts("Free", "M.1.A.001")
	if len(cps) != 1 || !cps[0].BBSExempt {
		t.Fatalf("crosspost of an exempt board: %+v", cps)
	}
}

func TestServerSetPostContent(t *testing.T) {
	s := start(t, storage.Config{Codec: fhdr.Codec{}}, daemon.ServerConfig{})
	st, boardDir := s.st, s.boardDir("Test")
	const file = "M.1700000000.A.001"
	p, err := st.CreatePost(&model.Post{Community: "Test", PostFile: file, Title: "t",
		CreatorName: "author", Content: "old body\n", CreatedAt: 1700000000})
	if err != nil {
		t.Fatal(err)
	}
	rec := make([]byte, importer.FileHeaderSize)
	copy(rec, file)
	write(t, filepath.Join(boardDir, ".DIR"), rec)

	s.replies(fmt.Sprintf("updated_at=%d", p.Modified), "BBS_SET_POST_BODY", "post_id", p.ID, "body", "new body\n") // kept
	got, _ := st.GetPost(p.ID)
	if got.Content != "new body\n" {
		t.Errorf("content = %q", got.Content)
	}
	if revs, _ := st.ListPostHistory(p.ID); len(revs) != 0 {
		t.Errorf("%d revisions", len(revs))
	}

	modified := s.call("BBS_SET_POST_BODY", "post_id", p.ID, "touch", true, "body", "touched body\n").Int("updated_at")
	if modified <= p.Modified {
		t.Fatalf("touched: modified %d; want after %d", modified, p.Modified)
	}
	dir, _ := os.ReadFile(filepath.Join(boardDir, ".DIR"))
	if m := binary.LittleEndian.Uint32(dir[28:]); int64(m) != modified {
		t.Errorf(".DIR modified = %d; want %d", m, modified)
	}
	if rendered, _ := os.ReadFile(filepath.Join(boardDir, file)); !strings.Contains(string(rendered), "touched body") {
		t.Errorf("board file not rendered again: %q", rendered)
	}
	s.fails("bbs_invalid_encoding", "BBS_SET_POST_BODY", "post_id", p.ID, "body", "\xa4\x40")
}

// What nest.ctl remove-comments does: of a name registered again, only the
// comments of the account now are found; they go with the history kept.
func TestServerRemoveFoundComments(t *testing.T) {
	s := start(t, storage.Config{Codec: fhdr.Codec{}}, daemon.ServerConfig{Users: testUsers{"reborn": {9, 1600000000}}})
	p, err := s.st.CreatePost(&model.Post{Community: "Test", PostFile: "M.1700000000.A.001", Title: "t", CreatorName: "op", Content: "body\n", CreatedAt: 1700000000})
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []model.PersonID{model.PersonOf(5), model.PersonOf(9)} {
		if _, err := s.st.AddComment(&model.Comment{PostID: p.ID, CreatorName: "reborn", CreatorID: id, CreatedAt: int64(1700001000 + i*100000), Content: "spam"}); err != nil {
			t.Fatal(err)
		}
	}
	find := func(kv ...any) (floors []uint32) {
		for _, c := range list[protocol.Comment](s, "comment_id", "BBS_SEARCH_COMMENTS", append([]any{"creator_name", "reborn", "sort", "Old"}, kv...)...) {
			floors = append(floors, c.Floor)
		}
		return floors
	}
	if got := find(); !slices.Equal(got, []uint32{1, 2}) {
		t.Fatalf("by name: %v", got)
	}
	if got := find("bbs_current_creator", true); !slices.Equal(got, []uint32{2}) {
		t.Fatalf("of the account now: %v", got)
	}
	s.replies("removed=1", "BBS_REMOVE_COMMENTS", "post_id", p.ID, "bbs_floor", []string{"2"}, "person_name", "sysop", "reason", "ad")
	if got := find(); !slices.Equal(got, []uint32{1}) {
		t.Fatalf("after: %v", got)
	}
	if got := find("bbs_show_removed", true); !slices.Equal(got, []uint32{1, 2}) {
		t.Fatalf("with those removed: %v", got)
	}
}

func TestServerSearchPostsAndSQL(t *testing.T) {
	s := start(t, storage.Config{Codec: fhdr.Codec{}}, daemon.ServerConfig{})
	st := s.st
	const file = "M.1700000000.A.001"
	for i, author := range []string{"SomeOne", "other", "someone"} {
		if _, err := st.CreatePost(&model.Post{Community: "Test", PostFile: fmt.Sprintf("M.%d.A.001", 1700000000+i),
			Title: "t\tab", CreatorName: author, Content: "body\n", CreatedAt: int64(1700000000 + i)}); err != nil {
			t.Fatal(err)
		}
	}
	posts := list[protocol.Post](s, "post_id", "BBS_SEARCH_POSTS", "creator_name", "someone", "community_name", "Test", "sort", "Old", "bbs_since", 1700000000)
	if want := []protocol.Post{
		{ID: 1, Community: "Test", File: file, Creator: "SomeOne", PublishedAt: 1700000000, Name: "t\tab"},
		{ID: 3, Community: "Test", File: "M.1700000002.A.001", Creator: "someone", PublishedAt: 1700000002, Name: "t\tab"},
	}; !slices.Equal(posts, want) {
		t.Fatalf("BBS_SEARCH_POSTS = %+v, want %+v", posts, want)
	}
	s.fails("couldnt_find_community", "BBS_SEARCH_POSTS", "community_name", "Nope")

	m := s.call("QUERY_SQL", "limit", 10, "query", "SELECT creator_name, count(*) AS n FROM posts GROUP BY creator_name COLLATE NOCASE ORDER BY n DESC")
	if v := m.Texts("value"); m.Int("truncated") != 0 || !slices.Equal(m.Texts("column"), []string{"creator_name", "n"}) || len(v) != 4 || v[1] != "2" {
		t.Fatalf("QUERY_SQL = %s", m)
	}
	s.fails("", "QUERY_SQL", "limit", 10, "query", "UPDATE posts SET title = 'x'")

	p1, err := st.GetPostByCommunityFile("Test", file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddComment(&model.Comment{PostID: p1.ID, CreatorName: "SomeOne", CreatedAt: 1700001000, IP: "1.2.3.4", Content: "old\tmsg"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateComment(p1.ID, 1, "new msg", "SomeOne", 0); err != nil {
		t.Fatal(err)
	}
	comments := list[protocol.Comment](s, "comment_id", "BBS_SEARCH_COMMENTS", "q", "old", "bbs_since", 1700000000, "bbs_history", true)
	if len(comments) != 1 {
		t.Fatalf("BBS_SEARCH_COMMENTS = %+v", comments)
	}
	if c, want := comments[0], (protocol.Comment{ID: model.MakeCommentID(p1.ID, 1), PostID: p1.ID, Floor: 1, Creator: "SomeOne", IP: "1.2.3.4",
		PublishedAt: 1700001000, UpdatedAt: comments[0].UpdatedAt, Type: comments[0].Type, Content: "old\tmsg",
		Community: "Test", File: file, Revision: 1}); c != want {
		t.Fatalf("BBS_SEARCH_COMMENTS = %+v, want %+v", c, want)
	}
	s.fails("couldnt_find_community", "BBS_SEARCH_COMMENTS", "community_name", "Nope")
	s.replies("scanned=1 indexed=1", "BBS_REINDEX_COMMENTS", "since", 1700000000)
}

func TestServerRepair(t *testing.T) {
	s := start(t, storage.Config{Codec: fhdr.Codec{}}, daemon.ServerConfig{})
	st := s.st
	s.boardDir("Test")
	p, err := st.CreatePost(&model.Post{Community: "Test", PostFile: "M.1700000000.A.001", Title: "t",
		CreatorName: "author", Content: "a\x00b old\n", CreatedAt: 1700000000})
	if err != nil {
		t.Fatal(err)
	}
	// A filter replacing old with new (see textfix).
	script := filepath.Join(s.dir, "filter.py")
	write(t, script, []byte(`import sys, struct
i, o = sys.stdin.buffer, sys.stdout.buffer
while True:
    h = i.read(4)
    if len(h) < 4:
        break
    d = i.read(struct.unpack('>I', h)[0]).replace(b'old', b'new')
    o.write(b'\x01' + struct.pack('>I', len(d)) + d)
    o.flush()
`))
	repair := func(dry bool) string {
		t.Helper()
		return s.call("REPAIR", "strip_nul", true, "filter", "python3 "+script, "dry", dry).Text("text")
	}
	if text := repair(true); !strings.Contains(text, "fixed=1") {
		t.Fatalf("dry run = %q", text)
	}
	if got, _ := st.GetPost(p.ID); got.Content != "a\x00b old\n" {
		t.Fatalf("a dry run changed it: %q", got.Content)
	}
	if text := repair(false); !strings.HasPrefix(text, "posts=1 fixed=1") {
		t.Fatalf("REPAIR = %q", text)
	}
	got, _ := st.GetPost(p.ID)
	if got.Content != "ab new\n" || got.Modified != p.Modified {
		t.Errorf("content %q modified %d (was %d)", got.Content, got.Modified, p.Modified)
	}
	if revs, _ := st.ListPostHistory(p.ID); len(revs) != 0 {
		t.Errorf("%d revisions", len(revs))
	}
	s.fails("", "REPAIR") // nothing to do
}

// TestServerMarkdownPosts checks the body format of CREATE_POST and the
// edits: Markdown kept as the source, rendered into the board file, kept
// by edits that do not name it, and BBS_FETCH_POST giving the source.
func TestServerMarkdownPosts(t *testing.T) {
	s := start(t, storage.Config{Codec: svctext.UTF8{}}, daemon.ServerConfig{})
	const file = "M.1700000000.A.0MD"
	title, md := "md 😀", "# Title\n\n**hi** 😀\n"
	s.call("CREATE_POST", of("Test", file, "creator_name", "alice", "published_at", 1700000000, "name", title, "body", md, "bbs_body_format", "markdown")...)
	p, err := s.st.GetPostByCommunityFile("Test", file)
	if err != nil || p.BodyFormat != model.BodyFormatMarkdown || p.Content != md {
		t.Fatalf("created %+v %v", p, err)
	}
	board, _ := os.ReadFile(filepath.Join(s.home, "boards", "T", "Test", file))
	if !strings.HasPrefix(string(board), "作者: alice () 看板: Test\n標題: md 😀\n") || !strings.Contains(string(board), "\x1b[1mhi\x1b[m 😀") {
		t.Errorf("board file: %q", board)
	}
	s.fails("", "CREATE_POST", of("Test", "M.1700000001.A.0MD", "creator_name", "alice", "name", "t", "body", "b", "bbs_body_format", "html")...)

	// BBS_FETCH_POST gives the source to edit, and its format.
	target := filepath.Join(s.home, "tmp", "edit")
	if m := s.call("BBS_FETCH_POST", of("Test", file, "path", target)...); m.Text("bbs_body_format") != "markdown" {
		t.Fatalf("BBS_FETCH_POST: %s", m)
	}
	// In Big5, where the emoji is lost.
	if b, _ := os.ReadFile(target); big5uao.Decode(b) != "# Title\n\n**hi** ?\n" {
		t.Errorf("fetched %q", b)
	}

	md2 := "## Edited\n"
	for i, tc := range []struct {
		kv   []any
		want model.BodyFormat
	}{
		{of("Test", file), model.BodyFormatMarkdown}, // kept if not named
		{[]any{"post_id", p.ID, "bbs_body_format", "bbs"}, model.BodyFormatBBS},
		{of("Test", file, "bbs_body_format", "markdown"), model.BodyFormatMarkdown},
	} {
		m := s.call("EDIT_POST", append(tc.kv, "person_name", "alice", "name", title, "body", md2)...)
		if p, _ = s.st.GetPost(p.ID); m.Int("bbs_revision") != int64(i+1) || p.BodyFormat != tc.want ||
			tc.want == model.BodyFormatMarkdown && p.Content != md2 {
			t.Fatalf("EDIT_POST %v: %s, then %q %q", tc.kv, m, p.BodyFormat, p.Content)
		}
	}
	// Revisions for the BBS are rendered.
	rev := filepath.Join(s.home, "tmp", "rev")
	s.call("BBS_GET_POST_REVISION", of("Test", file, "bbs_revision", 1, "path", rev)...)
	if b, _ := os.ReadFile(rev); !strings.HasPrefix(big5uao.Decode(b), "作者: alice ()") || strings.Contains(string(b), "**hi**") {
		t.Errorf("revision file: %q", b)
	}
}

// TestServerRenderMarkdown checks BBS_RENDER_MARKDOWN: the mdansi rendering
// of the text sent, alone.
func TestServerRenderMarkdown(t *testing.T) {
	s := start(t, storage.Config{Codec: fhdr.Codec{}}, daemon.ServerConfig{})
	const cmd = "BBS_RENDER_MARKDOWN"
	md, long := "# Hi\n\n**中文** text", strings.Repeat("word ", 20)
	s.replies("content="+mdansi.Render(md), cmd, "body", md)
	s.replies("content="+mdansi.RenderWidth(long, 40), cmd, "body", long, "width", 40)
	s.fails("invalid_body_field", cmd)
	s.fails("bbs_invalid_encoding", cmd, "body", "\xa4\x40")
}
