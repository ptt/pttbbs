// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bof/service/person/store"
)

// Money (BBS-only), by person ID:
//
//	MONEY <id>\n                        -> OK <n>\n + the balance
//	ADD_MONEY <id> <delta> <clamp> <request_id> <n>\n + reason
//	                                         -> OK <n>\n + "<before> <after>"
//	SET_MONEY <id> <balance> <request_id> <n>\n + reason
//	                                         -> OK <n>\n + "<before> <after>"
//	ADJUST <id> <request_id> <n>\n + adjustment (JSON) NUL reason
//	                                         -> OK <n>\n + the counters (JSON):
//	                                            money, moderation and activity
//	                                            changed at once (store.Adjustment)
//	COUNTERS <id>\n                     -> OK <n>\n + the counters (JSON)
//	PERMS <id> <set> <clear> <request_id> <n>\n + reason
//	                                         -> OK <n>\n + "<before> <after>":
//	                                            userlevel bits set and cleared
//	                                            at once
//	SET_ROLE <id> <set> <clear>\n       -> OK <n>\n + "<before> <after>":
//	                                            role bits set and cleared
//	TRANSFER <from> <debit> <credit> <request_id> <n>\n + "<to> ..." NUL reason
//	                                         -> OK <n>\n + "<before> <after>" of
//	                                            from, then of each of to: one
//	                                            write (red envelopes)
//	RESTORE <id> <n>\n + userec_t      -> OK 0\n: the account as a backup
//	                                            of its record has it, but the
//	                                            password and 2FA, in one write
//	SET_2FA, VERIFY_2FA                      -> see totp.go
//	SET_REGISTRATION <id> <n>\n + change (JSON) NUL reason
//	                                         -> OK <n>\n + "<before> <after>":
//	                                            the registration and userlevel
//	                                            changed at once
//	                                            (store.RegistrationChange)
//	SET_SETTINGS <id> <n>\n + change (JSON) -> OK 0\n: the settings and
//	                                            extra changed at once
//	                                            (store.SettingsChange)
//
// A debit larger than the balance takes it to 0 with clamp 1, else changes
// nothing (bbs_insufficient_money). A request_id seen in the last 10
// minutes (of the same command) gets the reply it got then, and one still
// running waits for it, so that a caller asking again after a timeout does
// not pay twice. Its record gets the balance too.

const (
	requestTTL           = 10 * time.Minute
	requestSweepInterval = time.Minute
	requestSweepMin      = 10000
)

type requests struct {
	mu        sync.Mutex
	seen      map[string]*requestReply
	lastSweep time.Time
}

type requestReply struct {
	at    time.Time
	reply string
	err   error
	done  chan struct{} // closed when reply and err are set
}

// begin takes key for a request; if another has it (running or answered),
// it returns that one and false.
func (q *requests) begin(key string, now time.Time) (*requestReply, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if r, ok := q.seen[key]; ok && now.Sub(r.at) < requestTTL {
		return r, false
	}
	if q.seen == nil {
		q.seen = map[string]*requestReply{}
	}
	if len(q.seen) > requestSweepMin && now.Sub(q.lastSweep) >= requestSweepInterval {
		q.lastSweep = now
		for k, v := range q.seen {
			if now.Sub(v.at) >= requestTTL {
				delete(q.seen, k)
			}
		}
	}
	r := &requestReply{at: now, done: make(chan struct{})}
	q.seen[key] = r
	return r, true
}

// end answers r; only answers that will not change are kept, not failures
// of the system, which may work if asked again.
func (q *requests) end(key string, r *requestReply, reply string, err error, keep bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	r.reply, r.err = reply, err
	close(r.done)
	if !keep && q.seen[key] == r {
		delete(q.seen, key)
	}
}

