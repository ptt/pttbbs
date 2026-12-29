// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Offline layout conversions, run in order by Upgrade:
//   - convertUTF8: layout 5 -> 6 (Big5 texts to UTF-8)
//   - convertV7:   layout 6 -> 7 (drop 'l', cluster per-account rows under
//                  'p'+id+sub, move h/q/j to history/, rename email-users 'F'
//                  to 'M', and verify every account byte-for-byte).

import (
	"bof/siteapi"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/cockroachdb/pebble"
)

const (
	convertDir   = "core.utf8"
	big5Dir      = "core.big5"
	v7CoreTmp    = "core.v7"
	v7HistTmp    = "history.v7"
	v6CoreOld    = "core.v6"
	v6HistOld    = "history.v6"
)

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// unfinished refuses to make a new core/ when an offline conversion stopped
// between its renames.
func unfinished(dir string) error {
	if !exists(filepath.Join(dir, "core")) && exists(filepath.Join(dir, big5Dir)) {
		return fmt.Errorf("%s has %s but no core: run person.ctl upgrade again", dir, big5Dir)
	}
	if !exists(filepath.Join(dir, "core")) && exists(filepath.Join(dir, v6CoreOld)) {
		return fmt.Errorf("%s has %s but no core: run person.ctl upgrade again", dir, v6CoreOld)
	}
	if exists(filepath.Join(dir, v7HistTmp)) && !exists(filepath.Join(dir, "history")) {
		return fmt.Errorf("%s has %s but no history: run person.ctl upgrade again", dir, v7HistTmp)
	}
	return nil
}

