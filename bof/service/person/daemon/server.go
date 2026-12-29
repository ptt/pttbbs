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
	ioTimeout   = 5 * time.Second
	assignBatch = 5000
)

// SocketPath is where person.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "person.svc.sock")
}

// Shm is the optional read-only person SHM maintained by a BBS site.
type Shm interface {
	Capacity() int
	Count() int
	Make(capacity int) error
	Put(e store.ShmEntry) error
	Fill(e store.ShmEntry) error
	Ready()
	Retire()
	Remove(id uint32)
	Prune() int
	Rename(id uint32, to string)
}

// SiteHooks connects daemon.Server to optional site-specific behaviors.
// All fields are optional: nil uses standalone BoF defaults (bcrypt, pure-Go
// RFC 6238 TOTP, no SHM).
type SiteHooks struct {
	Shm                 Shm
	CheckPassword       func(fhash, bhash string, plain []byte) bool
	ValidatePassword    func(fhash, bhash string) error
	LoadTOTP            func(userid string) (*store.TOTP, bool)
	SaveTOTP            func(userid string, t *store.TOTP) error
	EncodeArchiveUserec func(a *store.Account) []byte
	LogAttempt          func(userid string, ok bool, host string)
	ScanDisk            func(fn func(uid int, a *store.Account) error) error
}

type Server struct {
	store                                                   *store.Store
	sess                                                    *store.Sessions
	hooks                                                   SiteHooks
	rpc                                                     *svcrpc.Server
	stop                                                    chan struct{}
	stopOnce                                                sync.Once
	stats                                                   *svcstats.Recorder
	StatsLog                                                string
	acct                                                    sync.Mutex // REGISTER, PURGE, RENAME and IMPORT, one at a time
	buildMu                                                 sync.Mutex // one BuildShm at a time
	acctLocks                                               [64]sync.Mutex
	Verbose                                                 bool
	BBSHome                                                 string
	JWTKey                                                  []byte
	Issuer                                                  string
	TOTPPerms                                               uint32
	DevSkip2FA                                              bool // skip 2FA checks on login (dev/test sites only)
	Now                                                     func() time.Time
	RegisterDailyMax, RegisterHourlyMax, RegisterIPDailyMax int
	requests                                                requests
	mu                                                      sync.Mutex
	challenges                                              map[string]*challenge
	LegacySlots                                             string
	WriteSlots                                              func(path string, slots []siteapi.LegacySlot, others []siteapi.LegacySlotHolder) error
	ImportForce                                             bool
	Prune                                                   *Prune
	Evidence                                                *Evidence
	Disposable                                              func(email string) bool
	Inactivity                                              Inactivity
	ShmCapacity                                             int
	shmCap                                                  atomic.Int64
	shmWarned                                               atomic.Int64
	Fatalf                                                  func(format string, v ...any)

	watchMu  sync.Mutex
	watchers map[chan []byte]struct{}
}

// NewServer serves st and its logins sess, with optional site hooks.
func NewServer(st *store.Store, sess *store.Sessions, hooks SiteHooks) *Server {
	s := &Server{store: st, sess: sess, hooks: hooks,
		stop: make(chan struct{}), stats: svcstats.New()}
	s.rpc = &svcrpc.Server{Name: "person.svc", MaxRequest: maxRequest, Handle: s.handle, Status: s.status,
		Streams: map[string]func(net.Conn, *svcrpc.Request){protocol.CmdWatch: func(c net.Conn, _ *svcrpc.Request) { s.handleWatch(c) }}}
	return s
}

func (s *Server) Listen(path string) error { return s.rpc.Listen(path) }

// StartShm builds the person SHM before returning (no-op when hooks.Shm is nil).
func (s *Server) StartShm() {
	if s.hooks.Shm != nil {
		s.buildShm()
	}
}

var errShmTooSmall = errors.New("bbs_too_many_users")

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
	if s.hooks.Shm != nil {
		return s.hooks.Shm.Capacity()
	}
	return 0
}

