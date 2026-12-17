// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Applying a patch while gem.svc serves (or on a database nobody else has
// open), in units: an area, a listing shared by several places, or a
// subtree of a big one. A unit is its top listing and what lies below it
// that only it holds (one reference each); shared listings below are units
// of their own. Each unit is worked out from a snapshot without the
// writer's lock, then committed under it if the listings it rewrites (and
// their reference counts) are still as read: writes elsewhere do not make
// it start again. The byte totals it changes go up to the top, then above
// it through every parent (the parents of each listing are read once at
// the start, again if they changed: the counts tell). References to
// contents are moved one by one, their counts read again under the lock.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
)

// ByRootOptions control ApplyPatchByRoot.
type ByRootOptions struct {
	MaxNodes int           // entries a unit holds at most (big ones are split by directory)
	Pause    time.Duration // between units that changed something
	Tries    int           // per unit
	Workers  int           // units worked out at once (default 8; the commits take turns)
	Progress func(string)
	// Resume, if set, keeps which tops are done, so that a run that
	// stopped goes on where it was instead of reading them again.
	Resume Resume
}

// Resume keeps the tops ApplyPatchByRoot finished (by name) and the shared
// listings found below each, to queue them again.
type Resume interface {
	Finished(top string) (found []ListingID, ok bool)
	Finish(top string, found []ListingID) error
}

// unit is a directory below top (an area's top or a shared listing): its
// subtree (whole) or itself only.
type unit struct {
	top   ListingID
	name  string // for messages
	path  []string
	whole bool
}

// parentMap is who refers to each listing, as read at some time: a
// listing has one parent mostly, more if shared.
type parentMap struct {
	first map[ListingID]ListingID
	more  map[ListingID][]ListingID
	roots map[ListingID]int // references from areas (R keys)
}

func (pm *parentMap) parents(id ListingID) []ListingID {
	p, ok := pm.first[id]
	if !ok {
		return nil
	}
	return append([]ListingID{p}, pm.more[id]...)
}

// refs is how many references pm knows to id.
func (pm *parentMap) refs(id ListingID) uint64 {
	n := uint64(pm.roots[id] + len(pm.more[id]))
	if _, ok := pm.first[id]; ok {
		n++
	}
	return n
}

// readParents reads the listings once, in the order kept.
func (s *Store) readParents() (*parentMap, error) {
	snap := s.db.NewSnapshot()
	defer snap.Close()
	pm := &parentMap{first: map[ListingID]ListingID{}, more: map[ListingID][]ListingID{}, roots: map[ListingID]int{}}
	it, err := snap.NewIter(&pebble.IterOptions{LowerBound: []byte{pList}, UpperBound: []byte{pList + 1}})
	if err != nil {
		return nil, err
	}
	for it.First(); it.Valid(); it.Next() {
		id := ListingID(binary.BigEndian.Uint64(it.Key()[1:]))
		l, err := decodeListing(it.Value())
		if err != nil {
			it.Close()
			return nil, errorf(ErrCorruptRecord, "listing %d: %v", id, err)
		}
		for i := range l.Entries {
			if c := l.Entries[i].Child; l.Entries[i].Kind == KindDir {
				if _, ok := pm.first[c]; ok {
					pm.more[c] = append(pm.more[c], id)
				} else {
					pm.first[c] = id
				}
			}
		}
	}
	if err := it.Close(); err != nil {
		return nil, err
	}
	it, err = snap.NewIter(&pebble.IterOptions{LowerBound: []byte{pRoot}, UpperBound: []byte{pRoot + 1}})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		if id, n := binary.Uvarint(it.Value()); n > 0 {
			pm.roots[ListingID(id)]++
		}
	}
	return pm, it.Error()
}

// errStale tells that the parents read are no longer right.
var errStale = errors.New("storage: apply: the parents changed")

