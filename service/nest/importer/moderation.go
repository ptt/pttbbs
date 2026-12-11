// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

// Imports the modlog and the reports of a board from its files (as bof's
// files backend wrote them, bof/fs/modlog.c and bof/fs/report.c) into
// moderation.pebble (storage/moderation.go), once per board.
//
// modlog.audit is text: records of a first line "MM/DD/YYYY HH:MM role
// action..." and indented fields, "by: who (from)" last. Each record is
// kept whole as a bbs_legacy row, with what its first and last lines tell.
// The public modlog stays the file that moderators edit: nothing of it is
// imported. reports is an array of bof_report_t (2008 bytes, little endian;
// 976 and 592 as it was before).

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"pttbbs/nest/model"
	"pttbbs/nest/storage"
)

// The labels of bof's modlog records (include/common.h), in UTF-8.
const (
	modlogBy     = "執行"
	modlogEdited = "編輯管理紀錄"
	modlogIndent = "  "
)

// The sizes of bof_report_t: with the lines marked, without them (976),
// and with a reason of 128 bytes before (592).
const (
	reportSize    = 2008
	oldReportSize = 592
)

var modlogHead = regexp.MustCompile(`^(\d\d/\d\d/\d{4} \d\d:\d\d) (\S*) ?(.*)$`)

// The actions of muting and unmuting (MODLOG_MUTE and MODLOG_UNMUTE of
// mbbsd/acl.c, also what upgrade/convert_modlog_audit_mutes.py wrote).
var (
	muteAction   = regexp.MustCompile(`^暫停發言: (\S+) (\d+)天`)
	unmuteAction = regexp.MustCompile(`^開放發言: (\S+) 原剩-?\d+天`)
)

// FillModlogBan makes a record of muting or unmuting (told by its action;
// bbs_legacy if imported, bbs_other if made before bof told the kind) a
// mod_ban_from_community one with the person and, for muting, when it
// ends: that of the ban in effect if this record made it (ban may be nil),
// or else the time of the record and the days (off by under a minute, as
// legacy records keep minutes). Returns whether e changed.
func FillModlogBan(e *storage.ModlogEntry, ban func(person string) *storage.CommunityBan) bool {
	if e.Kind != storage.ModlogLegacy && e.Kind != storage.ModlogOther && e.Kind != storage.ModlogBanFromCommunity {
		return false
	}
	var person string
	undo, expires := false, e.Expires
	if m := muteAction.FindStringSubmatch(e.Action); m != nil {
		person = m[1]
		if expires == 0 && ban != nil {
			if b := ban(person); b != nil && b.Published-e.Published <= 120 && e.Published-b.Published <= 120 {
				expires = b.Expires
			}
		}
		if days, _ := strconv.Atoi(m[2]); expires == 0 && e.Published > 0 && days > 0 {
			expires = e.Published + int64(days)*24*60*60
		}
	} else if m := unmuteAction.FindStringSubmatch(e.Action); m != nil {
		person, undo = m[1], true
	} else {
		return false
	}
	if e.OtherPersonName == "" {
		e.OtherPersonName = person
	} else if e.Kind == storage.ModlogBanFromCommunity && e.Undo == undo && e.Expires == expires {
		return false
	}
	e.Kind, e.Undo, e.Expires = storage.ModlogBanFromCommunity, undo, expires
	return true
}

// ModerationImport tells what ImportModeration did. Modlog and Reports
// are -1 if they had been imported before.
type ModerationImport struct {
	Modlog        int
	Reports       int
	ReportsNoPost int // reports whose post nest.svc does not have
}

// BoardFile returns the path of file in the directory of board.
func BoardFile(bbsHome, board, file string) string {
	if dir, err := LocateBoardDir(bbsHome, board); err == nil {
		return filepath.Join(dir, file)
	}
	return filepath.Join(bbsHome, "boards", board[:1], board, file)
}