// BuildShm populates the person SHM from store in a single sequential scan.
func (s *Server) BuildShm() error {
	if s.hooks.Shm == nil {
		return nil
	}
	s.buildMu.Lock()
	defer s.buildMu.Unlock()
	capacity := s.shmCapacity()
	start := time.Now()
	if err := s.hooks.Shm.Make(capacity); err != nil {
		log.Printf("[person.svc] person SHM: %v", err)
		return err
	}
	s.shmCap.Store(int64(capacity))
	n, lost := 0, 0
	err := s.store.ScanShm(func(e store.ShmEntry) error {
		n++
		if lost > 0 || s.hooks.Shm.Fill(e) != nil {
			lost++
		}
		return nil
	})
	if err == nil && lost > 0 {
		err = fmt.Errorf("%w: %d accounts, the person SHM holds %d: set shm-capacity to more (e.g. %d) and start again",
			errShmTooSmall, n, capacity, n+n/10+100000)
	}
	if err != nil {
		log.Printf("[person.svc] person SHM: %v", err)
		s.hooks.Shm.Retire()
		return err
	}
	pruned := s.hooks.Shm.Prune()
	s.hooks.Shm.Ready()
	log.Printf("[person.svc] person SHM: %d of %d accounts, %d pruned (%s)", n, capacity, pruned,
		time.Since(start).Round(time.Millisecond))
	s.checkShmRoom()
	return nil
}

func (s *Server) syncShm(id uint32) {
	if s.hooks.Shm == nil {
		return
	}
	e, err := s.store.ShmEntryOf(id)
	if err != nil {
		return
	}
	if err := s.hooks.Shm.Put(e); err != nil {
		log.Printf("[person.svc] person SHM put #%d: %v", id, err)
	}
}

func (s *Server) checkShmRoom() error {
	if s.hooks.Shm == nil {
		return nil
	}
	capacity := int(s.shmCap.Load())
	if capacity <= 0 {
		return nil
	}
	n := s.hooks.Shm.Count()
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

func (s *Server) shmCount() int {
	if s.hooks.Shm == nil {
		return 0
	}
	return s.hooks.Shm.Count()
}

func (s *Server) checkPassword(fhash, bhash string, plain []byte) bool {
	if s.hooks.CheckPassword != nil {
		return s.hooks.CheckPassword(fhash, bhash, plain)
	}
	return checkBcrypt(bhash, plain)
}

func (s *Server) validatePassword(fhash, bhash string) (string, string, error) {
	if s.hooks.ValidatePassword != nil {
		return fhash, bhash, s.hooks.ValidatePassword(fhash, bhash)
	}
	if err := validateBHash(bhash); err != nil {
		return "", "", err
	}
	return "", bhash, nil
}

func (s *Server) logAttempt(userid string, ok bool, host string) {
	if s.hooks.LogAttempt != nil {
		s.hooks.LogAttempt(userid, ok, host)
	}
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
	fhash, bhash, err := s.validatePassword(string(a.FHash), string(a.BHash))
	if err != nil {
		return 0, err
	}
	cp := *a
	cp.FHash, cp.BHash = store.Text(fhash), store.Text(bhash)

	s.acct.Lock()
	defer s.acct.Unlock()
	if err := s.underLimits(ip); err != nil {
		return 0, err
	}
	if err := s.checkShmRoom(); err != nil {
		return 0, err
	}
	p, err := s.store.CreateAccountFull(&cp, string(cp.Email), true)
	if err != nil {
		return 0, err
	}
	s.syncShm(p.ID)
	if err := s.store.AddRegistration(s.clock().Unix(), p.ID, ip); err != nil {
		log.Printf("[person.svc] REGISTER %s: count: %v", a.Name, err)
	}
	log.Printf("[person.svc] REGISTER %s: #%d from %s", a.Name, p.ID, ip)
	return p.ID, nil
}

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
	fhash, bhash, err := s.validatePassword(fhash, bhash)
	if err != nil {
		return err
	}
	s.acct.Lock()
	defer s.acct.Unlock()
	p, err := s.livePerson(id)
	if err != nil {
		return err
	}
	if !strings.EqualFold(p.Name, userid) {
		return store.ErrNotFound
	}
	if err := s.store.SetAuth(id, store.Auth{FHash: store.Text(fhash), BHash: store.Text(bhash)}); err != nil {
		return err
	}
	n, err := s.sess.DeleteTokens(id)
	if err != nil {
		log.Printf("[person.svc] SET_PASSWORD %s: logins: %v", userid, err)
	}
	log.Printf("[person.svc] SET_PASSWORD %s: #%d, %d logins ended", p.Name, id, n)
	s.notifyAuthChanged(id, "password")
	return nil
}

// ListAccounts gives up to n accounts from person from on, in order of person
// ID, fewer if they are too large for a reply.
func (s *Server) ListAccounts(from uint32, n int) (svcmsg.Msg, error) {
	var out svcmsg.Msg
	size := 0
	from = max(from, 1)
	err := s.store.ScanAccounts(from, func(_ *store.Person, a *store.Account) bool {
		start := len(out)
		wire.Add(&out, a)
		for _, f := range out[start:] {
			size += len(f.Key) + len(f.Value) + 8
		}
		n--
		return n > 0 && size < maxAccounts
	})
	return out, err
}

