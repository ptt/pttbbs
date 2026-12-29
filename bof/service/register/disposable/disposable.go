// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package disposable keeps the list of disposable (throwaway) email
// domains that may not be contact emails, as $BBSHOME/etc/disposable_domains:
// public lists fetched by Update (register.ctl update-disposable, from
// cron), plus the site's own etc/disposable_domains.local, less
// etc/disposable_domains.allow. A domain covers its subdomains.
package disposable

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultURLs are the public lists fetched by default: disposable/
// disposable-email-domains, gathered daily from many sources (about 110k
// domains, not the forwarding services of its strict list).
var DefaultURLs = []string{
	"https://raw.githubusercontent.com/disposable/disposable-email-domains/master/domains.txt",
}

// Path is the list made by Update; LocalPath and AllowPath are the site's.
func Path(bbsHome string) string      { return filepath.Join(bbsHome, "etc", "disposable_domains") }
func LocalPath(bbsHome string) string { return Path(bbsHome) + ".local" }
func AllowPath(bbsHome string) string { return Path(bbsHome) + ".allow" }

// Parse reads domains, one a line ('#' starts a comment), lower cased;
// lines that are no domain are skipped.
func Parse(r io.Reader) []string {
	var out []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		l := sc.Text()
		if i := strings.IndexByte(l, '#'); i >= 0 {
			l = l[:i]
		}
		l = strings.ToLower(strings.TrimSpace(l))
		l = strings.TrimPrefix(l, "@")
		if validDomain(l) {
			out = append(out, l)
		}
	}
	return out
}

func validDomain(d string) bool {
	if len(d) < 3 || len(d) > 253 || !strings.Contains(d, ".") || d[0] == '.' || d[len(d)-1] == '.' {
		return false
	}
	for _, c := range d {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

func readFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Parse(f), nil
}

// List is a set of domains.
type List map[string]bool

// Load reads the list at path (none: empty).
func Load(path string) (List, error) {
	ds, err := readFile(path)
	if err != nil {
		return nil, err
	}
	l := List{}
	for _, d := range ds {
		l[d] = true
	}
	return l, nil
}

// Has tells whether the domain of email (or a parent domain of it) is listed.
func (l List) Has(email string) bool {
	at := strings.LastIndexByte(email, '@')
	d := strings.ToLower(strings.TrimSpace(email[at+1:]))
	for d != "" {
		if l[d] {
			return true
		}
		i := strings.IndexByte(d, '.')
		if i < 0 {
			break
		}
		d = d[i+1:]
		if !strings.Contains(d, ".") {
			break // not a bare TLD
		}
	}
	return false
}

// Merge is the sorted union of lists, less allow.
func Merge(lists [][]string, allow []string) []string {
	no := map[string]bool{}
	for _, d := range allow {
		no[d] = true
	}
	set := map[string]bool{}
	for _, ds := range lists {
		for _, d := range ds {
			if !no[d] {
				set[d] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// Fetch gets the domains of a list at url.
func Fetch(c *http.Client, url string) ([]string, error) {
	resp, err := c.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return Parse(io.LimitReader(resp.Body, 64<<20)), nil
}

// Update fetches urls and writes Path with the site's own lists; it
// refuses a list less than half the size of the one there unless force
// (a broken download must not unblock everything). It returns the old
// and new sizes; with dry, it writes nothing.
func Update(bbsHome string, urls []string, force, dry bool) (int, int, error) {
	c := &http.Client{Timeout: 60 * time.Second}
	var lists [][]string
	fetched := 0
	for _, u := range urls {
		ds, err := Fetch(c, u)
		if err != nil {
			return 0, 0, err
		}
		fetched += len(ds)
		lists = append(lists, ds)
	}
	local, err := readFile(LocalPath(bbsHome))
	if err != nil {
		return 0, 0, err
	}
	allow, err := readFile(AllowPath(bbsHome))
	if err != nil {
		return 0, 0, err
	}
	merged := Merge(append(lists, local), allow)
	old, err := readFile(Path(bbsHome))
	if err != nil {
		return 0, 0, err
	}
	if len(urls) > 0 && fetched == 0 {
		return len(old), 0, fmt.Errorf("the lists fetched are empty")
	}
	if !force && len(merged)*2 < len(old) {
		return len(old), len(merged), fmt.Errorf("%d domains, less than half of the %d now: -force to take it", len(merged), len(old))
	}
	if dry {
		return len(old), len(merged), nil
	}
	tmp := Path(bbsHome) + ".tmp"
	body := "# Made by register.ctl update-disposable; add to " + filepath.Base(LocalPath(bbsHome)) +
		", take out in " + filepath.Base(AllowPath(bbsHome)) + ".\n" + strings.Join(merged, "\n") + "\n"
	if err := os.WriteFile(tmp, []byte(body), 0644); err != nil {
		return 0, 0, err
	}
	return len(old), len(merged), os.Rename(tmp, Path(bbsHome))
}

// Watcher is the list at a path, read again when the file changes.
type Watcher struct {
	Path    string
	mu      sync.Mutex
	list    List
	mtime   time.Time
	checked time.Time
}

// Has is List.Has on the list now (looked at most every 10 seconds).
func (w *Watcher) Has(email string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now := time.Now(); now.Sub(w.checked) > 10*time.Second || w.list == nil {
		w.checked = now
		var mt time.Time
		if fi, err := os.Stat(w.Path); err == nil {
			mt = fi.ModTime()
		}
		if w.list == nil || !mt.Equal(w.mtime) {
			if l, err := Load(w.Path); err == nil {
				w.list, w.mtime = l, mt
			} else if w.list == nil {
				w.list = List{}
			}
		}
	}
	return w.list.Has(email)
}
