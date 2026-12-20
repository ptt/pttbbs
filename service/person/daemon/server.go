// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon serves the persons on a UNIX socket, one request per
// connection, as the other services of the BBS:
//
//	PERSON <id>\n                       -> OK <n>\n + the person (JSON)
//	BY_NAME <name>\n                    -> OK <n>\n + the ID of the account (0: none)
//	ANONYMOUS <n>\n + nickname          -> OK <n>\n + the ID of the nickname
//	LEGACY <name>\n                     -> OK <n>\n + the ID of the old userid
//	REGISTER <n> [ip]\n + userec_t      -> OK <n>\n + the ID of a new account,
//	                                       if under the registration limits;
//	                                       its email, if any, was verified
//	NAME_AVAILABLE <name> [id]\n        -> OK 0\n if no account but id has or
//	                                       had it (names are never reused)
//	EMAIL_AVAILABLE <n> [id]\n + email  -> OK 0\n if account id (0: a new
//	                                       one) may verify it
//	EMAIL_OWNER <n>\n + email           -> OK <n>\n + who verified it (0:
//	                                       blocked; couldnt_find_person: none)
//	EMAILS <id>\n                       -> OK <n>\n + the emails id verified
//	                                       (JSON)
//	BLOCK_EMAILS <n>\n + emails, a line each
//	                                    -> OK <n>\n + how many were new
//	SET_PASSWORD <id> <userid> <n>\n + pw_fhash and pw_bhash of userec_t
//	                                    -> OK <n>\n + the ID; ends its logins
//	NAME_HISTORY <name>\n               -> OK <n>\n + who had it when (JSON)
//	WHO_HAD <name> <time>\n             -> OK <n>\n + the ID then (0: none)
//	PURGE <id> <userid> [n]\n + why (JSON store.Deletion)
//	                                    -> OK <n>\n + the archive of the account
//	                                       (JSON)
//	RENAME <id> <from> <to>\n           -> OK <n>\n + the ID
//	GET_ACCOUNT <id>\n                  -> OK <n>\n + its userec_t
//	LIST_ACCOUNTS <from> <n>\n          -> OK <n>\n + up to n accounts from
//	                                       person from on: ID (u32) + userec_t
//	BACKUP [name]\n                     -> OK <n>\n + the directory of a checkpoint
//	INACTIVE <id>\n                     -> OK 1\n + "0" or "1"
//	UNLOCK <id> [why]\n                 -> OK 0\n
//	CLEAR_EMAILS <0|1> <n>\n + path     -> OK <n>\n + lines (1: dry run)
//	REG_HISTORY <id>\n                  -> OK <n>\n + RegState (JSON)
//	METRICS\n, PING\n
//
// and the logins (login.go, telnet.go) and money (money.go).
//
// Errors are "ERR <reason>\n", reasons named as Lemmy's errors.
package daemon

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

	"pttbbs/person/legacyslots"
	"pttbbs/person/store"
	"pttbbs/register/disposable"
	"pttbbs/svcstats"
)

const (
	maxPayload    = 1 << 20
	ioTimeout     = 5 * time.Second
	backupTimeout = 5 * time.Minute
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
	Register(id uint32, rec []byte) error
	// Import keeps rec, as stored (from .PASSWDS), as the record of id.
	Import(id uint32, rec []byte) error
	Read(id uint32) ([]byte, error)
	// Scan and List walk the records in order of person ID.
	Scan(fn func(id uint32, rec []byte) error) error
	List(from uint32, fn func(id uint32, rec []byte) bool) error
	// ScanDisk reads the accounts of .PASSWDS of an older site, by slot
	// (an error wrapping os.ErrNotExist if there is no .PASSWDS).
	ScanDisk(fn func(uid int, rec []byte) error) error
	SetPassword(id uint32, hashes []byte) error
	SetMoney(id uint32, money int32) error
	SetCounters(id uint32, c *store.Counters) error
	SetUserlevel(id uint32, level uint32) error
	SetTwoFA(id uint32, mode uint8) error
	SetRole(id uint32, role uint32) error
	SetUserID(id uint32, userid string) error
	// Authority tells whether person.svc keeps the accounts (the SHM
	// variable person_svc).
	Authority() bool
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
	store    *store.Store
	sess     *store.Sessions
	accts    Accounts
	parse    func([]byte) Fields
	// MatchID checks whether a raw record belongs to a live account id without
	// calling parse (nil: fall back to parse).
	MatchID  func([]byte, uint32) bool
	recSize  int
	listener net.Listener
	wg       sync.WaitGroup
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
	started   time.Time
	// Logins: the key of the JWTs and their iss, the userlevels that must
	// have 2FA to log in, and the clock (nil: time.Now).
	JWTKey    []byte
	Issuer    string
	TOTPPerms uint32
	Now       func() time.Time
	// Registrations at most a day, an hour, and a day from one IP (0: no
	// limit).
	RegisterDailyMax, RegisterHourlyMax, RegisterIPDailyMax int
	// Money requests answered lately, by request_id.
	requests requests
	// Telnet logins waiting for a 2FA code, by nonce.
	mu         sync.Mutex
	challenges map[string]*challenge
	// The table of legacy slots Import writes.
	LegacySlots string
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
	// Whether it kept the accounts when last looked (authority()).
	authMu    sync.Mutex
	authKnown bool
	authWas   bool
}

