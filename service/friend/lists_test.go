// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"bof/service/friend/daemon"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestAllowedUsers(t *testing.T) {
	l := lists{t.TempDir()}
	path := filepath.Join(l.home, "boards/S/Secret/visable")
	put(t, path, "alice\n")
	put(t, filepath.Join(l.home, "boards/v/vip/visable"), "")
	put(t, filepath.Join(l.home, "boards/O/Open/notes"), "")

	text, v, err := l.AllowedUsers("Secret")
	if string(text) != "alice\n" || !v.Exists || v.Size != 6 || err != nil {
		t.Errorf("AllowedUsers = %q %+v %v", text, v, err)
	}
	if got := l.AllowedUsersVersion(" Secret "); got != v {
		t.Errorf("version = %+v, want %+v", got, v)
	}
	os.Chtimes(path, time.Unix(1000, 0), time.Unix(1000, 0))
	if got := l.AllowedUsersVersion("Secret"); got == v || got.ModTime.Unix() != 1000 {
		t.Errorf("version after a change = %+v", got)
	}
	text, v, err = l.AllowedUsers("Open")
	if text != nil || v.Exists || err != nil {
		t.Errorf("AllowedUsers of a board without = %q %+v %v", text, v, err)
	}
	if got := l.CommunitiesWithAllowedUsers(); !slices.Equal(got, []string{"Secret", "vip"}) {
		t.Errorf("CommunitiesWithAllowedUsers = %q", got)
	}

	// One that cannot be read is an error, not an empty list.
	os.Remove(path)
	os.Mkdir(path, 0755)
	if _, _, err := l.AllowedUsers("Secret"); err == nil {
		t.Error("a directory is read as a list")
	}
}

func TestPersonLists(t *testing.T) {
	l := lists{t.TempDir()}
	put(t, filepath.Join(l.home, "home/A/Alice/overrides"), "bob\n")
	put(t, filepath.Join(l.home, "home/A/Alice/reject"), "eve\n")
	put(t, filepath.Join(l.home, "home/b/Bob/alohaed"), "alice\n") // of old
	for _, c := range []struct {
		user string
		list daemon.PersonList
		want string
	}{
		{"Alice", daemon.Friends, "bob\n"}, {"Alice", daemon.Blocked, "eve\n"},
		{"Bob", daemon.LoginAlerts, "alice\n"}, {"Alice", daemon.LoginAlerts, ""},
		{"nobody", daemon.Friends, ""},
	} {
		text, err := l.PersonList(c.user, c.list)
		if string(text) != c.want || err != nil {
			t.Errorf("PersonList(%s, %d) = %q, %v; want %q", c.user, c.list, text, err, c.want)
		}
		if v := l.PersonListVersion(c.user, c.list); v.Exists != (c.want != "") {
			t.Errorf("version of %s, %d = %+v", c.user, c.list, v)
		}
	}
	if _, err := l.PersonList(" ", daemon.Friends); err == nil {
		t.Error("no error for no name")
	}
}
