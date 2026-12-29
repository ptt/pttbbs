// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package store keeps the persons of the BBS (Lemmy's person and
// local_user) in Pebble, under $BBSHOME/db/person.db/core/ (backed up;
// the logins are in sessions/, see sessions.go):
//
//	's'                              -> the next person ID (u32 BE)
//	'p' id(u32 BE)                   -> a person (JSON)
//	'n' lower(name)                  -> id: accounts not deleted
//	'a' nickname                     -> id: anonymous persons
//	'g' lower(name)                  -> id: legacy persons
//	'l' id                           -> local_user: version (1 byte) and
//	                                    the userec_t of the account; its
//	                                    texts are a Big5 copy of 'r' and 'o'
//	'H' lower(name) 0x00 id          -> since, until (u64 BE; until 0: now):
//	                                    who had a userid when
//	'R' time(u64 BE) id              -> ip: registrations, for the limits
//	'I'                              -> when .PASSWDS was imported (u64 BE)
//	'J' id, 'j' id time seq          -> the registration history (registered.go)
//	'U' id                           -> when it was last unlocked (inactive.go)
//	'u' slot firstlogin (u32 BE)     -> id: who held a slot, as layout 4
//	                                    kept it; only until the import
//	'v'                              -> layout (u32 LE)
//
// IDs and names are never reused: a deleted account keeps its person (the
// ID, name, firstlogin and why it was deleted), so that what it did still
// shows who did it, as Lemmy keeps deleted persons; a name once had ('H')
// is never another account's. The slots of .PASSWDS are gone; what each held at
// the import is in the table of legacy slots (package legacyslots).
package store

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/bloom"

	"bof/lib/pebblecache"
)

// layout 6 had UTF-8 'r'/'o' plus 'l' (userec_t).
// layout 7 drops 'l', clusters per-account rows under 'p'+id+sub, moves
// audit history (h/q/j) to history/, and moves email-users index to 'M';
// Upgrade makes it from the older ones.
const layout = 7

const (
	layoutV5 = 5
	layoutV6 = 6
)

var (
	// ErrLayoutV5 is a database Upgrade has not converted.
	ErrLayoutV5 = errors.New("person.db has Big5 texts (layout 5): stop person.svc and run person.ctl upgrade")
	// ErrLayoutV6 is one of layout 6.
	ErrLayoutV6 = errors.New("person.db has layout 6 (userec_t rows): stop person.svc and run person.ctl upgrade")
)

// MaxID is the largest person ID: Lemmy and its clients use int32.
const MaxID = 1<<31 - 1

// localVersion tags the local_user record: 1 is a raw userec_t.
const localVersion = 1

var (
	ErrNotFound   = errors.New("couldnt_find_person")
	ErrNameTaken  = errors.New("user_already_exists")
	ErrDeleted    = errors.New("bbs_person_deleted")
	ErrPurged     = errors.New("bbs_person_purged")
	ErrNotRemoved = errors.New("bbs_person_not_removed")
	ErrFull       = errors.New("bbs_no_person_id")
	ErrBadName    = errors.New("invalid_name")
)

// Kind tells what a person stands for.
type Kind uint8

const (
	// KindAccount is a BBS account (it has a local_user while not deleted).
	KindAccount Kind = iota
	// KindAnonymous is the nickname of anonymous posts; it must not lead
	// to the real author, which only nest.svc keeps.
	KindAnonymous
	// KindLegacy is the userid of an account that cannot be told any more.
	KindLegacy
)

// Person is Lemmy's person, and for an account the slot and firstlogin
// (user_t) that tell it apart from others of the same name.
type Person struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	Kind Kind   `json:"bbs_kind"`
	// BBS: the firstlogin of an account.
	Firstlogin uint32 `json:"bbs_firstlogin,omitempty"`
	Published  int64  `json:"published"` // when the person was made here
	Deleted    int64  `json:"deleted,omitempty"`
	// BBS: non-zero when permanently purged (cannot be restored); 0 with Deleted!=0 means removed.
	Purged  int64 `json:"bbs_purged_at,omitempty"`
	Updated int64 `json:"updated,omitempty"`
	// BBS: why an account was removed or purged.
	Deletion *Deletion `json:"bbs_deletion,omitempty"`
}

// Deletion is who deleted an account, how and why.
type Deletion struct {
	Kind   string `json:"kind,omitempty"` // e.g. KILL, VIOLATION, REQUEST
	By     uint32 `json:"by,omitempty"`   // the person ID of the sysop
	Reason Text   `json:"reason,omitempty"`
}

// Dir is where the databases are: core/ and sessions/.
func Dir(bbsHome string) string { return filepath.Join(bbsHome, "db", "person.db") }

type Store struct {
	dir     string // Dir(), not core/
	db      *pebble.DB
	hist    *History   // optional; failures logged and never block core/
	mu      sync.Mutex // allocations and the indexes of names and slots
	moneyMu sync.Mutex // balances
	now     func() time.Time
	// EmailMaxAccounts is how many accounts may verify one email (below
	// 1: one), see emails.go.
	EmailMaxAccounts int
}

// DefaultCacheMB is the Pebble block cache of core/ when Options.CacheMB <= 0.
const (
	DefaultCacheMB       = 512
	coreMemTableSize     = 32 << 20
	coreLBaseMaxBytes    = 128 << 20
	sessionsCacheMB      = 16
	sessionsMemTableSize = 4 << 20
)

// Options configures OpenWith for core/.
type Options struct {
	CacheMB int
}

