// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ansiRegex is what StripANSI removes (see ansiLen).
var ansiRegex = regexp.MustCompile(`\x1b(\[[0-9;?]*[a-zA-Z]|].*?(\x07|\x1b\\)|[ -/]*[@-~])|\x1b`)

// StripANSI strips all ANSI and terminal escape sequences from a string
//
// It removes what ansiRegex matches, scanning by hand: the regexp took a
// third of the time to parse the articles of a board (every legacy comment
// line has colors).
func StripANSI(s string) string {
	i := strings.IndexByte(s, 0x1b)
	if i < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i >= 0 {
		b.WriteString(s[:i])
		s = s[i+ansiLen(s[i:]):]
		i = strings.IndexByte(s, 0x1b)
	}
	b.WriteString(s)
	return b.String()
}

// ansiLen returns the length of the escape sequence at the start of s
// (s[0] is ESC), as ansiRegex matches it (leftmost alternative first):
// a CSI sequence, an OSC string ended by BEL or ST on the same line, or
// intermediate bytes and a final byte; else the ESC alone.
func ansiLen(s string) int {
	if len(s) >= 2 {
		switch s[1] {
		case '[':
			j := 2
			for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == ';' || s[j] == '?') {
				j++
			}
			if j < len(s) && (s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z') {
				return j + 1
			}
		case ']':
			for j := 2; j < len(s) && s[j] != '\n'; j++ {
				if s[j] == 0x07 {
					return j + 1
				}
				if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
					return j + 2
				}
			}
		}
	}
	j := 1
	for j < len(s) && s[j] >= ' ' && s[j] <= '/' {
		j++
	}
	if j < len(s) && s[j] >= '@' && s[j] <= '~' {
		return j + 1
	}
	return 1
}

// VoteType represents Reddit-style upvoting/downvoting
type VoteType int8

const (
	VoteNeutral VoteType = 0  // No vote / canceled
	VoteUp      VoteType = 1  // Upvote
	VoteDown    VoteType = -1 // Downvote
)

func (v VoteType) String() string {
	switch v {
	case VoteUp:
		return "upvote"
	case VoteDown:
		return "downvote"
	default:
		return "neutral"
	}
}

// Post represents a submission in a Community
type Post struct {
	ID            uint64   `json:"id"`
	ParentID      uint64   `json:"parent_id"`    // 0: Root post, >0: Reply to ParentID (回文)
	CommunityID   int64    `json:"community_id"` // ID in the community registry
	Community     string   `json:"community"`    // Formerly Board; the current name of CommunityID
	PostFile      string   `json:"post_file"`    // Legacy filename (e.g. M.1417074209.A.393)
	Title         string   `json:"title"`        // UTF-8
	CreatorName   string   `json:"creator_name"` // shown name of the OP (a nickname for anonymous posts)
	CreatorID     PersonID `json:"creator_id"`   // who the OP really is
	CreatedAt     int64    `json:"created_at"`
	Modified      int64    `json:"modified"`
	LastCommentAt int64    `json:"last_comment_at,omitempty"`
	Filemode      int      `json:"filemode"`
	Money         int      `json:"money,omitempty"` // fileheader_t.money
	// The lines shown after the body and "--" (see sitesig.go): made of
	// BBSOrigin, or BBSSiteSig as text.
	BBSOrigin
	BBSSiteSig string `json:"bbs_site_sig,omitempty"`
	// BBSEditMark: the line of the last edit, shown after the site
	// signature (see sitesig.go); each edit replaces it.
	BBSEditMark   string `json:"bbs_edit_mark,omitempty"`
	Upvotes       int    `json:"upvotes"`        // Upvotes count
	Downvotes     int    `json:"downvotes"`      // Downvotes count
	NumComments   int    `json:"num_comments"`   // Total comments count
	NumCrossposts int    `json:"num_crossposts"` // Total crossposts count (shares)
	// Hidden: what PTT calls a locked post; nobody reads or comments on
	// it, and Lemmy clients see it removed. Not Lemmy's post.locked. Kept
	// as "locked" (its old name) in the stored meta and JSON.
	Hidden bool `json:"locked,omitempty"`
	Deletion
	BBSHeader
	// ArchivedAt: when it left the list it was in, kept in storage: that of
	// the board (Archived), or of a post taken down, the recycle bin.
	ArchivedAt int64  `json:"bbs_archived_at,omitempty"`
	Content    string `json:"content"` // UTF-8 Post Body
	// BodyFormat: how Content is written (see bodyformat.go).
	BodyFormat       BodyFormat `json:"bbs_body_format,omitempty"`
	IsNewID          bool       `json:"bbs_is_newid,omitempty"`       // posted with < 14 login days (NEWIDPOST)
	DemotedToComment bool       `json:"demoted_to_comment,omitempty"` // True if content was too short and converted to comment
}

// CrosspostRecord represents a cross-post to another community (share / 轉錄)
type CrosspostRecord struct {
	ID                uint64   `json:"id"`
	SourcePostID      uint64   `json:"source_post_id"`
	TargetCommunityID int64    `json:"target_community_id"`
	TargetCommunity   string   `json:"target_community"` // the current name of TargetCommunityID
	TargetPostFile    string   `json:"target_post_file"`
	CreatorName       string   `json:"creator_name"`
	CreatorID         PersonID `json:"creator_id"`
	CreatedAt         int64    `json:"created_at"`
	// BBSExempt: not counted against the crosspost limits (by a moderator
	// of the target board, of a post by the site staff, or from an exempt
	// board).
	BBSExempt bool `json:"bbs_exempt,omitempty"`
}

// CrosspostOrigin is where a copy (轉錄) says it was copied from (its
// "※ [本文轉錄自 ...]" header), kept with the copy so that the crosspost
// record at the source post can be made, or made again, whenever the source
// is there. BBS-only: Lemmy links crossposts by URL, Discourse has no copies.
type CrosspostOrigin struct {
	TargetPostID    uint64   `json:"bbs_target_post_id"` // the copy
	SourceCommunity string   `json:"bbs_source_community"`
	SourcePostFile  string   `json:"bbs_source_post_file"`
	CreatorName     string   `json:"creator_name"`
	CreatorID       PersonID `json:"creator_id"`
	CreatedAt       int64    `json:"created_at"`
}

