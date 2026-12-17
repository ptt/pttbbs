// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// gem.ctl talks to gem.svc: imports and exports gem areas, lists and
// changes them, checks the database.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"pttbbs/bbs"
	"pttbbs/big5uao"
	"pttbbs/gem/client"
	"pttbbs/gem/config"
	"pttbbs/gem/protocol"
	"pttbbs/gem/storage"
	"pttbbs/svcctl"
)

const usage = `Usage: gem.ctl [-socket path] <command> [args...]

A <root> is a gem area: board:<name> (or just the name of the board),
user:<id> (the mail folder of a person) or site (the area of the site).

Commands:
  ping
  roots                              Gem areas in gem.svc
  stat <root>                        Totals of a gem area
  quota <root>                       Quotas of a gem area (0: none)
  ls <root> [path]                   List a directory ("." or empty: the top)
  cat <root> <path/name>             Print a file (as mbbsd gets it: storage encoding)
  index <root>                       Table of contents (what mandex wrote to .index)
  render <root> [path]               The .DIR of a directory, made from the fields
                                     kept (memory encoding), to stdout

gem.svc keeps text in UTF-8 and talks in the encodings of the BBS (files
in the storage encoding, titles in the memory encoding of the site), as cat
prints. Titles (ls, mkdir), the index and the like are converted from and
to the encoding of the terminal when it differs: Big5 when the locale
($LC_ALL, $LC_CTYPE, $LANG) says Big5, else UTF-8, or as -encoding says
(raw: as sent).
  import [-replace] [-dir D] <root>...
  import -attach -dir D <root>       Add D to the area as a directory at its top,
                                     titled "[old dir] <name of D>"
                                     Import from its files (man/boards/<c>/<board>,
                                     home/<c>/<id>/man, man/)
  import-all [-j N] [-replace] [-users]
                                     Import the site, every board under man/boards
                                     and, with -users, every mail folder; then
                                     resolve-links (-no-resolve: not)
  resolve-links [-old-home H,...]    Replace the symbolic links of all areas by what
                                     they point to (shared, copy on write); absolute
                                     targets under BBSHOME or an old BBSHOME
                                     (default /home/bbs) are followed
  export <root> <dir>                Write a gem area as files (new or empty dir)
  mkdir <root> <path> <title>        Add a directory
  add [-name N] [-owner ID] <root> <path> <title> <file|->
                                     Add a file (the bytes of file, or stdin)
  cp [-name N] <root> <path/name> <to_root> <to_path>
                                     Copy (a directory is shared: copy on write)
  mv <root> <path/name> <to_root> <to_path>
  title <root> <path/name> <title>   Change the title shown of an entry
  rename <root> <path/name> <name>   Rename an entry in place (e.g. Note D4C1 SONGO)
  link <root> <path/name> <target>   Make an entry a link to a file of BBSHOME (e.g.
                                     ~/etc/Welcome, or etc/Welcome from BBSHOME),
                                     kept as ~/..., shown and edited as that file;
                                     the board must allow it ([board] links)
  rm <root> <path/name>              Remove for good (a directory with all below it)
  delete [-by ID] <root> <path/name> Move to the trash of the area (as mbbsd deletes)
  trash <root>                       List the trash: name, kind, deleted, by, from
  restore <root> <name>              Move back from the trash where it was
  purge [-days N] | purge <root> <name>
                                     Remove for good from the trash what it has had
                                     for more than N days (default 30), or one entry
  dump [-backup DIR] [-trash] [-raw] [-blob] [root...]
                                     Every entry of the areas (default all) as a line
                                     of JSON, from a backup or a new checkpoint
  prune-missing [-n] [-by ID] [root...]
                                     Move the missing entries (broken links) of the
                                     areas (default all) to their trash; -n: list
  expire [-days N] <root> <path>     Remove for good the files of a directory older
                                     than N days (default 5), e.g. Note SONGO
  rename-root <from> <to>
  lock <root> [reason]               Refuse writes to a gem area (e.g. while restoring)
  lock -all [reason]                 ... to every area (e.g. while upgrading a copy)
  unlock <root> | unlock -all
  locks                              The locked gem areas
  delete-root <root>
  verify [-fix]                      Check reference counts and totals
  pending                            Listings waiting to be freed
  metrics                            Pebble's metrics (levels, compactions, caches)
  compact [index|contents]           Compact now (both by default), e.g. to give
                                     back the space of removed contents at once;
                                     rewrites them (the contents: long, much IO)
  stats                              counts of commands and the file cache since the last stats log line
  backup [name|/abs/path]            Pebble checkpoint (default under db/gem.db/backup)
  daily-backup [-dest DIR] [-keep N] [-keep-local N] [-verify] [-log FILE] [name]
                                     Backup for cron: checkpoint, incremental copy to
                                     -dest, verify, prune old daily-* backups
                                     (defaults from [backup] of gem.svc.conf)
  verify-backup <dir>                Verify a backup read only
  extract-backup [-o DIR] [-trash] <root> <dir> | extract-backup -list <dir>
                                     A gem area of a backup as files (as export), or
                                     the areas of a backup; read only, without gem.svc
  sharing [-same-dirs] <dir>         What a backup shares: listings and contents kept
                                     once for several places (quick); -same-dirs also
                                     finds directories alike (walks all, long)
  convert-plan [-strip-nul] [-filter CMD] [-match RE] [-root A,B]
               [-min-size N] [-max-size N] [-limit N] <backup_dir|data_dir> <patch_dir>
                                     Read a backup while the site runs and keep in a
                                     patch the contents that change (again: goes on,
                                     also on a newer backup); see the RUNBOOK
  convert-apply [-max-entries N] [-pause D] <patch_dir> [<data_dir>]
                                     Put the patch into the database, area by area:
                                     through gem.svc if it runs (reads never wait,
                                     writes only for each commit), else on data_dir
  dedupe-dirs [-n] [-batch N] [-pause D] [<backup_dir|data_dir>]
                                     Merge directories alike (copies pasted in man/)
                                     into shared listings, as a paste in gem.svc
                                     makes them (times of the one kept); through
                                     gem.svc, or -n on a backup
  convert [-strip-nul] [-filter CMD] [-match RE] [-root A,B] [-min-size N]
          [-max-size N] [-max-entries N] [-pause D] [<data_dir>]
                                     convert-plan and convert-apply in one: reads every
                                     content of the database itself (through gem.svc,
                                     or on data_dir), no backup nor patch
  upgrade [-strip-nul] [<data_dir>]  Convert a database of layout 3 (the bytes of the
                                     BBS) to layout 4 (UTF-8, fields of fileheader_t)
                                     in place; gem.svc stopped, after a backup;
                                     again to go on if it stopped
  patch-ls [-root A,B] [-limit N] [-count] <patch_dir> <backup_dir|data_dir>
                                     The files a patch changes, at each place (or
                                     how many per area)
  patch-diff <patch_dir> <backup_dir|data_dir> <root> <path/name>
                                     What a patch changes in one file
  find-content <backup_dir|data_dir> <hash>...
                                     The places of the files with these contents
                                     (e.g. those an upgrade logged as missing)
  ` + svcctl.Usage + `
  ` + svcctl.StopUsage + `
`