// NewServer serves st and its logins sess, with accts (recSize bytes a
// record, read by parse).
func NewServer(st *store.Store, sess *store.Sessions, accts Accounts, recSize int, parse func([]byte) Fields) *Server {
	return &Server{store: st, sess: sess, accts: accts, parse: parse, recSize: recSize,
		started: time.Now(), stop: make(chan struct{}), stats: svcstats.New()}
}

func (s *Server) matchID(rec []byte, id uint32) bool {
	if s.MatchID != nil {
		return s.MatchID(rec, id)
	}
	f := s.parse(rec)
	return f.UserID != "" && f.PersonID == id
}

// IsSocketOccupied tells whether another instance is listening there.
func IsSocketOccupied(path string) bool {
	conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err == nil {
		conn.Close()
		return true
	}
	return false
}

func (s *Server) Listen(path string) error {
	if IsSocketOccupied(path) {
		return fmt.Errorf("another person.svc is listening on %s", path)
	}
	os.MkdirAll(filepath.Dir(path), 0755)
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	os.Chmod(path, 0660)
	s.listener = l
	return nil
}

var errNotAuthority = errors.New("bbs_person_not_authority")

// ownCommands change or read what person.svc keeps of the accounts only
// while it keeps them; IDs, names, SYNC and BACKUP work either way.
var ownCommands = map[string]bool{}

func init() {
	for _, c := range strings.Fields(`REGISTER SET_PASSWORD PURGE RENAME VERIFY_2FA
		LOGIN AUTH LOGOUT LIST_LOGINS REVOKE_ALL CHECK_LOGIN CHECK_TOTP
		MONEY ADD_MONEY SET_MONEY TRANSFER RESTORE ADJUST COUNTERS PERMS SET_2FA SET_ROLE
		SET_REGISTRATION SET_SETTINGS VERIFY_SET IMPORT_REGMAILD NO_EMAIL RESTORE_EMAILS
		INACTIVE UNLOCK CLEAR_EMAILS`) {
		ownCommands[c] = true
	}
}

// authority tells (errNotAuthority) whether person.svc keeps the accounts
// now. Taking them again ends every login; the records stay.
func (s *Server) authority() error {
	on := s.accts.Authority()
	s.authMu.Lock()
	defer s.authMu.Unlock()
	if !s.authKnown {
		was, err := s.store.Authority()
		if err != nil {
			return err
		}
		s.authKnown, s.authWas = true, was
	}
	if on != s.authWas {
		if err := s.store.SetAuthority(on); err != nil {
			return err
		}
		if on {
			if err := s.sess.DropAll(); err != nil {
				return err
			}
		}
		s.authWas = on
		if on {
			go s.buildShm()
		} else {
			s.accts.ShmRetire()
		}
		log.Printf("[person.svc] person_svc %v: %s", on,
			map[bool]string{true: "keeping the accounts", false: "not keeping the accounts"}[on])
	}
	if !on {
		return errNotAuthority
	}
	return nil
}

