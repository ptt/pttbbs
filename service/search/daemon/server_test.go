// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com> and Kuang-che Wu
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package daemon

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"pttbbs/bbs"
)

func queryBinaryClient(t *testing.T, socketPath string, bid int32, direct string, preds [][]byte, offset, limit int32) ([]int32, int32) {
	t.Helper()
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("failed to dial %s: %v", socketPath, err)
	}
	defer conn.Close()

	var hdr binaryReqHeaderV1
	hdr.Magic = SearchSvcMagic
	hdr.Bid = bid
	hdr.Offset = offset
	hdr.Limit = limit
	hdr.NumPreds = int32(len(preds))
	copy(hdr.Direct[:], direct)

	var reqBuf bytes.Buffer
	if err := binary.Write(&reqBuf, binary.LittleEndian, &hdr); err != nil {
		t.Fatalf("write hdr: %v", err)
	}
	for _, p := range preds {
		reqBuf.Write(p)
	}

	if _, err := conn.Write(reqBuf.Bytes()); err != nil {
		t.Fatalf("conn write: %v", err)
	}

	var respHdr binaryRespHeader
	if err := binary.Read(conn, binary.LittleEndian, &respHdr); err != nil {
		t.Fatalf("read resp hdr: %v", err)
	}
	if respHdr.Status != 0 {
		t.Fatalf("expected status 0, got %d", respHdr.Status)
	}

	indices := make([]int32, respHdr.Count)
	if respHdr.Count > 0 {
		if err := binary.Read(conn, binary.LittleEndian, &indices); err != nil && err != io.EOF {
			t.Fatalf("read indices: %v", err)
		}
	}
	return indices, respHdr.Total
}

func queryAIDClient(t *testing.T, socketPath string, bid int32, direct string, aidu uint64, requiredMode int32) int32 {
	t.Helper()
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("failed to dial %s: %v", socketPath, err)
	}
	defer conn.Close()

	var req binaryAIDReqHeaderV1
	req.Magic = SearchAIDMagic
	req.Bid = bid
	req.AIDU = aidu
	req.RequiredMode = requiredMode
	copy(req.Direct[:], direct)

	if err := binary.Write(conn, binary.LittleEndian, &req); err != nil {
		t.Fatalf("write aid req: %v", err)
	}

	var resp binaryAIDResp
	if err := binary.Read(conn, binary.LittleEndian, &resp); err != nil {
		t.Fatalf("read aid resp: %v", err)
	}
	if resp.Status != 0 {
		t.Fatalf("expected aid status 0, got %d", resp.Status)
	}
	return resp.FoundIdx
}

func sendControlClient(t *testing.T, socketPath string, req ControlRequest) ControlResponse {
	t.Helper()
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("failed to dial %s: %v", socketPath, err)
	}
	defer conn.Close()

	if err := json.NewEncoder(conn).Encode(req); err != nil {
		t.Fatalf("encode control req: %v", err)
	}
	var resp ControlResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		t.Fatalf("decode control resp: %v", err)
	}
	return resp
}

