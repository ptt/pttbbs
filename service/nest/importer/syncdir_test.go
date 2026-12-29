// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof-site/big5uao"
	"bof-site/fhdr"
	"bof/lib/flags"
	"bof/service/nest/model"
	"bof/service/nest/storage"
)

func TestVotesAndCommentsClamp(t *testing.T) {
	if got := VotesFromCount(150); got != 150 {
		t.Errorf("VotesFromCount(150) = %d, want 150", got)
	}
	if got := VotesFromCount(-7); got != -7 {
		t.Errorf("VotesFromCount(-7) = %d, want -7", got)
	}
	if got := VotesFromCount(100000); got != math.MaxInt16 {
		t.Errorf("VotesFromCount(100000) = %d, want %d", got, math.MaxInt16)
	}
	if got := VotesFromCount(-100000); got != math.MinInt16 {
		t.Errorf("VotesFromCount(-100000) = %d, want %d", got, math.MinInt16)
	}
	if got := CommentsFromCount(70000); got != math.MaxUint16 {
		t.Errorf("CommentsFromCount(70000) = %d, want %d", got, math.MaxUint16)
	}
	if got := CommentsFromCount(-1); got != 0 {
		t.Errorf("CommentsFromCount(-1) = %d, want 0", got)
	}
}

func TestDeletedTitle(t *testing.T) {
	deleted := func(creatorName string, creatorID model.PersonID, byName string, byID model.PersonID, reason string, filemode int) model.Post {
		p := model.Post{CreatorName: creatorName, CreatorID: creatorID, Filemode: filemode}
		p.Deletion.Delete(creatorName, creatorID, byName, byID, reason, 0)
		return p
	}
	cases := []struct {
		name string
		post model.Post
		want string
	}{
		{"self", deleted("userA", 0, "userA", 0, "", 0), "(本文已被刪除) [userA]"},
		{"self by ID", deleted("userA", 7, "sysop", 7, "", 0), "(本文已被刪除) [userA]"},
		{"moderator", deleted("userA", 0, "bm", 0, "", 0), "(本文已被移除) <userA>"},
		{"other by ID", deleted("userA", 7, "userA", 8, "", 0), "(本文已被移除) <userA>"},
		{"no creator", deleted("", 0, "bm", 0, "", 0), "(本文已被移除)"},
		{"internal reason", deleted("userA", 0, "bm", 0, "del_range", 0), "(本文已被移除) <userA>"},
		{"moderator title", deleted("userA", 0, "bm", 0, "(已被bm移除) <userA>", 0), "(已被bm移除) <userA>"},
		{"old moderator title", deleted("userA", 0, "bm", 0, "(已被bm刪除) <userA>", 0), "(已被bm刪除) <userA>"},
	}
	for _, c := range cases {
		got := DeletedTitle(&c.post)
		if got != c.want {
			t.Errorf("%s: DeletedTitle = %q, want %q", c.name, got, c.want)
		}
		// What import-community recovers from the title gives it back.
		creator, by, reason := parseDeletedTitle(got)
		p := deleted(creator, 0, by, 0, reason, 0)
		if again := DeletedTitle(&p); again != got {
			t.Errorf("%s: title %q parsed to %+v, which gives %q", c.name, got, p, again)
		}
	}
}

func TestParseOldDeletedTitle(t *testing.T) {
	// Older mbbsd wrote "(本文已被刪除)" also for posts removed by others.
	for _, c := range []struct {
		title, author, by string
	}{
		{"(本文已被刪除) <userA>", "userA", safeDelOwner},
		{"(本文已被刪除) [userA]", "userA", "userA"},
	} {
		if author, by, reason := parseDeletedTitle(c.title); author != c.author || by != c.by || reason != "" {
			t.Errorf("parseDeletedTitle(%q) = %q, %q, %q, want %q, %q, \"\"", c.title, author, by, reason, c.author, c.by)
		}
	}
}

func TestMultiPacking(t *testing.T) {
	personID := model.MakePersonID(42, 1700000000)
	for _, c := range []struct {
		post model.Post
		want uint32
	}{
		{model.Post{Money: 1234}, 1234},
		{model.Post{Money: -1}, 0xffffffff},
		{model.Post{Filemode: flags.PostBBSPetition, Money: 5}, 0},
	} {
		if got := c.post.PackMulti(); got != c.want {
			t.Errorf("PackMulti of %+v = %#x, want %#x", c.post, got, c.want)
		}
	}
	if personID.Usernum() != 42 || personID.Firstlogin() != 1700000000 {
		t.Errorf("person ID %d: usernum %d, firstlogin %d", personID, personID.Usernum(), personID.Firstlogin())
	}
}

// fakeUsers is a model.UserResolver of a fixed set of accounts.
type fakeUsers map[string]struct {
	usernum    int
	firstlogin uint32
}

func (f fakeUsers) LookupUserid(userid string) (uint32, uint32, bool) {
	u, ok := f[userid]
	return uint32(u.usernum), u.firstlogin, ok
}

// The fake's person IDs are its old slots.
func (f fakeUsers) LookupPersonName(id uint32) (string, bool) {
	for name, u := range f {
		if uint32(u.usernum) == id {
			return name, true
		}
	}
	return "", false
}

func (f fakeUsers) PersonOfAccount(usernum int, firstlogin uint32) (uint32, bool) {
	for _, u := range f {
		if u.usernum == usernum && u.firstlogin == firstlogin {
			return uint32(usernum), true
		}
	}
	return 0, false
}

