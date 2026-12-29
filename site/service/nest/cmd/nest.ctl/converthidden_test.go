// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"bytes"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDaemon answers each request line on a socket with replies[line].
func fakeDaemon(t *testing.T, replies map[string]string) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "nest.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	old := *flagSocket
	*flagSocket = sock
	t.Cleanup(func() { *flagSocket = old })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(conn).ReadString('\n')
			r, ok := replies[strings.TrimSpace(line)]
			if !ok {
				r = "ERR unexpected " + line
			}
			conn.Write([]byte(r))
			conn.Close()
		}
	}()
}

func TestConvertHiddenDryRun(t *testing.T) {
	fakeDaemon(t, map[string]string{
		"BBS_CONVERT_HIDDEN_POSTS start 1":  "OK\n",
		"BBS_CONVERT_HIDDEN_POSTS status 0": "OK running 1 10 2 1 0 0 1700000000 0 1 0\n7\tB\tM.1.A.001\tmod1\tt1\n",
		"BBS_CONVERT_HIDDEN_POSTS status 1": "OK done 1 20 3 2 0 1 1700000000 1700000001 2 1\n9\tB\tM.2.A.002\t-\tt2\npost 8: boom\n",
	})
	var out bytes.Buffer
	// The first status (running) answers "status 0", the next "status 1".
	if rc := runConvertHidden([]string{"start", "--dry-run"}, &out, 0); rc != 0 {
		t.Fatalf("rc = %d, out %q", rc, out.String())
	}
	got := out.String()
	for _, want := range []string{"7\tB\tM.1.A.001\tmod1\tt1\n", "9\tB\tM.2.A.002\t-\tt2\n",
		"error: post 8: boom\n", "done: scanned 20 posts, 3 hidden, 2 to convert (dry run), 0 skipped (community locked), 1 failed\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "M.1.A.001") != 1 {
		t.Errorf("listed twice:\n%s", got)
	}
}