func TestSearchServiceEndToEnd(t *testing.T) {
	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "run", "search.svc.sock")
	boardDir := filepath.Join(tmpDir, "boards", "T", "TestBoard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatalf("mkdir boardDir: %v", err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")

	// Populate 6 records in .DIR (1-based recno 1..6)
	records := []struct {
		fn    string
		owner string
		title string
		mode  int
		score int
		money int
	}{
		{"M.1700000001.A.001", "alice", "[閒聊] 地震警報", 0, 10, 100},
		{"M.1700000002.A.002", "bob", "[新聞] 天氣預報", FILE_MARKED, 5, 50},
		{"M.1700000003.A.003", "alice", "Re: [閒聊] 地震警報", FILE_MARKED, 99, 500},
		{"M.1700000004.A.004", "-", "(本文已被刪除) [david]", 0, 50, 100},
		{"M.1700000005.A.005", "charlie", "[爆卦] 又有地震", 0, 25, 200},
		{"M.1700000006.A.006", "alice", "[問題] 測試置底", FILE_BOTTOM | FILE_MARKED, 30, 300},
	}
	for _, r := range records {
		if err := AppendTestFileheader(dirPath, r.fn, r.owner, r.title, r.mode, r.score, r.money); err != nil {
			t.Fatalf("append record: %v", err)
		}
	}

	shm, _ := bbs.AttachSHM() // Optional in tests.
	svc := newService(tmpDir, socketPath, shm)
	go func() {
		_ = svc.Start()
	}()
	defer svc.Stop()

	// Wait for socket to become ready
	for i := 0; i < 50; i++ {
		if IsSocketOccupied(socketPath) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 1. Keyword search for "地震" (should match recno 1, 3, 5; recno 4 title is "(本文已被刪除)")
	predKw := MakePredBytes(RS_KEYWORD, "地震", 0, 0)
	relDir := filepath.Join("boards", "T", "TestBoard", ".DIR")
	indices, total := queryBinaryClient(t, socketPath, 1, relDir, [][]byte{predKw}, 0, 100)
	expectedKw := []int32{1, 3, 5}
	if total != 3 || !reflect.DeepEqual(indices, expectedKw) {
		t.Fatalf("Keyword search mismatch: got total=%d indices=%v, want %v", total, indices, expectedKw)
	}

	// 2. Repeat identical search -> verify cache hit
	indices2, total2 := queryBinaryClient(t, socketPath, 1, relDir, [][]byte{predKw}, 0, 100)
	if total2 != 3 || !reflect.DeepEqual(indices2, expectedKw) {
		t.Fatalf("Cached keyword search mismatch: got %v", indices2)
	}
	if svc.hits.Load() != 1 || svc.misses.Load() != 1 {
		t.Fatalf("Expected hits=1 misses=1, got hits=%d misses=%d", svc.hits.Load(), svc.misses.Load())
	}

	// 2b. Keyword search for "本文已被刪除" should match the deleted article corpse (recno 4)
	predDel := MakePredBytes(RS_KEYWORD, "本文已被刪除", 0, 0)
	delIndices, delTotal := queryBinaryClient(t, socketPath, 1, relDir, [][]byte{predDel}, 0, 100)
	if delTotal != 1 || !reflect.DeepEqual(delIndices, []int32{4}) {
		t.Fatalf("Search for 本文已被刪除 failed: got total=%d indices=%v, want [4]", delTotal, delIndices)
	}

	// 2c. Keyword search for deleted author "david" should match recno 4 because title is "(本文已被刪除) [david]"
	predDavid := MakePredBytes(RS_KEYWORD, "david", 0, 0)
	davidIndices, davidTotal := queryBinaryClient(t, socketPath, 1, relDir, [][]byte{predDavid}, 0, 100)
	if davidTotal != 1 || !reflect.DeepEqual(davidIndices, []int32{4}) {
		t.Fatalf("Search for deleted author in title failed: got total=%d indices=%v, want [4]", davidTotal, davidIndices)
	}

	// 3. Windowed pagination (offset=1, limit=1 -> should return [3], total=3)
	winIndices, winTotal := queryBinaryClient(t, socketPath, 1, relDir, [][]byte{predKw}, 1, 1)
	if winTotal != 3 || !reflect.DeepEqual(winIndices, []int32{3}) {
		t.Fatalf("Window query mismatch: total=%d indices=%v", winTotal, winIndices)
	}

	// 4. Chained predicate search: [RS_KEYWORD("地震"), RS_AUTHOR("alice")]
	predAuthor := MakePredBytes(RS_AUTHOR, "alice", 0, 0)
	chainedIndices, chainedTotal := queryBinaryClient(t, socketPath, 1, relDir, [][]byte{predKw, predAuthor}, 0, 100)
	expectedChained := []int32{1, 3}
	if chainedTotal != 2 || !reflect.DeepEqual(chainedIndices, expectedChained) {
		t.Fatalf("Chained search mismatch: got total=%d indices=%v, want %v", chainedTotal, chainedIndices, expectedChained)
	}
	if svc.chainedHits.Load() != 1 {
		t.Fatalf("Expected chainedHits=1, got %d", svc.chainedHits.Load())
	}

	// 5. Append a new matching record (recno 7) to .DIR and verify incremental tail scan!
	if err := AppendTestFileheader(dirPath, "M.1700000007.A.007", "david", "[情報] 最新地震速報", 0, 80, 100); err != nil {
		t.Fatalf("append rec 7: %v", err)
	}
	incIndices, incTotal := queryBinaryClient(t, socketPath, 1, relDir, [][]byte{predKw}, 0, 100)
	expectedInc := []int32{1, 3, 5, 7}
	if incTotal != 4 || !reflect.DeepEqual(incIndices, expectedInc) {
		t.Fatalf("Incremental tail scan mismatch: got total=%d indices=%v, want %v", incTotal, incIndices, expectedInc)
	}
	// Incremental reuse requires SHM (SRexpire) to detect in-place edits.
	if wantInc := int64(0); SHMReady() {
		wantInc = 1
		if svc.incrementalUpdates.Load() != wantInc {
			t.Fatalf("Expected incrementalUpdates=%d, got %d", wantInc, svc.incrementalUpdates.Load())
		}
	} else if svc.incrementalUpdates.Load() != wantInc {
		t.Fatalf("Expected incrementalUpdates=1, got %d", svc.incrementalUpdates.Load())
	}

	// 6. AID Lookup Cache: positive lookup (M.1700000005.A.005 -> recno 5)
	aidu5 := (uint64(1700000005) << 12) | 0x005
	if idx := queryAIDClient(t, socketPath, 1, relDir, aidu5, 0); idx != 5 {
		t.Fatalf("Expected AID lookup idx=5, got %d", idx)
	}
	if idx := queryAIDClient(t, socketPath, 1, relDir, aidu5, 0); idx != 5 {
		t.Fatalf("Expected cached AID lookup idx=5, got %d", idx)
	}
	if svc.aidHits.Load() != 1 {
		t.Fatalf("Expected aidHits=1, got %d", svc.aidHits.Load())
	}

	// 7. AID Negative Cache: non-existent AID (M.1799999999.A.FFF -> 0)
	aiduMissing := (uint64(1799999999) << 12) | 0xFFF
	if idx := queryAIDClient(t, socketPath, 1, relDir, aiduMissing, 0); idx != 0 {
		t.Fatalf("Expected missing AID idx=0, got %d", idx)
	}
	// Second lookup should hit Negative Cache without re-scanning .DIR!
	if idx := queryAIDClient(t, socketPath, 1, relDir, aiduMissing, 0); idx != 0 {
		t.Fatalf("Expected negative-cached AID idx=0, got %d", idx)
	}
	if svc.aidNegativeHits.Load() != 1 {
		t.Fatalf("Expected aidNegativeHits=1, got %d", svc.aidNegativeHits.Load())
	}

	// 8. Binary Invalidation (SINV): mbbsd notifies search.svc that cached indices for relDir are stale
	invalConn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial for inval: %v", err)
	}
	var invalReq binaryInvalReqHeader
	invalReq.Magic = SearchInvalMagic
	invalReq.Bid = 1
	copy(invalReq.Direct[:], relDir)
	if err := binary.Write(invalConn, binary.LittleEndian, &invalReq); err != nil {
		t.Fatalf("write invalReq: %v", err)
	}
	var invalStatus int32
	if err := binary.Read(invalConn, binary.LittleEndian, &invalStatus); err != nil || invalStatus != 0 {
		t.Fatalf("read invalStatus: err=%v status=%d", err, invalStatus)
	}
	invalConn.Close()
	if svc.invalidations.Load() != 1 {
		t.Fatalf("Expected invalidations=1, got %d", svc.invalidations.Load())
	}

	// 9. Control API: status, stats and flush
	statusResp := sendControlClient(t, socketPath, ControlRequest{Action: "status"})
	if statusResp.Status != "ok" {
		t.Fatalf("status failed: %+v", statusResp)
	}
	statsResp := sendControlClient(t, socketPath, ControlRequest{Action: "stats"})
	if statsResp.Status != "ok" {
		t.Fatalf("stats failed: %+v", statsResp)
	}
	statsBytes, _ := json.Marshal(statsResp.Data)
	var stats ServiceStats
	if err := json.Unmarshal(statsBytes, &stats); err != nil {
		t.Fatalf("unmarshal stats failed: %v", err)
	}
	if stats.PrivateDirtyKB <= 0 {
		t.Errorf("expected positive PrivateDirtyKB on Linux, got %d", stats.PrivateDirtyKB)
	}
	flushResp := sendControlClient(t, socketPath, ControlRequest{Action: "flush", Bid: 1})
	if flushResp.Status != "ok" {
		t.Fatalf("flush failed: %+v", flushResp)
	}

	// 10. Control API: verbose get and set
	vResp := sendControlClient(t, socketPath, ControlRequest{Action: "verbose"})
	if vResp.Status != "ok" {
		t.Fatalf("verbose get failed: %+v", vResp)
	}
	lvl2 := 2
	vSetResp := sendControlClient(t, socketPath, ControlRequest{Action: "verbose", Level: &lvl2})
	if vSetResp.Status != "ok" || svc.Verbose() != 2 {
		t.Fatalf("verbose set failed: %+v, svc.Verbose=%d", vSetResp, svc.Verbose())
	}

	// 11. Control API: top boards
	topResp := sendControlClient(t, socketPath, ControlRequest{Action: "top", Limit: 10, SortBy: "misses"})
	if topResp.Status != "ok" {
		t.Fatalf("top failed: %+v", topResp)
	}
	topBytes, _ := json.Marshal(topResp.Data)
	var topItems []BoardStats
	if err := json.Unmarshal(topBytes, &topItems); err != nil {
		t.Fatalf("unmarshal top: %v", err)
	}
	if len(topItems) == 0 {
		t.Fatalf("expected top boards to contain testboard, got empty")
	}
	if topItems[0].SearchQueries == 0 && topItems[0].AIDQueries == 0 {
		t.Fatalf("expected non-zero queries for top board: %+v", topItems[0])
	}

	// 12. Control API: pprof (goroutine, heap, cpu)
	gResp := sendControlClient(t, socketPath, ControlRequest{Action: "pprof", Profile: "goroutine", Debug: 2})
	if gResp.Status != "ok" {
		t.Fatalf("pprof goroutine failed: %+v", gResp)
	}
	gBytes, _ := json.Marshal(gResp.Data)
	var gResult PprofResult
	if err := json.Unmarshal(gBytes, &gResult); err != nil || !gResult.IsText || len(gResult.Text) == 0 {
		t.Fatalf("invalid goroutine dump result: %+v err=%v", gResult, err)
	}

	hResp := sendControlClient(t, socketPath, ControlRequest{Action: "pprof", Profile: "heap", Debug: 0})
	if hResp.Status != "ok" {
		t.Fatalf("pprof heap failed: %+v", hResp)
	}
	hBytes, _ := json.Marshal(hResp.Data)
	var hResult PprofResult
	if err := json.Unmarshal(hBytes, &hResult); err != nil || len(hResult.Bytes) == 0 {
		t.Fatalf("invalid heap profile result: %+v err=%v", hResult, err)
	}

	cpuResp := sendControlClient(t, socketPath, ControlRequest{Action: "pprof", Profile: "cpu", Seconds: 1})
	if cpuResp.Status != "ok" {
		t.Fatalf("pprof cpu failed: %+v", cpuResp)
	}
	cpuBytes, _ := json.Marshal(cpuResp.Data)
	var cpuResult PprofResult
	if err := json.Unmarshal(cpuBytes, &cpuResult); err != nil || len(cpuResult.Bytes) == 0 {
		t.Fatalf("invalid cpu profile result: %+v err=%v", cpuResult, err)
	}

	// 13. Control API: backtrack
	bResp := sendControlClient(t, socketPath, ControlRequest{Action: "backtrack"})
	if bResp.Status != "ok" {
		t.Fatalf("backtrack failed: %+v", bResp)
	}
	bBytes, _ := json.Marshal(bResp.Data)
	var bItems []BoardBacktrackInfo
	if err := json.Unmarshal(bBytes, &bItems); err != nil {
		t.Fatalf("unmarshal backtrack: %v", err)
	}
	if len(bItems) == 0 {
		t.Fatalf("expected backtrack items, got empty")
	}
	if bItems[0].MaxBacktrack < 0 || bItems[0].TotalRecs <= 0 {
		t.Fatalf("invalid backtrack info: %+v", bItems[0])
	}

	// 14. Push simulation (in-place mtime update) should NOT invalidate keyword search or AID cache!
	queryBinaryClient(t, socketPath, 1, relDir, [][]byte{predKw}, 0, 100)
	queryAIDClient(t, socketPath, 1, relDir, aidu5, 0)
	hitsBefore := svc.hits.Load()
	missesBefore := svc.misses.Load()
	aidHitsBefore := svc.aidHits.Load()
	aidMissesBefore := svc.aidMisses.Load()

	// Simulate a push by touching mtime forward
	newMtime := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(dirPath, newMtime, newMtime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	// Repeat keyword search: MUST be a cache hit (tailName matches, mode doesn't require SRExpire)!
	resIndices, resTotal := queryBinaryClient(t, socketPath, 1, relDir, [][]byte{predKw}, 0, 100)
	if resTotal == 0 || len(resIndices) == 0 {
		t.Fatalf("search after push failed: total=%d indices=%v", resTotal, resIndices)
	}
	if svc.hits.Load() != hitsBefore+1 {
		t.Fatalf("expected keyword search to hit cache after push, hitsBefore=%d, now=%d", hitsBefore, svc.hits.Load())
	}
	if svc.misses.Load() != missesBefore {
		t.Fatalf("expected 0 misses after push, missesBefore=%d, now=%d", missesBefore, svc.misses.Load())
	}

	// Repeat AID query: MUST also hit cache!
	if idx := queryAIDClient(t, socketPath, 1, relDir, aidu5, 0); idx != 5 {
		t.Fatalf("aid query after push failed: got %d", idx)
	}
	if svc.aidHits.Load() != aidHitsBefore+1 {
		t.Fatalf("expected aid query to hit cache after push, before=%d, now=%d", aidHitsBefore, svc.aidHits.Load())
	}
	if svc.aidMisses.Load() != aidMissesBefore {
		t.Fatalf("expected 0 aid misses after push, before=%d, now=%d", aidMissesBefore, svc.aidMisses.Load())
	}

	// 15. Query an unknown non-existent AID: triggers linear scan once, records backtrack
	fakeAIDU := uint64(0x065599999999) // does not exist
	if idx := queryAIDClient(t, socketPath, 1, relDir, fakeAIDU, 0); idx != 0 {
		t.Fatalf("expected 0 for fake aid, got %d", idx)
	}
	bt := svc.LookupBoardBacktrack(dirPath)
	if bt < 0 {
		t.Fatalf("expected backtrack to be recorded after bsearch miss, got %d", bt)
	}

	// 16. Test Write-side Hints: HINT_POST, HINT_PUSH, HINT_DELETE
	if err := AppendTestFileheader(dirPath, "M.1655888888.A.111", "testuser", "New Post", 0, 0, 0); err != nil {
		t.Fatalf("append test fh: %v", err)
	}
	aiduNew := (uint64(1655888888) << 12) | 0x111
	hintConn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial hintConn: %v", err)
	}
	var hintReq binaryHintReqHeader
	hintReq.Magic = SearchHintMagic
	hintReq.Type = HintTypePost
	hintReq.Bid = 1
	hintReq.Recno = 8
	hintReq.Aidu = aiduNew
	copy(hintReq.Fh[:], []byte("M.1655888888.A.111"))
	copy(hintReq.Direct[:], relDir)
	if err := binary.Write(hintConn, binary.LittleEndian, &hintReq); err != nil {
		t.Fatalf("write hintReq: %v", err)
	}
	var hintStatus int32
	if err := binary.Read(hintConn, binary.LittleEndian, &hintStatus); err != nil || hintStatus != 0 {
		t.Fatalf("read hintStatus: %v %d", err, hintStatus)
	}
	hintConn.Close()

	// Query immediately: MUST hit aidCache as foundIdx=8!
	if idx := queryAIDClient(t, socketPath, 1, relDir, aiduNew, 0); idx != 8 {
		t.Fatalf("expected post hint to prewarm aidCache idx=8, got %d", idx)
	}

	// Send HINT_COMMENT to update score to 99
	hintConn2, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial hintConn2: %v", err)
	}
	var commentHint binaryHintReqHeader
	commentHint.Magic = SearchHintMagic
	commentHint.Type = HintTypeComment
	commentHint.Bid = 1
	commentHint.Recno = 8
	commentHint.Data = 99
	copy(commentHint.Direct[:], relDir)
	_ = binary.Write(hintConn2, binary.LittleEndian, &commentHint)
	_ = binary.Read(hintConn2, binary.LittleEndian, &hintStatus)
	hintConn2.Close()

	// Send HINT_DELETE
	hintConn3, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial hintConn3: %v", err)
	}
	var delHint binaryHintReqHeader
	delHint.Magic = SearchHintMagic
	delHint.Type = HintTypeDelete
	delHint.Bid = 1
	delHint.Recno = 8
	delHint.Aidu = aiduNew
	copy(delHint.Direct[:], relDir)
	_ = binary.Write(hintConn3, binary.LittleEndian, &delHint)
	_ = binary.Read(hintConn3, binary.LittleEndian, &hintStatus)
	hintConn3.Close()

	// In PTT BBS, delete_fileheader marks record as deleted in .DIR
	if err := DeleteTestFileheader(dirPath, "M.1655888888.A.111", 8); err != nil {
		t.Fatalf("delete test fh: %v", err)
	}

	// Query immediately: MUST hit as 0 (deleted)
	if idx := queryAIDClient(t, socketPath, 1, relDir, aiduNew, 0); idx != 0 {
		t.Fatalf("expected delete hint to mark 0, got %d", idx)
	}
}