// ApplyPatchByRoot applies p to s (gem.svc's, or one nobody else has open)
// unit by unit: the areas, then the listings shared by several places.
func ApplyPatchByRoot(s *Store, p *Patch, sel Select, fn ConvertFunc, o ByRootOptions) (ConvertStats, error) {
	var total ConvertStats
	say := sayer(o.Progress)
	if s.opts.ReadOnly {
		return total, errors.New("storage: apply: the database is read only")
	}
	last, complete, err := p.Progress()
	if err != nil {
		return total, err
	}
	if !complete {
		return total, errors.New("storage: apply: the patch is incomplete: run convert-plan again (without -limit)")
	}
	if o.MaxNodes <= 0 {
		o.MaxNodes = 20000
	}
	if o.Tries <= 0 {
		o.Tries = 10
	}
	skipped, err := p.Skipped()
	if err != nil {
		return total, err
	}
	start := time.Now()
	pm, err := s.readParents()
	if err != nil {
		return total, err
	}
	say("parents of %d listings read (%v)", len(pm.first), time.Since(start).Round(time.Second))
	c := &converter{s: s, p: p, last: last, skipped: skipped, sel: sel, fn: fn,
		staged: map[BlobID]uint64{}, changed: map[BlobID]newBlob{}, same: map[BlobID]bool{}}
	c.say = say
	defer s.dropStaged(c.staged)
	if err := c.loadSets(s.db); err != nil {
		return total, err
	}
	say("%d contents in the patch, %d from before the plan (%v)", len(c.inPatch), len(c.old), time.Since(start).Round(time.Second))

	// The areas first, then each shared listing found below them.
	var tops []unit
	queued := map[ListingID]bool{}
	snap := s.db.NewSnapshot()
	it, err := snap.NewIter(&pebble.IterOptions{LowerBound: []byte{pRoot}, UpperBound: []byte{pRoot + 1}})
	if err != nil {
		snap.Close()
		return total, err
	}
	for it.First(); it.Valid(); it.Next() {
		if id, n := binary.Uvarint(it.Value()); n > 0 && !queued[ListingID(id)] {
			queued[ListingID(id)] = true
			tops = append(tops, unit{top: ListingID(id), name: string(it.Value()[n:])})
		}
	}
	it.Close()
	snap.Close()
	if o.Workers <= 0 {
		o.Workers = 8
	}
	// Waves: the areas, then the shared listings found in a wave, and so
	// on; the tops of a wave are worked out by o.Workers at once.
	var mu sync.Mutex // queued, next, total, done, lastSaid, firstErr
	var pmMu sync.Mutex
	var next, later []unit
	var firstErr error
	done, lastSaid := 0, time.Now()
	nTops := len(tops)
	queue := func(found []ListingID) { // with mu
		for _, id := range found {
			if !queued[id] {
				queued[id] = true
				next = append(next, unit{top: id, name: fmt.Sprintf("shared listing %d", id)})
			}
		}
	}
	process := func(t unit) error {
		if o.Resume != nil {
			if found, ok := o.Resume.Finished(t.name); ok {
				mu.Lock()
				queue(found)
				done++
				mu.Unlock()
				return nil
			}
		}
		units, below, err := s.planUnits(t, o.MaxNodes)
		if err != nil {
			return err
		}
		var tst ConvertStats
		found := below
		for _, u := range units {
			pmMu.Lock()
			cur := pm
			pmMu.Unlock()
			st, shared, err := s.applyUnit(c, &cur, u, o.Tries)
			if err != nil {
				return fmt.Errorf("%s %v: %w", u.name, u.path, err)
			}
			pmMu.Lock()
			if cur != pm && cur != nil {
				pm = cur // read again by this unit
			}
			pmMu.Unlock()
			found = append(found, shared...)
			addStats(&tst, st)
			if st.Updated > 0 && o.Pause > 0 {
				time.Sleep(o.Pause)
			}
		}
		if o.Resume != nil {
			if err := o.Resume.Finish(t.name, found); err != nil {
				return err
			}
		}
		mu.Lock()
		defer mu.Unlock()
		queue(found)
		addStats(&total, tst)
		done++
		if tst.Updated > 0 && tst.Updated >= 100 {
			say("%s: %d units, %s", t.name, len(units), tst)
		}
		if time.Since(lastSaid) >= 30*time.Second {
			lastSaid = time.Now()
			say("%d/%d tops (%d queued): %s (%v)", done, nTops, len(next), total, time.Since(start).Round(time.Second))
		}
		return nil
	}
	for wave := 0; len(tops) > 0; wave++ {
		work := make(chan unit)
		var wg sync.WaitGroup
		for w := 0; w < o.Workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for t := range work {
					err := process(t)
					mu.Lock()
					switch {
					case errors.Is(err, errBusy):
						later = append(later, t) // alone, after the wave
					case err != nil && firstErr == nil:
						firstErr = err
					}
					mu.Unlock()
				}
			}()
		}
		for _, t := range tops {
			mu.Lock()
			stop := firstErr != nil
			mu.Unlock()
			if stop {
				break
			}
			work <- t
		}
		close(work)
		wg.Wait()
		if firstErr != nil {
			return total, firstErr
		}
		for _, t := range later {
			if err := process(t); err != nil {
				return total, err
			}
		}
		later = nil
		say("wave %d done: %d tops, %s; %d shared listings next (%v)", wave, len(tops), total, len(next), time.Since(start).Round(time.Second))
		tops, next = next, nil
		nTops += len(tops)
	}
	say("done: %s (%v)", total, time.Since(start).Round(time.Second))
	return total, nil
}

