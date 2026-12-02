// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package daemon

import (
	"fmt"
	"io"
	"mime"
	"net/mail"
	"strings"
	"testing"

	"pttbbs/big5uao"
)

const testWmsgLog = "作者: Tester\n標題: 熱線記錄\n\n" +
	"\x1b[1;33;46m★Alice\x1b[37;45m 在嗎? \x1b[m [12/02/2026 10:00:00]\n" +
	"To Alice: 在啊 [12/02/2026 10:00:30]\n" +
	"To Bob: <<上站通知>> -- 我來囉！ [12/02/2026 10:01:00]\n" +
	"\x1b[1;33;46m★Bob\x1b[37;45m hi \x1b[m [12/02/2026 10:02:00]\n" +
	"\x1b[1;33;46m★Alice\x1b[37;45m 晚安 \x1b[m [12/02/2026 23:00:00]\n" +
	"broken line [13/45/2026 99:00:00]\n"

func TestSortWmsg(t *testing.T) {
	lines := parseWmsg(testWmsgLog)
	if len(lines) != 5 {
		t.Fatalf("parsed %d lines: %+v", len(lines), lines)
	}
	peers, logs := sortWmsg(lines, "Tester", false)
	if strings.Join(peers, ",") != "Alice,Bob" {
		t.Fatalf("peers = %v", peers)
	}
	want := "Wed Dec  2 10:00:00 2026\n" +
		"Alice:  在嗎?\n" +
		"Tester: 在啊\n" +
		"Wed Dec  2 10:00:30 2026\n\n" +
		"Wed Dec  2 23:00:00 2026\n" +
		"Alice:  晚安\n" +
		"Wed Dec  2 23:00:00 2026\n"
	if logs["Alice"] != want {
		t.Errorf("Alice:\n%s\nwant:\n%s", logs["Alice"], want)
	}
	if want := "Wed Dec  2 10:02:00 2026\nBob:    hi\nWed Dec  2 10:02:00 2026\n"; logs["Bob"] != want {
		t.Errorf("Bob = %q", logs["Bob"])
	}

	_, logs = sortWmsg(lines, "Tester", true)
	if !strings.HasPrefix(logs["Bob"], "To Bob: <<上站通知>>") ||
		!strings.Contains(logs["Bob"], "\x1b[1;33;46m★Bob") {
		t.Errorf("colored Bob = %q", logs["Bob"])
	}
}

func wmsgRequest(user, rcpt, mode, log string) string {
	content := big5uao.Encode(log)
	return fmt.Sprintf("WMSG\nUser: %s\nRcpt: %s\nMode: %s\nLength: %d\n\n%s",
		user, rcpt, mode, len(content), content)
}

func TestWmsgLocal(t *testing.T) {
	s, bbs := newTestServer(t, "127.0.0.1:1")
	startSockets(t, s)

	if got := request(t, s.cfg.OutSocket, wmsgRequest("Tester", "tester.bbs@BBS.example.org", "1", testWmsgLog)); got != "OK\n" {
		t.Fatalf("WMSG = %q", got)
	}
	if len(bbs.mails) != 2 || len(spooled(t, s)) != 0 {
		t.Fatalf("delivered %d, spooled %d", len(bbs.mails), len(spooled(t, s)))
	}
	if m := bbs.mails[0]; m.userid != "Tester" || m.title != "和 Alice 的水球記錄" ||
		!strings.Contains(m.content, "★Alice\x1b[37;45m 在嗎?") {
		t.Errorf("mail = %+v", m)
	}
	for _, bad := range []string{
		wmsgRequest("Tester", "hermit.bbs@bbs.example.org", "1", testWmsgLog), // rejects outside mails
		wmsgRequest("Nobody", "a@example.com", "1", testWmsgLog),
		wmsgRequest("Tester", "a@example.com", "2", testWmsgLog),
		wmsgRequest("Tester", "a@example.com", "0", "nothing\n"),
	} {
		if got := request(t, s.cfg.OutSocket, bad); !strings.HasPrefix(got, "ERR ") {
			t.Errorf("%q = %q", bad, got)
		}
	}
}

func TestWmsgRelay(t *testing.T) {
	relay := newFakeRelay(t)
	s, _ := newTestServer(t, relay.addr())
	startSockets(t, s)

	if got := request(t, s.cfg.OutSocket, wmsgRequest("Tester", "me@example.com", "0", testWmsgLog)); got != "OK\n" {
		t.Fatalf("WMSG = %q", got)
	}
	if n := s.out.flush(); n != 2 {
		t.Fatalf("flush sent %d", n)
	}
	m, err := mail.ReadMessage(strings.NewReader(relay.msgs[0].data))
	if err != nil {
		t.Fatal(err)
	}
	dec := new(mime.WordDecoder)
	if subj, _ := dec.DecodeHeader(m.Header.Get("Subject")); subj != "和 Alice 的水球記錄" {
		t.Errorf("Subject = %q", subj)
	}
	if mt, _, _ := mime.ParseMediaType(m.Header.Get("Content-Type")); mt != "text/plain" {
		t.Errorf("Content-Type = %q", m.Header.Get("Content-Type"))
	}
	b, _ := io.ReadAll(m.Body)
	if len(b) == 0 {
		t.Error("empty body")
	}
}
