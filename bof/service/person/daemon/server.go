// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon serves the persons, by package svcrpc. Errors are named as
// Lemmy's. All texts on the wire are UTF-8 (account texts use SGR 66 and
// escapes for bytes that are no text (bof/lib/svctext)).
//
// The commands are in commands.go, money.go, login.go, telnet.go, totp.go
// and regform.go; README.md lists them.
package daemon

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/svcstats"
	"bof/lib/wire"
	"bof/service/person/protocol"
	"bof/service/person/store"
	"bof/siteapi"
)

const (
	ioTimeout = 5 * time.Second
	// Accounts imported at once (one sync of person.db).
	assignBatch = 5000
)

// SocketPath is where person.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "person.svc.sock")
}

// Fields are what person.svc reads of a userec_t.
type Fields struct {
	UserID     string
	Firstlogin uint32
	PersonID   uint32
	Userlevel  uint32
	Role       uint32
	TwoFA      uint8  // u_2fa
	PasswordFP string // tells the password apart
	LastHost   string // where the last login came from
	Money      int32  // the copy in the record
	// The counters as the record has them, for an account person.svc has
	// none of yet.
	Counters     store.Counters
	Registration store.Registration
	Settings     store.Settings
	Extra        store.Extra
}

// Accounts is the records of the accounts, by person ID, and the person
// SHM made from them (passwd.Passwd).
type Accounts interface {
	Register(id uint32, a *store.Account) error
	// Account is what a record says.
	Account(rec []byte) *store.Account
	// Import keeps rec, as stored (from .PASSWDS), as the record of id.
	Import(id uint32, rec []byte) error
	Read(id uint32) ([]byte, error)
	// Scan and List walk the records in order of person ID.
	Scan(fn func(id uint32, rec []byte) error) error
	List(from uint32, fn func(id uint32, rec []byte) bool) error
	// ScanDisk reads the accounts of .PASSWDS of an older site, by slot
	// (an error wrapping os.ErrNotExist if there is no .PASSWDS).
	ScanDisk(fn func(uid int, rec []byte) error) error
	SetPassword(id uint32, fhash, bhash string) error
	SetMoney(id uint32, money int32) error
	SetCounters(id uint32, c *store.Counters) error
	SetUserlevel(id uint32, level uint32) error
	SetTwoFA(id uint32, mode uint8) error
	SetRole(id uint32, role uint32) error
	SetUserID(id uint32, userid string) error
	// The most accounts there may be, and how many the person SHM has.
	Capacity() int
	Count() int
	// The person SHM, which person.svc writes for readers: made again for
	// capacity accounts and filled (ShmFill, ShmPrune, then ShmReady),
	// changed (ShmPut, ShmRemove, ShmRename; the setters above keep it) or
	// dropped. ShmFill skips accounts changed since ShmMake, and ShmPrune
	// keeps them.
	ShmMake(capacity int) error
	ShmPut(rec []byte) error
	ShmFill(rec []byte) error
	ShmReady()
	ShmRetire()
	ShmRemove(id uint32)
	ShmPrune() int
	ShmRename(id uint32, to string)
	SetRegistration(id uint32, r *store.Registration) error
	SetSettings(id uint32, st *store.Settings, x *store.Extra) error
	CheckPassword(rec, password []byte) bool
	// The copy of the 2FA in the home of userid (.otpauth): read, written
	// (nil: removed); and whether code is the TOTP code of secret now.
	LoadTOTP(userid string) (*store.TOTP, bool)
	SaveTOTP(userid string, t *store.TOTP) error
	CheckTOTP(secret string, code []byte) bool
	LogAttempt(userid string, ok bool, host string)
}