func openPebble(dir string, cacheMB int, memTableSize uint64, lbase int64) (*pebble.DB, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	cache := pebblecache.New(int64(cacheMB)<<20, int64(memTableSize))
	defer cache.Unref()
	po := &pebble.Options{
		Cache:                       cache,
		MemTableSize:                memTableSize,
		MemTableStopWritesThreshold: 4,
		L0CompactionThreshold:       4,
		L0StopWritesThreshold:       64,
		LBaseMaxBytes:               lbase,
		Levels:                      make([]pebble.LevelOptions, 7),
	}
	filter := bloom.FilterPolicy(10)
	for i := range po.Levels {
		po.Levels[i].FilterPolicy = filter
	}
	return pebble.Open(dir, po)
}

// Open opens core/ in dir with DefaultCacheMB.
func Open(dir string) (*Store, error) { return OpenWith(dir, Options{}) }

// OpenWith opens core/ in dir with opts.
func OpenWith(dir string, opts Options) (*Store, error) {
	cacheMB := opts.CacheMB
	if cacheMB <= 0 {
		cacheMB = DefaultCacheMB
	}
	if err := unfinished(dir); err != nil {
		return nil, err
	}
	db, err := openPebble(filepath.Join(dir, "core"), cacheMB, coreMemTableSize, coreLBaseMaxBytes)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, db: db, now: time.Now}
	if err := s.checkLayout(); err != nil {
		db.Close()
		return nil, err
	}
	if h, err := OpenHistory(dir); err != nil {
		log.Printf("[person.svc] open history %s: %v (history disabled)", filepath.Join(dir, "history"), err)
	} else {
		s.hist = h
		s.ReplayPendingPurges()
	}
	return s, nil
}

func (s *Store) Close() error {
	var herr error
	if s.hist != nil {
		herr = s.hist.Close()
	}
	return errors.Join(s.db.Close(), herr)
}

// HasHistory reports whether history/ is open.
func (s *Store) HasHistory() bool { return s.hist != nil }

// HistoryBackupDir is where HistoryCheckpoint puts history backups by default.
func (s *Store) HistoryBackupDir() string { return filepath.Join(s.dir, "backup-history") }

// HistoryCheckpoint makes a consistent copy of history/ in dest.
func (s *Store) HistoryCheckpoint(dest string) error {
	if s.hist == nil {
		return ErrHistoryUnavailable
	}
	return s.hist.Checkpoint(dest)
}

// DisableHistory closes history/ for testing degraded operation.
func (s *Store) DisableHistory() {
	if s.hist != nil {
		_ = s.hist.Close()
		s.hist = nil
	}
}

// BackupDir is where Checkpoint puts backups by default.
func (s *Store) BackupDir() string { return filepath.Join(s.dir, "backup") }

// Checkpoint makes a consistent copy of the database in dest.
func (s *Store) Checkpoint(dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	return s.db.Checkpoint(dest, pebble.WithFlushedWAL())
}

func (s *Store) Metrics() string { return s.db.Metrics().String() }

func (s *Store) checkLayout() error {
	v, closer, err := s.db.Get([]byte{'v'})
	if errors.Is(err, pebble.ErrNotFound) {
		return s.setLayout(layout)
	}
	if err != nil {
		return err
	}
	have := uint32(0)
	if len(v) == 4 {
		have = binary.LittleEndian.Uint32(v)
	}
	closer.Close()
	switch have {
	case layout:
		return nil
	case layoutV6:
		return ErrLayoutV6
	case layoutV5:
		return ErrLayoutV5
	case 1, 2, 3, 4:
		return fmt.Errorf("person.db layout %d is too old; upgrade to layout 6 first", have)
	}
	return fmt.Errorf("person.db layout %x, want %d", v, layout)
}

func (s *Store) setLayout(n uint32) error {
	return s.db.Set([]byte{'v'}, binary.LittleEndian.AppendUint32(nil, n), pebble.Sync)
}

// backfillNames writes the name history of the accounts kept before it
// was (layout 1): each had its name since its firstlogin.
func (s *Store) backfillNames() error {
	b := s.db.NewBatch()
	n := 0
	err := s.Persons(func(p *Person) bool {
		if p.Kind != KindAccount {
			return true
		}
		since := int64(p.Firstlogin)
		if since == 0 {
			since = p.Published
		}
		b.Set(histKey(p.Name, p.ID), histValue(since, p.Deleted), nil)
		if n++; n%10000 == 0 {
			if b.Commit(pebble.NoSync) != nil {
				return false
			}
			b.Close()
			b = s.db.NewBatch()
		}
		return true
	})
	defer b.Close()
	if err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

func histKey(name string, id uint32) []byte {
	return u32(append(nameKey('H', name), 0), id)
}

func histValue(since, until int64) []byte {
	return binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint64(nil, uint64(since)), uint64(until))
}

// NameUse is who had a userid, from since until until (0: still);
// Released: a sysop gave it up for others when renaming.
type NameUse struct {
	ID       uint32 `json:"person_id"`
	Since    int64  `json:"since"`
	Until    int64  `json:"until,omitempty"`
	Released bool   `json:"released,omitempty"`
}

// NameHistory returns who had the userid name, oldest first.
func (s *Store) NameHistory(name string) ([]NameUse, error) {
	prefix := append(nameKey('H', name), 0)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixEnd(prefix)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []NameUse
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		if len(k) != len(prefix)+4 || (len(v) != 16 && len(v) != 17) {
			continue
		}
		out = append(out, NameUse{ID: binary.BigEndian.Uint32(k[len(prefix):]),
			Since: int64(binary.BigEndian.Uint64(v)), Until: int64(binary.BigEndian.Uint64(v[8:])),
			Released: len(v) == 17 && v[16] == 1})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since < out[j].Since })
	return out, it.Error()
}

// WhoHad is the person that had the userid name at t, 0 if none.
func (s *Store) WhoHad(name string, t int64) (uint32, error) {
	uses, err := s.NameHistory(name)
	if err != nil {
		return 0, err
	}
	for i := len(uses) - 1; i >= 0; i-- {
		u := uses[i]
		if u.Since <= t && (u.Until == 0 || t < u.Until) {
			return u.ID, nil
		}
	}
	return 0, nil
}

