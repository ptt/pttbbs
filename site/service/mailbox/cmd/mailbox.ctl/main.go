// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// mailbox.ctl talks to the mailboxes of mailbox.svc (CONFIG_MAILBOX): imports
// them from the files, lists and restores mails, checks the database.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"bof-site/siteconst"
	"bof-site/big5uao"
	"bof-site/cbbs"
	"bof-site/fhdr"
	"bof-site/term"
	"bof/lib/flags"
	"bof/lib/svcctl"
	"bof/service/mailbox/client"
	"bof/service/mailbox/store"
	"bof/siteapi"
)

const usage = `Usage: mailbox.ctl [-socket path] [-encoding auto|utf-8|big5] <command> [args...]

Commands:
  ping
  import-all [-j N]              Import every home/*/* with a .DIR (mailboxes
                                 already in mailbox.svc are skipped), with
                                 every mailbox locked meanwhile
  import-all -changed [-j N]     After moving to mailbox.svc, while the site
                                 runs: make every home live (BBS_ENSURE_
                                 MAILBOX), importing those whose .DIR changed
                                 since their import (and, with import_on_use,
                                 those never imported)
  import [-replace] <id>         Import a mailbox from its files
  render <id> | render -all [-j N]
                                 Write .DIR again from the database
  prune-files <id> | -all [-j N]  Remove the mail files of mailboxes (not
                                 .DIR) once mbbsd reads them through the
                                 file cache; only those the database has
  search-mails [flags] [kw...]   Search mails across mailboxes (-creator,
                                 -mailbox, -since, -until, -days, -re,
                                 -title-only, -trash, -delete; -h for all)
  ls [-trash] <id>               List the mails (or the trash)
  cat [-utf8] <id> <M.file>      Print a mail as in the home (-utf8: as kept)
  stat <id>                      Mails, unread, bytes, trash
  trash <id>                     List the trash
  restore <id> <M.file>          Put a mail of the trash back
  purge [-days N] | purge <id> <M.file>
                                 Remove for good what has been in a trash for
                                 more than N days (default 30), or one mail
  mailboxes                      Mailboxes in mailbox.svc
  rename <from> <to>             Rename a mailbox (not its files)
  drop <id>                      Remove a mailbox with its trash for good
                                 (not its files)
  lock <id|-all> [reason]        Refuse changes to a mailbox (or all) until
                                 unlocked; the admin commands still work
  unlock <id|-all>
  locks
  verify [-fix]                  Check references, keys and contents
  status                         the commands done, Pebble's metrics
  stats                          counts of commands and cache writes since the last stats log line
  backup [name|/abs/path]        Pebble checkpoint (default under db/mailbox.db/backup)
  daily-backup [flags] [name]    For cron: checkpoint, copy, verify, prune
                                 ([backup] of etc/mailbox.svc.conf; -h)
  verify-backup <dir>            Check a backup read only
  extract-backup [-o DIR] [-trash] [-published N] <id> <dir>
                                 Write a mailbox of a backup as files (.DIR
                                 and the mails); -list [id] <dir> lists them
  ` + svcctl.Usage + `
  ` + svcctl.StopUsage + `

The database keeps texts in UTF-8. Titles (ls, search-mails but not -tsv),
lock reasons and the keywords of search-mails are converted from and to
Big5 when the locale ($LC_ALL, $LC_CTYPE, $LANG) says Big5, or with
-encoding big5 (otherwise, or with -encoding utf-8: as kept). cat prints
the bytes, not converted.
`

// allBoxes is the mailbox on the wire for an argument: -all is every
// mailbox ("*"); a bare * is refused, as the shell may expand it.
func allBoxes(arg string) (string, bool) {
	switch arg {
	case "-all":
		return "*", true
	case "*":
		fmt.Fprintln(os.Stderr, "mailbox.ctl: use -all for every mailbox")
		return "", false
	}
	return arg, true
}

var (
	cl *client.Client
	// codec is the encodings of the BBS, for what is shown as in the home.
	codec    = fhdr.Codec{StorageUTF8: !cbbs.StorageIsBig5(), MBUTF8: !cbbs.MBIsBig5()}
	termUTF8 bool
)

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "mailbox.ctl: %v\n", err)
	return 1
}

// setTermEncoding sets termUTF8 from -encoding (term.TermIsBig5); the
// database keeps texts in UTF-8.
func setTermEncoding(enc string) error {
	big5, err := term.TermIsBig5(enc, false)
	termUTF8 = !big5
	return err
}