func TestBoardAIDTable(t *testing.T) {
	total := 10000
	aids := make([]uint64, total)
	baseTS := uint32(1700000000)

	for i := 0; i < total; i++ {
		ts := baseTS + uint32(i*10)
		hex := uint32(i % 4096)
		aids[i] = (uint64(ts) << 12) | uint64(hex)
	}

	// Introduce an out-of-order article (backtrack of 100 records)
	outOfOrderTS := baseTS + uint32(400*10)
	outOfOrderHex := uint32(0xABC)
	aids[500] = (uint64(outOfOrderTS) << 12) | uint64(outOfOrderHex)

	maxBtrack, maxTdiff, minTS, maxTS := computeBoardAIDStats(aids)
	if maxBtrack < 90 {
		t.Fatalf("expected maxBacktrack >= 90, got %d", maxBtrack)
	}
	if maxTdiff < 900 {
		t.Fatalf("expected maxTimeDiff >= 900, got %d", maxTdiff)
	}

	tbl := &BoardAIDTable{
		direct:       "/tmp/test.DIR",
		bid:          1,
		maxBacktrack: maxBtrack,
		maxTimeDiff:  maxTdiff,
		minTS:        minTS,
		maxTS:        maxTS,
		aids:         aids,
	}

	// 1. Search normal article in middle
	targetAIDU := aids[3500]
	if rec := tbl.SearchAID(targetAIDU); rec != 3501 {
		t.Fatalf("expected rec=3501, got %d", rec)
	}

	// 2. Search out-of-order article
	targetOO := (uint64(outOfOrderTS) << 12) | uint64(outOfOrderHex)
	if rec := tbl.SearchAID(targetOO); rec != 501 {
		t.Fatalf("expected rec=501 for out-of-order post, got %d", rec)
	}

	// 3. Search tail article
	targetTail := aids[total-1]
	if rec := tbl.SearchAID(targetTail); rec != int32(total) {
		t.Fatalf("expected rec=%d for tail, got %d", total, rec)
	}

	// 4. Search non-existent AID (ts before minTS)
	beforeMin := (uint64(baseTS-1000) << 12) | 0x123
	if rec := tbl.SearchAID(beforeMin); rec != 0 {
		t.Fatalf("expected 0 for AID before minTS, got %d", rec)
	}

	// 5. Search non-existent AID (ts after maxTS)
	afterMax := (uint64(baseTS+uint32(total*10)+1000) << 12) | 0x123
	if rec := tbl.SearchAID(afterMax); rec != 0 {
		t.Fatalf("expected 0 for AID after maxTS, got %d", rec)
	}

	// 6. Search non-existent AID within ts range (wrong hex)
	midMissing := (uint64(baseTS+uint32(3500*10)) << 12) | 0xFFF
	if rec := tbl.SearchAID(midMissing); rec != 0 {
		t.Fatalf("expected 0 for missing AID within range, got %d", rec)
	}

	// 7. Test AppendPost
	newRecno := int32(total + 1)
	newAID := (uint64(baseTS+uint32(total*10)+10) << 12) | 0x555
	tbl.AppendPost(newRecno, newAID)
	if rec := tbl.SearchAID(newAID); rec != newRecno {
		t.Fatalf("expected rec=%d after AppendPost, got %d", newRecno, rec)
	}

	// 8. Test DeletePost
	tbl.DeletePost(newRecno)
	if rec := tbl.SearchAID(newAID); rec != 0 {
		t.Fatalf("expected 0 after DeletePost, got %d", rec)
	}

	// 9. Test /digest naming
	tmpBoardDir := t.TempDir()
	namesDir := filepath.Join(tmpBoardDir, ".Names")
	svc := newService(tmpBoardDir, filepath.Join(tmpBoardDir, "test.sock"), nil)

	// Verify resolve name
	if got := svc.ResolveBoardName(namesDir, 1); !strings.HasSuffix(got, "/digest") {
		t.Fatalf("expected name ending in /digest, got %s", got)
	}
}

func TestBoardAIDTablePolicy(t *testing.T) {
	tmpDir := t.TempDir()
	boards := []string{"BoardA", "BoardB", "BoardC"}
	paths := make([]string, len(boards))

	for i, b := range boards {
		bDir := filepath.Join(tmpDir, "boards", b)
		if err := os.MkdirAll(bDir, 0755); err != nil {
			t.Fatalf("mkdir failed: %v", err)
		}
		dirPath := filepath.Join(bDir, ".DIR")
		paths[i] = dirPath

		fhBytes := make([]byte, FileheaderSize())
		fn := fmt.Sprintf("M.170000000%d.A.001", i+1)
		copy(fhBytes[:33], fn)
		copy(fhBytes[FHDR_OFF_OWNER:], "tester")
		if err := os.WriteFile(dirPath, fhBytes, 0644); err != nil {
			t.Fatalf("write .DIR failed: %v", err)
		}
	}

	svc := newService(tmpDir, filepath.Join(tmpDir, "test.sock"), nil)
	// Cap AID tables to 2, minReqs=100, TTL=1h, evictLead=100
	svc.SetCacheLimits(1000, 10000, 1000, 2, time.Hour)
	svc.SetAIDTablePolicy(100, time.Hour, 100)

	actA := svc.getBoardActivity(paths[0], 1)
	actB := svc.getBoardActivity(paths[1], 2)
	actC := svc.getBoardActivity(paths[2], 3)

	// 1. Rule 1: cumulative queries (search + aid) < 100 cannot enter cache
	actA.searchQueries.Store(30)
	actA.aidQueries.Store(20) // total = 50 < 100
	if tbl := svc.GetOrCreateAIDTable(paths[0], 1); tbl != nil {
		t.Fatalf("expected nil when total queries < 100, got %v", tbl)
	}

	// Reach 100 total queries (30 search + 70 aid = 100) -> admitted
	actA.aidQueries.Store(70)
	tblA := svc.GetOrCreateAIDTable(paths[0], 1)
	if tblA == nil {
		t.Fatalf("expected tblA admitted at 100 total queries")
	}

	// BoardB reaches 120 queries (60 search + 60 aid) -> admitted (cache now full at 2/2)
	actB.searchQueries.Store(60)
	actB.aidQueries.Store(60)
	tblB := svc.GetOrCreateAIDTable(paths[1], 2)
	if tblB == nil {
		t.Fatalf("expected tblB admitted at 120 queries")
	}

	svc.aidTableMu.Lock()
	if count := len(svc.aidTables); count != 2 {
		t.Fatalf("expected 2 tables, got %d", count)
	}
	svc.aidTableMu.Unlock()

	// 2. Rule 2: BoardC has 500 queries, but BoardA and BoardB are within TTL 1hr -> CANNOT evict!
	actC.aidQueries.Store(500)
	if tblC := svc.GetOrCreateAIDTable(paths[2], 3); tblC != nil {
		t.Fatalf("expected BoardC to be rejected because cached boards are TTL protected")
	}

	// 3. Rule 3: Simulate BoardA's TTL expired (loaded 2 hours ago)
	svc.aidTableMu.Lock()
	svc.aidTables[paths[0]].loadedAt = time.Now().Add(-2 * time.Hour)
	svc.aidTableMu.Unlock()

	// BoardC has 150 queries: lead over BoardA (100) is 50, which is < evictLead (100) -> CANNOT evict!
	actC.aidQueries.Store(150)
	if tblC := svc.GetOrCreateAIDTable(paths[2], 3); tblC != nil {
		t.Fatalf("expected BoardC to be rejected when lead < 100")
	}

	// BoardC reaches 220 queries (220 >= 100 + 100) -> CAN evict BoardA!
	actC.aidQueries.Store(220)
	tblC := svc.GetOrCreateAIDTable(paths[2], 3)
	if tblC == nil {
		t.Fatalf("expected BoardC to evict BoardA when lead >= 100 and TTL expired")
	}

	svc.aidTableMu.Lock()
	if _, ok := svc.aidTables[paths[0]]; ok {
		t.Fatalf("expected BoardA to be evicted")
	}
	if _, ok := svc.aidTables[paths[1]]; !ok {
		t.Fatalf("expected BoardB to still be cached")
	}
	if _, ok := svc.aidTables[paths[2]]; !ok {
		t.Fatalf("expected BoardC to be cached")
	}
	svc.aidTableMu.Unlock()

	if evictions := svc.aidTableEvictions.Load(); evictions != 1 {
		t.Fatalf("expected 1 eviction, got %d", evictions)
	}

	// 4. Test Flush
	svc.Flush(0)
	svc.aidTableMu.Lock()
	if count := len(svc.aidTables); count != 0 {
		t.Fatalf("expected 0 tables after Flush(0), got %d", count)
	}
	svc.aidTableMu.Unlock()
}