var cl *client.Client

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "gem.ctl: %v\n", err)
	return 1
}

func ping(socket string) error {
	return (&client.Client{Socket: socket, Timeout: 5 * time.Second}).Ping()
}

// splitEntry splits "a/b/name" into ([a b], name).
func splitEntry(s string) ([]string, string, error) {
	p, err := storage.SplitPath(s)
	if err != nil {
		return nil, "", err
	}
	if len(p) == 0 {
		return nil, "", fmt.Errorf("%q names no entry", s)
	}
	return p[:len(p)-1], p[len(p)-1], nil
}

// gem.svc talks in the encodings of the BBS: contents in the storage
// encoding (storageBig5), fileheader_t in the memory encoding (mbBig5); the
// terminal takes Big5 or UTF-8 (termBig5, svcctl.TermIsBig5). Text is
// converted only when they differ. What gem.ctl reads from a database
// itself is UTF-8 (utf8ToTerm); siteCodec writes it as the BBS has it.
var (
	storageBig5 = bbs.StorageIsBig5()
	mbBig5      = bbs.MBIsBig5()
	siteCodec   = storage.Codec{StorageUTF8: !storageBig5, MBUTF8: !mbBig5}
	termBig5    bool
)

func textToTerm(b []byte, big5 bool) string {
	switch {
	case big5 && !termBig5:
		return big5uao.Decode(b)
	case !big5 && termBig5 && utf8.Valid(b):
		return string(big5uao.Encode(string(b)))
	}
	return string(b)
}

// What is not in the encoding of the terminal (e.g. Big5 typed under a
// UTF-8 locale) is kept as it is.
func textFromTerm(s string, big5 bool) []byte {
	switch {
	case big5 && !termBig5 && utf8.ValidString(s):
		return big5uao.Encode(s)
	case !big5 && termBig5 && !utf8.ValidString(s):
		return []byte(big5uao.Decode([]byte(s)))
	}
	return []byte(s)
}

// toTerm converts a content (storage encoding) for the terminal.
func toTerm(b []byte) string { return textToTerm(b, storageBig5) }

// hdrToTerm converts a field of fileheader_t for the terminal.
func hdrToTerm(b []byte) string { return textToTerm(b, mbBig5) }

// hdrFromTerm converts what was typed into a field of fileheader_t.
func hdrFromTerm(s string) []byte { return textFromTerm(s, mbBig5) }

// utf8ToTerm converts text kept in a database for the terminal.
func utf8ToTerm(s string) string { return textToTerm([]byte(s), false) }

func title(h *storage.Header) string { return hdrToTerm(h.Title()) }

// homeRelative returns target ("~/..." for BBSHOME, absolute, or relative
// to where gem.ctl runs, usually BBSHOME) relative to BBSHOME.
func homeRelative(bbsHome, target string) (string, error) {
	if rest, ok := strings.CutPrefix(target, "~/"); ok {
		return rest, nil
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	homes := []string{filepath.Clean(bbsHome)}
	if r, err := filepath.EvalSymlinks(bbsHome); err == nil {
		homes = append(homes, r)
	}
	cands := []string{abs}
	if r, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		cands = append(cands, filepath.Join(r, filepath.Base(abs)))
	}
	for _, c := range cands {
		for _, h := range homes {
			if rel, err := filepath.Rel(h, c); err == nil && rel != "." && !strings.HasPrefix(rel, "../") && rel != ".." {
				return rel, nil
			}
		}
	}
	return "", fmt.Errorf("%s is not under BBSHOME (%s)", target, bbsHome)
}

func main() { svcctl.Exit(run()) }