type Server struct {
	store *store.Store
	sess  *store.Sessions
	accts Accounts
	parse func([]byte) Fields
	// MatchID checks whether a raw record belongs to a live account id without
	// calling parse (nil: fall back to parse).
	MatchID  func([]byte, uint32) bool
	rpc      *svcrpc.Server
	stop     chan struct{}
	stopOnce sync.Once
	stats    *svcstats.Recorder
	// StatsLog gets one JSON line of command stats per day and on shutdown.
	StatsLog string
	acct     sync.Mutex // REGISTER, PURGE, RENAME and SYNC, one at a time
	buildMu  sync.Mutex // one BuildShm at a time
	// A change of the store and its copy in the record, per account.
	acctLocks [64]sync.Mutex
	Verbose   bool
	BBSHome   string
	// Logins: the key of the JWTs and their iss, the userlevels that must
	// have 2FA to log in, and the clock (nil: time.Now).
	JWTKey    []byte
	Issuer    string
	TOTPPerms uint32
	DevSite   bool // skip 2FA checks on login (dev/test sites only)
	Now       func() time.Time
	// Registrations at most a day, an hour, and a day from one IP (0: no
	// limit).
	RegisterDailyMax, RegisterHourlyMax, RegisterIPDailyMax int
	// Money requests answered lately, by request_id.
	requests requests
	// Telnet logins waiting for a 2FA code, by nonce.
	mu         sync.Mutex
	challenges map[string]*challenge
	// The table of legacy slots Import writes, by WriteSlots: slots[i] is
	// of slot i+1, others are those a slot had besides.
	LegacySlots string
	WriteSlots  func(path string, slots []siteapi.LegacySlot, others []siteapi.LegacySlotHolder) error
	// ImportForce marks .PASSWDS imported even if accounts could not be,
	// or there is none while person.db has persons.
	ImportForce bool
	// Prune leaves accounts out of Import (nil: none), listed in
	// LegacySlots+PrunedSuffix.
	Prune *Prune
	// Evidence tells the accounts imported that ever registered.
	Evidence *Evidence
	// Disposable tells a throwaway email, never given back (nil: none).
	Disposable func(email string) bool
	// Inactivity tells when accounts become inactive (zero: never).
	Inactivity Inactivity
	// Entries of the person SHM (0: the capacity of accounts); it is set
	// by the operator, never grown on its own, so a restart keeps it.
	ShmCapacity int
	shmCap      atomic.Int64 // that of the SHM built
	shmWarned   atomic.Int64 // when the SHM was last said nearly full
	// Fatalf stops person.svc (nil: log.Fatalf), e.g. accounts not fitting
	// the person SHM.
	Fatalf func(format string, v ...any)

	watchMu  sync.Mutex
	watchers map[chan []byte]struct{}
}

// NewServer serves st and its logins sess, with accts (read by parse).
func NewServer(st *store.Store, sess *store.Sessions, accts Accounts, parse func([]byte) Fields) *Server {
	s := &Server{store: st, sess: sess, accts: accts, parse: parse,
		stop: make(chan struct{}), stats: svcstats.New()}
	s.rpc = &svcrpc.Server{Name: "person.svc", MaxRequest: maxRequest, Handle: s.handle, Status: s.status,
		Streams: map[string]func(net.Conn, *svcrpc.Request){protocol.CmdWatch: func(c net.Conn, _ *svcrpc.Request) { s.handleWatch(c) }}}
	return s
}

func (s *Server) matchID(rec []byte, id uint32) bool {
	if s.MatchID != nil {
		return s.MatchID(rec, id)
	}
	f := s.parse(rec)
	return f.UserID != "" && f.PersonID == id
}

func (s *Server) Listen(path string) error { return s.rpc.Listen(path) }

// StartShm builds the person SHM before returning, so that services
// started after Listen find it ready.
func (s *Server) StartShm() { s.buildShm() }

// errShmTooSmall: the accounts do not fit the person SHM.
var errShmTooSmall = errors.New("bbs_too_many_users")

// buildShm is BuildShm in the background: accounts not fitting stop
// person.svc, as readers would not find them.
func (s *Server) buildShm() {
	if err := s.BuildShm(); errors.Is(err, errShmTooSmall) {
		fatal := s.Fatalf
		if fatal == nil {
			fatal = log.Fatalf
		}
		fatal("[person.svc] %v", err)
	}
}

func (s *Server) shmCapacity() int {
	if s.ShmCapacity > 0 {
		return s.ShmCapacity
	}
	return s.accts.Capacity()
}