// once runs fn for request reqID of cmd at most once (see requests) and
// replies its answer; keep tells which answers are kept.
func (s *Server) once(w io.Writer, cmd, reqID string, keep func(error) bool, fn func() (string, error)) {
	key := cmd + " " + reqID
	r, first := s.requests.begin(key, time.Now())
	if first {
		out, err := fn()
		s.requests.end(key, r, out, err, err == nil || keep(err))
	} else {
		select {
		case <-r.done:
		case <-time.After(ioTimeout):
			replyErr(w, reason(errBusy))
			return
		}
	}
	if r.err != nil {
		replyErr(w, reason(r.err))
		return
	}
	reply(w, []byte(r.reply))
}

var errBusy = errors.New("bbs_person_busy")

func insufficient(err error) bool { return errors.Is(err, store.ErrInsufficient) }

// lockAccts serializes, per account, a change of the store and its copy
// in the record, so that copies are written in the same order.
func (s *Server) lockAccts(ids ...uint32) func() {
	var held []int
	for _, id := range ids {
		held = append(held, int(id%uint32(len(s.acctLocks))))
	}
	slices.Sort(held)
	held = slices.Compact(held)
	for _, i := range held {
		s.acctLocks[i].Lock()
	}
	return func() {
		for _, i := range held {
			s.acctLocks[i].Unlock()
		}
	}
}

// moneyOf checks account id, giving it a balance from its record if it has
// none yet.
func (s *Server) moneyOf(id uint32) error {
	f, err := s.accountRec(id)
	if err != nil {
		return err
	}
	return s.store.InitMoney(id, int64(f.Money))
}

func cmpOrErr(err, def error) error {
	if err != nil {
		return err
	}
	return def
}

// Money returns the balance of account id.
func (s *Server) Money(id uint32) (int64, error) {
	if id == 0 {
		return 0, store.ErrNotFound
	}
	defer s.lockAccts(id)()
	// Purge deletes the balance key under lockAccts, so a hit is a live account.
	if m, ok, err := s.store.Money(id); err != nil || ok {
		return m, err
	}
	if err := s.moneyOf(id); err != nil {
		return 0, err
	}
	m, _, err := s.store.Money(id)
	return m, err
}

// AddMoney adds delta to the balance of account id.
func (s *Server) AddMoney(id uint32, delta int64, clamp bool) (int64, int64, error) {
	defer s.lockAccts(id)()
	if err := s.moneyOf(id); err != nil {
		return 0, 0, err
	}
	before, after, err := s.store.AddMoney(id, delta, clamp)
	if err == nil {
		s.projectMoney(id, after)
	}
	return before, after, err
}

// SetMoney sets the balance of account id (admins).
func (s *Server) SetMoney(id uint32, balance int64, reason string) (int64, int64, error) {
	defer s.lockAccts(id)()
	if err := s.moneyOf(id); err != nil {
		return 0, 0, err
	}
	before, err := s.store.SetMoney(id, balance)
	if err == nil {
		s.projectMoney(id, balance)
		log.Printf("[person.svc] SET_MONEY #%d: %d -> %d (%s)", id, before, balance, reason)
	}
	return before, balance, err
}

// Transfer takes debit from account from and gives credit to each of to
// (red envelopes), in one write; then their records get the balances. It returns them before and after, of from then of each of to.
func (s *Server) Transfer(from uint32, debit int64, to []uint32, credit int64, why string) ([]int64, []int64, error) {
	if len(to) == 0 || len(to) > maxTransferTo {
		return nil, nil, errBadRequest
	}
	defer s.lockAccts(append([]uint32{from}, to...)...)()
	if err := s.moneyOf(from); err != nil {
		return nil, nil, err
	}
	for _, id := range to {
		if id == from {
			return nil, nil, errBadRequest
		}
		if err := s.moneyOf(id); err != nil {
			return nil, nil, err
		}
	}
	before, after, err := s.store.Transfer(from, debit, to, credit)
	if err != nil {
		return nil, nil, err
	}
	s.projectMoney(from, after[0])
	for i, id := range to {
		s.projectMoney(id, after[i+1])
	}
	log.Printf("[person.svc] TRANSFER #%d: %d to %d accounts, %d each", from, debit, len(to), credit)
	return before, after, nil
}