// NameTaken tells whether name is, or was, another account's than id's
// (any case): names are never given to another account.
func (s *Store) NameTaken(name string, id uint32) (bool, error) {
	if cur, err := s.ByName(name); err != nil || (cur != 0 && cur != id) {
		return cur != 0, err
	}
	uses, err := s.NameHistory(name)
	if err != nil {
		return false, err
	}
	for _, u := range uses {
		if u.ID != id && !u.Released {
			return true, nil
		}
	}
	return false, nil
}

// endName writes that person id no longer has name, into b; released:
// others may take it (and look like it).
func (s *Store) endName(b *pebble.Batch, name string, id uint32, now int64, released bool) {
	since := now
	if v, closer, err := s.db.Get(histKey(name, id)); err == nil {
		if len(v) >= 16 {
			since = int64(binary.BigEndian.Uint64(v))
		}
		closer.Close()
	}
	v := histValue(since, now)
	if released {
		v = append(v, 1)
		b.Delete(skelKey(name, id), nil)
	}
	b.Set(histKey(name, id), v, nil)
}

// AddRegistration writes that person id registered from ip at t.
func (s *Store) AddRegistration(t int64, id uint32, ip string) error {
	k := u32(binary.BigEndian.AppendUint64([]byte{'R'}, uint64(t)), id)
	return s.db.Set(k, []byte(ip), pebble.Sync)
}

// Registrations counts the registrations since t, in all and from ip.
func (s *Store) Registrations(t int64, ip string) (all, fromIP int, err error) {
	lo := binary.BigEndian.AppendUint64([]byte{'R'}, uint64(t))
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: lo, UpperBound: []byte{'S'}})
	if err != nil {
		return 0, 0, err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		all++
		if ip != "" && string(it.Value()) == ip {
			fromIP++
		}
	}
	return all, fromIP, it.Error()
}

// PruneRegistrations drops the registrations before t.
func (s *Store) PruneRegistrations(t int64) error {
	return s.db.DeleteRange([]byte{'R'}, binary.BigEndian.AppendUint64([]byte{'R'}, uint64(t)), pebble.Sync)
}

func u32(b []byte, v uint32) []byte { return binary.BigEndian.AppendUint32(b, v) }

func u64(b []byte, v uint64) []byte { return binary.BigEndian.AppendUint64(b, v) }

func idKey(prefix byte, id uint32) []byte { return u32([]byte{prefix}, id) }

func subKey(id uint32, sub byte) []byte {
	var k [6]byte
	k[0] = 'p'
	binary.BigEndian.PutUint32(k[1:5], id)
	k[5] = sub
	return k[:]
}

func accountUpperBound(id uint32) []byte {
	if id == ^uint32(0) {
		return []byte{'q'}
	}
	return idKey('p', id+1)
}

func nameKey(prefix byte, name string) []byte {
	return append([]byte{prefix}, strings.ToLower(name)...)
}

func (s *Store) getID(key []byte) (uint32, error) {
	v, closer, err := s.db.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer closer.Close()
	if len(v) != 4 {
		return 0, fmt.Errorf("bad id at %q", key)
	}
	return binary.BigEndian.Uint32(v), nil
}

// Get returns person id.
func (s *Store) Get(id uint32) (*Person, error) {
	v, closer, err := s.db.Get(idKey('p', id))
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	var p Person
	if err := json.Unmarshal(v, &p); err != nil {
		return nil, fmt.Errorf("person %d: %w", id, err)
	}
	return &p, nil
}

// ByName is the account (not deleted) named name, 0 if none.
func (s *Store) ByName(name string) (uint32, error) { return s.getID(nameKey('n', name)) }

// putAccountRows writes all non-zero per-account sub-rows for id into b.
func putAccountRows(b *pebble.Batch, id uint32, a *Account) {
	putMoney(b, id, a.Counters.Money)
	putAuth(b, id, Auth{FHash: a.FHash, BHash: a.BHash})
	putModeration(b, id, a.Counters.Moderation)
	putActivity(b, id, a.Counters.Activity)
	putPerms(b, id, Perms{Userlevel: a.Userlevel, Role: a.Role, TwoFA: a.TwoFA})
	putRegistration(b, id, &a.Registration)
	putSettings(b, id, &a.Settings)
	putExtra(b, id, &a.Extra)
}

// applyAccountSub decodes one 'p'+id+sub row into a.
func applyAccountSub(sub byte, v []byte, a *Account) {
	switch sub {
	case '$':
		if len(v) == 8 {
			a.Counters.Money = int64(binary.BigEndian.Uint64(v))
		}
	case 'a':
		var auth Auth
		if json.Unmarshal(v, &auth) == nil {
			a.FHash, a.BHash = auth.FHash, auth.BHash
		}
	case 'b':
		_ = json.Unmarshal(v, &a.Counters.Moderation)
	case 'c':
		_ = json.Unmarshal(v, &a.Counters.Activity)
	case 'o':
		_ = json.Unmarshal(v, &a.Settings)
	case 'r':
		_ = json.Unmarshal(v, &a.Registration)
	case 'w':
		var p Perms
		if json.Unmarshal(v, &p) == nil {
			a.Userlevel, a.Role, a.TwoFA = p.Userlevel, p.Role, p.TwoFA
		}
	case 'x':
		_ = json.Unmarshal(v, &a.Extra)
	}
}

