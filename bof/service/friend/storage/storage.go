// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bof-site/fhdr"
)

// GetHomeFile constructs the path home/<c>/<userid>/<filename> compatible with pttbbs
func GetHomeFile(bbsHome string, userid string, filename string) (string, error) {
	userid = strings.TrimSpace(userid)
	if len(userid) == 0 {
		return "", fmt.Errorf("empty userid")
	}
	exactChar := string(userid[0])
	exactDir := filepath.Join(bbsHome, "home", exactChar, userid)
	if _, err := os.Stat(exactDir); err != nil {
		lowerChar := strings.ToLower(exactChar)
		if lowerChar != exactChar {
			lowerDir := filepath.Join(bbsHome, "home", lowerChar, userid)
			if _, lerr := os.Stat(lowerDir); lerr == nil {
				return filepath.Join(lowerDir, filename), nil
			}
		}
	}
	return filepath.Join(exactDir, filename), nil
}

// GetBoardFile constructs the path boards/<c>/<brdname>/<filename> compatible with pttbbs setbfile
func GetBoardFile(bbsHome string, brdname string, filename string) (string, error) {
	brdname = strings.TrimSpace(brdname)
	if len(brdname) == 0 {
		return "", fmt.Errorf("empty brdname")
	}
	firstChar := string(brdname[0])
	return filepath.Join(bbsHome, "boards", firstChar, brdname, filename), nil
}

// extractASCIIUserID extracts the leading ASCII userid token (up to IDLEN chars)
// from a raw line in Big5-encoded PTT list files (overrides, reject, alohaed, visable),
// ignoring any trailing Big5 description/comment without UTF-8 decoding.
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
	if len(token) > fhdr.IDLen {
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

// LoadBoardVisableFile reads boards/<c>/<brdname>/visable without the legacy 256 (MAX_FRIEND) cap
func LoadBoardVisableFile(bbsHome string, brdname string) (targets []string, modTime time.Time, size int64, exists bool, err error) {
	entries, modTime, size, exists, err := LoadBoardVisableEntries(bbsHome, brdname)
	for _, e := range entries {
		targets = append(targets, e.UserID)
	}
	return targets, modTime, size, exists, err
}

// LoadBoardVisableEntries is LoadBoardVisableFile with the firstlogins.
func LoadBoardVisableEntries(bbsHome string, brdname string) (entries []Entry, modTime time.Time, size int64, exists bool, err error) {
	filePath, err := GetBoardFile(bbsHome, brdname, "visable")
	if err != nil {
		return nil, time.Time{}, 0, false, err
	}

	info, err := os.Stat(filePath)
	if os.IsNotExist(err) {
		return nil, time.Time{}, 0, false, nil
	} else if err != nil {
		return nil, time.Time{}, 0, false, err
	}

	file, err := os.Open(filePath)
	if os.IsNotExist(err) {
		return nil, time.Time{}, 0, false, nil
	} else if err != nil {
		return nil, time.Time{}, 0, false, err
	}
	defer file.Close()

	seen := make(map[string]bool)
	scanner := bufio.NewScanner(file)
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
	if err := scanner.Err(); err != nil {
		return nil, time.Time{}, 0, false, err
	}
	return entries, info.ModTime(), info.Size(), true, nil
}

// LoadUserIDListFile reads home/<c>/<userid>/<filename> and returns deduplicated target userids
func LoadUserIDListFile(bbsHome string, subscriberUserID string, filename string) ([]string, error) {
	filePath, err := GetHomeFile(bbsHome, subscriberUserID, filename)
	if err != nil {
		return nil, err
	}

	file, err := os.Open(filePath)
	if os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer file.Close()

	var targets []string
	seen := make(map[string]bool)

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		e, ok := parseEntry(scanner.Bytes())
		if !ok {
			continue
		}
		targetID := e.UserID
		lower := strings.ToLower(targetID)
		if !seen[lower] {
			seen[lower] = true
			targets = append(targets, targetID)
		}
	}
	return targets, scanner.Err()
}

// LoadAlohaTargets reads home/<c>/<userid>/alohaed and returns list of targets watched by subscriber
func LoadAlohaTargets(bbsHome string, subscriberUserID string) ([]string, error) {
	return LoadUserIDListFile(bbsHome, subscriberUserID, "alohaed")
}

const (
	MaxFriends = 256
	MaxRejects = 32
)

// LoadFriendLists reads home/<c>/<userid>/overrides and home/<c>/<userid>/reject in file order.
// Callers must apply MaxFriends/MaxRejects after resolving IDs to uids, since
// (like legacy friend_load_real) only resolvable IDs count toward the limits.
func LoadFriendLists(bbsHome string, subscriberUserID string) (friends []string, rejects []string, err error) {
	friends, err = LoadUserIDListFile(bbsHome, subscriberUserID, "overrides")
	if err != nil {
		return nil, nil, err
	}
	rejects, err = LoadUserIDListFile(bbsHome, subscriberUserID, "reject")
	if err != nil {
		return friends, nil, err
	}
	return friends, rejects, nil
}
