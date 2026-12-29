// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"bof-site/siteconst"
	"bof/service/friend/daemon"
	"bof/siteapi"
)

// lists are the files of boards and homes in BBSHOME, for friend.svc.
type lists struct{ home string }

var allowedUsersFile = siteconst.FieldFiles[siteapi.FieldKey{Scope: siteapi.ScopeCommunity, Field: siteapi.CommunityAllowedUsers}]

var personFiles = map[daemon.PersonList]string{
	daemon.Friends:     "overrides",
	daemon.Blocked:     "reject",
	daemon.LoginAlerts: "alohaed",
}

// boardPath is "" for a name that is empty.
func (l lists) boardPath(board string) string {
	board = strings.TrimSpace(board)
	if l.home == "" || board == "" {
		return ""
	}
	return filepath.Join(l.home, "boards", board[:1], board, allowedUsersFile)
}

// personPath also finds a home under the letter in lower case.
func (l lists) personPath(user string, list daemon.PersonList) string {
	user = strings.TrimSpace(user)
	if l.home == "" || user == "" {
		return ""
	}
	dir := filepath.Join(l.home, "home", user[:1], user)
	if lower := strings.ToLower(user[:1]); lower != user[:1] && !exists(dir) {
		if d := filepath.Join(l.home, "home", lower, user); exists(d) {
			dir = d
		}
	}
	return filepath.Join(dir, personFiles[list])
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func version(path string) daemon.Version {
	if path == "" {
		return daemon.Version{}
	}
	fi, err := os.Stat(path)
	if err != nil {
		return daemon.Version{}
	}
	return daemon.Version{ModTime: fi.ModTime(), Size: fi.Size(), Exists: true}
}

func read(path string) ([]byte, error) {
	if path == "" {
		return nil, errors.New("empty name")
	}
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return text, err
}

func (l lists) AllowedUsers(board string) ([]byte, daemon.Version, error) {
	path := l.boardPath(board)
	// The version first: a change while reading is then seen the next time.
	v := version(path)
	text, err := read(path)
	return text, v, err
}

func (l lists) AllowedUsersVersion(board string) daemon.Version { return version(l.boardPath(board)) }

func (l lists) CommunitiesWithAllowedUsers() (boards []string) {
	if l.home == "" {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(l.home, "boards", "*", "*", allowedUsersFile))
	for _, f := range files {
		boards = append(boards, filepath.Base(filepath.Dir(f)))
	}
	return boards
}

func (l lists) PersonList(user string, list daemon.PersonList) ([]byte, error) {
	return read(l.personPath(user, list))
}

func (l lists) PersonListVersion(user string, list daemon.PersonList) daemon.Version {
	return version(l.personPath(user, list))
}