func addStats(t *ConvertStats, s ConvertStats) {
	t.Blobs += s.Blobs
	t.Changed += s.Changed
	t.Merged += s.Merged
	t.BytesIn += s.BytesIn
	t.BytesOut += s.BytesOut
	t.Listings += s.Listings
	t.Updated += s.Updated
	t.Missing += s.Missing
}

// allRoots lists the roots (the areas and their trash), as kept.
func allRoots(r reader) ([]string, error) {
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: []byte{pRoot}, UpperBound: []byte{pRoot + 1}})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []string
	for it.First(); it.Valid(); it.Next() {
		if _, n := binary.Uvarint(it.Value()); n > 0 {
			out = append(out, string(it.Value()[n:]))
		}
	}
	return out, it.Error()
}

// planUnits splits t into units of at most max entries, by directory, and
// returns the shared listings it met where it split (units of their own).
func (s *Store) planUnits(t unit, max int) ([]unit, []ListingID, error) {
	snap := s.db.NewSnapshot()
	defer snap.Close()
	l, err := readListing(snap, t.top)
	if errors.Is(err, ErrCorruptRecord) {
		if _, gerr := getCopy(snap, idKey(pList, t.top)); errors.Is(gerr, pebble.ErrNotFound) {
			return nil, nil, nil // freed meanwhile
		}
	}
	if err != nil {
		return nil, nil, err
	}
	var units []unit
	var shared []ListingID
	var split func(path []string, l *Listing) error
	split = func(path []string, l *Listing) error {
		if l.Totals.Nodes() <= uint64(max) {
			units = append(units, unit{top: t.top, name: t.name, path: path, whole: true})
			return nil
		}
		units = append(units, unit{top: t.top, name: t.name, path: path})
		for i := range l.Entries {
			e := &l.Entries[i]
			if e.Kind != KindDir {
				continue
			}
			if n, err := readUvarint(snap, idKey(pRef, e.Child)); err != nil || n != 1 {
				if err != nil {
					return err
				}
				shared = append(shared, e.Child)
				continue
			}
			sub, err := readListing(snap, e.Child)
			if err != nil {
				return err
			}
			p := append(append([]string{}, path...), e.Name())
			if err := split(p, sub); err != nil {
				return err
			}
		}
		return nil
	}
	err = split(nil, l)
	return units, shared, err
}

