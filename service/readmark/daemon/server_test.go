package daemon

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"pttbbs/readmark/marks"
	"pttbbs/readmark/store"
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
	if s, _ := call(t, sock, "SAVE tester 1 3\n", []byte{1, 2, 3}); s != "ERR malformed" {
		t.Fatalf("malformed: %s", s)
	}
	if s, _ := call(t, sock, "NOPE\n", nil); s != "ERR unknown_command" {
		t.Fatalf("unknown: %s", s)
	}
	if s, _ := call(t, sock, "DELETE tester\n", nil); s != "OK" {
		t.Fatalf("DELETE: %s", s)
	}
}
