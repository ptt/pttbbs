// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// The online conversion of old-format persons (firstlogin<<32|usernum) to
// person IDs (model.PersonOf) or 0 (account no longer exists, or legacy
// anonymous with firstlogin 0). Every record is rewritten in key order, a
// batch at a time, with progress in meta.sqlite3 (bbs_convert_persons) so
// stopping and resuming is safe. Records turned into 0 are logged to a gzip
// TSV file in the data dir before each batch commits so they can be restored.
// Any lookup failure or missing legacy_slots table stops immediately without
// writing 0.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/pebble"

	"bof/lib/flags"
	"bof/service/nest/model"
)

// ConvertOptions tune ConvertPersons.
type ConvertOptions struct {
	Batch      int           // records a batch (default 1000)
	Pause      time.Duration // between batches
	ZeroLogDir string        // where to write the gzip backup log (default engine 0 DataDir)
	// PersonHadName reports whether personID currently holds or previously held
	// userid name (used to repair non-anonymous SQLite creator_id=0 mismatches).
	PersonHadName func(personID uint32, name string) (bool, error)
	// Progress, if set, is called after each batch.
	Progress func(ConvertStatus)
}

// ConvertStatus tells how far ConvertPersons is.
type ConvertStatus struct {
	Engine  int
	Phase   string
	Scanned int64 // records looked at, this run
	Changed int64 // records rewritten, this run
	Zeroed  int64 // fields turned into 0, this run
	ZeroLog string
	Started time.Time
	Done    bool
}

const (
	metaPersons          = "persons"
	personsConverted     = "person_id"
	personsConvertedZero = "person_id_zero"
	metaModerationZero   = "convert:zero:moderation"
)

// PersonsConverted tells whether every record has passed the zeroing stage.
func (r *CommunityRegistry) PersonsConverted() (bool, error) {
	var v string
	err := r.db.QueryRow(`SELECT v FROM person_meta WHERE k = ?`, metaPersons).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return v == personsConvertedZero, err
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
var personHeaderNames = []string{"CreatorID", "EditorID", "ModPersonID"}

// normConvert resolves an old-format PersonID: PersonOf(id) if found in the
// loaded table, or 0 if confirmed absent or legacy anonymous (firstlogin 0).
// Returns an error if the table is not loaded or lookup fails.
func normConvert(p model.PersonID) (model.PersonID, error) {
	n, ok, err := model.NormPersonErr(p)
	if err != nil {
		return p, err
	}
	if !ok {
		return p, errNoPersonForms
	}
	if !p.IsOld() {
		return p, nil
	}
	if p.Firstlogin() == 0 {
		return 0, nil
	}
	if !n.IsOld() {
		return n, nil
	}
	return 0, nil
}

var errNoPersonForms = errors.New("persons cannot be converted without the table of legacy slots (db/person.db/legacy_slots)")

type zeroRecord struct {
	engine int
	source string
	id     string
	field  string
	oldID  uint64
	name   string
}

// zeroLogWriter writes zeroed records to a gzip TSV file before mutations.
type zeroLogWriter struct {
	dir  string
	path string
	f    *os.File
	gw   *gzip.Writer
}

func (z *zeroLogWriter) open() error {
	if z.f != nil {
		return nil
	}
	if z.dir == "" {
		return errors.New("zero log dir not set")
	}
	if err := os.MkdirAll(z.dir, 0755); err != nil {
		return err
	}
	stamp := time.Now().Format("20060102-150405")
	for seq := 0; ; seq++ {
		name := fmt.Sprintf("upgrade-persons-zero-%s.tsv.gz", stamp)
		if seq > 0 {
			name = fmt.Sprintf("upgrade-persons-zero-%s-%d.tsv.gz", stamp, seq)
		}
		p := filepath.Join(z.dir, name)
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		gw := gzip.NewWriter(f)
		if _, err := gw.Write([]byte("# engine\tsource\tid\tfield\told_id\tname\n")); err != nil {
			gw.Close()
			f.Close()
			return err
		}
		z.path, z.f, z.gw = p, f, gw
		return nil
	}
}

func sanitizeTSV(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, s)
}

func (z *zeroLogWriter) writeBatch(recs []zeroRecord) error {
	if len(recs) == 0 {
		return nil
	}
	if err := z.open(); err != nil {
		return err
	}
	for _, r := range recs {
		if _, err := fmt.Fprintf(z.gw, "%d\t%s\t%s\t%s\t%d\t%s\n",
			r.engine, r.source, r.id, r.field, r.oldID, sanitizeTSV(r.name)); err != nil {
			return err
		}
	}
	if err := z.gw.Flush(); err != nil {
		return err
	}
	return z.f.Sync()
}

func (z *zeroLogWriter) close() error {
	if z.f == nil {
		return nil
	}
	err1 := z.gw.Close()
	err2 := z.f.Close()
	z.gw, z.f = nil, nil
	if err1 != nil {
		return err1
	}
	return err2
}