// ImportModeration imports modlog.audit and reports of board, each only
// once; a board without them is marked imported with nothing.
func ImportModeration(st storage.Storage, bbsHome, board string, isBig5, reset bool) (ModerationImport, error) {
	res := ModerationImport{Modlog: -1, Reports: -1}
	if board == "" {
		return res, fmt.Errorf("no board")
	}
	cid, ok := st.Communities().Lookup(board)
	if !ok {
		return res, fmt.Errorf("%w: %s", storage.ErrCommunityNotFound, board)
	}
	m := st.Communities().Moderation()

	if done, err := m.Imported(cid, "modlog"); err != nil {
		return res, err
	} else if !done || reset {
		b, err := os.ReadFile(BoardFile(bbsHome, board, "modlog.audit"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, err
		}
		entries := ParseLegacyModlog(b, isBig5)
		if reset {
			if res.Modlog, err = m.ResetModlog(cid, entries, func(e *storage.ModlogEntry) {
				FillModlogBan(e, func(person string) *storage.CommunityBan {
					b, _ := m.GetCommunityBan(cid, person)
					return b
				})
			}); err != nil {
				return res, fmt.Errorf("modlog: %w", err)
			}
		} else if err := m.ImportModlog(cid, entries); err != nil && !errors.Is(err, storage.ErrAlreadyImported) {
			return res, fmt.Errorf("modlog: %w", err)
		} else if err == nil {
			res.Modlog = len(entries)
		}
	}

	if done, err := m.Imported(cid, "reports"); err != nil {
		return res, err
	} else if !done {
		b, err := os.ReadFile(BoardFile(bbsHome, board, "reports"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, err
		}
		reports, err := ParseLegacyReports(b, isBig5)
		if err != nil {
			return res, fmt.Errorf("reports: %w", err)
		}
		noPost := 0
		for i := range reports {
			r := &reports[i]
			if p, err := st.GetPostByCommunityFile(board, r.PostFile); err == nil && p != nil {
				r.PostID = p.ID
				if r.Type == storage.ReportComment {
					r.CommentID = model.MakeCommentID(p.ID, uint32(r.Floor))
				}
			} else {
				noPost++
			}
		}
		if err := m.ImportReports(cid, reports); err != nil && !errors.Is(err, storage.ErrAlreadyImported) {
			return res, fmt.Errorf("reports: %w", err)
		} else if err == nil {
			res.Reports, res.ReportsNoPost = len(reports), noPost
		}
	}
	return res, nil
}

// ParseLegacyModlog splits modlog.audit into its records. Lines before the
// first record (from before the modlog) are a record of their own.
func ParseLegacyModlog(b []byte, isBig5 bool) []storage.ModlogEntry {
	text := strings.ReplaceAll(decodeHeaderText(string(b), isBig5), "\r\n", "\n")
	var out []storage.ModlogEntry
	var cur *storage.ModlogEntry
	var lines []string
	flush := func() {
		if cur != nil {
			cur.AuditText = strings.Join(lines, "\n") + "\n"
			FillModlogBan(cur, nil)
			out = append(out, *cur)
		}
		cur, lines = nil, nil
	}
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if mm := modlogHead.FindStringSubmatch(line); mm != nil {
			flush()
			cur = &storage.ModlogEntry{Kind: storage.ModlogLegacy, ModRole: mm[2], Action: mm[3]}
			if t, err := time.ParseInLocation("01/02/2006 15:04", mm[1], time.Local); err == nil {
				cur.Published = t.Unix()
			}
			if strings.HasPrefix(mm[3], modlogEdited) {
				cur.Kind = storage.ModlogEdit
			}
		} else if cur == nil {
			if line == "" {
				continue
			}
			cur = &storage.ModlogEntry{Kind: storage.ModlogLegacy}
		} else if rest, ok := strings.CutPrefix(line, modlogIndent+modlogBy+": "); ok {
			name, from, _ := strings.Cut(rest, " (")
			cur.ModPersonName = strings.TrimSpace(name)
			cur.From = strings.TrimSuffix(from, ")")
		}
		lines = append(lines, line)
	}
	flush()
	return out
}

// ParseLegacyReports reads an array of bof_report_t, oldest first.
func ParseLegacyReports(b []byte, isBig5 bool) ([]storage.Report, error) {
	size, reasonLen := 0, 512
	for _, n := range []int{reportSize, 976, oldReportSize} {
		if len(b)%n == 0 {
			size = n
			break
		}
	}
	if size == 0 {
		return nil, fmt.Errorf("size %d is not that of reports", len(b))
	}
	if size == oldReportSize {
		reasonLen = 128
	}
	le := binary.LittleEndian
	str := func(rec []byte, off, n int) string {
		return decodeHeaderText(cString(rec[off:off+n]), isBig5)
	}
	var out []storage.Report
	for off := 0; off < len(b); off += size {
		rec := b[off : off+size]
		if bytes.Count(rec, []byte{0}) == size {
			continue
		}
		r := storage.Report{
			Size:                  int64(le.Uint64(rec[0:])),
			Hash:                  le.Uint64(rec[8:]),
			Type:                  int(int32(le.Uint32(rec[20:]))),
			Published:             int64(le.Uint32(rec[24:])),
			Updated:               int64(le.Uint32(rec[28:])),
			Resolved:              le.Uint32(rec[32:]) != 0,
			Floor:                 int(int32(le.Uint32(rec[36:]))),
			ViolatesInstanceRules: le.Uint32(rec[40:]) != 0,
			CreatorName:           cString(rec[48:64]),
			ResolverName:          cString(rec[64:80]),
			PostFile:              cString(rec[80:112]),
			OriginalPostName:      str(rec, 112, 80),
			OriginalCommentText:   str(rec, 192, 256),
			Reason:                str(rec, 448, reasonLen),
		}
		if r.Type != storage.ReportComment {
			r.Type = storage.ReportPost
		}
		if size == reportSize {
			r.LineFrom = int(int32(le.Uint32(rec[976:])))
			r.LineTo = int(int32(le.Uint32(rec[980:])))
			r.OriginalPostBody = str(rec, 984, 1024)
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Published < out[j].Published })
	return out, nil
}