func TestFileheaderModeHelpers(t *testing.T) {
	var fh [128]byte

	// Initial check on empty/nil
	if MatchFileheaderMode(nil, 0) {
		t.Errorf("expected MatchFileheaderMode(nil) == false")
	}
	if MatchFileheaderMode(&fh, 0) {
		t.Errorf("expected MatchFileheaderMode(&fh with zero filename) == false")
	}
	if FileheaderFilemode(nil) != 0 {
		t.Errorf("expected FileheaderFilemode(nil) == 0")
	}

	// Normal valid filename
	copy(fh[:], "M.1700000001.A.001")
	copy(fh[FHDR_OFF_OWNER:], "tester")
	binary.NativeEndian.PutUint16(fh[FHDR_OFF_FILEMODE:], uint16(FILE_MARKED))

	if !MatchFileheaderMode(&fh, 0) {
		t.Errorf("expected MatchFileheaderMode with valid file == true")
	}
	if !MatchFileheaderMode(&fh, int32(FILE_MARKED)) {
		t.Errorf("expected MatchFileheaderMode with FILE_MARKED == true")
	}
	if MatchFileheaderMode(&fh, int32(FILE_BOTTOM)) {
		t.Errorf("expected MatchFileheaderMode with FILE_BOTTOM == false")
	}
	if FileheaderFilemode(&fh) != FILE_MARKED {
		t.Errorf("expected FileheaderFilemode == %d, got %d", FILE_MARKED, FileheaderFilemode(&fh))
	}

	// Dot filename
	fh[0] = '.'
	if MatchFileheaderMode(&fh, 0) {
		t.Errorf("expected dot filename == false")
	}
	fh[0] = 'M'

	// Deleted owner '-'
	fh[FHDR_OFF_OWNER] = '-'
	if !MatchFileheaderMode(&fh, 0) {
		t.Errorf("expected MatchFileheaderMode with requiredMode=0 and deleted owner == true")
	}
	if MatchFileheaderMode(&fh, int32(FILE_MARKED)) {
		t.Errorf("expected MatchFileheaderMode with requiredMode!=0 and deleted owner == false")
	}
	fh[FHDR_OFF_OWNER] = 't'

	// Test score
	SetFileheaderVotes(nil, 50, 0) // should not panic
	SetFileheaderVotes(&fh, 80, 3)
	if FileheaderScore(&fh) != 77 {
		t.Errorf("expected score=77, got %d", FileheaderScore(&fh))
	}
}

func TestFormatPreds(t *testing.T) {
	cases := []struct {
		preds [][]byte
		want  string
	}{
		{[][]byte{MakePredBytes(RS_SCORE, "10", 10, 0)}, "score=10"},
		{[][]byte{MakePredBytes(RS_SCORE, "", -5, 0)}, "score=-5"},
		{[][]byte{MakePredBytes(RS_NEWPOST, "", 0, 0)}, "newpost"},
		{[][]byte{MakePredBytes(RS_MARK, "", 0, 0)}, "mark"},
		{[][]byte{MakePredBytes(RS_SOLVED, "", 0, 0)}, "solved"},
		{[][]byte{MakePredBytes(RS_KEYWORD_EXCLUDE, "廢文", 0, 0)}, "!kw=廢文"},
		{[][]byte{MakePredBytes(RS_MONEY, "", 0, 100)}, "money=100"},
		{
			[][]byte{
				MakePredBytes(RS_NEWPOST, "", 0, 0),
				MakePredBytes(RS_SCORE, "10", 10, 0),
			},
			"newpost score=10",
		},
	}
	for _, tc := range cases {
		var raw []byte
		for _, p := range tc.preds {
			raw = append(raw, p...)
		}
		if got := FormatPreds(raw, len(tc.preds)); got != tc.want {
			t.Errorf("FormatPreds() = %q, want %q", got, tc.want)
		}
	}

	predComments := MakePredBytesWithComments(RS_COMMENTS, "25", 0, 0, 25)
	formattedComments := FormatPreds(predComments, 1)
	if formattedComments != "comments=25" {
		t.Errorf("expected 'comments=25', got %q", formattedComments)
	}
}

func TestSearchCommentsPredicate(t *testing.T) {
	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "run", "search.svc.sock")
	boardDir := filepath.Join(tmpDir, "boards", "C", "CommentsBrd")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatalf("mkdir boardDir: %v", err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	relDir := filepath.Join("boards", "C", "CommentsBrd", ".DIR")

	if err := AppendTestFileheaderWithComments(dirPath, "M.1700000001.A.001", "user1", "Post with 5 comments", 0, 0, 0, 5); err != nil {
		t.Fatalf("append rec 1: %v", err)
	}
	if err := AppendTestFileheaderWithComments(dirPath, "M.1700000002.A.002", "user2", "Post with 20 comments", 0, 0, 0, 20); err != nil {
		t.Fatalf("append rec 2: %v", err)
	}
	if err := AppendTestFileheaderWithComments(dirPath, "M.1700000003.A.003", "user3", "Post with 10 comments", 0, 0, 0, 10); err != nil {
		t.Fatalf("append rec 3: %v", err)
	}

	svc := newService(tmpDir, socketPath, nil)
	go func() {
		_ = svc.Start()
	}()
	defer svc.Stop()

	for i := 0; i < 50; i++ {
		if IsSocketOccupied(socketPath) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	predBytes := MakePredBytesWithComments(RS_COMMENTS, "10", 0, 0, 10)
	indices, total := queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predBytes}, 0, 10, SrcMbbsdSR)
	if total != 2 || len(indices) != 2 {
		t.Fatalf("expected 2 matches, got len=%d, total=%d", len(indices), total)
	}
	if indices[0] != 2 || indices[1] != 3 {
		t.Errorf("expected indices [2, 3], got %v", indices)
	}

	predBytes2 := MakePredBytesWithComments(RS_COMMENTS, "15", 0, 0, 15)
	indices2, total2 := queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predBytes2}, 0, 10, SrcMbbsdSR)
	if total2 != 1 || len(indices2) != 1 {
		t.Fatalf("expected 1 match, got len=%d, total=%d", len(indices2), total2)
	}
	if indices2[0] != 2 {
		t.Errorf("expected index 2, got %v", indices2)
	}

	// Legacy clients carry the threshold in the score field only; the
	// sanitizer must keep it (as comments) instead of dropping the predicate.
	predLegacy := MakePredBytes(RS_COMMENTS, "10", 10, 0)
	indices3, total3 := queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predLegacy}, 0, 10, SrcMbbsdSR)
	if total3 != 2 || !reflect.DeepEqual(indices3, indices) {
		t.Fatalf("legacy comments predicate: got total=%d indices=%v, want %v", total3, indices3, indices)
	}
}

func BenchmarkBoardAIDTable(b *testing.B) {
	// Gossiping scale: 800,000 articles
	total := 800000
	aids := make([]uint64, total)
	baseTS := uint32(1700000000)

	for i := 0; i < total; i++ {
		ts := baseTS + uint32(i*2)
		hex := uint32(i % 4096)
		aids[i] = (uint64(ts) << 12) | uint64(hex)
	}

	tbl := &BoardAIDTable{
		direct:       "/tmp/benchmark.DIR",
		bid:          1,
		maxBacktrack: 150,
		maxTimeDiff:  300,
		minTS:        baseTS,
		maxTS:        baseTS + uint32(total*2),
		aids:         aids,
	}

	targetHit := aids[400000]
	targetMiss := (uint64(baseTS+uint32(400000*2)) << 12) | 0xFFE

	b.Run("Hit-Middle", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = tbl.SearchAID(targetHit)
		}
	})

	b.Run("Miss-Range", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = tbl.SearchAID(targetMiss)
		}
	})

	b.Run("Miss-OutOfRange", func(b *testing.B) {
		targetOutOfRange := (uint64(baseTS-5000) << 12) | 0x123
		for i := 0; i < b.N; i++ {
			_ = tbl.SearchAID(targetOutOfRange)
		}
	})
}

