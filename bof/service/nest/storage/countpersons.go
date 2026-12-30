// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"github.com/cockroachdb/pebble"

	"bof/lib/flags"
	"bof/service/nest/model"
)

// PersonCountRow is the read-only breakdown of person ID formats for one
// store and field, ignoring the conversion done flag.
type PersonCountRow struct {
	Store     string `json:"store"`
	Field     string `json:"field"`
	OldWithFL int64  `json:"old_with_fl"`
	OldAnon   int64  `json:"old_anon"`
	Zero      int64  `json:"zero"`
	PersonID  int64  `json:"person_id"`
}

// PersonCountProgress reports online scanning progress for CountPersons.
type PersonCountProgress struct {
	Engine  int
	Phase   string
	Scanned int64
}

func (r *PersonCountRow) add(p model.PersonID) {
	switch {
	case p == 0:
		r.Zero++
	case p.IsOld():
		if p.Firstlogin() == 0 {
			r.OldAnon++
		} else {
			r.OldWithFL++
		}
	default:
		r.PersonID++
	}
}

const (
	countProgressStep = 100000
	countSQLChunk     = 10000
)

// CountPersons scans every store and field read-only, reporting actual
// counts of old-format, 0, personTag IDs, FILE_LEGACY_ANONYMOUS posts with
// author IDs, and Pebble/SQLite creator_id mismatches regardless of person_meta.
func (e *Engine) CountPersons(ctx context.Context, progress func(PersonCountProgress)) ([]PersonCountRow, error) {
	return countPersonsAll(ctx, []*Engine{e}, e.reg, progress)
}

// CountPersons scans every engine and registry read-only.
func (s *ShardedEngine) CountPersons(ctx context.Context, progress func(PersonCountProgress)) ([]PersonCountRow, error) {
	return countPersonsAll(ctx, s.engines, s.reg, progress)
}