// Restore puts back account id as rec (a backup of its record,
// in the storage encoding) has it, but its password and 2FA, in one write;
// then its record gets them.
func (s *Server) Restore(id uint32, rec []byte) error {
	if len(rec) != s.recSize {
		return errBadRequest
	}
	defer s.lockAccts(id)()
	f, err := s.accountRec(id)
	if err != nil {
		return err
	}
	b := s.parse(rec)
	if !strings.EqualFold(b.UserID, f.UserID) {
		return errNotSame
	}
	// BBS: a backup without an email (old "x"), or with one this account
	// may no longer use, keeps the email of now.
	cur, err := s.store.Registration(id, &f.Registration)
	if err != nil {
		return err
	}
	if e := string(b.Registration.Email); e != string(cur.Email) &&
		(store.NormalizeEmail(e) == "" || s.store.UseEmail(e, id) != nil) {
		b.Registration.Email = cur.Email
	}
	level, err := s.store.Userlevel(id, f.Userlevel)
	if err != nil {
		return err
	}
	if err := s.store.Restore(id, &b.Counters, b.Userlevel, b.Role, &b.Registration,
		&b.Settings, &b.Extra); err != nil {
		return err
	}
	s.noteRegistration(id, level, b.Userlevel, b.Registration.Justify, "restored from a backup")
	for _, e := range []error{s.accts.SetCounters(id, &b.Counters),
		s.accts.SetUserlevel(id, b.Userlevel), s.accts.SetRole(id, b.Role),
		s.accts.SetRegistration(id, &b.Registration),
		s.accts.SetSettings(id, &b.Settings, &b.Extra)} {
		if e != nil {
			log.Printf("[person.svc] RESTORE #%d to its record: %v", id, e)
		}
	}
	s.projectMoney(id, b.Counters.Money)
	log.Printf("[person.svc] RESTORE %s #%d from a backup", f.UserID, id)
	return nil
}

// maxTransferTo is the most accounts one transfer gives to.
const maxTransferTo = 1000

// accountRec finds live account id and the fields of its record.
func (s *Server) accountRec(id uint32) (Fields, error) {
	_, f, err := s.record(id)
	return f, err
}

// record finds live account id and its record, which must be of it.
func (s *Server) record(id uint32) ([]byte, Fields, error) {
	if id == 0 {
		return nil, Fields{}, store.ErrNotFound
	}
	p, err := s.store.Get(id)
	if err != nil {
		return nil, Fields{}, err
	}
	if p.Kind != store.KindAccount || p.Deleted != 0 {
		return nil, Fields{}, store.ErrNotFound
	}
	rec, err := s.accts.Read(id)
	if err != nil {
		return nil, Fields{}, err
	}
	f := s.parse(rec)
	if f.UserID == "" || f.PersonID != id {
		return nil, f, store.ErrNotFound
	}
	return rec, f, nil
}

// Counters returns the money, moderation and activity of account id.
func (s *Server) Counters(id uint32) (*store.Counters, error) {
	f, err := s.accountRec(id)
	if err != nil {
		return nil, err
	}
	return s.store.Counters(id, &f.Counters)
}

// Adjust changes the counters of account id at once, and
// writes them to its record.
func (s *Server) Adjust(id uint32, a *store.Adjustment) (*store.Counters, error) {
	defer s.lockAccts(id)()
	f, err := s.accountRec(id)
	if err != nil {
		return nil, err
	}
	c, err := s.store.Adjust(id, a, &f.Counters)
	if err != nil {
		return nil, err
	}
	if err := s.accts.SetCounters(id, c); err != nil {
		log.Printf("[person.svc] counters of #%d to its record: %v", id, err)
	}
	return c, nil
}