// textToTerm converts UTF-8 (as the database keeps texts) for the terminal.
// Text that is not UTF-8 (e.g. a reason typed in Big5 before) is taken as
// Big5: converted for UTF-8 terminals and shown as it is on Big5 ones.
func textToTerm(s string) string {
	valid := utf8.ValidString(s)
	switch {
	case termUTF8 && !valid:
		return big5uao.Decode([]byte(s))
	case !termUTF8 && valid:
		return string(big5uao.Encode(s))
	}
	return s
}

// fromTerm converts what was typed into UTF-8, as the database keeps
// texts. Only text that is not UTF-8 is taken as Big5, so a locale that
// does not say UTF-8 cannot garble what was typed in UTF-8.
func fromTerm(s string) string {
	if !termUTF8 && !utf8.ValidString(s) {
		return big5uao.Decode([]byte(s))
	}
	return s
}

// parse parses flags anywhere among the arguments and returns the others.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func main() { svcctl.Exit(run()) }

func run() int {
	siteapi.SiteLimits = siteconst.Limits()
	bbsHome := cbbs.BBSHome()
	socket := flag.String("socket", client.Socket(bbsHome), "UNIX socket of the mailboxes of mailbox.svc")
	encoding := flag.String("encoding", "auto", term.EncodingUsage)
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	args := flag.Args()
	if len(args) == 0 {
		flag.Usage()
		return 2
	}
	if err := setTermEncoding(*encoding); err != nil {
		return fail(err)
	}
	cl = &client.Client{Socket: *socket}
	cmd, args := args[0], args[1:]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.Usage = flag.Usage
	need := func(n int) ([]string, bool) {
		pos, err := parse(fs, args)
		if err != nil || len(pos) < n {
			if err == nil {
				flag.Usage()
			}
			return nil, false
		}
		return pos, true
	}

	switch cmd {
	case "restart":
		return svcctl.Main(svcctl.Options{Name: "mailbox.svc", Socket: *socket, Ping: func(s string) error {
			return (&client.Client{Socket: s, Timeout: 5 * time.Second}).Ping()
		}}, args)

	case "stop":
		return svcctl.StopMain(svcctl.Options{Name: "mailbox.svc", Socket: *socket}, args)

	case "ping":
		if err := cl.Ping(); err != nil {
			return fail(err)
		}
		fmt.Println("OK")

	case "import-all":
		jobs := fs.Int("j", 8, "Mailboxes imported at the same time")
		changed := fs.Bool("changed", false, "Make every mailbox live, importing again those changed since")
		if _, ok := need(0); !ok {
			return 2
		}
		if *changed {
			return ensureAll(bbsHome, *jobs)
		}
		unlock, err := lockAll("import-all")
		if err != nil {
			return fail(err)
		}
		defer unlock()
		return importAll(bbsHome, *jobs)

	case "import":
		replace := fs.Bool("replace", false, "Replace what mailbox.svc has")
		pos, ok := need(1)
		if !ok {
			return 2
		}
		n, missing, err := cl.Import(pos[0], *replace, false)
		if err != nil {
			return fail(err)
		}
		fmt.Printf("%s: %d mails, %d missing files\n", pos[0], n, missing)

	case "render":
		all := fs.Bool("all", false, "Every mailbox")
		jobs := fs.Int("j", 8, "Mailboxes rendered at the same time (-all)")
		pos, err := parse(fs, args)
		if err != nil {
			return 2
		}
		if *all {
			if len(pos) != 0 {
				flag.Usage()
				return 2
			}
			return renderAll(*jobs)
		}
		if len(pos) != 1 {
			flag.Usage()
			return 2
		}
		n, restored, err := cl.Render(pos[0])
		if err != nil {
			return fail(err)
		}
		fmt.Printf("%s: %d mails, %d files restored\n", pos[0], n, restored)

	case "prune-files":
		all := fs.Bool("all", false, "Every mailbox")
		jobs := fs.Int("j", 8, "Mailboxes pruned at the same time (-all)")
		pos, err := parse(fs, args)
		if err != nil {
			return 2
		}
		if *all == (len(pos) != 0) || len(pos) > 1 {
			flag.Usage()
			return 2
		}
		boxes := pos
		if *all {
			if boxes, err = cl.Mailboxes(); err != nil {
				return fail(err)
			}
		}
		return pruneFiles(boxes, *jobs)

	case "search-mails":
		return searchMails(args)

	case "ls", "trash":
		trash := fs.Bool("trash", cmd == "trash", "List the trash")
		pos, ok := need(1)
		if !ok {
			return 2
		}
		total, ms, err := cl.List(pos[0], *trash, false, 0, 0)
		if err != nil {
			return fail(err)
		}
		for i, m := range ms {
			printMail(i+1, m, *trash)
		}
		fmt.Printf("%d mails\n", total)

	case "cat":
		asUTF8 := fs.Bool("utf8", false, "As the database keeps it (UTF-8), not as in the home")
		pos, ok := need(2)
		if !ok {
			return 2
		}
		_, data, err := cl.Get(pos[0], pos[1])
		if err != nil {
			return fail(err)
		}
		if !*asUTF8 {
			data = codec.EncodeContent(data)
		}
		os.Stdout.Write(data)

	case "stat":
		pos, ok := need(1)
		if !ok {
			return 2
		}
		st, err := cl.Stat(pos[0])
		if err != nil {
			return fail(err)
		}
		fmt.Printf("mails %d\nunread %d\nbytes %d\ntrash %d\n", st.Mails, st.Unread, st.Bytes, st.Trash)

	case "restore":
		pos, ok := need(2)
		if !ok {
			return 2
		}
		m, err := cl.Restore(pos[0], pos[1])
		if err != nil {
			return fail(err)
		}
		printMail(0, m, false)

	case "purge":
		days := fs.Int("days", 30, "Days in the trash")
		pos, ok := need(0)
		if !ok {
			return 2
		}
		var n int
		var err error
		switch len(pos) {
		case 0:
			n, err = cl.PurgeOlder(*days)
		case 2:
			n, err = cl.Purge(pos[0], pos[1])
		default:
			flag.Usage()
			return 2
		}
		if err != nil {
			return fail(err)
		}
		fmt.Printf("%d purged\n", n)

	case "mailboxes":
		boxes, err := cl.Mailboxes()
		if err != nil {
			return fail(err)
		}
		sort.Strings(boxes)
		for _, b := range boxes {
			fmt.Println(b)
		}

	case "verify":
		fix := fs.Bool("fix", false, "Repair keys and reference counts")
		if _, ok := need(0); !ok {
			return 2
		}
		rep, err := cl.Verify(*fix)
		if err != nil {
			return fail(err)
		}
		for _, p := range rep.Problems {
			fmt.Println(p)
		}
		fmt.Printf("%d records, %d contents, %d problems\n", rep.Records, rep.Blobs, len(rep.Problems))
		if !rep.OK {
			if *fix {
				fmt.Println("FIXED (records whose content is gone stay)")
			} else {
				fmt.Println("PROBLEMS FOUND")
			}
			return 1
		}
		fmt.Println("OK")

	case "rename":
		pos, ok := need(2)
		if !ok {
			return 2
		}
		n, err := cl.Rename(pos[0], pos[1])
		if err != nil {
			return fail(err)
		}
		fmt.Printf("%s -> %s: %d mails\n", pos[0], pos[1], n)

	case "drop":
		pos, ok := need(1)
		if !ok {
			return 2
		}
		n, err := cl.Drop(pos[0])
		if err != nil {
			return fail(err)
		}
		fmt.Printf("%s: %d mails removed\n", pos[0], n)

	case "lock":
		pos, ok := need(1)
		if !ok {
			return 2
		}
		if pos[0], ok = allBoxes(pos[0]); !ok {
			return 2
		}
		if err := cl.Lock(pos[0], fromTerm(strings.Join(pos[1:], " "))); err != nil {
			return fail(err)
		}

	case "unlock":
		pos, ok := need(1)
		if !ok {
			return 2
		}
		if pos[0], ok = allBoxes(pos[0]); !ok {
			return 2
		}
		was, err := cl.Unlock(pos[0])
		if err != nil {
			return fail(err)
		}
		if !was {
			fmt.Printf("%s was not locked\n", pos[0])
		}

	case "locks":
		return printLocks()

	case "status", "metrics":
		m, err := cl.Metrics()
		if err != nil {
			return fail(err)
		}
		fmt.Print(m)

	case "stats":
		m, err := cl.Stats()
		if err != nil {
			return fail(err)
		}
		fmt.Print(m)

	case "daily-backup":
		return dailyBackup(bbsHome, args)

	case "extract-backup":
		return extractBackup(args)

	case "verify-backup":
		pos, ok := need(1)
		if !ok {
			return 2
		}
		good, err := verifyBackup(pos[0])
		if err != nil {
			return fail(err)
		}
		if !good {
			fmt.Println("PROBLEMS FOUND")
			return 1
		}
		fmt.Println("OK")

	case "backup":
		name := ""
		if len(args) > 0 {
			name = args[0]
		}
		dir, err := cl.Backup(name)
		if err != nil {
			return fail(err)
		}
		fmt.Println(dir)

	default:
		flag.Usage()
		return 2
	}
	return 0
}

