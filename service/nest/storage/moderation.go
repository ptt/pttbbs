// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// The modlog and the reports of the communities, in moderation.pebble next
// to communities.db (the data dir of the first engine), opened and backed
// up with it. Both are global: their IDs are serials of the whole site, as
// Lemmy's, and moving or restoring a community leaves them alone. Both
// are only added to (but ResetModlog, when importing again), so a
// checkpoint (backup) hard-links what the last one had.
//
// modlog: Lemmy's modlog, which keeps a table per kind of action
// (mod_remove_post, mod_lock_post, ...). Deliberate deviation: one log,
// the kind in a field, as most PTT actions (board settings, polls,
// lotteries) have no Lemmy table and GetModlog lists them together anyway.
// Each record also keeps the texts mbbsd shows (Text for the public
// modlog, AuditText for the audit record), as the fields of many PTT
// actions have no column. Records are never changed or deleted, but by
// importing a board again (ResetModlog). The public modlog that moderators
// may edit is a file of the board, not this log.
//
// reports: Lemmy's post_report and comment_report (a comment by its post
// ID and floor), listed together newest first as Lemmy 1.0 does. What was
// reported never changes; whether it is resolved, by whom and when is kept
// apart, with the indexes of the open ones. Keys (IDs, times and floors big
// endian; names and files end with a NUL):
//
//	S                          the last modlog ID
//	L <community> <id>         a modlog record (JSON)
//	I <id>                     its community, for the whole site in order
//	X <community> <what>       imported from the files (modlog, reports)
//	N <type>                   the last report ID of the type
//	P <type> <id>              a report as made (JSON)
//	Q <type> <id>              its resolution (JSON), if ever resolved
//	C <community> <published> <type> <id>    the reports of a community
//	V <published> <type> <id>  those that violate the rules of the site
//	T <community> <file> <floor> <type> <id> those of a post or comment
//	R <community> <creator> <published> <type> <id>  by whom, for the limits
//	O <community> <type> <file> <floor> <creator>    an open one -> its ID
//	U <community> <type> <id>  an open one
//	W <type> <id>              an open one that violates the site rules
//	B <community> <person>     a ban from the community (JSON)
//	D <person> <community>     the same, by person
//	M <name>                   a conversion of the records done (its time)
//
// bans: Lemmy's community_person_ban (BanFromCommunity), a person muted in
// a board until a time; lifting or the end of it removes it, and the modlog
// keeps the history. The muted/b_<board> files in the homes are its cache,
// which mbbsd and bof read to check posting.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"

	"pttbbs/nest/model"
	"pttbbs/pebblecache"
)

// ModerationDBName is the database of the modlog and the reports.
const ModerationDBName = "moderation.pebble"

// Kinds of modlog records: Lemmy's tables where there is one, else bbs_*.
const (
	ModlogRemovePost       = "mod_remove_post"
	ModlogRemoveComment    = "mod_remove_comment"
	ModlogBanFromCommunity = "mod_ban_from_community"
	ModlogHidePost         = "bbs_mod_hide_post" // what PTT calls locking a post
	ModlogOther            = "bbs_other"
	ModlogEdit             = "bbs_edit_modlog" // the public modlog was edited
	ModlogLegacy           = "bbs_legacy"      // imported from modlog.audit
)

// ModlogEntry is a record of the modlog.
type ModlogEntry struct {
	ID              int64  `json:"id"`
	Kind            string `json:"kind"`
	Published       int64  `json:"published"`
	CommunityID     int64  `json:"community_id"`
	ModPersonID     uint64 `json:"mod_person_id,omitempty"` // the BBS account (model.PersonID)
	ModPersonName   string `json:"mod_person_name,omitempty"`
	ModRole         string `json:"bbs_mod_role,omitempty"` // shown instead (Lemmy's hide_modlog_mod_names)
	OtherPersonName string `json:"other_person_name,omitempty"`
	PostID          uint64 `json:"post_id,omitempty"`
	CommentID       uint64 `json:"comment_id,omitempty"`
	Undo            bool   `json:"bbs_undo,omitempty"` // restored, unlocked: Lemmy's removed/locked false
	Expires         int64  `json:"expires,omitempty"`  // of a ban (mod_ban_from_community)
	Reason          string `json:"reason,omitempty"`
	Action          string `json:"bbs_action,omitempty"`
	Text            string `json:"bbs_text,omitempty"` // the public record; "" for none
	AuditText       string `json:"bbs_audit_text,omitempty"`
	From            string `json:"bbs_from,omitempty"` // only for the audit record; never shown elsewhere
}

// Report types, as BOF_REPORT_*.
const (
	ReportPost    = 1
	ReportComment = 2
)

// Report is a row of post_report or comment_report.
type Report struct {
	Type                  int
	ID                    int64
	CommunityID           int64
	CreatorName           string
	CreatorID             uint64
	PostID                uint64
	CommentID             uint64
	PostFile              string
	Floor                 int
	OriginalPostName      string
	OriginalCommentText   string
	Size                  int64  // the version of the post reported
	Hash                  uint64 // (bof_post_version_t)
	Reason                string
	Resolved              bool
	ResolverName          string
	ViolatesInstanceRules bool // for the site's admins only
	Published             int64
	Updated               int64
	// The lines of the post marked (1-based, of its body then; 0 if none)
	// and what they said (Lemmy's original_post_body, only those lines).
	LineFrom, LineTo int
	OriginalPostBody string
}