// BuildShm makes the person SHM again from the records, then lets readers
// use it.
func (s *Server) BuildShm() error {
	s.buildMu.Lock()
	defer s.buildMu.Unlock()
	capacity := s.shmCapacity()
	start := time.Now()
	if err := s.accts.ShmMake(capacity); err != nil {
		log.Printf("[person.svc] person SHM: %v", err)
		return err
	}
	s.shmCap.Store(int64(capacity))
	n, lost := 0, 0
	// The scan reads a snapshot: what changes meanwhile is put by its
	// change, and neither overwritten (ShmFill) nor pruned.
	err := s.accts.Scan(func(id uint32, rec []byte) error {
		if s.matchID(rec, id) {
			n++
			if lost > 0 || s.accts.ShmFill(rec) != nil {
				lost++ // counted, to tell how many there are
			}
		}
		return nil
	})
	if err == nil && lost > 0 {
		err = fmt.Errorf("%w: %d accounts, the person SHM holds %d: set shm-capacity to more (e.g. %d) and start again",
			errShmTooSmall, n, capacity, n+n/10+100000)
	}
	if err != nil {
		log.Printf("[person.svc] person SHM: %v", err)
		s.accts.ShmRetire()
		return err
	}
	pruned := s.accts.ShmPrune()
	s.accts.ShmReady()
	log.Printf("[person.svc] person SHM: %d of %d accounts, %d pruned (%s)", n, capacity, pruned,
		time.Since(start).Round(time.Millisecond))
	s.checkShmRoom()
	return nil
}

// checkShmRoom tells whether the person SHM has room for one more
// (errTooManyUsers), saying so (at most hourly) when nearly full.
func (s *Server) checkShmRoom() error {
	capacity := int(s.shmCap.Load())
	if capacity <= 0 {
		return nil // not built: nothing to fill
	}
	n := s.accts.Count()
	if n*10 >= capacity*9 {
		now := time.Now().Unix()
		if last := s.shmWarned.Load(); now-last >= 3600 && s.shmWarned.CompareAndSwap(last, now) {
			log.Printf("[person.svc] WARNING: person SHM %d of %d accounts: raise shm-capacity at the next restart",
				n, capacity)
		}
	}
	if n >= capacity {
		return errTooManyUsers
	}
	return nil
}

func (s *Server) Serve() error {
	logged := make(chan struct{})
	if s.StatsLog != "" {
		go func() {
			defer close(logged)
			svcstats.Daily(s.stop, s.writeStats)
		}()
	} else {
		close(logged)
	}
	s.rpc.Serve()
	s.stopOnce.Do(func() { close(s.stop) })
	<-logged
	return nil
}

func (s *Server) writeStats() {
	rep := s.stats.Report(true)
	var n int64
	for _, c := range rep.Commands {
		n += c.Count
	}
	log.Printf("[person.svc] stats: %d commands", n)
	if err := svcstats.Append(s.StatsLog, rep); err != nil {
		log.Printf("[person.svc] stats log: %v", err)
	}
}

func (s *Server) Stop() {
	s.stopOnce.Do(func() { close(s.stop) })
	s.rpc.Stop()
}

// Register makes the account a, registered from ip, and returns its person ID.
func (s *Server) Register(a *store.Account, ip string) (uint32, error) {
	if a.Name == "" {
		return 0, store.ErrBadName
	}
	s.acct.Lock()
	defer s.acct.Unlock()
	if err := s.underLimits(ip); err != nil {
		return 0, err
	}
	if err := s.checkShmRoom(); err != nil {
		return 0, err
	}
	p, err := s.store.CreateVerified(a.Name, uint32(a.Published), string(a.Email))
	if err != nil {
		return 0, err
	}
	err = s.store.PutTexts(p.ID, &a.Registration, &a.Settings)
	if err == nil {
		err = s.accts.Register(p.ID, a)
	}
	if err != nil {
		// The ID is spent, but not the name: it was never used.
		if perr := s.store.Abandon(p.ID); perr != nil {
			log.Printf("[person.svc] REGISTER %s: purge #%d: %v", a.Name, p.ID, perr)
		}
		return 0, err
	}
	if _, err := s.store.SetMoney(p.ID, a.Money); err != nil {
		log.Printf("[person.svc] REGISTER %s: money: %v", a.Name, err)
	}
	if err := s.store.AddRegistration(s.clock().Unix(), p.ID, ip); err != nil {
		log.Printf("[person.svc] REGISTER %s: count: %v", a.Name, err)
	}
	log.Printf("[person.svc] REGISTER %s: #%d from %s", a.Name, p.ID, ip)
	return p.ID, nil
}