func queryAIDClientWithSource(t *testing.T, socketPath string, bid int32, direct string, aidu uint64, requiredMode int32, source int32) int32 {
	t.Helper()
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("failed to dial %s: %v", socketPath, err)
	}
	defer conn.Close()

	var req binaryAIDReqHeader
	req.Magic = SearchAIDMagicV2
	req.Bid = bid
	req.AIDU = aidu
	req.RequiredMode = requiredMode
	req.Source = source
	copy(req.Direct[:], direct)

	if err := binary.Write(conn, binary.LittleEndian, &req); err != nil {
		t.Fatalf("write aid req: %v", err)
	}

	var resp binaryAIDResp
	if err := binary.Read(conn, binary.LittleEndian, &resp); err != nil {
		t.Fatalf("read aid resp: %v", err)
	}
	if resp.Status != 0 {
		t.Fatalf("expected aid status 0, got %d", resp.Status)
	}
	return resp.FoundIdx
}

func queryBinaryClientWithSource(t *testing.T, socketPath string, bid int32, direct string, preds [][]byte, offset, limit int32, source int32) ([]int32, int32) {
	t.Helper()
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("failed to dial %s: %v", socketPath, err)
	}
	defer conn.Close()

	var hdr binaryReqHeader
	hdr.Magic = SearchSvcMagicV2
	hdr.Bid = bid
	hdr.Offset = offset
	hdr.Limit = limit
	hdr.NumPreds = int32(len(preds))
	hdr.Source = source
	copy(hdr.Direct[:], direct)

	var reqBuf bytes.Buffer
	if err := binary.Write(&reqBuf, binary.LittleEndian, &hdr); err != nil {
		t.Fatalf("write hdr: %v", err)
	}
	for _, p := range preds {
		reqBuf.Write(p)
	}

	if _, err := conn.Write(reqBuf.Bytes()); err != nil {
		t.Fatalf("conn write: %v", err)
	}

	var respHdr binaryRespHeader
	if err := binary.Read(conn, binary.LittleEndian, &respHdr); err != nil {
		t.Fatalf("read resp hdr: %v", err)
	}
	if respHdr.Status != 0 {
		t.Fatalf("expected status 0, got %d", respHdr.Status)
	}

	indices := make([]int32, respHdr.Count)
	if respHdr.Count > 0 {
		if err := binary.Read(conn, binary.LittleEndian, &indices); err != nil && err != io.EOF {
			t.Fatalf("read indices: %v", err)
		}
	}
	return indices, respHdr.Total
}

func TestQuerySourcesAttribution(t *testing.T) {
	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "run", "search.svc.sock")
	boardDir := filepath.Join(tmpDir, "boards", "G", "Gossiping")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatalf("mkdir boardDir: %v", err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	relDir := filepath.Join("boards", "G", "Gossiping", ".DIR")

	if err := AppendTestFileheader(dirPath, "M.1700000001.A.001", "user1", "Gossiping post 1", 0, 10, 100); err != nil {
		t.Fatalf("append rec 1: %v", err)
	}
	if err := AppendTestFileheader(dirPath, "M.1700000002.A.002", "user2", "Gossiping post 2", 0, 20, 200); err != nil {
		t.Fatalf("append rec 2: %v", err)
	}

	svc := newService(tmpDir, socketPath, nil)
	svc.verbose.Store(1)
	go func() {
		_ = svc.Start()
	}()
	defer svc.Stop()

	for i := 0; i < 50; i++ {
		if IsSocketOccupied(socketPath) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// AID hit with SrcMbbsdHash
	aidu1 := (uint64(1700000001) << 12) | 0x001
	idx := queryAIDClientWithSource(t, socketPath, 569, relDir, aidu1, 0, SrcMbbsdHash)
	if idx != 1 {
		t.Fatalf("expected idx 1, got %d", idx)
	}

	// AID miss with SrcMbbsdHash
	fakeAIDU := (uint64(1700999999) << 12) | 0x999
	idxMiss := queryAIDClientWithSource(t, socketPath, 569, relDir, fakeAIDU, 0, SrcMbbsdHash)
	if idxMiss != 0 {
		t.Fatalf("expected idx 0, got %d", idxMiss)
	}

	// AID hit with SrcMbbsdLua
	idxLua := queryAIDClientWithSource(t, socketPath, 569, relDir, aidu1, 0, SrcMbbsdLua)
	if idxLua != 1 {
		t.Fatalf("expected idxLua 1, got %d", idxLua)
	}

	// AID hit with SrcBoarddWeb
	idxWeb := queryAIDClientWithSource(t, socketPath, 569, relDir, aidu1, 0, SrcBoarddWeb)
	if idxWeb != 1 {
		t.Fatalf("expected idxWeb 1, got %d", idxWeb)
	}

	// Search query with SrcMbbsdSR
	predBytes := MakePredBytes(RS_KEYWORD, "Gossiping", 0, 0)
	indices, total := queryBinaryClientWithSource(t, socketPath, 569, relDir, [][]byte{predBytes}, 0, 10, SrcMbbsdSR)
	if len(indices) != 2 || total != 2 {
		t.Fatalf("expected 2 matches, got %d (total %d)", len(indices), total)
	}

	// Check status response
	statusResp := sendControlClient(t, socketPath, ControlRequest{Action: "status"})
	statsBytes, _ := json.Marshal(statusResp.Data)
	var stats ServiceStats
	if err := json.Unmarshal(statsBytes, &stats); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}

	if stats.AIDSources["mbbsd_hash"] != 2 {
		t.Errorf("expected 2 mbbsd_hash AID queries, got %d", stats.AIDSources["mbbsd_hash"])
	}
	if stats.AIDMissSources["mbbsd_hash"] != 1 {
		t.Errorf("expected 1 mbbsd_hash AID miss, got %d", stats.AIDMissSources["mbbsd_hash"])
	}
	if stats.AIDSources["mbbsd_lua"] != 1 {
		t.Errorf("expected 1 mbbsd_lua AID query, got %d", stats.AIDSources["mbbsd_lua"])
	}
	if stats.AIDSources["web_boardd"] != 1 {
		t.Errorf("expected 1 web_boardd AID query, got %d", stats.AIDSources["web_boardd"])
	}
	if stats.SearchSources["mbbsd_sr"] != 1 {
		t.Errorf("expected 1 mbbsd_sr search query, got %d", stats.SearchSources["mbbsd_sr"])
	}

	// Check top boards
	topResp := sendControlClient(t, socketPath, ControlRequest{Action: "top", Limit: 10, SortBy: "queries"})
	boardsBytes, _ := json.Marshal(topResp.Data)
	var boards []BoardStats
	if err := json.Unmarshal(boardsBytes, &boards); err != nil {
		t.Fatalf("unmarshal top boards: %v", err)
	}
	if len(boards) == 0 {
		t.Fatalf("expected at least 1 board in top")
	}
	b := boards[0]
	if b.AIDHashQueries != 2 || b.AIDHashMisses != 1 {
		t.Errorf("expected AIDHashQueries=2, AIDHashMisses=1, got %d, %d", b.AIDHashQueries, b.AIDHashMisses)
	}
	if b.AIDLuaQueries != 1 {
		t.Errorf("expected AIDLuaQueries=1, got %d", b.AIDLuaQueries)
	}
	if b.AIDWebQueries != 1 {
		t.Errorf("expected AIDWebQueries=1, got %d", b.AIDWebQueries)
	}
	if b.SearchSR != 1 {
		t.Errorf("expected SearchSR=1, got %d", b.SearchSR)
	}
}

func TestQuerySearchNegativeOffset(t *testing.T) {
	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "run", "search.svc.sock")
	boardDir := filepath.Join(tmpDir, "boards", "T", "TestBoard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatalf("mkdir boardDir: %v", err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	relDir := filepath.Join("boards", "T", "TestBoard", ".DIR")

	for i := 1; i <= 5; i++ {
		fn := fmt.Sprintf("M.170000000%d.A.00%d", i, i)
		if err := AppendTestFileheader(dirPath, fn, "tester", fmt.Sprintf("title post %d", i), 0, 10, 100); err != nil {
			t.Fatalf("append rec %d: %v", i, err)
		}
	}

	svc := newService(tmpDir, socketPath, nil)
	go func() {
		_ = svc.Start()
	}()
	defer svc.Stop()

	for i := 0; i < 50; i++ {
		if IsSocketOccupied(socketPath) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	predBytes := MakePredBytes(RS_KEYWORD, "title", 0, 0)

	// offset = -2, limit = 2 -> should return last 2 posts (recno 4 and 5)
	indices, total := queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predBytes}, -2, 2, SrcBoarddWeb)
	if total != 5 {
		t.Fatalf("expected total 5, got %d", total)
	}
	if len(indices) != 2 || indices[0] != 4 || indices[1] != 5 {
		t.Fatalf("expected [4, 5], got %v", indices)
	}

	// offset = -4, limit = 2 -> should return recno 2 and 3
	indices, total = queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predBytes}, -4, 2, SrcBoarddWeb)
	if total != 5 {
		t.Fatalf("expected total 5, got %d", total)
	}
	if len(indices) != 2 || indices[0] != 2 || indices[1] != 3 {
		t.Fatalf("expected [2, 3], got %v", indices)
	}

	// offset = -10, limit = 2 -> clamp to 0 -> should return recno 1 and 2
	indices, total = queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predBytes}, -10, 2, SrcBoarddWeb)
	if total != 5 {
		t.Fatalf("expected total 5, got %d", total)
	}
	if len(indices) != 2 || indices[0] != 1 || indices[1] != 2 {
		t.Fatalf("expected [1, 2], got %v", indices)
	}
}

