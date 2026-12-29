// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemontest has the tests of mailbox.svc that need the BBS: its C
// client, its encoding.
package daemontest

import (
	"testing"

	"bof-site/service/mailbox/internal/cmailbox"
	"bof/lib/flags"
	"bof/service/mailbox/client"
)

// The C client (bof/client/mailbox.c) speaks UTF-8 for headers (bof_post_t)
// and converts mail bodies between the storage encoding (Big5-UAO) and UTF-8.
func TestCClient(t *testing.T) {
	e := newBoxEnv(t)
	cmailbox.SetSocket(e.cl.Socket)
	title := "\u4e2d\u6587 \U000F00FF" // UTF-8 with an escaped byte
	m, err := cmailbox.Create("Tester", "Alice", title, 0, 3, []byte("\xa4\xba\xae\x65\n\x80x"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Owner != "Alice" || m.Title != title || m.Money != 3 || m.ID == 0 || m.Modified == 0 ||
		m.Recipient != "Tester" || len(m.Date) != 5 || m.Date[2] != '/' {
		t.Fatalf("created %+v", m)
	}
	k, err := e.st.Find("Tester", m.File)
	if err != nil || k.Title != "\u4e2d\u6587 \U000F00FF" {
		t.Fatalf("kept %+v %v", k, err)
	}
	if _, data, err := cmailbox.Get("Tester", m.File); err != nil || string(data) != "\xa4\xba\xae\x65\n\x80x" {
		t.Errorf("get: %q %v", data, err)
	}

	// mbbsd marks it, sending back the title it got: kept as it is.
	m2, err := cmailbox.Edit("Tester", m.File, m.Owner, m.Title, flags.PrivateMessageBBSMarked, 3, nil)
	if err != nil || m2.Title != title || m2.Filemode != flags.PrivateMessageBBSMarked {
		t.Fatalf("edit: %+v %v", m2, err)
	}
	if m3, err := cmailbox.Edit("Tester", m.File, "Bob", "new", 0, 0, []byte("c")); err != nil ||
		m3.Owner != "Bob" || m3.Title != "new" || m3.Bytes != 1 {
		t.Fatalf("edit texts: %+v %v", m3, err)
	}
	es, err := cmailbox.List("Tester", false)
	if err != nil || len(es) != 1 || es[0].File != m.File || es[0].Title != "new" {
		t.Fatalf("list: %+v %v", es, err)
	}
}

// A title that is longer than fileheader_t and that Big5 cannot say whole:
// the C client returns it whole in UTF-8, and a mark with mbbsd's cut title
// keeps it whole.
func TestCClientKeepsWhole(t *testing.T) {
	e := newBoxEnv(t)
	cmailbox.SetSocket(e.cl.Socket)
	long := ""
	for i := 0; i < 40; i++ {
		long += "\u4e2d"
	}
	m, err := e.cl.Create("Tester", "", "Tester", client.Texts{Owner: "x", Title: long + "\U0001F600"}, []byte("c"), nil)
	if err != nil {
		t.Fatal(err)
	}
	es, err := cmailbox.List("Tester", false)
	if err != nil || len(es) != 1 || es[0].Title != long+"\U0001F600" {
		t.Fatalf("list: %+v %v", es, err)
	}
	if _, err := cmailbox.Edit("Tester", m.File, es[0].Owner, long[:32*3], flags.PrivateMessageBBSMarked, 0, nil); err != nil {
		t.Fatal(err)
	}
	if k, _ := e.st.Find("Tester", m.File); k == nil || k.Title != long+"\U0001F600" || !k.Marked {
		t.Errorf("kept %+v", k)
	}
}
