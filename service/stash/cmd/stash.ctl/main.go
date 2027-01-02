// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"bof-site/big5uao"
	"bof-site/term"
	"bof/lib/svcctl"
	personclient "bof/service/person/client"
	"bof/service/stash/client"
	"bof/service/stash/config"
	"bof/service/stash/ctl"
)

var defaultBBSHome = "/home/bbs"

func main() {
	ctl.Main(defaultBBSHome, ctl.Hooks{
		Output: term.OutputHook(false, ""),
		Commands: []svcctl.Command{{
			Name: "import-home",
			Run: func(ctx svcctl.CommandContext, args []string) int {
				importHome(client.New(ctx.Socket), ctx.BBSHome, args)
				return 0
			},
		}},
	})
}

func importHome(c *client.Client, bbsHome string, args []string) {
	fs := flag.NewFlagSet("import-home", flag.ExitOnError)
	kind := fs.String("kind", "bio", "home item to import (bio|sig|overrides|reject|all)")
	overwrite := fs.Bool("overwrite", false, "overwrite existing entries in stash.svc")
	isUTF8 := fs.Bool("utf8", false, "treat home files as UTF-8 instead of Big5/UAO")
	_ = fs.Parse(args)

	switch *kind {
	case "bio", "sig", "overrides", "reject", "all":
	default:
		ctl.Fatalf("unsupported -kind %q (supported: bio, sig, overrides, reject, all)", *kind)
	}
	pc := personclient.New(personclient.SocketPath(bbsHome))
	homeDir := filepath.Join(bbsHome, "home")
	buckets, err := os.ReadDir(homeDir)
	if err != nil {
		ctl.Fatalf("read %s: %v", homeDir, err)
	}

	var imported, skipped, missingPerson, errs int64
	putFile := func(root, name, src string) {
		raw, err := os.ReadFile(src)
		if err != nil {
			if !os.IsNotExist(err) {
				errs++
			}
			return
		}
		if !*overwrite {
			if _, found, err := c.Get(root, name); err == nil && found {
				skipped++
				return
			}
		}
		var val []byte
		if *isUTF8 || utf8.Valid(raw) {
			val = raw
		} else {
			val = []byte(big5uao.DecodeSGR66(raw))
		}
		if len(val) > config.DefaultMaxValueBytes {
			val = val[:config.DefaultMaxValueBytes]
			for len(val) > 0 && !utf8.Valid(val) {
				val = val[:len(val)-1]
			}
		}
		if _, err := c.Put(root, name, val, 0, nil); err != nil {
			errs++
			return
		}
		imported++
	}

	for _, b := range buckets {
		if !b.IsDir() || len(b.Name()) != 1 {
			continue
		}
		users, err := os.ReadDir(filepath.Join(homeDir, b.Name()))
		if err != nil {
			errs++
			continue
		}
		for _, u := range users {
			if !u.IsDir() {
				continue
			}
			userDir := filepath.Join(homeDir, b.Name(), u.Name())
			pid, err := pc.ByName(u.Name())
			if err != nil || pid <= 0 {
				missingPerson++
				continue
			}
			root := fmt.Sprintf("person:%d", pid)
			if *kind == "bio" || *kind == "all" {
				putFile(root, "bio", filepath.Join(userDir, "plans"))
			}
			if *kind == "overrides" || *kind == "all" {
				putFile(root, "bbs_overrides", filepath.Join(userDir, "overrides"))
			}
			if *kind == "reject" || *kind == "all" {
				putFile(root, "bbs_reject", filepath.Join(userDir, "reject"))
			}
			if *kind == "sig" || *kind == "all" {
				entries, err := os.ReadDir(userDir)
				if err != nil {
					errs++
					continue
				}
				for _, e := range entries {
					if e.IsDir() {
						continue
					}
					if n, ok := strings.CutPrefix(e.Name(), "sig."); ok && n != "" {
						putFile(root, "bbs_sig:"+n, filepath.Join(userDir, e.Name()))
					}
				}
			}
		}
	}
	fmt.Printf("imported=%d skipped=%d missing_person=%d errors=%d\n",
		imported, skipped, missingPerson, errs)
}