// The client picks offset and limit freely. Neither may size the scan buffer
// or overflow the window arithmetic past what the board's records allow.
func TestQueryWebSearchTailHugeOffsetAndLimit(t *testing.T) {
	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "run", "search.svc.sock")
	boardDir := filepath.Join(tmpDir, "boards", "T", "TestBoard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatalf("mkdir boardDir: %v", err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	relDir := filepath.Join("boards", "T", "TestBoard", ".DIR")

	for i := 1; i <= 5; i++ {
		fn := fmt.Sprintf("M.170000000%d.A.00%d", i, i)
		if err := AppendTestFileheader(dirPath, fn, "tester", fmt.Sprintf("title post %d", i), 0, 10, 100); err != nil {
			t.Fatalf("append rec %d: %v", i, err)
		}
	}

	svc := newService(tmpDir, socketPath, nil)
	go func() {
		_ = svc.Start()
	}()
	defer svc.Stop()

	for i := 0; i < 50; i++ {
		if IsSocketOccupied(socketPath) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	predBytes := MakePredBytes(RS_KEYWORD, "title", 0, 0)
	query := func(offset, limit int32) ([]int32, int32, uint64) {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		indices, total := queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predBytes}, offset, limit, SrcBoarddWeb)
		runtime.ReadMemStats(&after)
		return indices, total, after.TotalAlloc - before.TotalAlloc
	}
	const maxAlloc = 64 << 20

	// Cache miss with a huge negative offset: oldest match, small scan buffer.
	indices, total, alloc := query(-(1 << 28), 1)
	if total != 5 || len(indices) != 1 || indices[0] != 1 {
		t.Fatalf("offset -(1<<28): expected total 5 and [1], got %d and %v", total, indices)
	}
	if alloc > maxAlloc {
		t.Fatalf("offset -(1<<28): allocated %d bytes for a 5-record board", alloc)
	}

	// Cache miss with a huge limit: newest match, small scan buffer.
	indices, total, alloc = query(-1, 1<<28)
	if total != 5 || len(indices) != 1 || indices[0] != 5 {
		t.Fatalf("limit 1<<28: expected total 5 and [5], got %d and %v", total, indices)
	}
	if alloc > maxAlloc {
		t.Fatalf("limit 1<<28: allocated %d bytes for a 5-record board", alloc)
	}

	// Fill the cache with a full scan, then hit it with the largest limit.
	_, _ = queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predBytes}, 0, 1, SrcBoarddWeb)
	indices, total, _ = query(-1, math.MaxInt32)
	if total != 5 || len(indices) != 1 || indices[0] != 5 {
		t.Fatalf("cached, limit MaxInt32: expected total 5 and [5], got %d and %v", total, indices)
	}
}

func TestQueryWebSearchTailEarlyExit(t *testing.T) {
	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "run", "search.svc.sock")
	boardDir := filepath.Join(tmpDir, "boards", "L", "LargeBoard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatalf("mkdir boardDir: %v", err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	relDir := filepath.Join("boards", "L", "LargeBoard", ".DIR")

	// Create 2500 posts: even records have keyword "TargetPost"
	for i := 1; i <= 2500; i++ {
		fn := fmt.Sprintf("M.%010d.A.%03d", 1700000000+i, i%1000)
		title := fmt.Sprintf("normal post %d", i)
		if i%2 == 0 {
			title = fmt.Sprintf("TargetPost number %d", i)
		}
		if err := AppendTestFileheader(dirPath, fn, "tester", title, 0, 10, 100); err != nil {
			t.Fatalf("append rec %d: %v", i, err)
		}
	}

	svc := newService(tmpDir, socketPath, nil)
	go func() {
		_ = svc.Start()
	}()
	defer svc.Stop()

	for i := 0; i < 50; i++ {
		if IsSocketOccupied(socketPath) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	predBytes := MakePredBytes(RS_KEYWORD, "TargetPost", 0, 0)

	// Page 1: offset = -20, limit = 20
	// 20 newest matching posts: 2500, 2498, ..., 2462 (in reverse chronological order)
	// QueryWebSearchTail returns them in chronological order: 2462, 2464, ..., 2500
	indices, total := queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predBytes}, -20, 20, SrcBoarddWeb)
	if total != 21 {
		t.Fatalf("expected total 21 (stopped_early targetMatches+1), got %d", total)
	}
	if len(indices) != 20 {
		t.Fatalf("expected 20 items, got %d", len(indices))
	}
	for j := 0; j < 20; j++ {
		expectedRecno := int32(2462 + j*2)
		if indices[j] != expectedRecno {
			t.Errorf("page 1 item %d: expected recno %d, got %d", j, expectedRecno, indices[j])
		}
	}

	// Page 2: offset = -40, limit = 20
	// Matches 21 to 40 from the end: 2460 down to 2422
	// In chronological order: 2422, 2424, ..., 2460
	indices, total = queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predBytes}, -40, 20, SrcBoarddWeb)
	if total != 41 {
		t.Fatalf("expected total 41, got %d", total)
	}
	if len(indices) != 20 {
		t.Fatalf("expected 20 items, got %d", len(indices))
	}
	for j := 0; j < 20; j++ {
		expectedRecno := int32(2422 + j*2)
		if indices[j] != expectedRecno {
			t.Errorf("page 2 item %d: expected recno %d, got %d", j, expectedRecno, indices[j])
		}
	}

	// Non-existent keyword search on web: should return 0 items and total 0
	nonePred := MakePredBytes(RS_KEYWORD, "NonExistentTermXYZ", 0, 0)
	indices, total = queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{nonePred}, -20, 20, SrcBoarddWeb)
	if total != 0 {
		t.Fatalf("expected total 0 for non-existent keyword, got %d", total)
	}
	if len(indices) != 0 {
		t.Fatalf("expected 0 items, got %v", indices)
	}

	// End of matches check: there are 1250 matches in total.
	// Requesting offset = -1260, limit = 20 (asking for up to 1260 matches).
	// Since 1250 < 1260, it reaches record 1 and cannot find 1260 matches.
	// Must return exact total 1250 (NOT 1251) and stopped_early = false.
	indices, total = queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predBytes}, -1260, 20, SrcBoarddWeb)
	if total != 1250 {
		t.Fatalf("expected exact total 1250 at end of matches, got %d", total)
	}
	// Total is exact 1250, window starts from beginning (recno 2)
	if len(indices) != 20 || indices[0] != 2 {
		t.Fatalf("expected 20 items starting at recno 2, got %v", indices)
	}

	// Requesting far past the end (offset = -3000, limit = 20):
	// Total must remain exact 1250, and items should clamp or return empty.
	_, total = queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{predBytes}, -3000, 20, SrcBoarddWeb)
	if total != 1250 {
		t.Fatalf("expected exact total 1250 past end of matches, got %d", total)
	}

	// Deep post search (like author:hicker): post exists only near the beginning of board
	deepAuthorPred := MakePredBytes(RS_AUTHOR, "deep_author", 0, 0)
	deepBoardDir := filepath.Join(tmpDir, "boards", "D", "DeepBoard")
	if err := os.MkdirAll(deepBoardDir, 0755); err != nil {
		t.Fatalf("mkdir deepBoardDir: %v", err)
	}
	deepDirPath := filepath.Join(deepBoardDir, ".DIR")
	deepRelDir := filepath.Join("boards", "D", "DeepBoard", ".DIR")
	// Post 1 to 5: deep_author
	// Post 6 to 2000: other users
	for i := 1; i <= 2000; i++ {
		fn := fmt.Sprintf("M.%010d.A.%03d", 1700000000+i, i%1000)
		author := "other"
		if i <= 5 {
			author = "deep_author"
		}
		if err := AppendTestFileheader(deepDirPath, fn, author, "test post", 0, 10, 100); err != nil {
			t.Fatalf("append deep rec %d: %v", i, err)
		}
	}
	indices, total = queryBinaryClientWithSource(t, socketPath, 2, deepRelDir, [][]byte{deepAuthorPred}, -20, 20, SrcBoarddWeb)
	if total != 5 {
		t.Fatalf("expected total 5 for deep author posts, got %d", total)
	}
	if len(indices) != 5 {
		t.Fatalf("expected 5 items for deep author, got %d", len(indices))
	}
	for j := 0; j < 5; j++ {
		if indices[j] != int32(j+1) {
			t.Errorf("expected recno %d, got %d", j+1, indices[j])
		}
	}

	// Verify that web searches did not pollute s.entries cache!
	statusResp := sendControlClient(t, socketPath, ControlRequest{Action: "status"})
	statsBytes, _ := json.Marshal(statusResp.Data)
	var stats ServiceStats
	if err := json.Unmarshal(statsBytes, &stats); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}
	if stats.CachedEntries != 0 {
		t.Errorf("expected 0 cached entries from web tail searches, got %d", stats.CachedEntries)
	}
}

func overwriteFileheaderRatingOnDisk(t *testing.T, dirPath string, recno int, score int16) {
	t.Helper()
	f, err := os.OpenFile(dirPath, os.O_RDWR, 0644)
	if err != nil {
		t.Fatalf("open %s: %v", dirPath, err)
	}
	defer f.Close()
	off := int64(recno-1)*int64(FileheaderSize()) + int64(FHDR_OFF_UPVOTE)
	var buf [2]byte
	binary.NativeEndian.PutUint16(buf[:], uint16(score))
	if _, err := f.WriteAt(buf[:], off); err != nil {
		t.Fatalf("write score at rec %d: %v", recno, err)
	}
	st, err := f.Stat()
	if err != nil {
		t.Fatalf("stat %s: %v", dirPath, err)
	}
	future := st.ModTime().Add(time.Second)
	if err := os.Chtimes(dirPath, future, future); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
}