// ChangeUserlevel sets and clears bits of the permissions of account
// id at once, and writes them to its record.
func (s *Server) ChangeUserlevel(id uint32, set, clear uint32, why string) (uint32, uint32, error) {
	defer s.lockAccts(id)()
	f, err := s.accountRec(id)
	if err != nil {
		return 0, 0, err
	}
	before, after, err := s.store.ChangeUserlevel(id, set, clear, f.Userlevel)
	if err != nil {
		return 0, 0, err
	}
	s.noteRegistration(id, before, after, nil, why)
	if err := s.accts.SetUserlevel(id, after); err != nil {
		log.Printf("[person.svc] userlevel of #%d to its record: %v", id, err)
	}
	if before != after {
		log.Printf("[person.svc] PERMS %s #%d: %#o -> %#o (%s)", f.UserID, id, before, after, why)
		s.notifyAuthChanged(id, "perms")
	}
	return before, after, nil
}

// ChangeRole sets and clears bits of the role of account id
// at once, and writes it to its record.
func (s *Server) ChangeRole(id uint32, set, clear uint32) (uint32, uint32, error) {
	defer s.lockAccts(id)()
	f, err := s.accountRec(id)
	if err != nil {
		return 0, 0, err
	}
	before, after, err := s.store.ChangeRole(id, set, clear, f.Role)
	if err != nil {
		return 0, 0, err
	}
	if err := s.accts.SetRole(id, after); err != nil {
		log.Printf("[person.svc] role of #%d to its record: %v", id, err)
	}
	log.Printf("[person.svc] SET_ROLE %s #%d: %#x -> %#x", f.UserID, id, before, after)
	if before != after {
		s.notifyAuthChanged(id, "role")
	}
	return before, after, nil
}

// ChangeRegistration changes the registration and the permissions of the
// account id at once, and writes them to its record.
func (s *Server) ChangeRegistration(id uint32, c *store.RegistrationChange, why string) (uint32, uint32, error) {
	defer s.lockAccts(id)()
	f, err := s.accountRec(id)
	if err != nil {
		return 0, 0, err
	}
	r, before, after, err := s.store.ChangeRegistration(id, c, &f.Registration, f.Userlevel)
	if err != nil {
		return 0, 0, err
	}
	s.noteRegistration(id, before, after, r.Justify, why)
	if err := s.accts.SetRegistration(id, r); err != nil {
		log.Printf("[person.svc] registration of #%d to its record: %v", id, err)
	}
	if c.Set|c.Clear != 0 {
		if err := s.accts.SetUserlevel(id, after); err != nil {
			log.Printf("[person.svc] userlevel of #%d to its record: %v", id, err)
		}
	}
	log.Printf("[person.svc] SET_REGISTRATION %s #%d: %#o -> %#o (%s)", f.UserID, id, before, after, why)
	if before != after {
		s.notifyAuthChanged(id, "registration")
	}
	if c.Set&store.PermAccepted != 0 {
		if err := s.store.DropRegForm(id, 0); err != nil {
			log.Printf("[person.svc] form of #%d: %v", id, err)
		}
	}
	return before, after, nil
}

// ChangeSettings changes the settings and extra of account id
// at once, and writes them to its record.
func (s *Server) ChangeSettings(id uint32, c *store.SettingsChange) error {
	defer s.lockAccts(id)()
	f, err := s.accountRec(id)
	if err != nil {
		return err
	}
	st, x, err := s.store.ChangeSettings(id, c, &f.Settings, &f.Extra)
	if err != nil {
		return err
	}
	if err := s.accts.SetSettings(id, st, x); err != nil {
		log.Printf("[person.svc] settings of #%d to its record: %v", id, err)
	}
	return nil
}

func (s *Server) projectMoney(id uint32, balance int64) {
	m := int32(min(max(balance, -1<<31), 1<<31-1))
	if err := s.accts.SetMoney(id, m); err != nil {
		log.Printf("[person.svc] money of #%d to its record: %v", id, err)
	}
}