// underLimits tells whether one more may register (from ip).
func (s *Server) underLimits(ip string) error {
	now := s.clock().Unix()
	day, fromIP, err := s.store.Registrations(now-86400, ip)
	if err != nil {
		return err
	}
	hour, _, err := s.store.Registrations(now-3600, "")
	if err != nil {
		return err
	}
	over := func(n, max int) bool { return max > 0 && n >= max }
	switch {
	case over(day, s.RegisterDailyMax):
		log.Printf("[person.svc] REGISTER: %d today, the daily limit", day)
	case over(hour, s.RegisterHourlyMax):
		log.Printf("[person.svc] REGISTER: %d this hour, the hourly limit", hour)
	case ip != "" && over(fromIP, s.RegisterIPDailyMax):
		log.Printf("[person.svc] REGISTER: %d today from %s, the limit of an IP", fromIP, ip)
	default:
		return nil
	}
	return errRegLimit
}

// SetPassword writes the password hashes of account id, named userid, and
// ends its logins.
func (s *Server) SetPassword(id uint32, userid, fhash, bhash string) error {
	s.acct.Lock()
	defer s.acct.Unlock()
	f, err := s.accountRec(id)
	if err != nil {
		return err
	}
	if !strings.EqualFold(f.UserID, userid) {
		return store.ErrNotFound
	}
	if err := s.accts.SetPassword(id, fhash, bhash); err != nil {
		return err
	}
	n, err := s.sess.DeleteTokens(id)
	if err != nil {
		log.Printf("[person.svc] SET_PASSWORD %s: logins: %v", userid, err)
	}
	log.Printf("[person.svc] SET_PASSWORD %s: #%d, %d logins ended", f.UserID, id, n)
	s.notifyAuthChanged(id, "password")
	return nil
}

// ListAccounts gives up to n accounts from person from on, in order of person
// ID, fewer if they are too large for a reply.
func (s *Server) ListAccounts(from uint32, n int) (svcmsg.Msg, error) {
	var out svcmsg.Msg
	size := 0
	from = max(from, 1)
	texts, err := s.store.TextScan(from)
	if err != nil {
		return nil, err
	}
	defer texts.Close()
	var terr error
	err = s.accts.List(from, func(id uint32, rec []byte) bool {
		if !s.matchID(rec, id) {
			return true
		}
		start := len(out)
		a := s.accts.Account(rec)
		if terr = texts.Texts(id, &a.Registration, &a.Settings); terr != nil {
			return false
		}
		wire.Add(&out, a)
		for _, f := range out[start:] {
			size += len(f.Key) + len(f.Value) + 8
		}
		n--
		return n > 0 && size < maxAccounts
	})
	return out, cmpOr(err, terr)
}

// scan calls fn with each account, in order of person ID.
func (s *Server) scan(fn func(id uint32, f Fields)) error {
	texts, err := s.store.TextScan(1)
	if err != nil {
		return err
	}
	defer texts.Close()
	return s.accts.Scan(func(id uint32, rec []byte) error {
		f := s.parse(rec)
		if f.UserID == "" || f.PersonID != id {
			return nil
		}
		if err := texts.Texts(id, &f.Registration, &f.Settings); err != nil {
			return err
		}
		fn(id, f)
		return nil
	})
}

// Account gives account id: its record, with the texts of the store.
func (s *Server) Account(id uint32) (*store.Account, error) {
	if id == 0 {
		return nil, store.ErrNotFound
	}
	p, err := s.store.Get(id)
	if err != nil {
		return nil, err
	}
	if p.Kind != store.KindAccount || p.Deleted != 0 {
		return nil, store.ErrNotFound
	}
	rec, err := s.accts.Read(id)
	if err != nil {
		return nil, err
	}
	if !s.matchID(rec, id) {
		return nil, store.ErrNotFound
	}
	a := s.accts.Account(rec)
	return a, s.store.Texts(id, &a.Registration, &a.Settings)
}

