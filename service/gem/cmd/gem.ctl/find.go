// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"

	"bof/service/gem/storage"
)

// findContent: gem.ctl find-content <backup_dir|data_dir> <hash>..., the
// places of the files with these contents (e.g. those an upgrade logged as
// missing).
func findContent(args []string) int {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: gem.ctl find-content <backup_dir|data_dir> <hash>...")
		return 2
	}
	set := map[storage.BlobID]bool{}
	for _, a := range args[1:] {
		b, err := hex.DecodeString(strings.TrimSpace(a))
		var h storage.BlobID
		if err != nil || len(b) != len(h) {
			return fail(fmt.Errorf("bad hash %q (64 hex digits)", a))
		}
		copy(h[:], b)
		set[h] = true
	}
	st, err := openSource(args[0])
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	seen := map[storage.BlobID]bool{}
	err = st.FindBlobs(set, func(places []storage.Place, e *storage.Entry) error {
		seen[e.Blob] = true
		if len(places) == 0 {
			fmt.Fprintf(out, "%s\t(in no area)\t%s\t%s\n", e.Blob, e.Name(), utf8ToTerm(e.Meta.Title))
		}
		for _, pl := range places {
			p := strings.Join(append(slices.Clone(pl.Path), e.Name()), "/")
			fmt.Fprintf(out, "%s\t%s %s\t%s\n", e.Blob, pl.Root, p, utf8ToTerm(e.Meta.Title))
		}
		return nil
	})
	if err != nil {
		return fail(err)
	}
	for _, a := range args[1:] {
		b, _ := hex.DecodeString(strings.TrimSpace(a))
		var h storage.BlobID
		copy(h[:], b)
		if !seen[h] {
			fmt.Fprintf(out, "%s\t(no file has it)\n", h)
			seen[h] = true
		}
	}
	return 0
}
