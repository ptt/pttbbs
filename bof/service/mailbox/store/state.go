// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Mailboxes move to mailbox.svc while the site runs: imported from their
// files while mbbsd without CONFIG_MAILBOX still writes them (Import
// records the state of .DIR then), and made live by the first command
// that touches each (Ensure), which imports it again if its .DIR changed
// since; with ImportOnUse, one never imported is imported then.
// mailbox.svc changes live mailboxes only. A mailbox with no state is live
// (imported before states were kept, or new).

import (
	"encoding/binary"
	"errors"
	"os"

	"github.com/cockroachdb/pebble"
)

const pState = 'L'

const (
	stateImporting = 'i' // an import did not finish: import again
	stateImported  = 'P' // imported from files; .DIR as it was then
	stateLive      = 'L'
)

type boxState struct {
	kind    byte
	mtime   int64 // of .DIR when imported (ns)
	size    int64
	missing uint64 // records of .DIR without a file, left in .DIR
}

func stateKey(lbox string) []byte { return append([]byte{pState}, lbox...) }

func (st boxState) encode() []byte {
	b := []byte{st.kind}
	b = binary.AppendVarint(b, st.mtime)
	b = binary.AppendVarint(b, st.size)
	return binary.AppendUvarint(b, st.missing)
}

func readState(r reader, lbox string) (boxState, bool, error) {
	v, err := getCopy(r, stateKey(lbox))
	if errors.Is(err, pebble.ErrNotFound) {
		return boxState{}, false, nil
	}
	if err != nil || len(v) == 0 {
		return boxState{}, false, err
	}
	st := boxState{kind: v[0]}
	d := v[1:]
	var n int
	st.mtime, n = binary.Varint(d)
	d = d[max(n, 0):]
	st.size, n = binary.Varint(d)
	d = d[max(n, 0):]
	st.missing, _ = binary.Uvarint(d)
	return st, true, nil
}

// dirStamp is the state of the .DIR of mailbox (ok false if there is none).
func (s *Store) dirStamp(mailbox string) (mtime, size int64, ok bool) {
	fi, err := os.Stat(s.cache.Path(mailbox, ".DIR"))
	if err != nil {
		return 0, 0, false
	}
	return fi.ModTime().UnixNano(), fi.Size(), true
}

func (s *Store) setState(lbox string, st boxState) error {
	return s.db.Set(stateKey(lbox), st.encode(), s.writeOpts())
}

// Ensure makes mailbox live (see above) and tells whether it was imported
// for that. Every command on a mailbox calls it first.
func (s *Store) Ensure(mailbox string) (bool, error) {
	if s.cache == nil || s.opts.ReadOnly {
		return false, nil
	}
	if err := checkMailbox(mailbox); err != nil {
		return false, err
	}
	lbox, pub, err := s.key(mailbox)
	if err != nil {
		return false, err
	}
	if _, ok := s.live.Load(lbox); ok {
		return false, nil
	}
	unlock := s.lock(mailbox)
	defer unlock()
	st, ok, err := readState(s.db, lbox)
	if err != nil {
		return false, err
	}
	// Nothing to write (and sync) for those live already: no state is
	// live too, unless ImportOnUse may import it.
	if (ok && st.kind == stateLive) || (!ok && !s.opts.ImportOnUse) {
		s.live.Store(lbox, struct{}{})
		return false, nil
	}
	imported := false
	reimport := false
	switch {
	case ok && st.kind == stateImported:
		mt, sz, _ := s.dirStamp(mailbox)
		reimport = mt != st.mtime || sz != st.size
	case ok: // an import cut short
		reimport = true
	default: // no state, with ImportOnUse
		recs, err := records(s.db, lbox)
		if err != nil {
			return false, err
		}
		_, sz, has := s.dirStamp(mailbox)
		reimport = len(recs) == 0 && has && sz > 0
	}
	if reimport {
		if _, _, err := s.importLocked(mailbox, lbox, pub, true, false); err != nil {
			return false, err
		}
		if st, _, err = readState(s.db, lbox); err != nil {
			return false, err
		}
		imported = true
		s.counts.imports.Add(1)
	}
	// .DIR is mailbox.svc's from now on: without the records of missing
	// files.
	if st.kind == stateImported && st.missing > 0 {
		recs, err := records(s.db, lbox)
		if err != nil {
			return imported, err
		}
		if len(recs) > 0 {
			s.writeDir(recs[0].Mailbox, inbox(recs))
		}
	}
	if err := s.setState(lbox, boxState{kind: stateLive}); err != nil {
		return imported, err
	}
	s.live.Store(lbox, struct{}{})
	return imported, nil
}

// forgetStates removes the states of every account of mailbox.
func (s *Store) forgetStates(mailbox string) error {
	p := append([]byte{pState}, lower(mailbox)+"#"...)
	var keys [][]byte
	if err := scanPrefix(s.db, p, func(k, v []byte) error {
		keys = append(keys, append([]byte(nil), k...))
		return nil
	}); err != nil {
		return err
	}
	for _, k := range keys {
		if err := s.db.Delete(k, s.writeOpts()); err != nil {
			return err
		}
		s.live.Delete(string(k[1:]))
	}
	return nil
}