func modeFlags(m uint16) string {
	f := []byte("    ")
	if m&flags.PrivateMessageRead == 0 {
		f[0] = '+'
	}
	if m&flags.PrivateMessageBBSMarked != 0 {
		f[1] = 'm'
	}
	if m&flags.PrivateMessageBBSReplied != 0 {
		f[2] = 'r'
	}
	if m&flags.PrivateMessageBBSMulti != 0 {
		f[3] = '*'
	}
	return string(f)
}

func printMail(i int, m *store.Mail, trash bool) {
	line := fmt.Sprintf("%4d %s %-20s %-13s %5s %8d %s", i, modeFlags(m.Filemode()),
		m.Filename(), textToTerm(m.Owner), m.ListDate(), m.FileSize, textToTerm(m.Title))
	if trash {
		line += fmt.Sprintf("  (deleted %s by %s)", time.Unix(m.DeletedAt, 0).Format("2006-01-02 15:04"), m.DeletedBy)
	}
	fmt.Println(line)
}

// homes lists home/*/* with a .DIR, by name.
func homes(bbsHome string) ([]string, error) {
	dirs, err := filepath.Glob(filepath.Join(bbsHome, "home", "*", "*", ".DIR"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range dirs {
		id := filepath.Base(filepath.Dir(d))
		if store.ValidMailbox(id) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out, nil
}

func importAll(bbsHome string, jobs int) int {
	ids, err := homes(bbsHome)
	if err != nil {
		return fail(err)
	}
	jobs = max(jobs, 1)
	var imported, skipped, orphans, failed, mails, missing, done atomic.Int64
	ch := make(chan string)
	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < jobs; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range ch {
				n, miss, err := cl.Import(id, false, true)
				switch {
				case client.IsCode(err, store.ErrMailboxExists.Code):
					skipped.Add(1)
				case client.IsCode(err, store.ErrNoMailbox.Code):
					orphans.Add(1) // a home without an account
				case err != nil:
					failed.Add(1)
					fmt.Fprintf(os.Stderr, "mailbox.ctl: %s: %v\n", id, err)
				default:
					imported.Add(1)
					mails.Add(int64(n))
					missing.Add(int64(miss))
				}
				if d := done.Add(1); d%1000 == 0 {
					fmt.Fprintf(os.Stderr, "%d/%d mailboxes (%s)\n", d, len(ids), time.Since(start).Round(time.Second))
				}
			}
		}()
	}
	for _, id := range ids {
		ch <- id
	}
	close(ch)
	wg.Wait()
	// The imports commit without a sync.
	if err := cl.Sync(); err != nil {
		return fail(err)
	}
	fmt.Printf("%d mailboxes imported (%d mails, %d missing files), %d skipped, %d without an account, %d failed in %s\n",
		imported.Load(), mails.Load(), missing.Load(), skipped.Load(), orphans.Load(), failed.Load(),
		time.Since(start).Round(time.Second))
	if failed.Load() > 0 {
		return 1
	}
	return 0
}

// ensureAll makes the mailboxes of every home live (store/state.go).
func ensureAll(bbsHome string, jobs int) int {
	ids, err := homes(bbsHome)
	if err != nil {
		return fail(err)
	}
	var imported, orphans, failed, done atomic.Int64
	ch := make(chan string)
	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < max(jobs, 1); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range ch {
				again, err := cl.Ensure(id)
				switch {
				case client.IsCode(err, store.ErrNoMailbox.Code):
					orphans.Add(1)
				case err != nil:
					failed.Add(1)
					fmt.Fprintf(os.Stderr, "mailbox.ctl: %s: %v\n", id, err)
				case again:
					imported.Add(1)
				}
				if d := done.Add(1); d%1000 == 0 {
					fmt.Fprintf(os.Stderr, "%d/%d mailboxes (%s)\n", d, len(ids), time.Since(start).Round(time.Second))
				}
			}
		}()
	}
	for _, id := range ids {
		ch <- id
	}
	close(ch)
	wg.Wait()
	fmt.Printf("%d homes live, %d imported again, %d without an account, %d failed in %s\n",
		len(ids)-int(orphans.Load()+failed.Load()), imported.Load(), orphans.Load(), failed.Load(),
		time.Since(start).Round(time.Second))
	if failed.Load() > 0 {
		return 1
	}
	return 0
}
