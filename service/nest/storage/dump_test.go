// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package storage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/cockroachdb/pebble"

	"pttbbs/nest/model"
)

func TestDump(t *testing.T) {
	tmpDir := t.TempDir()
	e, err := OpenEngine(testEngineConfig(tmpDir))
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer e.Close()

	mk := func(board, file, title, body string) *model.Post {
		p, err := e.CreatePost(&model.Post{Community: board, PostFile: file, Title: title,
			CreatorName: "author", CreatedAt: 1727800000, Content: body})
		if err != nil {
			t.Fatalf("CreatePost: %v", err)
		}
		return p
	}
	a1 := mk("BoardA", "M.1727800000.A.001", "標題一", "first body")
	b1 := mk("BoardB", "M.1727800001.A.002", "other", "other board")
	a2 := mk("BoardA", "M.1727800002.A.003", "gone", "gone body")
	if _, err := e.AddComment(&model.Comment{PostID: a1.ID, CreatorName: "c1", Content: "推文", CreatedAt: 1727800001, IP: "10.0.0.1"}); err != nil {
		t.Fatalf("AddComment: %v", err)
	}
	if _, _, err := e.VotePost(a1.ID, "v1", 0, model.VoteUp, 1727800002, "10.0.0.2"); err != nil {
		t.Fatalf("VotePost: %v", err)
	}
	if _, err := e.DeletePost(a2.ID, "author", 0, ""); err != nil {
		t.Fatalf("DeletePost: %v", err)
	}
	// A post of a community communities.db does not know, with a bad title.
	orphan := *b1
	orphan.ID, orphan.CommunityID, orphan.Title = 99, 777, "bad\xa4"
	if err := e.postsDB.Set(model.EncodePostMetaKey(orphan.ID), model.EncodeRFC822PostMeta(&orphan), pebble.Sync); err != nil {
		t.Fatalf("Set orphan: %v", err)
	}
	backup := filepath.Join(tmpDir, "backup")
	if _, err := e.Backup(backup); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	dirs, err := ExpandVerifyDirs([]string{backup})
	if err != nil {
		t.Fatalf("ExpandVerifyDirs: %v", err)
	}

	dump := func(opts DumpOptions) ([]map[string]any, *DumpStats) {
		t.Helper()
		opts.Dirs, opts.CommunitiesDB = dirs, FindCommunitiesDB(dirs)
		var buf bytes.Buffer
		st, err := Dump(&buf, opts)
		if err != nil {
			t.Fatalf("Dump: %v", err)
		}
		t.Logf("dump %v:\n%s", opts.Communities, buf.String())
		var rows []map[string]any
		sc := bufio.NewScanner(&buf)
		for sc.Scan() {
			var m map[string]any
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				t.Fatalf("line %q: %v", sc.Text(), err)
			}
			rows = append(rows, m)
		}
		return rows, st
	}

	rows, st := dump(DumpOptions{})
	if st.Posts != 4 || st.UnknownCommunity != 1 || len(rows) != 4 {
		t.Fatalf("all: stats %+v, %d rows", st, len(rows))
	}
	byID := map[float64]map[string]any{}
	for _, r := range rows {
		byID[r["id"].(float64)] = r
	}
	p := byID[float64(a1.ID)]
	if p["type"] != "post" || p["community"] != "BoardA" || p["name"] != "標題一" || p["bbs_post_file"] != "M.1727800000.A.001" ||
		p["bbs_aid"] == "" || p["published"] != "2024-10-01T16:26:40Z" || p["upvotes"] != float64(1) || p["comments"] != float64(1) ||
		p["bbs_body_length"] != float64(len("first body")) || p["deleted"] != false {
		t.Errorf("post a1 = %v", p)
	}
	if _, ok := p["body"]; ok {
		t.Errorf("body without -body: %v", p)
	}
	if p := byID[float64(a2.ID)]; p["deleted"] != true {
		t.Errorf("deleted post = %v", p)
	}
	if p := byID[99]; p["community"] != "" || p["community_id"] != float64(777) || p["bbs_invalid_utf8"] != true || p["bbs_no_body"] != true {
		t.Errorf("orphan post = %v", p)
	}

	rows, st = dump(DumpOptions{Communities: []string{"boarda"}, Comments: true, Votes: true, Body: true})
	if st.Posts != 2 || st.Comments != 1 || st.Votes != 1 || len(rows) != 4 {
		t.Fatalf("BoardA: stats %+v, %d rows", st, len(rows))
	}
	if rows[0]["body"] != "first body" || rows[1]["type"] != "comment" || rows[2]["type"] != "vote" || rows[3]["id"] != float64(a2.ID) {
		t.Errorf("order or body: %v", rows)
	}
	if c := rows[1]; c["post_id"] != float64(a1.ID) || c["content"] != "推文" || c["bbs_floor"] != float64(1) || c["bbs_creator_name"] != "c1" || c["bbs_ip"] != nil {
		t.Errorf("comment = %v", c)
	}
	if v := rows[2]; v["score"] != float64(1) || v["bbs_person_name"] != "v1" || v["bbs_ip"] != nil {
		t.Errorf("vote = %v", v)
	}

	rows, _ = dump(DumpOptions{Communities: []string{"#777"}, Comments: true, IP: true})
	if len(rows) != 1 || rows[0]["id"] != float64(99) {
		t.Errorf("#777 = %v", rows)
	}
	rows, _ = dump(DumpOptions{Communities: []string{"BoardA"}, Comments: true, IP: true})
	if rows[1]["bbs_ip"] != "10.0.0.1" {
		t.Errorf("comment with -ip = %v", rows[1])
	}
	if _, err := Dump(&bytes.Buffer{}, DumpOptions{Dirs: dirs, CommunitiesDB: FindCommunitiesDB(dirs), Communities: []string{"NoSuch"}}); err == nil {
		t.Errorf("unknown community name: no error")
	}
}
