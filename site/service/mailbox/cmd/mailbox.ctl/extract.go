// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	mbhomes "bof-site/service/mailbox/homes"
	"bof/service/mailbox/store"
)

// extractBackup writes a mailbox of a backup as a home has it (.DIR and
// the mail files), or lists the mailboxes: read only, without mailbox.svc.
func extractBackup(args []string) int {
	fset := flag.NewFlagSet("extract-backup", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: mailbox.ctl extract-backup [-o DIR] [-trash] [-published N] <id> <backup_dir>")
		fmt.Fprintln(fset.Output(), "       mailbox.ctl extract-backup -list [id] <backup_dir>")
		fset.PrintDefaults()
	}
	out := fset.String("o", "", "output `dir`, new or empty (default ./<id>, or ./<id>.trash)")
	trash := fset.Bool("trash", false, "the trash of the mailbox instead")
	published := fset.Uint("published", 0, "the account of the id (as -list shows), if it had several (default the last)")
	list := fset.Bool("list", false, "list the mailboxes of the backup (or of id) instead")
	pos, err := parse(fset, args)
	if err != nil {
		return 2
	}
	if (*list && len(pos) != 1 && len(pos) != 2) || (!*list && len(pos) != 2) {
		fset.Usage()
		return 2
	}
	id, dir := "", pos[len(pos)-1]
	if len(pos) == 2 {
		id = pos[0]
		if !store.ValidMailbox(id) {
			return fail(fmt.Errorf("bad id %q", id))
		}
	}
	st, err := store.Open(store.Options{Dir: dir, ReadOnly: true, Codec: codec})
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	boxes, err := st.Boxes(id)
	if err != nil {
		return fail(err)
	}
	if *list {
		for _, b := range boxes {
			fmt.Printf("%-12s published %d (%s)  %d mails, %d in the trash\n", b.Mailbox, b.Published,
				time.Unix(int64(b.Published), 0).Format("2006-01-02"), b.Mails, b.Trash)
		}
		return 0
	}
	if len(boxes) == 0 {
		return fail(fmt.Errorf("%s: no mailbox in %s", id, dir))
	}
	box := boxes[len(boxes)-1] // by published: the last account
	if *published != 0 {
		found := false
		for _, b := range boxes {
			if b.Published == uint32(*published) {
				box, found = b, true
			}
		}
		if !found {
			return fail(fmt.Errorf("%s: no mailbox of published %d in %s (see -list)", id, *published, dir))
		}
	} else if len(boxes) > 1 {
		fmt.Fprintf(os.Stderr, "%s had %d accounts: taking published %d (see -list, -published)\n", id, len(boxes), box.Published)
	}
	if *out == "" {
		*out = box.Mailbox
		if *trash {
			*out += ".trash"
		}
	}
	if des, err := os.ReadDir(*out); err == nil && len(des) > 0 {
		return fail(fmt.Errorf("%s is not empty", *out))
	}
	start := time.Now()
	n, err := st.Extract(box.Mailbox, box.Published, *trash, *out,
		func(dir string, rs []store.Record) error {
			return os.WriteFile(filepath.Join(dir, ".DIR"), mbhomes.RenderDIR(rs, codec), 0644)
		})
	if err != nil {
		return fail(err)
	}
	what := "mails"
	if *trash {
		what = "mails of the trash"
	}
	fmt.Printf("%d %s of %s written into %s in %v\n", n, what, box.Mailbox, *out, time.Since(start).Round(time.Millisecond))
	return 0
}