// Archive is what is kept of a purged account, for the archive of its
// home (the purged homes, see purge_user_account()).
type Archive struct {
	Person *store.Person `json:"person"`
	Money  int64         `json:"bbs_money"`
	// The userec_t as stored.
	Userec []byte `json:"bbs_userec"`
}

// Purge deletes account id, named userid, for d (nil: not told), and
// returns its archive.
func (s *Server) Purge(id uint32, userid string, d *store.Deletion) ([]byte, error) {
	s.acct.Lock()
	defer s.acct.Unlock()
	// No copy into the record may come after it is dropped.
	defer s.lockAccts(id)()
	rec, f, err := s.record(id)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(f.UserID, userid) {
		return nil, store.ErrNotFound
	}
	money, _, _ := s.store.Money(id)
	p, _, err := s.store.Purge(id, d)
	if err != nil {
		return nil, err
	}
	s.accts.ShmRemove(id)
	if _, err := s.sess.DeleteTokens(id); err != nil {
		log.Printf("[person.svc] PURGE %s: logins of #%d: %v", f.UserID, id, err)
	}
	log.Printf("[person.svc] PURGE %s: #%d", f.UserID, id)
	s.notifyAuthChanged(id, "purge")
	return json.Marshal(Archive{Person: p, Money: money, Userec: rec})
}

// Rename renames account id from from to to, before the BBS does.
func (s *Server) Rename(id uint32, from, to string, o store.RenameOptions) (uint32, error) {
	s.acct.Lock()
	defer s.acct.Unlock()
	f, err := s.accountRec(id)
	if err != nil {
		return 0, err
	}
	if !strings.EqualFold(f.UserID, from) {
		return 0, store.ErrNotFound
	}
	if _, err := s.store.RenameWith(id, to, o); err != nil {
		return 0, err
	}
	// The record too.
	if err := s.accts.SetUserID(id, to); err != nil {
		log.Printf("[person.svc] RENAME %s: record of #%d: %v", f.UserID, id, err)
		s.accts.ShmRename(id, to)
	}
	log.Printf("[person.svc] RENAME %s -> %s: #%d %+v", f.UserID, to, id, o)
	s.notifyAuthChanged(id, "rename")
	return id, nil
}

