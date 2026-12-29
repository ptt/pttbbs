// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Dump flattens engine data dirs (a backup, or engines nest.svc is not
// using) into JSON Lines for jq and scripts: one "post" line per post, and
// with the options its "comment" and "vote" lines right after it. It opens
// everything read only, like VerifyDataDir, and streams in post ID order.
//
// Names follow Lemmy (post, comment, post_like) where it has them; the rest
// has a bbs_ prefix. Text is written as stored (UTF-8); text that is not
// valid UTF-8 is marked with bbs_invalid_utf8, as JSON cannot carry it.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cockroachdb/pebble"

	"bof/service/nest/model"
)

// DumpOptions are the options of Dump.
type DumpOptions struct {
	Dirs          []string // engine data dirs, see ExpandVerifyDirs
	CommunitiesDB string   // may be "": every post then has community ""
	// Communities limits the dump to these names or #IDs (all if empty).
	Communities []string
	Comments    bool
	Votes       bool
	Body        bool
	IP          bool // IPs of comments, votes and site signatures; left out by default
	// Stop, if set, ends the dump early with ErrDumpStopped when it
	// returns true, so that the DBs are still closed (and LOCK removed).
	Stop func() bool
}

// ErrDumpStopped is returned by Dump when DumpOptions.Stop said so.
var ErrDumpStopped = errors.New("dump stopped")

// DumpStats counts what Dump wrote.
type DumpStats struct {
	Posts, Comments, Votes int
	UnknownCommunity       int // posts whose community is not in communities.db
}

// DumpPost is a "post" line.
type DumpPost struct {
	Type          string                 `json:"type"`
	Community     string                 `json:"community"`
	CommunityID   int64                  `json:"community_id"`
	ID            uint64                 `json:"id"`
	PostFile      string                 `json:"bbs_post_file"`
	AID           string                 `json:"bbs_aid,omitempty"`
	ParentID      uint64                 `json:"bbs_parent_id,omitempty"`
	CreatorID     model.PersonID         `json:"creator_id"`
	CreatorName   string                 `json:"bbs_creator_name"`
	Title         string                 `json:"name"`
	Published     string                 `json:"published"`
	Updated       string                 `json:"updated,omitempty"`
	Deleted       bool                   `json:"deleted"`
	Removed       bool                   `json:"removed"`
	DeletedAt     string                 `json:"bbs_deleted_at,omitempty"`
	ModPersonID   model.PersonID         `json:"mod_person_id,omitempty"`
	ModPersonName string                 `json:"bbs_mod_person_name,omitempty"`
	Reason        string                 `json:"reason,omitempty"`
	Hidden        bool                   `json:"locked"` // PTT's lock: hidden
	Filemode      int                    `json:"bbs_filemode"`
	Money         int                    `json:"bbs_money,omitempty"`
	BodyFormat    model.BodyFormat       `json:"bbs_body_format,omitempty"`
	Score         int                    `json:"score"`
	Upvotes       int                    `json:"upvotes"`
	Downvotes     int                    `json:"downvotes"`
	NumComments   int                    `json:"comments"`
	Crossposts    int                    `json:"bbs_crossposts,omitempty"`
	Origin        *model.CrosspostOrigin `json:"bbs_crosspost_origin,omitempty"`
	// The site signature, with -ip (it has IPs); bbs_site_sig_apart is
	// false while it is still in the body.
	SiteSig      string  `json:"bbs_site_sig,omitempty"`
	SiteSigApart bool    `json:"bbs_site_sig_apart"`
	BodyLength   int     `json:"bbs_body_length"`
	NoBody       bool    `json:"bbs_no_body,omitempty"`
	Body         *string `json:"body,omitempty"`
	InvalidUTF8  bool    `json:"bbs_invalid_utf8,omitempty"`
	Dir          string  `json:"bbs_dir"`
}