// unitWork is what a unit changes, worked out from a snapshot.
type unitWork struct {
	listings map[ListingID]*Listing // rewritten
	seen     map[string]seenValue   // their keys and reference counts, as read
	moves    map[BlobID]int         // references taken from each old content
	adds     map[BlobID]*blobMeta   // references given to each new content (refs, size)
	shared   []ListingID            // shared listings below (units of their own)
}

type seenValue struct {
	v     []byte
	found bool
}

// converter decides what each content becomes, once per run (contents
// found the same are remembered up to a bound).
type converter struct {
	s       *Store
	p       *Patch
	last    uint64
	skipped map[BlobID]bool
	sel     Select
	fn      ConvertFunc
	staged  map[BlobID]uint64 // written, not yet recorded
	changed map[BlobID]newBlob
	same    map[BlobID]bool
	// The first 8 bytes of the hashes of the contents in the patch, and of
	// those stored before the plan (nothing to do), sorted: most files
	// are told apart without a read.
	inPatch, old []uint64

	mu   sync.Mutex // changed, same, staged
	fnMu sync.Mutex // fn (a filter is one process)
	say  func(string, ...any)
}

func prefixOf(h BlobID) uint64 { return binary.BigEndian.Uint64(h[:8]) }

func has(set []uint64, h BlobID) bool {
	x := prefixOf(h)
	i := sort.Search(len(set), func(i int) bool { return set[i] >= x })
	return i < len(set) && set[i] == x
}

// loadSets reads the hashes of the patch and those of the contents stored
// before the plan (but those the backup lacked).
func (c *converter) loadSets(r reader) error {
	it, err := c.p.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pPatch}, UpperBound: []byte{pPatch + 1}})
	if err != nil {
		return err
	}
	for it.First(); it.Valid(); it.Next() {
		if len(it.Key()) >= 9 {
			c.inPatch = append(c.inPatch, binary.BigEndian.Uint64(it.Key()[1:9]))
		}
	}
	if err := it.Close(); err != nil {
		return err
	}
	if it, err = r.NewIter(&pebble.IterOptions{LowerBound: []byte{pBlob}, UpperBound: []byte{pBlob + 1}}); err != nil {
		return err
	}
	for it.First(); it.Valid(); it.Next() {
		rec, err := decodeBlobRec(it.Key(), it.Value())
		if err != nil {
			it.Close()
			return err
		}
		if rec.meta.serial <= c.last && !c.skipped[rec.hash] {
			c.old = append(c.old, prefixOf(rec.hash))
		}
	}
	if err := it.Close(); err != nil {
		return err
	}
	slices.Sort(c.inPatch)
	slices.Sort(c.old)
	return nil
}

const maxSame = 4 << 20