// handleMoney serves the money commands; false if f is not one.
func (s *Server) handleMoney(f []string, r *bufio.Reader, w io.Writer) bool {
	bad := func() { replyErr(w, "bad_request") }
	var id uint32
	var ok bool
	switch f[0] {
	case "MONEY":
		if len(f) != 2 {
			bad()
			return true
		}
		if id, ok = parseU32(f[1]); !ok || id == 0 {
			bad()
			return true
		}
		m, err := s.Money(id)
		if err != nil {
			replyErr(w, reason(err))
			return true
		}
		reply(w, []byte(strconv.FormatInt(m, 10)))
	case "ADD_MONEY", "SET_MONEY":
		n := 6
		if f[0] == "SET_MONEY" {
			n = 5
		}
		if len(f) != n {
			bad()
			return true
		}
		id, ok = parseU32(f[1])
		amount, err := strconv.ParseInt(f[2], 10, 64)
		why, ok2 := readPayload(r, f[n-1])
		if !ok || id == 0 || err != nil || !ok2 {
			bad()
			return true
		}
		s.once(w, f[0], f[n-2], insufficient, func() (string, error) {
			var before, after int64
			var err error
			if f[0] == "SET_MONEY" {
				before, after, err = s.SetMoney(id, amount, string(why))
			} else {
				before, after, err = s.AddMoney(id, amount, f[3] == "1")
			}
			return fmt.Sprintf("%d %d", before, after), err
		})
	case "COUNTERS":
		if len(f) != 2 {
			bad()
			return true
		}
		if id, ok = parseU32(f[1]); !ok || id == 0 {
			bad()
			return true
		}
		c, err := s.Counters(id)
		if err != nil {
			replyErr(w, reason(err))
			return true
		}
		v, _ := json.Marshal(c)
		reply(w, v)
	case "ADJUST":
		if len(f) != 4 {
			bad()
			return true
		}
		id, ok = parseU32(f[1])
		payload, ok2 := readPayload(r, f[3])
		if !ok || !ok2 || id == 0 {
			bad()
			return true
		}
		// The reason after the NUL is for a ledger elsewhere, not kept here.
		js, _, _ := bytes.Cut(payload, []byte{0})
		var a store.Adjustment
		if err := json.Unmarshal(js, &a); err != nil {
			bad()
			return true
		}
		s.once(w, f[0], f[2], insufficient, func() (string, error) {
			c, err := s.Adjust(id, &a)
			if err != nil {
				return "", err
			}
			out, _ := json.Marshal(c)
			return string(out), nil
		})
	case "PERMS":
		if len(f) != 6 {
			bad()
			return true
		}
		id, ok = parseU32(f[1])
		set, ok2 := parseU32(f[2])
		clr, ok3 := parseU32(f[3])
		why, ok4 := readPayload(r, f[5])
		if !ok || !ok2 || !ok3 || !ok4 || id == 0 {
			bad()
			return true
		}
		s.once(w, f[0], f[4], func(error) bool { return false }, func() (string, error) {
			before, after, err := s.ChangeUserlevel(id, set, clr, string(why))
			return fmt.Sprintf("%d %d", before, after), err
		})
	case "SET_REGISTRATION":
		if len(f) != 3 {
			bad()
			return true
		}
		id, ok = parseU32(f[1])
		payload, ok2 := readPayload(r, f[2])
		if !ok || !ok2 || id == 0 {
			bad()
			return true
		}
		js, why, _ := bytes.Cut(payload, []byte{0})
		var c store.RegistrationChange
		if err := json.Unmarshal(js, &c); err != nil {
			bad()
			return true
		}
		before, after, err := s.ChangeRegistration(id, &c, string(why))
		if err != nil {
			replyErr(w, reason(err))
			return true
		}
		reply(w, []byte(fmt.Sprintf("%d %d", before, after)))
	case "SET_SETTINGS":
		if len(f) != 3 {
			bad()
			return true
		}
		id, ok = parseU32(f[1])
		js, ok2 := readPayload(r, f[2])
		var c store.SettingsChange
		if !ok || !ok2 || id == 0 || json.Unmarshal(js, &c) != nil {
			bad()
			return true
		}
		if err := s.ChangeSettings(id, &c); err != nil {
			replyErr(w, reason(err))
			return true
		}
		reply(w, nil)
	case "TRANSFER":
		// TRANSFER <from> <debit> <credit> <request_id> <n>\n + "<to> ..." NUL reason
		if len(f) != 6 {
			bad()
			return true
		}
		from, ok1 := parseU32(f[1])
		debit, err1 := strconv.ParseInt(f[2], 10, 64)
		credit, err2 := strconv.ParseInt(f[3], 10, 64)
		payload, ok2 := readPayload(r, f[5])
		list, why, _ := bytes.Cut(payload, []byte{0})
		var to []uint32
		for _, w := range strings.Fields(string(list)) {
			v, ok := parseU32(w)
			if !ok || v == 0 {
				ok2 = false
			}
			to = append(to, v)
		}
		if !ok1 || !ok2 || err1 != nil || err2 != nil || from == 0 || debit < 0 || credit < 0 {
			bad()
			return true
		}
		s.once(w, f[0], f[4], insufficient, func() (string, error) {
			before, after, err := s.Transfer(from, debit, to, credit, string(why))
			var out strings.Builder
			for i := range before {
				fmt.Fprintf(&out, "%d %d ", before[i], after[i])
			}
			return out.String(), err
		})
	case "RESTORE":
		// RESTORE <id> <n>\n + userec_t (a backup of the record)
		var rec []byte
		ok2 := false
		if len(f) == 3 {
			id, ok = parseU32(f[1])
			rec, ok2 = readPayload(r, f[2])
		}
		if !ok || !ok2 || id == 0 {
			bad()
			return true
		}
		if err := s.Restore(id, rec); err != nil {
			replyErr(w, reason(err))
			return true
		}
		reply(w, nil)
	case "VERIFY_2FA":
		var code []byte
		ok2 := false
		if len(f) == 3 {
			id, ok = parseU32(f[1])
			code, ok2 = readPayload(r, f[2])
		}
		if !ok || !ok2 || id == 0 {
			bad()
			return true
		}
		if err := s.Verify2FA(id, code); err != nil {
			replyErr(w, reason(err))
			return true
		}
		reply(w, nil)
	case "SET_ROLE":
		var set, clr uint32
		ok2, ok3 := false, false
		if len(f) == 4 {
			id, ok = parseU32(f[1])
			set, ok2 = parseU32(f[2])
			clr, ok3 = parseU32(f[3])
		}
		if !ok || !ok2 || !ok3 || id == 0 {
			bad()
			return true
		}
		before, after, err := s.ChangeRole(id, set, clr)
		if err != nil {
			replyErr(w, reason(err))
			return true
		}
		reply(w, []byte(fmt.Sprintf("%d %d", before, after)))
	case "SET_2FA":
		var mode uint32
		var t *store.TOTP
		ok2 := true
		if len(f) == 3 || len(f) == 4 {
			id, ok = parseU32(f[1])
			mode, ok2 = parseU32(f[2])
		}
		if ok && ok2 && len(f) == 4 {
			js, okp := readPayload(r, f[3])
			t = &store.TOTP{}
			ok2 = okp && json.Unmarshal(js, t) == nil
		}
		if !ok || !ok2 || id == 0 || mode > 255 {
			bad()
			return true
		}
		if err := s.SetTwoFA(id, uint8(mode), t); err != nil {
			replyErr(w, reason(err))
			return true
		}
		reply(w, nil)
	default:
		return false
	}
	return true
}