func (f fakeUsers) PersonAt(usernum int, t int64) (uint32, bool) {
	for _, u := range f {
		if u.usernum == usernum && int64(u.firstlogin) <= t {
			return uint32(usernum), true
		}
	}
	return 0, false
}

func TestResolveUID(t *testing.T) {
	users := fakeUsers{"userA": {1, 1600000000}, "reborn": {2, 1750000000}}
	if got := model.ResolvePersonID(users, "userA", 0, 1728000000); got != model.PersonOf(1) {
		t.Errorf("userA: %d", got)
	}
	// The account was created after the post: it is not the author.
	if got := model.ResolvePersonID(users, "reborn", 0, 1728000000); got != 0 {
		t.Errorf("reborn: %d, want 0", got)
	}
	if got := model.ResolvePersonID(users, "", 2, 1760000000); got != model.PersonOf(2) {
		t.Errorf("usernum 2: %d", got)
	}
	if got := model.ResolvePersonID(users, "gone", 0, 1728000000); got != 0 {
		t.Errorf("gone: %d, want 0", got)
	}
	if got := model.ResolvePersonID(nil, "userA", 0, 1728000000); got != 0 {
		t.Errorf("without resolver: %d, want 0", got)
	}
}

func TestImportBoardUnknownAuthorWritesZero(t *testing.T) {
	home := t.TempDir()
	bdir := filepath.Join(home, "boards", "T", "Test")
	if err := os.MkdirAll(bdir, 0755); err != nil {
		t.Fatal(err)
	}
	const ctime = 1728000000
	fixtures := []dirFixture{
		{
			filename: "M.1728000000.A.001", owner: "userA", title: "known",
			modified: ctime, content: "作者: userA (A) 看板: Test\n標題: known\n時間: Mon Oct  7 00:00:00 2024\n\nhello\n--\n推 gone: hi 10/07 00:01\n推 userA: yo 10/07 00:02\n",
		},
		{
			filename: "M.1728000001.A.002", owner: "reborn", title: "reused name",
			modified: ctime + 1, content: "作者: reborn (R) 看板: Test\n標題: reused name\n時間: Mon Oct  7 00:00:01 2024\n\nhello\n",
		},
		{
			filename: "M.1728000002.A.003", owner: "gone", title: "pruned user",
			modified: ctime + 2, content: "作者: gone (G) 看板: Test\n標題: pruned user\n時間: Mon Oct  7 00:00:02 2024\n\nhello\n",
		},
		{
			filename: "M.1728000003.A.004", owner: "Anonymous.", title: "anon",
			modified: ctime + 3, content: "作者: Anonymous. (anon) 看板: Test\n標題: anon\n時間: Mon Oct  7 00:00:03 2024\n\nhello\n",
		},
	}
	var dirBuf []byte
	for _, f := range fixtures {
		dirBuf = append(dirBuf, f.record()...)
		if err := os.WriteFile(filepath.Join(bdir, f.filename), big5uao.Encode(f.content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bdir, ".DIR"), dirBuf, 0644); err != nil {
		t.Fatal(err)
	}

	eng, err := storage.OpenEngine(storage.Config{
		Codec:    fhdr.Codec{},
		DataDir:  filepath.Join(home, "nest.db"),
		CacheDir: filepath.Join(home, "cache"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	users := fakeUsers{"userA": {1, 1600000000}, "reborn": {2, 1750000000}}
	if _, err := ImportBoard(eng, ImportBoardOptions{
		Board: "Test", BBSHome: home, IsBig5: true, Users: users,
	}); err != nil {
		t.Fatalf("ImportBoard: %v", err)
	}

	want := map[string]model.PersonID{
		"M.1728000000.A.001": model.PersonOf(1),
		"M.1728000001.A.002": 0,
		"M.1728000002.A.003": 0,
		"M.1728000003.A.004": 0,
	}
	for file, w := range want {
		p, err := eng.GetPostByCommunityFile("Test", file)
		if err != nil {
			t.Fatalf("GetPost %s: %v", file, err)
		}
		if p.CreatorID != w || p.CreatorID.IsOld() {
			t.Errorf("%s: CreatorID = %d, want %d", file, p.CreatorID, w)
		}
	}
	p1, _ := eng.GetPostByCommunityFile("Test", "M.1728000000.A.001")
	cs, err := eng.GetComments(p1.ID, 1, 10)
	if err != nil || len(cs) != 2 {
		t.Fatalf("GetComments: %v, len=%d", err, len(cs))
	}
	if cs[0].CreatorID != 0 || cs[1].CreatorID != model.PersonOf(1) {
		t.Errorf("comment CreatorIDs = [%d, %d], want [0, %d]", cs[0].CreatorID, cs[1].CreatorID, model.PersonOf(1))
	}
}

type dirFixture struct {
	filename string // as in .DIR
	owner    string
	title    string
	modified uint32
	upvote   int16
	downvote int16
	filemode uint16
	multi    uint32
	comments uint16
	content  string // empty: no article file
}

func (f dirFixture) record() []byte {
	rec := make([]byte, FileHeaderSize)
	copy(rec[fhdr.FilenameOff:], f.filename)
	binary.LittleEndian.PutUint16(rec[fhdr.DownvoteOff:], uint16(f.downvote))
	binary.LittleEndian.PutUint32(rec[fhdr.ModifiedOff:], f.modified)
	binary.LittleEndian.PutUint16(rec[fhdr.UpvoteOff:], uint16(f.upvote))
	copy(rec[fhdr.OwnerOff:], f.owner)
	orig, _ := IsSafeDeletedFilename(f.filename)
	copy(rec[fhdr.DateOff:], fhdrDate(stampTime(orig)))
	copy(rec[fhdr.TitleOff:], big5uao.Encode(f.title))
	binary.LittleEndian.PutUint32(rec[fhdr.MultiOff:], f.multi)
	binary.LittleEndian.PutUint16(rec[fhdr.FilemodeOff:], f.filemode)
	binary.LittleEndian.PutUint16(rec[fhdr.CommentsOff:], f.comments)
	return rec
}

func readDirRecords(t *testing.T, path string) [][]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var recs [][]byte
	for off := 0; off+FileHeaderSize <= len(data); off += FileHeaderSize {
		recs = append(recs, data[off:off+FileHeaderSize])
	}
	return recs
}

func recFilename(rec []byte) string {
	return cString(rec[fhdr.FilenameOff : fhdr.FilenameOff+fhdr.FilenameLen])
}

func TestSyncDir(t *testing.T) {
	tempDir := t.TempDir()
	boardDir := filepath.Join(tempDir, "boards", "SyncBoard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}

	sig := "--\n※ 發信站: 批踢踢實業坊\n"
	fixtures := []dirFixture{
		// 0: marked post with money
		{filename: "M.1728000001.A.001", owner: "userA", title: "[問卦] 第一篇", modified: 1728000100,
			filemode: 0x0002, multi: 50, upvote: 9,
			content: "本文一\n" + sig + "推 userB: 推 10/01 12:00\n推 userC: 推 10/01 12:01\n→ userD: 嗯 10/01 12:02\n"},
		// 1: deleted by its author in nest.svc after the import
		{filename: "M.1728000002.A.002", owner: "userB", title: "第二篇", modified: 1728000200,
			content: "本文二\n" + sig + "噓 userA: 噓 10/01 12:05\n"},
		// 2: already safe-deleted by a moderator in .DIR: not imported
		{filename: ".d1728000003.A.003", owner: "-", title: "(本文已被移除) <userC>", modified: 1728000300,
			upvote: -3, comments: 4},
		// 3: anonymous, in nest.svc but (later) not in .DIR
		{filename: "M.1728000004.A.004", owner: "Anonymous.", title: "第四篇", modified: 1728000400,
			filemode: 0, multi: 0,
			content: "本文四\n" + sig},
		// 4: not in nest.svc (no article file)
		{filename: "M.1728000005.A.005", owner: "userE", title: "第五篇", modified: 1728000500},
	}
	var dirBuf []byte
	for _, f := range fixtures {
		if f.content != "" {
			if err := os.WriteFile(filepath.Join(boardDir, f.filename), big5uao.Encode(f.content), 0644); err != nil {
				t.Fatal(err)
			}
		}
		dirBuf = append(dirBuf, f.record()...)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	if err := os.WriteFile(dirPath, dirBuf, 0644); err != nil {
		t.Fatal(err)
	}

	engineDir := filepath.Join(tempDir, "engine")
	engine, err := storage.OpenEngine(storage.Config{
		DataDir:      engineDir,
		CacheDir:     filepath.Join(engineDir, "cache"),
		FlushSeconds: 2,
		Codec:        fhdr.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	users := fakeUsers{
		"userA":    {1, 1600000000},
		"userB":    {2, 1600000000},
		"userC":    {3, 1600000000},
		"realuser": {7, 1700000000},
	}
	uidOf := func(id string) model.PersonID { return model.PersonOf(uint32(users[id].usernum)) }
	importStats, err := ImportBoard(engine, ImportBoardOptions{BBSHome: tempDir, Board: "SyncBoard", IsBig5: true, Users: users})
	if err != nil {
		t.Fatalf("ImportBoard failed: %v", err)
	}
	if importStats.PostsImported != 3 || importStats.DeletedImported != 0 {
		t.Fatalf("ImportBoard: %+v, want 3 posts imported, none deleted", importStats)
	}

	// Metadata from .DIR is imported.
	p1, err := engine.GetPostByCommunityFile("SyncBoard", "M.1728000001.A.001")
	if err != nil {
		t.Fatal(err)
	}
	if p1.Filemode != 0x0002 || p1.Money != 50 || p1.Modified != 1728000100 || p1.CreatorID != uidOf("userA") {
		t.Errorf("post 1: filemode=%#x money=%d modified=%d personID=%d", p1.Filemode, p1.Money, p1.Modified, p1.CreatorID)
	}
	cmts, err := engine.GetComments(p1.ID, 1, 10)
	if err != nil || len(cmts) != 3 || cmts[0].CreatorID != uidOf("userB") || cmts[2].CreatorID != 0 {
		t.Errorf("post 1 comments: %+v, %v (userD is unknown)", cmts, err)
	}
	if p3, err := engine.GetPostByCommunityFile("SyncBoard", "M.1728000003.A.003"); err == nil {
		t.Errorf("safe-deleted post 3 imported as %+v", p3)
	}
	p4, err := engine.GetPostByCommunityFile("SyncBoard", "M.1728000004.A.004")
	if err != nil {
		t.Fatal(err)
	}
	if p4.CreatorName != "Anonymous." || p4.CreatorID != 0 || p4.Money != 0 {
		t.Errorf("anonymous post 4: name=%q personID=%d money=%d", p4.CreatorName, p4.CreatorID, p4.Money)
	}

	// Changes after the import: .DIR loses post 4, post 2 is deleted by its
	// author, and post 1 gets a vote.
	original := readDirRecords(t, dirPath)
	withoutP4 := bytes.Join([][]byte{original[0], original[1], original[2], original[4]}, nil)
	if err := os.WriteFile(dirPath, withoutP4, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.DeletePostByCommunityFile("SyncBoard", "M.1728000002.A.002", "userB", uidOf("userB"), ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := engine.VotePost(p1.ID, "userE", 0, model.VoteDown, time.Now().Unix(), ""); err != nil {
		t.Fatal(err)
	}

	sync := func(opts SyncDirOptions) *SyncDirStats {
		t.Helper()
		opts.BBSHome, opts.Board, opts.IsBig5 = tempDir, "SyncBoard", true
		stats, err := SyncDir(engine, opts)
		if err != nil {
			t.Fatalf("SyncDir(%+v) failed: %v", opts, err)
		}
		return stats
	}

	// --only-scores
	if stats := sync(SyncDirOptions{DryRun: true}); stats.Records != 4 || stats.Matched != 2 || stats.Updated != 2 {
		t.Errorf("only-scores dry-run: %+v, want 4 records, 2 matched, 2 updated", stats)
	}
	if got := readDirRecords(t, dirPath); !bytes.Equal(bytes.Join(got, nil), withoutP4) {
		t.Fatal("dry-run modified .DIR")
	}
	sync(SyncDirOptions{})
	recs := readDirRecords(t, dirPath)
	// post 1: 2 up (userB, userC) and 1 down (userE); 3 comments.
	if up := int16(binary.LittleEndian.Uint16(recs[0][fhdr.UpvoteOff:])); up != 2 {
		t.Errorf("post 1 upvote = %d, want 2", up)
	}
	if down := int16(binary.LittleEndian.Uint16(recs[0][fhdr.DownvoteOff:])); down != 1 {
		t.Errorf("post 1 downvote = %d, want 1", down)
	}
	if c := binary.LittleEndian.Uint16(recs[0][fhdr.CommentsOff:]); c != 3 {
		t.Errorf("post 1 comments = %d, want 3", c)
	}
	if recFilename(recs[1]) != "M.1728000002.A.002" {
		t.Errorf("only-scores changed the file name of post 2 to %q", recFilename(recs[1]))
	}
	if stats := sync(SyncDirOptions{}); stats.Updated != 0 {
		t.Errorf("second only-scores updated %d records", stats.Updated)
	}

	// --full
	if err := engine.SetPostMeta("SyncBoard", "M.1728000001.A.001", 0x0012, 99); err != nil {
		t.Fatal(err)
	}
	if stats := sync(SyncDirOptions{Full: true}); stats.Updated != 2 {
		t.Errorf("full: %+v, want 2 updated (post 1 meta, post 2 deleted)", stats)
	}
	recs = readDirRecords(t, dirPath)
	if len(recs) != 4 {
		t.Fatalf("full changed the number of records to %d", len(recs))
	}
	if fm := binary.LittleEndian.Uint16(recs[0][fhdr.FilemodeOff:]); fm != 0x0012 {
		t.Errorf("post 1 filemode = %#x, want 0x12", fm)
	}
	if m := binary.LittleEndian.Uint32(recs[0][fhdr.MultiOff:]); m != 99 {
		t.Errorf("post 1 money = %d, want 99", m)
	}
	// Everything else of post 1 is as mbbsd wrote it.
	want0 := append([]byte(nil), original[0]...)
	copy(want0[fhdr.DownvoteOff:], recs[0][fhdr.DownvoteOff:fhdr.DownvoteOff+2])
	copy(want0[fhdr.UpvoteOff:], recs[0][fhdr.UpvoteOff:fhdr.UpvoteOff+2])
	copy(want0[fhdr.MultiOff:], recs[0][fhdr.MultiOff:fhdr.CommentsOff+2])
	if !bytes.Equal(recs[0], want0) {
		t.Errorf("post 1 record:\n got %q\nwant %q", recs[0], want0)
	}
	// Post 2 is rewritten the way mbbsd safe-deletes it.
	if fn, owner, title := recFilename(recs[1]), cString(recs[1][fhdr.OwnerOff:fhdr.OwnerOff+fhdr.OwnerLen]),
		big5uao.Decode([]byte(cString(recs[1][fhdr.TitleOff:fhdr.TitleOff+fhdr.TitleLen]))); fn != ".d1728000002.A.002" || owner != "-" || title != "(本文已被刪除) [userB]" {
		t.Errorf("deleted post 2: filename=%q owner=%q title=%q", fn, owner, title)
	}
	// The safe-deleted record, unknown to nest.svc, is kept unchanged.
	if !bytes.Equal(recs[2], original[2]) {
		t.Errorf("safe-deleted post 3:\n got %q\nwant %q", recs[2], original[2])
	}
	if !bytes.Equal(recs[3], original[4]) {
		t.Error("full changed the record of a post unknown to nest.svc")
	}
	if stats := sync(SyncDirOptions{Full: true}); stats.Updated != 0 {
		t.Errorf("second full updated %d records", stats.Updated)
	}
	// Petitions follow the board's limits: their multi (where old petitions
	// kept limits) is cleared.
	if err := engine.SetPostMeta("SyncBoard", "M.1728000001.A.001", flags.PostBBSPetition, 0); err != nil {
		t.Fatal(err)
	}
	sync(SyncDirOptions{Full: true})
	recs = readDirRecords(t, dirPath)
	if fm, m := binary.LittleEndian.Uint16(recs[0][fhdr.FilemodeOff:]), binary.LittleEndian.Uint32(recs[0][fhdr.MultiOff:]); fm != flags.PostBBSPetition || m != 0 {
		t.Errorf("petition post 1: filemode=%#x multi=%d, want %#x and 0", fm, m, flags.PostBBSPetition)
	}

	// --prune --add-missing
	if stats := sync(SyncDirOptions{Full: true, Prune: true, AddMissing: true, DryRun: true}); stats.Pruned != 2 || stats.Added != 1 || stats.AddedNoFile != 0 {
		t.Errorf("prune/add-missing dry-run: %+v, want 2 pruned, 1 added", stats)
	}
	if len(readDirRecords(t, dirPath)) != 4 {
		t.Fatal("dry-run changed .DIR")
	}
	sync(SyncDirOptions{Full: true, Prune: true, AddMissing: true})
	recs = readDirRecords(t, dirPath)
	var names []string
	for _, r := range recs {
		names = append(names, recFilename(r))
	}
	if len(names) != 3 || names[0] != "M.1728000001.A.001" || names[1] != "M.1728000004.A.004" || names[2] != "M.1728000005.A.005" {
		t.Errorf("after prune/add-missing: %v", names)
	}
	// Anonymous posts no longer store a person ID in .DIR multi.
	want4 := append([]byte(nil), original[3]...)
	binary.LittleEndian.PutUint32(want4[fhdr.MultiOff:], 0)
	if !bytes.Equal(recs[1], want4) {
		t.Errorf("added post 4:\n got %q\nwant %q", recs[1], want4)
	}
	baks, _ := filepath.Glob(dirPath + ".bak-*")
	if len(baks) != 1 {
		t.Errorf("backups: %v, want 1", baks)
	} else if bak := readDirRecords(t, baks[0]); len(bak) != 4 {
		t.Errorf("backup has %d records, want 4", len(bak))
	}
	if stats := sync(SyncDirOptions{Full: true, Prune: true, AddMissing: true}); stats.Updated+stats.Pruned+stats.Added != 0 {
		t.Errorf("second prune/add-missing: %+v", stats)
	}

	// --prune-missing drops post 5 (not in nest.svc, no file), but not a
	// tombstone without a file.
	tomb := dirFixture{filename: "M.1728000006.A.006", owner: "-", title: "(本文已被刪除) [userF]"}.record()
	withTomb := append(bytes.Join(readDirRecords(t, dirPath), nil), tomb...)
	if err := os.WriteFile(dirPath, withTomb, 0644); err != nil {
		t.Fatal(err)
	}
	if stats := sync(SyncDirOptions{PruneMissing: true, DryRun: true}); len(stats.PrunedMissing) != 1 || stats.PrunedMissing[0] != (PrunedRecord{"M.1728000005.A.005", "userE", "第五篇"}) {
		t.Errorf("prune-missing dry-run: %+v, want M.1728000005.A.005", stats)
	}
	if got := readDirRecords(t, dirPath); !bytes.Equal(bytes.Join(got, nil), withTomb) {
		t.Fatal("prune-missing dry-run modified .DIR")
	}
	sync(SyncDirOptions{PruneMissing: true})
	names = nil
	for _, r := range readDirRecords(t, dirPath) {
		names = append(names, recFilename(r))
	}
	if len(names) != 3 || names[0] != "M.1728000001.A.001" || names[1] != "M.1728000004.A.004" || names[2] != "M.1728000006.A.006" {
		t.Errorf("after prune-missing: %v", names)
	}
	if stats := sync(SyncDirOptions{PruneMissing: true}); len(stats.PrunedMissing) != 0 {
		t.Errorf("second prune-missing: %+v", stats)
	}

	// A missing .DIR is rebuilt from what nest.svc has.
	if err := os.Remove(dirPath); err != nil {
		t.Fatal(err)
	}
	if stats := sync(SyncDirOptions{Full: true, AddMissing: true}); stats.Added != 2 {
		t.Errorf("rebuild of a missing .DIR: %+v, want 2 added", stats)
	}
	names = nil
	for _, r := range readDirRecords(t, dirPath) {
		names = append(names, recFilename(r))
	}
	if len(names) != 2 || names[0] != "M.1728000001.A.001" || names[1] != "M.1728000004.A.004" {
		t.Errorf("rebuilt .DIR: %v", names)
	}
}

func TestSyncDirRebuild(t *testing.T) {
	tempDir := t.TempDir()
	boardDir := filepath.Join(tempDir, "boards", "R", "RebuildBoard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}
	engineDir := filepath.Join(tempDir, "engine")
	engine, err := storage.OpenEngine(storage.Config{
		BBSHome: tempDir, Files: BoardFiles(tempDir),
		DataDir:      engineDir,
		CacheDir:     filepath.Join(engineDir, "cache"),
		FlushSeconds: 1,
		Codec:        fhdr.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	create := func(file, title string) *model.Post {
		t.Helper()
		p, err := engine.CreatePost(&model.Post{Community: "RebuildBoard", PostFile: file, Title: title, CreatorName: "userA", Content: "本文 " + file + "\n"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Created out of the order of the times in their file names.
	p3 := create("M.1728000003.A.003", "第三篇")
	p1 := create("M.1728000001.A.001", "第一篇")
	p2 := create("M.1728000002.A.002", "第二篇")
	if _, err := engine.AddComment(&model.Comment{PostID: p1.ID, CreatorName: "userB", Content: "推推", CreatedAt: 1728000100}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.DeletePost(p2.ID, "userA", 0, ""); err != nil {
		t.Fatal(err)
	}
	// The article of post 1 is lost.
	if err := os.Remove(filepath.Join(boardDir, p1.PostFile)); err != nil {
		t.Fatal(err)
	}
	_ = p3

	// The old .DIR has a post nest.svc does not know (whose article is
	// lost, so it cannot be imported), a stale record and a safe-deleted
	// one (not imported either: its article is gone).
	dirPath := filepath.Join(boardDir, ".DIR")
	old := bytes.Join([][]byte{
		dirFixture{filename: "M.1728000009.A.009", owner: "ghost", title: "不明"}.record(),
		dirFixture{filename: "M.1728000003.A.003", owner: "userA", title: "舊標題"}.record(),
		dirFixture{filename: ".d1728000007.A.007", owner: "-", title: "(本文已被刪除)"}.record(),
	}, nil)
	if err := os.WriteFile(dirPath, old, 0644); err != nil {
		t.Fatal(err)
	}

	sync := func(opts SyncDirOptions) *SyncDirStats {
		t.Helper()
		opts.BBSHome, opts.Board, opts.IsBig5, opts.Rebuild = tempDir, "RebuildBoard", true, true
		stats, err := SyncDir(engine, opts)
		if err != nil {
			t.Fatalf("SyncDir(%+v) failed: %v", opts, err)
		}
		return stats
	}
	names := func() []string {
		var names []string
		for _, r := range readDirRecords(t, dirPath) {
			names = append(names, recFilename(r))
		}
		return names
	}

	// A dry run imports nothing and keeps the unknown records.
	if stats := sync(SyncDirOptions{DryRun: true}); stats.Records != 3 || stats.Matched != 1 || stats.Pruned != 0 ||
		stats.Kept != 2 || stats.Updated != 5 || stats.Added != 2 || stats.Rendered != 1 {
		t.Errorf("rebuild dry-run: %+v", stats)
	}
	if got := readDirRecords(t, dirPath); !bytes.Equal(bytes.Join(got, nil), old) {
		t.Fatal("dry-run modified .DIR")
	}
	if _, err := os.Stat(filepath.Join(boardDir, p1.PostFile)); err == nil {
		t.Fatal("dry-run rendered an article")
	}

	// Rebuild never drops a record of a post that nest.svc does not have:
	// it imports it, or keeps the record as it is.
	if stats := sync(SyncDirOptions{}); stats.Updated != 5 || stats.Rendered != 1 || stats.AddedNoFile != 0 ||
		stats.Imported != 0 || stats.Kept != 2 || stats.Pruned != 0 {
		t.Errorf("rebuild: %+v", stats)
	}
	if got := names(); len(got) != 5 || got[0] != "M.1728000001.A.001" || got[1] != ".d1728000002.A.002" || got[2] != "M.1728000003.A.003" ||
		got[3] != ".d1728000007.A.007" || got[4] != "M.1728000009.A.009" {
		t.Errorf("rebuilt .DIR: %v", got)
	}
	if p, err := engine.GetPostByCommunityFile("RebuildBoard", "M.1728000007.A.007"); err == nil {
		t.Errorf("safe-deleted record imported as %+v", p)
	}
	if got := readDirRecords(t, dirPath)[4]; !bytes.Equal(got, old[:FileHeaderSize]) {
		t.Errorf("unknown record not kept as it was")
	}
	recs := readDirRecords(t, dirPath)
	if title := big5uao.Decode([]byte(cString(recs[2][fhdr.TitleOff : fhdr.TitleOff+fhdr.TitleLen]))); title != "第三篇" {
		t.Errorf("post 3 title = %q, want the one in nest.svc", title)
	}
	if c := binary.LittleEndian.Uint16(recs[0][fhdr.CommentsOff:]); c != 1 {
		t.Errorf("post 1 comments = %d, want 1", c)
	}
	article, err := os.ReadFile(filepath.Join(boardDir, p1.PostFile))
	if err != nil || !strings.Contains(big5uao.Decode(article), "推推") {
		t.Errorf("rendered article of post 1: %q, %v", big5uao.Decode(article), err)
	}
	if baks, _ := filepath.Glob(dirPath + ".bak-*"); len(baks) != 1 {
		t.Errorf("backups: %v, want 1", baks)
	}

	// --rebuild --prune drops the deleted posts.
	if stats := sync(SyncDirOptions{Prune: true}); stats.Updated != 3 || stats.Rendered != 0 || stats.Kept != 1 {
		t.Errorf("rebuild with prune: %+v", stats)
	}
	if got := names(); len(got) != 3 || got[0] != "M.1728000001.A.001" || got[1] != "M.1728000003.A.003" || got[2] != "M.1728000009.A.009" {
		t.Errorf("rebuilt .DIR with prune: %v", got)
	}

	// --rebuild --prune-missing drops the record nest.svc cannot import.
	before := readDirRecords(t, dirPath)
	if stats := sync(SyncDirOptions{PruneMissing: true, DryRun: true}); stats.Kept != 0 ||
		len(stats.PrunedMissing) != 1 || stats.PrunedMissing[0] != (PrunedRecord{"M.1728000009.A.009", "ghost", "不明"}) {
		t.Errorf("rebuild prune-missing dry-run: %+v", stats)
	}
	if got := readDirRecords(t, dirPath); !bytes.Equal(bytes.Join(got, nil), bytes.Join(before, nil)) {
		t.Fatal("rebuild prune-missing dry-run modified .DIR")
	}
	if stats := sync(SyncDirOptions{Prune: true, PruneMissing: true}); stats.Kept != 0 || len(stats.PrunedMissing) != 1 {
		t.Errorf("rebuild prune-missing: %+v", stats)
	}
	if got := names(); len(got) != 2 || got[0] != "M.1728000001.A.001" || got[1] != "M.1728000003.A.003" {
		t.Errorf("rebuilt .DIR with prune-missing: %v", got)
	}

	// A missing .DIR is rebuilt too.
	if err := os.Remove(dirPath); err != nil {
		t.Fatal(err)
	}
	if stats := sync(SyncDirOptions{}); stats.Records != 0 || stats.Updated != 3 {
		t.Errorf("rebuild of a missing .DIR: %+v", stats)
	}

	// A board nest.svc has no community for is left alone.
	otherDir := filepath.Join(tempDir, "boards", "U", "Unknown")
	if err := os.MkdirAll(otherDir, 0755); err != nil {
		t.Fatal(err)
	}
	otherDIR := dirFixture{filename: "M.1728000001.A.001", owner: "userA", title: "舊文"}.record()
	if err := os.WriteFile(filepath.Join(otherDir, ".DIR"), otherDIR, 0644); err != nil {
		t.Fatal(err)
	}
	for _, opts := range []SyncDirOptions{{Rebuild: true}, {Full: true, Prune: true, AddMissing: true}, {}} {
		opts.BBSHome, opts.Board, opts.IsBig5 = tempDir, "Unknown", true
		if _, err := SyncDir(engine, opts); !errors.Is(err, ErrUnknownCommunity) {
			t.Errorf("SyncDir(%+v) of an unknown board: err = %v, want ErrUnknownCommunity", opts, err)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(otherDir, ".DIR")); !bytes.Equal(got, otherDIR) {
		t.Errorf("SyncDir changed the .DIR of an unknown board")
	}
}

func TestTouchDirRecord(t *testing.T) {
	home := t.TempDir()
	boardDir := filepath.Join(home, "boards", "Touch")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	a := dirFixture{filename: "M.1728000001.A.001", owner: "a", title: "a", modified: 100, multi: 5}
	b := dirFixture{filename: "M.1728000002.A.002", owner: "b", title: "b", modified: 200}
	if err := os.WriteFile(dirPath, append(a.record(), b.record()...), 0644); err != nil {
		t.Fatal(err)
	}
	if err := TouchDirRecord(home, "Touch", b.filename, 1728009999); err != nil {
		t.Fatal(err)
	}
	recs := readDirRecords(t, dirPath)
	if !bytes.Equal(recs[0], a.record()) {
		t.Errorf("other record changed")
	}
	want := b.record()
	binary.LittleEndian.PutUint32(want[fhdr.ModifiedOff:], 1728009999)
	if !bytes.Equal(recs[1], want) {
		t.Errorf("record = %x; want %x", recs[1], want)
	}
	if err := TouchDirRecord(home, "Touch", "M.1.A.000", 1); err == nil {
		t.Errorf("no error for a post not in .DIR")
	}
}

func TestSyncDirPruneMissingAllPost(t *testing.T) {
	tempDir := t.TempDir()
	for _, b := range []string{"A/ALLPOST", "O/Orig"} {
		if err := os.MkdirAll(filepath.Join(tempDir, "boards", b), 0755); err != nil {
			t.Fatal(err)
		}
	}
	engineDir := filepath.Join(tempDir, "engine")
	engine, err := storage.OpenEngine(storage.Config{
		BBSHome: tempDir, Files: BoardFiles(tempDir),
		DataDir:      engineDir,
		CacheDir:     filepath.Join(engineDir, "cache"),
		FlushSeconds: 1,
		Codec:        fhdr.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	for _, p := range []*model.Post{
		{Community: "Orig", PostFile: "M.1728000020.A.020", Title: "原文", CreatorName: "userA", Content: "本文\n"},
		{Community: "ALLPOST", PostFile: "M.1728000030.A.030", Title: "自己的 (Other)", CreatorName: "userA", Content: "本文\n"},
	} {
		if _, err := engine.CreatePost(p); err != nil {
			t.Fatal(err)
		}
	}
	allDir := filepath.Join(tempDir, "boards", "A", "ALLPOST")
	if err := os.WriteFile(filepath.Join(tempDir, "boards", "O", "Orig", ".DIR"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	// Live ALLPOST: records without files of their own.
	dirPath := filepath.Join(allDir, ".DIR")
	if err := os.WriteFile(dirPath, bytes.Join([][]byte{
		dirFixture{filename: "M.1728000020.A.020", owner: "userA", title: "原文 (Orig)"}.record(),
		dirFixture{filename: "M.1728000021.A.021", owner: "userB", title: "刪了 (Orig)"}.record(),
		dirFixture{filename: "M.1728000030.A.030", owner: "userA", title: "自己的 (Other)"}.record(),
	}, nil), 0644); err != nil {
		t.Fatal(err)
	}
	sync := func(opts SyncDirOptions) *SyncDirStats {
		t.Helper()
		opts.BBSHome, opts.Board, opts.IsBig5 = tempDir, "ALLPOST", true
		stats, err := SyncDir(engine, opts)
		if err != nil {
			t.Fatalf("SyncDir(%+v) failed: %v", opts, err)
		}
		return stats
	}
	// Without AllPost, every record without a file goes.
	if stats := sync(SyncDirOptions{PruneMissing: true, DryRun: true}); len(stats.PrunedMissing) != 2 {
		t.Errorf("prune-missing without AllPost: %+v, want 2", stats.PrunedMissing)
	}
	// With it, only the one whose post is gone from its board.
	if stats := sync(SyncDirOptions{PruneMissing: true, AllPost: "ALLPOST", DryRun: true}); len(stats.PrunedMissing) != 1 ||
		stats.PrunedMissing[0].File != "M.1728000021.A.021" {
		t.Errorf("prune-missing of ALLPOST: %+v", stats.PrunedMissing)
	}
	if stats := sync(SyncDirOptions{Rebuild: true, PruneMissing: true, AllPost: "ALLPOST", DryRun: true}); len(stats.PrunedMissing) != 1 ||
		stats.Kept != 1 {
		t.Errorf("rebuild prune-missing of ALLPOST: %+v", stats)
	}
}

func TestSyncDirPruneMissingLocked(t *testing.T) {
	tempDir := t.TempDir()
	boardDir := filepath.Join(tempDir, "boards", "L", "LockBoard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}
	engineDir := filepath.Join(tempDir, "engine")
	engine, err := storage.OpenEngine(storage.Config{
		BBSHome: tempDir, Files: BoardFiles(tempDir),
		DataDir:      engineDir,
		CacheDir:     filepath.Join(engineDir, "cache"),
		FlushSeconds: 1,
		Codec:        fhdr.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if _, err := engine.CreatePost(&model.Post{Community: "LockBoard", PostFile: "M.1728000050.A.050", Title: "在", CreatorName: "userA", Content: "本文\n"}); err != nil {
		t.Fatal(err)
	}
	// Hidden posts unknown to nest.svc: one with its file, one without.
	if err := os.WriteFile(filepath.Join(boardDir, "M.1728000040.A.040"), []byte("locked\n"), 0644); err != nil {
		t.Fatal(err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	if err := os.WriteFile(dirPath, bytes.Join([][]byte{
		dirFixture{filename: "M.1728000040.A.040", owner: "userA", title: "鎖住", filemode: flags.PostHidden}.record(),
		dirFixture{filename: "M.1728000041.A.041", owner: "userB", title: "鎖住沒檔", filemode: flags.PostHidden}.record(),
		dirFixture{filename: "M.1728000050.A.050", owner: "userA", title: "在"}.record(),
	}, nil), 0644); err != nil {
		t.Fatal(err)
	}
	stats, err := SyncDir(engine, SyncDirOptions{BBSHome: tempDir, Board: "LockBoard", IsBig5: true, PruneMissing: true, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(stats.PrunedMissing) != 1 || stats.PrunedMissing[0] != (PrunedRecord{"M.1728000041.A.041", "userB", "鎖住沒檔"}) {
		t.Errorf("prune-missing of locked posts: %+v", stats.PrunedMissing)
	}
}

func TestCrosspostOrigin(t *testing.T) {
	for title, want := range map[string]string{
		"[問卦] 標題 (Gossiping)": "Gossiping",
		"沒有看板":                "",
		"空的 ()":               "",
		"路徑 (../x)":           "",
	} {
		if got := crosspostOrigin(title); got != want {
			t.Errorf("crosspostOrigin(%q) = %q, want %q", title, got, want)
		}
	}
}

// Full writes each record made from the post alone: bytes nest.svc does not
// know (reserved, pad2, after a NUL) are not kept.
func TestSyncDirFreshRecord(t *testing.T) {
	tempDir := t.TempDir()
	boardDir := filepath.Join(tempDir, "boards", "Fresh")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}
	const file = "M.1728000001.A.001"
	f := dirFixture{filename: file, owner: "userA", title: "標題", modified: 1728000100,
		filemode: flags.PostBBSMarked, multi: 5, content: "本文\n--\n"}
	if err := os.WriteFile(filepath.Join(boardDir, file), big5uao.Encode(f.content), 0644); err != nil {
		t.Fatal(err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	if err := os.WriteFile(dirPath, f.record(), 0644); err != nil {
		t.Fatal(err)
	}
	engine := openImportEngine(t, tempDir)
	if _, err := ImportBoard(engine, ImportBoardOptions{BBSHome: tempDir, Board: "Fresh", IsBig5: true}); err != nil {
		t.Fatal(err)
	}
	p, err := engine.GetPostByCommunityFile("Fresh", file)
	if err != nil {
		t.Fatal(err)
	}

	rec := f.record()
	rec[fhdr.FilenameLen] = 'x'                   // reserved
	rec[fhdr.TitleOff+fhdr.TitleLen] = 'y'        // pad2
	rec[fhdr.TitleOff+fhdr.TitleLen-2] = 'z'      // after the NUL of the title
	copy(rec[fhdr.OwnerOff+len(f.owner)+1:], "w") // after the NUL of the owner
	if err := os.WriteFile(dirPath, rec, 0644); err != nil {
		t.Fatal(err)
	}
	stats, err := SyncDir(engine, SyncDirOptions{BBSHome: tempDir, Board: "Fresh", IsBig5: true, Full: true})
	if err != nil || stats.Updated != 1 {
		t.Fatalf("full: %+v, %v; want 1 updated", stats, err)
	}
	got := readDirRecords(t, dirPath)
	if want := newRecord(p, Codec(true)); len(got) != 1 || !bytes.Equal(got[0], want) {
		t.Fatalf("record:\n got %q\nwant %q", got, want)
	}
	if !bytes.Equal(got[0], f.record()) {
		t.Errorf("record differs from what mbbsd writes:\n got %q\nwant %q", got[0], f.record())
	}
}