// WatchAuthority builds the initial person SHM before returning when
// person_svc is already on (so services started after Listen find it ready),
// then polls person_svc every interval so a turn off and on again between two
// requests is not missed.
func (s *Server) WatchAuthority(interval time.Duration) {
	if s.accts.Authority() {
		s.buildShm()
	}
	go func() {
		for range time.Tick(interval) {
			s.authority()
		}
	}()
}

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
		if f := s.parse(rec); f.UserID != "" && f.PersonID == id {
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
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				break
			}
			log.Printf("[person.svc] accept: %v", err)
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(conn)
		}()
	}
	s.wg.Wait()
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
	if s.listener != nil {
		addr := s.listener.Addr().String()
		s.listener.Close()
		os.Remove(addr)
	}
}

func reply(w io.Writer, payload []byte) {
	fmt.Fprintf(w, "OK %d\n", len(payload))
	w.Write(payload)
}

func replyErr(w io.Writer, reason string) { fmt.Fprintf(w, "ERR %s\n", reason) }

// reason names err for the wire: the errors of store are Lemmy's names.
func reason(err error) string {
	for _, e := range []error{store.ErrNotFound, store.ErrNameAmbiguous, store.ErrNameTaken,
		store.ErrDeleted, store.ErrFull, store.ErrBadName, errTooManyUsers, errNotSame, errRegLimit,
		store.ErrEmailTaken, store.ErrEmailBlocked, store.ErrBadVerification,
		store.ErrInsufficient, errNotAuthority, errNo2FA, errBadRequest, errIncorrectTOTP,
		errLocked, errBusy} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return "bbs_person_unavailable"
}

var (
	errTooManyUsers = errors.New("bbs_too_many_users")
	errNotSame      = errors.New("bbs_account_changed")
	errRegLimit     = errors.New("bbs_registration_limit")
)

func parseU32(s string) (uint32, bool) {
	v, err := strconv.ParseUint(s, 10, 32)
	return uint32(v), err == nil
}

func readPayload(r *bufio.Reader, f string) ([]byte, bool) {
	n, err := strconv.Atoi(f)
	if err != nil || n < 0 || n > maxPayload {
		return nil, false
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, false
	}
	return buf, true
}

func idPayload(id uint32) []byte { return []byte(strconv.FormatUint(uint64(id), 10)) }