// GetAccount loads person id and all its account rows in a single prefix scan.
func (s *Store) GetAccount(id uint32) (*Person, *Account, error) {
	if id == 0 {
		return nil, nil, ErrNotFound
	}
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: idKey('p', id),
		UpperBound: accountUpperBound(id),
	})
	if err != nil {
		return nil, nil, err
	}
	defer it.Close()
	var p *Person
	var a Account
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		if len(k) == 5 {
			var per Person
			if err := json.Unmarshal(v, &per); err != nil {
				return nil, nil, fmt.Errorf("person %d: %w", id, err)
			}
			p = &per
			if p.Kind != KindAccount {
				return nil, nil, ErrNotFound
			}
			if p.Deleted != 0 {
				return p, nil, ErrDeleted
			}
			a.ID = p.ID
			a.Name = p.Name
			a.Published = int64(p.Firstlogin)
			if a.Published == 0 {
				a.Published = p.Published
			}
		} else if len(k) == 6 && p != nil {
			applyAccountSub(k[5], v, &a)
		}
	}
	if err := it.Error(); err != nil {
		return nil, nil, err
	}
	if p == nil {
		return nil, nil, ErrNotFound
	}
	return p, &a, nil
}

// GetAuthInfo reads only the rows needed for AUTH/LOGIN/CHECK_LOGIN in one prefix scan.
func (s *Store) GetAuthInfo(id uint32, needLastHost bool) (*AuthInfo, error) {
	if id == 0 {
		return nil, ErrNotFound
	}
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: idKey('p', id),
		UpperBound: accountUpperBound(id),
	})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var info AuthInfo
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		if len(k) == 5 {
			var per Person
			if err := json.Unmarshal(v, &per); err != nil {
				return nil, fmt.Errorf("person %d: %w", id, err)
			}
			if per.Kind != KindAccount {
				return nil, ErrNotFound
			}
			if per.Deleted != 0 {
				return nil, ErrDeleted
			}
			info.Person = &per
		} else if len(k) == 6 && info.Person != nil {
			switch k[5] {
			case 'a':
				_ = json.Unmarshal(v, &info.Auth)
			case 'w':
				_ = json.Unmarshal(v, &info.Perms)
			case 'c':
				if needLastHost {
					var act struct {
						LastHost string `json:"lasthost,omitempty"`
					}
					_ = json.Unmarshal(v, &act)
					info.LastHost = act.LastHost
				}
			}
		}
	}
	if err := it.Error(); err != nil {
		return nil, err
	}
	if info.Person == nil {
		return nil, ErrNotFound
	}
	return &info, nil
}

// ScanAccounts iterates live accounts from person ID from on, in a single scan.
func (s *Store) ScanAccounts(from uint32, fn func(p *Person, a *Account) bool) error {
	if from < 1 {
		from = 1
	}
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: idKey('p', from),
		UpperBound: []byte{'q'},
	})
	if err != nil {
		return err
	}
	defer it.Close()
	var curP *Person
	var curA Account
	flush := func() bool {
		if curP == nil {
			return true
		}
		ok := fn(curP, &curA)
		curP = nil
		curA = Account{}
		return ok
	}
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		if len(k) == 5 {
			if !flush() {
				return it.Error()
			}
			var per Person
			if err := json.Unmarshal(v, &per); err != nil {
				continue
			}
			if per.Kind != KindAccount || per.Deleted != 0 {
				continue
			}
			curP = &per
			curA = Account{ID: per.ID, Name: per.Name, Published: int64(per.Firstlogin)}
			if curA.Published == 0 {
				curA.Published = per.Published
			}
		} else if len(k) == 6 && curP != nil {
			if binary.BigEndian.Uint32(k[1:5]) == curP.ID {
				applyAccountSub(k[5], v, &curA)
			}
		}
	}
	flush()
	return it.Error()
}

// fastJSONUint extracts a non-negative integer field from flat JSON written by encoding/json.
func fastJSONUint(b, key []byte) (uint64, bool) {
	i := bytes.Index(b, key)
	if i < 0 {
		return 0, false
	}
	j := i + len(key)
	var v uint64
	if j >= len(b) || b[j] < '0' || b[j] > '9' {
		return 0, false
	}
	for ; j < len(b) && b[j] >= '0' && b[j] <= '9'; j++ {
		v = v*10 + uint64(b[j]-'0')
	}
	return v, true
}

// fastJSONStr extracts a plain (unescaped) string field from flat JSON.
func fastJSONStr(b, key []byte) (string, bool) {
	i := bytes.Index(b, key)
	if i < 0 {
		return "", false
	}
	j := i + len(key)
	if j >= len(b) || b[j] != '"' {
		return "", false
	}
	j++
	start := j
	for ; j < len(b); j++ {
		if b[j] == '\\' {
			return "", false // fallback to json.Unmarshal
		}
		if b[j] == '"' {
			return string(b[start:j]), true
		}
	}
	return "", false
}

var (
	jKeyID           = []byte(`"id":`)
	jKeyName         = []byte(`"name":`)
	jKeyKind         = []byte(`"bbs_kind":`)
	jKeyFirstlogin   = []byte(`"bbs_firstlogin":`)
	jKeyPublished    = []byte(`"published":`)
	jKeyDeleted      = []byte(`"deleted":`)
	jKeyUserlevel    = []byte(`"userlevel":`)
	jKeyRole         = []byte(`"bbs_role":`)
	jKeyShowNSFW     = []byte(`"show_nsfw":`)
	jKeyBadpost      = []byte(`"badpost":`)
	jKeyNumLoginDays = []byte(`"numlogindays":`)
)