// DumpComment is a "comment" line.
type DumpComment struct {
	Type          string         `json:"type"`
	CommunityID   int64          `json:"community_id"`
	PostID        uint64         `json:"post_id"`
	ID            uint64         `json:"id"`
	Floor         uint32         `json:"bbs_floor"`
	CreatorID     model.PersonID `json:"creator_id"`
	CreatorName   string         `json:"bbs_creator_name"`
	Content       string         `json:"content"`
	Published     string         `json:"published"`
	Updated       string         `json:"updated,omitempty"`
	Deleted       bool           `json:"deleted"`
	Removed       bool           `json:"removed"`
	DeletedAt     string         `json:"bbs_deleted_at,omitempty"`
	ModPersonID   model.PersonID `json:"mod_person_id,omitempty"`
	ModPersonName string         `json:"bbs_mod_person_name,omitempty"`
	Reason        string         `json:"reason,omitempty"`
	LegacyType    uint8          `json:"bbs_legacy_type"`
	IP            string         `json:"bbs_ip,omitempty"`
	InvalidUTF8   bool           `json:"bbs_invalid_utf8,omitempty"`
	Error         string         `json:"bbs_error,omitempty"`
}

// DumpVote is a "vote" line (Lemmy's post_like).
type DumpVote struct {
	Type        string         `json:"type"`
	CommunityID int64          `json:"community_id"`
	PostID      uint64         `json:"post_id"`
	PersonID    model.PersonID `json:"person_id"`
	PersonName  string         `json:"bbs_person_name"`
	Score       int            `json:"score"`
	Published   string         `json:"published"`
	IP          string         `json:"bbs_ip,omitempty"`
	InvalidUTF8 bool           `json:"bbs_invalid_utf8,omitempty"`
	Error       string         `json:"bbs_error,omitempty"`
}

// dumpTime formats a Unix time as Lemmy does; 0 stays visible as 1970.
func dumpTime(t int64) string {
	return time.Unix(t, 0).UTC().Format(time.RFC3339)
}

func dumpTimeOpt(t int64) string {
	if t == 0 {
		return ""
	}
	return dumpTime(t)
}

func invalidUTF8(ss ...string) bool {
	for _, s := range ss {
		if !utf8.ValidString(s) {
			return true
		}
	}
	return false
}

// dumpFilter resolves DumpOptions.Communities to community IDs (nil: all).
func dumpFilter(all []BackupCommunity, args []string) (map[int64]bool, error) {
	if len(args) == 0 {
		return nil, nil
	}
	ids := map[int64]bool{}
	for _, a := range args {
		if s, ok := strings.CutPrefix(a, "#"); ok {
			id, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("bad community ID %q", a)
			}
			ids[id] = true
			continue
		}
		found := false
		// Every community of the name, taken down ones too (names are reused).
		for _, c := range all {
			if strings.EqualFold(c.Name, a) {
				ids[c.ID], found = true, true
			}
		}
		if !found {
			return nil, fmt.Errorf("%s: %w (use #ID for one not in communities.db)", a, ErrCommunityNotFound)
		}
	}
	return ids, nil
}

// Dump writes the JSON lines of opts.Dirs to w.
func Dump(w io.Writer, opts DumpOptions) (*DumpStats, error) {
	if len(opts.Dirs) == 0 {
		return nil, fmt.Errorf("dump: no data dirs")
	}
	names := map[int64]string{}
	var all []BackupCommunity
	if opts.CommunitiesDB != "" {
		var err error
		if all, err = ListBackupCommunities(opts.CommunitiesDB); err != nil {
			return nil, err
		}
		for _, c := range all {
			names[c.ID] = c.Name
		}
	}
	filter, err := dumpFilter(all, opts.Communities)
	if err != nil {
		return nil, err
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	st := &DumpStats{}
	for _, d := range opts.Dirs {
		if err := dumpDir(d, enc, names, filter, opts, st); err != nil {
			return st, fmt.Errorf("%s: %w", d, err)
		}
	}
	return st, nil
}

// postCommunityID reads the community ID of a metadata record without
// decoding all of it (see forCommunityPosts).
func postCommunityID(v []byte) int64 {
	if bytes.HasPrefix(v, []byte("Encoding: ")) {
		if i := bytes.IndexByte(v, '\n'); i >= 0 {
			v = v[i+1:]
		}
	}
	if rest, ok := bytes.CutPrefix(v, []byte("CommunityID: ")); ok {
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			if id, err := strconv.ParseInt(string(rest[:i]), 10, 64); err == nil {
				return id
			}
		}
	}
	id, _ := strconv.ParseInt(model.DecodeRFC822PostMeta(v)["CommunityID"], 10, 64)
	return id
}

