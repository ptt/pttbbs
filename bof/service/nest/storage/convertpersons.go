// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// The online conversion of the persons kept before person IDs (the BBS
// account, user_t) to person IDs (model.PersonOf): every record that names a
// person is rewritten as reading it would give it (model.NormPerson), while
// nest.svc serves. Each engine goes through its databases in key order, a
// batch at a time, and keeps where it is in meta.sqlite3
// (bbs_convert_persons), so it goes on where it stopped; running it again
// is safe. Persons that cannot be told (accounts person.svc does not know)
// are left as they are. When every engine and the registry are done,
// person_meta "persons" says so and reading stops normalizing.
//
// A record written by nest.svc between the converter's second read and its
// write (microseconds) would lose that write; the converter skips records
// that changed since it read them, and writers write person IDs anyway.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/pebble"

	"bof/service/nest/model"
)

// ConvertOptions tune ConvertPersons.
type ConvertOptions struct {
	Batch int           // records a batch (default 1000)
	Pause time.Duration // between batches
	// Progress, if set, is called after each batch.
	Progress func(ConvertStatus)
}

// ConvertStatus tells how far ConvertPersons is.
type ConvertStatus struct {
	Engine  int
	Phase   string
	Scanned int64 // records looked at, this run
	Changed int64 // records rewritten, this run
	Started time.Time
	Done    bool
}

const (
	metaPersons      = "persons"
	personsConverted = "person_id"
)

// PersonsConverted tells whether every record keeps person IDs.
func (r *CommunityRegistry) PersonsConverted() (bool, error) {
	var v string
	err := r.db.QueryRow(`SELECT v FROM person_meta WHERE k = ?`, metaPersons).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return v == personsConverted, err
}

func (r *CommunityRegistry) setMeta(k, v string) error {
	_, err := r.db.Exec(`INSERT OR REPLACE INTO person_meta (k, v) VALUES (?, ?)`, k, v)
	return err
}