// textHeaderName returns the shown name corresponding to personHeaders[hi].
func textHeaderName(lines [][]byte, hi int) string {
	var prefix []byte
	switch hi {
	case 0:
		prefix = []byte("CreatorName: ")
	case 1:
		prefix = []byte("EditorName: ")
	case 2:
		prefix = []byte("ModPersonName: ")
	}
	for _, line := range lines {
		if v, ok := bytes.CutPrefix(line, prefix); ok {
			return string(v)
		}
	}
	return ""
}

// sunsetAnonName matches upgrade/sunset_anonymous.py: empty -> "Anonymous.",
// valid BBS userid -> userid + ".", others unchanged.
func sunsetAnonName(name string) string {
	if name == "" {
		return "Anonymous."
	}
	if isValidUserID(name) {
		return name + "."
	}
	return name
}

// isAnonRaw reports whether raw should never be written to the reversible
// backup log (legacy anonymous with firstlogin 0).
func isAnonRaw(raw model.PersonID) bool {
	return raw.IsOld() && raw.Firstlogin() == 0
}

// convertText returns the text record val with the persons of its headers
// normalized, any non-anonymous fields turned into 0, and whether it changed.
func convertText(val []byte) ([]byte, bool, []zeroRecord, error) {
	out, changed, zrecs, _, err := convertTextWithSQL(val, false, "", nil)
	return out, changed, zrecs, err
}

// convertTextWithSQL normalizes person headers in val. When sqlZero is true
// (SQLite posts.creator_id == 0):
//   - Anonymous (0x80 flag or !isValidUserID(sqlName)): scrub CreatorID,
//     matching EditorID, 0x80 flag, and sync CreatorName without logging.
//   - Non-anonymous valid userid with a real person ID in Pebble: if
//     personHadName confirms the ID held sqlName, return repairSQLID to
//     restore SQLite; otherwise log to zeroed and set CreatorID to 0.
func convertTextWithSQL(val []byte, sqlZero bool, sqlName string,
	personHadName func(uint32, string) (bool, error)) ([]byte, bool, []zeroRecord, model.PersonID, error) {
	end := bytes.Index(val, []byte("\n\n"))
	if end < 0 {
		end = len(val)
	}
	lines := bytes.Split(val[:end], []byte("\n"))
	changed := false
	var zeroed []zeroRecord
	var repairSQLID model.PersonID

	var origCreatorRaw model.PersonID
	var origFilemode int
	for _, line := range lines {
		if v, ok := bytes.CutPrefix(line, []byte("CreatorID: ")); ok {
			origCreatorRaw = model.ParseRawPersonID(string(v))
		} else if v, ok := bytes.CutPrefix(line, []byte("Filemode: ")); ok {
			origFilemode, _ = strconv.Atoi(string(v))
		}
	}
	anonPost := sqlZero && (origFilemode&flags.PostBBSLegacyAnonymous != 0 || !isValidUserID(sqlName))

	// For non-anonymous valid-userid posts where SQLite is 0 but Pebble has a
	// person ID, check whether that account actually held sqlName.
	var validMismatchZero bool
	if sqlZero && !anonPost && origCreatorRaw != 0 {
		cand := origCreatorRaw
		if cand.IsOld() {
			var err error
			cand, err = normConvert(cand)
			if err != nil {
				return val, false, nil, 0, err
			}
		}
		if id, ok := cand.Person(); ok && id != 0 {
			confirmed := false
			if personHadName != nil {
				var err error
				confirmed, err = personHadName(id, sqlName)
				if err != nil {
					return val, false, nil, 0, err
				}
			}
			if confirmed {
				repairSQLID = cand
			} else {
				validMismatchZero = true
			}
		}
	}

	for i, line := range lines {
		if anonPost {
			if v, ok := bytes.CutPrefix(line, []byte("Filemode: ")); ok {
				if fm, err := strconv.Atoi(string(v)); err == nil && fm&flags.PostBBSLegacyAnonymous != 0 {
					lines[i] = strconv.AppendInt([]byte("Filemode: "), int64(fm&^flags.PostBBSLegacyAnonymous), 10)
					changed = true
				}
				continue
			}
			if sqlName != "" {
				if v, ok := bytes.CutPrefix(line, []byte("CreatorName: ")); ok {
					if string(v) != sqlName {
						lines[i] = append([]byte("CreatorName: "), sqlName...)
						changed = true
					}
					continue
				}
				if origCreatorRaw != 0 {
					if _, ok := bytes.CutPrefix(line, []byte("EditorName: ")); ok {
						for _, l2 := range lines {
							if ev, ok := bytes.CutPrefix(l2, []byte("EditorID: ")); ok && model.ParseRawPersonID(string(ev)) == origCreatorRaw {
								lines[i] = append([]byte("EditorName: "), sqlName...)
								changed = true
								break
							}
						}
						continue
					}
				}
			}
		}
		for hi, h := range personHeaders {
			if !bytes.HasPrefix(line, h) {
				continue
			}
			raw := model.ParseRawPersonID(string(line[len(h):]))
			var norm model.PersonID
			var err error
			switch {
			case anonPost && hi == 0:
				norm = 0
			case anonPost && hi == 1 && origCreatorRaw != 0 && raw == origCreatorRaw:
				norm = 0
			case validMismatchZero && hi == 0:
				norm = 0
			default:
				norm, err = normConvert(raw)
				if err != nil {
					return val, false, nil, 0, err
				}
			}
			if norm != raw {
				lines[i] = strconv.AppendUint(append([]byte(nil), h...), uint64(norm), 10)
				changed = true
				if norm == 0 && !isAnonRaw(raw) && !(anonPost && (hi == 0 || (hi == 1 && raw == origCreatorRaw))) {
					zeroed = append(zeroed, zeroRecord{
						field: personHeaderNames[hi],
						oldID: uint64(raw),
						name:  textHeaderName(lines, hi),
					})
				}
			}
			break
		}
	}
	if !changed {
		return val, false, nil, repairSQLID, nil
	}
	return append(bytes.Join(lines, []byte("\n")), val[end:]...), true, zeroed, repairSQLID, nil
}

