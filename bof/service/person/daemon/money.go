// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bof/lib/flags"
	"bof/lib/svcmsg"
	"bof/service/person/protocol"
	"bof/service/person/store"
)

// Money (BBS-only), and the other changes of an account, by person ID.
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
	reply svcmsg.Msg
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
func (q *requests) end(key string, r *requestReply, reply svcmsg.Msg, err error, keep bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	r.reply, r.err = reply, err
	close(r.done)
	if !keep && q.seen[key] == r {
		delete(q.seen, key)
	}
}

// once runs fn for request reqID of cmd at most once (see requests) and gives
// its answer; keep tells which errors are kept.
func (s *Server) once(cmd, reqID string, keep func(error) bool, fn func() (svcmsg.Msg, error)) (svcmsg.Msg, error) {
	key := cmd + " " + reqID
	r, first := s.requests.begin(key, time.Now())
	if first {
		out, err := fn()
		s.requests.end(key, r, out, err, err == nil || keep(err))
	} else {
		select {
		case <-r.done:
		case <-time.After(ioTimeout):
			return nil, errBusy
		}
	}
	return r.reply, r.err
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

// Restore puts back account id as b, from a backup, has it, but its password
// and 2FA, in one write; then its record gets them.
func (s *Server) Restore(id uint32, b *store.Account) error {
	defer s.lockAccts(id)()
	f, err := s.accountRec(id)
	if err != nil {
		return err
	}
	if !strings.EqualFold(b.Name, f.UserID) {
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
	return rec, f, s.store.Texts(id, &f.Registration, &f.Settings)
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
	if c.Set&flags.PersonAcceptedApplication != 0 {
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

func init() {
	register(map[string]command{
		protocol.CmdMoney: ofID(func(s *Server, id uint32) (svcmsg.Msg, error) {
			n, err := s.Money(id)
			return number("money", n), err
		}),
		// With a reason, for whoever reads the messages: it is not kept.
		protocol.CmdAddMoney: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			id, delta, clamp := r.ID("id"), r.Int("money"), r.Bool("clamp")
			return checked(r, func() (svcmsg.Msg, error) {
				return s.once(r.cmd, r.Raw("request_id"), insufficient, func() (svcmsg.Msg, error) {
					before, after, err := s.AddMoney(id, delta, clamp)
					return change(before, after), err
				})
			})
		}},
		protocol.CmdSetMoney: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			id, balance := r.ID("id"), r.Int("money")
			return checked(r, func() (svcmsg.Msg, error) {
				return s.once(r.cmd, r.Raw("request_id"), insufficient, func() (svcmsg.Msg, error) {
					before, after, err := s.SetMoney(id, balance, r.Raw("reason"))
					return change(before, after), err
				})
			})
		}},
		// From "id" to each "to". The reply has a "before" and an "after" of
		// id, then of each of to: one write (red envelopes).
		protocol.CmdTransfer: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			from, debit, credit := r.ID("id"), r.Int("debit"), r.Int("credit")
			if debit < 0 || credit < 0 {
				r.Bad("debit")
			}
			var to []uint32
			for _, v := range r.Texts("to") {
				id, err := strconv.ParseUint(v, 10, 32)
				if err != nil || id == 0 {
					r.Bad("to")
				}
				to = append(to, uint32(id))
			}
			return checked(r, func() (svcmsg.Msg, error) {
				return s.once(r.cmd, r.Raw("request_id"), insufficient, func() (m svcmsg.Msg, err error) {
					before, after, err := s.Transfer(from, debit, to, credit, r.Raw("reason"))
					for i := range before {
						m = append(m, change(before[i], after[i])...)
					}
					return m, err
				})
			})
		}},
		protocol.CmdCounters: ofID(func(s *Server, id uint32) (svcmsg.Msg, error) { return fields(s.Counters(id)) }),
		// Money, moderation and activity changed at once (store.Adjustment);
		// the reply is the counters.
		protocol.CmdAdjust: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			var a store.Adjustment
			id := r.ID("id")
			r.Into(&a)
			return checked(r, func() (svcmsg.Msg, error) {
				return s.once(r.cmd, r.Raw("request_id"), insufficient, func() (svcmsg.Msg, error) {
					return fields(s.Adjust(id, &a))
				})
			})
		}},
		// The bits of the permissions to "set" and "clear" at once.
		protocol.CmdPerms: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			id, set, clr := r.ID("id"), r.U32("set"), r.U32("clear")
			return checked(r, func() (svcmsg.Msg, error) {
				return s.once(r.cmd, r.Raw("request_id"), func(error) bool { return false }, func() (svcmsg.Msg, error) {
					before, after, err := s.ChangeUserlevel(id, set, clr, r.Raw("reason"))
					return change(int64(before), int64(after)), err
				})
			})
		}},
		protocol.CmdSetRole: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			id, set, clr := r.ID("id"), r.U32("set"), r.U32("clear")
			return checked(r, func() (svcmsg.Msg, error) {
				before, after, err := s.ChangeRole(id, set, clr)
				return change(int64(before), int64(after)), err
			})
		}},
		// The registration and permissions, changed at once
		// (store.RegistrationChange); the reply is of the permissions.
		protocol.CmdSetRegistration: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			var c store.RegistrationChange
			id := r.ID("id")
			r.Into(&c)
			return checked(r, func() (svcmsg.Msg, error) {
				before, after, err := s.ChangeRegistration(id, &c, r.Raw("reason"))
				return change(int64(before), int64(after)), err
			})
		}},
		protocol.CmdSetSettings: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			var c store.SettingsChange
			id := r.ID("id")
			r.Into(&c)
			return checked(r, func() (svcmsg.Msg, error) { return nil, s.ChangeSettings(id, &c) })
		}},
	})
}