func run() int {
	bbsHome := os.Getenv("BBSHOME")
	if bbsHome == "" {
		bbsHome = bbs.BBSHome()
	}
	socket := flag.String("socket", config.Socket(bbsHome), "UNIX socket of gem.svc")
	encoding := flag.String("encoding", "auto", svcctl.EncodingUsage)
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	args := flag.Args()
	if len(args) == 0 {
		flag.Usage()
		return 2
	}
	var encErr error
	if termBig5, encErr = svcctl.TermIsBig5(*encoding, storageBig5); encErr != nil {
		return fail(encErr)
	}
	cl = &client.Client{Socket: *socket}
	cmd, args := args[0], args[1:]
	// nargs checks the count of arguments (max < 0: no limit); extra ones
	// are refused, not ignored.
	nargs := func(min, max int) bool {
		if len(args) >= min && (max < 0 || len(args) <= max) {
			return true
		}
		badArgs(cmd, len(args), min, max)
		return false
	}
	need := func(n int) bool { return nargs(n, n) }

	switch cmd {
	case "restart":
		return svcctl.Main(svcctl.Options{Name: "gem.svc", Socket: *socket, Ping: ping}, args)

	case "stop":
		return svcctl.StopMain(svcctl.Options{Name: "gem.svc", Socket: *socket}, args)

	case "ping":
		if !need(0) {
			return 2
		}
		if err := cl.Ping(); err != nil {
			return fail(err)
		}
		fmt.Println("PONG")

	case "roots":
		if !need(0) {
			return 2
		}
		r, err := cl.Do("ROOTS")
		if err != nil {
			return fail(err)
		}
		lines, err := r.Lines(int(r.Int(0)))
		r.Close()
		if err != nil {
			return fail(err)
		}
		sort.Strings(lines)
		for _, l := range lines {
			fmt.Println(l)
		}

	case "stat":
		if !need(1) {
			return 2
		}
		w, err := cl.Simple("STAT " + args[0])
		if err != nil {
			return fail(err)
		}
		fmt.Printf("files=%s dirs=%s links=%s missing=%s bytes=%s depth=%s nodes=%s\n", w[0], w[1], w[2], w[3], w[4], w[5], w[6])

	case "quota":
		if !need(1) {
			return 2
		}
		w, err := cl.Simple("QUOTA " + args[0])
		if err != nil {
			return fail(err)
		}
		fmt.Printf("nodes=%s dirs=%s bytes=%s width=%s depth=%s copy=%s\n", w[0], w[1], w[2], w[3], w[4], w[5])

	case "ls":
		if !nargs(1, 2) {
			return 2
		}
		var path []string
		if len(args) > 1 {
			p, err := storage.SplitPath(args[1])
			if err != nil {
				return fail(err)
			}
			path = p
		}
		l, err := cl.List(args[0], path, 0, -1)
		if err != nil {
			return fail(err)
		}
		// gem.svc shows a link to an allowed file as that file; only ENTRY
		// tells, so ask while some links below are not found yet.
		found := uint64(0)
		for i, r := range l.Records {
			kind := r.Kind.String()
			size := fmt.Sprint(r.Bytes)
			if r.Kind == storage.KindDir {
				size = fmt.Sprintf("%d/%d", r.Nodes, r.Bytes)
			}
			flags := ""
			if m := r.Header.Filemode(); m&storage.FileHide != 0 {
				flags += "H"
			} else if m&storage.FileBM != 0 {
				flags += "B"
			}
			target := ""
			if r.Kind == storage.KindLink || r.Kind == storage.KindMissing ||
				(r.Kind == storage.KindFile && found < l.Totals.Links) {
				if _, _, tg, err := cl.Entry(args[0], path, i, r.Header.Filename()); err == nil && tg != "" {
					target = " -> " + tg
					if r.Kind == storage.KindFile {
						kind = storage.KindLink.String()
						found++
					}
				}
			}
			fmt.Printf("%5d %-7s %-20s %-2s %12s %-12s %s%s\n", i, kind, r.Header.Filename(), flags, size, r.Header.Owner(), title(&r.Header), target)
		}
		t := l.Totals
		fmt.Printf("total: %d entries; below: files=%d dirs=%d links=%d missing=%d bytes=%d depth=%d\n",
			l.Count, t.Files, t.Dirs, t.Links, t.Missing, t.Bytes, t.Depth)

	case "render":
		if !nargs(1, 2) {
			return 2
		}
		path := "."
		if len(args) > 1 {
			path = args[1]
		}
		r, err := cl.Do(fmt.Sprintf("RENDER %s %s", args[0], path))
		if err != nil {
			return fail(err)
		}
		_, err = io.CopyN(os.Stdout, r.R, r.Int(0))
		r.Close()
		if err != nil {
			return fail(err)
		}

	case "cat":
		if !need(2) {
			return 2
		}
		path, name, err := splitEntry(args[1])
		if err != nil {
			return fail(err)
		}
		data, err := cl.Get(args[0], path, -1, name)
		if err != nil {
			return fail(err)
		}
		os.Stdout.Write(data)

	case "import":
		fs := flag.NewFlagSet("import", flag.ExitOnError)
		replace := fs.Bool("replace", false, "Replace an area already imported")
		dir := fs.String("dir", "", "Import from this directory (one board)")
		attach := fs.Bool("attach", false, "Add -dir to the area as a new directory at its top")
		fs.Parse(args)
		if fs.NArg() == 0 || (*dir != "" && fs.NArg() != 1) || (*attach && (*dir == "" || *replace)) {
			flag.Usage()
			return 2
		}
		failed := false
		for _, b := range fs.Args() {
			line := "IMPORT " + b
			if *replace {
				line += " replace"
			}
			if *attach {
				line += " attach"
			}
			if *dir != "" {
				abs, err := filepath.Abs(*dir)
				if err != nil {
					return fail(err)
				}
				line += " " + abs
			}
			w, err := cl.Simple(line)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", b, err)
				failed = true
				continue
			}
			fmt.Printf("%s: %s (%sms)\n", b, strings.Join(w[1:], " "), w[0])
		}
		if failed {
			return 1
		}

	case "import-all":
		fs := flag.NewFlagSet("import-all", flag.ExitOnError)
		jobs := fs.Int("j", 4, "Areas imported at the same time")
		replace := fs.Bool("replace", false, "Replace areas already imported (else they are skipped)")
		users := fs.Bool("users", false, "Also the mail folders of people (home/<c>/<id>/man)")
		noResolve := fs.Bool("no-resolve", false, "Leave the symbolic links (see resolve-links)")
		fs.Parse(args)
		if fs.NArg() != 0 {
			badArgs(cmd, fs.NArg(), 0, 0)
			return 2
		}
		code := importAll(bbsHome, *jobs, *replace, *users)
		if code == 0 && !*noResolve {
			code = resolveLinks(nil)
		}
		return code

	case "resolve-links":
		fs := flag.NewFlagSet("resolve-links", flag.ExitOnError)
		olds := fs.String("old-home", "", "Where BBSHOME was when links were made, comma separated (default /home/bbs)")
		fs.Parse(args)
		if fs.NArg() != 0 {
			badArgs(cmd, fs.NArg(), 0, 0)
			return 2
		}
		var homes []string
		if *olds != "" {
			homes = strings.Split(*olds, ",")
		}
		return resolveLinks(homes)

	case "export":
		if !need(2) {
			return 2
		}
		abs, err := filepath.Abs(args[1])
		if err != nil {
			return fail(err)
		}
		w, err := cl.Simple("EXPORT " + args[0] + " " + abs)
		if err != nil {
			return fail(err)
		}
		fmt.Println(strings.Join(w, " "))

	case "mkdir":
		if !need(3) {
			return 2
		}
		var h storage.Header
		h.SetTitle(hdrFromTerm(args[2]))
		h.SetOwner("SYSOP")
		path, err := storage.SplitPath(args[1])
		if err != nil {
			return fail(err)
		}
		rec, at, err := cl.Add("dir", args[0], path, -1, h, nil)
		if err != nil {
			return fail(err)
		}
		fmt.Printf("%d %s\n", at, rec.Header.Filename())

	case "add":
		// A file with the content of a file (or stdin), kept as given.
		fs := flag.NewFlagSet("add", flag.ExitOnError)
		name := fs.String("name", "", "Name of the file (default: made up)")
		owner := fs.String("owner", "SYSOP", "Owner shown")
		fs.Parse(args)
		a := fs.Args()
		if len(a) != 4 {
			badArgs(cmd, len(a), 4, 4)
			return 2
		}
		var data []byte
		var err error
		if a[3] == "-" {
			data, err = io.ReadAll(os.Stdin)
		} else {
			data, err = os.ReadFile(a[3])
		}
		if err != nil {
			return fail(err)
		}
		var h storage.Header
		h.SetFilename(*name)
		h.SetTitle(hdrFromTerm(a[2]))
		h.SetOwner(*owner)
		path, err := storage.SplitPath(a[1])
		if err != nil {
			return fail(err)
		}
		rec, at, err := cl.Add("file", a[0], path, -1, h, data)
		if err != nil {
			return fail(err)
		}
		fmt.Printf("%d %s\n", at, rec.Header.Filename())

	case "cp", "mv":
		fs := flag.NewFlagSet(cmd, flag.ExitOnError)
		newName := fs.String("name", "", "Name of the copy (default: the same)")
		fs.Parse(args)
		a := fs.Args()
		if len(a) != 4 {
			badArgs(cmd, len(a), 4, 4)
			return 2
		}
		path, name, err := splitEntry(a[1])
		if err != nil {
			return fail(err)
		}
		src := storage.Ref{Root: a[0], Path: path, Index: -1, Name: name}
		var hp *storage.Header
		if *newName != "" {
			rec, _, _, err := cl.Entry(a[0], path, -1, name)
			if err != nil {
				return fail(err)
			}
			h := rec.Header
			h.SetFilename(*newName)
			hp = &h
		}
		verb := "COPY"
		if cmd == "mv" {
			verb = "MOVE"
		}
		to, err := storage.SplitPath(a[3])
		if err != nil {
			return fail(err)
		}
		rec, at, err := cl.CopyOrMove(verb, src, a[2], to, -1, hp)
		if err != nil {
			return fail(err)
		}
		fmt.Printf("%d %s\n", at, rec.Header.Filename())

	case "link":
		// The board must allow the target ([board] links of gem.svc.conf).
		if !need(3) {
			return 2
		}
		path, name, err := splitEntry(args[1])
		if err != nil {
			return fail(err)
		}
		target, err := homeRelative(bbsHome, args[2])
		if err != nil {
			return fail(err)
		}
		r, err := cl.Do(fmt.Sprintf("SET_LINK %s %s -1 %s %s", args[0], protocol.Path(path), name, target))
		if err != nil {
			return fail(err)
		}
		r.Close()

	case "title":
		// Only the title shown changes (rename changes the name).
		if !need(3) {
			return 2
		}
		path, name, err := splitEntry(args[1])
		if err != nil {
			return fail(err)
		}
		rec, _, _, err := cl.Entry(args[0], path, -1, name)
		if err != nil {
			return fail(err)
		}
		h := rec.Header
		h.SetTitle(hdrFromTerm(args[2]))
		r, err := cl.Do(fmt.Sprintf("SET_HEADER %s %s -1 %s", args[0], protocol.Path(path), name), h[:])
		if err != nil {
			return fail(err)
		}
		r.Close()

	case "rename":
		// Keeps the place, header and content; only the name changes.
		if !need(3) {
			return 2
		}
		path, name, err := splitEntry(args[1])
		if err != nil {
			return fail(err)
		}
		rec, _, _, err := cl.Entry(args[0], path, -1, name)
		if err != nil {
			return fail(err)
		}
		h := rec.Header
		h.SetFilename(args[2])
		r, err := cl.Do(fmt.Sprintf("SET_HEADER %s %s -1 %s", args[0], protocol.Path(path), name), h[:])
		if err != nil {
			return fail(err)
		}
		r.Close()

	case "rm":
		if !need(2) {
			return 2
		}
		path, name, err := splitEntry(args[1])
		if err != nil {
			return fail(err)
		}
		if _, err := cl.Simple(fmt.Sprintf("REMOVE %s %s -1 %s", args[0], protocol.Path(path), name)); err != nil {
			return fail(err)
		}

	case "delete":
		fs := flag.NewFlagSet("delete", flag.ExitOnError)
		by := fs.String("by", "SYSOP", "Who deletes it")
		fs.Parse(args)
		if fs.NArg() != 2 {
			flag.Usage()
			return 2
		}
		path, name, err := splitEntry(fs.Arg(1))
		if err != nil {
			return fail(err)
		}
		w, err := cl.Simple(fmt.Sprintf("DELETE %s %s -1 %s %s", fs.Arg(0), protocol.Path(path), name, *by))
		if err != nil {
			return fail(err)
		}
		fmt.Printf("in the trash as %s\n", w[0])

	case "trash":
		if !need(1) {
			return 2
		}
		r, err := cl.Do("TRASH " + args[0])
		if err != nil {
			return fail(err)
		}
		lines, err := r.Lines(int(r.Int(0)))
		r.Close()
		if err != nil {
			return fail(err)
		}
		for _, l := range lines {
			// <name> <kind> <at> <by> <index> <name it had> <path>\t<title>
			head, title, _ := strings.Cut(l, "\t")
			f := strings.Fields(head)
			if len(f) != 7 {
				fmt.Println(hdrToTerm([]byte(l)))
				continue
			}
			var at int64
			fmt.Sscan(f[2], &at)
			from := f[6] + "/" + f[5]
			if f[6] == "." {
				from = f[5]
			}
			fmt.Printf("%-22s %-5s %s %-12s #%-4s %-24s %s\n", f[0], f[1],
				time.Unix(at, 0).Format("2006-01-02 15:04"), f[3], f[4], from, hdrToTerm([]byte(title)))
		}

	case "restore":
		if !need(2) {
			return 2
		}
		r, err := cl.Do("RESTORE " + args[0] + " " + args[1])
		if err != nil {
			return fail(err)
		}
		lines, err := r.Lines(1)
		r.Close()
		if err != nil {
			return fail(err)
		}
		fmt.Printf("restored to %s/%s (#%d)\n", lines[0], r.Words[1], r.Int(0))

	case "purge":
		if len(args) == 2 && !strings.HasPrefix(args[0], "-") {
			if _, err := cl.Simple("PURGE " + args[0] + " " + args[1]); err != nil {
				return fail(err)
			}
			fmt.Println("purged 1")
			break
		}
		fs := flag.NewFlagSet("purge", flag.ExitOnError)
		days := fs.Int("days", 30, "Remove what was deleted more than this many days ago")
		fs.Parse(args)
		if fs.NArg() != 0 {
			// e.g. "purge Note" must not purge everything old.
			flag.Usage()
			return 2
		}
		w, err := cl.Simple(fmt.Sprintf("PURGE %d", *days))
		if err != nil {
			return fail(err)
		}
		fmt.Printf("purged %s\n", w[0])

	case "prune-missing":
		fs := flag.NewFlagSet("prune-missing", flag.ExitOnError)
		by := fs.String("by", "SYSOP", "Who deletes them")
		dry := fs.Bool("n", false, "List only")
		fs.Parse(args)
		roots := fs.Args()
		if len(roots) == 0 {
			roots = []string{"*"}
		}
		total := 0
		for _, root := range roots {
			line := fmt.Sprintf("PRUNE_MISSING %s %s", root, *by)
			if *dry {
				line += " dry"
			}
			r, err := cl.Do(line)
			if err != nil {
				return fail(err)
			}
			refs, err := r.Lines(int(r.Int(0)))
			r.Close()
			if err != nil {
				return fail(err)
			}
			for _, ref := range refs {
				fmt.Println("  " + toTerm([]byte(ref)))
			}
			total += len(refs)
		}
		if *dry {
			fmt.Printf("missing: %d\n", total)
		} else {
			fmt.Printf("moved to the trash: %d\n", total)
		}

	case "expire":
		fs := flag.NewFlagSet("expire", flag.ExitOnError)
		days := fs.Int("days", 5, "Remove the files older than this many days")
		fs.Parse(args)
		if fs.NArg() != 2 {
			flag.Usage()
			return 2
		}
		w, err := cl.Simple(fmt.Sprintf("EXPIRE %s %s %d", fs.Arg(0), fs.Arg(1), *days))
		if err != nil {
			return fail(err)
		}
		fmt.Printf("expired %s\n", w[0])

	case "rename-root":
		if !need(2) {
			return 2
		}
		if _, err := cl.Simple("RENAME_ROOT " + args[0] + " " + args[1]); err != nil {
			return fail(err)
		}

	case "lock":
		if !nargs(1, -1) {
			return 2
		}
		by := os.Getenv("SUDO_USER")
		if by == "" {
			by = os.Getenv("USER")
		}
		if by == "" {
			by = "gem.ctl"
		}
		if args[0] == "*" {
			return fail(errors.New("use -all for every area"))
		}
		if args[0] == "-all" {
			return lockAll(by, strings.Join(args[1:], " "))
		}
		line := strings.TrimRight("LOCK_ROOT "+args[0]+" "+by+" "+strings.Join(args[1:], " "), " ")
		if _, err := cl.Simple(line); err != nil {
			return fail(err)
		}
		fmt.Printf("%s locked: only reads until 'gem.ctl unlock %s'.\n", args[0], args[0])

	case "unlock":
		if !need(1) {
			return 2
		}
		if args[0] == "*" {
			return fail(errors.New("use -all for every area"))
		}
		if args[0] == "-all" {
			return unlockAll()
		}
		w, err := cl.Simple("UNLOCK_ROOT " + args[0])
		if err != nil {
			return fail(err)
		}
		if len(w) > 0 && w[0] == "1" {
			fmt.Printf("%s unlocked.\n", args[0])
		} else {
			fmt.Printf("%s was not locked.\n", args[0])
		}

	case "locks":
		if !need(0) {
			return 2
		}
		r, err := cl.Do("LOCKS")
		if err != nil {
			return fail(err)
		}
		lines, err := r.Lines(int(r.Int(0)))
		r.Close()
		if err != nil {
			return fail(err)
		}
		for _, l := range lines {
			head, reason, _ := strings.Cut(l, "\t")
			f := strings.Fields(head)
			if len(f) < 3 {
				continue
			}
			at, _ := strconv.ParseInt(f[2], 10, 64)
			fmt.Printf("%-24s %-12s %s  %s\n", f[0], f[1], time.Unix(at, 0).Format("2006-01-02 15:04"), reason)
		}

	case "delete-root":
		if !need(1) {
			return 2
		}
		if _, err := cl.Simple("DELETE_ROOT " + args[0]); err != nil {
			return fail(err)
		}

	case "index":
		if !need(1) {
			return 2
		}
		r, err := cl.Do("INDEX " + args[0])
		if err != nil {
			return fail(err)
		}
		text := make([]byte, r.Int(0))
		_, err = io.ReadFull(r.R, text)
		r.Close()
		if err != nil {
			return fail(err)
		}
		os.Stdout.WriteString(toTerm(text))

	case "verify":
		line := "VERIFY"
		if !nargs(0, 1) {
			return 2
		}
		if len(args) > 0 {
			if args[0] != "-fix" && args[0] != "fix" {
				fmt.Fprintf(os.Stderr, "gem.ctl verify: unknown %q (only -fix)\n", args[0])
				return 2
			}
			line += " fix"
		}
		r, err := cl.Do(line)
		if err != nil {
			return fail(err)
		}
		problems, err := r.Lines(int(r.Int(6)))
		r.Close()
		if err != nil {
			return fail(err)
		}
		fmt.Printf("listings=%d blobs=%d entries=%d stored_bytes=%d pending=%d\n", r.Int(1), r.Int(2), r.Int(3), r.Int(4), r.Int(5))
		for _, p := range problems {
			fmt.Println("  " + p)
		}
		if r.Int(0) != 1 {
			fmt.Println("PROBLEMS FOUND")
			return 1
		}
		fmt.Println("OK")

	case "metrics":
		if !need(0) {
			return 2
		}
		r, err := cl.Do("METRICS")
		if err != nil {
			return fail(err)
		}
		io.CopyN(os.Stdout, r.R, r.Int(0))
		r.Close()

	case "stats":
		if !need(0) {
			return 2
		}
		r, err := cl.Do("STATS")
		if err != nil {
			return fail(err)
		}
		io.CopyN(os.Stdout, r.R, r.Int(0))
		r.Close()

	case "pending":
		if !need(0) {
			return 2
		}
		w, err := cl.Simple("PENDING")
		if err != nil {
			return fail(err)
		}
		fmt.Println(w[0])

	case "daily-backup":
		return dailyBackup(bbsHome, args)

	case "extract-backup":
		return extractBackup(args)

	case "compact":
		if !nargs(0, 1) {
			return 2
		}
		line := "COMPACT"
		if len(args) > 0 {
			line += " " + strings.TrimPrefix(args[0], "-")
		}
		w, err := cl.Simple(line)
		if err != nil {
			return fail(err)
		}
		fmt.Printf("compacted in %ss\n", w[0])

	case "dedupe-dirs":
		return dedupeDirs(args)

	case "convert-plan":
		return convertPlan(args)

	case "convert-apply":
		return convertApply(args, bbsHome)

	case "convert":
		return convertDirect(args, bbsHome)

	case "upgrade":
		return upgrade(args, bbsHome)

	case "patch-ls":
		return patchLs(args)

	case "find-content":
		return findContent(args)

	case "patch-diff":
		return patchDiff(args)

	case "dump":
		return runDump(args)

	case "sharing":
		same := len(args) > 0 && (args[0] == "-same-dirs" || args[0] == "--same-dirs")
		if same {
			args = args[1:]
		}
		if !need(1) {
			return 2
		}
		if err := sharing(args[0], same); err != nil {
			return fail(err)
		}

	case "verify-backup":
		if !need(1) {
			return 2
		}
		ok, err := verifyBackup(args[0])
		if err != nil {
			return fail(err)
		}
		if !ok {
			fmt.Println("PROBLEMS FOUND")
			return 1
		}
		fmt.Println("OK")

	case "backup":
		line := "BACKUP"
		if !nargs(0, 1) {
			return 2
		}
		if len(args) > 0 {
			line += " " + args[0]
		}
		w, err := cl.Simple(line)
		if err != nil {
			return fail(err)
		}
		fmt.Println(strings.Join(w, " "))

	default:
		flag.Usage()
		return 2
	}
	return 0
}

