// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"errors"
	"net"
	"path/filepath"
	"reflect"
	"testing"

	"bof/lib/svcmsg"
	"bof/service/person/client"
)

func recoverServer() (*Server, *[]Mail) {
	s, _, _ := testServer()
	var mails []Mail
	s.Mail = func(m Mail) error {
		mails = append(mails, m)
		return nil
	}
	s.Delay = func() {}
	s.Accounts = func(email string) ([]Account, error) {
		if email != "a@example.com" {
			return nil, nil
		}
		return []Account{{1, "alice", true, false}, {2, "old", false, false},
			{3, "gone", true, true}, {4, "alice2", true, false}}, nil
	}
	return s, &mails
}

func TestRecover(t *testing.T) {
	s, mails := recoverServer()
	id, err := s.Recover("1.2.3.4", "ALICE", "a@example.com")
	if err != nil || len(*mails) != 1 || (*mails)[0].IP != "1.2.3.4" {
		t.Fatalf("recover %v %+v", err, *mails)
	}
	c, err := s.Check(id, (*mails)[0].Code, false)
	if err != nil || c.Purpose != "recover" || c.Person != 1 {
		t.Fatalf("check %+v %v", c, err)
	}
	// An email no longer current still recovers; deleted accounts do not.
	if _, err := s.Recover("", "old", "a@example.com"); err != nil || len(*mails) != 2 {
		t.Fatalf("old email %v", err)
	}
	for _, c := range [][2]string{{"gone", "a@example.com"}, {"alice", "b@example.com"}, {"nobody", "a@example.com"}} {
		id, err := s.Recover("", c[0], c[1])
		if err != nil || id == "" {
			t.Fatalf("%v: %v (the reply must be the same)", c, err)
		}
		if len(*mails) != 2 {
			t.Fatalf("%v mailed", c)
		}
		for i := 0; i < recoverTries-1; i++ {
			if _, err := s.Check(id, "v6anything", false); !errors.Is(err, ErrWrongCode) {
				t.Fatalf("%v: %v", c, err)
			}
		}
		if _, err := s.Check(id, "v6anything", false); !errors.Is(err, ErrTooManyTry) {
			t.Fatalf("%v: 3 tries: %v", c, err)
		}
	}
}

func TestForgotID(t *testing.T) {
	s, mails := recoverServer()
	if err := s.ForgotID("", "a@example.com"); err != nil || len(*mails) != 1 {
		t.Fatalf("forgot %v", err)
	}
	if got := (*mails)[0].Names; !reflect.DeepEqual(got, []string{"alice", "alice2"}) {
		t.Fatalf("names %v", got)
	}
	if err := s.ForgotID("", "b@example.com"); err != nil || len(*mails) != 1 {
		t.Fatalf("no accounts: %v %d", err, len(*mails))
	}
}

func TestPersonAccounts(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "p.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, _ := l.Accept()
		svcmsg.Read(bufio.NewReader(c), 1000)
		m := client.Fields("blocked", 0, "id", 1, "name", "alice", "time", 100, "current", 1, "deleted", 0,
			"id", 3, "name", "gone", "time", 200, "current", 0, "deleted", 1)
		c.Write(svcmsg.Encode("OK", m))
		c.Close()
	}()
	got, err := PersonAccounts(sock)("a@example.com")
	want := []Account{{1, "alice", true, false}, {3, "gone", false, true}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
}