// openDumpDBs opens the Pebble DBs of dir read only.
func openDumpDBs(dir string, names ...string) ([]*pebble.DB, func(), error) {
	var dbs []*pebble.DB
	var closers []func()
	closeAll := func() {
		for _, c := range closers {
			c()
		}
	}
	for _, n := range names {
		db, c, err := openReadOnlyPebble(filepath.Join(dir, n))
		if err != nil {
			closeAll()
			return nil, nil, fmt.Errorf("open %s: %w", n, err)
		}
		dbs = append(dbs, db)
		closers = append(closers, c)
	}
	return dbs, closeAll, nil
}

func dumpDir(dir string, enc *json.Encoder, names map[int64]string, filter map[int64]bool, opts DumpOptions, st *DumpStats) error {
	dbNames := []string{"posts.pebble"}
	if opts.Comments {
		dbNames = append(dbNames, "comments.pebble")
	}
	if opts.Votes {
		dbNames = append(dbNames, "votes.pebble")
	}
	dbs, closeDBs, err := openDumpDBs(dir, dbNames...)
	if err != nil {
		return err
	}
	defer closeDBs()
	postsDB := dbs[0]

	// One iterator per record kind; posts come in ID order, so each only
	// seeks forward.
	newIter := func(db *pebble.DB, prefix byte) (*pebble.Iterator, error) {
		return db.NewIter(&pebble.IterOptions{LowerBound: []byte{prefix}, UpperBound: []byte{prefix + 1}})
	}
	var iters []*pebble.Iterator
	defer func() {
		for _, it := range iters {
			it.Close()
		}
	}()
	open := func(db *pebble.DB, prefix byte) *pebble.Iterator {
		if err != nil || db == nil {
			return nil
		}
		var it *pebble.Iterator
		if it, err = newIter(db, prefix); err == nil {
			iters = append(iters, it)
		}
		return it
	}
	var commentsDB, votesDB *pebble.DB
	if opts.Comments {
		commentsDB = dbs[1]
	}
	if opts.Votes {
		votesDB = dbs[len(dbs)-1]
	}
	posts := open(postsDB, 'm')
	bodies := open(postsDB, 'p')
	counts := open(postsDB, 'n')
	crossposts := open(postsDB, 'x')
	origins := open(postsDB, 'w')
	comments := open(commentsDB, 'c')
	votes := open(votesDB, 'v')
	if err != nil {
		return err
	}

	for posts.First(); posts.Valid(); posts.Next() {
		id, err := model.DecodePostIDKey(posts.Key())
		if err != nil {
			continue
		}
		if opts.Stop != nil && opts.Stop() {
			return ErrDumpStopped
		}
		if filter != nil && !filter[postCommunityID(posts.Value())] {
			continue
		}
		p := postFromMeta(id, model.DecodeRFC822PostMeta(posts.Value()))
		name, known := names[p.CommunityID]
		if !known {
			st.UnknownCommunity++
		}
		line := &DumpPost{Type: "post", Community: name, CommunityID: p.CommunityID, ID: id,
			PostFile: p.PostFile, ParentID: p.ParentID, CreatorID: p.CreatorID, CreatorName: p.CreatorName,
			Title: p.Title, Deleted: p.Deleted, Removed: p.Removed, DeletedAt: dumpTimeOpt(p.DeletedAt),
			ModPersonID: p.ModPersonID, ModPersonName: p.ModPersonName, Reason: p.Reason,
			Hidden: p.Hidden, Filemode: p.Filemode, Money: p.Money, BodyFormat: p.BodyFormat, Dir: dir}
		line.AID, _ = model.PostFileToAID(p.PostFile)
		line.SiteSigApart = p.BBSSiteSig != ""
		if opts.IP {
			line.SiteSig = p.BBSSiteSig
		}

		key := model.EncodePostKey(id)
		if bodies.SeekGE(key) && bytes.Equal(bodies.Key(), key) {
			body := bodies.Value()
			if p.Hidden { // even text an older lock kept
				body = []byte(model.HiddenPostText(string(body)))
			}
			line.BodyLength = len(body)
			line.InvalidUTF8 = !utf8.Valid(body)
			if opts.Body {
				s := string(body)
				line.Body = &s
			}
		} else {
			line.NoBody = true
		}
		if key = model.EncodePostCountsKey(id); counts.SeekGE(key) && bytes.Equal(counts.Key(), key) {
			if c, err := model.DecodePostCounts(counts.Value()); err == nil {
				line.Upvotes, line.Downvotes, line.NumComments = c.Upvotes, c.Downvotes, c.NumComments
				p.Modified = max(p.Modified, c.Modified)
			}
		}
		line.Score = line.Upvotes - line.Downvotes
		line.Published = dumpTime(p.CreatedAt)
		if p.Modified != p.CreatedAt {
			line.Updated = dumpTime(p.Modified)
		}
		prefix := model.EncodeCrosspostPrefix(id)
		for ok := crossposts.SeekGE(prefix); ok && bytes.HasPrefix(crossposts.Key(), prefix); ok = crossposts.Next() {
			line.Crossposts++
		}
		if key = model.EncodeCrosspostOriginKey(id); origins.SeekGE(key) && bytes.Equal(origins.Key(), key) {
			line.Origin, _ = model.DecodeRFC822CrosspostOrigin(origins.Value())
		}
		line.InvalidUTF8 = line.InvalidUTF8 || invalidUTF8(p.Title, p.CreatorName, p.PostFile, p.Reason, p.ModPersonName)
		if err := enc.Encode(line); err != nil {
			return err
		}
		st.Posts++

		if comments != nil {
			if err := dumpComments(enc, comments, p.CommunityID, id, opts.IP, st); err != nil {
				return err
			}
		}
		if votes != nil {
			if err := dumpVotes(enc, votes, p.CommunityID, id, opts.IP, st); err != nil {
				return err
			}
		}
	}
	return errors.Join(posts.Error(), bodies.Error(), counts.Error(), crossposts.Error(), origins.Error())
}