// badArgs tells that cmd got n arguments rather than min..max (max < 0: no
// limit).
func badArgs(cmd string, n, min, max int) {
	want := fmt.Sprint(min)
	switch {
	case max < 0:
		want = fmt.Sprintf("at least %d", min)
	case max != min:
		want = fmt.Sprintf("%d to %d", min, max)
	}
	fmt.Fprintf(os.Stderr, "gem.ctl %s: want %s arguments, got %d (gem.ctl -h for usage)\n", cmd, want, n)
}

// isDir tells whether path is a directory, following symbolic links.
// importJob is one area for import-all: root, from dir (absolute; empty:
// the directory of root), with others added to it as directories.
type importJob struct {
	root   string
	dir    string
	others []string
}

// groupBoards groups the board directories of man/boards by name, which is
// case-insensitive (getbnum(3)): of two differing only in case (left over
// from a rename), the one named as in .BRD is the area, else the latest
// modified; the others that list anything become directories of it
// ("[...] name").
func groupBoards(bbsHome string, paths []string) []importJob {
	brd := brdNames(bbsHome)
	byKey := map[string][]string{}
	var keys []string
	for _, p := range paths {
		k := strings.ToLower(filepath.Base(p))
		if byKey[k] == nil {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], p)
	}
	sort.Strings(keys)
	var out []importJob
	for _, k := range keys {
		ps := byKey[k]
		sort.Strings(ps)
		ds := make([]string, len(ps))
		for i, p := range ps {
			ds[i] = filepath.Base(p)
		}
		path := func(d string) string {
			for i := range ds {
				if ds[i] == d {
					return ps[i]
				}
			}
			return ""
		}
		name, hasName := brd[k]
		pick := -1
		for i, d := range ds {
			if hasName && d == name {
				pick = i
			}
		}
		if pick < 0 {
			var latest time.Time
			for i, d := range ds {
				if fi, err := os.Stat(path(d)); err == nil && (pick < 0 || fi.ModTime().After(latest)) {
					pick, latest = i, fi.ModTime()
				}
			}
		}
		if pick < 0 {
			pick = 0
		}
		j := importJob{root: storage.BoardRoot(ds[pick])}
		if hasName {
			j.root = storage.BoardRoot(name)
		}
		if len(ds) > 1 || (hasName && ds[pick] != name) {
			j.dir = path(ds[pick])
		}
		for i, d := range ds {
			switch {
			case i == pick:
			case !hasRecords(path(d)):
				fmt.Printf("%s: empty, not imported (same board as %s)\n", d, j.root)
			default:
				j.others = append(j.others, path(d))
				fmt.Printf("%s: imported into %s as a directory (names are case-insensitive)\n", d, j.root)
			}
		}
		out = append(out, j)
	}
	return out
}

