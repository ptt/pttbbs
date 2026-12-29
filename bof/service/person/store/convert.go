// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// ConvertUTF8 makes layout 6 from 5, offline: a new core/ beside the old
// one, which is kept as core.big5/. Every account gets its 'r' and 'o' from
// its record, unless it has its own; those, and why accounts were deleted,
// turn from Big5 (a rune for each byte) to UTF-8. The rest is copied.

import (
	"bof/siteapi"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cockroachdb/pebble"
)

const (
	convertDir = "core.utf8"
	big5Dir    = "core.big5"
)

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// unfinished refuses to make a new core/ when ConvertUTF8 stopped between
// its two renames.
func unfinished(dir string) error {
	if !exists(filepath.Join(dir, "core")) && exists(filepath.Join(dir, big5Dir)) {
		return fmt.Errorf("%s has %s but no core: run person.ctl convert-utf8 again", dir, big5Dir)
	}
	return nil
}

// Converted counts what ConvertUTF8 wrote.
type Converted struct {
	Records, Registrations, Settings, Deletions, Keys int
	Skipped                                           int // records of nobody
}

// legacyText is a text of layout 5 as UTF-8.
func legacyText(t Text) (Text, error) {
	b := make([]byte, 0, len(t))
	for _, r := range string(t) {
		if r > 0xff {
			return nil, fmt.Errorf("not a text of layout %d: %q", layoutBig5, t)
		}
		b = append(b, byte(r))
	}
	out, _ := siteapi.Legacy.EscapeContent(b)
	return out, nil
}

func fixTexts(ts ...*Text) error {
	for _, t := range ts {
		v, err := legacyText(*t)
		if err != nil {
			return err
		}
		*t = v
	}
	return nil
}

// ConvertUTF8 converts core/ in dir; parse tells what a userec_t says.
func ConvertUTF8(dir string, parse func(rec []byte) *Account) (*Converted, error) {
	core, tmp, old := filepath.Join(dir, "core"), filepath.Join(dir, convertDir), filepath.Join(dir, big5Dir)
	if unfinished(dir) != nil {
		// core.utf8 was complete before core/ was renamed.
		if !exists(tmp) {
			return nil, fmt.Errorf("%s: neither core nor %s", dir, convertDir)
		}
		return &Converted{}, os.Rename(tmp, core)
	}
	if exists(old) {
		return nil, fmt.Errorf("%s exists: remove it first", old)
	}
	if !exists(filepath.Join(core, "CURRENT")) {
		return nil, fmt.Errorf("%s: not a database", core)
	}
	src, err := pebble.Open(core, &pebble.Options{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer src.Close()
	v, closer, err := src.Get([]byte{'v'})
	if err != nil {
		return nil, fmt.Errorf("layout: %w", err)
	}
	have := append([]byte(nil), v...)
	closer.Close()
	if len(have) != 4 || binary.LittleEndian.Uint32(have) != layoutBig5 {
		return nil, fmt.Errorf("layout %x, not %d: nothing to convert", have, layoutBig5)
	}
	if err := os.RemoveAll(tmp); err != nil {
		return nil, err
	}
	dst, err := openPebble(tmp, sessionsCacheMB, 64<<20, coreLBaseMaxBytes)
	if err != nil {
		return nil, err
	}
	n, err := convert(src, dst, parse)
	if err == nil {
		err = dst.Flush()
	}
	if err = errors.Join(err, dst.Close()); err != nil {
		return nil, err
	}
	if err := os.Rename(core, old); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, core); err != nil {
		return nil, err
	}
	d, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return n, d.Sync()
}

func convert(src, dst *pebble.DB, parse func(rec []byte) *Account) (*Converted, error) {
	n := &Converted{}
	own := map[byte]map[uint32]bool{'r': {}, 'o': {}}
	for k, ids := range own {
		it, err := src.NewIter(&pebble.IterOptions{LowerBound: []byte{k}, UpperBound: []byte{k + 1}})
		if err != nil {
			return nil, err
		}
		for it.First(); it.Valid(); it.Next() {
			if len(it.Key()) == 5 {
				ids[binary.BigEndian.Uint32(it.Key()[1:])] = true
			}
		}
		if err := it.Close(); err != nil {
			return nil, err
		}
	}
	it, err := src.NewIter(nil)
	if err != nil {
		return nil, err
	}
	defer it.Close()
	b := dst.NewBatch()
	defer func() { b.Close() }()
	set := func(k []byte, v any) error {
		j, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return b.Set(k, j, nil)
	}
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		n.Keys++
		id := uint32(0)
		if len(k) == 5 {
			id = binary.BigEndian.Uint32(k[1:])
		}
		err := error(nil)
		switch {
		case k[0] == 'v' && len(k) == 1:
			err = b.Set(k, binary.LittleEndian.AppendUint32(nil, layout), nil)
		case k[0] == 'l' && id != 0:
			n.Records++
			if err = b.Set(k, v, nil); err != nil {
				break
			}
			if len(v) < 1 || v[0] != localVersion {
				n.Skipped++
				break
			}
			a := parse(v[1:])
			if a.ID != id {
				n.Skipped++
				break
			}
			if !own['r'][id] {
				n.Registrations++
				err = set(idKey('r', id), &a.Registration)
			}
			if err == nil && !own['o'][id] {
				n.Settings++
				err = set(idKey('o', id), &a.Settings)
			}
		case k[0] == 'r' && id != 0:
			var r Registration
			if err = json.Unmarshal(v, &r); err == nil {
				err = fixTexts(&r.Email, &r.Justify, &r.Realname, &r.Address, &r.Career)
			}
			if err == nil {
				n.Registrations++
				err = set(k, &r)
			}
		case k[0] == 'o' && id != 0:
			var st Settings
			if err = json.Unmarshal(v, &st); err == nil {
				err = fixTexts(&st.DisplayName)
			}
			if err == nil {
				n.Settings++
				err = set(k, &st)
			}
		case k[0] == 'p' && id != 0:
			var p Person
			if err = json.Unmarshal(v, &p); err != nil {
				break
			}
			if p.Deletion == nil || len(p.Deletion.Reason) == 0 {
				err = b.Set(k, v, nil)
			} else if err = fixTexts(&p.Deletion.Reason); err == nil {
				n.Deletions++
				err = set(k, &p)
			}
		default:
			err = b.Set(k, v, nil)
		}
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", k, err)
		}
		if b.Len() > 4<<20 {
			if err := b.Commit(pebble.NoSync); err != nil {
				return nil, err
			}
			b.Close()
			b = dst.NewBatch()
		}
	}
	if err := it.Error(); err != nil {
		return nil, err
	}
	return n, b.Commit(pebble.Sync)
}
