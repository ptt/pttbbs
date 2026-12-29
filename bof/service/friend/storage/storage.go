// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bufio"
	"bytes"
	"strings"

	"bof/siteapi"
)

// extractASCIIUserID extracts the leading ASCII userid token (up to
// ActorNameMaxLength)
// from a raw line of a list
// ignoring any description after it, in whatever encoding it is.
func extractASCIIUserID(line []byte) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t' || line[i] == '\r' || line[i] == '\n') {
		i++
	}
	start := i
	for i < len(line) {
		b := line[i]
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '#' || b >= 0x80 {
			break
		}
		i++
	}
	if i == start {
		return ""
	}
	token := line[start:i]
	if len(token) > siteapi.SiteLimits.ActorNameMaxLength {
		return ""
	}
	for _, b := range token {
		if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')) {
			return ""
		}
	}
	return string(token)
}

// AccountCheck tells whether userid is still the account created at
// firstlogin; list entries with a firstlogin it rejects (made for an earlier
// account of the userid) or with none are skipped. nil trusts every entry.
var AccountCheck func(userid string, firstlogin uint32) bool

// Entry is a line of a user list: "<userid>#<firstlogin> [description]";
// FirstLogin is 0 on a line without one, which grants nothing (a
// description is after spaces, so a '#' there is not one).
type Entry struct {
	UserID     string
	FirstLogin uint32
}

// parseFirstLogin gives the "#<firstlogin>" attached to the userid, or 0.
func parseFirstLogin(line []byte) uint32 {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	for i < len(line) && line[i] != ' ' && line[i] != '\t' && line[i] != '#' {
		i++
	}
	if i+1 >= len(line) || line[i] != '#' {
		return 0
	}
	var v uint64
	j := i + 1
	for ; j < len(line) && line[j] >= '0' && line[j] <= '9'; j++ {
		v = v*10 + uint64(line[j]-'0')
		if v > 0xffffffff {
			return 0
		}
	}
	if j == i+1 || (j < len(line) && line[j] != ' ' && line[j] != '\t' &&
		line[j] != '\r' && line[j] != '\n') {
		return 0
	}
	return uint32(v)
}

// parseEntry gives the entry on line, if it names a userid that is still
// the account it was made for.
func parseEntry(line []byte) (Entry, bool) {
	id := extractASCIIUserID(line)
	if id == "" {
		return Entry{}, false
	}
	fl := parseFirstLogin(line)
	if AccountCheck != nil && (fl == 0 || !AccountCheck(id, fl)) {
		return Entry{}, false
	}
	return Entry{UserID: id, FirstLogin: fl}, true
}

// ParseList gives the entries of a list, each person once, in its order; on an
// error those before it.
func ParseList(text []byte) (entries []Entry, err error) {
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(bytes.NewReader(text))
	for scanner.Scan() {
		e, ok := parseEntry(scanner.Bytes())
		if !ok {
			continue
		}
		lower := strings.ToLower(e.UserID)
		if !seen[lower] {
			seen[lower] = true
			entries = append(entries, e)
		}
	}
	return entries, scanner.Err()
}

// UserIDs gives the names of ParseList.
func UserIDs(text []byte) ([]string, error) {
	entries, err := ParseList(text)
	var ids []string
	for _, e := range entries {
		ids = append(ids, e.UserID)
	}
	return ids, err
}