// hasRecords tells whether the .DIR of dir lists anything.
func hasRecords(dir string) bool {
	fi, err := os.Stat(filepath.Join(dir, ".DIR"))
	return err == nil && fi.Size() >= storage.HeaderSize
}

// brdNames returns the names of the boards in .BRD by their lower case.
func brdNames(bbsHome string) map[string]string {
	const recSize = 256 // sizeof(boardheader_t); brdname[13] first
	names := map[string]string{}
	data, err := os.ReadFile(filepath.Join(bbsHome, ".BRD"))
	if err != nil {
		return names
	}
	for off := 0; off+recSize <= len(data); off += recSize {
		n := data[off : off+13]
		if i := strings.IndexByte(string(n), 0); i >= 0 {
			n = n[:i]
		}
		if len(n) > 0 {
			names[strings.ToLower(string(n))] = string(n)
		}
	}
	return names
}

// lockAll locks every area, one LOCK_ROOT each: the gem.svc of before an
// upgrade has no command for all.
func lockAll(by, reason string) int {
	r, err := cl.Do("ROOTS")
	if err != nil {
		return fail(err)
	}
	roots, err := r.Lines(int(r.Int(0)))
	r.Close()
	if err != nil {
		return fail(err)
	}
	for i, root := range roots {
		if _, err := cl.Simple(strings.TrimRight("LOCK_ROOT "+root+" "+by+" "+reason, " ")); err != nil {
			return fail(fmt.Errorf("%s: %w (%d of %d locked; gem.ctl unlock -all)", root, err, i, len(roots)))
		}
	}
	fmt.Printf("%d areas locked: only reads until 'gem.ctl unlock -all'. Areas made meanwhile are not.\n", len(roots))
	return 0
}

