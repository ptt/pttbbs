// Package store keeps the read marks in Pebble, under
// $BBSHOME/db/readmark.db/:
//
//	'm' userid 0x00 bid(u32 BE) -> a board (marks encoding)
//	'p' userid                  -> published (u32 LE), the account's
//
// userid is lower case. A board is a row of its own so that a save merges
// only the boards changed, and a load is one prefix scan.
package store

import (
	"encoding/binary"
	"errors"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"

	"pttbbs/readmark/marks"
)

// Keep drops marks whose newest time is older than this: posts made a
// year before login count as read anyway (with a margin for long sessions).
const Keep = marks.Year + 35*24*3600

var ErrBadUser = errors.New("bad userid")

// Dir is where the database is.
func Dir(bbsHome string) string {
	return filepath.Join(bbsHome, "db", "readmark.db")
}

type Store struct {
	db    *pebble.DB
	locks [256]sync.Mutex
	now   func() time.Time
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	db, err := pebble.Open(dir, &pebble.Options{})
	if err != nil {
		return nil, err
	}
	return &Store{db: db, now: time.Now}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// ValidUser tells whether id can be a userid (as is_validuserid()).
func ValidUser(id string) bool {
	if len(id) < 2 || len(id) > 12 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return c0alpha(id[0])
}

func c0alpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func (s *Store) lock(id string) *sync.Mutex {
	h := fnv.New32a()
	h.Write([]byte(id))
	return &s.locks[h.Sum32()%uint32(len(s.locks))]
}

func boardPrefix(id string) []byte { return append([]byte{'m'}, append([]byte(id), 0)...) }

func boardKey(id string, bid uint32) []byte {
	return binary.BigEndian.AppendUint32(boardPrefix(id), bid)
}

func personKey(id string) []byte { return append([]byte{'p'}, id...) }

func prefixEnd(p []byte) []byte {
	end := append([]byte(nil), p...)
	end[len(end)-1]++
	return end
}

func (s *Store) expire() uint32 {
	now := s.now().Unix()
	if now <= Keep {
		return 0
	}
	return uint32(now - Keep)
}

// checkPerson drops the marks of another account of the same name (a
// different published) into b; published 0 is not known.
func (s *Store) checkPerson(b *pebble.Batch, id string, published uint32) error {
	v, closer, err := s.db.Get(personKey(id))
	if err == pebble.ErrNotFound {
		if published != 0 {
			return b.Set(personKey(id), binary.LittleEndian.AppendUint32(nil, published), nil)
		}
		return nil
	}
	if err != nil {
		return err
	}
	was := uint32(0)
	if len(v) == 4 {
		was = binary.LittleEndian.Uint32(v)
	}
	closer.Close()
	if published == 0 || was == published {
		return nil
	}
	p := boardPrefix(id)
	if err := b.DeleteRange(p, prefixEnd(p), nil); err != nil {
		return err
	}
	return b.Set(personKey(id), binary.LittleEndian.AppendUint32(nil, published), nil)
}

func (s *Store) load(id string) (map[uint32]*marks.Board, error) {
	p := boardPrefix(id)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: p, UpperBound: prefixEnd(p)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	out := map[uint32]*marks.Board{}
	for it.First(); it.Valid(); it.Next() {
		bs, err := marks.Decode(it.Value())
		if err != nil || len(bs) != 1 {
			continue
		}
		b := bs[0]
		out[b.BID] = &b
	}
	return out, it.Error()
}

// Load returns the marks of userid, dropping those expired.
func (s *Store) Load(id string, published uint32) ([]marks.Board, error) {
	if !ValidUser(id) {
		return nil, ErrBadUser
	}
	id = strings.ToLower(id)
	mu := s.lock(id)
	mu.Lock()
	defer mu.Unlock()

	b := s.db.NewBatch()
	defer b.Close()
	if err := s.checkPerson(b, id, published); err != nil {
		return nil, err
	}
	if !b.Empty() {
		if err := b.Commit(pebble.Sync); err != nil {
			return nil, err
		}
	}
	all, err := s.load(id)
	if err != nil {
		return nil, err
	}
	exp := s.expire()
	gc := s.db.NewBatch()
	defer gc.Close()
	out := make([]marks.Board, 0, len(all))
	for bid, bd := range all {
		if bd.Newest() <= exp {
			gc.Delete(boardKey(id, bid), nil)
			continue
		}
		out = append(out, *bd)
	}
	if !gc.Empty() {
		gc.Commit(pebble.NoSync)
	}
	return out, nil
}

// Save merges boards into the marks of userid.
func (s *Store) Save(id string, published uint32, boards []marks.Board) error {
	if !ValidUser(id) {
		return ErrBadUser
	}
	id = strings.ToLower(id)
	mu := s.lock(id)
	mu.Lock()
	defer mu.Unlock()

	b := s.db.NewBatch()
	defer b.Close()
	if err := s.checkPerson(b, id, published); err != nil {
		return err
	}
	// A person whose marks were just dropped has none to merge with.
	fresh := false
	if !b.Empty() {
		if err := b.Commit(pebble.Sync); err != nil {
			return err
		}
		b = s.db.NewBatch()
		defer b.Close()
		fresh = true
	}
	exp := s.expire()
	for i := range boards {
		src := &boards[i]
		dst := &marks.Board{BID: src.BID}
		if !fresh {
			v, closer, err := s.db.Get(boardKey(id, src.BID))
			if err == nil {
				if bs, err := marks.Decode(v); err == nil && len(bs) == 1 {
					dst = &bs[0]
				}
				closer.Close()
			} else if err != pebble.ErrNotFound {
				return err
			}
		}
		marks.Merge(dst, src)
		dst.Normalize(exp, marks.MaxRanges)
		if dst.Newest() <= exp {
			b.Delete(boardKey(id, src.BID), nil)
			continue
		}
		if err := b.Set(boardKey(id, src.BID), dst.Append(nil), nil); err != nil {
			return err
		}
	}
	return b.Commit(pebble.Sync)
}

// Delete drops all the marks of userid.
func (s *Store) Delete(id string) error {
	if !ValidUser(id) {
		return ErrBadUser
	}
	id = strings.ToLower(id)
	mu := s.lock(id)
	mu.Lock()
	defer mu.Unlock()
	b := s.db.NewBatch()
	defer b.Close()
	p := boardPrefix(id)
	b.DeleteRange(p, prefixEnd(p), nil)
	b.Delete(personKey(id), nil)
	return b.Commit(pebble.Sync)
}