// ScanShm iterates live accounts in a single pass, decoding only the fields
// required by person SHM (skipping registration, auth, extra, money, 2FA).
func (s *Store) ScanShm(fn func(ShmEntry) error) error {
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: idKey('p', 1),
		UpperBound: []byte{'q'},
	})
	if err != nil {
		return err
	}
	defer it.Close()
	var curID uint32
	var cur ShmEntry
	flush := func() error {
		if curID == 0 {
			return nil
		}
		err := fn(cur)
		curID = 0
		cur = ShmEntry{}
		return err
	}
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		if len(k) == 5 {
			if err := flush(); err != nil {
				return err
			}
			if d, ok := fastJSONUint(v, jKeyDeleted); ok && d != 0 {
				continue
			}
			if kind, ok := fastJSONUint(v, jKeyKind); ok && kind != uint64(KindAccount) {
				continue
			}
			id, okID := fastJSONUint(v, jKeyID)
			name, okName := fastJSONStr(v, jKeyName)
			if !okID || !okName {
				var per struct {
					ID         uint32 `json:"id"`
					Name       string `json:"name"`
					Kind       Kind   `json:"bbs_kind"`
					Firstlogin uint32 `json:"bbs_firstlogin"`
					Published  int64  `json:"published"`
					Deleted    int64  `json:"deleted"`
				}
				if json.Unmarshal(v, &per) != nil || per.Kind != KindAccount || per.Deleted != 0 || per.Name == "" {
					continue
				}
				curID = per.ID
				pub := int64(per.Firstlogin)
				if pub == 0 {
					pub = per.Published
				}
				cur = ShmEntry{PersonID: per.ID, UserID: per.Name, Published: pub}
				continue
			}
			if name == "" {
				continue
			}
			fl, _ := fastJSONUint(v, jKeyFirstlogin)
			pub := int64(fl)
			if pub == 0 {
				p2, _ := fastJSONUint(v, jKeyPublished)
				pub = int64(p2)
			}
			curID = uint32(id)
			cur = ShmEntry{PersonID: curID, UserID: name, Published: pub}
		} else if len(k) == 6 && curID != 0 && binary.BigEndian.Uint32(k[1:5]) == curID {
			switch k[5] {
			case 'w':
				if ul, ok := fastJSONUint(v, jKeyUserlevel); ok {
					cur.Userlevel = uint32(ul)
				}
				if r, ok := fastJSONUint(v, jKeyRole); ok {
					cur.Role = uint32(r)
				}
			case 'o':
				if nsfw, ok := fastJSONUint(v, jKeyShowNSFW); ok && nsfw != 0 {
					cur.ShowNSFW = true
				}
			case 'b':
				if bp, ok := fastJSONUint(v, jKeyBadpost); ok {
					cur.Badpost = uint8(min(bp, 255))
				}
			case 'c':
				if ld, ok := fastJSONUint(v, jKeyNumLoginDays); ok {
					cur.NumLoginDays = uint32(min(ld, 1<<32-1))
				}
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	return it.Error()
}

// ShmEntryOf reads the ShmEntry of live account id in one prefix scan.
func (s *Store) ShmEntryOf(id uint32) (ShmEntry, error) {
	p, a, err := s.GetAccount(id)
	if err != nil {
		return ShmEntry{}, err
	}
	pub := int64(p.Firstlogin)
	if pub == 0 {
		pub = p.Published
	}
	return ShmEntry{
		PersonID:     p.ID,
		UserID:       p.Name,
		Published:    pub,
		Userlevel:    a.Userlevel,
		Role:         a.Role,
		ShowNSFW:     a.ShowNSFW != 0,
		Badpost:      uint8(clampInt(int64(a.Badpost), 0, 255)),
		NumLoginDays: uint32(clampInt(a.NumLoginDays, 0, 1<<32-1)),
	}, nil
}

// CreateAccountFull atomically creates person and all its account rows.
func (s *Store) CreateAccountFull(a *Account, verifiedEmail string, syncWrite bool) (*Person, error) {
	if a.Name == "" || strings.ContainsAny(a.Name, " \t\r\n") {
		return nil, ErrBadName
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if syncWrite {
		if err := s.NameRefused(a.Name, 0); err != nil {
			return nil, err
		}
	} else if id, err := s.ByName(a.Name); err != nil {
		return nil, err
	} else if id != 0 {
		return nil, ErrNameTaken
	}
	if err := s.EmailAvailable(verifiedEmail, 0); err != nil {
		return nil, err
	}
	b := s.db.NewBatch()
	defer b.Close()
	id, err := s.alloc(b)
	if err != nil {
		return nil, err
	}
	var ev *EmailEvent
	if ev, err = s.useEmail(b, verifiedEmail, id); err != nil {
		return nil, err
	}
	firstlogin := uint32(a.Published)
	p := &Person{ID: id, Name: a.Name, Kind: KindAccount,
		Firstlogin: firstlogin, Published: s.now().Unix()}
	if err := s.putPerson(b, p); err != nil {
		return nil, err
	}
	b.Set(nameKey('n', a.Name), u32(nil, id), nil)
	since := int64(firstlogin)
	if since == 0 {
		since = p.Published
	}
	b.Set(histKey(a.Name, id), histValue(since, 0), nil)
	b.Set(skelKey(a.Name, id), nil, nil)
	putAccountRows(b, id, a)
	wo := pebble.NoSync
	if syncWrite {
		wo = pebble.Sync
	}
	if err := b.Commit(wo); err != nil {
		return nil, err
	}
	if ev != nil {
		s.writeEmailEvent(id, *ev)
	}
	return p, nil
}

// PutAccountData writes all account sub-rows for an existing account id.
func (s *Store) PutAccountData(id uint32, a *Account, syncWrite bool) error {
	b := s.db.NewBatch()
	defer b.Close()
	putAccountRows(b, id, a)
	wo := pebble.NoSync
	if syncWrite {
		wo = pebble.Sync
	}
	return b.Commit(wo)
}

func (s *Store) putPerson(b *pebble.Batch, p *Person) error {
	v, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return b.Set(idKey('p', p.ID), v, nil)
}

// alloc takes the next ID into b; s.mu is held.
func (s *Store) alloc(b *pebble.Batch) (uint32, error) {
	next, err := s.getID([]byte{'s'})
	if err != nil {
		return 0, err
	}
	if next == 0 {
		next = 1
	}
	if next > MaxID {
		return 0, ErrFull
	}
	return next, b.Set([]byte{'s'}, u32(nil, next+1), nil)
}

// NextID is the ID the next person will get.
func (s *Store) NextID() (uint32, error) {
	next, err := s.getID([]byte{'s'})
	return max(next, 1), err
}

// CreateAccount makes the person of a new account.
func (s *Store) CreateAccount(name string, firstlogin uint32) (*Person, error) {
	return s.createAccount(name, firstlogin, pebble.Sync, true, "")
}

// CreateVerified is CreateAccount of an account that verified email (""
// if none) at once: ErrEmailTaken or ErrEmailBlocked if it may not.
func (s *Store) CreateVerified(name string, firstlogin uint32, email string) (*Person, error) {
	return s.createAccount(name, firstlogin, pebble.Sync, true, email)
}

// ImportAccount is CreateAccount not synced, for many at once (call Flush
// after them), of accounts .PASSWDS has: names had before are theirs.
func (s *Store) ImportAccount(name string, firstlogin uint32) (*Person, error) {
	return s.createAccount(name, firstlogin, pebble.NoSync, false, "")
}

// Imported tells whether .PASSWDS was imported.
func (s *Store) Imported() (bool, error) {
	_, closer, err := s.db.Get([]byte{'I'})
	if errors.Is(err, pebble.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	closer.Close()
	return true, nil
}

// SetImported records that .PASSWDS was imported, for good.
func (s *Store) SetImported() error {
	return s.db.Set([]byte{'I'}, u64(nil, uint64(s.now().Unix())), pebble.Sync)
}

// SlotHistory calls fn with each holder of a slot kept by layout 4.
func (s *Store) SlotHistory(fn func(slot, firstlogin, id uint32)) error {
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{'u'}, UpperBound: []byte{'v'}})
	if err != nil {
		return err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		if len(k) == 9 && len(v) == 4 {
			fn(binary.BigEndian.Uint32(k[1:]), binary.BigEndian.Uint32(k[5:]), binary.BigEndian.Uint32(v))
		}
	}
	return it.Error()
}

// DropSlotHistory drops what SlotHistory reads, once imported.
func (s *Store) DropSlotHistory() error {
	return s.db.DeleteRange([]byte{'u'}, []byte{'v'}, pebble.Sync)
}

// Flush syncs what was written without.
func (s *Store) Flush() error {
	err := s.db.LogData(nil, pebble.Sync)
	if s.hist != nil {
		if herr := s.hist.Flush(); herr != nil {
			log.Printf("[person.svc] flush history: %v", herr)
		}
	}
	return err
}

func (s *Store) createAccount(name string, firstlogin uint32, wo *pebble.WriteOptions,
	history bool, email string) (*Person, error) {
	if name == "" || strings.ContainsAny(name, " \t\r\n") {
		return nil, ErrBadName
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if history {
		if err := s.NameRefused(name, 0); err != nil {
			return nil, err
		}
	} else if id, err := s.ByName(name); err != nil {
		return nil, err
	} else if id != 0 {
		return nil, ErrNameTaken
	}
	if err := s.EmailAvailable(email, 0); err != nil {
		return nil, err
	}
	b := s.db.NewBatch()
	defer b.Close()
	id, err := s.alloc(b)
	if err != nil {
		return nil, err
	}
	var ev *EmailEvent
	if ev, err = s.useEmail(b, email, id); err != nil {
		return nil, err
	}
	p := &Person{ID: id, Name: name, Kind: KindAccount,
		Firstlogin: firstlogin, Published: s.now().Unix()}
	if err := s.putPerson(b, p); err != nil {
		return nil, err
	}
	b.Set(nameKey('n', name), u32(nil, id), nil)
	since := int64(firstlogin)
	if since == 0 {
		since = p.Published
	}
	b.Set(histKey(name, id), histValue(since, 0), nil)
	b.Set(skelKey(name, id), nil, nil)
	if err := b.Commit(wo); err != nil {
		return nil, err
	}
	if ev != nil {
		s.writeEmailEvent(id, *ev)
	}
	return p, nil
}

// ReplayPendingPurges finishes history/ cleanup for any accounts whose
// purge was interrupted between core/ and history/ (marked by 'D'+id).
func (s *Store) ReplayPendingPurges() {
	if s.hist == nil {
		return
	}
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{'D'}, UpperBound: []byte{'E'}})
	if err != nil {
		log.Printf("[person.svc] scan pending purges: %v", err)
		return
	}
	var ids []uint32
	for it.First(); it.Valid(); it.Next() {
		if k := it.Key(); len(k) == 5 {
			ids = append(ids, binary.BigEndian.Uint32(k[1:5]))
		}
	}
	it.Close()
	for _, id := range ids {
		if err := s.hist.PurgePerson(id); err != nil {
			log.Printf("[person.svc] replay history purge #%d: %v", id, err)
			continue
		}
		if err := s.db.Delete(idKey('D', id), pebble.Sync); err != nil {
			log.Printf("[person.svc] clear pending purge #%d: %v", id, err)
		}
	}
}