// unlockAll unlocks every area locked.
func unlockAll() int {
	r, err := cl.Do("LOCKS")
	if err != nil {
		return fail(err)
	}
	lines, err := r.Lines(int(r.Int(0)))
	r.Close()
	if err != nil {
		return fail(err)
	}
	for _, l := range lines {
		root, _, _ := strings.Cut(l, " ")
		if _, err := cl.Simple("UNLOCK_ROOT " + root); err != nil {
			return fail(fmt.Errorf("%s: %w", root, err))
		}
	}
	fmt.Printf("%d areas unlocked.\n", len(lines))
	return 0
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// resolveLinks runs RESOLVE_LINKS (oldHomes: none for gem.svc's default)
// and prints what it did.
func resolveLinks(oldHomes []string) int {
	line := "RESOLVE_LINKS"
	for _, h := range oldHomes {
		abs, err := filepath.Abs(h)
		if err != nil {
			return fail(err)
		}
		line += " " + abs
	}
	r, err := cl.Do(line)
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve-links: %v\n", err)
		return 1
	}
	problems, err := r.Lines(int(r.Int(5)))
	r.Close()
	if err != nil {
		return fail(err)
	}
	for _, p := range problems {
		fmt.Println("  " + toTerm([]byte(p)))
	}
	fmt.Printf("links resolved: dirs=%d files=%d indexes=%d broken=%d loops=%d (now missing)\n",
		r.Int(0), r.Int(1), r.Int(2), r.Int(3), r.Int(4))
	return 0
}

