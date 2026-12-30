// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"bof/lib/svcmsg"
	"bof/service/nest/protocol"
)

// Layout of boardheader_t (include/pttstruct.h) that import-board --all
// reads: sizeof(boardheader_t) and brdname[BRDNAME_SIZE].
const (
	brdRecordSize = 256
	brdNameLen    = 13
)

// boardsToImport returns the boards in the .BRD at brdPath that have posts
// of their own to import, in .BRD order: not empty (deleted) slots, and
// with a .DIR under bbsHome/boards (group boards have none).
func boardsToImport(bbsHome, brdPath string) (boards, skipped []string, err error) {
	data, err := os.ReadFile(brdPath)
	if err != nil {
		return nil, nil, err
	}
	for off := 0; off+brdRecordSize <= len(data); off += brdRecordSize {
		rec := data[off : off+brdRecordSize]
		name := string(rec[:brdNameLen])
		if i := strings.IndexByte(name, 0); i >= 0 {
			name = name[:i]
		}
		if name == "" {
			continue
		}
		if !hasDir(bbsHome, name) {
			skipped = append(skipped, name)
			continue
		}
		boards = append(boards, name)
	}
	return boards, skipped, nil
}

// hasDir tells whether board has a .DIR (setbpath: boards/<c>/<board>).
func hasDir(bbsHome, board string) bool {
	for _, dir := range []string{
		filepath.Join(bbsHome, "boards", board[:1], board),
		filepath.Join(bbsHome, "boards", board),
	} {
		if fi, err := os.Stat(filepath.Join(dir, ".DIR")); err == nil && fi.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// formatProgress formats one progress update; omits "/total (%)" when total is unknown.
func formatProgress(prefix, phase string, current, total int64) string {
	label := prefix
	if phase != "" {
		label += phase + ": "
	}
	if total > 0 {
		return fmt.Sprintf("\r%s%d/%d (%d%%)", label, current, total, current*100/total)
	}
	if label == "" {
		label = "scanned "
	}
	return fmt.Sprintf("\r%s%d", label, current)
}

// watch is a command that tells how far it is, shown on out (after prefix)
// with the problems it had; with out nil (several boards at once) nothing is.
func watch(prefix string, out io.Writer, cmd string, kv ...any) (svcmsg.Msg, error) {
	var lastPhase string
	m, err := nest().WatchPhase(func(phase string, current, total int64) {
		if out == nil {
			return
		}
		if phase != "" && lastPhase != "" && phase != lastPhase {
			io.WriteString(out, "\n")
		}
		lastPhase = phase
		io.WriteString(out, formatProgress(prefix, phase, current, total))
	}, cmd, kv...)
	if out != nil {
		for _, p := range m.Texts("problem") {
			fmt.Fprintf(out, "\n[!] Error: %s", p)
		}
		fmt.Fprintln(out)
	}
	if err == io.EOF {
		err = errors.New("connection closed prematurely by nest.svc (service crashed or stopped)")
	}
	return m, err
}

// seconds is how long a command took.
func seconds(m svcmsg.Msg) string { return fmt.Sprintf("%.2f", float64(m.Int("ms"))/1000) }

// importBoard imports a board (the fields kv of BBS_IMPORT_BOARD) and returns
// what tells the result, with the problems if watch did not show them.
func importBoard(prefix string, out io.Writer, dryRun bool, kv ...any) (report func(io.Writer), err error) {
	m, err := watch(prefix, out, protocol.CmdBBSImportBoard, kv...)
	if err != nil {
		return nil, err
	}
	return func(w io.Writer) {
		if out == nil {
			for _, p := range m.Texts("problem") {
				fmt.Fprintf(w, "[!] Error: %s\n", p)
			}
		}
		format := "[+] Migration completed in %ss:\n    Posts imported:     %d\n    Comments imported:  %d\n    Crossposts logged:  %d\n    Errors encountered: %d\n"
		if dryRun {
			format = "[+] Dry-run simulation completed in %ss:\n    Posts parsed:       %d\n    Comments parsed:    %d\n    Crossposts found:   %d\n    Errors encountered: %d\n"
		}
		fmt.Fprintf(w, format, seconds(m), m.Int("posts"), m.Int("comments"), m.Int("crossposts"), m.Int("errors"))
		fmt.Fprintf(w, "    Deleted posts:      %d imported, %d marked deleted\n", m.Int("deleted"), m.Int("deleted_marked"))
		if n := m.Int("missing_files"); n != 0 {
			fmt.Fprintf(w, "    Without a file:     %d records skipped\n", n)
		}
	}, nil
}

// eachBoard runs run for each of boards, jobs boards at a time, and returns
// the boards that failed. With one job, run shows the progress of each
// board on out (with prefix) as it goes; with more, out is nil and the
// report that run returns is shown when the board is done.
func eachBoard(boards []string, jobs int, run func(board, prefix string, out io.Writer) (report func(io.Writer), err error)) []string {
	var failed []string
	if jobs <= 1 {
		for i, board := range boards {
			prefix := fmt.Sprintf("[%d/%d] %s: ", i+1, len(boards), board)
			fmt.Print(prefix)
			report, err := run(board, prefix, os.Stdout)
			if err != nil {
				fmt.Printf("[!] %s: %v\n", board, err)
				failed = append(failed, board)
				continue
			}
			report(os.Stdout)
		}
		return failed
	}

	var mu sync.Mutex // guards done, failed and stdout
	done := 0
	next := make(chan string)
	var wg sync.WaitGroup
	for j := 0; j < jobs; j++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for board := range next {
				report, err := run(board, "", nil)
				mu.Lock()
				done++
				if err != nil {
					fmt.Printf("[%d/%d] %s: [!] %v\n", done, len(boards), board, err)
					failed = append(failed, board)
				} else {
					fmt.Printf("[%d/%d] %s:\n", done, len(boards), board)
					report(os.Stdout)
				}
				mu.Unlock()
			}
		}()
	}
	for _, board := range boards {
		next <- board
	}
	close(next)
	wg.Wait()
	return failed
}

// linkCrossposts asks nest.svc to link the imported copies to their
// sources and shows what it did.
func linkCrossposts() error {
	m, err := ask(protocol.CmdBBSLinkCrossposts)
	if err != nil {
		return err
	}
	fmt.Printf("[+] Crossposts of %d copies: %d added, %d merged with cplog records, %d linked already, %d pending (source not found)\n",
		m.Int("origins"), m.Int("added"), m.Int("merged"), m.Int("linked"), m.Int("pending"))
	return nil
}

// fixCommunityPublished asks nest.svc to move the creation time of the
// communities (all if none) back to their oldest post, and shows what it did.
func fixCommunityPublished(names ...string) error {
	m, err := ask(protocol.CmdBBSFixCommunityPublished, "community_name", names)
	if err != nil {
		return err
	}
	fmt.Printf("[+] Creation time of %d communities checked, %d moved back to their oldest post\n", m.Int("checked"), m.Int("fixed"))
	return nil
}
