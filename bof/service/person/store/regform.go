// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Registration forms (PTT regform) in core/:
//
//	'f'                              -> next registration form ID (u32 BE)
//	'F' person_id(u32 BE)            -> latest RegForm of the account (JSON)
//	'G' app_id(u32 BE)               -> person_id(u32 BE)
//	'Q' submitted_at(u64) app_id(u32)-> person_id(u32 BE): pending queue
//	'h' person_id time(u64) seq(u32) -> RegFormEvent (JSON), kept for good
//
// Submitting replaces any previous pending entry in 'Q'. Approving or denying
// updates 'F' and removes the entry from 'Q'.

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/cockroachdb/pebble"
)

const (
	RegFormPending  = "pending"
	RegFormApproved = "approved"
	RegFormDenied   = "denied"
)

var (
	ErrRegFormNotFound = errors.New("couldnt_find_registration_application")
	ErrRegFormDecided  = errors.New("bbs_registration_already_decided")
)

// RegForm is a BBS registration application (UTF-8 fields for web/API use).
type RegForm struct {
	ID           uint32 `json:"id"`
	PersonID     uint32 `json:"person_id"`
	Status       string `json:"status"`
	Realname     string `json:"bbs_realname"`
	Career       string `json:"bbs_career"`
	Address      string `json:"bbs_address"`
	Email        string `json:"bbs_email,omitempty"`
	Lasthost     string `json:"bbs_lasthost,omitempty"`
	IsLivingInTW *bool  `json:"bbs_is_living_in_tw,omitempty"`
	AdminID      uint32 `json:"admin_id,omitempty"`
	DenyReason   string `json:"deny_reason,omitempty"`
	SubmittedAt  int64  `json:"submitted_at"`
	DecidedAt    int64  `json:"decided_at,omitempty"`
}

var regFormHistSeq atomic.Uint32

// RegFormEvent is an audit entry replacing register.log / regform.log.
type RegFormEvent struct {
	Time       int64  `json:"time"`
	Action     string `json:"action"` // submit | approve | deny | delete | import
	AppID      uint32 `json:"app_id,omitempty"`
	AdminID    uint32 `json:"admin_id,omitempty"`
	Realname   string `json:"bbs_realname,omitempty"`
	Career     string `json:"bbs_career,omitempty"`
	Address    string `json:"bbs_address,omitempty"`
	Email      string `json:"bbs_email,omitempty"`
	Lasthost   string `json:"bbs_lasthost,omitempty"`
	DenyReason string `json:"deny_reason,omitempty"`
}

func (s *Store) putRegFormEvent(b *pebble.Batch, personID uint32, e RegFormEvent) {
	k := u32(u64(idKey('h', personID), uint64(e.Time)), regFormHistSeq.Add(1))
	v, _ := json.Marshal(e)
	b.Set(k, v, nil)
}

// RegFormHistory returns the audit events of person id, oldest first.
func (s *Store) RegFormHistory(id uint32) ([]RegFormEvent, error) {
	prefix := idKey('h', id)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: idKey('h', id+1)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []RegFormEvent
	for it.First(); it.Valid(); it.Next() {
		var e RegFormEvent
		if json.Unmarshal(it.Value(), &e) == nil {
			out = append(out, e)
		}
	}
	return out, it.Error()
}

// ScanRegFormHistory iterates all RegFormEvent entries across the site.
// Returning false from fn stops iteration.
func (s *Store) ScanRegFormHistory(fn func(personID uint32, e RegFormEvent) bool) error {
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{'h'}, UpperBound: []byte{'i'}})
	if err != nil {
		return err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		k := it.Key()
		if len(k) < 5 {
			continue
		}
		pid := binary.BigEndian.Uint32(k[1:5])
		var e RegFormEvent
		if json.Unmarshal(it.Value(), &e) != nil {
			continue
		}
		if !fn(pid, e) {
			break
		}
	}
	return it.Error()
}

