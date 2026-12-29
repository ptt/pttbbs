// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemontest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"bof-site/fhdr"
	"bof-site/service/gem/legacy"
	"bof/service/gem/client"
	"bof/service/gem/config"
	"bof/service/gem/daemon"
	"bof/service/gem/storage"
)

func TestLinks(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	os.MkdirAll(filepath.Join(home, "etc"), 0755)
	welcome := filepath.Join(home, "etc", "Welcome")
	os.WriteFile(welcome, []byte("old screen"), 0644)
	os.Symlink("/etc/passwd", filepath.Join(home, "etc", "evil"))
	conf := filepath.Join(home, "gem.svc.conf")
	os.WriteFile(conf, []byte("[board Note]\nlinks = etc/\n"), 0644)
	cfg, err := config.Load(conf, home)
	if err != nil {
		t.Fatal(err)
	}
	st, err := storage.Open(storage.Options{Dir: filepath.Join(home, "gem.pebble"), NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sock := filepath.Join(os.TempDir(), fmt.Sprintf("gem-links-%d.sock", os.Getpid()))
	defer os.Remove(sock)
	srv := daemon.New(daemon.Config{BBSHome: home, UnixSocket: sock, LinkFile: cfg.LinkFile,
		Codec: fhdr.Codec{}, Legacy: legacy.NewFiles(home, fhdr.Codec{})}, st)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	c := &client.Client{Socket: sock}
	for _, r := range []string{"Note", "Other"} {
		c.Call("BBS_CREATE_GEM_AREA", "bbs_gem_area", r)
		for _, n := range []string{"W", "E"} {
			if _, _, err := c.Add("file", r, nil, -1, meta(n, "screen "+n), []byte("in gem")); err != nil {
				t.Fatal(err)
			}
		}
	}
	link := func(root, name, target string) error {
		_, err := c.Call("BBS_SET_GEM_LINK", "bbs_gem_area", root, "bbs_gem_file", name, "bbs_target", target)
		return err
	}
	for _, bad := range [][2]string{{"Other", "etc/Welcome"}, {"Note", "bin/mbbsd"}, {"Note", "etc/../bin/x"}} {
		if err := link(bad[0], "W", bad[1]); code(err) != "bbs_gem_link_not_allowed" {
			t.Errorf("SET_LINK %s %s: %v", bad[0], bad[1], err)
		}
	}
	if err := link("Note", "W", "etc/Welcome"); err != nil {
		t.Fatal(err)
	}

	// Kept relative to BBSHOME ("~/").
	if e, _, _ := st.Stat("board:Note", nil, -1, "W"); e.Target != "~/etc/Welcome" {
		t.Fatalf("target %q", e.Target)
	}
	// Links gem.ctl link once made relative to BBSHOME still work.
	if _, err := st.SetLink(storage.Ref{Root: "board:Note", Index: -1, Name: "E"}, "etc/Welcome"); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Get("Note", nil, -1, "E"); err != nil || string(got) != "old screen" {
		t.Fatalf("GET of an old link = %q %v", got, err)
	}

	// Listed and read as the file.
	l, err := c.List("Note", nil, 0, -1)
	if err != nil || l.Records[0].Kind != storage.KindFile || l.Records[0].Bytes != 10 {
		t.Fatalf("LIST: %+v %v", l, err)
	}
	if got, err := c.Get("Note", nil, -1, "W"); err != nil || string(got) != "old screen" {
		t.Fatalf("GET = %q %v", got, err)
	}
	// Written through.
	if _, err := c.Call("BBS_SET_GEM_CONTENT", "bbs_gem_area", "Note", "bbs_gem_file", "W", "content", "new screen"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(welcome); string(got) != "new screen" {
		t.Fatalf("etc/Welcome = %q", got)
	}
	// Copied as its content, never as a link.
	if _, _, err := c.Copy(storage.Ref{Root: "Note", Index: -1, Name: "W"}, "Other", nil, -1, nil); code(err) != "bbs_gem_already_exists" {
		t.Fatalf("COPY over a name: %v", err)
	}
	m := meta("W2", "copy")
	if _, _, err := c.Copy(storage.Ref{Root: "board:Note", Index: -1, Name: "W"}, "Other", nil, -1, &m); err != nil {
		t.Fatal(err)
	}
	if e, _, _ := st.Stat("board:Other", nil, -1, "W2"); e.Kind != storage.KindFile {
		t.Fatalf("copy is a %s", e.Kind)
	}
	if got, _ := c.Get("Other", nil, -1, "W2"); string(got) != "new screen" {
		t.Fatalf("copy = %q", got)
	}
	// Refused when made: out of BBSHOME through a symbolic link, or no file.
	if err := link("Note", "E", "etc/evil"); code(err) != "bbs_gem_link_out_of_bbshome" {
		t.Fatalf("SET_LINK to etc/evil: %v", err)
	}
	if err := link("Note", "E", "etc/none"); code(err) != "bbs_gem_link_target_missing" {
		t.Fatalf("SET_LINK to etc/none: %v", err)
	}
	// One that went out later is not followed.
	os.WriteFile(filepath.Join(home, "etc", "later"), []byte("x"), 0644)
	if err := link("Note", "E", "etc/later"); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(home, "etc", "later"))
	os.Symlink("/etc/passwd", filepath.Join(home, "etc", "later"))
	if got, err := c.Get("Note", nil, -1, "E"); err == nil {
		t.Fatalf("GET through etc/later = %q", got)
	}
}

// IMPORT attach adds a directory of files (e.g. one in etc/ that a link of
// man/ pointed to) to an area, as gem.ctl import -attach does.
func TestImportAttach(t *testing.T) {
	c, home := start(t, storage.Limits{})
	if _, err := c.Call("BBS_CREATE_GEM_AREA", "bbs_gem_area", "Note"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "etc", "screens")
	os.MkdirAll(dir, 0755)
	h := hdr("M.1.A.ABC", "item")
	os.WriteFile(filepath.Join(dir, ".DIR"), h[:], 0644)
	os.WriteFile(filepath.Join(dir, "M.1.A.ABC"), []byte("hello"), 0644)
	if _, err := c.Call("BBS_IMPORT_GEM_AREA", "bbs_gem_area", "Note", "attach", true, "dir", dir); err != nil {
		t.Fatal(err)
	}
	l, err := c.List("Note", nil, 0, -1)
	if err != nil || len(l.Records) != 1 || l.Records[0].Kind != storage.KindDir {
		t.Fatalf("LIST: %+v %v", l, err)
	}
	name := l.Records[0].Meta.Name
	if got, err := c.Get("Note", []string{name}, -1, "M.1.A.ABC"); err != nil || string(got) != "hello" {
		t.Fatalf("GET = %q %v", got, err)
	}
}
