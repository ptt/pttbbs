// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

// gem.ctl convert-plan, convert-apply, patch-ls and patch-diff: converting
// or repairing the contents in two steps (see storage/convert.go and the
// RUNBOOK): a plan read from a backup while the site runs, then applied in
// place with gem.svc stopped.

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"bof/service/gem/config"
	"bof/service/gem/convspec"
	"bof/service/gem/storage"
)

// openSource opens a backup, or a data directory whose gem.svc is stopped,
// read only.
func openSource(dir string) (*storage.Store, error) {
	if _, err := os.Stat(config.PebbleDir(dir)); err == nil {
		if ping(cl.Socket) == nil {
			return nil, errors.New("gem.svc is running: stop it, or use a backup")
		}
		return storage.Open(storage.Options{Dir: config.PebbleDir(dir), ReadOnly: true})
	}
	return storage.OpenBackup(dir)
}

func progressLog(msg string) {
	fmt.Fprintf(os.Stderr, "%s %s\n", time.Now().Format("15:04:05"), msg)
}

// convertPlan: gem.ctl convert-plan [spec] [-limit N] <backup> <patch>.
func convertPlan(args []string) int {
	fs := flag.NewFlagSet("convert-plan", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: gem.ctl convert-plan [-strip-nul] [-filter CMD] [-match RE] [-root A,B] [-min-size N] [-max-size N] [-limit N] <backup_dir|data_dir> <patch_dir>")
		fs.PrintDefaults()
	}
	spec := &convspec.Spec{}
	spec.Flags(fs)
	limit := fs.Uint64("limit", 0, "stop after this many changes (a trial; the patch stays incomplete)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 2 {
		fs.Usage()
		return 2
	}
	pt, err := storage.OpenPatch(fs.Arg(1), false)
	if err != nil {
		return fail(err)
	}
	defer pt.Close()
	kept, err := pt.Spec()
	if err != nil {
		return fail(err)
	}
	switch {
	case kept != nil && len(spec.Args()) == 0:
		// Going on with what the patch was made with.
		if spec, err = convspec.Parse(kept); err != nil {
			return fail(err)
		}
	case kept != nil && !slices.Equal(kept, spec.Args()):
		return fail(fmt.Errorf("the patch was made with %q, not %q: use another patch directory", kept, spec.Args()))
	}
	src, err := openSource(fs.Arg(0))
	if err != nil {
		return fail(err)
	}
	defer src.Close()
	sel, fn, ext, n, err := spec.Build(src)
	if err != nil {
		return fail(err)
	}
	if ext != nil {
		defer ext.Close()
	}
	if kept == nil {
		if err := pt.SetSpec(spec.Args()); err != nil {
			return fail(err)
		}
	}
	start := time.Now()
	st, err := storage.PlanConvert(src, pt, sel, fn, *limit, progressLog)
	if err != nil {
		return fail(err)
	}
	last, complete, _ := pt.Progress()
	fmt.Printf("%s read in %v: %s\n", fs.Arg(0), time.Since(start).Round(time.Second), st)
	fmt.Printf("steps: %s\n", n)
	fmt.Printf("patch %s: %q, up to serial %d, complete=%v\n", fs.Arg(1), spec.Args(), last, complete)
	return 0
}

// convertApply: gem.ctl convert-apply [-max-entries N] [-pause D] <patch>
// [<data_dir>]: through gem.svc when it runs, else on the data directory.
func convertApply(args []string, bbsHome string) int {
	fs := flag.NewFlagSet("convert-apply", flag.ContinueOnError)
	maxN := fs.Int("max-entries", 20000, "entries of a unit at most (big ones are split by directory)")
	pause := fs.Duration("pause", 0, "rest between the units that changed something")
	workers := fs.Int("workers", 8, "units worked out at once (reads in parallel; commits take turns)")
	if err := fs.Parse(args); err != nil || fs.NArg() < 1 || fs.NArg() > 2 {
		fmt.Fprintln(os.Stderr, "Usage: gem.ctl convert-apply [-max-entries N] [-pause D] [-workers N] <patch_dir> [<data_dir>]")
		fmt.Fprintln(os.Stderr, "  through gem.svc if it runs (gem.ctl backup first), else on data_dir (default db/gem.db)")
		return 2
	}
	dir, err := filepath.Abs(fs.Arg(0))
	if err != nil {
		return fail(err)
	}
	return applyPatchDir(dir, fs.Arg(1), *maxN, *pause, *workers, bbsHome)
}

