// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package emaillist reads the site's email lists, named as Discourse's
// allowed_email_domains, blocked_email_domains and
// auto_approve_email_domains:
//
//	etc/email/contact       who may be a contact email (Discourse: allowed /
//	                        blocked email domains); no [allowed]: everyone
//	etc/email/auto_approve  whose email completes the registration
//	                        (justify=email); no [allowed]: nobody
//
// Each has an [allowed] and a [blocked] section of rules, one a line ('#'
// starts a comment); an email passes if a rule of [allowed] and none of
// [blocked] matches:
//
//	Aaddress  the whole address
//	Ddomain   the domain or a subdomain ("D*.domain" too)
//	Sdomain   the domain only
//	Ptext     a part of the address
//	%         every address
//
// A missing file is an empty one: every contact email, no auto-approval.
// They replace etc/whitemail and etc/banemail (whitemail is the [allowed]
// of auto_approve, banemail its [blocked]), which sites convert by hand.
package emaillist

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ContactPath, AutoApprovePath: the lists in BBSHOME.
func ContactPath(bbsHome string) string { return filepath.Join(bbsHome, "etc", "email", "contact") }
func AutoApprovePath(bbsHome string) string {
	return filepath.Join(bbsHome, "etc", "email", "auto_approve")
}

// List is a parsed list file.
type List struct {
	Allowed, Blocked []string // rules
}

// Parse reads a list file. Rules out of a section are an error.
func Parse(r io.Reader) (List, error) {
	var l List
	var sect *[]string
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		switch strings.ToLower(line) {
		case "":
			continue
		case "[allowed]":
			sect = &l.Allowed
			continue
		case "[blocked]":
			sect = &l.Blocked
			continue
		}
		if sect == nil {
			return l, fmt.Errorf("line %d: %q before [allowed] or [blocked]", n, line)
		}
		if !strings.ContainsRune("ADSP%", rune(line[0])) {
			return l, fmt.Errorf("line %d: %q is not A, D, S, P or %%", n, line)
		}
		*sect = append(*sect, line)
	}
	return l, sc.Err()
}

// Match tells whether rule matches email (lower case).
func Match(rule, email string) bool {
	at := strings.LastIndexByte(email, '@')
	if at < 0 {
		return false
	}
	c := strings.ToLower(rule[1:])
	switch rule[0] {
	case '%':
		return true
	case 'A':
		return email == c
	case 'P':
		return c != "" && strings.Contains(email, c)
	case 'S':
		return email[at+1:] == c
	case 'D':
		c = strings.TrimLeft(c, "*.@")
		if c == "" || len(email) <= len(c) || !strings.HasSuffix(email, c) {
			return false
		}
		b := email[len(email)-len(c)-1]
		return b == '.' || b == '@'
	}
	return false
}

func matchAny(rules []string, email string) bool {
	for _, r := range rules {
		if Match(r, email) {
			return true
		}
	}
	return false
}

// Allows tells whether email passes l; with no [allowed] rules, it passes
// if noAllowed.
func (l List) Allows(email string, noAllowed bool) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	ok := noAllowed
	if len(l.Allowed) > 0 {
		ok = matchAny(l.Allowed, email)
	}
	return ok && !matchAny(l.Blocked, email)
}

// watched is a list file, read again when it changes.
type watched struct {
	path    string
	mu      sync.Mutex
	list    List
	mtime   time.Time
	checked time.Time
}

func (w *watched) get() List {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now := time.Now(); now.Sub(w.checked) >= time.Second {
		w.checked = now
		fi, err := os.Stat(w.path)
		switch {
		case err != nil:
			w.list, w.mtime = List{}, time.Time{}
		case !fi.ModTime().Equal(w.mtime):
			if f, err := os.Open(w.path); err == nil {
				l, err := Parse(f)
				f.Close()
				if err == nil {
					w.list, w.mtime = l, fi.ModTime()
				} // else keep the last good one
			}
		}
	}
	return w.list
}

// Policy checks emails against the two lists of a BBSHOME.
type Policy struct {
	contact, approve watched
}

// NewPolicy is the Policy of the lists in bbsHome.
func NewPolicy(bbsHome string) *Policy {
	return &Policy{contact: watched{path: ContactPath(bbsHome)},
		approve: watched{path: AutoApprovePath(bbsHome)}}
}

// Check tells whether email may be a contact email, and whether it
// completes the registration (only if it may be a contact email).
func (p *Policy) Check(email string) (contact, autoApprove bool) {
	contact = p.contact.get().Allows(email, true)
	return contact, contact && p.approve.get().Allows(email, false)
}