// loadAccountRaw loads person id and all its account sub-rows regardless of Deleted state.
func (s *Store) loadAccountRaw(id uint32) (*Person, *Account, error) {
	if id == 0 {
		return nil, nil, ErrNotFound
	}
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: idKey('p', id),
		UpperBound: accountUpperBound(id),
	})
	if err != nil {
		return nil, nil, err
	}
	defer it.Close()
	var p *Person
	var a Account
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		if len(k) == 5 {
			var per Person
			if err := json.Unmarshal(v, &per); err != nil {
				return nil, nil, fmt.Errorf("person %d: %w", id, err)
			}
			p = &per
			if p.Kind != KindAccount {
				return nil, nil, ErrNotFound
			}
			a.ID = p.ID
			a.Name = p.Name
			a.Published = int64(p.Firstlogin)
			if a.Published == 0 {
				a.Published = p.Published
			}
		} else if len(k) == 6 && p != nil {
			applyAccountSub(k[5], v, &a)
		}
	}
	if err := it.Error(); err != nil {
		return nil, nil, err
	}
	if p == nil {
		return nil, nil, ErrNotFound
	}
	return p, &a, nil
}

// Remove marks account id as removed (deleted != 0, purged == 0), disables
// login by dropping 'n', and keeps all account data for RestoreRemoved.
func (s *Store) Remove(id uint32, d *Deletion) (*Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if p.Kind != KindAccount {
		return nil, ErrNotFound
	}
	if p.Purged != 0 {
		return nil, ErrPurged
	}
	if p.Deleted != 0 {
		return nil, ErrDeleted
	}
	b := s.db.NewBatch()
	defer b.Close()
	p.Deleted = s.now().Unix()
	p.Deletion = d
	if err := s.putPerson(b, p); err != nil {
		return nil, err
	}
	if cur, _ := s.ByName(p.Name); cur == id {
		b.Delete(nameKey('n', p.Name), nil)
	}
	s.endName(b, p.Name, id, p.Deleted, false)
	if err := b.Commit(pebble.Sync); err != nil {
		return nil, err
	}
	return p, nil
}

