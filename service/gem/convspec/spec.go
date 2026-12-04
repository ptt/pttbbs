// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package convspec is how gem.ctl convert-plan picks and converts contents
// (its flags), kept in a patch so that convert-apply, in gem.ctl or in
// gem.svc, converts the contents made after the plan the same way.
package convspec

import (
	"errors"
	"flag"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"pttbbs/big5uao"
	"pttbbs/gem/storage"
	"pttbbs/textfix"
)

// Spec is how contents are picked and converted, kept in the patch so
// that convert-apply converts the contents made after the plan the same way.
type Spec struct {
	sgr66, stripNUL bool
	filter          string
	match           string
	roots           string // comma separated
	minSize         int64
	maxSize         int64
}

func (c *Spec) Flags(fs *flag.FlagSet) {
	fs.BoolVar(&c.stripNUL, "strip-nul", false, "drop the NUL bytes of text contents (old disk damage)")
	fs.BoolVar(&c.sgr66, "sgr66", false, "Big5: rewrite the characters split by colors as SGR 66")
	fs.StringVar(&c.filter, "filter", "", "a filter `command` (sh -c) speaking the protocol of the RUNBOOK")
	fs.StringVar(&c.match, "match", "", "only contents matching this `regexp` (Go syntax, on the text as UTF-8)")
	fs.StringVar(&c.roots, "root", "", "only contents of these `areas` (comma separated; with their trash)")
	fs.Int64Var(&c.minSize, "min-size", 0, "only contents of at least this many `bytes`")
	fs.Int64Var(&c.maxSize, "max-size", 0, "only contents of at most this many `bytes` (0: any)")
}

// Args is the spec as arguments, in a fixed order (what the patch keeps).
func (c *Spec) Args() []string {
	var a []string
	if c.stripNUL {
		a = append(a, "-strip-nul")
	}
	if c.sgr66 {
		a = append(a, "-sgr66")
	}
	if c.filter != "" {
		a = append(a, "-filter", c.filter)
	}
	if c.match != "" {
		a = append(a, "-match", c.match)
	}
	if c.roots != "" {
		a = append(a, "-root", c.roots)
	}
	if c.minSize > 0 {
		a = append(a, "-min-size", strconv.FormatInt(c.minSize, 10))
	}
	if c.maxSize > 0 {
		a = append(a, "-max-size", strconv.FormatInt(c.maxSize, 10))
	}
	return a
}

func (c *Spec) Converts() bool { return c.sgr66 || c.stripNUL || c.filter != "" }

func Parse(args []string) (*Spec, error) {
	c := &Spec{}
	fs := flag.NewFlagSet("spec", flag.ContinueOnError)
	c.Flags(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return nil, fmt.Errorf("bad spec %q", args)
	}
	return c, nil
}

// Counts counts what each step changed.
type Counts struct {
	Matched, Stripped, SGR66, Filtered uint64
}

func (n *Counts) String() string {
	return fmt.Sprintf("matched=%d strip-nul=%d sgr66=%d filter=%d", n.Matched, n.Stripped, n.SGR66, n.Filtered)
}

// Build makes what storage takes from the spec, for the database st: the
// steps run as -strip-nul, -sgr66, -filter. Close the filter when done.
func (c *Spec) Build(st *storage.Store) (storage.Select, storage.ConvertFunc, *textfix.Filter, *Counts, error) {
	if !c.Converts() {
		return nil, nil, nil, nil, errors.New("nothing to do: give -sgr66, -strip-nul or -filter")
	}
	big5 := st.Encoding() == storage.EncodingBig5
	if c.sgr66 && !big5 {
		return nil, nil, nil, nil, errors.New("-sgr66: the database is not in Big5")
	}
	var re *regexp.Regexp
	if c.match != "" {
		var err error
		if re, err = regexp.Compile(c.match); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	var in map[storage.BlobID]bool
	if c.roots != "" {
		var roots []string
		for _, r := range strings.Split(c.roots, ",") {
			roots = append(roots, storage.NormalizeRoot(strings.TrimSpace(r)))
		}
		var err error
		if in, err = st.RootBlobs(roots); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	var sel storage.Select
	if in != nil || c.minSize > 0 || c.maxSize > 0 {
		sel = func(h storage.BlobID, size uint64) bool {
			return (in == nil || in[h]) && int64(size) >= c.minSize && (c.maxSize <= 0 || int64(size) <= c.maxSize)
		}
	}
	var ext *textfix.Filter
	if c.filter != "" {
		var err error
		if ext, err = textfix.StartFilter(c.filter, st.Encoding()); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	n := &Counts{}
	fn := func(data []byte) ([]byte, bool, error) {
		if re != nil {
			text := data
			if big5 && !utf8.Valid(data) {
				text = []byte(big5uao.Decode(data))
			}
			if !re.Match(text) {
				return data, false, nil
			}
			n.Matched++
		}
		changed := false
		if c.stripNUL {
			if out, ok := textfix.StripNUL(data); ok {
				data, changed = out, true
				n.Stripped++
			}
		}
		if c.sgr66 {
			if out, ok := big5uao.MergeSGR66(data); ok {
				data, changed = out, true
				n.SGR66++
			}
		}
		if ext != nil {
			out, ok, err := ext.Call(data)
			if err != nil {
				return nil, false, err
			}
			if ok {
				data, changed = out, true
				n.Filtered++
			}
		}
		return data, changed, nil
	}
	return sel, fn, ext, n, nil
}
