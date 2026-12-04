// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"pttbbs/bbs"
	"pttbbs/readmark/marks"
	"pttbbs/readmark/store"
)

// exportBRC3 writes the read marks of people back as their .brc3, to go
// back from readmark.svc to brc.c (readmark_percent lowered). brc.c holds
// less: past 80 posts a board, older ones count read (marks.ToBRC3).
func exportBRC3(c client, bbsHome string, args []string) error {
	fs := flag.NewFlagSet("export-brc3", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "convert, but write nothing")
	brcstore := fs.String("brcstore", "", "the brcstore directory (default: $BBSHOME/brcstore)")
	percent := fs.Int("percent", -1, "the people of readmark_percent N: usernum % 100 < N")
	all := fs.Bool("all", false, "every account")
	fs.Parse(args)
	if *brcstore == "" {
		*brcstore = filepath.Join(bbsHome, "brcstore")
	}
	modes := 0
	for _, on := range []bool{*percent >= 0, *all, fs.NArg() > 0} {
		if on {
			modes++
		}
	}
	if modes != 1 || *percent > 100 {
		return errors.New("give one of -percent N (0-100), -all or userids")
	}
	// The C helpers (board .DIR, BRCSTORE_DIR) take paths relative to it.
	if err := os.Chdir(bbsHome); err != nil {
		return err
	}
	shm, err := bbs.AttachSHM()
	if err != nil {
		return err
	}
	ids := fs.Args()
	if *percent >= 0 || *all {
		for uid := 1; ; uid++ {
			id, err := shm.GetUserID(uid)
			if err != nil {
				break
			}
			if id != "" && (*all || uid%100 < *percent) {
				ids = append(ids, id)
			}
		}
	}

	expire := uint32(0)
	if now := time.Now().Unix(); now > store.Keep {
		expire = uint32(now - store.Keep)
	}
	posts := boardPosts(shm)
	done, skipped, failed := 0, 0, 0
	start := time.Now()
	fmt.Fprintf(os.Stderr, "%d users\n", len(ids))
	for i, id := range ids {
		if i > 0 && i%1000 == 0 {
			fmt.Fprintf(os.Stderr, "%d/%d users (%d written, %d without marks, %d failed, %s)\n",
				i, len(ids), done, skipped, failed, time.Since(start).Round(time.Second))
		}
		if !store.ValidUser(id) {
			continue
		}
		p, err := c.call(fmt.Sprintf("LOAD %s 0\n", id), nil)
		var boards []marks.Board
		if err == nil {
			boards, err = marks.Decode(p)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", id, err)
			failed++
			continue
		}
		data := marks.ToBRC3(boards, posts, expire)
		if len(data) == 0 {
			skipped++ // nothing read: the .brc3 there, if any, is kept
			continue
		}
		path := brc3Path(bbsHome, *brcstore, id)
		if !*dryRun {
			err = writeAs(path, data)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", id, err)
			failed++
			continue
		}
		done++
	}
	verb := "wrote"
	if *dryRun {
		verb = "would write"
	}
	fmt.Printf("%s %d .brc3, %d users without marks, %d failed in %s\n", verb, done, skipped, failed,
		time.Since(start).Round(time.Second))
	if failed > 0 {
		return fmt.Errorf("%d failed", failed)
	}
	return nil
}

// boardPosts returns the posts of a board, newest first, read once each.
func boardPosts(shm *bbs.SHMClient) func(bid uint32) []marks.Post {
	cache := map[uint32][]marks.Post{}
	return func(bid uint32) []marks.Post {
		if ps, ok := cache[bid]; ok {
			return ps
		}
		var ps []marks.Post
		if b, ok := shm.GetBoardByBID(int(bid)); ok {
			if pts, err := bbs.BoardPostTimes(b.BrdName); err == nil {
				// .DIR is not quite in order (posts at the bottom repeat).
				sort.SliceStable(pts, func(i, j int) bool { return pts[i].Create > pts[j].Create })
				for _, p := range pts {
					if n := len(ps); n == 0 || ps[n-1].Create != p.Create {
						ps = append(ps, marks.Post{Create: p.Create, Modified: p.Modified})
					}
				}
			}
		}
		cache[bid] = ps
		return ps
	}
}

// brc3Path is the .brc3 that brc.c reads for id: the one there (brcstore
// first), else in brcstore if it is used, else in the home.
func brc3Path(bbsHome, brcstore, id string) string {
	if files, _ := brc3Files(bbsHome, brcstore, []string{id}); len(files[strings.ToLower(id)]) > 0 {
		return files[strings.ToLower(id)][0]
	}
	if exists(brcstore) {
		stored, _ := bbs.BRCPaths(id)
		if !filepath.IsAbs(stored) {
			stored = filepath.Join(bbsHome, stored)
		}
		return stored
	}
	return homeFile(bbsHome, id, ".brc3")
}

// writeAs replaces path by data (a temporary file renamed over it), owned
// as its directory.
func writeAs(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.export.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if st, err := os.Stat(dir); err == nil {
		if s, ok := st.Sys().(*syscall.Stat_t); ok {
			os.Lchown(tmp, int(s.Uid), int(s.Gid))
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