func countPersonsAll(ctx context.Context, engines []*Engine, reg *CommunityRegistry, progress func(PersonCountProgress)) ([]PersonCountRow, error) {
	rows := map[string]*PersonCountRow{}
	var order []string
	rowOf := func(store, field string) *PersonCountRow {
		k := store + "." + field
		r, ok := rows[k]
		if !ok {
			r = &PersonCountRow{Store: store, Field: field}
			rows[k] = r
			order = append(order, k)
		}
		return r
	}
	report := func(eng int, phase string, scanned int64) {
		if progress != nil {
			progress(PersonCountProgress{Engine: eng, Phase: phase, Scanned: scanned})
		}
	}

	for ei, e := range engines {
		// SQLite meta tables in chunks by primary key.
		for _, t := range metaColumns {
			isPosts := t.table == "posts"
			extraCols := ""
			if isPosts {
				extraCols = ", filemode"
			}
			var lastID, scanned int64
			for {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				q := fmt.Sprintf(`SELECT %s, %s%s FROM %s WHERE %s > ? ORDER BY %s LIMIT ?`,
					t.key, strings.Join(t.cols, ", "), extraCols, t.table, t.key, t.key)
				rs, err := e.metaDB.Query(q, lastID, countProgressStep)
				if err != nil {
					return nil, err
				}
				n := 0
				for rs.Next() {
					vals := make([]int64, len(t.cols))
					var fm int
					dest := []any{&lastID}
					for i := range vals {
						dest = append(dest, &vals[i])
					}
					if isPosts {
						dest = append(dest, &fm)
					}
					if err := rs.Scan(dest...); err != nil {
						rs.Close()
						return nil, err
					}
					n++
					scanned++
					for i, v := range vals {
						rowOf("meta:"+t.table, t.cols[i]).add(model.PersonID(uint64(v)))
					}
					if isPosts && fm&flags.PostBBSLegacyAnonymous != 0 {
						rowOf("meta:posts", "file_anonymous").add(model.PersonID(uint64(vals[0])))
					}
				}
				rs.Close()
				if err := rs.Err(); err != nil {
					return nil, err
				}
				report(ei, "meta:"+t.table, scanned)
				if n < countProgressStep {
					break
				}
			}
		}

		// Pebble text stores (bounded to relevant prefixes, skipping bodies and secondary indexes).
		if err := countPebblePostsOrHistory(ctx, ei, "posts.pebble", e.postsDB, e, 'm',
			[][2][]byte{{{'m'}, {'n'}}, {{'w'}, {'y'}}},
			func(k []byte) bool {
				return len(k) == 9 && (k[0] == 'm' || k[0] == 'w') || len(k) == 13 && k[0] == 'x'
			}, rowOf, report); err != nil {
			return nil, err
		}
		if err := countPebbleText(ctx, ei, "comments.pebble", e.commentsDB, []byte{'c'}, []byte{'d'}, func(k []byte) bool {
			return len(k) == 13 && k[0] == 'c'
		}, rowOf, report); err != nil {
			return nil, err
		}
		if err := countPebblePostsOrHistory(ctx, ei, "history.pebble", e.historyDB, e, 'p',
			[][2][]byte{{{'c'}, {'d'}}, {{'p'}, {'q'}}},
			func(k []byte) bool {
				return len(k) == 14 && k[0] == 'p' || len(k) == 18 && k[0] == 'c'
			}, rowOf, report); err != nil {
			return nil, err
		}

		// Pebble votes.
		if err := countPebbleVotes(ctx, ei, e.votesDB, rowOf, report); err != nil {
			return nil, err
		}
	}

	// Registry tables.
	for _, t := range []struct{ table, col string }{
		{"community_moderator", "person_id"},
		{"mod_remove_community", "mod_person_id"},
	} {
		rs, err := reg.db.Query(fmt.Sprintf(`SELECT %s FROM %s`, t.col, t.table))
		if err != nil {
			return nil, err
		}
		var scanned int64
		for rs.Next() {
			var v int64
			if err := rs.Scan(&v); err != nil {
				rs.Close()
				return nil, err
			}
			scanned++
			rowOf("registry:"+t.table, t.col).add(model.PersonID(uint64(v)))
		}
		rs.Close()
		if err := rs.Err(); err != nil {
			return nil, err
		}
		report(-1, "registry:"+t.table, scanned)
	}

	// Moderation Pebble store.
	if m := reg.moderation; m != nil {
		iter, err := m.db.NewIter(nil)
		if err != nil {
			return nil, err
		}
		var scanned int64
		for iter.First(); iter.Valid(); iter.Next() {
			if err := ctx.Err(); err != nil {
				iter.Close()
				return nil, err
			}
			v := iter.Value()
			if len(v) == 0 || v[0] != '{' {
				continue
			}
			scanned++
			for _, sub := range personJSON.FindAllSubmatch(v, -1) {
				raw := model.ParseRawPersonID(string(sub[2]))
				rowOf("moderation.pebble", string(sub[1])).add(raw)
			}
			if scanned%countProgressStep == 0 {
				report(-1, "moderation.pebble", scanned)
			}
		}
		if err := iter.Close(); err != nil {
			return nil, err
		}
		report(-1, "moderation.pebble", scanned)
	}

	out := make([]PersonCountRow, 0, len(order))
	for _, k := range order {
		out = append(out, *rows[k])
	}
	return out, nil
}