// Import imports the accounts of .PASSWDS of an older site, once: each
// gets a person (oldest firstlogin first) and its record, and the table of
// legacy slots (LegacySlots) gets what each slot held, with the holders
// person.db of layout 4 kept; then person.db is marked imported and
// .PASSWDS is never read again. Persons kept from an earlier run (by name
// and firstlogin) are taken again. Accounts that could not be imported
// stop it (written to LegacySlots.problems), unless ImportForce.
func (s *Server) Import() error {
	if done, err := s.store.Imported(); err != nil || done {
		return err
	}
	if s.WriteSlots == nil {
		return errors.New("WriteSlots is not set")
	}
	start := time.Now()
	var todo []candidate
	var pruned []string
	err := s.accts.ScanDisk(func(uid int, rec []byte) error {
		f := s.parse(rec)
		if f.UserID == "" {
			return nil
		}
		if why := s.pruneWhy(f); why != "" {
			pruned = append(pruned, fmt.Sprintf("%d %s %s", uid, f.UserID, why))
			return nil
		}
		todo = append(todo, candidate{uid, f.UserID, f.Firstlogin, append([]byte(nil), rec...)})
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		// A new site; else .PASSWDS is missing (wrong BBSHOME, not restored).
		if next, err := s.store.NextID(); err != nil {
			return err
		} else if next > 1 && !s.ImportForce {
			return errors.New("no .PASSWDS, but person.db has persons: put .PASSWDS back, or -import-force")
		}
		log.Printf("[person.svc] IMPORT: no .PASSWDS, nothing to import")
		return s.store.SetImported()
	}
	if err != nil {
		return err
	}
	sort.Slice(todo, func(i, j int) bool {
		if todo[i].firstlogin != todo[j].firstlogin {
			return todo[i].firstlogin < todo[j].firstlogin
		}
		return todo[i].uid < todo[j].uid
	})
	slots := 0
	for _, c := range todo {
		slots = max(slots, c.uid)
	}
	table := make([]siteapi.LegacySlot, slots)
	var problems []string
	for i := 0; i < len(todo); i += assignBatch {
		if err := s.importBatch(todo[i:min(i+assignBatch, len(todo))], table, &problems); err != nil {
			return err
		}
	}
	var history []siteapi.LegacySlotHolder
	if err := s.store.SlotHistory(func(slot, fl, id uint32) {
		if slot == 0 {
			return
		}
		if e := (siteapi.LegacySlot{PersonID: id, Firstlogin: fl}); int(slot) > len(table) || table[slot-1] != e {
			history = append(history, siteapi.LegacySlotHolder{Slot: int(slot), LegacySlot: e})
		}
	}); err != nil {
		return err
	}
	if len(problems) > 0 && s.LegacySlots != "" {
		path := s.LegacySlots + ".problems"
		if err := os.WriteFile(path, []byte(strings.Join(problems, "\n")+"\n"), 0644); err != nil {
			log.Printf("[person.svc] IMPORT: %s: %v", path, err)
		}
	}
	if len(problems) > 0 && !s.ImportForce {
		return fmt.Errorf("%d accounts not imported (see the log, or %s.problems): fix .PASSWDS and start again, or -import-force to leave them out",
			len(problems), s.LegacySlots)
	}
	if s.LegacySlots != "" && s.Prune != nil {
		path := s.LegacySlots + PrunedSuffix
		if err := os.WriteFile(path, []byte(strings.Join(append(pruned, ""), "\n")), 0644); err != nil {
			return err
		}
	}
	if slots > 0 && s.LegacySlots != "" {
		if err := s.WriteSlots(s.LegacySlots, table, history); err != nil {
			return err
		}
	}
	if err := s.store.SetImported(); err != nil {
		return err
	}
	if err := s.store.DropSlotHistory(); err != nil {
		log.Printf("[person.svc] IMPORT: slot history: %v", err)
	}
	log.Printf("[person.svc] IMPORT: %d accounts of .PASSWDS, %d left out, %d other holders of slots, %d problems (%s)",
		len(todo), len(pruned), len(history), len(problems), time.Since(start).Round(time.Second))
	return nil
}

// EmailUsers tells whether email is "blocked", then lists each account that
// ever verified it: id, name, time, current (still its contact email) and
// deleted.
func (s *Server) EmailUsers(email string) (svcmsg.Msg, error) {
	owner, found, err := s.store.EmailOwner(email)
	if err != nil {
		return nil, err
	}
	users, err := s.store.EmailUsers(email)
	if err != nil {
		return nil, err
	}
	norm := store.NormalizeEmail(email)
	m := number("blocked", int64(b2i(found && owner == 0)))
	for _, u := range users {
		name, current, deleted := "?", false, true
		if p, err := s.store.Get(u.ID); err == nil {
			name, deleted = p.Name, p.Deleted != 0
		}
		if f, err := s.accountRec(u.ID); err == nil {
			current = store.NormalizeEmail(string(f.Registration.Email)) == norm
		}
		m.AddInt("id", int64(u.ID))
		m.Add("name", name)
		m.AddInt("time", u.Time)
		m.AddInt("current", int64(b2i(current)))
		m.AddInt("deleted", int64(b2i(deleted)))
	}
	return m, nil
}

func parseU32(s string) (uint32, bool) {
	v, err := strconv.ParseUint(s, 10, 32)
	return uint32(v), err == nil
}

func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}

// IndexSkeletons indexes the names kept before for look-alikes, once.
func (s *Server) IndexSkeletons() error {
	if done, err := s.store.SkeletonsIndexed(); err != nil || done {
		return err
	}
	start := time.Now()
	n, err := s.store.IndexSkeletons()
	if err != nil {
		return err
	}
	log.Printf("[person.svc] look-alike names: %d (%s)", n, time.Since(start).Round(time.Second))
	return nil
}