// What came of an event to import.
const (
	RegFormEventAdded   = "added"
	RegFormEventUpdated = "updated"
	RegFormEventDup     = "dup"
	RegFormEventSkipped = "skipped"
)

// ImportRegFormEvent keeps an event of register.log. One imported before with
// less in it is updated. One from before the account was made (at since) was
// of another person with that name: it is not kept, and dropped if it was.
func (s *Store) ImportRegFormEvent(id uint32, e RegFormEvent, since int64) (string, error) {
	const slack = 5 // seconds between the log and our own event of a review
	s.mu.Lock()
	defer s.mu.Unlock()
	foreign := e.Time < since
	b := s.db.NewBatch()
	defer b.Close()
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: u64(idKey('h', id), uint64(max(e.Time-slack, 0))),
		UpperBound: u64(idKey('h', id), uint64(e.Time+slack+1)),
	})
	if err != nil {
		return "", err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		var o RegFormEvent
		if json.Unmarshal(it.Value(), &o) != nil ||
			o.Realname != e.Realname || o.Career != e.Career || o.Address != e.Address {
			continue
		}
		if o.AppID != 0 { // our own
			if o.Action == e.Action && !foreign {
				return RegFormEventDup, nil
			}
			continue
		}
		if o.Time != e.Time {
			continue
		}
		k := append([]byte(nil), it.Key()...)
		if foreign {
			b.Delete(k, nil)
			return RegFormEventSkipped, b.Commit(pebble.NoSync)
		}
		if o == e {
			return RegFormEventDup, nil
		}
		if o.Action == "import" || (o.Action == e.Action && o.AdminID == 0) {
			v, _ := json.Marshal(e)
			b.Set(k, v, nil)
			return RegFormEventUpdated, b.Commit(pebble.NoSync)
		}
	}
	if err := it.Error(); err != nil {
		return "", err
	}
	if foreign {
		return RegFormEventSkipped, nil
	}
	s.putRegFormEvent(b, id, e)
	return RegFormEventAdded, b.Commit(pebble.NoSync)
}

// DropRegForm drops the pending form of person id, if any: by an admin, or
// (0) as the account was accepted some other way.
func (s *Store) DropRegForm(id, adminID uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var rf RegForm
	ok, err := getJSON(s.db, idKey('F', id), &rf)
	if err != nil || !ok || rf.Status != RegFormPending {
		return err
	}
	b := s.db.NewBatch()
	defer b.Close()
	b.Delete(regFormQueueKey(rf.SubmittedAt, rf.ID), nil)
	b.Delete(idKey('F', id), nil)
	b.Delete(idKey('G', rf.ID), nil)
	s.putRegFormEvent(b, id, RegFormEvent{
		Time: s.now().Unix(), Action: "delete", AppID: rf.ID, AdminID: adminID,
		Realname: rf.Realname, Career: rf.Career, Address: rf.Address, Lasthost: rf.Lasthost,
	})
	return b.Commit(pebble.Sync)
}

func regFormQueueKey(submittedAt int64, appID uint32) []byte {
	return u32(u64([]byte{'Q'}, uint64(submittedAt)), appID)
}

func (s *Store) nextRegFormID(b *pebble.Batch) (uint32, error) {
	v, closer, err := s.db.Get([]byte{'f'})
	next := uint32(1)
	if err == nil {
		if len(v) >= 4 {
			next = binary.BigEndian.Uint32(v)
		}
		closer.Close()
	} else if !errors.Is(err, pebble.ErrNotFound) {
		return 0, err
	}
	if next == 0 {
		next = 1
	}
	b.Set([]byte{'f'}, u32(nil, next+1), nil)
	return next, nil
}