// personJSON matches the person fields of the JSON records of the
// moderation store.
var personJSON = regexp.MustCompile(`"(mod_person_id|creator_id|person_id)":(\d+)`)

// convertJSON returns val with the persons of its fields normalized.
func convertJSON(val []byte) ([]byte, bool, []zeroRecord, error) {
	changed := false
	var ferr error
	var zeroed []zeroRecord
	out := personJSON.ReplaceAllFunc(val, func(m []byte) []byte {
		sub := personJSON.FindSubmatch(m)
		raw := model.ParseRawPersonID(string(sub[2]))
		norm, err := normConvert(raw)
		if err != nil {
			ferr = err
		}
		if err != nil || norm == raw {
			return m
		}
		changed = true
		if norm == 0 && !isAnonRaw(raw) {
			zeroed = append(zeroed, zeroRecord{
				field: string(sub[1]),
				oldID: uint64(raw),
			})
		}
		return []byte(fmt.Sprintf(`"%s":%d`, sub[1], uint64(norm)))
	})
	if ferr != nil {
		return val, false, nil, ferr
	}
	return out, changed, zeroed, nil
}

type nameCheckKey struct {
	id   uint32
	name string
}

type convertState struct {
	o         ConvertOptions
	status    ConvertStatus
	zlog      zeroLogWriter
	nameCache map[nameCheckKey]bool
}

func (c *convertState) personHadName(id uint32, name string) (bool, error) {
	if c.o.PersonHadName == nil {
		return false, nil
	}
	k := nameCheckKey{id: id, name: strings.ToLower(name)}
	if c.nameCache != nil {
		if ok, hit := c.nameCache[k]; hit {
			return ok, nil
		}
	}
	ok, err := c.o.PersonHadName(id, name)
	if err != nil {
		return false, err
	}
	if c.nameCache == nil {
		c.nameCache = make(map[nameCheckKey]bool)
	}
	c.nameCache[k] = ok
	return ok, nil
}

func (c *convertState) batch() int {
	if c.o.Batch <= 0 {
		return 1000
	}
	return c.o.Batch
}