// RestoreRemoved restores a previously removed (not purged) account.
func (s *Store) RestoreRemoved(id uint32) (*Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if p.Kind != KindAccount {
		return nil, ErrNotFound
	}
	if p.Purged != 0 {
		return nil, ErrPurged
	}
	if p.Deleted == 0 {
		return nil, ErrNotRemoved
	}
	if cur, err := s.ByName(p.Name); err != nil {
		return nil, err
	} else if cur != 0 && cur != id {
		return nil, ErrNameTaken
	}
	b := s.db.NewBatch()
	defer b.Close()
	p.Deleted = 0
	p.Deletion = nil
	p.Updated = s.now().Unix()
	if err := s.putPerson(b, p); err != nil {
		return nil, err
	}
	b.Set(nameKey('n', p.Name), u32(nil, id), nil)
	// Restore name history 'until' back to 0 (active).
	since := int64(p.Firstlogin)
	if since == 0 {
		since = p.Published
	}
	if v, closer, err := s.db.Get(histKey(p.Name, id)); err == nil {
		if len(v) >= 16 {
			since = int64(binary.BigEndian.Uint64(v))
		}
		closer.Close()
	}
	b.Set(histKey(p.Name, id), histValue(since, 0), nil)
	if err := b.Commit(pebble.Sync); err != nil {
		return nil, err
	}
	return p, nil
}

// Account lifecycle states returned by AccountState.
const (
	StateNone    = "none"
	StateActive  = "active"
	StateRemoved = "removed"
	StatePurged  = "purged"
)

// AccountState reports whether an account (by id or userid) is active,
// removed (reversible), purged (permanent), or nonexistent.
func (s *Store) AccountState(id uint32, name string) (state string, pid uint32, published uint32, err error) {
	classify := func(p *Person) (string, uint32, uint32) {
		pub := p.Firstlogin
		if pub == 0 {
			pub = uint32(p.Published)
		}
		switch {
		case p.Purged != 0:
			return StatePurged, p.ID, pub
		case p.Deleted != 0:
			return StateRemoved, p.ID, pub
		default:
			return StateActive, p.ID, pub
		}
	}
	if id != 0 {
		p, err := s.Get(id)
		if errors.Is(err, ErrNotFound) {
			return StateNone, 0, 0, nil
		}
		if err != nil {
			return StateNone, 0, 0, err
		}
		if p.Kind != KindAccount {
			return StateNone, 0, 0, nil
		}
		st, pid, pub := classify(p)
		return st, pid, pub, nil
	}
	if name == "" {
		return StateNone, 0, 0, nil
	}
	if cur, err := s.ByName(name); err != nil {
		return StateNone, 0, 0, err
	} else if cur != 0 {
		p, err := s.Get(cur)
		if err != nil {
			return StateNone, 0, 0, err
		}
		st, pid, pub := classify(p)
		return st, pid, pub, nil
	}
	uses, err := s.NameHistory(name)
	if err != nil {
		return StateNone, 0, 0, err
	}
	for i := len(uses) - 1; i >= 0; i-- {
		p, err := s.Get(uses[i].ID)
		if err != nil || p.Kind != KindAccount || !strings.EqualFold(p.Name, name) {
			continue
		}
		st, pid, pub := classify(p)
		return st, pid, pub, nil
	}
	return StateNone, 0, 0, nil
}