// Archived tells whether the post is out of the list of its board, taking
// no more comments or votes, as Reddit's archived posts.
func (p *Post) Archived() bool { return p.ArchivedAt > 0 && !p.DeletedOrRemoved() }

// NetScore calculates upvotes - downvotes
func (p *Post) NetScore() int {
	return p.Upvotes - p.Downvotes
}

// ExtractNetNewContent extracts genuine user-written content from a post body,
// stripping standard PTT headers (作者:, 標題:), quote lines (: , > ), and signatures (-- , ※).
func ExtractNetNewContent(body string) string {
	lines := strings.Split(body, "\n")
	var netLines []string

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		// Strip quotes
		if strings.HasPrefix(line, ":") || strings.HasPrefix(line, ">") || strings.HasPrefix(line, "：") {
			continue
		}
		// Strip standard BBS headers
		if strings.HasPrefix(line, "作者:") || strings.HasPrefix(line, "標題:") ||
			strings.HasPrefix(line, "時間:") || strings.HasPrefix(line, "看板:") {
			continue
		}
		// Strip signatures
		if strings.HasPrefix(line, "--") || strings.HasPrefix(line, "※ 發信站:") ||
			strings.HasPrefix(line, "※ 文章網址:") || strings.HasPrefix(line, "※ 編輯:") {
			continue
		}
		netLines = append(netLines, line)
	}
	return strings.Join(netLines, "\n")
}

// Legacy push types for backward compatibility and fallback rendering
const (
	LegacyTypeOldRecommend uint8 = 0 // PTT2 OLD_RECOMMEND: →  author: msg 推 date
	LegacyTypePush         uint8 = 1 // PTT1 推
	LegacyTypeBoo          uint8 = 2 // PTT1 噓
	LegacyTypeArrow        uint8 = 3 // PTT1 箭頭 (→)
)

// MaxCommentLines is the most rows (WrapComment) a comment (a floor) has,
// including the comments merged into it (same author within 3 minutes).
// PTT-specific: Lemmy, Reddit and Discourse limit a comment by characters
// (10,000 or more) and merge nothing. 15 keeps a floor within two thirds of a screen (and
// within what bof and mbbsd hold: BOF_COMMENT_CONTENT_SIZE, vtextarea)
// while one floor still takes 99.8% of the runs of comments of 2+ lines on
// C_Chat and Marginalman.
const MaxCommentLines = 15

// Comment represents a reply / discussion item (decoupled from votes)
type Comment struct {
	// ID is MakeCommentID(PostID, Sequence) (see there): global and stable,
	// as Lemmy's comment.id. Comments merged into a floor keep the ID of the
	// floor.
	ID            uint64   `json:"id"`
	PostID        uint64   `json:"post_id"`
	Sequence      uint32   `json:"sequence"` // 1-indexed sequential position (floor)
	CreatorName   string   `json:"creator_name"`
	CreatorID     PersonID `json:"creator_id"`
	IP            string   `json:"ip"`
	CreatedAt     int64    `json:"created_at"`
	ModifiedAt    int64    `json:"modified_at,omitempty"`
	LastCommentAt int64    `json:"last_comment_at,omitempty"`
	Deletion
	LegacyType uint8  `json:"legacy_type"` // 0: OLD_RECOMMEND, 1: 推, 2: 噓, 3: 箭頭
	Content    string `json:"content"`     // UTF-8 text
	IsMerged   bool   `json:"-"`           // Transient flag indicating comment was merged with previous
}

// VoteRecord represents a user's vote on a post (1 vote per user per post)
type VoteRecord struct {
	PostID     uint64   `json:"post_id"`
	PersonName string   `json:"person_name"` // not in Lemmy, which joins person
	PersonID   PersonID `json:"person_id"`
	Vote       VoteType `json:"vote"` // 1 (Upvote), -1 (Downvote)
	CreatedAt  int64    `json:"created_at"`
	IP         string   `json:"ip,omitempty"`
}