type statusWriter struct {
	*bufio.Writer
	seen   bool
	failed bool
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if !w.seen && len(p) > 0 {
		w.seen = true
		w.failed = p[0] == 'E'
	}
	return w.Writer.Write(p)
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(ioTimeout))
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return
	}
	f := strings.Fields(line)
	if len(f) == 0 {
		replyErr(conn, "bad_request")
		return
	}
	bw := bufio.NewWriter(conn)
	defer bw.Flush()
	w := &statusWriter{Writer: bw}
	start := time.Now()
	cmd := f[0]
	fail := func(cmd string, err error) {
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrNameTaken) {
			if s.Verbose {
				log.Printf("[person.svc] %s: %v", cmd, err)
			}
		} else {
			log.Printf("[person.svc] %s: %v", cmd, err)
		}
		replyErr(w, reason(err))
	}
	defer func() {
		d := time.Since(start)
		s.stats.Observe(cmd, d, w.failed)
		if s.Verbose {
			log.Printf("[person.svc] %s (%s)", strings.TrimSpace(line), d)
		}
	}()

	if ownCommands[f[0]] {
		if err := s.authority(); err != nil {
			replyErr(w, reason(err))
			return
		}
	}
	switch f[0] {
	case "PING":
		reply(w, nil)
	case "METRICS":
		next, _ := s.store.NextID()
		reply(w, []byte(fmt.Sprintf("up %s\nnext person id %d\nperson SHM %d of %d accounts\n\n%s",
			time.Since(s.started).Round(time.Second), next, s.accts.Count(), s.shmCap.Load(),
			s.store.Metrics())))
	case "STATS":
		b, _ := json.MarshalIndent(s.stats.Report(false), "", "  ")
		reply(w, append(b, '\n'))
	case "PERSON":
		id, ok := uint32(0), len(f) == 2
		if ok {
			id, ok = parseU32(f[1])
		}
		if !ok {
			replyErr(w, "bad_request")
			return
		}
		p, err := s.store.Get(id)
		if err != nil {
			fail(line, err)
			return
		}
		v, _ := json.Marshal(p)
		reply(w, v)
	case "GET_ACCOUNT":
		id, ok := uint32(0), len(f) == 2
		if ok {
			id, ok = parseU32(f[1])
		}
		if !ok {
			replyErr(w, "bad_request")
			return
		}
		rec, err := s.Account(id)
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, rec)
	case "LIST_ACCOUNTS":
		from, ok := uint32(0), len(f) == 3
		n := 0
		if ok {
			from, ok = parseU32(f[1])
			n, err = strconv.Atoi(f[2])
			ok = ok && err == nil && n > 0
		}
		if !ok {
			replyErr(w, "bad_request")
			return
		}
		out, err := s.ListAccounts(from, n)
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, out)
	case "REG_HISTORY":
		id, ok := uint32(0), len(f) == 2
		if ok {
			id, ok = parseU32(f[1])
		}
		if !ok {
			replyErr(w, "bad_request")
			return
		}
		out, err := s.RegHistory(id)
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, out)
	case "INACTIVE", "UNLOCK":
		id, ok := uint32(0), (f[0] == "INACTIVE" && len(f) == 2) || (f[0] == "UNLOCK" && len(f) == 3)
		if ok {
			id, ok = parseU32(f[1])
		}
		if !ok {
			replyErr(w, "bad_request")
			return
		}
		if f[0] == "UNLOCK" {
			if err := s.Unlock(id, f[2]); err != nil {
				fail(line, err)
				return
			}
			reply(w, nil)
			return
		}
		in, err := s.Inactive(id)
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, []byte{"01"[b2i(in)]})
	case "BY_NAME":
		if len(f) != 2 {
			replyErr(w, "bad_request")
			return
		}
		id, err := s.store.ByName(f[1])
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, idPayload(id))
	case "ANONYMOUS":
		if len(f) != 2 {
			replyErr(w, "bad_request")
			return
		}
		nick, ok := readPayload(r, f[1])
		if !ok {
			replyErr(w, "bad_request")
			return
		}
		id, err := s.store.Anonymous(string(nick))
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, idPayload(id))
	case "LEGACY":
		if len(f) != 2 {
			replyErr(w, "bad_request")
			return
		}
		id, err := s.store.Legacy(f[1])
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, idPayload(id))
	case "REGISTER":
		if len(f) != 2 && len(f) != 3 {
			replyErr(w, "bad_request")
			return
		}
		rec, ok := readPayload(r, f[1])
		if !ok || len(rec) != s.recSize {
			replyErr(w, "bad_request")
			return
		}
		ip := ""
		if len(f) == 3 {
			ip = f[2]
		}
		id, err := s.Register(rec, ip)
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, []byte(fmt.Sprintf("%d", id)))
	case "SET_PASSWORD":
		if len(f) != 4 {
			replyErr(w, "bad_request")
			return
		}
		pid, ok := parseU32(f[1])
		b, ok2 := readPayload(r, f[3])
		if !ok || !ok2 || pid == 0 {
			replyErr(w, "bad_request")
			return
		}
		id, err := s.SetPassword(pid, f[2], b)
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, idPayload(id))
	case "NAME_HISTORY":
		if len(f) != 2 {
			replyErr(w, "bad_request")
			return
		}
		uses, err := s.store.NameHistory(f[1])
		if err != nil {
			fail(line, err)
			return
		}
		v, _ := json.Marshal(uses)
		reply(w, v)
	case "WHO_HAD":
		t, err := strconv.ParseInt(safeField(f, 2), 10, 64)
		if len(f) != 3 || err != nil {
			replyErr(w, "bad_request")
			return
		}
		id, err := s.store.WhoHad(f[1], t)
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, idPayload(id))
	case "NAME_AVAILABLE":
		id, ok := uint32(0), len(f) == 2 || len(f) == 3
		if len(f) == 3 {
			id, ok = parseU32(f[2])
		}
		if !ok {
			replyErr(w, "bad_request")
			return
		}
		if err := s.store.NameRefused(f[1], id); err != nil {
			fail(line, err)
		} else {
			reply(w, nil)
		}
	case "EMAIL_AVAILABLE", "EMAIL_OWNER":
		id, ok := uint32(0), len(f) == 2 || (len(f) == 3 && f[0] == "EMAIL_AVAILABLE")
		if len(f) == 3 {
			id, ok = parseU32(f[2])
		}
		email, ok2 := readPayload(r, safeField(f, 1))
		if !ok || !ok2 {
			replyErr(w, "bad_request")
			return
		}
		if f[0] == "EMAIL_AVAILABLE" {
			if err := s.store.EmailAvailable(string(email), id); err != nil {
				fail(line, err)
			} else {
				reply(w, nil)
			}
			return
		}
		owner, found, err := s.store.EmailOwner(string(email))
		if err == nil && !found {
			err = store.ErrNotFound
		}
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, idPayload(owner))
	case "EMAIL_USERS":
		email, ok := readPayload(r, safeField(f, 1))
		if len(f) != 2 || !ok {
			replyErr(w, "bad_request")
			return
		}
		out, err := s.EmailUsers(string(email))
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, out)
	case "EMAILS":
		id, ok := uint32(0), len(f) == 2
		if ok {
			id, ok = parseU32(f[1])
		}
		if !ok {
			replyErr(w, "bad_request")
			return
		}
		emails, err := s.store.Emails(id)
		if err != nil {
			fail(line, err)
			return
		}
		v, _ := json.Marshal(emails)
		reply(w, v)
	case "VERIFY_SET":
		id, ok := parseU32(safeField(f, 1))
		method, ok2 := parseU32(safeField(f, 2))
		t, err := strconv.ParseInt(safeField(f, 3), 10, 64)
		key, ok3 := readPayload(r, safeField(f, 4))
		if len(f) != 5 || !ok || !ok2 || err != nil || !ok3 {
			replyErr(w, "bad_request")
			return
		}
		if err := s.store.SetVerification(id, method, string(key), t); err != nil {
			fail(line, err)
			return
		}
		reply(w, nil)
	case "VERIFICATIONS":
		id, ok := parseU32(safeField(f, 1))
		if len(f) != 2 || !ok {
			replyErr(w, "bad_request")
			return
		}
		vs, err := s.store.Verifications(id)
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, verificationLines(vs, false))
	case "VERIFIED_BY":
		method, ok := parseU32(safeField(f, 1))
		key, ok2 := readPayload(r, safeField(f, 2))
		if len(f) != 3 || !ok || !ok2 {
			replyErr(w, "bad_request")
			return
		}
		vs, err := s.store.VerifiedBy(method, string(key))
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, verificationLines(vs, true))
	case "IMPORT_REGMAILD":
		conn.SetDeadline(time.Now().Add(backupTimeout)) // a chunk of many rows
		body, ok := readPayload(r, safeField(f, 1))
		if len(f) != 2 || !ok {
			replyErr(w, "bad_request")
			return
		}
		out, err := s.ImportRegmaild(body)
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, []byte(out))
	case "NO_EMAIL":
		conn.SetDeadline(time.Now().Add(backupTimeout)) // a scan of all the accounts
		out, err := s.NoEmail()
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, out)
	case "CLEAR_EMAILS":
		conn.SetDeadline(time.Now().Add(backupTimeout)) // a scan of all the accounts
		body, ok := readPayload(r, safeField(f, 2))
		if len(f) != 3 || !ok || (f[1] != "0" && f[1] != "1") {
			replyErr(w, "bad_request")
			return
		}
		fd, err := os.Open(string(body)) // the list of domains, too large for a payload
		if err != nil {
			replyErr(w, "bad_request")
			return
		}
		domains := disposable.Parse(fd)
		fd.Close()
		out, err := s.ClearEmails(domains, f[1] == "1")
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, out)
	case "RESTORE_EMAILS":
		conn.SetDeadline(time.Now().Add(backupTimeout)) // a scan of all the accounts
		body, ok := readPayload(r, safeField(f, 2))
		if len(f) != 3 || !ok || (f[1] != "0" && f[1] != "1") {
			replyErr(w, "bad_request")
			return
		}
		out, err := s.RestoreEmails(body, f[1] == "1")
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, []byte(out))
	case "BLOCK_EMAILS":
		conn.SetDeadline(time.Now().Add(backupTimeout)) // a chunk of many emails
		body, ok := readPayload(r, safeField(f, 1))
		if len(f) != 2 || !ok {
			replyErr(w, "bad_request")
			return
		}
		n, err := s.store.BlockEmails(strings.Fields(string(body)))
		if err != nil {
			fail(line, err)
			return
		}
		log.Printf("[person.svc] BLOCK_EMAILS: %d new", n)
		reply(w, idPayload(uint32(n)))
	case "PURGE":
		if len(f) != 3 && len(f) != 4 {
			replyErr(w, "bad_request")
			return
		}
		pid, ok := parseU32(f[1])
		var d *store.Deletion
		if len(f) == 4 {
			js, ok2 := readPayload(r, f[3])
			d = &store.Deletion{}
			ok = ok && ok2 && json.Unmarshal(js, d) == nil
		}
		if !ok || pid == 0 {
			replyErr(w, "bad_request")
			return
		}
		archive, err := s.Purge(pid, f[2], d)
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, archive)
	case "RENAME":
		var o store.RenameOptions
		for _, flag := range f[min(len(f), 4):] {
			switch flag {
			case "lookalike":
				o.Lookalike = true
			case "release":
				o.Release = true
			default:
				f = nil
			}
		}
		if len(f) < 4 {
			replyErr(w, "bad_request")
			return
		}
		pid, ok := parseU32(f[1])
		if !ok || pid == 0 {
			replyErr(w, "bad_request")
			return
		}
		id, err := s.Rename(pid, f[2], f[3], o)
		if err != nil {
			fail(line, err)
			return
		}
		reply(w, idPayload(id))
	case "BACKUP":
		if len(f) > 2 {
			replyErr(w, "bad_request")
			return
		}
		name := time.Now().Format("20060102-150405")
		if len(f) == 2 {
			name = f[1]
		}
		if strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
			replyErr(w, "bad_request")
			return
		}
		dest := filepath.Join(s.store.BackupDir(), name)
		if _, err := os.Stat(dest); err == nil {
			replyErr(w, "backup_exists")
			return
		}
		conn.SetDeadline(time.Now().Add(backupTimeout))
		if err := s.store.Checkpoint(dest); err != nil {
			log.Printf("[person.svc] BACKUP %s: %v", dest, err)
			replyErr(w, "couldnt_backup")
			return
		}
		log.Printf("[person.svc] backup in %s", dest)
		reply(w, []byte(dest))
	default:
		if !s.handleLogin(f, r, w) && !s.handleTelnet(f, r, w) && !s.handleMoney(f, r, w) {
			cmd = "UNKNOWN"
			replyErr(w, "unknown_command")
		}
	}
}