// convertDirect: gem.ctl convert [spec] [-max-entries N] [-pause D]
// [<data_dir>]: convert-apply of a direct patch (no plan), which reads and
// converts every content of the database itself.
func convertDirect(args []string, bbsHome string) int {
	fs := flag.NewFlagSet("convert", flag.ContinueOnError)
	spec := &convspec.Spec{}
	spec.Flags(fs)
	maxN := fs.Int("max-entries", 20000, "entries of a unit at most (big ones are split by directory)")
	pause := fs.Duration("pause", 0, "rest between the units that changed something")
	workers := fs.Int("workers", 8, "units worked out at once (reads in parallel; commits take turns)")
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 || !spec.Converts() {
		fmt.Fprintln(os.Stderr, "Usage: gem.ctl convert [-strip-nul] [-filter CMD] [-match RE] [-root A,B] [-min-size N] [-max-size N] [-max-entries N] [-pause D] [<data_dir>]")
		fmt.Fprintln(os.Stderr, "  convert-plan and convert-apply in one, reading the database itself (no backup, no patch to keep)")
		return 2
	}
	dir, err := os.MkdirTemp("", "gem-convert-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(dir)
	pt, err := storage.OpenPatch(dir, false)
	if err != nil {
		return fail(err)
	}
	err = errors.Join(pt.SetSpec(spec.Args()), pt.SetDirect(), pt.Close())
	if err != nil {
		return fail(err)
	}
	return applyPatchDir(dir, fs.Arg(0), *maxN, *pause, *workers, bbsHome)
}

// applyPatchDir applies the patch in dir (absolute) through gem.svc, or on
// dataDir (default that of bbsHome) when gem.svc is stopped.
func applyPatchDir(dir, dataDir string, maxN int, pause time.Duration, workers int, bbsHome string) int {
	start := time.Now()
	if ping(cl.Socket) == nil {
		if dataDir != "" {
			return fail(errors.New("gem.svc is running: it converts its own database (no data_dir)"))
		}
		w, err := cl.Simple(fmt.Sprintf("APPLY %s pause=%s max=%d workers=%d", dir, pause, maxN, workers))
		if err != nil {
			return fail(err)
		}
		fmt.Printf("%s applied by gem.svc in %v: %s\n", dir, time.Since(start).Round(time.Second), strings.Join(w, " "))
		return 0
	}
	if dataDir == "" {
		dataDir = config.DataDir(bbsHome)
	}
	pt, err := storage.OpenPatch(dir, true)
	if err != nil {
		return fail(err)
	}
	defer pt.Close()
	kept, err := pt.Spec()
	if err != nil {
		return fail(err)
	}
	spec, err := convspec.Parse(kept)
	if err != nil {
		return fail(err)
	}
	st, err := storage.Open(storage.Options{Dir: config.PebbleDir(dataDir), NoReaper: true})
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	sel, fn, ext, n, err := spec.Build(st)
	if err != nil {
		return fail(err)
	}
	if ext != nil {
		defer ext.Close()
	}
	stats, err := storage.ApplyPatchByRoot(st, pt, sel, fn, storage.ByRootOptions{
		MaxNodes: maxN, Pause: pause, Workers: workers, Progress: progressLog})
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%s applied to %s in %v: %s\n", dir, dataDir, time.Since(start).Round(time.Second), stats)
	fmt.Printf("steps (contents made after the plan): %s\n", n)
	storage.VerifyProgress = progressLog
	defer func() { storage.VerifyProgress = nil }()
	rep, err := st.Verify(false)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("verify: listings=%d blobs=%d entries=%d stored_bytes=%d\n", rep.Listings, rep.Blobs, rep.Entries, rep.StoredBytes)
	for _, p := range rep.Problems {
		fmt.Println("  " + p)
	}
	if !rep.OK() {
		fmt.Println("PROBLEMS FOUND: restore the backup taken before")
		return 1
	}
	fmt.Println("OK")
	return 0
}

// patchLs: gem.ctl patch-ls [-root A,B] [-limit N] [-count] <patch> <backup|data_dir>.
func patchLs(args []string) int {
	fs := flag.NewFlagSet("patch-ls", flag.ContinueOnError)
	rootsFlag := fs.String("root", "", "only these `areas` (comma separated; with their trash)")
	limit := fs.Int("limit", 0, "stop after this many lines")
	count := fs.Bool("count", false, "only how many files each area has changed")
	if err := fs.Parse(args); err != nil || fs.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "Usage: gem.ctl patch-ls [-root A,B] [-limit N] [-count] <patch_dir> <backup_dir|data_dir>")
		return 2
	}
	var only map[string]bool
	if *rootsFlag != "" {
		only = map[string]bool{}
		for _, r := range strings.Split(*rootsFlag, ",") {
			r = storage.NormalizeRoot(strings.TrimSpace(r))
			only[strings.ToLower(r)] = true
			only[strings.ToLower(storage.TrashRoot(r))] = true
		}
	}
	pt, err := storage.OpenPatch(fs.Arg(0), true)
	if err != nil {
		return fail(err)
	}
	defer pt.Close()
	hashes, err := pt.Hashes()
	if err != nil {
		return fail(err)
	}
	st, err := openSource(fs.Arg(1))
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	sizes := map[storage.BlobID]int{}
	counts := map[string]int{}
	lines := 0
	errStop := errors.New("stop")
	err = st.FindBlobs(hashes, func(places []storage.Place, e *storage.Entry) error {
		for _, pl := range places {
			if only != nil && !only[strings.ToLower(pl.Root)] {
				continue
			}
			if *count {
				counts[pl.Root]++
				continue
			}
			n, ok := sizes[e.Blob]
			if !ok {
				data, _, err := pt.Get(e.Blob)
				if err != nil {
					return err
				}
				n = len(data)
				sizes[e.Blob] = n
			}
			p := strings.Join(append(slices.Clone(pl.Path), e.Name()), "/")
			fmt.Fprintf(out, "%s %s\t%d -> %d\t%s\n", pl.Root, p, e.Size, n, utf8ToTerm(e.Meta.Title))
			if lines++; *limit > 0 && lines >= *limit {
				return errStop
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return fail(err)
	}
	if *count {
		roots := make([]string, 0, len(counts))
		for r := range counts {
			roots = append(roots, r)
		}
		sort.Slice(roots, func(i, j int) bool { return counts[roots[i]] > counts[roots[j]] })
		for _, r := range roots {
			fmt.Fprintf(out, "%d\t%s\n", counts[r], r)
		}
	}
	return 0
}

// patchDiff: gem.ctl patch-diff <patch> <backup|data_dir> <root> <path/name>.
func patchDiff(args []string) int {
	if len(args) != 4 {
		fmt.Fprintln(os.Stderr, "Usage: gem.ctl patch-diff <patch_dir> <backup_dir|data_dir> <root> <path/name>")
		return 2
	}
	path, name, err := splitEntry(args[3])
	if err != nil {
		return fail(err)
	}
	pt, err := storage.OpenPatch(args[0], true)
	if err != nil {
		return fail(err)
	}
	defer pt.Close()
	st, err := openSource(args[1])
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	old, e, err := st.ReadFile(storage.NormalizeRoot(args[2]), path, -1, name)
	if err != nil {
		return fail(err)
	}
	neu, ok, err := pt.Get(e.Blob)
	if err != nil {
		return fail(err)
	}
	if !ok {
		fmt.Println("not changed by the patch")
		return 0
	}
	var files []string
	for _, data := range [][]byte{old, neu} {
		f, err := os.CreateTemp("", "gem-patch-diff-")
		if err != nil {
			return fail(err)
		}
		defer os.Remove(f.Name())
		f.WriteString(utf8ToTerm(string(data)))
		f.Close()
		files = append(files, f.Name())
	}
	cmd := exec.Command("diff", "-u", "--label", "old", "--label", "new", files[0], files[1])
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Run()
	return 0
}

// dedupeDirs: gem.ctl dedupe-dirs [-n] [-batch N] [-pause D] [<dir>].
func dedupeDirs(args []string) int {
	fs := flag.NewFlagSet("dedupe-dirs", flag.ContinueOnError)
	dry := fs.Bool("n", false, "only count (also on a backup)")
	batch := fs.Int("batch", 1000, "parents rewritten per commit")
	pause := fs.Duration("pause", 0, "rest between batches")
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "Usage: gem.ctl dedupe-dirs [-n] [-batch N] [-pause D] [<backup_dir|data_dir>]")
		fmt.Fprintln(os.Stderr, "  without a dir: through gem.svc; with one: -n on a backup, or on a data_dir with gem.svc stopped")
		return 2
	}
	start := time.Now()
	if fs.NArg() == 0 {
		line := fmt.Sprintf("DEDUPE batch=%d pause=%s", *batch, *pause)
		if *dry {
			line += " dry"
		}
		w, err := cl.Simple(line)
		if err != nil {
			return fail(err)
		}
		fmt.Printf("gem.svc in %v: %s\n", time.Since(start).Round(time.Second), strings.Join(w, " "))
		return 0
	}
	var st *storage.Store
	var err error
	if *dry {
		st, err = openSource(fs.Arg(0))
	} else {
		if ping(cl.Socket) == nil {
			return fail(errors.New("gem.svc is running: run without a dir (through gem.svc), or stop it"))
		}
		st, err = storage.Open(storage.Options{Dir: config.PebbleDir(fs.Arg(0)), NoReaper: true})
	}
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	stats, err := st.DedupeDirs(storage.DedupeOptions{DryRun: *dry, Batch: *batch, Pause: *pause, Progress: progressLog})
	if err != nil {
		return fail(err)
	}
	if !*dry {
		if _, err := st.FreeAll(); err != nil {
			return fail(err)
		}
	}
	fmt.Printf("%s in %v: %s\n", fs.Arg(0), time.Since(start).Round(time.Second), stats)
	return 0
}