// decide tells what content h becomes (changed false: stays), writing the
// new content into cb if it is not stored yet.
func (c *converter) decide(r reader, h BlobID, st *ConvertStats) (newBlob, bool, error) {
	c.mu.Lock()
	nb, ok := c.changed[h]
	same := c.same[h]
	c.mu.Unlock()
	if ok {
		return nb, true, nil
	}
	if same {
		return newBlob{}, false, nil
	}
	stay := func() (newBlob, bool, error) {
		c.mu.Lock()
		if len(c.same) < maxSame {
			c.same[h] = true
		}
		c.mu.Unlock()
		return newBlob{}, false, nil
	}
	var out []byte
	found := false
	if has(c.inPatch, h) {
		var err error
		if out, found, err = c.p.Get(h); err != nil {
			return newBlob{}, false, err
		}
	}
	if !found && has(c.old, h) {
		return stay() // in no patch, from before the plan
	}
	if !found {
		v, err := getCopy(r, blobKey(h))
		if err != nil {
			return newBlob{}, false, err
		}
		m, err := decodeBlobMeta(v)
		if err != nil {
			return newBlob{}, false, err
		}
		if (m.serial <= c.last && !c.skipped[h]) || (c.sel != nil && !c.sel(h, m.size)) {
			return stay()
		}
		data, err := c.s.readBlob(r, h)
		if errors.Is(err, ErrCorruptRecord) {
			// Its chunks are gone (see Store.Checkpoint): left as it is.
			st.Missing++
			if c.say != nil {
				c.say("%v: left as it is (gem.ctl find-content)", err)
			}
			return stay()
		}
		if err != nil {
			return newBlob{}, false, err
		}
		st.BytesIn += uint64(len(data))
		c.fnMu.Lock()
		out, ok, err = c.fn(data)
		c.fnMu.Unlock()
		if err != nil {
			return newBlob{}, false, err
		}
		if !ok {
			return stay()
		}
	}
	st.Blobs++
	nh := HashContent(out)
	if nh == h {
		return stay()
	}
	nb = newBlob{hash: nh, size: uint64(len(out))}
	st.Changed++
	// Written at once (synced before an index commit refers to it), so
	// that a unit of another worker may take it too.
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.staged[nh]; !ok {
		_, err := getCopy(r, blobKey(nh))
		switch {
		case errors.Is(err, pebble.ErrNotFound):
			serial := c.s.nextBlob.Add(1) - 1
			b := c.s.data.NewBatch()
			if err := writeChunks(b, serial, out); err != nil {
				b.Close()
				return newBlob{}, false, err
			}
			err := b.Commit(pebble.NoSync)
			b.Close()
			if err != nil {
				return newBlob{}, false, err
			}
			c.staged[nh] = serial
			st.BytesOut += uint64(len(out))
		case err != nil:
			return newBlob{}, false, err
		default:
			st.Merged++ // stored already
		}
	}
	// Bounded, as same: an upgrade changes nearly every content; one
	// forgotten is worked out again (and found stored).
	if len(c.changed) < maxSame {
		c.changed[h] = nb
	}
	if len(c.same) < maxSame {
		c.same[nh] = true // what it became is converted
	}
	return nb, true, nil
}

func (s *Store) applyUnit(c *converter, pm **parentMap, u unit, tries int) (ConvertStats, []ListingID, error) {
	rebuilt := false
	for try := 1; try <= tries; try++ {
		var st ConvertStats
		snap := s.db.NewSnapshot()
		w, err := s.workUnit(snap, c, *pm, u, &st)
		snap.Close()
		if errors.Is(err, errStale) && !rebuilt {
			if *pm, err = s.readParents(); err != nil {
				return st, nil, err
			}
			rebuilt = true
			continue
		}
		if err != nil || w == nil {
			return st, nil, err
		}
		if len(w.listings) == 0 {
			return st, w.shared, nil
		}
		ok, err := s.commitUnit(w, c)
		if err != nil {
			return st, nil, err
		}
		if ok {
			st.Updated = uint64(len(w.listings))
			return st, w.shared, nil
		}
	}
	return ConvertStats{}, nil, errBusy
}

// errBusy: a unit found its listings written meanwhile on every try (by
// other workers: the parents of shared listings are often the same).
var errBusy = errors.New("written meanwhile on every try")

