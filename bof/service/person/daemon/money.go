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

const (
	requestTTL           = 10 * time.Minute
	requestSweepInterval = time.Minute
	requestSweepMin      = 10000
	maxTransferTo        = 1000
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
	done  chan struct{}
}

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

func (q *requests) end(key string, r *requestReply, reply svcmsg.Msg, err error, keep bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	r.reply, r.err = reply, err
	close(r.done)
	if !keep && q.seen[key] == r {
		delete(q.seen, key)
	}
}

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

// Money returns the balance of account id.
func (s *Server) Money(id uint32) (int64, error) {
	if _, err := s.livePerson(id); err != nil {
		return 0, err
	}
	return s.store.Money(id)
}

// AddMoney adds delta to the balance of account id.
func (s *Server) AddMoney(id uint32, delta int64, clamp bool) (int64, int64, error) {
	defer s.lockAccts(id)()
	if _, err := s.livePerson(id); err != nil {
		return 0, 0, err
	}
	return s.store.AddMoney(id, delta, clamp)
}

// SetMoney sets the balance of account id (admins).
func (s *Server) SetMoney(id uint32, balance int64, reason string) (int64, int64, error) {
	defer s.lockAccts(id)()
	if _, err := s.livePerson(id); err != nil {
		return 0, 0, err
	}
	before, err := s.store.SetMoney(id, balance)
	if err == nil {
		log.Printf("[person.svc] SET_MONEY #%d: %d -> %d (%s)", id, before, balance, reason)
	}
	return before, balance, err
}

// Transfer takes debit from account from and gives credit to each of to.
func (s *Server) Transfer(from uint32, debit int64, to []uint32, credit int64, why string) ([]int64, []int64, error) {
	if len(to) == 0 || len(to) > maxTransferTo {
		return nil, nil, errBadRequest
	}
	defer s.lockAccts(append([]uint32{from}, to...)...)()
	if _, err := s.livePerson(from); err != nil {
		return nil, nil, err
	}
	for _, id := range to {
		if id == from {
			return nil, nil, errBadRequest
		}
		if _, err := s.livePerson(id); err != nil {
			return nil, nil, err
		}
	}
	before, after, err := s.store.Transfer(from, debit, to, credit)
	if err != nil {
		return nil, nil, err
	}
	log.Printf("[person.svc] TRANSFER #%d: %d to %d accounts, %d each", from, debit, len(to), credit)
	return before, after, nil
}

// Restore puts back account id as b, from a backup, but its password and 2FA.
func (s *Server) Restore(id uint32, b *store.Account) error {
	defer s.lockAccts(id)()
	p, err := s.livePerson(id)
	if err != nil {
		return err
	}
	if !strings.EqualFold(b.Name, p.Name) {
		return errNotSame
	}
	cur, err := s.store.Registration(id)
	if err != nil {
		return err
	}
	if e := string(b.Registration.Email); e != string(cur.Email) &&
		(store.NormalizeEmail(e) == "" || s.store.UseEmail(e, id) != nil) {
		b.Registration.Email = cur.Email
	}
	level, err := s.store.Userlevel(id)
	if err != nil {
		return err
	}
	if err := s.store.Restore(id, &b.Counters, b.Userlevel, b.Role, &b.Registration,
		&b.Settings, &b.Extra); err != nil {
		return err
	}
	s.noteRegistration(id, level, b.Userlevel, b.Registration.Justify, "restored from a backup")
	s.syncShm(id)
	log.Printf("[person.svc] RESTORE %s #%d from a backup", p.Name, id)
	return nil
}

// Counters returns the money, moderation and activity of account id.
func (s *Server) Counters(id uint32) (*store.Counters, error) {
	if _, err := s.livePerson(id); err != nil {
		return nil, err
	}
	return s.store.Counters(id)
}

// Adjust changes the counters of account id at once.
func (s *Server) Adjust(id uint32, a *store.Adjustment) (*store.Counters, error) {
	defer s.lockAccts(id)()
	if _, err := s.livePerson(id); err != nil {
		return nil, err
	}
	c, err := s.store.Adjust(id, a)
	if err != nil {
		return nil, err
	}
	// Only sync SHM when SHM-visible fields (badpost, numlogindays) changed.
	if a.Badpost != 0 || a.Set.Badpost != nil || a.NumLoginDays != 0 || a.Set.NumLoginDays != nil {
		s.syncShm(id)
	}
	return c, nil
}

// ChangeUserlevel sets and clears bits of the permissions of account id at once.
func (s *Server) ChangeUserlevel(id uint32, set, clear uint32, why string) (uint32, uint32, error) {
	defer s.lockAccts(id)()
	p, err := s.livePerson(id)
	if err != nil {
		return 0, 0, err
	}
	before, after, err := s.store.ChangeUserlevel(id, set, clear)
	if err != nil {
		return 0, 0, err
	}
	s.noteRegistration(id, before, after, nil, why)
	if before != after {
		s.syncShm(id)
		log.Printf("[person.svc] PERMS %s #%d: %#o -> %#o (%s)", p.Name, id, before, after, why)
		s.notifyAuthChanged(id, "perms")
	}
	return before, after, nil
}

// ChangeRole sets and clears bits of the role of account id at once.
func (s *Server) ChangeRole(id uint32, set, clear uint32) (uint32, uint32, error) {
	defer s.lockAccts(id)()
	p, err := s.livePerson(id)
	if err != nil {
		return 0, 0, err
	}
	before, after, err := s.store.ChangeRole(id, set, clear)
	if err != nil {
		return 0, 0, err
	}
	log.Printf("[person.svc] SET_ROLE %s #%d: %#x -> %#x", p.Name, id, before, after)
	if before != after {
		s.syncShm(id)
		s.notifyAuthChanged(id, "role")
	}
	return before, after, nil
}

// ChangeRegistration changes the registration and permissions of account id at once.
func (s *Server) ChangeRegistration(id uint32, c *store.RegistrationChange, why string) (uint32, uint32, error) {
	defer s.lockAccts(id)()
	p, err := s.livePerson(id)
	if err != nil {
		return 0, 0, err
	}
	r, before, after, err := s.store.ChangeRegistration(id, c)
	if err != nil {
		return 0, 0, err
	}
	s.noteRegistration(id, before, after, r.Justify, why)
	log.Printf("[person.svc] SET_REGISTRATION %s #%d: %#o -> %#o (%s)", p.Name, id, before, after, why)
	if before != after {
		s.syncShm(id)
		s.notifyAuthChanged(id, "registration")
	}
	if c.Set&flags.PersonAcceptedApplication != 0 {
		if err := s.store.DropRegForm(id, 0); err != nil {
			log.Printf("[person.svc] form of #%d: %v", id, err)
		}
	}
	return before, after, nil
}

// ChangeSettings changes the settings and extra of account id at once.
func (s *Server) ChangeSettings(id uint32, c *store.SettingsChange) error {
	defer s.lockAccts(id)()
	if _, err := s.livePerson(id); err != nil {
		return err
	}
	if _, _, err := s.store.ChangeSettings(id, c); err != nil {
		return err
	}
	if c.ShowNSFW != nil {
		s.syncShm(id)
	}
	return nil
}

func init() {
	register(map[string]command{
		protocol.CmdMoney: ofID(func(s *Server, id uint32) (svcmsg.Msg, error) {
			n, err := s.Money(id)
			return number("money", n), err
		}),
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