// Purge permanently wipes account id (live or removed): deletes all account
// sub-rows, regforms (F/G/Q), verifications (V/W), J/U/B, and history/
// (h/q/j, replayed after a crash by 'D'). Its emails stay blocked ('e').
func (s *Store) Purge(id uint32, d *Deletion) (*Person, *Account, error) {
	s.mu.Lock()
	p, a, err := s.loadAccountRaw(id)
	if err != nil {
		s.mu.Unlock()
		return nil, nil, err
	}
	if p.Purged != 0 {
		s.mu.Unlock()
		return nil, nil, ErrPurged
	}
	old := *p
	now := s.now().Unix()
	b := s.db.NewBatch()
	if p.Deleted == 0 {
		p.Deleted = now
	}
	p.Purged = now
	if d != nil {
		p.Deletion = d
	}
	if err := s.putPerson(b, p); err != nil {
		b.Close()
		s.mu.Unlock()
		return nil, nil, err
	}
	if cur, _ := s.ByName(p.Name); cur == id {
		b.Delete(nameKey('n', p.Name), nil)
	}
	s.endName(b, p.Name, id, p.Deleted, false)

	if err := s.unbindEmails(b, id); err != nil {
		b.Close()
		s.mu.Unlock()
		return nil, nil, err
	}

	// Delete per-account sub-rows ($, a, b, c, o, r, w, x, z).
	b.DeleteRange(subKey(id, 0), accountUpperBound(id), nil)

	// Delete registration form (F/G/Q).
	var rf RegForm
	if ok, err := getJSON(s.db, idKey('F', id), &rf); err == nil && ok {
		b.Delete(idKey('F', id), nil)
		if rf.ID != 0 {
			b.Delete(idKey('G', rf.ID), nil)
			b.Delete(regFormQueueKey(rf.SubmittedAt, rf.ID), nil)
		}
	}

	// Delete verifications (V/W).
	if vs, err := s.Verifications(id); err == nil {
		for _, v := range vs {
			b.Delete(verKey(id, v.Method), nil)
			b.Delete(u32(verByPrefix(v.Method, v.Key), id), nil)
		}
	}

	// Delete J (ever registered), U (unlocked), B (blocks).
	b.Delete(idKey('J', id), nil)
	b.Delete(idKey('U', id), nil)
	b.Delete(blockKey(id), nil)

	// Write pending history-purge marker so a crash before history/ cleanup
	// is replayed on next startup.
	b.Set(idKey('D', id), u64(nil, uint64(now)), nil)

	err = b.Commit(pebble.Sync)
	b.Close()
	s.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}

	if s.hist != nil {
		if herr := s.hist.PurgePerson(id); herr != nil {
			log.Printf("[person.svc] history purge #%d (will replay on restart): %v", id, herr)
		} else if cerr := s.db.Delete(idKey('D', id), pebble.Sync); cerr != nil {
			log.Printf("[person.svc] clear pending purge #%d: %v", id, cerr)
		}
	}
	return &old, a, nil
}

// Abandon drops account id made by CreateAccount that could not be kept.
func (s *Store) Abandon(id uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.Get(id)
	if err != nil {
		return err
	}
	b := s.db.NewBatch()
	defer b.Close()
	p.Deleted = s.now().Unix()
	p.Deletion = &Deletion{Kind: "ABANDONED"}
	if err := s.putPerson(b, p); err != nil {
		return err
	}
	if cur, _ := s.ByName(p.Name); cur == id {
		b.Delete(nameKey('n', p.Name), nil)
	}
	b.Delete(histKey(p.Name, id), nil)
	b.Delete(skelKey(p.Name, id), nil)
	b.DeleteRange(subKey(id, 0), accountUpperBound(id), nil)
	return b.Commit(pebble.Sync)
}

// RenameOptions are what a sysop may decide when renaming: the new name
// may look like another's (names had by others are still refused), and
// the old one may be given up for others.
type RenameOptions struct {
	Lookalike bool
	Release   bool
}

// Rename gives account id the name to.
func (s *Store) Rename(id uint32, to string) (*Person, error) {
	return s.RenameWith(id, to, RenameOptions{})
}

// RenameWith is Rename as a sysop decided (o).
func (s *Store) RenameWith(id uint32, to string, o RenameOptions) (*Person, error) {
	if to == "" || strings.ContainsAny(to, " \t\r\n") {
		return nil, ErrBadName
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if p.Kind != KindAccount {
		return nil, ErrNotFound
	}
	if p.Deleted != 0 {
		return nil, ErrDeleted
	}
	if o.Lookalike {
		if taken, err := s.NameTaken(to, id); err != nil {
			return nil, err
		} else if taken {
			return nil, ErrNameTaken
		}
	} else if err := s.NameRefused(to, id); err != nil {
		return nil, err
	}
	b := s.db.NewBatch()
	defer b.Close()
	b.Delete(nameKey('n', p.Name), nil)
	b.Set(skelKey(to, id), nil, nil)
	now := s.now().Unix()
	if !strings.EqualFold(p.Name, to) {
		s.endName(b, p.Name, id, now, o.Release)
		b.Set(histKey(to, id), histValue(now, 0), nil)
	}
	p.Name = to
	p.Updated = now
	if err := s.putPerson(b, p); err != nil {
		return nil, err
	}
	b.Set(nameKey('n', to), u32(nil, id), nil)
	if err := b.Commit(pebble.Sync); err != nil {
		return nil, err
	}
	return p, nil
}

// Anonymous is the person of the nickname of anonymous posts, made if new.
func (s *Store) Anonymous(nickname string) (uint32, error) {
	return s.byKey(KindAnonymous, append([]byte{'a'}, nickname...), nickname)
}

// Legacy is the person of a userid whose account cannot be told any more,
// made (deleted) if new.
func (s *Store) Legacy(name string) (uint32, error) {
	return s.byKey(KindLegacy, nameKey('g', name), name)
}

func (s *Store) byKey(kind Kind, key []byte, name string) (uint32, error) {
	if name == "" || strings.ContainsAny(name, "\r\n") {
		return 0, ErrBadName
	}
	if id, err := s.getID(key); err != nil || id != 0 {
		return id, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, err := s.getID(key); err != nil || id != 0 {
		return id, err
	}
	b := s.db.NewBatch()
	defer b.Close()
	id, err := s.alloc(b)
	if err != nil {
		return 0, err
	}
	now := s.now().Unix()
	p := &Person{ID: id, Name: name, Kind: kind, Published: now}
	if kind == KindLegacy {
		p.Deleted = now
	}
	if err := s.putPerson(b, p); err != nil {
		return 0, err
	}
	b.Set(key, u32(nil, id), nil)
	return id, b.Commit(pebble.Sync)
}

// Persons calls fn with each person, in ID order, until it returns false.
func (s *Store) Persons(fn func(*Person) bool) error {
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{'p'}, UpperBound: []byte{'q'}})
	if err != nil {
		return err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		if len(it.Key()) != 5 {
			continue
		}
		var p Person
		if err := json.Unmarshal(it.Value(), &p); err != nil {
			return fmt.Errorf("person at %x: %w", it.Key(), err)
		}
		if !fn(&p) {
			break
		}
	}
	return it.Error()
}
