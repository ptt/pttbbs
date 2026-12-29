// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bof/lib/flags"
	"bof/service/person/client"
)

func TestClearEmails(t *testing.T) {
	s, f, _ := newServer(t, 3)
	f.slots[0] = fakeRecEmail("alice", 100, "a@x.trash.example")
	f.slots[1] = fakeRecEmail("bob", 200, "b@real.example")
	f.slots[2] = fakeRec("carol", 300)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	out, err := s.ClearEmails([]string{"trash.example"}, true)
	a1, _ := s.Account(1)
	if err != nil || string(out) != "1 alice a@x.trash.example\n" || string(a1.Email) != "a@x.trash.example" {
		t.Fatalf("dry %q %v %q", out, err, a1.Email)
	}
	if out, err = s.ClearEmails([]string{"trash.example"}, false); err != nil || len(out) == 0 {
		t.Fatalf("clear %q %v", out, err)
	}
	if a1, _ = s.Account(1); len(a1.Email) != 0 {
		t.Fatalf("alice %q", a1.Email)
	}
	if a2, _ := s.Account(2); string(a2.Email) != "b@real.example" {
		t.Fatalf("bob changed %q", a2.Email)
	}
}

func TestRestoreSkipsDisposable(t *testing.T) {
	s, f, _ := newServer(t, 1)
	f.slots[0] = fakeRec("alice", 100)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	s.Disposable = func(e string) bool { return e == "a@trash.example" }
	out, err := s.RestoreEmails([]byte("1 a@trash.example\n"), false)
	if err != nil || out != "restored 0 none 1 taken 0 skipped 0\n" {
		t.Fatalf("%q %v", out, err)
	}
	if out, _ = s.RestoreEmails([]byte("1 a@real.example\n"), false); out != "restored 1 none 0 taken 0 skipped 0\n" {
		t.Fatalf("%q", out)
	}
}

// The list goes by its path: the real one (about 110k domains) is larger
// than a message.
func TestClearEmailsLargeList(t *testing.T) {
	s, f, _ := newServer(t, 1)
	f.slots[0] = fakeRecEmail("alice", 100, "a@trash.example")
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for i := 0; i < 120000; i++ {
		fmt.Fprintf(&b, "domain-%06d.example\n", i)
	}
	b.WriteString("trash.example\n")
	list := filepath.Join(t.TempDir(), "disposable_domains")
	os.WriteFile(list, []byte(b.String()), 0644)
	sock := filepath.Join(t.TempDir(), "person.sock")
	if err := s.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	defer s.Stop()
	out, err := client.New(sock).Call("CLEAR_EMAILS", client.Fields("dry", true, "path", list))
	if err != nil || out.Text("text") != "1 alice a@trash.example\n" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestRestoreSkipsUnregistered(t *testing.T) {
	s, f, _ := newServer(t, 1)
	f.slots[0] = fakeRec("back", 100)
	binary.LittleEndian.PutUint32(f.slots[0][24:], 1|flags.PersonBBSNeedsApproval)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.RestoreEmails([]byte("1 a@real.example\n"), false); out != "restored 0 none 0 taken 0 skipped 1\n" {
		t.Fatalf("%q", out)
	}
}