var (
	ErrAlreadyReported = errors.New("bbs_already_reported")
	ErrRateLimited     = errors.New("rate_limit_error")
	ErrReportNotFound  = errors.New("couldnt_resolve_report")
	ErrAlreadyImported = errors.New("bbs_already_imported")
)

// ModerationStore is the modlog and the reports.
type ModerationStore struct {
	db *pebble.DB
	mu sync.Mutex // writes

	lastID int64 // of the modlog, under mu
}

// OpenModerationStore opens (or creates) moderation.pebble in dir.
func OpenModerationStore(dir string) (*ModerationStore, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	db, err := pebble.Open(filepath.Join(dir, ModerationDBName), zstdOptions(&pebble.Options{
		Cache:        pebblecache.New(8<<20, 4<<20),
		MemTableSize: 4 << 20,
		Logger:       quietLogger{},
	}))
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", ModerationDBName, err)
	}
	m := &ModerationStore{db: db}
	if v, err := m.get([]byte("S")); err != nil {
		db.Close()
		return nil, err
	} else if v != nil {
		m.lastID = int64(binary.BigEndian.Uint64(v))
	}
	if err := m.convertLockPost(); err != nil {
		db.Close()
		return nil, err
	}
	return m, nil
}

// ModlogKind is kind as stored: older clients may still ask for
// mod_lock_post, the kind of hiding a post before bbs_mod_hide_post.
func ModlogKind(kind string) string {
	if kind == "mod_lock_post" {
		return ModlogHidePost
	}
	return kind
}

// convertLockPost gives the records of kind mod_lock_post kind
// bbs_mod_hide_post, once (marked by M).
func (m *ModerationStore) convertLockPost() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mark := key('M', ModlogHidePost)
	if v, err := m.get(mark); err != nil || v != nil {
		return err
	}
	b := m.db.NewBatch()
	defer b.Close()
	n := 0
	var bad error
	err := m.each([]byte{'L'}, false, func(k, v []byte) bool {
		// As json.Marshal writes it; the rest is kept byte for byte.
		nv := bytes.Replace(v, []byte(`"kind":"mod_lock_post"`), []byte(`"kind":"`+ModlogHidePost+`"`), 1)
		if len(nv) == len(v) {
			return true
		}
		var e ModlogEntry
		if err := json.Unmarshal(nv, &e); err != nil || e.Kind != ModlogHidePost {
			bad = fmt.Errorf("convert modlog %q: %v", k, err)
			return false
		}
		b.Set(k, nv, nil)
		n++
		return true
	})
	if err == nil {
		err = bad
	}
	if err != nil {
		return err
	}
	b.Set(mark, []byte(fmt.Sprint(time.Now().Unix())), nil)
	if err := b.Commit(pebble.Sync); err != nil {
		return err
	}
	log.Printf("[nest.svc] %s: %d modlog records of mod_lock_post now %s", ModerationDBName, n, ModlogHidePost)
	return nil
}

// Close closes moderation.pebble.
func (m *ModerationStore) Close() error {
	return m.db.Close()
}

// Backup writes a checkpoint of moderation.pebble into dir, which
// hard-links its tables when dir is on the same disk.
func (m *ModerationStore) Backup(dir string) error {
	if err := m.db.Checkpoint(filepath.Join(dir, ModerationDBName), pebble.WithFlushedWAL()); err != nil {
		return fmt.Errorf("checkpoint %s: %w", ModerationDBName, err)
	}
	return nil
}

// get returns a copy of the value of key, or nil if there is none.
func (m *ModerationStore) get(key []byte) ([]byte, error) {
	v, closer, err := m.db.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer closer.Close()
	return append([]byte{}, v...), nil
}

// key joins the parts of a key: a prefix byte, then each part as bytes
// (string: with a NUL after it; int64, uint64, int: 8 big-endian bytes).
func key(prefix byte, parts ...any) []byte {
	k := []byte{prefix}
	for _, p := range parts {
		switch v := p.(type) {
		case string:
			k = append(append(k, v...), 0)
		case int64:
			k = binary.BigEndian.AppendUint64(k, uint64(v))
		case uint64:
			k = binary.BigEndian.AppendUint64(k, v)
		case int:
			k = binary.BigEndian.AppendUint64(k, uint64(v))
		default:
			panic(fmt.Sprintf("key: %T", p))
		}
	}
	return k
}

// upper is the first key after every key starting with prefix.
func upper(prefix []byte) []byte {
	u := append([]byte{}, prefix...)
	for i := len(u) - 1; i >= 0; i-- {
		if u[i] != 0xff {
			u[i]++
			return u[:i+1]
		}
	}
	return nil
}

