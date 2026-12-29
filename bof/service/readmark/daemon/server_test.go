// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"bof/service/readmark/marks"
	"bof/service/readmark/store"
)

func call(t *testing.T, sock, hdr string, payload []byte) (string, []byte) {
	t.Helper()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, hdr)
	c.Write(payload)
	r := bufio.NewReader(c)
	line, _ := r.ReadString('\n')
	f := strings.Fields(line)
	if len(f) == 2 && f[0] == "OK" {
		n, _ := strconv.Atoi(f[1])
		buf := make([]byte, n)
		io.ReadFull(r, buf)
		return "OK", buf
	}
	return strings.TrimSpace(line), nil
}

func TestProtocol(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := NewServer(st)
	sock := filepath.Join(dir, "readmark.svc.sock")
	if err := srv.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	defer srv.Stop()

	if s, _ := call(t, sock, "PING\n", nil); s != "OK" {
		t.Fatalf("PING: %s", s)
	}
	now := uint32(time.Now().Unix())
	p := marks.Encode([]marks.Board{{BID: 3, W: now - 5}})
	if s, _ := call(t, sock, fmt.Sprintf("SAVE tester 1 %d\n", len(p)), p); s != "OK" {
		t.Fatalf("SAVE: %s", s)
	}
	s, got := call(t, sock, "LOAD tester 1\n", nil)
	bs, err := marks.Decode(got)
	if s != "OK" || err != nil || len(bs) != 1 || bs[0].W != now-5 {
		t.Fatalf("LOAD: %s %+v %v", s, bs, err)
	}
	p = marks.Encode([]marks.Board{{BID: 4, W: now - 5}})
	if s, _ := call(t, sock, fmt.Sprintf("SAVE tester 1 %d nosync\n", len(p)), p); s != "OK" {
		t.Fatalf("SAVE nosync: %s", s)
	}
	if s, _ := call(t, sock, "SYNC\n", nil); s != "OK" {
		t.Fatalf("SYNC: %s", s)
	}
	if _, got := call(t, sock, "LOAD tester 1\n", nil); len(got) == 0 {
		t.Fatal("LOAD after nosync: empty")
	} else if bs, _ := marks.Decode(got); len(bs) != 2 {
		t.Fatalf("LOAD after nosync: %+v", bs)
	}
	s, got = call(t, sock, "LOAD_BOARD tester 1 4\n", nil)
	if bs, err := marks.Decode(got); s != "OK" || err != nil || len(bs) != 1 || bs[0].BID != 4 {
		t.Fatalf("LOAD_BOARD: %s %+v %v", s, bs, err)
	}
	if s, got := call(t, sock, "LOAD_BOARD tester 1 99\n", nil); s != "OK" || len(got) != 0 {
		t.Fatalf("LOAD_BOARD none: %s %v", s, got)
	}
	// Boards 1..4: none read, no post, read (W), a post since.
	srv.LastPostTimes = func() []uint32 { return []uint32{now - 5, 0, now - 5, now - 1} }
	if s, got := call(t, sock, "UNREAD_BOARDS tester 1\n", nil); s != "OK" || len(got) != 9 ||
		binary.LittleEndian.Uint32(got[4:]) != 4 || got[8] != 0b1001 {
		t.Fatalf("UNREAD_BOARDS: %s %v", s, got)
	}
	if s, got := call(t, sock, "METRICS\n", nil); s != "OK" || !strings.Contains(string(got), "UNREAD_BOARDS=1") ||
		!strings.Contains(string(got), "SAVE=2 ") || !strings.Contains(string(got), "boards avg=1 max=1") {
		t.Fatalf("METRICS: %s %q", s, got)
	}
	if s, _ := call(t, sock, "SAVE tester 1 3\n", []byte{1, 2, 3}); s != "ERR malformed" {
		t.Fatalf("malformed: %s", s)
	}
	if s, _ := call(t, sock, "NOPE\n", nil); s != "ERR unknown_command" {
		t.Fatalf("unknown: %s", s)
	}
	if s, _ := call(t, sock, "RENAME tester tester2\n", nil); s != "OK" {
		t.Fatalf("RENAME: %s", s)
	}
	if s, _ := call(t, sock, "RENAME tester2\n", nil); s != "ERR bad_request" {
		t.Fatalf("RENAME short: %s", s)
	}
	if s, _ := call(t, sock, "RENAME tester2 tester\n", nil); s != "OK" {
		t.Fatalf("RENAME back: %s", s)
	}
	if s, _ := call(t, sock, "DELETE tester\n", nil); s != "OK" {
		t.Fatalf("DELETE: %s", s)
	}
	s, got = call(t, sock, "BACKUP daily-1\n", nil)
	if s != "OK" || string(got) != filepath.Join(dir, "db", "backup", "daily-1") {
		t.Fatalf("BACKUP: %s %q", s, got)
	}
	if s, _ := call(t, sock, "BACKUP daily-1\n", nil); s != "ERR backup_exists" {
		t.Fatalf("BACKUP again: %s", s)
	}
	if s, _ := call(t, sock, "BACKUP ../x\n", nil); s != "ERR bad_request" {
		t.Fatalf("BACKUP ../x: %s", s)
	}
}

func TestUsec(t *testing.T) {
	if got := usec(1234567 * time.Nanosecond); got != "1.235ms" {
		t.Fatalf("got %q", got)
	}
	if got := usec(8 * time.Microsecond); got != "8us" {
		t.Fatalf("got %q", got)
	}
}