func (c *convertState) recordZeroes(recs []zeroRecord) error {
	if len(recs) == 0 {
		return nil
	}
	if err := c.zlog.writeBatch(recs); err != nil {
		return err
	}
	c.status.Zeroed += int64(len(recs))
	c.status.ZeroLog = c.zlog.path
	return nil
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

// The phases of an engine, in order: meta runs first so Pebble posts and
// history can sync against SQLite's authoritative creator_id=0 / creator_name.
var enginePhases = []string{"zero:meta", "zero:votes", "zero:posts", "zero:comments", "zero:history"}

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

func pebbleTextSourceID(phase string, k []byte) (source, id string) {
	switch phase {
	case "zero:posts":
		switch k[0] {
		case 'm':
			return "post_text", strconv.FormatUint(binary.BigEndian.Uint64(k[1:9]), 10)
		case 'w':
			return "crosspost_origin_text", strconv.FormatUint(binary.BigEndian.Uint64(k[1:9]), 10)
		case 'x':
			return "crosspost_text", fmt.Sprintf("%d:%d", binary.BigEndian.Uint64(k[1:9]), binary.BigEndian.Uint32(k[9:13]))
		}
	case "zero:comments":
		return "comment_text", fmt.Sprintf("%d:%d", binary.BigEndian.Uint64(k[1:9]), binary.BigEndian.Uint32(k[9:13]))
	case "zero:history":
		if k[0] == 'p' {
			return "post_history", fmt.Sprintf("%d:%d", binary.BigEndian.Uint64(k[1:9]), binary.BigEndian.Uint32(k[9:13]))
		}
		return "comment_history", fmt.Sprintf("%d:%d:%d", binary.BigEndian.Uint64(k[1:9]), binary.BigEndian.Uint32(k[9:13]), binary.BigEndian.Uint32(k[13:17]))
	}
	return phase, hex.EncodeToString(k)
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
		case "zero:votes":
			err = e.convertVotes(ctx, c, last)
		case "zero:posts":
			err = e.convertPebbleText(ctx, c, phase, e.postsDB, last, []byte{'m'}, []byte{'y'},
				func(k []byte) []byte {
					if len(k) > 0 && k[0] > 'm' && k[0] < 'w' {
						return []byte{'w'}
					}
					return nil
				},
				func(k []byte) bool {
					return len(k) == 9 && (k[0] == 'm' || k[0] == 'w') || len(k) == 13 && k[0] == 'x'
				})
		case "zero:comments":
			err = e.convertPebbleText(ctx, c, phase, e.commentsDB, last, []byte{'c'}, []byte{'d'}, nil, func(k []byte) bool {
				return len(k) == 13 && k[0] == 'c'
			})
		case "zero:history":
			err = e.convertPebbleText(ctx, c, phase, e.historyDB, last, []byte{'c'}, []byte{'q'},
				func(k []byte) []byte {
					if len(k) > 0 && k[0] > 'c' && k[0] < 'p' {
						return []byte{'p'}
					}
					return nil
				},
				func(k []byte) bool {
					return len(k) == 14 && k[0] == 'p' || len(k) == 18 && k[0] == 'c'
				})
		case "zero:meta":
			err = e.convertMeta(ctx, c, last)
		}
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

type rewrite struct {
	key, old, new []byte
	zeroed        []zeroRecord
}

// zeroPostsInRange returns creator_name for posts in [minID, maxID] whose
// SQLite creator_id is 0 (authoritative for scrubbing Pebble and history).
func (e *Engine) zeroPostsInRange(minID, maxID uint64) (map[uint64]string, error) {
	rows, err := e.metaDB.Query(`SELECT id, creator_name FROM posts WHERE id >= ? AND id <= ? AND creator_id = 0`, minID, maxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint64]string{}
	for rows.Next() {
		var id uint64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// convertPebbleText rewrites the text records of db whose keys want takes,
// bounded by [lower, upper), from after last on; skipTo jumps over unwanted
// prefix ranges (e.g. post counts 'n' and post bodies 'p').
func (e *Engine) convertPebbleText(ctx context.Context, c *convertState, phase string, db *pebble.DB,
	last, lower, upper []byte, skipTo func(k []byte) []byte, want func(k []byte) bool) error {
	syncWithSQL := phase == "zero:posts" || phase == "zero:history"
	for {
		type item struct {
			key, val []byte
			postID   uint64
			checkSQL bool
		}
		var items []item
		var next []byte
		var minID, maxID uint64
		lb := last
		if len(lb) == 0 {
			lb = lower
		}
		if skipTo != nil {
			if jump := skipTo(lb); jump != nil {
				lb, last = jump, nil
			}
		}
		iter, err := db.NewIter(&pebble.IterOptions{LowerBound: lb, UpperBound: upper})
		if err != nil {
			return err
		}
		n := 0
		for ok := iter.First(); ok && n < c.batch(); {
			k := iter.Key()
			if skipTo != nil {
				if jump := skipTo(k); jump != nil {
					ok = iter.SeekGE(jump)
					continue
				}
			}
			if last != nil && bytes.Equal(k, last) {
				ok = iter.Next()
				continue
			}
			n++
			next = append(next[:0], k...)
			if want(k) {
				it := item{key: append([]byte(nil), k...), val: append([]byte(nil), iter.Value()...)}
				if syncWithSQL && ((phase == "zero:posts" && len(k) == 9 && k[0] == 'm') ||
					(phase == "zero:history" && len(k) == 14 && k[0] == 'p')) {
					it.postID = binary.BigEndian.Uint64(k[1:9])
					it.checkSQL = true
					if minID == 0 || it.postID < minID {
						minID = it.postID
					}
					if it.postID > maxID {
						maxID = it.postID
					}
				}
				items = append(items, it)
			}
			ok = iter.Next()
		}
		if err := iter.Close(); err != nil {
			return err
		}

		var zeroPosts map[uint64]string
		if maxID > 0 {
			zeroPosts, err = e.zeroPostsInRange(minID, maxID)
			if err != nil {
				return err
			}
		}

		type sqlRepair struct {
			postID uint64
			pid    model.PersonID
		}
		var todo []rewrite
		var repairs []sqlRepair
		for _, it := range items {
			c.status.Scanned++
			var sqlZero bool
			var sqlName string
			if it.checkSQL {
				sqlName, sqlZero = zeroPosts[it.postID]
			}
			nv, changed, zrecs, repairID, err := convertTextWithSQL(it.val, sqlZero, sqlName, c.personHadName)
			if err != nil {
				return err
			}
			if repairID != 0 && phase == "zero:posts" {
				repairs = append(repairs, sqlRepair{postID: it.postID, pid: repairID})
			}
			if changed {
				if len(zrecs) > 0 {
					src, id := pebbleTextSourceID(phase, it.key)
					for i := range zrecs {
						zrecs[i].engine, zrecs[i].source, zrecs[i].id = c.status.Engine, src, id
					}
				}
				todo = append(todo, rewrite{key: it.key, old: it.val, new: nv, zeroed: zrecs})
			}
		}
		var batchZero []zeroRecord
		for _, w := range todo {
			batchZero = append(batchZero, w.zeroed...)
		}
		if err := c.recordZeroes(batchZero); err != nil {
			return err
		}
		if len(repairs) > 0 {
			e.metaWriteMu.Lock()
			tx, err := e.metaDB.Begin()
			if err == nil {
				for _, r := range repairs {
					if _, err = tx.Exec(`UPDATE posts SET creator_id = ? WHERE id = ? AND creator_id = 0`, int64(r.pid), r.postID); err != nil {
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
			c.status.Changed += int64(len(repairs))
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
// person ID or 0 (keyed by name when 0), under voteMu.
func (e *Engine) convertVotes(ctx context.Context, c *convertState, last []byte) error {
	for {
		n, next, err := e.convertVoteBatch(c, last)
		if err != nil {
			return err
		}
		if n == 0 {
			return e.saveConvertProgress("zero:votes", last, true)
		}
		last = next
		if err := e.saveConvertProgress("zero:votes", last, false); err != nil {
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
	lb := last
	if len(lb) == 0 {
		lb = []byte{'v'}
	}
	iter, err := e.votesDB.NewIter(&pebble.IterOptions{LowerBound: lb, UpperBound: []byte{'w'}})
	if err != nil {
		return 0, nil, err
	}
	type move struct {
		post         uint64
		oldKey       []byte
		newKey       []byte
		vote         model.VoteType
		person, norm model.PersonID
		name, ip     string
		at           int64
	}
	var moves []move
	var batchZero []zeroRecord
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
		norm, err := normConvert(person)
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
		if norm == 0 && name == "" {
			continue // EncodeVoteKey with id 0 needs a non-empty name
		}
		if norm == 0 && !isAnonRaw(person) {
			batchZero = append(batchZero, zeroRecord{
				engine: c.status.Engine, source: "vote",
				id: strconv.FormatUint(post, 10), field: "person_id",
				oldID: uint64(person), name: name,
			})
		}
		moves = append(moves, move{post: post, oldKey: append([]byte(nil), k...),
			newKey: model.EncodeVoteKey(post, norm, name), vote: vote, person: person, norm: norm,
			name: name, ip: ip, at: at})
	}
	if err := iter.Close(); err != nil {
		return 0, nil, err
	}
	if err := c.recordZeroes(batchZero); err != nil {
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
	nameCols   []string
}{
	{"posts", "id", []string{"creator_id", "mod_person_id"}, []string{"creator_name", "mod_person_name"}},
	{"crossposts", "id", []string{"creator_id"}, []string{"creator_name"}},
	{"bbs_crosspost_origins", "target_post_id", []string{"creator_id"}, []string{"creator_name"}},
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
		isPosts := t.table == "posts"
		for {
			extraCols := ""
			if isPosts {
				extraCols = ", filemode"
			}
			rows, err := e.metaDB.Query(fmt.Sprintf(`SELECT %s, %s, %s%s FROM %s WHERE %s > ? ORDER BY %s LIMIT ?`,
				t.key, strings.Join(t.cols, ", "), strings.Join(t.nameCols, ", "), extraCols, t.table, t.key, t.key), row, c.batch())
			if err != nil {
				return err
			}
			type upd struct {
				id       int64
				col      int
				old, new int64
			}
			type anonUpd struct {
				id          int64
				newFilemode int
				newName     string
			}
			var todo []upd
			var anonTodo []anonUpd
			var batchZero []zeroRecord
			n := 0
			for rows.Next() {
				vals := make([]int64, len(t.cols))
				names := make([]string, len(t.nameCols))
				var filemode int
				dest := []any{&row}
				for i := range vals {
					dest = append(dest, &vals[i])
				}
				for i := range names {
					dest = append(dest, &names[i])
				}
				if isPosts {
					dest = append(dest, &filemode)
				}
				if err := rows.Scan(dest...); err != nil {
					rows.Close()
					return err
				}
				n++
				c.status.Scanned++
				hasAnonFlag := isPosts && filemode&flags.PostBBSLegacyAnonymous != 0
				if hasAnonFlag {
					// Scrub FILE_LEGACY_ANONYMOUS without logging the real author ID.
					anonTodo = append(anonTodo, anonUpd{
						id:          row,
						newFilemode: filemode &^ flags.PostBBSLegacyAnonymous,
						newName:     sunsetAnonName(names[0]),
					})
				}
				for i, v := range vals {
					if hasAnonFlag && i == 0 {
						continue
					}
					p := model.PersonID(uint64(v))
					norm, err := normConvert(p)
					if err != nil {
						rows.Close()
						return err
					}
					if norm != p {
						todo = append(todo, upd{row, i, v, int64(norm)})
						if norm == 0 && !isAnonRaw(p) {
							batchZero = append(batchZero, zeroRecord{
								engine: c.status.Engine, source: t.table,
								id: strconv.FormatInt(row, 10), field: t.cols[i],
								oldID: uint64(v), name: names[i],
							})
						}
					}
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if err := c.recordZeroes(batchZero); err != nil {
				return err
			}
			if len(todo) > 0 || len(anonTodo) > 0 {
				e.metaWriteMu.Lock()
				tx, err := e.metaDB.Begin()
				if err == nil {
					for _, a := range anonTodo {
						if _, err = tx.Exec(`UPDATE posts SET creator_id = 0, filemode = ?, creator_name = ? WHERE id = ?`,
							a.newFilemode, a.newName, a.id); err != nil {
							break
						}
					}
					if err == nil {
						for _, u := range todo {
							col := t.cols[u.col]
							q := fmt.Sprintf(`UPDATE %s SET %s = ? WHERE %s = ? AND %s = ?`, t.table, col, t.key, col)
							if _, err = tx.Exec(q, u.new, u.id, u.old); err != nil {
								break
							}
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
				c.status.Changed += int64(len(todo) + len(anonTodo))
			}
			if n == 0 {
				break
			}
			if err := e.saveConvertProgress("zero:meta", []byte(fmt.Sprintf("%d %d", ti, row)), false); err != nil {
				return err
			}
			if err := c.step(ctx); err != nil {
				return err
			}
		}
	}
	return e.saveConvertProgress("zero:meta", nil, true)
}

// convertRegistry converts what the registry keeps: the moderators and
// removals of communities, and the moderation store.
func (r *CommunityRegistry) convertRegistry(ctx context.Context, c *convertState) error {
	c.status.Engine, c.status.Phase = -1, "zero:communities"
	if err := r.convertCommunities(c); err != nil {
		return err
	}
	if m := r.moderation; m != nil {
		c.status.Phase = "zero:moderation"
		last, err := r.getMeta(metaModerationZero)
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
	for _, t := range []struct{ table, key, col, nameCol string }{
		{"community_moderator", "community_id", "person_id", "person_name"},
		{"mod_remove_community", "id", "mod_person_id", "''"},
	} {
		rows, err := tx.Query(fmt.Sprintf(`SELECT %s, %s, %s FROM %s`, t.key, t.col, t.nameCol, t.table))
		if err != nil {
			return err
		}
		type upd struct{ key, old, new int64 }
		var todo []upd
		var batchZero []zeroRecord
		for rows.Next() {
			var key, v int64
			var name string
			if err := rows.Scan(&key, &v, &name); err != nil {
				rows.Close()
				return err
			}
			c.status.Scanned++
			p := model.PersonID(uint64(v))
			norm, err := normConvert(p)
			if err != nil {
				rows.Close()
				return err
			}
			if norm != p {
				todo = append(todo, upd{key, v, int64(norm)})
				if norm == 0 && !isAnonRaw(p) {
					batchZero = append(batchZero, zeroRecord{
						engine: -1, source: t.table,
						id: strconv.FormatInt(key, 10), field: t.col,
						oldID: uint64(v), name: name,
					})
				}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if err := c.recordZeroes(batchZero); err != nil {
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
			return r.setMeta(metaModerationZero, "done")
		}
		last = next
		if err := r.setMeta(metaModerationZero, hex.EncodeToString(last)); err != nil {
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
	var batchZero []zeroRecord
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
		nv, changed, zrecs, err := convertJSON(v)
		if err != nil {
			iter.Close()
			return 0, nil, err
		}
		if changed {
			if len(zrecs) > 0 {
				kid := hex.EncodeToString(k)
				for i := range zrecs {
					zrecs[i].engine, zrecs[i].source, zrecs[i].id = -1, "moderation", kid
				}
				batchZero = append(batchZero, zrecs...)
			}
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
	if err := c.recordZeroes(batchZero); err != nil {
		return 0, nil, err
	}
	if err := b.Commit(pebble.Sync); err != nil {
		return 0, nil, err
	}
	return n, append([]byte(nil), next...), nil
}

// convertAll runs the engines then the registry, and marks the end.
func convertAll(ctx context.Context, o ConvertOptions, engines []*Engine, reg *CommunityRegistry) (ConvertStatus, error) {
	logDir := o.ZeroLogDir
	if logDir == "" && len(engines) > 0 {
		logDir = engines[0].cfg.DataDir
	}
	c := &convertState{
		o:      o,
		status: ConvertStatus{Started: time.Now()},
		zlog:   zeroLogWriter{dir: logDir},
	}
	defer c.zlog.close()

	if ok, err := reg.PersonsConverted(); err != nil || ok {
		c.status.Done = ok
		return c.status, err
	}
	if _, err := normConvert(0); err != nil {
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
	if err := c.zlog.close(); err != nil {
		return c.status, err
	}
	if err := reg.setMeta(metaPersons, personsConvertedZero); err != nil {
		return c.status, err
	}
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

// RestoreZeroedPersons reverses zeroed records from gzip TSV log file(s)
// written by ConvertPersons, restoring fields that are still 0.
func (e *Engine) RestoreZeroedPersons(ctx context.Context, paths []string) (int64, error) {
	return restoreZeroedAll(ctx, paths, []*Engine{e}, e.reg)
}

// RestoreZeroedPersons reverses zeroed records across all engines.
func (s *ShardedEngine) RestoreZeroedPersons(ctx context.Context, paths []string) (int64, error) {
	return restoreZeroedAll(ctx, paths, s.engines, s.reg)
}

func restoreZeroedAll(ctx context.Context, paths []string, engines []*Engine, reg *CommunityRegistry) (int64, error) {
	var total int64
	for _, p := range paths {
		n, err := restoreZeroedFile(ctx, p, engines, reg)
		total += n
		if err != nil {
			return total, err
		}
	}
	for _, e := range engines {
		e.metaWriteMu.Lock()
		_, _ = e.metaDB.Exec(`DELETE FROM bbs_convert_persons WHERE phase LIKE 'zero:%'`)
		e.metaWriteMu.Unlock()
		if err := e.Sync(); err != nil {
			return total, err
		}
	}
	_ = reg.setMeta(metaModerationZero, "")
	if err := reg.setMeta(metaPersons, personsConverted); err != nil {
		return total, err
	}
	return total, nil
}

func restoreZeroedFile(ctx context.Context, path string, engines []*Engine, reg *CommunityRegistry) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return 0, err
	}
	defer gr.Close()

	var restored int64
	sc := bufio.NewScanner(gr)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return restored, err
		}
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 6 {
			continue
		}
		engIdx, err := strconv.Atoi(parts[0])
		if err != nil {
			continue
		}
		oldID, err := strconv.ParseUint(parts[4], 10, 64)
		if err != nil || oldID == 0 {
			continue
		}
		rec := zeroRecord{engine: engIdx, source: parts[1], id: parts[2], field: parts[3], oldID: oldID, name: parts[5]}
		ok, err := restoreZeroRecord(rec, engines, reg)
		if err != nil {
			return restored, err
		}
		if ok {
			restored++
		}
	}
	return restored, sc.Err()
}

func restoreZeroRecord(r zeroRecord, engines []*Engine, reg *CommunityRegistry) (bool, error) {
	if r.engine == -1 {
		return restoreRegistryRecord(r, reg)
	}
	if r.engine < 0 || r.engine >= len(engines) {
		return false, fmt.Errorf("engine %d out of range", r.engine)
	}
	e := engines[r.engine]
	switch r.source {
	case "posts", "crossposts", "bbs_crosspost_origins":
		return e.restoreMetaZero(r)
	case "post_text":
		id, err := strconv.ParseUint(r.id, 10, 64)
		if err != nil {
			return false, err
		}
		return restorePebbleHeader(e.postsDB, model.EncodePostMetaKey(id), r.field, r.oldID)
	case "crosspost_origin_text":
		id, err := strconv.ParseUint(r.id, 10, 64)
		if err != nil {
			return false, err
		}
		return restorePebbleHeader(e.postsDB, model.EncodeCrosspostOriginKey(id), r.field, r.oldID)
	case "crosspost_text":
		a, b, ok := splitColon2(r.id)
		if !ok {
			return false, nil
		}
		return restorePebbleHeader(e.postsDB, model.EncodeCrosspostKey(a, uint32(b)), r.field, r.oldID)
	case "comment_text":
		a, b, ok := splitColon2(r.id)
		if !ok {
			return false, nil
		}
		return restorePebbleHeader(e.commentsDB, model.EncodeCommentKey(a, uint32(b)), r.field, r.oldID)
	case "post_history":
		a, b, ok := splitColon2(r.id)
		if !ok {
			return false, nil
		}
		return restorePebbleHeader(e.historyDB, model.EncodePostHistoryKey(a, uint32(b)), r.field, r.oldID)
	case "comment_history":
		parts := strings.Split(r.id, ":")
		if len(parts) != 3 {
			return false, nil
		}
		p, err1 := strconv.ParseUint(parts[0], 10, 64)
		s, err2 := strconv.ParseUint(parts[1], 10, 32)
		rev, err3 := strconv.ParseUint(parts[2], 10, 32)
		if err1 != nil || err2 != nil || err3 != nil {
			return false, nil
		}
		return restorePebbleHeader(e.historyDB, model.EncodeCommentHistoryKey(p, uint32(s), uint32(rev)), r.field, r.oldID)
	case "vote":
		postID, err := strconv.ParseUint(r.id, 10, 64)
		if err != nil || r.name == "" {
			return false, err
		}
		return e.restoreVoteZero(postID, r.name, model.PersonID(r.oldID))
	}
	return false, nil
}

func splitColon2(s string) (uint64, uint64, bool) {
	a, b, ok := strings.Cut(s, ":")
	if !ok {
		return 0, 0, false
	}
	v1, err1 := strconv.ParseUint(a, 10, 64)
	v2, err2 := strconv.ParseUint(b, 10, 64)
	return v1, v2, err1 == nil && err2 == nil
}

func (e *Engine) restoreMetaZero(r zeroRecord) (bool, error) {
	keyCol := "id"
	if r.source == "bbs_crosspost_origins" {
		keyCol = "target_post_id"
	}
	switch r.field {
	case "creator_id", "mod_person_id":
	default:
		return false, fmt.Errorf("invalid column %q", r.field)
	}
	id, err := strconv.ParseInt(r.id, 10, 64)
	if err != nil {
		return false, err
	}
	e.metaWriteMu.Lock()
	defer e.metaWriteMu.Unlock()
	res, err := e.metaDB.Exec(fmt.Sprintf(`UPDATE %s SET %s = ? WHERE %s = ? AND %s = 0`,
		r.source, r.field, keyCol, r.field), int64(r.oldID), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func restorePebbleHeader(db *pebble.DB, key []byte, field string, oldID uint64) (bool, error) {
	val, closer, err := db.Get(key)
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	raw := append([]byte(nil), val...)
	closer.Close()

	end := bytes.Index(raw, []byte("\n\n"))
	if end < 0 {
		end = len(raw)
	}
	want := []byte(field + ": 0")
	repl := []byte(fmt.Sprintf("%s: %d", field, oldID))
	lines := bytes.Split(raw[:end], []byte("\n"))
	changed := false
	for i, line := range lines {
		if bytes.Equal(line, want) {
			lines[i] = repl
			changed = true
			break
		}
	}
	if !changed {
		return false, nil
	}
	out := append(bytes.Join(lines, []byte("\n")), raw[end:]...)
	return true, db.Set(key, out, pebble.NoSync)
}

func (e *Engine) restoreVoteZero(postID uint64, name string, oldID model.PersonID) (bool, error) {
	e.voteMu.Lock()
	defer e.voteMu.Unlock()
	zeroKey := model.EncodeVoteKey(postID, 0, name)
	val, closer, err := e.votesDB.Get(zeroKey)
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	vote, _, vname, at, ip, decErr := model.DecodeVoteValue(val)
	closer.Close()
	if decErr != nil {
		return false, decErr
	}
	b := e.votesDB.NewBatch()
	defer b.Close()
	oldKey := model.EncodeVoteKey(postID, oldID, vname)
	if err := b.Set(oldKey, model.EncodeVoteValue(vote, oldID, vname, at, ip), nil); err != nil {
		return false, err
	}
	if err := b.Delete(zeroKey, nil); err != nil {
		return false, err
	}
	return true, b.Commit(pebble.Sync)
}

func restoreRegistryRecord(r zeroRecord, reg *CommunityRegistry) (bool, error) {
	switch r.source {
	case "community_moderator":
		cid, err := strconv.ParseInt(r.id, 10, 64)
		if err != nil {
			return false, err
		}
		reg.mu.Lock()
		defer reg.mu.Unlock()
		res, err := reg.db.Exec(`UPDATE OR IGNORE community_moderator SET person_id = ? WHERE community_id = ? AND person_id = 0`,
			int64(r.oldID), cid)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return true, nil
		}
		_, err = reg.db.Exec(`INSERT OR IGNORE INTO community_moderator (community_id, person_id, person_name, published) VALUES (?, ?, ?, 0)`,
			cid, int64(r.oldID), r.name)
		return err == nil, err
	case "mod_remove_community":
		id, err := strconv.ParseInt(r.id, 10, 64)
		if err != nil {
			return false, err
		}
		reg.mu.Lock()
		defer reg.mu.Unlock()
		res, err := reg.db.Exec(`UPDATE mod_remove_community SET mod_person_id = ? WHERE id = ? AND mod_person_id = 0`,
			int64(r.oldID), id)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	case "moderation":
		if reg.moderation == nil {
			return false, nil
		}
		key, err := hex.DecodeString(r.id)
		if err != nil {
			return false, err
		}
		m := reg.moderation
		m.mu.Lock()
		defer m.mu.Unlock()
		val, closer, err := m.db.Get(key)
		if err != nil {
			if errors.Is(err, pebble.ErrNotFound) {
				return false, nil
			}
			return false, err
		}
		raw := append([]byte(nil), val...)
		closer.Close()
		want := []byte(fmt.Sprintf(`"%s":0`, r.field))
		repl := []byte(fmt.Sprintf(`"%s":%d`, r.field, r.oldID))
		if !bytes.Contains(raw, want) {
			return false, nil
		}
		out := bytes.Replace(raw, want, repl, 1)
		return true, m.db.Set(key, out, pebble.Sync)
	}
	return false, nil
}
