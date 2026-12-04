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

	"pttbbs/gem/config"
	"pttbbs/gem/convspec"
	"pttbbs/gem/storage"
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
		fmt.Fprintln(fs.Output(), "Usage: gem.ctl convert-plan [-strip-nul] [-sgr66] [-filter CMD] [-match RE] [-root A,B] [-min-size N] [-max-size N] [-limit N] <backup_dir|data_dir> <patch_dir>")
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

// convertApply: gem.ctl convert-apply <patch> <data_dir> with gem.svc
// stopped, or convert-apply -online <patch> through gem.svc.
func convertApply(args []string) int {
	if len(args) > 0 && args[0] == "-online" {
		fs := flag.NewFlagSet("convert-apply -online", flag.ContinueOnError)
		byRoot := fs.Bool("by-root", false, "area by area (big areas by directory), each committed at once")
		pause := fs.Duration("pause", 0, "-by-root: rest between the units that changed something")
		maxN := fs.Int("max-entries", 20000, "-by-root: entries of a unit at most")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 1 {
			fmt.Fprintln(os.Stderr, "Usage: gem.ctl convert-apply -online [-by-root [-pause D] [-max-entries N]] <patch_dir>")
			return 2
		}
		dir, err := filepath.Abs(fs.Arg(0))
		if err != nil {
			return fail(err)
		}
		line := "APPLY " + dir
		if *byRoot {
			line += fmt.Sprintf(" by-root pause=%s max=%d", *pause, *maxN)
		}
		start := time.Now()
		w, err := cl.Simple(line)
		if err != nil {
			return fail(err)
		}
		fmt.Printf("%s applied by gem.svc in %v: %s\n", dir, time.Since(start).Round(time.Second), strings.Join(w, " "))
		return 0
	}
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "Usage: gem.ctl convert-apply <patch_dir> <data_dir>   (gem.svc stopped; gem.ctl backup first)")
		fmt.Fprintln(os.Stderr, "       gem.ctl convert-apply -online [-by-root [-pause D] [-max-entries N]] <patch_dir>")
		return 2
	}
	if ping(cl.Socket) == nil {
		return fail(errors.New("gem.svc is running: stop it first"))
	}
	pt, err := storage.OpenPatch(args[0], true)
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
	st, err := storage.Open(storage.Options{Dir: config.PebbleDir(args[1]), NoReaper: true})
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
	start := time.Now()
	stats, err := storage.ApplyPatch(st, pt, sel, fn, progressLog)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%s applied to %s in %v: %s\n", args[0], args[1], time.Since(start).Round(time.Second), stats)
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

// walkFiles calls fn for each file of the areas of st and their trash.
func walkFiles(st *storage.Store, fn func(root string, path []string, e *storage.Entry) error) error {
	roots, err := st.Roots()
	if err != nil {
		return err
	}
	sort.Strings(roots)
	v := st.View()
	defer v.Close()
	var walk func(root string, l *storage.Listing, path []string) error
	walk = func(root string, l *storage.Listing, path []string) error {
		for i := range l.Entries {
			e := &l.Entries[i]
			switch e.Kind {
			case storage.KindFile:
				if err := fn(root, path, e); err != nil {
					return err
				}
			case storage.KindDir:
				sub, err := v.Dir(e)
				if err != nil {
					return err
				}
				if err := walk(root, sub, append(path, e.Name())); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, r := range roots {
		for _, root := range []string{r, storage.TrashRoot(r)} {
			l, err := v.List(root, nil)
			if errors.Is(err, storage.ErrNoRoot) && root != r {
				continue
			}
			if err != nil {
				return err
			}
			if err := walk(root, l, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// patchLs: gem.ctl patch-ls <patch> <backup|data_dir>.
func patchLs(args []string) int {
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "Usage: gem.ctl patch-ls <patch_dir> <backup_dir|data_dir>")
		return 2
	}
	pt, err := storage.OpenPatch(args[0], true)
	if err != nil {
		return fail(err)
	}
	defer pt.Close()
	hashes, err := pt.Hashes()
	if err != nil {
		return fail(err)
	}
	st, err := openSource(args[1])
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	sizes := map[storage.BlobID]int{}
	err = walkFiles(st, func(root string, path []string, e *storage.Entry) error {
		if !hashes[e.Blob] {
			return nil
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
		p := strings.Join(append(slices.Clone(path), e.Name()), "/")
		fmt.Fprintf(out, "%s %s\t%d -> %d\t%s\n", root, p, e.Size, n, toTerm(e.Header.Title()))
		return nil
	})
	if err != nil {
		return fail(err)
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
		f.WriteString(toTerm(data))
		f.Close()
		files = append(files, f.Name())
	}
	cmd := exec.Command("diff", "-u", "--label", "old", "--label", "new", files[0], files[1])
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Run()
	return 0
}