func sendHintCommentClient(t *testing.T, socketPath string, bid int32, direct string, recno int32, score int32) {
	t.Helper()
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial %s: %v", socketPath, err)
	}
	defer conn.Close()
	var req binaryHintReqHeader
	req.Magic = SearchHintMagic
	req.Type = HintTypeComment
	req.Bid = bid
	req.Recno = recno
	req.Data = score
	copy(req.Direct[:], direct)
	if err := binary.Write(conn, binary.LittleEndian, &req); err != nil {
		t.Fatalf("write hint: %v", err)
	}
	var status int32
	if err := binary.Read(conn, binary.LittleEndian, &status); err != nil || status != 0 {
		t.Fatalf("hint status: err=%v status=%d", err, status)
	}
}

func TestLazyPeerInfoAndPIDCache(t *testing.T) {
	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "run", "search.svc.sock")
	boardDir := filepath.Join(tmpDir, "boards", "T", "TestBoard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	relDir := filepath.Join("boards", "T", "TestBoard", ".DIR")
	if err := AppendTestFileheader(dirPath, "M.1700000001.A.001", "user1", "post 1", 0, 10, 100); err != nil {
		t.Fatalf("append: %v", err)
	}

	svc := newService(tmpDir, socketPath, nil)
	svc.SetVerbose(0)
	go func() { _ = svc.Start() }()
	defer svc.Stop()
	for i := 0; i < 50 && !IsSocketOccupied(socketPath); i++ {
		time.Sleep(10 * time.Millisecond)
	}

	pred := MakePredBytes(RS_KEYWORD, "post", 0, 0)
	aidu1 := (uint64(1700000001) << 12) | 0x001

	// At verbose=0, V2 queries and hints must NEVER call getPeerInfo / UserIDByPID.
	for i := 0; i < 10; i++ {
		_, _ = queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{pred}, 0, 20, SrcMbbsdSR)
		_ = queryAIDClientWithSource(t, socketPath, 0, relDir, aidu1, 0, SrcMbbsdHash)
		sendHintCommentClient(t, socketPath, 1, relDir, 1, 11)
	}
	if got := svc.peerLookups.Load(); got != 0 {
		t.Fatalf("expected 0 peerLookups when verbose=0, got %d", got)
	}

	// At verbose=2, repeated requests from the same client PID must hit peerCache (1 lookup total).
	svc.SetVerbose(2)
	for i := 0; i < 10; i++ {
		_, _ = queryBinaryClientWithSource(t, socketPath, 1, relDir, [][]byte{pred}, 0, 20, SrcMbbsdSR)
		_ = queryAIDClientWithSource(t, socketPath, 0, relDir, aidu1, 0, SrcMbbsdHash)
	}
	if got := svc.peerLookups.Load(); got != 1 {
		t.Fatalf("expected 1 cached peerLookup at verbose=2, got %d", got)
	}
}

func TestSRExpireGraceAndHintCommentRating(t *testing.T) {
	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "run", "search.svc.sock")
	boardDir := filepath.Join(tmpDir, "boards", "T", "TestBoard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	relDir := filepath.Join("boards", "T", "TestBoard", ".DIR")

	if err := AppendTestFileheader(dirPath, "M.1700000001.A.001", "u1", "post 1", 0, 10, 0); err != nil {
		t.Fatalf("append 1: %v", err)
	}
	if err := AppendTestFileheader(dirPath, "M.1700000002.A.002", "u2", "post 2", 0, 5, 0); err != nil {
		t.Fatalf("append 2: %v", err)
	}
	if err := AppendTestFileheader(dirPath, "M.1700000003.A.003", "u3", "post 3", 0, 20, 0); err != nil {
		t.Fatalf("append 3: %v", err)
	}

	svc := newService(tmpDir, socketPath, nil)
	svc.SetSRExpireGrace(250 * time.Millisecond)
	go func() { _ = svc.Start() }()
	defer svc.Stop()
	for i := 0; i < 50 && !IsSocketOccupied(socketPath); i++ {
		time.Sleep(10 * time.Millisecond)
	}

	// Cache AID entry for recno 2 (with bid=0, like aids.c)
	aidu2 := (uint64(1700000002) << 12) | 0x002
	if idx := queryAIDClientWithSource(t, socketPath, 0, relDir, aidu2, 0, SrcMbbsdHash); idx != 2 {
		t.Fatalf("expected idx=2, got %d", idx)
	}

	// Initial RS_SCORE >= 10 scan -> [1, 3]
	predR10 := MakePredBytes(RS_SCORE, "10", 10, 0)
	indices, total := queryBinaryClientWithSource(t, socketPath, 99999, relDir, [][]byte{predR10}, 0, 50, SrcMbbsdSR)
	if total != 2 || !reflect.DeepEqual(indices, []int32{1, 3}) {
		t.Fatalf("initial score=10 mismatch: total=%d indices=%v", total, indices)
	}
	missesAfterInit := svc.misses.Load()

	// Push recno 2 from 5 -> 12 using LEGACY currboard ("TestBoard") hint, and boo recno 1 from 10 -> 8 using relDir.
	overwriteFileheaderRatingOnDisk(t, dirPath, 2, 12)
	sendHintCommentClient(t, socketPath, 99999, "TestBoard", 2, 12)
	overwriteFileheaderRatingOnDisk(t, dirPath, 1, 8)
	sendHintCommentClient(t, socketPath, 99999, relDir, 1, 8)

	// Within grace window: must be a CACHE HIT (0 new full scans) AND already reflect [2, 3]!
	indices2, total2 := queryBinaryClientWithSource(t, socketPath, 99999, relDir, [][]byte{predR10}, 0, 50, SrcMbbsdSR)
	if total2 != 2 || !reflect.DeepEqual(indices2, []int32{2, 3}) {
		t.Fatalf("in-place score update mismatch: total=%d indices=%v, want [2 3]", total2, indices2)
	}
	if svc.misses.Load() != missesAfterInit {
		t.Fatalf("expected 0 misses during srexpire-grace, got %d -> %d", missesAfterInit, svc.misses.Load())
	}

	// Verify O(1) aidByRec updated cached fhBytes score for recno 2 (even though AID was cached with bid=0 and hint passed "TestBoard").
	_, fh2, err := svc.QueryAID(dirPath, 0, aidu2, 0)
	if err != nil || FileheaderScore(&fh2) != 12 {
		t.Fatalf("expected cached AID fh score=12, got %d (err=%v)", FileheaderScore(&fh2), err)
	}

	// Now simulate an UNHINTED score reset on recno 3 (20 -> 0 on disk, e.g. BM reset):
	overwriteFileheaderRatingOnDisk(t, dirPath, 3, 0)

	// Wait for srexpire-grace (250ms) to expire -> next query must rescan and return [2]!
	time.Sleep(300 * time.Millisecond)
	indices3, total3 := queryBinaryClientWithSource(t, socketPath, 99999, relDir, [][]byte{predR10}, 0, 50, SrcMbbsdSR)
	if total3 != 1 || !reflect.DeepEqual(indices3, []int32{2}) {
		t.Fatalf("after grace expiry expected [2], got total=%d indices=%v", total3, indices3)
	}
	if svc.misses.Load() != missesAfterInit+1 {
		t.Fatalf("expected 1 rescan miss after grace expiry, got %d -> %d", missesAfterInit, svc.misses.Load())
	}
}