// BackfillEmails records the emails the accounts kept before have, once
// (person ID order: the first keeps it); after Import.
func (s *Server) BackfillEmails() error {
	if done, err := s.store.EmailsBackfilled(); err != nil || done {
		return err
	}
	start := time.Now()
	var scanErr error
	n, err := s.store.BackfillEmails(func(fn func(id uint32, email string)) {
		scanErr = s.scan(func(id uint32, f Fields) { fn(id, string(f.Registration.Email)) })
	})
	if err = cmpOr(scanErr, err); err != nil {
		return err
	}
	log.Printf("[person.svc] emails of the accounts: %d (%s)", n, time.Since(start).Round(time.Second))
	return nil
}

func cmpOr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// pruneWhy tells why Import leaves out account f (Prune), or "". One
// with a person from an earlier run of Import stays.
func (s *Server) pruneWhy(f Fields) string {
	if s.Prune == nil {
		return ""
	}
	ever := s.Evidence.Of(f) != ""
	p := *s.Prune
	if unregistered(f) {
		f.Registration.Email = nil // cleared on import, not restored
		p.OldEmail = nil
	}
	why := p.Drop(f, ever)
	if why != "" {
		if id, err := s.store.ByName(f.UserID); err != nil || id != 0 {
			return ""
		}
	}
	return why
}

type candidate struct {
	uid        int
	userid     string
	firstlogin uint32
	rec        []byte
}

// importBatch gives persons and records to the accounts todo and puts
// them in table; those it could not go to problems. An error stops all.
func (s *Server) importBatch(todo []candidate, table []siteapi.LegacySlot, problems *[]string) error {
	s.acct.Lock()
	defer s.acct.Unlock()
	problem := func(c candidate, err error) {
		log.Printf("[person.svc] IMPORT: slot %d %s: %v", c.uid, c.userid, err)
		*problems = append(*problems, fmt.Sprintf("slot %d %s: %v", c.uid, c.userid, err))
	}
	ids := make([]uint32, len(todo))
	for i, c := range todo {
		id, err := s.store.ByName(c.userid)
		if err == nil && id != 0 {
			if p, err2 := s.store.Get(id); err2 != nil || p.Firstlogin != c.firstlogin {
				err = fmt.Errorf("the name is #%d's", id)
			}
		} else if err == nil {
			var p *store.Person
			if p, err = s.store.ImportAccount(c.userid, c.firstlogin, nil); err == nil {
				id = p.ID
			}
		}
		if err != nil {
			problem(c, err)
			continue
		}
		ids[i] = id
	}
	if err := s.store.Flush(); err != nil {
		return fmt.Errorf("flush: %w", err)
	}
	for i, c := range todo {
		if ids[i] == 0 {
			continue
		}
		table[c.uid-1] = siteapi.LegacySlot{PersonID: ids[i], Firstlogin: c.firstlogin}
		if _, err := s.accts.Read(ids[i]); !errors.Is(err, store.ErrNotFound) {
			continue // its own record wins
		}
		f := s.parse(c.rec)
		r := f.Registration
		if UnregisteredEmail(f) {
			r.Email = nil
		}
		err := s.store.PutTexts(ids[i], &r, &f.Settings)
		if err == nil {
			err = s.accts.Import(ids[i], c.rec)
		}
		if err != nil {
			problem(c, fmt.Errorf("record of #%d: %w", ids[i], err))
			continue
		}
		s.markImported(ids[i], c.rec)
		if UnregisteredEmail(f) {
			log.Printf("[person.svc] IMPORT: #%d %s unregistered, email %q cleared",
				ids[i], c.userid, f.Registration.Email)
			if err := s.accts.SetRegistration(ids[i], &r); err != nil {
				problem(c, fmt.Errorf("email of #%d: %w", ids[i], err))
			}
		}
	}
	return nil
}

// ArchiveText formats an archive for people (person.ctl).
func ArchiveText(a []byte) string {
	var ar Archive
	if json.Unmarshal(a, &ar) != nil || ar.Person == nil {
		return string(a)
	}
	return fmt.Sprintf("#%d %s firstlogin %d, userec %d bytes (%s...)",
		ar.Person.ID, ar.Person.Name, ar.Person.Firstlogin,
		len(ar.Userec), base64.StdEncoding.EncodeToString(ar.Userec[:min(len(ar.Userec), 12)]))
}