// workUnit works out u from r: nil if its directory is gone, or shared now
// (then it is a unit of its own).
func (s *Store) workUnit(r reader, c *converter, pm *parentMap, u unit, st *ConvertStats) (*unitWork, error) {
	refs := func(id ListingID) (uint64, error) { return readUvarint(r, idKey(pRef, id)) }
	if _, err := getCopy(r, idKey(pList, u.top)); errors.Is(err, pebble.ErrNotFound) {
		return nil, nil
	}
	chain := []ListingID{u.top}
	l, err := readListing(r, u.top)
	if err != nil {
		return nil, err
	}
	lists := []*Listing{l}
	for _, name := range u.path {
		i := l.Find(-1, name)
		if i < 0 || l.Entries[i].Kind != KindDir {
			return nil, nil
		}
		id := l.Entries[i].Child
		if n, err := refs(id); err != nil || n != 1 {
			return nil, err
		}
		if l, err = readListing(r, id); err != nil {
			return nil, err
		}
		chain = append(chain, id)
		lists = append(lists, l)
	}

	w := &unitWork{listings: map[ListingID]*Listing{}, seen: map[string]seenValue{},
		moves: map[BlobID]int{}, adds: map[BlobID]*blobMeta{}}
	// convert converts the files of listing id, and below it if below (the
	// subdirectories only it holds), and returns how its bytes change.
	var convert func(id ListingID, l *Listing, below bool) (int64, error)
	convert = func(id ListingID, l *Listing, below bool) (int64, error) {
		st.Listings++
		var d int64
		changed := false
		for i := range l.Entries {
			e := &l.Entries[i]
			switch e.Kind {
			case KindFile:
				nb, ok, err := c.decide(r, e.Blob, st)
				if err != nil {
					return 0, err
				}
				if !ok {
					continue
				}
				w.moves[e.Blob]++
				if a := w.adds[nb.hash]; a != nil {
					a.refs++
				} else {
					w.adds[nb.hash] = &blobMeta{refs: 1, size: nb.size}
				}
				d += int64(nb.size) - int64(e.Size)
				e.Blob, e.Size = nb.hash, nb.size
				changed = true
			case KindDir:
				if !below {
					continue
				}
				n, err := refs(e.Child)
				if err != nil {
					return 0, err
				}
				if n != 1 {
					w.shared = append(w.shared, e.Child)
					continue
				}
				sub, err := readListing(r, e.Child)
				if err != nil {
					return 0, err
				}
				sd, err := convert(e.Child, sub, true)
				if err != nil {
					return 0, err
				}
				if sd != 0 {
					e.Sub.Bytes = uint64(int64(e.Sub.Bytes) + sd)
					d += sd
					changed = true
				}
			}
		}
		if changed {
			l.Totals.Bytes = uint64(int64(l.Totals.Bytes) + d)
			w.listings[id] = l
		}
		return d, nil
	}
	k := len(chain) - 1
	d, err := convert(chain[k], lists[k], u.whole)
	if err != nil {
		return nil, err
	}
	if len(w.listings) > 0 {
		// Up the chain to the top, which holds it alone.
		for i := k - 1; i >= 0 && d != 0; i-- {
			pl := lists[i]
			j := pl.Find(-1, u.path[i])
			pl.Entries[j].Sub.Bytes = uint64(int64(pl.Entries[j].Sub.Bytes) + d)
			pl.Totals.Bytes = uint64(int64(pl.Totals.Bytes) + d)
			w.listings[chain[i]] = pl
		}
		if d != 0 {
			if err := s.upFromTop(r, pm, u.top, d, w); err != nil {
				return nil, err
			}
		}
	}
	for id := range w.listings {
		for _, key := range [][]byte{idKey(pList, id), idKey(pRef, id)} {
			v, err := getCopy(r, key)
			if err != nil && !errors.Is(err, pebble.ErrNotFound) {
				return nil, err
			}
			w.seen[string(key)] = seenValue{v: v, found: err == nil}
		}
	}
	return w, nil
}