// each calls fn for the keys starting with prefix, in order (or reversed),
// until fn returns false.
func (m *ModerationStore) each(prefix []byte, reverse bool, fn func(k, v []byte) bool) error {
	it, err := m.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: upper(prefix)})
	if err != nil {
		return err
	}
	defer it.Close()
	if reverse {
		for it.Last(); it.Valid() && fn(it.Key(), it.Value()); it.Prev() {
		}
	} else {
		for it.First(); it.Valid() && fn(it.Key(), it.Value()); it.Next() {
		}
	}
	return it.Error()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func modlogKey(communityID, id int64) []byte { return key('L', communityID, id) }

func modlogIndexKey(id int64) []byte { return key('I', id) }

// addModlog puts e into b with the next ID; under m.mu.
func (m *ModerationStore) addModlog(b *pebble.Batch, e *ModlogEntry) error {
	if e.Kind == "" {
		e.Kind = ModlogOther
	}
	if e.Published == 0 {
		e.Published = time.Now().Unix()
	}
	e.ID = m.lastID + 1
	v, err := json.Marshal(e)
	if err != nil {
		return err
	}
	b.Set(modlogKey(e.CommunityID, e.ID), v, nil)
	b.Set(modlogIndexKey(e.ID), key(0, e.CommunityID)[1:], nil)
	b.Set([]byte("S"), key(0, e.ID)[1:], nil)
	m.lastID = e.ID
	return nil
}