// diskLayout is the layout of core/ in dir, or what an interrupted
// conversion was from.
func diskLayout(dir string) (uint32, error) {
	core := filepath.Join(dir, "core")
	noCore := !exists(core)
	noHist := exists(filepath.Join(dir, v7HistTmp)) && !exists(filepath.Join(dir, "history"))
	switch {
	case exists(filepath.Join(dir, v6CoreOld)) && (noCore || noHist):
		return layoutV6, nil
	case exists(filepath.Join(dir, big5Dir)) && noCore:
		return layoutBig5, nil
	case !exists(filepath.Join(core, "CURRENT")):
		return 0, fmt.Errorf("%s: not a database", core)
	}
	db, err := pebble.Open(core, &pebble.Options{ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer db.Close()
	v, closer, err := db.Get([]byte{'v'})
	if err != nil {
		return 0, fmt.Errorf("layout: %w", err)
	}
	defer closer.Close()
	if len(v) != 4 {
		return 0, fmt.Errorf("layout %x", v)
	}
	return binary.LittleEndian.Uint32(v), nil
}

// Upgrade brings the database in dir to the current layout, one layout at a
// time, telling logf what it did; nothing if it is current.
func Upgrade(dir string, parse func(rec []byte) *Account, verify V7VerifyFunc, logf func(format string, args ...any)) error {
	for {
		have, err := diskLayout(dir)
		if err != nil {
			return err
		}
		start := time.Now()
		took := func() time.Duration { return time.Since(start).Round(time.Millisecond) }
		switch have {
		case layout:
			logf("layout %d: up to date", have)
			return nil
		case layoutBig5:
			logf("layout %d: upgrading to %d...", have, layoutV6)
			n, err := convertUTF8(dir, parse)
			if err != nil {
				return err
			}
			logf("%d records (%d of nobody), %d registrations, %d settings, %d deletions, %d keys in all (%s)",
				n.Records, n.Skipped, n.Registrations, n.Settings, n.Deletions, n.Keys, took())
		case layoutV6:
			logf("layout %d: upgrading to %d...", have, layout)
			r, err := convertV7(dir, parse, verify)
			if err != nil {
				return err
			}
			logf("%d accounts (%d skipped, %d verified), %d email-users, %d history keys, %d core keys (%s)",
				r.Accounts, r.Skipped, r.Verified, r.EmailUsers, r.HistoryKeys, r.CoreKeys, took())
			for k, v := range r.DiffCounts {
				logf("  diff %-20s %d", k, v)
			}
		default:
			return fmt.Errorf("layout %d: cannot be upgraded to %d", have, layout)
		}
	}
}

// Converted counts what convertUTF8 wrote.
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

// convertUTF8 converts core/ in dir from layout 5 to layout 6.
func convertUTF8(dir string, parse func(rec []byte) *Account) (*Converted, error) {
	core, tmp, old := filepath.Join(dir, "core"), filepath.Join(dir, convertDir), filepath.Join(dir, big5Dir)
	if !exists(core) && exists(old) {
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
			err = b.Set(k, binary.LittleEndian.AppendUint32(nil, layoutV6), nil)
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

// V7Report summarizes convertV7 results and byte-level verification diffs.
type V7Report struct {
	Accounts     int
	Skipped      int
	EmailUsers   int
	HistoryKeys  int
	CoreKeys     int
	Verified     int
	DiffCounts   map[string]int
}

// V7VerifyFunc compares the old 'l' record against the reconstructed Account.
// It returns category labels for allowed diffs (e.g. "pad/unused", "stale_l:r")
// or an error if an unexpected mismatch is found.
type V7VerifyFunc func(id uint32, oldRec []byte, a *Account, hadRow map[byte]bool) ([]string, error)

// oldPerms matches layout 6's nullable 'w' record.
type oldPerms struct {
	Userlevel *uint32 `json:"userlevel,omitempty"`
	Role      *uint32 `json:"bbs_role,omitempty"`
	TwoFA     *uint8  `json:"u_2fa,omitempty"`
}

// convertV7 converts layout 6 core/ in dir into layout 7 core/ + history/,
// offline, keeping the old core/ as core.v6/. Safe to re-run after crash.
func convertV7(dir string, parse func(rec []byte) *Account, verify V7VerifyFunc) (*V7Report, error) {
	core := filepath.Join(dir, "core")
	hist := filepath.Join(dir, "history")
	tmpCore := filepath.Join(dir, v7CoreTmp)
	tmpHist := filepath.Join(dir, v7HistTmp)
	oldCore := filepath.Join(dir, v6CoreOld)
	oldHist := filepath.Join(dir, v6HistOld)

	// Crash recovery between renames.
	if !exists(core) && exists(oldCore) {
		if !exists(tmpCore) {
			return nil, fmt.Errorf("%s: neither core nor %s", dir, v7CoreTmp)
		}
		if err := os.Rename(tmpCore, core); err != nil {
			return nil, err
		}
		if exists(tmpHist) && !exists(hist) {
			if err := os.Rename(tmpHist, hist); err != nil {
				return nil, err
			}
		}
		return &V7Report{}, syncDir(dir)
	}
	if exists(tmpHist) && !exists(hist) && exists(oldCore) {
		if err := os.Rename(tmpHist, hist); err != nil {
			return nil, err
		}
		return &V7Report{}, syncDir(dir)
	}

	if exists(oldCore) {
		return nil, fmt.Errorf("%s exists: remove it first", oldCore)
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
	if len(have) != 4 || binary.LittleEndian.Uint32(have) != layoutV6 {
		return nil, fmt.Errorf("layout %x, not %d: nothing to convert", have, layoutV6)
	}

	if err := os.RemoveAll(tmpCore); err != nil {
		return nil, err
	}
	if err := os.RemoveAll(tmpHist); err != nil {
		return nil, err
	}
	dstCore, err := openPebble(tmpCore, 64, 64<<20, coreLBaseMaxBytes)
	if err != nil {
		return nil, err
	}
	dstHist, err := openPebble(tmpHist, historyCacheMB, 32<<20, 0)
	if err != nil {
		dstCore.Close()
		return nil, err
	}

	rep, err := convertV7Data(src, dstCore, dstHist, parse, verify)
	if err == nil {
		err = errors.Join(dstCore.Flush(), dstHist.Flush())
	}
	err = errors.Join(err, dstCore.Close(), dstHist.Close())
	if err != nil {
		return nil, err
	}

	if err := os.Rename(core, oldCore); err != nil {
		return nil, err
	}
	if exists(hist) {
		if err := os.Rename(hist, oldHist); err != nil {
			return nil, err
		}
	}
	if err := os.Rename(tmpCore, core); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpHist, hist); err != nil {
		return nil, err
	}
	return rep, syncDir(dir)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func convertV7Data(src, dstCore, dstHist *pebble.DB, parse func(rec []byte) *Account, verify V7VerifyFunc) (*V7Report, error) {
	rep := &V7Report{DiffCounts: map[string]int{}}

	cb := dstCore.NewBatch()
	defer func() { cb.Close() }()
	hb := dstHist.NewBatch()
	defer func() { hb.Close() }()

	flushCore := func() error {
		if cb.Len() <= 4<<20 {
			return nil
		}
		if err := cb.Commit(pebble.NoSync); err != nil {
			return err
		}
		cb.Close()
		cb = dstCore.NewBatch()
		return nil
	}
	flushHist := func() error {
		if hb.Len() <= 4<<20 {
			return nil
		}
		if err := hb.Commit(pebble.NoSync); err != nil {
			return err
		}
		hb.Close()
		hb = dstHist.NewBatch()
		return nil
	}

	// Pass 1: copy all non-account-subrow keys, move h/q/j to history/, rename email 'F' to 'M'.
	it, err := src.NewIter(nil)
	if err != nil {
		return nil, err
	}
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		if len(k) == 0 {
			continue
		}
		switch k[0] {
		case 'v':
			if len(k) == 1 {
				cb.Set(k, binary.LittleEndian.AppendUint32(nil, layout), nil)
				rep.CoreKeys++
			}
		case 'h', 'q', 'j':
			hb.Set(k, v, nil)
			rep.HistoryKeys++
			if err := flushHist(); err != nil {
				it.Close()
				return nil, err
			}
		case 'F':
			// Email users index: 'F' norm 0x00 id(4) -> len > 5 && k[len-5] == 0.
			// RegForm: 'F' id(4) -> len == 5.
			if len(k) > 5 && k[len(k)-5] == 0 {
				nk := append([]byte{'M'}, k[1:]...)
				cb.Set(nk, v, nil)
				rep.EmailUsers++
				rep.CoreKeys++
			} else {
				cb.Set(k, v, nil)
				rep.CoreKeys++
			}
		case 'l', '$', 'b', 'c', 'w', 'r', 'o', 'x', 'z', 'u':
			// Handled in Pass 2 (per-account merge) or dropped ('u').
		default:
			cb.Set(k, v, nil)
			rep.CoreKeys++
		}
		if err := flushCore(); err != nil {
			it.Close()
			return nil, err
		}
	}
	if err := it.Close(); err != nil {
		return nil, err
	}

	// Pass 2: merge 'l' with authoritative per-account rows ($, b, c, w, r, o, x, z)
	// using parallel sequential iterators over layout 6's ID-ordered ranges.
	openRange := func(p byte) (*pebble.Iterator, error) {
		it, err := src.NewIter(&pebble.IterOptions{LowerBound: []byte{p}, UpperBound: []byte{p + 1}})
		if err == nil {
			it.First()
		}
		return it, err
	}
	type subIter struct {
		prefix byte
		it     *pebble.Iterator
	}
	subPrefixes := []byte{'$', 'b', 'c', 'w', 'r', 'o', 'x', 'z'}
	subs := make([]subIter, len(subPrefixes))
	for i, p := range subPrefixes {
		sit, err := openRange(p)
		if err != nil {
			for j := 0; j < i; j++ {
				subs[j].it.Close()
			}
			return nil, err
		}
		subs[i] = subIter{prefix: p, it: sit}
	}
	defer func() {
		for _, s := range subs {
			s.it.Close()
		}
	}()

	advance := func(sit *pebble.Iterator, want byte, id uint32) ([]byte, bool, error) {
		for sit.Valid() {
			k := sit.Key()
			if len(k) != 5 || k[0] != want {
				sit.Next()
				continue
			}
			kid := binary.BigEndian.Uint32(k[1:5])
			if kid < id {
				sit.Next()
				continue
			}
			if kid == id {
				return sit.Value(), true, nil
			}
			return nil, false, nil
		}
		return nil, false, sit.Error()
	}

	lit, err := openRange('l')
	if err != nil {
		return nil, err
	}
	defer lit.Close()

	for ; lit.Valid(); lit.Next() {
		k, v := lit.Key(), lit.Value()
		if len(k) != 5 || len(v) < 2 || v[0] != localVersion {
			rep.Skipped++
			continue
		}
		id := binary.BigEndian.Uint32(k[1:5])
		oldRec := v[1:]
		a := parse(oldRec)
		if a.ID != id {
			rep.Skipped++
			continue
		}
		hadRow := map[byte]bool{}
		var totpRaw []byte
		for _, s := range subs {
			sv, ok, err := advance(s.it, s.prefix, id)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			switch s.prefix {
			case '$':
				if len(sv) == 8 {
					a.Counters.Money = int64(binary.BigEndian.Uint64(sv))
					hadRow['$'] = true
				}
			case 'b':
				// Skip legacy colliding block-list binary values (not JSON '{').
				if len(sv) > 0 && sv[0] == '{' {
					if json.Unmarshal(sv, &a.Counters.Moderation) == nil {
						hadRow['b'] = true
					}
				}
			case 'c':
				if json.Unmarshal(sv, &a.Counters.Activity) == nil {
					hadRow['c'] = true
				}
			case 'w':
				var op oldPerms
				if json.Unmarshal(sv, &op) == nil {
					if op.Userlevel != nil {
						a.Userlevel = *op.Userlevel
					}
					if op.Role != nil {
						a.Role = *op.Role
					}
					if op.TwoFA != nil {
						a.TwoFA = *op.TwoFA
					}
					hadRow['w'] = true
				}
			case 'r':
				if json.Unmarshal(sv, &a.Registration) == nil {
					hadRow['r'] = true
				}
			case 'o':
				if json.Unmarshal(sv, &a.Settings) == nil {
					hadRow['o'] = true
				}
			case 'x':
				if json.Unmarshal(sv, &a.Extra) == nil {
					hadRow['x'] = true
				}
			case 'z':
				totpRaw = append([]byte(nil), sv...)
				hadRow['z'] = true
			}
		}

		putAccountRows(cb, id, a)
		if totpRaw != nil {
			cb.Set(subKey(id, 'z'), totpRaw, nil)
		}
		rep.Accounts++
		if err := flushCore(); err != nil {
			return nil, err
		}
	}
	if err := lit.Error(); err != nil {
		return nil, err
	}
	if err := cb.Commit(pebble.Sync); err != nil {
		return nil, err
	}
	if err := hb.Commit(pebble.Sync); err != nil {
		return nil, err
	}

	// Pass 3: read back every account from dstCore and verify against src 'l'.
	if verify != nil {
		if err := verifyV7(src, dstCore, rep, verify); err != nil {
			return nil, err
		}
	}
	return rep, nil
}

func verifyV7(src, dstCore *pebble.DB, rep *V7Report, verify V7VerifyFunc) error {
	dstStore := &Store{db: dstCore}
	lit, err := src.NewIter(&pebble.IterOptions{LowerBound: []byte{'l'}, UpperBound: []byte{'m'}})
	if err != nil {
		return err
	}
	defer lit.Close()
	lit.First()

	// Track which old sub-rows existed in src so verify can tell stale-'l' diffs apart.
	subPrefixes := []byte{'$', 'b', 'c', 'w', 'r', 'o', 'x', 'z'}
	subs := make([]*pebble.Iterator, len(subPrefixes))
	for i, p := range subPrefixes {
		it, err := src.NewIter(&pebble.IterOptions{LowerBound: []byte{p}, UpperBound: []byte{p + 1}})
		if err != nil {
			for j := 0; j < i; j++ {
				subs[j].Close()
			}
			return err
		}
		it.First()
		subs[i] = it
	}
	defer func() {
		for _, it := range subs {
			it.Close()
		}
	}()

	hasOld := func(idx int, want byte, id uint32) bool {
		it := subs[idx]
		for it.Valid() {
			k := it.Key()
			if len(k) != 5 || k[0] != want {
				it.Next()
				continue
			}
			kid := binary.BigEndian.Uint32(k[1:5])
			if kid < id {
				it.Next()
				continue
			}
			if kid == id {
				if want == 'b' {
					v := it.Value()
					return len(v) > 0 && v[0] == '{'
				}
				return true
			}
			return false
		}
		return false
	}

	var verifyErr error
	err = dstStore.ScanAccounts(1, func(p *Person, a *Account) bool {
		for lit.Valid() {
			k := lit.Key()
			if len(k) != 5 {
				lit.Next()
				continue
			}
			kid := binary.BigEndian.Uint32(k[1:5])
			if kid < p.ID {
				lit.Next()
				continue
			}
			if kid == p.ID {
				v := lit.Value()
				if len(v) >= 2 && v[0] == localVersion {
					hadRow := map[byte]bool{}
					for i, sp := range subPrefixes {
						if hasOld(i, sp, p.ID) {
							hadRow[sp] = true
						}
					}
					diffs, verr := verify(p.ID, v[1:], a, hadRow)
					if verr != nil {
						verifyErr = fmt.Errorf("verify account #%d (%s): %w", p.ID, a.Name, verr)
						return false
					}
					for _, d := range diffs {
						rep.DiffCounts[d]++
					}
					rep.Verified++
				}
			}
			break
		}
		return true
	})
	if err != nil {
		return err
	}
	return verifyErr
}