// PostRevision represents an archived previous version of an edited post
type PostRevision struct {
	PostID      uint64   `json:"post_id"`
	Revision    uint32   `json:"revision"`
	CommunityID int64    `json:"community_id"`
	Community   string   `json:"community"` // the current name of CommunityID
	PostFile    string   `json:"post_file"`
	Title       string   `json:"title"`
	CreatorName string   `json:"creator_name"`
	CreatorID   PersonID `json:"creator_id"`
	CreatedAt   int64    `json:"created_at"`
	EditedAt    int64    `json:"edited_at"`
	EditorName  string   `json:"editor_name"` // who made this revision; Lemmy keeps no revisions
	EditorID    PersonID `json:"editor_id"`
	Action      string   `json:"action,omitempty"` // "update", "update_title", "delete", or "remove"
	MetaOnly    bool     `json:"bbs_meta_only,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	// The site signature of the post with Content (see Post).
	BBSOrigin
	BBSSiteSig  string     `json:"bbs_site_sig,omitempty"`
	BBSEditMark string     `json:"bbs_edit_mark,omitempty"`
	BodyFormat  BodyFormat `json:"bbs_body_format,omitempty"`
	Content     string     `json:"content"`
	BBSHeader
}

// CommentRevision represents an archived previous version of an edited comment
type CommentRevision struct {
	PostID      uint64   `json:"post_id"`
	Sequence    uint32   `json:"sequence"`
	Revision    uint32   `json:"revision"`
	CreatorName string   `json:"creator_name"`
	CreatorID   PersonID `json:"creator_id"`
	CreatedAt   int64    `json:"created_at"`
	EditedAt    int64    `json:"edited_at"`
	EditorName  string   `json:"editor_name"` // who made this revision; Lemmy keeps no revisions
	EditorID    PersonID `json:"editor_id"`
	IP          string   `json:"ip"`
	LegacyType  uint8    `json:"legacy_type"`
	Action      string   `json:"action,omitempty"` // "edit", "delete" (by its creator), "remove" (by a moderator) or "restore"
	Reason      string   `json:"reason,omitempty"`
	Content     string   `json:"content"`
}

// ConflictError indicates an optimistic concurrency check failure when editing a post
type ConflictError struct {
	LatestModified int64
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("conflict: post modified at %d", e.LatestModified)
}

// -----------------------------------------------------------------------------
// Pebble Key Encoders
// -----------------------------------------------------------------------------

// A post is three records in posts.pebble, split by how they are read:
// 'm'<id> its metadata (EncodeRFC822PostMeta), 'p'<id> its body, and
// 'n'<id> its counters (PostCounts, absent while all zero), so that
// RebuildSQLiteFromPebble reads neither bodies nor comments and votes.

// EncodePostMetaKey returns 'm' + 8-byte post ID.
func EncodePostMetaKey(postID uint64) []byte {
	k := EncodePostKey(postID)
	k[0] = 'm'
	return k
}

// EncodePostCountsKey returns 'n' + 8-byte post ID.
func EncodePostCountsKey(postID uint64) []byte {
	k := EncodePostKey(postID)
	k[0] = 'n'
	return k
}

// DecodePostIDKey returns the post ID of an 'm', 'n' or 'p' key.
func DecodePostIDKey(k []byte) (uint64, error) {
	if len(k) != 9 || (k[0] != 'm' && k[0] != 'n' && k[0] != 'p') {
		return 0, fmt.Errorf("invalid post key: %x", k)
	}
	return binary.BigEndian.Uint64(k[1:9]), nil
}

// Post Key (the body): 'p' (1 byte) + 8-byte uint64 PostID = 9 bytes
func EncodePostKey(postID uint64) []byte {
	k := make([]byte, 9)
	k[0] = 'p'
	binary.BigEndian.PutUint64(k[1:9], postID)
	return k
}

func DecodePostKey(k []byte) (uint64, error) {
	if len(k) != 9 || k[0] != 'p' {
		return 0, fmt.Errorf("invalid post key: %x", k)
	}
	return binary.BigEndian.Uint64(k[1:9]), nil
}

// Post History Key: 'p' (1 byte) + 8-byte uint64 PostID + 'v' (1 byte) + 4-byte uint32 Revision = 14 bytes
// Example: p0001 => p0001v0001
func EncodePostHistoryKey(postID uint64, rev uint32) []byte {
	k := make([]byte, 14)
	k[0] = 'p'
	binary.BigEndian.PutUint64(k[1:9], postID)
	k[9] = 'v'
	binary.BigEndian.PutUint32(k[10:14], rev)
	return k
}

func DecodePostHistoryKey(k []byte) (postID uint64, rev uint32, err error) {
	if len(k) != 14 || k[0] != 'p' || k[9] != 'v' {
		return 0, 0, fmt.Errorf("invalid post history key: %x", k)
	}
	postID = binary.BigEndian.Uint64(k[1:9])
	rev = binary.BigEndian.Uint32(k[10:14])
	return postID, rev, nil
}

func EncodePostHistoryPrefix(postID uint64) []byte {
	k := make([]byte, 10)
	k[0] = 'p'
	binary.BigEndian.PutUint64(k[1:9], postID)
	k[9] = 'v'
	return k
}

// Comment Primary Key: 'c' (1 byte) + 8-byte PostID + 4-byte Sequence = 13 bytes
func EncodeCommentKey(postID uint64, seq uint32) []byte {
	k := make([]byte, 13)
	k[0] = 'c'
	binary.BigEndian.PutUint64(k[1:9], postID)
	binary.BigEndian.PutUint32(k[9:13], seq)
	return k
}

func DecodeCommentKey(k []byte) (postID uint64, seq uint32, err error) {
	if len(k) != 13 || k[0] != 'c' {
		return 0, 0, fmt.Errorf("invalid comment key: %x", k)
	}
	postID = binary.BigEndian.Uint64(k[1:9])
	seq = binary.BigEndian.Uint32(k[9:13])
	return postID, seq, nil
}

func EncodeCommentPrefix(postID uint64) []byte {
	k := make([]byte, 9)
	k[0] = 'c'
	binary.BigEndian.PutUint64(k[1:9], postID)
	return k
}

// Comment History Key: 'c' (1 byte) + 8-byte uint64 PostID + 4-byte uint32 Sequence + 'v' (1 byte) + 4-byte uint32 Revision = 18 bytes
func EncodeCommentHistoryKey(postID uint64, seq uint32, rev uint32) []byte {
	k := make([]byte, 18)
	k[0] = 'c'
	binary.BigEndian.PutUint64(k[1:9], postID)
	binary.BigEndian.PutUint32(k[9:13], seq)
	k[13] = 'v'
	binary.BigEndian.PutUint32(k[14:18], rev)
	return k
}

func DecodeCommentHistoryKey(k []byte) (postID uint64, seq uint32, rev uint32, err error) {
	if len(k) != 18 || k[0] != 'c' || k[13] != 'v' {
		return 0, 0, 0, fmt.Errorf("invalid comment history key: %x", k)
	}
	postID = binary.BigEndian.Uint64(k[1:9])
	seq = binary.BigEndian.Uint32(k[9:13])
	rev = binary.BigEndian.Uint32(k[14:18])
	return postID, seq, rev, nil
}

func EncodeCommentHistoryPrefix(postID uint64, seq uint32) []byte {
	k := make([]byte, 14)
	k[0] = 'c'
	binary.BigEndian.PutUint64(k[1:9], postID)
	binary.BigEndian.PutUint32(k[9:13], seq)
	k[13] = 'v'
	return k
}

// Post and comment IDs.
//
// A post ID is a global serial within int32, as Lemmy's post.id. A comment
// ID is its post ID and floor: post_id << 16 | floor, as PTT (and
// Discourse, with topic_id and post_number) knows a comment by its post
// and floor. Deviation from Lemmy, whose comment.id is an int32 serial: the
// comments of PTT outnumber int32 anyway, and so a comment ID needs no
// index or sequence of its own, the comments of a post have consecutive
// IDs, and a comment ID (< 2^48) is still exact in JavaScript. Floors go up
// to 65535, as fileheader_t.comments does.
const (
	MaxPostID   = 1<<31 - 1
	MaxFloor    = 1<<16 - 1
	commentBits = 16
)

// MakeCommentID returns the ID of the comment at floor seq of post postID.
func MakeCommentID(postID uint64, seq uint32) uint64 {
	return postID<<commentBits | uint64(seq)
}

// SplitCommentID returns the post and floor of a comment ID; ok is false
// if it is not one.
func SplitCommentID(commentID uint64) (postID uint64, seq uint32, ok bool) {
	postID, seq = commentID>>commentBits, uint32(commentID&MaxFloor)
	return postID, seq, postID > 0 && postID <= MaxPostID && seq > 0
}

// Comment Author Secondary Index Key:
// 'u' (1 byte) + author (16 bytes padded) + created_at (8 bytes) + post_id (8 bytes) + sequence (4 bytes) = 37 bytes
// Used to query / delete all comments by an author within a time range (anti-spam)
func EncodeAuthorCommentKey(author string, createdAt int64, postID uint64, seq uint32) []byte {
	k := make([]byte, 37)
	k[0] = 'u'
	copy(k[1:17], []byte(author))
	binary.BigEndian.PutUint64(k[17:25], uint64(createdAt))
	binary.BigEndian.PutUint64(k[25:33], postID)
	binary.BigEndian.PutUint32(k[33:37], seq)
	return k
}

func DecodeAuthorCommentKey(k []byte) (author string, createdAt int64, postID uint64, seq uint32, err error) {
	if len(k) != 37 || k[0] != 'u' {
		return "", 0, 0, 0, fmt.Errorf("invalid author comment key: %x", k)
	}
	author = strings.TrimRight(string(k[1:17]), "\x00")
	createdAt = int64(binary.BigEndian.Uint64(k[17:25]))
	postID = binary.BigEndian.Uint64(k[25:33])
	seq = binary.BigEndian.Uint32(k[33:37])
	return author, createdAt, postID, seq, nil
}

func EncodeAuthorCommentPrefix(author string) []byte {
	k := make([]byte, 17)
	k[0] = 'u'
	copy(k[1:17], []byte(author))
	return k
}

// EncodeAuthorCommentTimePrefix encodes the prefix of 'u' keys for author at createdAt.
func EncodeAuthorCommentTimePrefix(author string, createdAt int64) []byte {
	if createdAt < 0 {
		createdAt = 0
	}
	k := make([]byte, 25)
	k[0] = 'u'
	copy(k[1:17], []byte(author))
	binary.BigEndian.PutUint64(k[17:25], uint64(createdAt))
	return k
}

// Comment Time Secondary Index Key:
// 't' (1 byte) + created_at (8 bytes) + post_id (8 bytes) + sequence (4 bytes) = 21 bytes
func EncodeTimeCommentKey(createdAt int64, postID uint64, seq uint32) []byte {
	if createdAt < 0 {
		createdAt = 0
	}
	k := make([]byte, 21)
	k[0] = 't'
	binary.BigEndian.PutUint64(k[1:9], uint64(createdAt))
	binary.BigEndian.PutUint64(k[9:17], postID)
	binary.BigEndian.PutUint32(k[17:21], seq)
	return k
}

func DecodeTimeCommentKey(k []byte) (createdAt int64, postID uint64, seq uint32, err error) {
	if len(k) != 21 || k[0] != 't' {
		return 0, 0, 0, fmt.Errorf("invalid time comment key: %x", k)
	}
	createdAt = int64(binary.BigEndian.Uint64(k[1:9]))
	postID = binary.BigEndian.Uint64(k[9:17])
	seq = binary.BigEndian.Uint32(k[17:21])
	return createdAt, postID, seq, nil
}

func EncodeTimeCommentPrefix(createdAt int64) []byte {
	if createdAt < 0 {
		createdAt = 0
	}
	k := make([]byte, 9)
	k[0] = 't'
	binary.BigEndian.PutUint64(k[1:9], uint64(createdAt))
	return k
}

// Vote Key: 'v' (1 byte) + 8-byte PostID + the voter: 0x00 + 8-byte
// PersonID, or the name for voters whose person is unknown (PersonID 0,
// such as legacy votes of accounts that are gone). As Lemmy's post_like is
// keyed by (person_id, post_id), a person has one vote per post whatever
// name it is shown with.
func EncodeVoteKey(postID uint64, personID PersonID, name string) []byte {
	k := EncodeVotePrefix(postID)
	if personID != 0 {
		var idBytes [9]byte
		binary.BigEndian.PutUint64(idBytes[1:], uint64(personID))
		return append(k, idBytes[:]...)
	}
	return append(k, name...)
}

func EncodeVotePrefix(postID uint64) []byte {
	k := make([]byte, 9)
	k[0] = 'v'
	binary.BigEndian.PutUint64(k[1:9], postID)
	return k
}

// CommentVoteCounts holds aggregate vote counts and optional viewer vote.
type CommentVoteCounts struct {
	Upvotes   int
	Downvotes int
	MyVote    *int
}

// EncodeCommentVoteKey encodes 'C' + commentID(8) + personID(8).
func EncodeCommentVoteKey(commentID uint64, personID PersonID) []byte {
	k := make([]byte, 17)
	k[0] = 'C'
	binary.BigEndian.PutUint64(k[1:9], commentID)
	binary.BigEndian.PutUint64(k[9:17], uint64(personID))
	return k
}

// EncodeCommentVoteCountsKey encodes 'c' + commentID(8).
func EncodeCommentVoteCountsKey(commentID uint64) []byte {
	k := make([]byte, 9)
	k[0] = 'c'
	binary.BigEndian.PutUint64(k[1:9], commentID)
	return k
}

// DecodeVoteKey returns the post of a vote key and its voter: a PersonID,
// or (if that is 0) a name.
func DecodeVoteKey(k []byte) (postID uint64, personID PersonID, name string, err error) {
	if len(k) < 10 || k[0] != 'v' {
		return 0, 0, "", fmt.Errorf("invalid vote key")
	}
	postID = binary.BigEndian.Uint64(k[1:9])
	if k[9] == 0 {
		if len(k) != 18 {
			return 0, 0, "", fmt.Errorf("invalid vote key")
		}
		return postID, PersonID(binary.BigEndian.Uint64(k[10:18])), "", nil
	}
	return postID, 0, string(k[9:]), nil
}

// EncodeVoteValue encodes a vote record value:
// Byte 0: 'U' (Upvote) or 'D' (Downvote)
// Bytes 1..8: PersonID of the voter (uint64, BigEndian)
// Bytes 9..16: CreatedAt (int64, BigEndian)
// Byte 17: length of the shown name of the voter, then the name
// Then: IP (UTF-8 string)
func EncodeVoteValue(vote VoteType, personID PersonID, name string, createdAt int64, ip string) []byte {
	if len(name) > 255 {
		name = name[:255]
	}
	buf := make([]byte, 18, 18+len(name)+len(ip))
	if vote == VoteUp {
		buf[0] = 'U'
	} else if vote == VoteDown {
		buf[0] = 'D'
	} else {
		buf[0] = '0'
	}
	binary.BigEndian.PutUint64(buf[1:9], uint64(personID))
	binary.BigEndian.PutUint64(buf[9:17], uint64(createdAt))
	buf[17] = byte(len(name))
	buf = append(buf, name...)
	return append(buf, ip...)
}

func DecodeVoteValue(val []byte) (vote VoteType, personID PersonID, name string, createdAt int64, ip string, err error) {
	if len(val) < 18 || len(val) < 18+int(val[17]) {
		return VoteNeutral, 0, "", 0, "", fmt.Errorf("invalid vote value")
	}
	switch val[0] {
	case 'U':
		vote = VoteUp
	case 'D':
		vote = VoteDown
	default:
		vote = VoteNeutral
	}
	personID = PersonID(binary.BigEndian.Uint64(val[1:9]))
	createdAt = int64(binary.BigEndian.Uint64(val[9:17]))
	n := 18 + int(val[17])
	return vote, personID, string(val[18:n]), createdAt, string(val[n:]), nil
}

// Crosspost Key: 'x' (1 byte) + 8-byte uint64 SourcePostID + 4-byte uint32 Seq = 13 bytes
func EncodeCrosspostKey(sourcePostID uint64, seq uint32) []byte {
	k := make([]byte, 13)
	k[0] = 'x'
	binary.BigEndian.PutUint64(k[1:9], sourcePostID)
	binary.BigEndian.PutUint32(k[9:13], seq)
	return k
}

func DecodeCrosspostKey(k []byte) (sourcePostID uint64, seq uint32, err error) {
	if len(k) != 13 || k[0] != 'x' {
		return 0, 0, fmt.Errorf("invalid crosspost key: %x", k)
	}
	sourcePostID = binary.BigEndian.Uint64(k[1:9])
	seq = binary.BigEndian.Uint32(k[9:13])
	return sourcePostID, seq, nil
}

func EncodeCrosspostPrefix(sourcePostID uint64) []byte {
	k := make([]byte, 9)
	k[0] = 'x'
	binary.BigEndian.PutUint64(k[1:9], sourcePostID)
	return k
}

// Crosspost Origin Key: 'w' (1 byte) + 8-byte uint64 TargetPostID = 9 bytes
func EncodeCrosspostOriginKey(targetPostID uint64) []byte {
	k := EncodeCrosspostPrefix(targetPostID)
	k[0] = 'w'
	return k
}

// -----------------------------------------------------------------------------
// RFC 822 Encoders and Decoders
// -----------------------------------------------------------------------------

// HeaderValue makes s safe for a single RFC 822 header line: line breaks
// would end the header early and let the rest of the value forge other headers
// (or start the body), so each run of CR/LF becomes a single space and trailing
// ones are dropped.
func HeaderValue(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '\r' || r == '\n' }), " ")
}

// EncodeRFC822Post packages a post as its metadata headers, a blank line
// and its body.
func EncodeRFC822Post(p *Post) []byte {
	return append(append(EncodeRFC822PostMeta(p), '\n'), p.Content...)
}

// EncodeRFC822PostMeta returns the RFC 822 headers of post p, without
// the body: the 'm' record in posts.pebble.
func EncodeRFC822PostMeta(p *Post) []byte {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("CommunityID: %d\n", p.CommunityID))
	b.WriteString(fmt.Sprintf("ParentID: %d\n", p.ParentID))
	b.WriteString(fmt.Sprintf("PostFile: %s\n", HeaderValue(p.PostFile)))
	b.WriteString(fmt.Sprintf("Title: %s\n", HeaderValue(p.Title)))
	b.WriteString(fmt.Sprintf("CreatorName: %s\n", HeaderValue(p.CreatorName)))
	b.WriteString(fmt.Sprintf("CreatorID: %d\n", p.CreatorID))
	b.WriteString(fmt.Sprintf("CreatedAt: %d\n", p.CreatedAt))
	m := p.Modified
	if m == 0 {
		m = p.CreatedAt
	}
	b.WriteString(fmt.Sprintf("Modified: %d\n", m))
	b.WriteString(fmt.Sprintf("Filemode: %d\n", p.Filemode))
	if p.Money != 0 {
		b.WriteString(fmt.Sprintf("Money: %d\n", p.Money))
	}
	if p.Hidden {
		b.WriteString("Locked: true\n")
	}
	writeSiteSig(&b, p.BBSOrigin, p.BBSSiteSig, p.BBSEditMark)
	writeBodyFormat(&b, p.BodyFormat)
	p.BBSHeader.writeRFC822(&b)
	p.Deletion.writeRFC822(&b)
	if p.ArchivedAt > 0 {
		fmt.Fprintf(&b, "ArchivedAt: %d\n", p.ArchivedAt)
	}
	return []byte(b.String())
}

// DecodeRFC822PostMeta parses the headers of an 'm' record.
func DecodeRFC822PostMeta(val []byte) map[string]string {
	meta := make(map[string]string)
	for _, l := range strings.Split(string(val), "\n") {
		if k, v, ok := strings.Cut(l, ": "); ok {
			meta[k] = v
		}
	}
	return meta
}

// PostCounts are the counters of a post as meta.sqlite3 has them, kept in
// the 'n' record so that a rebuild need not count comments and votes.
// Modified is the modified time of the post when a comment edit moved it
// past the one in the 'm' record.
type PostCounts struct {
	Upvotes, Downvotes, NumComments int
	Modified, LastCommentAt         int64
}

func EncodePostCounts(c PostCounts) []byte {
	b := make([]byte, 0, 5*binary.MaxVarintLen64)
	b = binary.AppendVarint(b, int64(c.Upvotes))
	b = binary.AppendVarint(b, int64(c.Downvotes))
	b = binary.AppendVarint(b, int64(c.NumComments))
	b = binary.AppendVarint(b, c.Modified)
	if c.LastCommentAt != 0 {
		b = binary.AppendVarint(b, c.LastCommentAt)
	}
	return b
}

func DecodePostCounts(val []byte) (PostCounts, error) {
	var v [4]int64
	for i := range v {
		x, n := binary.Varint(val)
		if n <= 0 {
			return PostCounts{}, fmt.Errorf("invalid post counts: %x", val)
		}
		v[i], val = x, val[n:]
	}
	var lastComment int64
	if len(val) > 0 {
		if x, n := binary.Varint(val); n > 0 {
			lastComment = x
		}
	}
	return PostCounts{Upvotes: int(v[0]), Downvotes: int(v[1]), NumComments: int(v[2]), Modified: v[3], LastCommentAt: lastComment}, nil
}

func DecodeRFC822Post(val []byte) (meta map[string]string, body string) {
	meta = make(map[string]string)
	idx := bytes.Index(val, []byte("\n\n"))
	if idx == -1 {
		return meta, string(val)
	}
	headerText := string(val[:idx])
	body = string(val[idx+2:])
	lines := strings.Split(headerText, "\n")
	for _, l := range lines {
		if k, v, ok := strings.Cut(l, ": "); ok {
			meta[k] = v
		}
	}
	return meta, body
}

// EncodeRFC822Comment packages a comment into RFC 822 format
func EncodeRFC822Comment(c *Comment) []byte {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("CreatorName: %s\n", HeaderValue(c.CreatorName)))
	b.WriteString(fmt.Sprintf("CreatorID: %d\n", c.CreatorID))
	b.WriteString(fmt.Sprintf("CreatedAt: %d\n", c.CreatedAt))
	if c.ModifiedAt > 0 {
		b.WriteString(fmt.Sprintf("ModifiedAt: %d\n", c.ModifiedAt))
	}
	if c.LastCommentAt > 0 {
		b.WriteString(fmt.Sprintf("LastCommentAt: %d\n", c.LastCommentAt))
	}
	b.WriteString(fmt.Sprintf("IP: %s\n", HeaderValue(c.IP)))
	b.WriteString(fmt.Sprintf("LegacyType: %d\n", c.LegacyType))
	c.Deletion.writeRFC822(&b)
	b.WriteString("\n")
	b.WriteString(c.Content)
	return []byte(b.String())
}

func DecodeRFC822Comment(postID uint64, seq uint32, val []byte) (*Comment, error) {
	idx := bytes.Index(val, []byte("\n\n"))
	if idx == -1 {
		return nil, fmt.Errorf("invalid comment format")
	}
	headerText := string(val[:idx])
	content := string(val[idx+2:])

	c := &Comment{
		ID:       MakeCommentID(postID, seq),
		PostID:   postID,
		Sequence: seq,
		Content:  content,
	}

	lines := strings.Split(headerText, "\n")
	for _, l := range lines {
		if k, v, ok := strings.Cut(l, ": "); ok {
			switch k {
			case "CreatorName":
				c.CreatorName = v
			case "CreatorID":
				c.CreatorID = ParsePersonID(v)
			case "CreatedAt":
				c.CreatedAt, _ = strconv.ParseInt(v, 10, 64)
			case "ModifiedAt":
				c.ModifiedAt, _ = strconv.ParseInt(v, 10, 64)
			case "LastCommentAt":
				c.LastCommentAt, _ = strconv.ParseInt(v, 10, 64)
			case "IP":
				c.IP = v
			case "LegacyType":
				val, _ := strconv.ParseUint(v, 10, 8)
				c.LegacyType = uint8(val)
			case "Deleted":
				c.Deleted = v == "true"
			case "Removed":
				c.Removed = v == "true"
			case "DeletedAt":
				c.DeletedAt, _ = strconv.ParseInt(v, 10, 64)
			case "ModPersonName":
				c.ModPersonName = v
			case "ModPersonID":
				c.ModPersonID = ParsePersonID(v)
			case "Reason":
				c.Reason = v
			}
		}
	}
	return c, nil
}

// EncodeRFC822PostRevision encodes a post revision into RFC 822 text
func EncodeRFC822PostRevision(r *PostRevision) []byte {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("PostID: %d\n", r.PostID))
	b.WriteString(fmt.Sprintf("Revision: %d\n", r.Revision))
	b.WriteString(fmt.Sprintf("CommunityID: %d\n", r.CommunityID))
	b.WriteString(fmt.Sprintf("PostFile: %s\n", HeaderValue(r.PostFile)))
	b.WriteString(fmt.Sprintf("Title: %s\n", HeaderValue(r.Title)))
	b.WriteString(fmt.Sprintf("CreatorName: %s\n", HeaderValue(r.CreatorName)))
	b.WriteString(fmt.Sprintf("CreatorID: %d\n", r.CreatorID))
	b.WriteString(fmt.Sprintf("CreatedAt: %d\n", r.CreatedAt))
	b.WriteString(fmt.Sprintf("EditedAt: %d\n", r.EditedAt))
	b.WriteString(fmt.Sprintf("EditorName: %s\n", HeaderValue(r.EditorName)))
	b.WriteString(fmt.Sprintf("EditorID: %d\n", r.EditorID))
	if r.Action != "" {
		b.WriteString(fmt.Sprintf("Action: %s\n", HeaderValue(r.Action)))
	}
	if r.MetaOnly {
		b.WriteString("MetaOnly: true\n")
	}
	if r.Reason != "" {
		b.WriteString(fmt.Sprintf("Reason: %s\n", HeaderValue(r.Reason)))
	}
	writeSiteSig(&b, r.BBSOrigin, r.BBSSiteSig, r.BBSEditMark)
	writeBodyFormat(&b, r.BodyFormat)
	r.BBSHeader.writeRFC822(&b)
	b.WriteString("\n")
	b.WriteString(r.Content)
	return []byte(b.String())
}

func DecodeRFC822PostRevision(val []byte) (*PostRevision, error) {
	idx := bytes.Index(val, []byte("\n\n"))
	if idx == -1 {
		return nil, fmt.Errorf("invalid post revision format")
	}
	headerText := string(val[:idx])
	content := string(val[idx+2:])

	r := &PostRevision{
		Content: content,
	}

	lines := strings.Split(headerText, "\n")
	h := DecodeRFC822PostMeta([]byte(headerText))
	r.BBSOrigin, r.BBSSiteSig, r.BBSEditMark = SiteSigFromRFC822(h)
	r.BodyFormat = BodyFormat(h["BodyFormat"])
	r.BBSHeader = BBSHeaderFromRFC822(h)
	r.MetaOnly = h["MetaOnly"] == "true"
	for _, l := range lines {
		if k, v, ok := strings.Cut(l, ": "); ok {
			switch k {
			case "PostID":
				val, _ := strconv.ParseUint(v, 10, 64)
				r.PostID = val
			case "Revision":
				val, _ := strconv.ParseUint(v, 10, 32)
				r.Revision = uint32(val)
			case "CommunityID":
				r.CommunityID, _ = strconv.ParseInt(v, 10, 64)
			case "PostFile":
				r.PostFile = v
			case "Title":
				r.Title = v
			case "CreatorName":
				r.CreatorName = v
			case "CreatorID":
				r.CreatorID = ParsePersonID(v)
			case "CreatedAt":
				r.CreatedAt, _ = strconv.ParseInt(v, 10, 64)
			case "EditedAt":
				r.EditedAt, _ = strconv.ParseInt(v, 10, 64)
			case "EditorName":
				r.EditorName = v
			case "EditorID":
				r.EditorID = ParsePersonID(v)
			case "Action":
				r.Action = v
			case "Reason":
				r.Reason = v
			}
		}
	}
	return r, nil
}

// EncodeRFC822CommentRevision encodes a comment revision into RFC 822 text
func EncodeRFC822CommentRevision(r *CommentRevision) []byte {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("PostID: %d\n", r.PostID))
	b.WriteString(fmt.Sprintf("Sequence: %d\n", r.Sequence))
	b.WriteString(fmt.Sprintf("Revision: %d\n", r.Revision))
	b.WriteString(fmt.Sprintf("CreatorName: %s\n", HeaderValue(r.CreatorName)))
	b.WriteString(fmt.Sprintf("CreatorID: %d\n", r.CreatorID))
	b.WriteString(fmt.Sprintf("CreatedAt: %d\n", r.CreatedAt))
	b.WriteString(fmt.Sprintf("EditedAt: %d\n", r.EditedAt))
	b.WriteString(fmt.Sprintf("EditorName: %s\n", HeaderValue(r.EditorName)))
	b.WriteString(fmt.Sprintf("EditorID: %d\n", r.EditorID))
	b.WriteString(fmt.Sprintf("IP: %s\n", HeaderValue(r.IP)))
	b.WriteString(fmt.Sprintf("LegacyType: %d\n", r.LegacyType))
	if r.Action != "" {
		b.WriteString(fmt.Sprintf("Action: %s\n", HeaderValue(r.Action)))
	}
	if r.Reason != "" {
		b.WriteString(fmt.Sprintf("Reason: %s\n", HeaderValue(r.Reason)))
	}
	b.WriteString("\n")
	b.WriteString(r.Content)
	return []byte(b.String())
}

func DecodeRFC822CommentRevision(val []byte) (*CommentRevision, error) {
	idx := bytes.Index(val, []byte("\n\n"))
	if idx == -1 {
		return nil, fmt.Errorf("invalid comment revision format")
	}
	headerText := string(val[:idx])
	content := string(val[idx+2:])

	r := &CommentRevision{
		Content: content,
	}

	lines := strings.Split(headerText, "\n")
	for _, l := range lines {
		if k, v, ok := strings.Cut(l, ": "); ok {
			switch k {
			case "PostID":
				val, _ := strconv.ParseUint(v, 10, 64)
				r.PostID = val
			case "Sequence":
				val, _ := strconv.ParseUint(v, 10, 32)
				r.Sequence = uint32(val)
			case "Revision":
				val, _ := strconv.ParseUint(v, 10, 32)
				r.Revision = uint32(val)
			case "CreatorName":
				r.CreatorName = v
			case "CreatorID":
				r.CreatorID = ParsePersonID(v)
			case "CreatedAt":
				r.CreatedAt, _ = strconv.ParseInt(v, 10, 64)
			case "EditedAt":
				r.EditedAt, _ = strconv.ParseInt(v, 10, 64)
			case "EditorName":
				r.EditorName = v
			case "EditorID":
				r.EditorID = ParsePersonID(v)
			case "IP":
				r.IP = v
			case "LegacyType":
				val, _ := strconv.ParseUint(v, 10, 8)
				r.LegacyType = uint8(val)
			case "Action":
				r.Action = v
			case "Reason":
				r.Reason = v
			}
		}
	}
	return r, nil
}

// EncodeRFC822Crosspost packages a crosspost into RFC 822 format
func EncodeRFC822Crosspost(x *CrosspostRecord) []byte {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("SourcePostID: %d\n", x.SourcePostID))
	b.WriteString(fmt.Sprintf("TargetCommunityID: %d\n", x.TargetCommunityID))
	b.WriteString(fmt.Sprintf("TargetPostFile: %s\n", HeaderValue(x.TargetPostFile)))
	b.WriteString(fmt.Sprintf("CreatorName: %s\n", HeaderValue(x.CreatorName)))
	b.WriteString(fmt.Sprintf("CreatorID: %d\n", x.CreatorID))
	b.WriteString(fmt.Sprintf("CreatedAt: %d\n", x.CreatedAt))
	if x.BBSExempt {
		b.WriteString("BBSExempt: true\n")
	}
	b.WriteString("\n")
	return []byte(b.String())
}

func DecodeRFC822Crosspost(val []byte) (*CrosspostRecord, error) {
	idx := bytes.Index(val, []byte("\n\n"))
	if idx == -1 {
		idx = len(val)
	}
	headerText := string(val[:idx])
	lines := strings.Split(headerText, "\n")
	rec := &CrosspostRecord{}
	for _, l := range lines {
		if k, v, ok := strings.Cut(l, ": "); ok {
			switch k {
			case "SourcePostID":
				val, _ := strconv.ParseUint(v, 10, 64)
				rec.SourcePostID = val
			case "TargetCommunityID":
				rec.TargetCommunityID, _ = strconv.ParseInt(v, 10, 64)
			case "TargetPostFile":
				rec.TargetPostFile = v
			case "CreatorName":
				rec.CreatorName = v
			case "CreatorID":
				rec.CreatorID = ParsePersonID(v)
			case "CreatedAt":
				rec.CreatedAt, _ = strconv.ParseInt(v, 10, 64)
			case "BBSExempt":
				rec.BBSExempt = v == "true"
			}
		}
	}
	return rec, nil
}

// EncodeRFC822CrosspostOrigin packages a crosspost origin into RFC 822 format.
func EncodeRFC822CrosspostOrigin(o *CrosspostOrigin) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "TargetPostID: %d\n", o.TargetPostID)
	fmt.Fprintf(&b, "SourceCommunity: %s\n", HeaderValue(o.SourceCommunity))
	fmt.Fprintf(&b, "SourcePostFile: %s\n", HeaderValue(o.SourcePostFile))
	fmt.Fprintf(&b, "CreatorName: %s\n", HeaderValue(o.CreatorName))
	fmt.Fprintf(&b, "CreatorID: %d\n", o.CreatorID)
	fmt.Fprintf(&b, "CreatedAt: %d\n\n", o.CreatedAt)
	return []byte(b.String())
}

func DecodeRFC822CrosspostOrigin(val []byte) (*CrosspostOrigin, error) {
	idx := bytes.Index(val, []byte("\n\n"))
	if idx == -1 {
		idx = len(val)
	}
	o := &CrosspostOrigin{}
	for _, l := range strings.Split(string(val[:idx]), "\n") {
		k, v, ok := strings.Cut(l, ": ")
		if !ok {
			continue
		}
		switch k {
		case "TargetPostID":
			o.TargetPostID, _ = strconv.ParseUint(v, 10, 64)
		case "SourceCommunity":
			o.SourceCommunity = v
		case "SourcePostFile":
			o.SourcePostFile = v
		case "CreatorName":
			o.CreatorName = v
		case "CreatorID":
			o.CreatorID = ParsePersonID(v)
		case "CreatedAt":
			o.CreatedAt, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	if o.SourceCommunity == "" || o.SourcePostFile == "" {
		return nil, fmt.Errorf("invalid crosspost origin")
	}
	return o, nil
}

// RenderLegacyComment formats a Comment back into legacy BBS push line format
func RenderLegacyComment(c *Comment) string {
	if c.DeletedOrRemoved() {
		cleanReason := strings.TrimSpace(c.Reason)
		isSelf := !c.Removed && (c.Deleted || cleanReason == "自刪")
		if isSelf {
			if cleanReason != "" && cleanReason != "自刪" {
				return fmt.Sprintf("\x1b[1;30m[此推文已被刪除: %s]\x1b[m\n", cleanReason)
			}
			return "\x1b[1;30m[此推文已被刪除]\x1b[m\n"
		}
		if cleanReason != "" {
			return fmt.Sprintf("\x1b[1;30m[此推文已被移除: %s]\x1b[m\n", cleanReason)
		}
		return "\x1b[1;30m[此推文已被移除]\x1b[m\n"
	}
	t := time.Unix(c.CreatedAt, 0)
	dateStr := t.Format("01/02 15:04")
	var tail string
	if c.IP != "" && c.IP != "-" {
		tail = fmt.Sprintf("%-15s %s", c.IP, dateStr)
	} else {
		tail = dateStr
	}

	content := strings.ReplaceAll(c.Content, "\n", " ")

	switch c.LegacyType {
	case LegacyTypeOldRecommend:
		// PTT2 OLD_RECOMMEND: → author: msg pad 推 tail
		return fmt.Sprintf("→ %-12s: %s 推 %s", c.CreatorName, content, dateStr)
	case LegacyTypePush:
		return fmt.Sprintf("推 %-12s: %s %s", c.CreatorName, content, tail)
	case LegacyTypeBoo:
		return fmt.Sprintf("噓 %-12s: %s %s", c.CreatorName, content, tail)
	case LegacyTypeArrow:
		fallthrough
	default:
		return fmt.Sprintf("→ %-12s: %s %s", c.CreatorName, content, tail)
	}
}
