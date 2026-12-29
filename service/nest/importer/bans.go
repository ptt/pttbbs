// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

// Reads the bans of the boards from the homes: muted/b_<board> in the home
// of a person (mbbsd/acl.c), the time it ends on the first line and the
// reason on the second.

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bof/service/nest/model"
	"bof/service/nest/storage"
)

// MutedFile is the cache of a ban: muted/b_<board> in the home of person.
func MutedFile(bbsHome, person, board string) string {
	return filepath.Join(bbsHome, "home", person[:1], person, "muted", "b_"+board)
}

// ScanMutedBans returns the bans in effect in the homes under bbsHome, of
// the boards lookup knows (by name); skipped counts the others.
func ScanMutedBans(bbsHome string, isBig5 bool, lookup func(board string) (int64, bool)) (bans []storage.CommunityBan, skipped int, err error) {
	files, err := filepath.Glob(filepath.Join(bbsHome, "home", "*", "*", "muted", "b_*"))
	if err != nil {
		return nil, 0, err
	}
	now := time.Now().Unix()
	for _, f := range files {
		person := filepath.Base(filepath.Dir(filepath.Dir(f)))
		board := strings.TrimPrefix(filepath.Base(f), "b_")
		b, ok := readMutedFile(f, isBig5)
		if !ok || b.Expires <= now {
			continue
		}
		cid, ok := lookup(board)
		if !ok {
			skipped++
			continue
		}
		b.CommunityID, b.PersonName = cid, person
		bans = append(bans, b)
	}
	return bans, skipped, nil
}

func readMutedFile(path string, isBig5 bool) (storage.CommunityBan, bool) {
	var b storage.CommunityBan
	fp, err := os.Open(path)
	if err != nil {
		return b, false
	}
	defer fp.Close()
	if fi, err := fp.Stat(); err == nil {
		b.Published = fi.ModTime().Unix()
	}
	sc := bufio.NewScanner(fp)
	if !sc.Scan() {
		return b, false
	}
	exp, err := strconv.ParseInt(strings.TrimSpace(sc.Text()), 10, 64)
	if err != nil || exp <= 0 {
		return b, false
	}
	b.Expires = exp
	if sc.Scan() {
		b.Reason = string(model.Codec(isBig5).ImportContent([]byte(strings.TrimRight(sc.Text(), "\r"))))
	}
	return b, true
}