func TestPositiveAIDCacheSurvivesNewPostsAndSharesAcrossBid(t *testing.T) {
	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "run", "search.svc.sock")
	boardDir := filepath.Join(tmpDir, "boards", "C", "C_Chat")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	relDir := filepath.Join("boards", "C", "C_Chat", ".DIR")

	if err := AppendTestFileheader(dirPath, "M.1700000001.A.001", "u1", "post 1", 0, 0, 0); err != nil {
		t.Fatalf("append 1: %v", err)
	}
	if err := AppendTestFileheader(dirPath, "M.1700000002.A.002", "u2", "post 2", 0, 0, 0); err != nil {
		t.Fatalf("append 2: %v", err)
	}

	svc := newService(tmpDir, socketPath, nil)
	go func() { _ = svc.Start() }()
	defer svc.Stop()
	for i := 0; i < 50 && !IsSocketOccupied(socketPath); i++ {
		time.Sleep(10 * time.Millisecond)
	}

	aidu1 := (uint64(1700000001) << 12) | 0x001
	// 1. Query with bid=0 (mbbsd aids.c): 1 miss
	if idx := queryAIDClientWithSource(t, socketPath, 0, relDir, aidu1, 0, SrcMbbsdHash); idx != 1 {
		t.Fatalf("expected 1, got %d", idx)
	}
	missesAfterFirst := svc.aidMisses.Load()
	hitsAfterFirst := svc.aidHits.Load()

	// 2. Query same AID with bid=13120 (boardd): must share aidCacheKey and HIT!
	if idx := queryAIDClientWithSource(t, socketPath, 13120, relDir, aidu1, 0, SrcBoarddWeb); idx != 1 {
		t.Fatalf("expected 1, got %d", idx)
	}
	if svc.aidHits.Load() != hitsAfterFirst+1 || svc.aidMisses.Load() != missesAfterFirst {
		t.Fatalf("expected cross-bid cache hit: hits=%d misses=%d", svc.aidHits.Load(), svc.aidMisses.Load())
	}

	// 3. Cache a negative lookup for a future AID M.1700000009.A.009
	aiduFuture := (uint64(1700000009) << 12) | 0x009
	if idx := queryAIDClientWithSource(t, socketPath, 0, relDir, aiduFuture, 0, SrcMbbsdHash); idx != 0 {
		t.Fatalf("expected 0 for future AID, got %d", idx)
	}

	// 4. Append new posts to .DIR (including M.1700000009.A.009 at recno 4!)
	if err := AppendTestFileheader(dirPath, "M.1700000005.A.005", "u3", "post 3", 0, 0, 0); err != nil {
		t.Fatalf("append 3: %v", err)
	}
	if err := AppendTestFileheader(dirPath, "M.1700000009.A.009", "u4", "post 4", 0, 0, 0); err != nil {
		t.Fatalf("append 4: %v", err)
	}

	// Positive entry aidu1 MUST hit fast-path immediately without re-verifying disk!
	hitsBeforeGrow := svc.aidHits.Load()
	missesBeforeGrow := svc.aidMisses.Load()
	if idx := queryAIDClientWithSource(t, socketPath, 0, relDir, aidu1, 0, SrcMbbsdHash); idx != 1 {
		t.Fatalf("expected 1 after .DIR grew, got %d", idx)
	}
	if svc.aidHits.Load() != hitsBeforeGrow+1 || svc.aidMisses.Load() != missesBeforeGrow {
		t.Fatalf("expected fast-path hit for positive AID after .DIR grew: hits=%d misses=%d", svc.aidHits.Load(), svc.aidMisses.Load())
	}

	// Negative entry aiduFuture MUST NOT serve stale 0; it must tail-scan [3..4] and find recno 4!
	if idx := queryAIDClientWithSource(t, socketPath, 0, relDir, aiduFuture, 0, SrcMbbsdHash); idx != 4 {
		t.Fatalf("expected tail-scan to find aiduFuture at 4, got %d", idx)
	}

	// 5. Verify HintDelete updates BoardAIDTable in-place without dropping it!
	act := svc.getBoardActivity(dirPath, 13120)
	act.aidQueries.Store(500)
	if tbl := svc.GetOrCreateAIDTable(dirPath, 13120); tbl == nil {
		t.Fatalf("expected BoardAIDTable to be created")
	}
	delConn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial delConn: %v", err)
	}
	var delHint binaryHintReqHeader
	delHint.Magic = SearchHintMagic
	delHint.Type = HintTypeDelete
	delHint.Bid = 13120
	delHint.Recno = 4
	delHint.Aidu = aiduFuture
	copy(delHint.Direct[:], relDir)
	_ = binary.Write(delConn, binary.LittleEndian, &delHint)
	var delStatus int32
	_ = binary.Read(delConn, binary.LittleEndian, &delStatus)
	delConn.Close()

	svc.aidTableMu.Lock()
	tblAfterDel := svc.aidTables[dirPath]
	svc.aidTableMu.Unlock()
	if tblAfterDel == nil {
		t.Fatalf("expected BoardAIDTable to remain cached in-memory after single-post HintDelete")
	}
	if got := tblAfterDel.SearchAID(aiduFuture); got != 0 {
		t.Fatalf("expected deleted AID to be absent from BoardAIDTable, got %d", got)
	}
}

func TestScanScratchPoolConcurrencyAndDefaultGrace(t *testing.T) {
	if DefaultSRExpireGrace != 15*time.Second {
		t.Fatalf("expected DefaultSRExpireGrace=15s, got %v", DefaultSRExpireGrace)
	}

	tmpHome := t.TempDir()
	socketPath := filepath.Join(tmpHome, "search.sock")
	svc := newService(tmpHome, socketPath, nil)
	if svc.srExpireGrace != 15*time.Second {
		t.Fatalf("expected newService default srExpireGrace=15s, got %v", svc.srExpireGrace)
	}

	dirPath := filepath.Join(tmpHome, "boards", "G", "Gossiping", ".DIR")
	if err := os.MkdirAll(filepath.Dir(dirPath), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for i := 1; i <= 200; i++ {
		if err := AppendTestFileheader(dirPath, fmt.Sprintf("M.170000%04d.A.123", i), "tester", fmt.Sprintf("[閒聊] Post %d", i), 0, i%25, 0); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}

	predScore10 := MakePredBytes(RS_SCORE, "10", 10, 0)
	predScore20 := MakePredBytes(RS_SCORE, "20", 20, 0)

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for iter := 0; iter < 20; iter++ {
				res10, total, err := ScanDirRange(dirPath, predScore10, 1, 1)
				if err != nil || total != 200 || len(res10) != 120 {
					t.Errorf("ScanDirRange unexpected: len=%d total=%d err=%v", len(res10), total, err)
					return
				}
				filtered, err := FilterCandidates(dirPath, predScore20, 1, res10)
				if err != nil || len(filtered) != 40 {
					t.Errorf("FilterCandidates unexpected: len=%d err=%v", len(filtered), err)
					return
				}
				rev, revTotal, _, err := ScanDirReverse(dirPath, predScore20, 1, 15, 0)
				if err != nil || revTotal != 40 || len(rev) < 15 || rev[0] <= rev[1] {
					t.Errorf("ScanDirReverse unexpected: len=%d revTotal=%d err=%v", len(rev), revTotal, err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestSanitizePredsCanonicalization(t *testing.T) {
	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "run", "search.svc.sock")
	boardDir := filepath.Join(tmpDir, "boards", "G", "Gossiping")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dirPath := filepath.Join(boardDir, ".DIR")
	relDir := filepath.Join("boards", "G", "Gossiping", ".DIR")

	for i := 1; i <= 10; i++ {
		if err := AppendTestFileheader(dirPath, fmt.Sprintf("M.170000%04d.A.123", i), "u1", fmt.Sprintf("post %d", i), FILE_MARKED, i, i*10); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}

	svc := newService(tmpDir, socketPath, nil)
	go func() { _ = svc.Start() }()
	defer svc.Stop()
	for i := 0; i < 50 && !IsSocketOccupied(socketPath); i++ {
		time.Sleep(10 * time.Millisecond)
	}

	// 1. Seed cache with standard score=2 (keyword="2").
	resBase, totalBase := queryBinaryClient(t, socketPath, 569, relDir, [][]byte{
		MakePredBytes(RS_SCORE, "2", 2, 0),
	}, 0, 100)
	if totalBase != 9 || len(resBase) != 9 {
		t.Fatalf("expected 9 matches for score=2, got total=%d len=%d", totalBase, len(resBase))
	}
	missesAfterSeed := svc.misses.Load()
	if missesAfterSeed != 1 {
		t.Fatalf("expected 1 miss after seeding score=2, got %d", missesAfterSeed)
	}

	// 2. Query "2r5", "+2", "", dirty padding bytes, and duplicate [score=2, score=2r5]:
	// ALL must hit the existing score=2 cache entry with ZERO new misses!
	dirtyPred := MakePredBytes(RS_SCORE, "2r5", 2, 999)
	for i := 69; i < 72 && i < len(dirtyPred); i++ {
		dirtyPred[i] = 0xFF // Simulate uninitialized C struct alignment padding
	}
	variants := [][][]byte{
		{MakePredBytes(RS_SCORE, "2r5", 2, 0)},
		{MakePredBytes(RS_SCORE, "+2", 2, 0)},
		{MakePredBytes(RS_SCORE, "", 2, 0)},
		{dirtyPred},
		{MakePredBytes(RS_SCORE, "2", 2, 0), MakePredBytes(RS_SCORE, "2r5", 2, 0)},
	}
	for idx, preds := range variants {
		res, total := queryBinaryClient(t, socketPath, 569, relDir, preds, 0, 100)
		if total != 9 || !reflect.DeepEqual(res, resBase) {
			t.Fatalf("variant %d mismatch: total=%d res=%v", idx, total, res)
		}
		if svc.misses.Load() != missesAfterSeed {
			t.Fatalf("variant %d bypassed cache! misses=%d want=%d", idx, svc.misses.Load(), missesAfterSeed)
		}
	}

	// 3. Verify RS_MONEY ("50M" vs "") and RS_MARK (with garbage keyword/score) also unify.
	_, totalM1 := queryBinaryClient(t, socketPath, 569, relDir, [][]byte{MakePredBytes(RS_MONEY, "50M", 0, 50)}, 0, 100)
	missesAfterMoney := svc.misses.Load()
	_, totalM2 := queryBinaryClient(t, socketPath, 569, relDir, [][]byte{MakePredBytes(RS_MONEY, "", 77, 50)}, 0, 100)
	if totalM1 != 6 || totalM2 != 6 || svc.misses.Load() != missesAfterMoney {
		t.Fatalf("RS_MONEY canonicalization failed: m1=%d m2=%d misses=%d wantMisses=%d", totalM1, totalM2, svc.misses.Load(), missesAfterMoney)
	}

	_, _ = queryBinaryClient(t, socketPath, 569, relDir, [][]byte{MakePredBytes(RS_MARK, "junk", 42, 99)}, 0, 100)
	missesAfterMark := svc.misses.Load()
	_, _ = queryBinaryClient(t, socketPath, 569, relDir, [][]byte{MakePredBytes(RS_MARK, "", 0, 0)}, 0, 100)
	if svc.misses.Load() != missesAfterMark {
		t.Fatalf("RS_MARK canonicalization failed: misses=%d want=%d", svc.misses.Load(), missesAfterMark)
	}

	if got := FormatPreds(dirtyPred, 1); got != "score=2" {
		t.Fatalf("FormatPreds(dirtyPred) = %q, want %q", got, "score=2")
	}
}