func (s *Server) livePerson(id uint32) (*store.Person, error) {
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
	return p, nil
}

// Account gives account id in a single prefix scan.
func (s *Server) Account(id uint32) (*store.Account, error) {
	_, a, err := s.store.GetAccount(id)
	if errors.Is(err, store.ErrDeleted) {
		return nil, store.ErrNotFound
	}
	return a, err
}

// Archive is what is kept of a purged account, for the archive of its home.
type Archive struct {
	Person *store.Person `json:"person"`
	Money  int64         `json:"bbs_money"`
	// The userec_t synthesized on demand (nil on standalone sites).
	Userec []byte `json:"bbs_userec,omitempty"`
}

// Remove marks account id as removed (cannot log in, sessions ended, SHM
// removed, all data retained for RestoreRemoved).
func (s *Server) Remove(id uint32, userid string, d *store.Deletion) error {
	s.acct.Lock()
	defer s.acct.Unlock()
	defer s.lockAccts(id)()
	p, err := s.livePerson(id)
	if err != nil {
		return err
	}
	if !strings.EqualFold(p.Name, userid) {
		return store.ErrNotFound
	}
	if _, err := s.store.Remove(id, d); err != nil {
		return err
	}
	if s.hooks.Shm != nil {
		s.hooks.Shm.Remove(id)
	}
	if _, err := s.sess.DeleteTokens(id); err != nil {
		log.Printf("[person.svc] REMOVE %s: logins of #%d: %v", p.Name, id, err)
	}
	log.Printf("[person.svc] REMOVE %s: #%d", p.Name, id)
	s.notifyAuthChanged(id, "remove")
	return nil
}

// RestoreRemoved restores a removed (not purged) account and puts it back into SHM.
// When id is 0, looks up the most recent removed account with userid.
func (s *Server) RestoreRemoved(id uint32, userid string, by uint32) error {
	s.acct.Lock()
	defer s.acct.Unlock()
	if id == 0 && userid != "" {
		uses, err := s.store.NameHistory(userid)
		if err != nil {
			return err
		}
		for i := len(uses) - 1; i >= 0; i-- {
			p, err := s.store.Get(uses[i].ID)
			if err != nil || p.Kind != store.KindAccount || !strings.EqualFold(p.Name, userid) {
				continue
			}
			if p.Purged != 0 {
				return store.ErrPurged
			}
			if p.Deleted != 0 {
				id = p.ID
				break
			}
		}
		if id == 0 {
			return store.ErrNotFound
		}
	}
	defer s.lockAccts(id)()
	p, err := s.store.Get(id)
	if err != nil {
		return err
	}
	if p.Kind != store.KindAccount {
		return store.ErrNotFound
	}
	if userid != "" && !strings.EqualFold(p.Name, userid) {
		return store.ErrNotFound
	}
	if _, err := s.store.RestoreRemoved(id); err != nil {
		return err
	}
	s.syncShm(id)
	log.Printf("[person.svc] RESTORE_PERSON %s: #%d by #%d", p.Name, id, by)
	return nil
}

// Purge permanently wipes account id (live or removed), named userid, for d,
// and returns its archive.
func (s *Server) Purge(id uint32, userid string, d *store.Deletion) ([]byte, error) {
	s.acct.Lock()
	defer s.acct.Unlock()
	defer s.lockAccts(id)()
	p, err := s.store.Get(id)
	if err != nil {
		return nil, err
	}
	if p.Kind != store.KindAccount {
		return nil, store.ErrNotFound
	}
	if p.Purged != 0 {
		return nil, store.ErrPurged
	}
	if !strings.EqualFold(p.Name, userid) {
		return nil, store.ErrNotFound
	}
	oldP, oldA, err := s.store.Purge(id, d)
	if err != nil {
		return nil, err
	}
	if s.hooks.Shm != nil {
		s.hooks.Shm.Remove(id)
	}
	if _, err := s.sess.DeleteTokens(id); err != nil {
		log.Printf("[person.svc] PURGE %s: logins of #%d: %v", oldP.Name, id, err)
	}
	log.Printf("[person.svc] PURGE %s: #%d", oldP.Name, id)
	s.notifyAuthChanged(id, "purge")
	var userec []byte
	if s.hooks.EncodeArchiveUserec != nil && oldA != nil {
		userec = s.hooks.EncodeArchiveUserec(oldA)
	}
	var money int64
	if oldA != nil {
		money = oldA.Money
	}
	return json.Marshal(Archive{Person: oldP, Money: money, Userec: userec})
}