// AddModlog adds e (its ID set) and returns its ID.
func (m *ModerationStore) AddModlog(e *ModlogEntry) (int64, error) {
	if e.CommunityID <= 0 {
		return 0, fmt.Errorf("invalid community: %d", e.CommunityID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	last := m.lastID
	b := m.db.NewBatch()
	defer b.Close()
	if err := m.addModlog(b, e); err != nil {
		m.lastID = last
		return 0, err
	}
	if err := b.Commit(pebble.Sync); err != nil {
		m.lastID = last
		return 0, err
	}
	return e.ID, nil
}

// eachModlog calls fn for the records of community (all if 0) after
// afterID, oldest first, until fn returns false.
func (m *ModerationStore) eachModlog(communityID, afterID int64, fn func(*ModlogEntry) bool) error {
	if communityID <= 0 {
		it, err := m.db.NewIter(&pebble.IterOptions{LowerBound: modlogIndexKey(afterID + 1), UpperBound: []byte("J")})
		if err != nil {
			return err
		}
		defer it.Close()
		for it.First(); it.Valid(); it.Next() {
			id := int64(binary.BigEndian.Uint64(it.Key()[1:]))
			cid := int64(binary.BigEndian.Uint64(it.Value()))
			v, closer, err := m.db.Get(modlogKey(cid, id))
			if err != nil {
				return err
			}
			var e ModlogEntry
			err = json.Unmarshal(v, &e)
			closer.Close()
			if err != nil {
				return err
			}
			if !fn(&e) {
				break
			}
		}
		return it.Error()
	}
	it, err := m.db.NewIter(&pebble.IterOptions{
		LowerBound: modlogKey(communityID, afterID+1),
		UpperBound: modlogKey(communityID+1, 0),
	})
	if err != nil {
		return err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		var e ModlogEntry
		if err := json.Unmarshal(it.Value(), &e); err != nil {
			return err
		}
		if !fn(&e) {
			break
		}
	}
	return it.Error()
}

// ListModlog returns the records of community (all if 0) after afterID,
// oldest first, at most limit (all if limit <= 0).
func (m *ModerationStore) ListModlog(communityID, afterID int64, limit int) ([]ModlogEntry, error) {
	var out []ModlogEntry
	err := m.eachModlog(communityID, afterID, func(e *ModlogEntry) bool {
		out = append(out, *e)
		return limit <= 0 || len(out) < limit
	})
	return out, err
}

// ModlogQuery is what GetModlog lists, as Lemmy's GetModlog: zero values
// match all. BeforeID pages back (Lemmy 1.0 pages with a cursor).
type ModlogQuery struct {
	CommunityID     int64
	Kind            string
	ModPersonID     uint64
	OtherPersonName string
	PostID          uint64
	CommentID       uint64
	BeforeID        int64
	Limit           int
}

func (q *ModlogQuery) match(e *ModlogEntry) bool {
	return (q.Kind == "" || e.Kind == q.Kind) &&
		(q.ModPersonID == 0 || e.ModPersonID == q.ModPersonID) &&
		(q.OtherPersonName == "" || strings.EqualFold(e.OtherPersonName, q.OtherPersonName)) &&
		(q.PostID == 0 || e.PostID == q.PostID) &&
		(q.CommentID == 0 || e.CommentID == q.CommentID)
}

// GetModlog returns the records q asks for, newest first.
func (m *ModerationStore) GetModlog(q ModlogQuery) ([]ModlogEntry, error) {
	var out []ModlogEntry
	before := q.BeforeID
	if before <= 0 {
		before = 1<<63 - 1
	}
	add := func(e *ModlogEntry) bool {
		// Records not yet converted name the mod by the old form.
		e.ModPersonID = uint64(model.NormPerson(model.PersonID(e.ModPersonID)))
		if q.match(e) {
			out = append(out, *e)
		}
		return q.Limit <= 0 || len(out) < q.Limit
	}
	if q.CommunityID <= 0 {
		it, err := m.db.NewIter(&pebble.IterOptions{LowerBound: modlogIndexKey(1), UpperBound: modlogIndexKey(before)})
		if err != nil {
			return nil, err
		}
		defer it.Close()
		for it.Last(); it.Valid(); it.Prev() {
			id := int64(binary.BigEndian.Uint64(it.Key()[1:]))
			cid := int64(binary.BigEndian.Uint64(it.Value()))
			v, closer, err := m.db.Get(modlogKey(cid, id))
			if err != nil {
				return nil, err
			}
			var e ModlogEntry
			err = json.Unmarshal(v, &e)
			closer.Close()
			if err != nil {
				return nil, err
			}
			if !add(&e) {
				break
			}
		}
		return out, it.Error()
	}
	it, err := m.db.NewIter(&pebble.IterOptions{
		LowerBound: modlogKey(q.CommunityID, 1),
		UpperBound: modlogKey(q.CommunityID, before),
	})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	for it.Last(); it.Valid(); it.Prev() {
		var e ModlogEntry
		if err := json.Unmarshal(it.Value(), &e); err != nil {
			return nil, err
		}
		if !add(&e) {
			break
		}
	}
	return out, it.Error()
}

// LastHider returns who last hid post postID of community by the modlog
// ("" if it does not say or the post was shown again since).
func (m *ModerationStore) LastHider(communityID int64, postID uint64) (string, uint64, error) {
	var name string
	var id uint64
	err := m.each(key('L', communityID), true, func(_, v []byte) bool {
		var e ModlogEntry
		if json.Unmarshal(v, &e) != nil || e.PostID != postID ||
			e.Kind != ModlogHidePost {
			return true
		}
		if !e.Undo {
			name, id = e.ModPersonName, e.ModPersonID
		}
		return false
	})
	return name, id, err
}

// ModlogText returns the records of community as its modlog file shows
// them (the audit record if audit), oldest first, and how many.
func (m *ModerationStore) ModlogText(communityID int64, audit bool) (string, int, error) {
	var b strings.Builder
	n := 0
	err := m.eachModlog(communityID, 0, func(e *ModlogEntry) bool {
		s := e.Text
		if audit {
			s = e.AuditText
		}
		if s == "" {
			return true
		}
		b.WriteString(s)
		if !strings.HasSuffix(s, "\n") {
			b.WriteByte('\n')
		}
		n++
		return true
	})
	return b.String(), n, err
}

// The parts of a report that change when it is resolved.
type reportResolution struct {
	Resolved     bool   `json:"resolved"`
	ResolverName string `json:"resolver_name,omitempty"`
	Updated      int64  `json:"updated"`
}

// reportBody is a report as made (P).
type reportBody struct {
	CommunityID           int64  `json:"community_id"`
	CreatorName           string `json:"creator_name"`
	CreatorID             uint64 `json:"creator_id,omitempty"`
	PostID                uint64 `json:"post_id,omitempty"`
	CommentID             uint64 `json:"comment_id,omitempty"`
	PostFile              string `json:"bbs_post_file"`
	Floor                 int    `json:"bbs_floor,omitempty"`
	OriginalPostName      string `json:"original_post_name,omitempty"`
	OriginalCommentText   string `json:"original_comment_text,omitempty"`
	Size                  int64  `json:"bbs_size,omitempty"`
	Hash                  uint64 `json:"bbs_hash,omitempty"`
	Reason                string `json:"reason"`
	ViolatesInstanceRules bool   `json:"violates_instance_rules,omitempty"`
	Published             int64  `json:"published"`
	LineFrom              int    `json:"bbs_line_from,omitempty"`
	LineTo                int    `json:"bbs_line_to,omitempty"`
	OriginalPostBody      string `json:"original_post_body,omitempty"`
}

func validReportType(typ int) error {
	if typ != ReportPost && typ != ReportComment {
		return fmt.Errorf("invalid report type: %d", typ)
	}
	return nil
}

func lower(s string) string { return strings.ToLower(s) }

// The keys of the indexes of the open report r.
func openKeys(r *Report) [][]byte {
	k := [][]byte{
		key('O', r.CommunityID, r.Type, r.PostFile, r.Floor, lower(r.CreatorName)),
		key('U', r.CommunityID, r.Type, r.ID),
	}
	if r.ViolatesInstanceRules {
		k = append(k, key('W', r.Type, r.ID))
	}
	return k
}

// putReport puts report r (its ID set) and its indexes into b; under m.mu.
func (m *ModerationStore) putReport(b *pebble.Batch, r *Report) error {
	body, err := json.Marshal(reportBody{
		CommunityID: r.CommunityID, CreatorName: r.CreatorName, CreatorID: r.CreatorID,
		PostID: r.PostID, CommentID: r.CommentID, PostFile: r.PostFile, Floor: r.Floor,
		OriginalPostName: r.OriginalPostName, OriginalCommentText: r.OriginalCommentText,
		Size: r.Size, Hash: r.Hash, Reason: r.Reason,
		ViolatesInstanceRules: r.ViolatesInstanceRules, Published: r.Published,
		LineFrom: r.LineFrom, LineTo: r.LineTo, OriginalPostBody: r.OriginalPostBody,
	})
	if err != nil {
		return err
	}
	b.Set(key('P', r.Type, r.ID), body, nil)
	b.Set(key('C', r.CommunityID, r.Published, r.Type, r.ID), nil, nil)
	b.Set(key('T', r.CommunityID, r.PostFile, r.Floor, r.Type, r.ID), nil, nil)
	b.Set(key('R', r.CommunityID, lower(r.CreatorName), r.Published, r.Type, r.ID), nil, nil)
	if r.ViolatesInstanceRules {
		b.Set(key('V', r.Published, r.Type, r.ID), nil, nil)
	}
	if r.Resolved {
		res, err := json.Marshal(reportResolution{true, r.ResolverName, r.Updated})
		if err != nil {
			return err
		}
		b.Set(key('Q', r.Type, r.ID), res, nil)
	} else {
		for _, k := range openKeys(r) {
			b.Set(k, key(0, r.ID)[1:], nil)
		}
	}
	return nil
}

// CreateReport adds r (its ID and published set). A person has one open
// report per post or comment (ErrAlreadyReported), and at most rateMax
// reports in a community in rateWindow seconds (ErrRateLimited; no limit
// if rateMax <= 0).
func (m *ModerationStore) CreateReport(r *Report, rateMax int, rateWindow int64) error {
	if err := validReportType(r.Type); err != nil {
		return err
	}
	if r.CommunityID <= 0 || r.CreatorName == "" || r.PostFile == "" || r.Reason == "" ||
		(r.Type == ReportComment && r.Floor <= 0) {
		return fmt.Errorf("invalid_body_field")
	}
	if r.Type == ReportPost {
		r.Floor = 0
	}
	if r.Published == 0 {
		r.Published = time.Now().Unix()
	}
	r.Resolved, r.ResolverName, r.Updated = false, "", 0
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, err := m.get(openKeys(r)[0]); err != nil {
		return err
	} else if v != nil {
		return ErrAlreadyReported
	}
	if rateMax > 0 {
		n := 0
		prefix := key('R', r.CommunityID, lower(r.CreatorName))
		since := append(append([]byte{}, prefix...), key(0, max(r.Published-rateWindow+1, 0))[1:]...)
		err := m.each(prefix, true, func(k, _ []byte) bool {
			if bytes.Compare(k, since) < 0 {
				return false
			}
			n++
			return n < rateMax
		})
		if err != nil {
			return err
		}
		if n >= rateMax {
			return ErrRateLimited
		}
	}
	nk := key('N', r.Type)
	v, err := m.get(nk)
	if err != nil {
		return err
	}
	r.ID = 1
	if v != nil {
		r.ID = int64(binary.BigEndian.Uint64(v)) + 1
	}
	b := m.db.NewBatch()
	defer b.Close()
	b.Set(nk, key(0, r.ID)[1:], nil)
	if err := m.putReport(b, r); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

// GetReport returns the report typ / id.
func (m *ModerationStore) GetReport(typ int, id int64) (Report, error) {
	if err := validReportType(typ); err != nil {
		return Report{}, err
	}
	v, err := m.get(key('P', typ, id))
	if err != nil {
		return Report{}, err
	} else if v == nil {
		return Report{}, ErrReportNotFound
	}
	var b reportBody
	if err := json.Unmarshal(v, &b); err != nil {
		return Report{}, err
	}
	r := Report{
		Type: typ, ID: id, CommunityID: b.CommunityID, CreatorName: b.CreatorName,
		CreatorID: b.CreatorID, PostID: b.PostID, CommentID: b.CommentID, PostFile: b.PostFile,
		Floor: b.Floor, OriginalPostName: b.OriginalPostName,
		OriginalCommentText: b.OriginalCommentText, Size: b.Size, Hash: b.Hash, Reason: b.Reason,
		ViolatesInstanceRules: b.ViolatesInstanceRules, Published: b.Published,
		LineFrom: b.LineFrom, LineTo: b.LineTo, OriginalPostBody: b.OriginalPostBody,
	}
	if v, err = m.get(key('Q', typ, id)); err != nil {
		return Report{}, err
	} else if v != nil {
		var res reportResolution
		if err := json.Unmarshal(v, &res); err != nil {
			return Report{}, err
		}
		r.Resolved, r.ResolverName, r.Updated = res.Resolved, res.ResolverName, res.Updated
	}
	return r, nil
}

// setResolved resolves (or opens again) r into b, unless it is so already;
// under m.mu. Reports whether it changed.
func (m *ModerationStore) setResolved(b *pebble.Batch, r *Report, resolved bool, resolver string, now int64) (bool, error) {
	if r.Resolved == resolved {
		return false, nil
	}
	if !resolved {
		resolver = ""
	}
	r.Resolved, r.ResolverName, r.Updated = resolved, resolver, now
	v, err := json.Marshal(reportResolution{resolved, resolver, now})
	if err != nil {
		return false, err
	}
	b.Set(key('Q', r.Type, r.ID), v, nil)
	for _, k := range openKeys(r) {
		if resolved {
			b.Delete(k, nil)
		} else {
			b.Set(k, key(0, r.ID)[1:], nil)
		}
	}
	return true, nil
}

// ResolveReport resolves (or opens again) the report typ / id of community
// communityID, by resolver.
func (m *ModerationStore) ResolveReport(typ int, id, communityID int64, resolved bool, resolver string) (Report, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.GetReport(typ, id)
	if err != nil {
		return Report{}, err
	}
	if r.CommunityID != communityID {
		return Report{}, ErrReportNotFound
	}
	b := m.db.NewBatch()
	defer b.Close()
	if changed, err := m.setResolved(b, &r, resolved, resolver, time.Now().Unix()); err != nil {
		return Report{}, err
	} else if !changed {
		return r, nil
	}
	return r, b.Commit(pebble.Sync)
}

// ResolveItemReports resolves (or opens again) every report of a post of
// community communityID, by the file name of the post: those of the post
// and of all its comments if floor is 0, or of the comment at floor.
// Returns how many changed. Lemmy resolves the reports of what a moderator
// removes this way; PTT also lets moderators resolve those of an item at
// once.
func (m *ModerationStore) ResolveItemReports(communityID int64, postFile string, floor int, resolved bool, resolver string) (int, error) {
	prefix := key('T', communityID, postFile)
	if floor > 0 {
		prefix = key('T', communityID, postFile, floor)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	type ref struct {
		typ int
		id  int64
	}
	var refs []ref
	if err := m.each(prefix, false, func(k, _ []byte) bool {
		n := len(k)
		refs = append(refs, ref{int(binary.BigEndian.Uint64(k[n-16:])), int64(binary.BigEndian.Uint64(k[n-8:]))})
		return true
	}); err != nil {
		return 0, err
	}
	b := m.db.NewBatch()
	defer b.Close()
	now, n := time.Now().Unix(), 0
	for _, x := range refs {
		r, err := m.GetReport(x.typ, x.id)
		if err != nil {
			return 0, err
		}
		if changed, err := m.setResolved(b, &r, resolved, resolver, now); err != nil {
			return 0, err
		} else if changed {
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	return n, b.Commit(pebble.Sync)
}

// ListReports returns the reports of community communityID, but those that
// violate the rules of the site, or (if 0) those that do of all
// communities; newest first, skipping offset and at most limit (all if
// limit <= 0); and how many of them are unresolved. Deliberate deviation:
// the moderators of a community do not get the reports against the rules
// of the site, which are for its admins.
func (m *ModerationStore) ListReports(communityID int64, unresolvedOnly bool, offset, limit int) ([]Report, int, error) {
	listPrefix, openPrefix := key('V'), key('W')
	if communityID > 0 {
		listPrefix, openPrefix = key('C', communityID), key('U', communityID)
	}
	ref := func(k []byte) (int, int64) {
		n := len(k)
		return int(binary.BigEndian.Uint64(k[n-16:])), int64(binary.BigEndian.Uint64(k[n-8:]))
	}
	var ferr error
	// Whether a report of a community is one of the site's.
	site := func(typ int, id int64) bool {
		v, err := m.get(key('W', typ, id))
		if err != nil {
			ferr = err
		}
		return v != nil
	}
	unresolved := 0
	if err := m.each(openPrefix, false, func(k, _ []byte) bool {
		if communityID <= 0 || !site(ref(k)) {
			unresolved++
		}
		return ferr == nil
	}); err != nil {
		return nil, 0, err
	}
	var out []Report
	skip := max(offset, 0)
	err := m.each(listPrefix, true, func(k, _ []byte) bool {
		r, err := m.GetReport(ref(k))
		if err != nil {
			ferr = err
			return false
		}
		if (unresolvedOnly && r.Resolved) || (communityID > 0 && r.ViolatesInstanceRules) {
			return true
		}
		if skip > 0 {
			skip--
			return true
		}
		out = append(out, r)
		return limit <= 0 || len(out) < limit
	})
	if err == nil {
		err = ferr
	}
	return out, unresolved, err
}

// OpenReports counts the unresolved reports of a community; the site's are
// those that violate the rules of the site.
type OpenReports struct {
	CommunityID             int64
	Posts, Comments         int
	SitePosts, SiteComments int
}

// ListOpenReports returns every community that has unresolved reports.
func (m *ModerationStore) ListOpenReports() ([]OpenReports, error) {
	var out []OpenReports
	var ferr error
	err := m.each(key('U'), false, func(k, _ []byte) bool {
		if len(k) != 1+3*8 {
			return true
		}
		cid := int64(binary.BigEndian.Uint64(k[1:]))
		typ, id := int(binary.BigEndian.Uint64(k[9:])), int64(binary.BigEndian.Uint64(k[17:]))
		site, err := m.get(key('W', typ, id))
		if err != nil {
			ferr = err
			return false
		}
		if len(out) == 0 || out[len(out)-1].CommunityID != cid {
			out = append(out, OpenReports{CommunityID: cid})
		}
		o := &out[len(out)-1]
		switch {
		case typ == ReportPost && site != nil:
			o.SitePosts++
		case typ == ReportPost:
			o.Posts++
		case site != nil:
			o.SiteComments++
		default:
			o.Comments++
		}
		return true
	})
	if err == nil {
		err = ferr
	}
	return out, err
}

// Imported tells whether what (modlog, reports) of community was imported.
func (m *ModerationStore) Imported(communityID int64, what string) (bool, error) {
	v, err := m.get(key('X', communityID, what))
	return v != nil, err
}

// importOnce adds what put puts into a batch, with the mark that what of
// community was imported; ErrAlreadyImported if it was.
func (m *ModerationStore) importOnce(communityID int64, what string, n int, put func(*pebble.Batch) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mark := key('X', communityID, what)
	if v, err := m.get(mark); err != nil {
		return err
	} else if v != nil {
		return ErrAlreadyImported
	}
	last := m.lastID
	b := m.db.NewBatch()
	defer b.Close()
	if err := put(b); err != nil {
		m.lastID = last
		return err
	}
	b.Set(mark, []byte(fmt.Sprintf("%d %d", n, time.Now().Unix())), nil)
	if err := b.Commit(pebble.Sync); err != nil {
		m.lastID = last
		return err
	}
	return nil
}

// ImportModlog adds the records imported from the files of community, all
// at once and only once (ErrAlreadyImported).
func (m *ModerationStore) ImportModlog(communityID int64, entries []ModlogEntry) error {
	return m.importOnce(communityID, "modlog", len(entries), func(b *pebble.Batch) error {
		for i := range entries {
			entries[i].CommunityID = communityID
			if err := m.addModlog(b, &entries[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// ResetModlog replaces the records of community with entries (imported
// from its file again, oldest first) and those it has that entries lack
// (by their audit text; e.g. not written to the file), in the order of
// their times. A record it has keeps what it knew (kind, post, mod, texts)
// over what the file tells. fix (if not nil) is called on each first. They
// all get new IDs; the old ones are gone. Returns how many there are.
func (m *ModerationStore) ResetModlog(communityID int64, entries []ModlogEntry, fix func(*ModlogEntry)) (int, error) {
	if communityID <= 0 {
		return 0, fmt.Errorf("invalid community: %d", communityID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	norm := func(s string) string { return strings.TrimRight(strings.ReplaceAll(s, "\r", ""), "\n") }
	have := map[string][]ModlogEntry{}
	var old []ModlogEntry
	if err := m.eachModlog(communityID, 0, func(e *ModlogEntry) bool {
		old = append(old, *e)
		k := norm(e.AuditText)
		have[k] = append(have[k], *e)
		return true
	}); err != nil {
		return 0, err
	}
	used := map[int64]bool{}
	var out []ModlogEntry
	for _, e := range entries {
		k := norm(e.AuditText)
		if l := have[k]; len(l) > 0 {
			e, have[k] = l[0], l[1:]
			used[e.ID] = true
		}
		out = append(out, e)
	}
	// Those not in the file, among them by their times.
	for _, e := range old {
		if used[e.ID] {
			continue
		}
		i := sort.Search(len(out), func(i int) bool { return out[i].Published > e.Published })
		out = append(out[:i], append([]ModlogEntry{e}, out[i:]...)...)
	}
	last := m.lastID
	b := m.db.NewBatch()
	defer b.Close()
	for _, e := range old {
		b.Delete(modlogKey(communityID, e.ID), nil)
		b.Delete(modlogIndexKey(e.ID), nil)
	}
	for i := range out {
		out[i].CommunityID = communityID
		if fix != nil {
			fix(&out[i])
		}
		if err := m.addModlog(b, &out[i]); err != nil {
			m.lastID = last
			return 0, err
		}
	}
	b.Set(key('X', communityID, "modlog"), []byte(fmt.Sprintf("%d %d", len(out), time.Now().Unix())), nil)
	if err := b.Commit(pebble.Sync); err != nil {
		m.lastID = last
		return 0, err
	}
	return len(out), nil
}

// ImportReports adds the reports imported from the files of community, all
// at once and only once (ErrAlreadyImported). They keep their times and
// whether they were resolved, and get new IDs in that order.
func (m *ModerationStore) ImportReports(communityID int64, reports []Report) error {
	return m.importOnce(communityID, "reports", len(reports), func(b *pebble.Batch) error {
		last := map[int]int64{}
		for _, t := range []int{ReportPost, ReportComment} {
			if v, err := m.get(key('N', t)); err != nil {
				return err
			} else if v != nil {
				last[t] = int64(binary.BigEndian.Uint64(v))
			}
		}
		for i := range reports {
			r := &reports[i]
			if err := validReportType(r.Type); err != nil {
				return err
			}
			r.CommunityID = communityID
			if r.Type == ReportPost {
				r.Floor = 0
			}
			last[r.Type]++
			r.ID = last[r.Type]
			if err := m.putReport(b, r); err != nil {
				return err
			}
		}
		for t, id := range last {
			b.Set(key('N', t), key(0, id)[1:], nil)
		}
		return nil
	})
}

// ModerationStats counts the records, for verify and status.
type ModerationStats struct {
	Modlog, PostReports, CommentReports, Unresolved, Bans int
}

// Stats counts the records of the modlog and the reports.
func (m *ModerationStore) Stats() (ModerationStats, error) {
	var s ModerationStats
	count := func(prefix []byte, n *int) error {
		return m.each(prefix, false, func(_, _ []byte) bool { *n++; return true })
	}
	for _, c := range []struct {
		prefix []byte
		n      *int
	}{
		{key('I'), &s.Modlog},
		{key('P', ReportPost), &s.PostReports},
		{key('P', ReportComment), &s.CommentReports},
		{key('U'), &s.Unresolved},
		{key('B'), &s.Bans},
	} {
		if err := count(c.prefix, c.n); err != nil {
			return s, err
		}
	}
	return s, nil
}

// CommunityBan is a person muted in a community (Lemmy's
// community_person_ban), by the name of the person (a BBS userid).
type CommunityBan struct {
	CommunityID int64  `json:"community_id"`
	PersonName  string `json:"person_name"`
	PersonID    uint64 `json:"person_id,omitempty"` // the BBS account
	Published   int64  `json:"published"`
	Expires     int64  `json:"expires"`
	Reason      string `json:"reason,omitempty"`
	ModName     string `json:"bbs_mod_person_name,omitempty"`
}

func banKeys(communityID int64, person string) ([]byte, []byte) {
	return key('B', communityID, lower(person)), key('D', lower(person), communityID)
}

// BanFromCommunity bans b.PersonName from b.CommunityID until b.Expires
// (replacing a ban there was), or lifts the ban if !ban. Reports whether
// there was a ban before (in effect).
func (m *ModerationStore) BanFromCommunity(b CommunityBan, ban bool) (bool, error) {
	if b.CommunityID <= 0 || b.PersonName == "" || (ban && b.Expires <= 0) {
		return false, fmt.Errorf("invalid_body_field")
	}
	if b.Published == 0 {
		b.Published = time.Now().Unix()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old, err := m.getBan(b.CommunityID, b.PersonName)
	if err != nil {
		return false, err
	}
	had := old != nil && old.Expires > time.Now().Unix()
	bk, dk := banKeys(b.CommunityID, b.PersonName)
	batch := m.db.NewBatch()
	defer batch.Close()
	if ban {
		v, err := json.Marshal(b)
		if err != nil {
			return false, err
		}
		batch.Set(bk, v, nil)
		batch.Set(dk, nil, nil)
	} else {
		if old == nil {
			return false, nil
		}
		batch.Delete(bk, nil)
		batch.Delete(dk, nil)
	}
	return had, batch.Commit(pebble.Sync)
}

func (m *ModerationStore) getBan(communityID int64, person string) (*CommunityBan, error) {
	bk, _ := banKeys(communityID, person)
	v, err := m.get(bk)
	if err != nil || v == nil {
		return nil, err
	}
	var b CommunityBan
	if err := json.Unmarshal(v, &b); err != nil {
		return nil, err
	}
	return &b, nil
}

// GetCommunityBan returns the ban of person in community if it is in effect.
func (m *ModerationStore) GetCommunityBan(communityID int64, person string) (*CommunityBan, error) {
	b, err := m.getBan(communityID, person)
	if err != nil || b == nil || b.Expires <= time.Now().Unix() {
		return nil, err
	}
	return b, nil
}

// ListCommunityBans returns the bans in effect in community (all if 0), or
// of person if not "", by name.
func (m *ModerationStore) ListCommunityBans(communityID int64, person string) ([]CommunityBan, error) {
	now := time.Now().Unix()
	var out []CommunityBan
	var ferr error
	add := func(v []byte) bool {
		var b CommunityBan
		if err := json.Unmarshal(v, &b); err != nil {
			ferr = err
			return false
		}
		if b.Expires > now {
			out = append(out, b)
		}
		return true
	}
	var err error
	if person != "" {
		err = m.each(key('D', lower(person)), false, func(k, _ []byte) bool {
			cid := int64(binary.BigEndian.Uint64(k[len(k)-8:]))
			if communityID > 0 && cid != communityID {
				return true
			}
			b, err := m.getBan(cid, person)
			if err != nil {
				ferr = err
				return false
			}
			if b != nil && b.Expires > now {
				out = append(out, *b)
			}
			return true
		})
	} else {
		prefix := key('B')
		if communityID > 0 {
			prefix = key('B', communityID)
		}
		err = m.each(prefix, false, func(_, v []byte) bool { return add(v) })
	}
	if err == nil {
		err = ferr
	}
	return out, err
}

// ImportBans adds the bans imported from the homes, all at once and only
// once for the site (ErrAlreadyImported); those that ended are left out.
func (m *ModerationStore) ImportBans(bans []CommunityBan) error {
	now := time.Now().Unix()
	return m.importOnce(0, "bans", len(bans), func(b *pebble.Batch) error {
		for _, ban := range bans {
			if ban.CommunityID <= 0 || ban.PersonName == "" || ban.Expires <= now {
				continue
			}
			v, err := json.Marshal(ban)
			if err != nil {
				return err
			}
			bk, dk := banKeys(ban.CommunityID, ban.PersonName)
			b.Set(bk, v, nil)
			b.Set(dk, nil, nil)
		}
		return nil
	})
}