// SubmitRegForm stores a new pending registration form for person id,
// replacing any earlier pending queue entry.
func (s *Store) SubmitRegForm(id uint32, in RegForm) (*RegForm, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var prev RegForm
	hasPrev, err := getJSON(s.db, idKey('F', id), &prev)
	if err != nil {
		return nil, err
	}

	b := s.db.NewBatch()
	defer b.Close()

	if hasPrev && prev.Status == RegFormPending {
		b.Delete(regFormQueueKey(prev.SubmittedAt, prev.ID), nil)
	}

	appID, err := s.nextRegFormID(b)
	if err != nil {
		return nil, err
	}

	now := s.now().Unix()
	rf := &RegForm{
		ID:           appID,
		PersonID:     id,
		Status:       RegFormPending,
		Realname:     strings.TrimSpace(in.Realname),
		Career:       strings.TrimSpace(in.Career),
		Address:      strings.TrimSpace(in.Address),
		Email:        strings.TrimSpace(in.Email),
		Lasthost:     strings.TrimSpace(in.Lasthost),
		IsLivingInTW: in.IsLivingInTW,
		SubmittedAt:  now,
	}

	val, err := json.Marshal(rf)
	if err != nil {
		return nil, err
	}
	b.Set(idKey('F', id), val, nil)
	b.Set(idKey('G', appID), u32(nil, id), nil)
	b.Set(regFormQueueKey(now, appID), u32(nil, id), nil)
	s.putRegFormEvent(b, id, RegFormEvent{
		Time:     now,
		Action:   "submit",
		AppID:    appID,
		Realname: rf.Realname,
		Career:   rf.Career,
		Address:  rf.Address,
		Email:    rf.Email,
		Lasthost: rf.Lasthost,
	})
	if err := b.Commit(pebble.Sync); err != nil {
		return nil, err
	}
	return rf, nil
}

// GetRegForm returns the latest registration form of person id.
func (s *Store) GetRegForm(id uint32) (*RegForm, error) {
	var rf RegForm
	ok, err := getJSON(s.db, idKey('F', id), &rf)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrRegFormNotFound
	}
	return &rf, nil
}

// RegFormByAppID returns the registration form for appID if it is still the
// account's current record.
func (s *Store) RegFormByAppID(appID uint32) (*RegForm, error) {
	pid, err := s.getID(idKey('G', appID))
	if err != nil {
		return nil, err
	}
	if pid == 0 {
		return nil, ErrRegFormNotFound
	}
	rf, err := s.GetRegForm(pid)
	if err != nil {
		return nil, err
	}
	if rf.ID != appID {
		return nil, ErrRegFormNotFound
	}
	return rf, nil
}

// RegFormPersonID returns the person ID owning pending or decided appID.
func (s *Store) RegFormPersonID(appID uint32) (uint32, error) {
	pid, err := s.getID(idKey('G', appID))
	if err != nil {
		return 0, err
	}
	if pid == 0 {
		return 0, ErrRegFormNotFound
	}
	return pid, nil
}

// DecideRegForm approves or denies appID and removes it from the pending queue.
// When email is non-empty, it snapshots the account's email at decision time.
func (s *Store) DecideRegForm(appID, adminID uint32, approve bool, denyReason, email string) (*RegForm, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pid, err := s.getID(idKey('G', appID))
	if err != nil {
		return nil, err
	}
	if pid == 0 {
		return nil, ErrRegFormNotFound
	}
	var rf RegForm
	ok, err := getJSON(s.db, idKey('F', pid), &rf)
	if err != nil {
		return nil, err
	}
	if !ok || rf.ID != appID {
		return nil, ErrRegFormNotFound
	}
	if rf.Status != RegFormPending {
		return nil, ErrRegFormDecided
	}

	b := s.db.NewBatch()
	defer b.Close()
	b.Delete(regFormQueueKey(rf.SubmittedAt, rf.ID), nil)
	if approve {
		rf.Status = RegFormApproved
		rf.DenyReason = ""
	} else {
		rf.Status = RegFormDenied
		rf.DenyReason = strings.TrimSpace(denyReason)
	}
	if email != "" {
		rf.Email = strings.TrimSpace(email)
	}
	rf.AdminID = adminID
	rf.DecidedAt = s.now().Unix()

	val, err := json.Marshal(&rf)
	if err != nil {
		return nil, err
	}
	b.Set(idKey('F', pid), val, nil)
	action := "deny"
	if approve {
		action = "approve"
	}
	s.putRegFormEvent(b, pid, RegFormEvent{
		Time:       rf.DecidedAt,
		Action:     action,
		AppID:      rf.ID,
		AdminID:    adminID,
		Realname:   rf.Realname,
		Career:     rf.Career,
		Address:    rf.Address,
		Email:      rf.Email,
		Lasthost:   rf.Lasthost,
		DenyReason: rf.DenyReason,
	})
	if err := b.Commit(pebble.Sync); err != nil {
		return nil, err
	}
	return &rf, nil
}