// Rename renames account id from from to to, before the BBS does.
func (s *Server) Rename(id uint32, from, to string, o store.RenameOptions) (uint32, error) {
	s.acct.Lock()
	defer s.acct.Unlock()
	p, err := s.livePerson(id)
	if err != nil {
		return 0, err
	}
	if !strings.EqualFold(p.Name, from) {
		return 0, store.ErrNotFound
	}
	if _, err := s.store.RenameWith(id, to, o); err != nil {
		return 0, err
	}
	if s.hooks.Shm != nil {
		s.hooks.Shm.Rename(id, to)
	}
	log.Printf("[person.svc] RENAME %s -> %s: #%d %+v", p.Name, to, id, o)
	s.notifyAuthChanged(id, "rename")
	return id, nil
}

// Import imports the accounts of .PASSWDS of an older site directly into
// layout 7 rows, once.
func (s *Server) Import() error {
	if s.hooks.ScanDisk == nil {
		return nil
	}
	if done, err := s.store.Imported(); err != nil || done {
		return err
	}
	if s.WriteSlots == nil {
		return errors.New("WriteSlots is not set")
	}
	start := time.Now()
	var todo []candidate
	var pruned []string
	err := s.hooks.ScanDisk(func(uid int, a *store.Account) error {
		if a.Name == "" {
			return nil
		}
		if why := s.pruneWhy(a); why != "" {
			pruned = append(pruned, fmt.Sprintf("%d %s %s", uid, a.Name, why))
			return nil
		}
		todo = append(todo, candidate{uid, a.Name, uint32(a.Published), a})
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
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
// ever verified it.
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
	blocked := found && owner == 0
	type row struct {
		id               uint32
		name             string
		t                int64
		current, deleted bool
	}
	rows := make([]row, 0, len(users))
	for _, u := range users {
		name, current, deleted := "?", false, true
		if p, err := s.store.Get(u.ID); err == nil {
			name, deleted = p.Name, p.Deleted != 0
		}
		if deleted {
			blocked = true
		} else {
			if r, err := s.store.Registration(u.ID); err == nil {
				current = store.NormalizeEmail(string(r.Email)) == norm
			}
		}
		rows = append(rows, row{u.ID, name, u.Time, current, deleted})
	}
	m := number("blocked", int64(b2i(blocked)))
	for _, r := range rows {
		m.AddInt("id", int64(r.id))
		m.Add("name", r.name)
		m.AddInt("time", r.t)
		m.AddInt("current", int64(b2i(r.current)))
		m.AddInt("deleted", int64(b2i(r.deleted)))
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

// BackfillEmails records the emails the accounts kept before have, once.
func (s *Server) BackfillEmails() error {
	if done, err := s.store.EmailsBackfilled(); err != nil || done {
		return err
	}
	start := time.Now()
	var scanErr error
	n, err := s.store.BackfillEmails(func(fn func(id uint32, email string)) {
		scanErr = s.store.ScanAccounts(1, func(p *store.Person, a *store.Account) bool {
			fn(p.ID, string(a.Registration.Email))
			return true
		})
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

func (s *Server) pruneWhy(a *store.Account) string {
	if s.Prune == nil {
		return ""
	}
	ever := s.Evidence.Of(a) != ""
	p := *s.Prune
	cp := *a
	if unregistered(&cp) {
		cp.Registration.Email = nil
		p.OldEmail = nil
	}
	why := p.Drop(&cp, ever)
	if why != "" {
		if id, err := s.store.ByName(a.Name); err != nil || id != 0 {
			return ""
		}
	}
	return why
}

type candidate struct {
	uid        int
	userid     string
	firstlogin uint32
	acct       *store.Account
}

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
			a := *c.acct
			if UnregisteredEmail(&a) {
				log.Printf("[person.svc] IMPORT: %s unregistered, email %q cleared",
					c.userid, a.Registration.Email)
				a.Registration.Email = nil
			}
			var p *store.Person
			if p, err = s.store.CreateAccountFull(&a, "", false); err == nil {
				id = p.ID
			}
		}
		if err != nil {
			problem(c, err)
			continue
		}
		ids[i] = id
	}
	for i, c := range todo {
		if ids[i] == 0 {
			continue
		}
		table[c.uid-1] = siteapi.LegacySlot{PersonID: ids[i], Firstlogin: c.firstlogin}
		s.markImported(ids[i], c.acct)
	}
	if err := s.store.Flush(); err != nil {
		return fmt.Errorf("flush: %w", err)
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