// Register makes the account rec (a userec_t in memory encoding, from the
// registration of mbbsd from ip) and returns its person ID.
func (s *Server) Register(rec []byte, ip string) (uint32, error) {
	f := s.parse(rec)
	if f.UserID == "" {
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
	p, err := s.store.CreateVerified(f.UserID, f.Firstlogin, string(f.Registration.Email))
	if err != nil {
		return 0, err
	}
	if err := s.accts.Register(p.ID, rec); err != nil {
		// The ID is spent, but not the name: it was never used.
		if perr := s.store.Abandon(p.ID); perr != nil {
			log.Printf("[person.svc] REGISTER %s: purge #%d: %v", f.UserID, p.ID, perr)
		}
		return 0, err
	}
	if _, err := s.store.SetMoney(p.ID, int64(f.Money)); err != nil {
		log.Printf("[person.svc] REGISTER %s: money: %v", f.UserID, err)
	}
	if err := s.store.AddRegistration(s.clock().Unix(), p.ID, ip); err != nil {
		log.Printf("[person.svc] REGISTER %s: count: %v", f.UserID, err)
	}
	log.Printf("[person.svc] REGISTER %s: #%d from %s", f.UserID, p.ID, ip)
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
func (s *Server) SetPassword(id uint32, userid string, hashes []byte) (uint32, error) {
	s.acct.Lock()
	defer s.acct.Unlock()
	f, err := s.accountRec(id)
	if err != nil {
		return 0, err
	}
	if !strings.EqualFold(f.UserID, userid) {
		return 0, store.ErrNotFound
	}
	if err := s.accts.SetPassword(id, hashes); err != nil {
		return 0, err
	}
	n, err := s.sess.DeleteTokens(id)
	if err != nil {
		log.Printf("[person.svc] SET_PASSWORD %s: logins: %v", userid, err)
	}
	log.Printf("[person.svc] SET_PASSWORD %s: #%d, %d logins ended", f.UserID, id, n)
	return id, nil
}

func safeField(f []string, i int) string {
	if i < len(f) {
		return f[i]
	}
	return ""
}

// ListAccounts returns up to n accounts from person from on, in order of
// person ID: each its ID (u32 LE) and its userec_t, as GET_ACCOUNT.
func (s *Server) ListAccounts(from uint32, n int) ([]byte, error) {
	n = min(n, (maxPayload-64)/(4+s.recSize))
	var out []byte
	err := s.accts.List(max(from, 1), func(id uint32, rec []byte) bool {
		if !s.matchID(rec, id) {
			return true
		}
		out = binary.LittleEndian.AppendUint32(out, id)
		out = append(out, rec...)
		n--
		return n > 0
	})
	return out, err
}

// Account returns the userec_t of account id, as the BBS stores it.
func (s *Server) Account(id uint32) ([]byte, error) {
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
	return rec, nil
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
	table := make([]legacyslots.Entry, slots)
	var problems []string
	for i := 0; i < len(todo); i += assignBatch {
		if err := s.importBatch(todo[i:min(i+assignBatch, len(todo))], table, &problems); err != nil {
			return err
		}
	}
	var history []legacyslots.Holder
	if err := s.store.SlotHistory(func(slot, fl, id uint32) {
		if slot == 0 {
			return
		}
		if e := (legacyslots.Entry{PersonID: id, Firstlogin: fl}); int(slot) > len(table) || table[slot-1] != e {
			history = append(history, legacyslots.Holder{Slot: int(slot), Entry: e})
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
		if err := legacyslots.Write(s.LegacySlots, table); err != nil {
			return err
		}
		if len(history) > 0 {
			err = legacyslots.WriteHistory(s.LegacySlots, history)
		} else if err = os.Remove(s.LegacySlots + legacyslots.HistorySuffix); errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		if err != nil {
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

// EmailUsers tells whether email is blocked ("blocked 0|1"), then each
// account that ever verified it: "id name time current deleted" (current:
// still its contact email).
func (s *Server) EmailUsers(email string) ([]byte, error) {
	owner, found, err := s.store.EmailOwner(email)
	if err != nil {
		return nil, err
	}
	users, err := s.store.EmailUsers(email)
	if err != nil {
		return nil, err
	}
	norm := store.NormalizeEmail(email)
	var b bytes.Buffer
	fmt.Fprintf(&b, "blocked %d\n", b2i(found && owner == 0))
	for _, u := range users {
		name, current, deleted := "?", false, true
		if p, err := s.store.Get(u.ID); err == nil {
			name, deleted = p.Name, p.Deleted != 0
		}
		if f, err := s.accountRec(u.ID); err == nil {
			current = store.NormalizeEmail(string(f.Registration.Email)) == norm
		}
		fmt.Fprintf(&b, "%d %s %d %d %d\n", u.ID, name, u.Time, b2i(current), b2i(deleted))
	}
	return b.Bytes(), nil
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
		scanErr = s.accts.Scan(func(id uint32, rec []byte) error {
			if f := s.parse(rec); f.UserID != "" && f.PersonID == id {
				fn(id, string(f.Registration.Email))
			}
			return nil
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
func (s *Server) importBatch(todo []candidate, table []legacyslots.Entry, problems *[]string) error {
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
		table[c.uid-1] = legacyslots.Entry{PersonID: ids[i], Firstlogin: c.firstlogin}
		if _, err := s.accts.Read(ids[i]); !errors.Is(err, store.ErrNotFound) {
			continue // its own record wins
		}
		if err := s.accts.Import(ids[i], c.rec); err != nil {
			problem(c, fmt.Errorf("record of #%d: %w", ids[i], err))
			continue
		}
		s.markImported(ids[i], c.rec)
		if f := s.parse(c.rec); UnregisteredEmail(f) {
			log.Printf("[person.svc] IMPORT: #%d %s unregistered, email %q cleared",
				ids[i], c.userid, f.Registration.Email)
			r := f.Registration
			r.Email = nil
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