// countPebblePostsOrHistory counts person fields in posts.pebble or
// history.pebble and compares post-keyed records against SQLite creator_id.
func countPebblePostsOrHistory(ctx context.Context, eng int, name string, db *pebble.DB, e *Engine,
	postPrefix byte, ranges [][2][]byte, want func([]byte) bool, rowOf func(string, string) *PersonCountRow,
	report func(int, string, int64)) error {
	type checkItem struct {
		postID      uint64
		creatorID   model.PersonID
		hasAnonFlag bool
	}
	var chunk []checkItem
	flushChunk := func() error {
		if len(chunk) == 0 {
			return nil
		}
		minID, maxID := chunk[0].postID, chunk[0].postID
		for _, it := range chunk[1:] {
			if it.postID < minID {
				minID = it.postID
			}
			if it.postID > maxID {
				maxID = it.postID
			}
		}
		rs, err := e.metaDB.Query(`SELECT id, creator_id, creator_name FROM posts WHERE id >= ? AND id <= ?`, minID, maxID)
		if err != nil {
			return err
		}
		type sqlInfo struct {
			cid  model.PersonID
			name string
		}
		sqlIDs := make(map[uint64]sqlInfo, len(chunk))
		for rs.Next() {
			var id uint64
			var cid int64
			var cname string
			if err := rs.Scan(&id, &cid, &cname); err != nil {
				rs.Close()
				return err
			}
			sqlIDs[id] = sqlInfo{cid: model.PersonID(uint64(cid)), name: cname}
		}
		rs.Close()
		if err := rs.Err(); err != nil {
			return err
		}
		for _, it := range chunk {
			info, ok := sqlIDs[it.postID]
			if !ok || info.cid == it.creatorID {
				continue
			}
			if info.cid == 0 && it.creatorID != 0 {
				if !it.hasAnonFlag && isValidUserID(info.name) {
					rowOf(name, "valid_id_mismatch").add(it.creatorID)
				} else {
					rowOf(name, "anon_mismatch").add(it.creatorID)
				}
			} else {
				rowOf(name, "creator_mismatch").add(it.creatorID)
			}
		}
		chunk = chunk[:0]
		return nil
	}

	var scanned int64
	for _, r := range ranges {
		iter, err := db.NewIter(&pebble.IterOptions{LowerBound: r[0], UpperBound: r[1]})
		if err != nil {
			return err
		}
		for iter.First(); iter.Valid(); iter.Next() {
			if err := ctx.Err(); err != nil {
				iter.Close()
				return err
			}
			k := iter.Key()
			if !want(k) {
				continue
			}
			scanned++
			val := iter.Value()
			end := bytes.Index(val, []byte("\n\n"))
			if end < 0 {
				end = len(val)
			}
			var creatorRaw model.PersonID
			var hasAnonFlag bool
			for _, line := range bytes.Split(val[:end], []byte("\n")) {
				if postPrefix == 'm' {
					if v, ok := bytes.CutPrefix(line, []byte("Filemode: ")); ok {
						if fm, err := strconv.Atoi(string(v)); err == nil && fm&flags.PostBBSLegacyAnonymous != 0 {
							hasAnonFlag = true
						}
						continue
					}
				}
				for hi, h := range personHeaders {
					if v, ok := bytes.CutPrefix(line, h); ok {
						raw := model.ParseRawPersonID(string(v))
						rowOf(name, personHeaderNames[hi]).add(raw)
						if hi == 0 {
							creatorRaw = raw
						}
						break
					}
				}
			}
			if hasAnonFlag {
				rowOf(name, "file_anonymous").add(creatorRaw)
			}
			if k[0] == postPrefix && len(k) >= 9 {
				chunk = append(chunk, checkItem{postID: binary.BigEndian.Uint64(k[1:9]), creatorID: creatorRaw, hasAnonFlag: hasAnonFlag})
				if len(chunk) >= countSQLChunk {
					if err := flushChunk(); err != nil {
						iter.Close()
						return err
					}
				}
			}
			if scanned%countProgressStep == 0 {
				report(eng, name, scanned)
			}
		}
		if err := iter.Close(); err != nil {
			return err
		}
	}
	if err := flushChunk(); err != nil {
		return err
	}
	report(eng, name, scanned)
	return nil
}

func countPebbleText(ctx context.Context, eng int, name string, db *pebble.DB, lower, upper []byte, want func([]byte) bool,
	rowOf func(string, string) *PersonCountRow, report func(int, string, int64)) error {
	iter, err := db.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: upper})
	if err != nil {
		return err
	}
	var scanned int64
	for iter.First(); iter.Valid(); iter.Next() {
		if err := ctx.Err(); err != nil {
			iter.Close()
			return err
		}
		if !want(iter.Key()) {
			continue
		}
		scanned++
		val := iter.Value()
		end := bytes.Index(val, []byte("\n\n"))
		if end < 0 {
			end = len(val)
		}
		for _, line := range bytes.Split(val[:end], []byte("\n")) {
			for hi, h := range personHeaders {
				if v, ok := bytes.CutPrefix(line, h); ok {
					rowOf(name, personHeaderNames[hi]).add(model.ParseRawPersonID(string(v)))
					break
				}
			}
		}
		if scanned%countProgressStep == 0 {
			report(eng, name, scanned)
		}
	}
	if err := iter.Close(); err != nil {
		return err
	}
	report(eng, name, scanned)
	return nil
}

func countPebbleVotes(ctx context.Context, eng int, db *pebble.DB,
	rowOf func(string, string) *PersonCountRow, report func(int, string, int64)) error {
	iter, err := db.NewIter(&pebble.IterOptions{LowerBound: []byte{'v'}, UpperBound: []byte{'w'}})
	if err != nil {
		return err
	}
	var scanned int64
	for iter.First(); iter.Valid(); iter.Next() {
		if err := ctx.Err(); err != nil {
			iter.Close()
			return err
		}
		_, person, _, err := model.DecodeVoteKey(iter.Key())
		if err != nil {
			continue
		}
		scanned++
		rowOf("votes.pebble", "person_id").add(person)
		if scanned%countProgressStep == 0 {
			report(eng, "votes.pebble", scanned)
		}
	}
	if err := iter.Close(); err != nil {
		return err
	}
	report(eng, "votes.pebble", scanned)
	return nil
}