// CountPendingRegForms returns the number of pending registration forms.
func (s *Store) CountPendingRegForms() (int, error) {
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: []byte{'Q'},
		UpperBound: []byte{'R'},
	})
	if err != nil {
		return 0, err
	}
	defer it.Close()
	n := 0
	for it.First(); it.Valid(); it.Next() {
		n++
	}
	return n, it.Error()
}

// ListRegForms returns registration forms ordered oldest-first when
// unreadOnly is true (pending queue), or by person ID when false.
// Cursor format: "<submitted_at>:<app_id>" (pending) or "<person_id>" (all).
func (s *Store) ListRegForms(unreadOnly bool, limit int, cursor string) ([]RegForm, string, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if unreadOnly {
		return s.listPendingRegForms(limit, cursor)
	}
	return s.listAllRegForms(limit, cursor)
}

func (s *Store) listPendingRegForms(limit int, cursor string) ([]RegForm, string, error) {
	lower := []byte{'Q'}
	if cursor != "" {
		parts := strings.SplitN(cursor, ":", 2)
		if len(parts) == 2 {
			ts, err1 := strconv.ParseInt(parts[0], 10, 64)
			id, err2 := strconv.ParseUint(parts[1], 10, 32)
			if err1 == nil && err2 == nil {
				k := regFormQueueKey(ts, uint32(id))
				lower = append(k, 0)
			}
		}
	}
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: lower,
		UpperBound: []byte{'R'},
	})
	if err != nil {
		return nil, "", err
	}
	defer it.Close()

	var out []RegForm
	var next string
	for it.First(); it.Valid(); it.Next() {
		v := it.Value()
		if len(v) < 4 {
			continue
		}
		pid := binary.BigEndian.Uint32(v)
		var rf RegForm
		ok, err := getJSON(s.db, idKey('F', pid), &rf)
		if err != nil || !ok || rf.Status != RegFormPending {
			continue
		}
		if len(out) == limit {
			last := out[len(out)-1]
			next = fmt.Sprintf("%d:%d", last.SubmittedAt, last.ID)
			break
		}
		out = append(out, rf)
	}
	return out, next, it.Error()
}

func (s *Store) listAllRegForms(limit int, cursor string) ([]RegForm, string, error) {
	lower := []byte{'F'}
	if cursor != "" {
		if pid, err := strconv.ParseUint(cursor, 10, 32); err == nil {
			lower = idKey('F', uint32(pid)+1)
		}
	}
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: lower,
		UpperBound: []byte{'G'},
	})
	if err != nil {
		return nil, "", err
	}
	defer it.Close()

	var out []RegForm
	var next string
	for it.First(); it.Valid(); it.Next() {
		var rf RegForm
		if err := json.Unmarshal(it.Value(), &rf); err != nil {
			continue
		}
		if len(out) == limit {
			last := out[len(out)-1]
			next = strconv.FormatUint(uint64(last.PersonID), 10)
			break
		}
		out = append(out, rf)
	}
	return out, next, it.Error()
}
