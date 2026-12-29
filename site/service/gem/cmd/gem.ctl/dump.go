// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

// gem.ctl dump: every entry of the gem areas as a line of JSON, for checks
// with jq or scripts. It reads a backup, or a checkpoint gem.svc takes for
// it (removed afterwards), never the live database.

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"bof-site/service/gem/legacy"
	"bof/service/gem/protocol"
	"bof/service/gem/storage"
)

// dumpEntry is one line. Names follow fileheader_t; BBS-only fields that
// Lemmy has no word for take the bbs_ prefix.
type dumpEntry struct {
	Root     string          `json:"root"`
	Path     []string        `json:"path"`
	Index    int             `json:"index"` // from 0; mbbsd shows index+1
	Name     string          `json:"name"`
	Kind     string          `json:"kind"`
	Owner    string          `json:"owner"`
	Date     string          `json:"bbs_date"`
	Title    string          `json:"title"`
	Filemode uint16          `json:"bbs_filemode"`
	Mtime    int64           `json:"updated"`
	Size     uint64          `json:"size,omitempty"`
	Blob     string          `json:"blob,omitempty"`
	Target   string          `json:"target,omitempty"`
	Totals   *storage.Totals `json:"totals,omitempty"`
	Trash    *dumpTrash      `json:"trash,omitempty"`
	Header   string          `json:"bbs_header,omitempty"`
}

// dumpTrash is where a deleted entry was (top of a trash only).
type dumpTrash struct {
	Name  string   `json:"name"`
	Path  []string `json:"path"`
	Index int      `json:"index"`
	By    string   `json:"by"`
	At    int64    `json:"at"`
}

type dumpOptions struct {
	trash bool // also the trash of each root
	raw   bool // the header as hex
	blob  bool // the content hash of files
}

func runDump(args []string) int {
	fs := flag.NewFlagSet("dump", flag.ExitOnError)
	backup := fs.String("backup", "", "Read this backup (a checkpoint directory) instead of a new checkpoint")
	var o dumpOptions
	fs.BoolVar(&o.trash, "trash", false, "Also the trash of each area")
	fs.BoolVar(&o.raw, "raw", false, "Also the fileheader_t as .DIR has it (bbs_header, hex)")
	fs.BoolVar(&o.blob, "blob", false, "Also the content hash of files")
	fs.Parse(args)

	dir := *backup
	if dir == "" {
		// A checkpoint of gem.svc: hard links next to its data, seconds.
		m, err := cl.Call(protocol.CmdBackup, "name", fmt.Sprintf("dump-%d-%d", os.Getpid(), time.Now().Unix()))
		if err != nil {
			return fail(err)
		}
		dir = m.Text("path")
		defer os.RemoveAll(dir)
	}
	st, err := storage.OpenBackup(dir)
	if err != nil {
		return fail(fmt.Errorf("%s: %w", filepath.Clean(dir), err))
	}
	defer st.Close()
	roots := fs.Args()
	if len(roots) == 0 {
		if roots, err = st.Roots(); err != nil {
			return fail(err)
		}
		sort.Strings(roots)
	} else {
		for i, r := range roots {
			roots[i] = storage.NormalizeRoot(r)
		}
	}
	out := bufio.NewWriterSize(os.Stdout, 1<<20)
	defer out.Flush()
	for _, r := range roots {
		if err := dump(out, st, r, o); err != nil {
			out.Flush()
			return fail(err)
		}
	}
	return 0
}

// dump writes the entries of root (and its trash with o.trash), parents
// before what is below them.
func dump(w io.Writer, st *storage.Store, root string, o dumpOptions) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	v := st.View()
	defer v.Close()
	var walk func(root string, l *storage.Listing, path []string, trash []storage.TrashInfo) error
	walk = func(root string, l *storage.Listing, path []string, trash []storage.TrashInfo) error {
		for i := range l.Entries {
			e := &l.Entries[i]
			d := dumpEntry{
				Root: root, Path: slices.Clone(path), Index: i, Name: e.Name(),
				Kind: e.Kind.String(), Owner: e.Meta.Owner, Date: e.Meta.ListDate(),
				Title: e.Meta.Title, Filemode: e.Meta.Filemode,
				Mtime: e.Mtime, Target: e.Target,
			}
			if d.Path == nil {
				d.Path = []string{}
			}
			switch e.Kind {
			case storage.KindFile:
				d.Size = e.Size
				if o.blob {
					d.Blob = e.Blob.String()
				}
			case storage.KindDir:
				t := e.Sub
				d.Totals = &t
			}
			if i < len(trash) {
				ti := trash[i]
				d.Trash = &dumpTrash{Name: ti.Name, Path: ti.Path, Index: ti.Index, By: ti.By, At: ti.At}
				if d.Trash.Path == nil {
					d.Trash.Path = []string{}
				}
			}
			if o.raw {
				h := legacy.Header(&e.Meta, siteCodec)
				d.Header = hex.EncodeToString(h[:])
			}
			if err := enc.Encode(&d); err != nil {
				return err
			}
			if e.Kind == storage.KindDir {
				sub, err := v.Dir(e)
				if err != nil {
					return fmt.Errorf("%s/%s: %w", root, e.Name(), err)
				}
				if err := walk(root, sub, append(path, e.Name()), nil); err != nil {
					return err
				}
			}
		}
		return nil
	}
	top, err := v.List(root, nil)
	if err != nil {
		return err
	}
	if err := walk(root, top, nil, nil); err != nil {
		return err
	}
	if !o.trash {
		return nil
	}
	tl, infos, err := st.Trash(root)
	if err != nil {
		return err
	}
	return walk(storage.TrashRoot(root), tl, nil, infos)
}