func (r *CommunityRegistry) getMeta(k string) (string, error) {
	var v string
	err := r.db.QueryRow(`SELECT v FROM person_meta WHERE k = ?`, k).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// personHeaders are the headers of the text records that name persons.
var personHeaders = [][]byte{[]byte("CreatorID: "), []byte("EditorID: "), []byte("ModPersonID: ")}

// normStrict is model.NormPersonErr for the converter: an error if the
// person could not be asked about, or if nothing converts persons.
func normStrict(p model.PersonID) (model.PersonID, error) {
	n, ok, err := model.NormPersonErr(p)
	if err == nil && !ok {
		err = errNoPersonForms
	}
	return n, err
}

// normStrictAt is normStrict for the author of a post made at at, which
// also tells legacy anonymous authors (model.NormPersonAt).
func normStrictAt(p model.PersonID, at int64) (model.PersonID, error) {
	n, err := normStrict(p)
	if err == nil && n == p && p.IsOld() && p.Firstlogin() == 0 {
		n = model.NormPersonAt(p, at)
	}
	return n, err
}

var errNoPersonForms = errors.New("persons cannot be converted without the table of legacy slots (db/person.db/legacy_slots)")

// convertText returns the text record val with the persons of its headers
// (up to the first blank line) normalized, and whether it changed.
func convertText(val []byte) ([]byte, bool, error) {
	end := bytes.Index(val, []byte("\n\n"))
	if end < 0 {
		end = len(val)
	}
	lines := bytes.Split(val[:end], []byte("\n"))
	var created int64 // for the creator of a legacy anonymous post
	for _, line := range lines {
		if v, ok := bytes.CutPrefix(line, []byte("CreatedAt: ")); ok {
			created, _ = strconv.ParseInt(string(v), 10, 64)
		}
	}
	changed := false
	for i, line := range lines {
		for hi, h := range personHeaders {
			if !bytes.HasPrefix(line, h) {
				continue
			}
			raw := model.ParseRawPersonID(string(line[len(h):]))
			at := int64(0)
			if hi == 0 {
				at = created
			}
			norm, err := normStrictAt(raw, at)
			if err != nil {
				return val, false, err
			}
			if norm != raw {
				lines[i] = strconv.AppendUint(append([]byte(nil), h...), uint64(norm), 10)
				changed = true
			}
			break
		}
	}
	if !changed {
		return val, false, nil
	}
	return append(bytes.Join(lines, []byte("\n")), val[end:]...), true, nil
}

// personJSON matches the person fields of the JSON records of the
// moderation store.
var personJSON = regexp.MustCompile(`"(mod_person_id|creator_id|person_id)":(\d+)`)

// convertJSON returns val with the persons of its fields normalized.
func convertJSON(val []byte) ([]byte, bool, error) {
	changed := false
	var ferr error
	out := personJSON.ReplaceAllFunc(val, func(m []byte) []byte {
		sub := personJSON.FindSubmatch(m)
		raw := model.ParseRawPersonID(string(sub[2]))
		norm, err := normStrict(raw)
		if err != nil {
			ferr = err
		}
		if err != nil || norm == raw {
			return m
		}
		changed = true
		return []byte(fmt.Sprintf(`"%s":%d`, sub[1], uint64(norm)))
	})
	if ferr != nil {
		return val, false, ferr
	}
	return out, changed, nil
}

type convertState struct {
	o      ConvertOptions
	status ConvertStatus
}

func (c *convertState) batch() int {
	if c.o.Batch <= 0 {
		return 1000
	}
	return c.o.Batch
}

// step reports progress and pauses between batches; ctx ends the run.
func (c *convertState) step(ctx context.Context) error {
	if c.o.Progress != nil {
		c.o.Progress(c.status)
	}
	if c.o.Pause > 0 {
		t := time.NewTimer(c.o.Pause)
		defer t.Stop()
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
	return ctx.Err()
}

// The phases of an engine, in order.
var enginePhases = []string{"votes", "posts", "comments", "history", "meta"}

const convertSchema = `CREATE TABLE IF NOT EXISTS bbs_convert_persons (
	phase TEXT PRIMARY KEY,
	last BLOB NOT NULL DEFAULT x'',
	done INTEGER NOT NULL DEFAULT 0
)`

func (e *Engine) convertProgress(phase string) (last []byte, done bool, err error) {
	if _, err := e.metaDB.Exec(convertSchema); err != nil {
		return nil, false, err
	}
	err = e.metaDB.QueryRow(`SELECT last, done FROM bbs_convert_persons WHERE phase = ?`, phase).Scan(&last, &done)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return last, done, err
}

func (e *Engine) saveConvertProgress(phase string, last []byte, done bool) error {
	e.metaWriteMu.Lock()
	defer e.metaWriteMu.Unlock()
	if last == nil {
		last = []byte{}
	}
	_, err := e.metaDB.Exec(`INSERT OR REPLACE INTO bbs_convert_persons (phase, last, done) VALUES (?, ?, ?)`,
		phase, last, done)
	return err
}

// convertEngine converts the databases of e; true when all are done.
func (e *Engine) convertEngine(ctx context.Context, c *convertState) (bool, error) {
	for _, phase := range enginePhases {
		last, done, err := e.convertProgress(phase)
		if err != nil {
			return false, err
		}
		if done {
			continue
		}
		c.status.Phase = phase
		switch phase {
		case "votes":
			err = e.convertVotes(ctx, c, last)
		case "posts":
			err = e.convertPebbleText(ctx, c, phase, e.postsDB, last, func(k []byte) bool {
				return len(k) == 9 && (k[0] == 'm' || k[0] == 'w') || len(k) == 13 && k[0] == 'x'
			})
		case "comments":
			err = e.convertPebbleText(ctx, c, phase, e.commentsDB, last, func(k []byte) bool {
				return len(k) == 13 && k[0] == 'c'
			})
		case "history":
			err = e.convertPebbleText(ctx, c, phase, e.historyDB, last, func(k []byte) bool {
				return len(k) == 14 && k[0] == 'p' || len(k) == 18 && k[0] == 'c'
			})
		case "meta":
			err = e.convertMeta(ctx, c, last)
		}
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

type rewrite struct{ key, old, new []byte }

// convertPebbleText rewrites the text records of db whose keys want takes,
// from after last on.
func (e *Engine) convertPebbleText(ctx context.Context, c *convertState, phase string, db *pebble.DB,
	last []byte, want func(k []byte) bool) error {
	for {
		var todo []rewrite
		var next []byte
		iter, err := db.NewIter(&pebble.IterOptions{LowerBound: last})
		if err != nil {
			return err
		}
		n := 0
		for ok := iter.First(); ok && n < c.batch(); ok = iter.Next() {
			k := iter.Key()
			if last != nil && bytes.Equal(k, last) {
				continue
			}
			n++
			next = append(next[:0], k...)
			if !want(k) {
				continue
			}
			c.status.Scanned++
			nv, changed, err := convertText(iter.Value())
			if err != nil {
				iter.Close()
				return err
			}
			if changed {
				todo = append(todo, rewrite{append([]byte(nil), k...), append([]byte(nil), iter.Value()...), nv})
			}
		}
		if err := iter.Close(); err != nil {
			return err
		}
		for _, w := range todo {
			// Skipped if a writer changed it meanwhile (it wrote person IDs).
			cur, closer, err := db.Get(w.key)
			if err != nil {
				continue
			}
			same := bytes.Equal(cur, w.old)
			closer.Close()
			if same {
				if err := db.Set(w.key, w.new, pebble.NoSync); err != nil {
					return err
				}
				c.status.Changed++
			}
		}
		// The rewrites are durable before the progress past them is.
		if err := e.Sync(); err != nil {
			return err
		}
		if n == 0 {
			return e.saveConvertProgress(phase, last, true)
		}
		last = append([]byte(nil), next...)
		if err := e.saveConvertProgress(phase, last, false); err != nil {
			return err
		}
		if err := c.step(ctx); err != nil {
			return err
		}
	}
}

// convertVotes moves the votes kept by the old form of a person to its
// person ID (key and value), under voteMu.
func (e *Engine) convertVotes(ctx context.Context, c *convertState, last []byte) error {
	for {
		n, next, err := e.convertVoteBatch(c, last)
		if err != nil {
			return err
		}
		if n == 0 {
			return e.saveConvertProgress("votes", last, true)
		}
		last = next
		if err := e.saveConvertProgress("votes", last, false); err != nil {
			return err
		}
		if err := c.step(ctx); err != nil {
			return err
		}
	}
}

func (e *Engine) convertVoteBatch(c *convertState, last []byte) (int, []byte, error) {
	e.voteMu.Lock()
	defer e.voteMu.Unlock()
	iter, err := e.votesDB.NewIter(&pebble.IterOptions{LowerBound: last})
	if err != nil {
		return 0, nil, err
	}
	type move struct {
		post         uint64
		oldKey, val  []byte
		newKey       []byte
		vote         model.VoteType
		person, norm model.PersonID
		name, ip     string
		at           int64
	}
	var moves []move
	var next []byte
	n := 0
	for ok := iter.First(); ok && n < c.batch(); ok = iter.Next() {
		k := iter.Key()
		if last != nil && bytes.Equal(k, last) {
			continue
		}
		n++
		next = append(next[:0], k...)
		post, person, _, err := model.DecodeVoteKey(k)
		if err != nil || !person.IsOld() {
			continue
		}
		c.status.Scanned++
		norm, err := normStrict(person)
		if err != nil {
			iter.Close()
			return 0, nil, err
		}
		if norm == person {
			continue
		}
		vote, _, name, at, ip, err := model.DecodeVoteValue(iter.Value())
		if err != nil {
			continue
		}
		moves = append(moves, move{post: post, oldKey: append([]byte(nil), k...),
			newKey: model.EncodeVoteKey(post, norm, name), vote: vote, person: person, norm: norm,
			name: name, ip: ip, at: at})
	}
	if err := iter.Close(); err != nil {
		return 0, nil, err
	}
	b := e.votesDB.NewBatch()
	defer b.Close()
	var dropped []move // voted again by person ID: that vote stands
	for _, m := range moves {
		if _, closer, err := e.votesDB.Get(m.newKey); err == nil {
			closer.Close()
			dropped = append(dropped, m)
		} else if err := b.Set(m.newKey, model.EncodeVoteValue(m.vote, m.norm, m.name, m.at, m.ip), nil); err != nil {
			return 0, nil, err
		}
		if err := b.Delete(m.oldKey, nil); err != nil {
			return 0, nil, err
		}
	}
	if err := b.Commit(pebble.Sync); err != nil {
		return 0, nil, err
	}
	c.status.Changed += int64(len(moves))
	e.dirtyMu.Lock()
	for _, m := range dropped {
		d, ok := e.dirtyDeltas[m.post]
		if !ok {
			d = &postDelta{}
			e.dirtyDeltas[m.post] = d
		}
		if m.vote == model.VoteUp {
			d.UpvotesDelta--
		} else if m.vote == model.VoteDown {
			d.DownvotesDelta--
		}
	}
	e.dirtyMu.Unlock()
	return n, append([]byte(nil), next...), nil
}

// metaColumns are the tables of meta.sqlite3 that keep persons, by rowid.
var metaColumns = []struct {
	table, key string
	cols       []string
	at         string // when the creator (first column) did it, for normStrictAt
}{
	{"posts", "id", []string{"creator_id", "mod_person_id"}, "created_at"},
	{"crossposts", "id", []string{"creator_id"}, "0"},
	{"bbs_crosspost_origins", "target_post_id", []string{"creator_id"}, "0"},
}

// convertMeta rewrites the persons of meta.sqlite3; last is the table
// index and the rowid reached.
func (e *Engine) convertMeta(ctx context.Context, c *convertState, last []byte) error {
	ti, row := 0, int64(0)
	if len(last) > 0 {
		fmt.Sscanf(string(last), "%d %d", &ti, &row)
	}
	for ; ti < len(metaColumns); ti, row = ti+1, 0 {
		t := metaColumns[ti]
		for {
			rows, err := e.metaDB.Query(fmt.Sprintf(`SELECT %s, %s, %s FROM %s WHERE %s > ? ORDER BY %s LIMIT ?`,
				t.key, strings.Join(t.cols, ", "), t.at, t.table, t.key, t.key), row, c.batch())
			if err != nil {
				return err
			}
			// A column of a row, set only if it still holds old (a writer
			// may change it meanwhile).
			type upd struct {
				id       int64
				col      int
				old, new int64
			}
			var todo []upd
			n := 0
			for rows.Next() {
				vals := make([]int64, len(t.cols))
				var at int64
				dest := []any{&row}
				for i := range vals {
					dest = append(dest, &vals[i])
				}
				if err := rows.Scan(append(dest, &at)...); err != nil {
					rows.Close()
					return err
				}
				n++
				c.status.Scanned++
				for i, v := range vals {
					p := model.PersonID(uint64(v))
					if i > 0 {
						at = 0
					}
					norm, err := normStrictAt(p, at)
					if err != nil {
						rows.Close()
						return err
					}
					if norm != p {
						todo = append(todo, upd{row, i, v, int64(norm)})
					}
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if len(todo) > 0 {
				e.metaWriteMu.Lock()
				tx, err := e.metaDB.Begin()
				if err == nil {
					for _, u := range todo {
						col := t.cols[u.col]
						q := fmt.Sprintf(`UPDATE %s SET %s = ? WHERE %s = ? AND %s = ?`, t.table, col, t.key, col)
						if _, err = tx.Exec(q, u.new, u.id, u.old); err != nil {
							break
						}
					}
					if err == nil {
						err = tx.Commit()
					} else {
						tx.Rollback()
					}
				}
				e.metaWriteMu.Unlock()
				if err != nil {
					return err
				}
				c.status.Changed += int64(len(todo))
			}
			if n == 0 {
				break
			}
			if err := e.saveConvertProgress("meta", []byte(fmt.Sprintf("%d %d", ti, row)), false); err != nil {
				return err
			}
			if err := c.step(ctx); err != nil {
				return err
			}
		}
	}
	return e.saveConvertProgress("meta", nil, true)
}

// convertRegistry converts what the registry keeps: the moderators and
// removals of communities, and the moderation store.
func (r *CommunityRegistry) convertRegistry(ctx context.Context, c *convertState) error {
	c.status.Engine, c.status.Phase = -1, "communities"
	if err := r.convertCommunities(c); err != nil {
		return err
	}
	if m := r.moderation; m != nil {
		c.status.Phase = "moderation"
		last, err := r.getMeta("convert:moderation")
		if err != nil {
			return err
		}
		if last != "done" {
			k, _ := hex.DecodeString(last)
			if err := m.convert(ctx, c, r, k); err != nil {
				return err
			}
		}
	}
	return nil
}

// convertCommunities converts the moderators and removals of communities,
// in one transaction under r.mu, as mirror updates replace moderator rows.
func (r *CommunityRegistry) convertCommunities(c *convertState) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Rows are told by key and old person: community_moderator has no key
	// of its own (its rowid may be reused).
	for _, t := range []struct{ table, key, col string }{
		{"community_moderator", "community_id", "person_id"},
		{"mod_remove_community", "id", "mod_person_id"},
	} {
		rows, err := tx.Query(fmt.Sprintf(`SELECT %s, %s FROM %s`, t.key, t.col, t.table))
		if err != nil {
			return err
		}
		type upd struct{ key, old, new int64 }
		var todo []upd
		for rows.Next() {
			var key, v int64
			if err := rows.Scan(&key, &v); err != nil {
				rows.Close()
				return err
			}
			c.status.Scanned++
			p := model.PersonID(uint64(v))
			norm, err := normStrict(p)
			if err != nil {
				rows.Close()
				return err
			}
			if norm != p {
				todo = append(todo, upd{key, v, int64(norm)})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, u := range todo {
			// A moderator listed by both forms keeps one row.
			res, err := tx.Exec(fmt.Sprintf(`UPDATE OR IGNORE %s SET %s = ? WHERE %s = ? AND %s = ?`,
				t.table, t.col, t.key, t.col), u.new, u.key, u.old)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				if _, err := tx.Exec(fmt.Sprintf(`DELETE FROM %s WHERE %s = ? AND %s = ?`,
					t.table, t.key, t.col), u.key, u.old); err != nil {
					return err
				}
			}
			c.status.Changed++
		}
	}
	return tx.Commit()
}

func (m *ModerationStore) convert(ctx context.Context, c *convertState, r *CommunityRegistry, last []byte) error {
	if len(last) == 0 {
		last = nil
	}
	for {
		n, next, err := m.convertBatch(c, last)
		if err != nil {
			return err
		}
		if n == 0 {
			return r.setMeta("convert:moderation", "done")
		}
		last = next
		if err := r.setMeta("convert:moderation", hex.EncodeToString(last)); err != nil {
			return err
		}
		if err := c.step(ctx); err != nil {
			return err
		}
	}
}

func (m *ModerationStore) convertBatch(c *convertState, last []byte) (int, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	iter, err := m.db.NewIter(&pebble.IterOptions{LowerBound: last})
	if err != nil {
		return 0, nil, err
	}
	b := m.db.NewBatch()
	defer b.Close()
	var next []byte
	n := 0
	for ok := iter.First(); ok && n < c.batch(); ok = iter.Next() {
		k := iter.Key()
		if last != nil && bytes.Equal(k, last) {
			continue
		}
		n++
		next = append(next[:0], k...)
		v := iter.Value()
		if len(v) == 0 || v[0] != '{' {
			continue
		}
		c.status.Scanned++
		nv, changed, err := convertJSON(v)
		if err != nil {
			iter.Close()
			return 0, nil, err
		}
		if changed {
			if err := b.Set(append([]byte(nil), k...), nv, nil); err != nil {
				iter.Close()
				return 0, nil, err
			}
			c.status.Changed++
		}
	}
	if err := iter.Close(); err != nil {
		return 0, nil, err
	}
	if err := b.Commit(pebble.Sync); err != nil {
		return 0, nil, err
	}
	return n, append([]byte(nil), next...), nil
}

// convertAll runs the engines then the registry, and marks the end.
func convertAll(ctx context.Context, o ConvertOptions, engines []*Engine, reg *CommunityRegistry) (ConvertStatus, error) {
	c := &convertState{o: o, status: ConvertStatus{Started: time.Now()}}
	if ok, err := reg.PersonsConverted(); err != nil || ok {
		c.status.Done = ok
		return c.status, err
	}
	if _, err := normStrict(0); err != nil {
		return c.status, err
	}
	for i, e := range engines {
		c.status.Engine = i
		if _, err := e.convertEngine(ctx, c); err != nil {
			return c.status, err
		}
	}
	if err := reg.convertRegistry(ctx, c); err != nil {
		return c.status, err
	}
	if err := reg.setMeta(metaPersons, personsConverted); err != nil {
		return c.status, err
	}
	model.SetPersonForms(nil)
	c.status.Done = true
	if o.Progress != nil {
		o.Progress(c.status)
	}
	return c.status, nil
}

// ConvertPersons converts the persons of the engine (and its registry).
func (e *Engine) ConvertPersons(ctx context.Context, o ConvertOptions) (ConvertStatus, error) {
	return convertAll(ctx, o, []*Engine{e}, e.reg)
}

// ConvertPersons converts the persons of every engine and the registry.
func (s *ShardedEngine) ConvertPersons(ctx context.Context, o ConvertOptions) (ConvertStatus, error) {
	return convertAll(ctx, o, s.engines, s.reg)
}