// upFromTop moves the byte totals above top (by d) through every parent,
// up to the tops of the areas: a listing above it by several ways moves by
// d for each.
func (s *Store) upFromTop(r reader, pm *parentMap, top ListingID, d int64, w *unitWork) error {
	above := map[ListingID]bool{}
	var climb func(id ListingID) error
	climb = func(id ListingID) error {
		n, err := readUvarint(r, idKey(pRef, id))
		if err != nil {
			return err
		}
		if n != pm.refs(id) {
			return errStale
		}
		for _, p := range pm.parents(id) {
			if !above[p] {
				above[p] = true
				if err := climb(p); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := climb(top); err != nil {
		return err
	}
	moved := map[ListingID]int64{top: d}
	var delta func(id ListingID) (int64, error)
	delta = func(id ListingID) (int64, error) {
		if v, ok := moved[id]; ok {
			return v, nil
		}
		l := w.listings[id]
		if l == nil {
			var err error
			if l, err = readListing(r, id); err != nil {
				return 0, err
			}
		}
		var sum int64
		for i := range l.Entries {
			e := &l.Entries[i]
			if e.Kind != KindDir || (e.Child != top && !above[e.Child]) {
				continue
			}
			cd, err := delta(e.Child)
			if err != nil {
				return 0, err
			}
			e.Sub.Bytes = uint64(int64(e.Sub.Bytes) + cd)
			sum += cd
		}
		l.Totals.Bytes = uint64(int64(l.Totals.Bytes) + sum)
		w.listings[id] = l
		moved[id] = sum
		return sum, nil
	}
	for id := range above {
		if _, err := delta(id); err != nil {
			return err
		}
	}
	return nil
}

// commitUnit commits w if the listings it rewrites, and their reference
// counts, are as read; false if not. The counts of the contents are read
// again here, as other areas may have changed them.
func (s *Store) commitUnit(w *unitWork, c *converter) (bool, error) {
	// The new contents first (written unsynced by decide).
	if err := s.data.LogData(nil, pebble.Sync); err != nil {
		return false, err
	}
	s.wmu.Lock()
	for k, want := range w.seen {
		v, err := getCopy(s.db, []byte(k))
		if err != nil && !errors.Is(err, pebble.ErrNotFound) {
			s.wmu.Unlock()
			return false, err
		}
		if (err == nil) != want.found || !bytes.Equal(v, want.v) {
			s.wmu.Unlock()
			return false, nil
		}
	}
	b := s.db.NewBatch()
	defer b.Close()
	for id, l := range w.listings {
		b.Set(idKey(pList, id), encodeListing(l), nil)
	}
	meta := func(h BlobID) (blobMeta, bool, error) {
		v, err := getCopy(s.db, blobKey(h))
		if errors.Is(err, pebble.ErrNotFound) {
			return blobMeta{}, false, nil
		}
		if err != nil {
			return blobMeta{}, false, err
		}
		m, err := decodeBlobMeta(v)
		return m, err == nil, err
	}
	var drop []uint64
	fail := func(err error) (bool, error) {
		s.wmu.Unlock()
		return false, err
	}
	for h, k := range w.moves {
		if _, ok := w.adds[h]; ok {
			return fail(fmt.Errorf("storage: apply: %s is both changed and what another changed into: the conversion is not idempotent", h))
		}
		m, ok, err := meta(h)
		if err != nil {
			return fail(err)
		}
		if !ok || m.refs < uint64(k) {
			return fail(errorf(ErrCorruptRecord, "blob %s has fewer references than the entries moved", h))
		}
		m.refs -= uint64(k)
		if m.refs == 0 {
			b.Delete(blobKey(h), nil)
			drop = append(drop, m.serial)
		} else {
			b.Set(blobKey(h), m.encode(), nil)
		}
	}
	var made []BlobID
	for nh, a := range w.adds {
		m, ok, err := meta(nh)
		if err != nil {
			return fail(err)
		}
		if ok {
			m.refs += a.refs
		} else {
			c.mu.Lock()
			serial, staged := c.staged[nh]
			c.mu.Unlock()
			if !staged {
				return fail(fmt.Errorf("storage: apply: %s was not written", nh))
			}
			m = blobMeta{refs: a.refs, size: a.size, serial: serial}
			made = append(made, nh)
		}
		b.Set(blobKey(nh), m.encode(), nil)
	}
	b.Set(keyNextBlob, binary.AppendUvarint(nil, s.nextBlob.Load()), nil)
	if err := b.Commit(pebble.Sync); err != nil {
		return fail(err)
	}
	s.wmu.Unlock()
	c.mu.Lock()
	for _, nh := range made {
		delete(c.staged, nh)
	}
	c.mu.Unlock()
	return true, s.dropContents(drop, pebble.Sync)
}

// dropStaged removes the contents written for a unit that none took.
func (s *Store) dropStaged(staged map[BlobID]uint64) {
	var serials []uint64
	for _, serial := range staged {
		serials = append(serials, serial)
	}
	s.dropContents(serials, pebble.Sync)
}
