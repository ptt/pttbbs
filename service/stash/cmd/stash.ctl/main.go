// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"bof-site/big5uao"
	"bof/lib/svcctl"
	"bof/lib/svcrpc"
	personclient "bof/service/person/client"
	"bof/service/stash/client"
	"bof/service/stash/config"
	"bof/service/stash/daemon"
)

var defaultBBSHome = "/home/bbs"

func main() {
	bbsHome := flag.String("bbshome", os.Getenv("BBSHOME"), "BBSHOME")
	sock := flag.String("sock", "", "socket path")
	flag.Parse()
	if *bbsHome == "" {
		*bbsHome = defaultBBSHome
	}
	if *sock == "" {
		*sock = daemon.SocketPath(*bbsHome)
	}
	c := client.New(*sock)
	args := flag.Args()
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: stash.ctl <status|get|put|del|list|ls-root|purge|import-home> ...\n  "+svcctl.CommonUsage)
		os.Exit(2)
	}
	if code, done := svcctl.Common(svcctl.Options{Name: "stash.svc", Socket: *sock, Ping: svcrpc.Ping}, args); done {
		os.Exit(code)
	}
	switch args[0] {
	case "status":
		text, err := svcrpc.Status(*sock)
		if err != nil {
			fatalf("%v", err)
		}
		fmt.Print(text)
	case "get":
		if len(args) != 3 {
			fatalf("usage: stash.ctl get <root> <name>")
		}
		item, found, err := c.Get(args[1], args[2])
		if err != nil {
			fatalf("%v", err)
		}
		if !found {
			os.Exit(1)
		}
		fmt.Println(string(item.Value))
	case "put":
		if len(args) < 4 || len(args) > 5 {
			fatalf("usage: stash.ctl put <root> <name> <value> [ttl_sec]")
		}
		var ttl int64
		if len(args) == 5 {
			var err error
			ttl, err = strconv.ParseInt(args[4], 10, 64)
			if err != nil {
				fatalf("bad ttl: %v", err)
			}
		}
		item, err := c.Put(args[1], args[2], []byte(args[3]), ttl, nil)
		if err != nil {
			fatalf("%v", err)
		}
		fmt.Printf("%s updated=%d size=%d\n", item.Name, item.Updated, item.Size)
	case "del":
		if len(args) != 3 {
			fatalf("usage: stash.ctl del <root> <name>")
		}
		deleted, err := c.Delete(args[1], args[2])
		if err != nil {
			fatalf("%v", err)
		}
		fmt.Printf("deleted=%v\n", deleted)
	case "list":
		if len(args) < 2 || len(args) > 4 {
			fatalf("usage: stash.ctl list <root> [prefix] [limit]")
		}
		prefix := ""
		limit := 50
		if len(args) >= 3 {
			prefix = args[2]
		}
		if len(args) == 4 {
			var err error
			limit, err = strconv.Atoi(args[3])
			if err != nil {
				fatalf("bad limit: %v", err)
			}
		}
		items, next, err := c.List(args[1], prefix, "", limit, false)
		if err != nil {
			fatalf("%v", err)
		}
		for _, it := range items {
			fmt.Printf("%s\tsize=%d\tupdated=%d\texpires=%d\n", it.Name, it.Size, it.Updated, it.Expires)
		}
		if next != "" {
			fmt.Printf("next_cursor=%s\n", next)
		}
	case "ls-root":
		if len(args) > 3 {
			fatalf("usage: stash.ctl ls-root [prefix] [limit]")
		}
		prefix := ""
		limit := 50
		if len(args) >= 2 {
			prefix = args[1]
		}
		if len(args) == 3 {
			var err error
			limit, err = strconv.Atoi(args[2])
			if err != nil {
				fatalf("bad limit: %v", err)
			}
		}
		roots, next, err := c.ListRoots(prefix, "", limit)
		if err != nil {
			fatalf("%v", err)
		}
		for _, r := range roots {
			fmt.Printf("%s\tcount=%d\tbytes=%d\n", r.Root, r.Count, r.Bytes)
		}
		if next != "" {
			fmt.Printf("next_cursor=%s\n", next)
		}
	case "purge":
		if len(args) != 2 {
			fatalf("usage: stash.ctl purge <root>")
		}
		n, err := c.Purge(args[1])
		if err != nil {
			fatalf("%v", err)
		}
		fmt.Printf("removed=%d\n", n)
	case "import-home":
		importHome(c, *bbsHome, args[1:])
	default:
		fatalf("unknown command: %s", args[0])
	}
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
		fatalf("unsupported -kind %q (supported: bio, sig, overrides, reject, all)", *kind)
	}
	pc := personclient.New(personclient.SocketPath(bbsHome))
	homeDir := filepath.Join(bbsHome, "home")
	buckets, err := os.ReadDir(homeDir)
	if err != nil {
		fatalf("read %s: %v", homeDir, err)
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

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "stash.ctl: "+format+"\n", args...)
	os.Exit(1)
}