// importAll imports the site, every board and, with users, every mail
// folder, jobs at a time.
func importAll(bbsHome string, jobs int, replace, users bool) int {
	var boards []string
	letters, err := os.ReadDir(filepath.Join(bbsHome, "man", "boards"))
	if err != nil {
		return fail(err)
	}
	for _, l := range letters {
		// man/boards/<c> and the boards in it may be symbolic links to
		// other disks: followed.
		if !isDir(filepath.Join(bbsHome, "man", "boards", l.Name())) {
			continue
		}
		des, err := os.ReadDir(filepath.Join(bbsHome, "man", "boards", l.Name()))
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			continue
		}
		for _, d := range des {
			if storage.ValidName(d.Name()) && strings.EqualFold(d.Name()[:1], l.Name()) &&
				isDir(filepath.Join(bbsHome, "man", "boards", l.Name(), d.Name())) {
				boards = append(boards, filepath.Join(bbsHome, "man", "boards", l.Name(), d.Name()))
			}
		}
	}
	work := append([]importJob{{root: storage.RootSite}}, groupBoards(bbsHome, boards)...)
	if users {
		homes, _ := filepath.Glob(filepath.Join(bbsHome, "home", "*", "*", "man"))
		sort.Strings(homes)
		for _, h := range homes {
			id := filepath.Base(filepath.Dir(h))
			if fi, err := os.Stat(h); err == nil && fi.IsDir() && storage.ValidName(id) {
				work = append(work, importJob{root: storage.UserRoot(id)})
			}
		}
	}
	fmt.Printf("%d gem areas\n", len(work))
	var done, failed, skipped atomic.Int64
	start := time.Now()
	ch := make(chan importJob)
	var wg sync.WaitGroup
	var outMu sync.Mutex
	for i := 0; i < max(1, jobs); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				b := j.root
				line := "IMPORT " + b
				if replace {
					line += " replace"
				}
				if j.dir != "" {
					line += " " + j.dir
				}
				w, err := cl.Simple(line)
				n := done.Add(1)
				outMu.Lock()
				var ce *client.Error
				imported := false
				switch {
				case errors.As(err, &ce) && ce.Code() == storage.ErrRootExists.Code:
					skipped.Add(1)
				case err != nil:
					failed.Add(1)
					fmt.Printf("[%d/%d] %s: %v\n", n, len(work), b, err)
				default:
					imported = true
					fmt.Printf("[%d/%d] %s: %s (%sms)\n", n, len(work), b, strings.Join(w[1:], " "), w[0])
				}
				outMu.Unlock()
				// The other directories of the board, as directories of its
				// area: only along with the area, so a rerun adds none again.
				for _, old := range j.others {
					if !imported {
						break
					}
					w, err := cl.Simple("IMPORT " + b + " attach " + old)
					outMu.Lock()
					if err != nil {
						failed.Add(1)
						fmt.Printf("    %s: attach %s: %v\n", b, old, err)
					} else {
						fmt.Printf("    %s: attached %s: %s\n", b, old, strings.Join(w[1:], " "))
					}
					outMu.Unlock()
				}
			}
		}()
	}
	for _, j := range work {
		ch <- j
	}
	close(ch)
	wg.Wait()
	fmt.Printf("done in %v: %d gem areas, %d skipped (already there), %d failed\n",
		time.Since(start).Round(time.Second), len(work), skipped.Load(), failed.Load())
	if failed.Load() > 0 {
		return 1
	}
	return 0
}