func dumpComments(enc *json.Encoder, it *pebble.Iterator, cid int64, id uint64, withIP bool, st *DumpStats) error {
	prefix := model.EncodeCommentPrefix(id)
	for ok := it.SeekGE(prefix); ok && bytes.HasPrefix(it.Key(), prefix); ok = it.Next() {
		line := &DumpComment{Type: "comment", CommunityID: cid, PostID: id}
		_, seq, err := model.DecodeCommentKey(it.Key())
		if err != nil {
			line.Error = err.Error()
		} else if c, err := model.DecodeRFC822Comment(id, seq, it.Value()); err != nil {
			line.ID, line.Floor, line.Error = model.MakeCommentID(id, seq), seq, err.Error()
		} else {
			line.ID, line.Floor = model.MakeCommentID(id, seq), seq
			line.CreatorID, line.CreatorName, line.Content = c.CreatorID, c.CreatorName, c.Content
			line.Published, line.Updated = dumpTime(c.CreatedAt), dumpTimeOpt(c.ModifiedAt)
			line.Deleted, line.Removed, line.DeletedAt = c.Deleted, c.Removed, dumpTimeOpt(c.DeletedAt)
			line.ModPersonID, line.ModPersonName, line.Reason = c.ModPersonID, c.ModPersonName, c.Reason
			line.LegacyType = c.LegacyType
			if withIP {
				line.IP = c.IP
			}
			line.InvalidUTF8 = invalidUTF8(c.CreatorName, c.Content, c.Reason, c.ModPersonName)
		}
		if err := enc.Encode(line); err != nil {
			return err
		}
		st.Comments++
	}
	return it.Error()
}

func dumpVotes(enc *json.Encoder, it *pebble.Iterator, cid int64, id uint64, withIP bool, st *DumpStats) error {
	prefix := model.EncodeVotePrefix(id)
	for ok := it.SeekGE(prefix); ok && bytes.HasPrefix(it.Key(), prefix); ok = it.Next() {
		line := &DumpVote{Type: "vote", CommunityID: cid, PostID: id}
		// Neutral and malformed records are dumped too: they are what to look for.
		vote, personID, name, at, ip, err := model.DecodeVoteValue(it.Value())
		if err != nil {
			line.Error = err.Error()
			_, line.PersonID, line.PersonName, _ = model.DecodeVoteKey(it.Key())
		} else {
			line.PersonID, line.PersonName, line.Score, line.Published = personID, name, int(vote), dumpTime(at)
			if withIP {
				line.IP = ip
			}
		}
		line.InvalidUTF8 = invalidUTF8(line.PersonName)
		if err := enc.Encode(line); err != nil {
			return err
		}
		st.Votes++
	}
	return it.Error()
}
