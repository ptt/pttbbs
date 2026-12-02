// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"pttbbs/nest/daemon"
)

var relTime = regexp.MustCompile(`^(\d+)([dhm])$`)

// parseWhen reads a time for -since/-until, in local time: today,
// yesterday, now, 7d/12h/30m (ago), Unix seconds, or a date
// (2006-01-02, 2006/01/02) with an optional 15:04[:05].
func parseWhen(s string, now time.Time) (int64, error) {
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch s {
	case "":
		return 0, nil
	case "now":
		return now.Unix(), nil
	case "today":
		return day.Unix(), nil
	case "yesterday":
		return day.AddDate(0, 0, -1).Unix(), nil
	}
	if m := relTime.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		unit := map[string]time.Duration{"d": 24 * time.Hour, "h": time.Hour, "m": time.Minute}[m[2]]
		return now.Add(-time.Duration(n) * unit).Unix(), nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && len(s) >= 9 {
		return n, nil
	}
	s = strings.ReplaceAll(s, "/", "-")
	for _, layout := range []string{"2006-01-02", "2006-01-02 15:04", "2006-01-02 15:04:05",
		"2006-01-02T15:04", "2006-01-02T15:04:05", time.RFC3339} {
		if t, err := time.ParseInLocation(layout, s, now.Location()); err == nil {
			return t.Unix(), nil
		}
	}
	return 0, fmt.Errorf("unknown time %q", s)
}

// nest.ctl search-posts: posts by any of community, author, time,
// keyword or regexp (SEARCH_POSTS, Lemmy's Search for posts).
func searchPosts(args []string) int {
	return runSearchPosts(args, os.Stdout, time.Now())
}

func runSearchPosts(args []string, stdout io.Writer, now time.Time) int {
	fset := flag.NewFlagSet("search-posts", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: nest.ctl search-posts [flags] [keyword...]")
		fmt.Fprintln(fset.Output(), "  The keyword (any case) is looked for in the title and the body (-title-only: the title).")
		fmt.Fprintln(fset.Output(), "  Times: today, yesterday, now, 7d/12h/30m (ago), Unix seconds, 2026-11-29[ 15:04[:05]] (local).")
		fset.PrintDefaults()
	}
	community := fset.String("community", "", "only this community (board)")
	author := fset.String("author", "", "only posts by this person (any case)")
	since := fset.String("since", "", "published at or after this `time`")
	until := fset.String("until", "", "published before this `time`")
	days := fset.Int("days", 0, "published in the last `N` days (when no -since)")
	re := fset.String("re", "", "title or body matches this Go `regexp`")
	titleOnly := fset.Bool("title-only", false, "look for the keyword (or -re) in the title only")
	removed := fset.Bool("removed", false, "include deleted and removed posts")
	sortBy := fset.String("sort", "New", "New, Old, TopAll or MostComments")
	limit := fset.Int("limit", 50, "at most `N` posts (up to 10000)")
	page := fset.Int("page", 1, "page `N` of -limit posts")
	ids := fset.Bool("ids", false, "print only the post IDs, one per line")
	tsv := fset.Bool("tsv", false, "print tab separated lines without a header")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	r := daemon.SearchPostsRequest{
		Q: fromTerm(strings.Join(fset.Args(), " ")), CommunityName: *community,
		CreatorName: *author, TitleOnly: *titleOnly, Sort: *sortBy,
		Page: *page, Limit: *limit, ShowRemoved: *removed, Regexp: fromTerm(*re),
	}
	var err error
	if r.Since, err = parseWhen(*since, now); err != nil {
		return fail("search-posts: -since: %v", err)
	}
	if r.Until, err = parseWhen(*until, now); err != nil {
		return fail("search-posts: -until: %v", err)
	}
	if r.Since == 0 && *days > 0 {
		r.Since = now.AddDate(0, 0, -*days).Unix()
	}
	if r.Regexp != "" {
		if _, err := regexp.Compile(r.Regexp); err != nil {
			return fail("search-posts: -re: %v", err)
		}
	}
	req, _ := json.Marshal(r)
	resp, payload, err := sendCmd(fmt.Sprintf("SEARCH_POSTS %d\n", len(req)), req)
	if err != nil {
		return fail("search-posts failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("search-posts failed: %s", resp)
	}
	lines := strings.Split(strings.TrimRight(string(payload), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	switch {
	case *ids:
		for _, l := range lines {
			fmt.Fprintln(stdout, strings.SplitN(l, "\t", 2)[0])
		}
	case *tsv:
		for _, l := range lines {
			fmt.Fprintln(stdout, l)
		}
	default:
		w := tabwriter.NewWriter(stdout, 0, 8, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tCOMMUNITY\tPOST_FILE\tAUTHOR\tDATE\tSTATE\tSCORE\tCOMMENTS\tTITLE")
		for _, l := range lines {
			c := strings.Split(l, "\t")
			if len(c) < 9 {
				continue
			}
			t, _ := strconv.ParseInt(c[4], 10, 64)
			c[4] = time.Unix(t, 0).Format("2006-01-02 15:04")
			fmt.Fprintln(w, toTerm(strings.Join(c, "\t")))
		}
		w.Flush()
		if len(lines) >= r.Limit {
			fmt.Fprintf(os.Stderr, "(%d posts; there may be more: -page %d)\n", len(lines), r.Page+1)
		}
	}
	return 0
}

// nest.ctl search-comments: comments by any of community, author, time,
// keyword or regexp (SEARCH_COMMENTS, Lemmy's Search for comments).
func searchComments(args []string) int {
	return runSearchComments(args, os.Stdout, time.Now())
}

func runSearchComments(args []string, stdout io.Writer, now time.Time) int {
	fset := flag.NewFlagSet("search-comments", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: nest.ctl search-comments [flags] [keyword...]")
		fmt.Fprintln(fset.Output(), "  The keyword (any case) is looked for in the comment content (-history: also history.pebble).")
		fmt.Fprintln(fset.Output(), "  Times: today, yesterday, now, 7d/12h/30m (ago), Unix seconds, 2026-11-29[ 15:04[:05]] (local).")
		fset.PrintDefaults()
	}
	community := fset.String("community", "", "only this community (board)")
	author := fset.String("author", "", "only comments by this person (any case)")
	since := fset.String("since", "", "created at or after this `time`")
	until := fset.String("until", "", "created before this `time`")
	days := fset.Int("days", 0, "created in the last `N` days (when no -since)")
	re := fset.String("re", "", "content matches this Go `regexp`")
	removed := fset.Bool("removed", false, "include deleted and removed comments")
	history := fset.Bool("history", false, "also search previous revisions in history.pebble")
	sortBy := fset.String("sort", "New", "New or Old")
	limit := fset.Int("limit", 50, "at most `N` comments (up to 10000)")
	page := fset.Int("page", 1, "page `N` of -limit comments")
	ids := fset.Bool("ids", false, "print only the comment IDs, one per line")
	tsv := fset.Bool("tsv", false, "print tab separated lines without a header")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	r := daemon.SearchCommentsRequest{
		Q: fromTerm(strings.Join(fset.Args(), " ")), CommunityName: *community,
		CreatorName: *author, Sort: *sortBy, Page: *page, Limit: *limit,
		ShowRemoved: *removed, History: *history, Regexp: fromTerm(*re),
	}
	var err error
	if r.Since, err = parseWhen(*since, now); err != nil {
		return fail("search-comments: -since: %v", err)
	}
	if r.Until, err = parseWhen(*until, now); err != nil {
		return fail("search-comments: -until: %v", err)
	}
	if r.Since == 0 && *days > 0 {
		r.Since = now.AddDate(0, 0, -*days).Unix()
	}
	if r.Regexp != "" {
		if _, err := regexp.Compile(r.Regexp); err != nil {
			return fail("search-comments: -re: %v", err)
		}
	}
	req, _ := json.Marshal(r)
	resp, payload, err := sendCmd(fmt.Sprintf("SEARCH_COMMENTS %d\n", len(req)), req)
	if err != nil {
		return fail("search-comments failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("search-comments failed: %s", resp)
	}
	lines := strings.Split(strings.TrimRight(string(payload), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	switch {
	case *ids:
		for _, l := range lines {
			fmt.Fprintln(stdout, strings.SplitN(l, "\t", 2)[0])
		}
	case *tsv:
		for _, l := range lines {
			fmt.Fprintln(stdout, l)
		}
	default:
		w := tabwriter.NewWriter(stdout, 0, 8, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tCOMMUNITY\tPOST_FILE\tFLOOR\tAUTHOR\tDATE\tSTATE\tIP\tREV\tCONTENT")
		for _, l := range lines {
			c := strings.Split(l, "\t")
			if len(c) < 10 {
				continue
			}
			t, _ := strconv.ParseInt(c[5], 10, 64)
			c[5] = time.Unix(t, 0).Format("2006-01-02 15:04")
			if c[8] == "0" {
				c[8] = "-"
			}
			fmt.Fprintln(w, toTerm(strings.Join(c, "\t")))
		}
		w.Flush()
		if len(lines) >= r.Limit {
			fmt.Fprintf(os.Stderr, "(%d comments; there may be more: -page %d)\n", len(lines), r.Page+1)
		}
	}
	return 0
}

// nest.ctl reindex-comments: backfills the 't' time index in comments.pebble.
func reindexComments(args []string) int {
	return runReindexComments(args, os.Stdout, time.Now())
}

func runReindexComments(args []string, stdout io.Writer, now time.Time) int {
	fset := flag.NewFlagSet("reindex-comments", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: nest.ctl reindex-comments [-since T | -days N]")
		fmt.Fprintln(fset.Output(), "  Backfills the comment time index for search-comments without -author.")
		fset.PrintDefaults()
	}
	since := fset.String("since", "", "only index comments created at or after this `time`")
	days := fset.Int("days", 0, "only index comments from the last `N` days (when no -since)")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	sinceUnix, err := parseWhen(*since, now)
	if err != nil {
		return fail("reindex-comments: -since: %v", err)
	}
	if sinceUnix == 0 && *days > 0 {
		sinceUnix = now.AddDate(0, 0, -*days).Unix()
	}
	cmd := "REINDEX_COMMENTS\n"
	if sinceUnix > 0 {
		cmd = fmt.Sprintf("REINDEX_COMMENTS %d\n", sinceUnix)
	}
	resp, _, err := sendCmd(cmd, nil)
	if err != nil {
		return fail("reindex-comments failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("reindex-comments failed: %s", resp)
	}
	if f := strings.Fields(resp); len(f) >= 3 {
		fmt.Fprintf(stdout, "scanned=%s indexed=%s\n", f[1], f[2])
	} else {
		fmt.Fprintln(stdout, resp)
	}
	return 0
}

// nest.ctl sql: a read-only query on meta.sqlite3 (QUERY_SQL).
func querySQL(args []string) int {
	return runQuerySQL(args, os.Stdin, os.Stdout)
}

func runQuerySQL(args []string, stdin io.Reader, stdout io.Writer) int {
	fset := flag.NewFlagSet("sql", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: nest.ctl sql [flags] <query...|->   (- reads the query from stdin)")
		fmt.Fprintln(fset.Output(), "  One SELECT, WITH or EXPLAIN on meta.sqlite3 (tables posts, ...), with")
		fmt.Fprintln(fset.Output(), "  communities.db attached as c (c.community, ...); read only. With several")
		fmt.Fprintln(fset.Output(), "  engines it runs on each (ORDER BY and LIMIT per engine), after an engine column.")
		fset.PrintDefaults()
	}
	limit := fset.Int("limit", 1000, "at most `N` rows (per engine)")
	tsv := fset.Bool("tsv", false, "print tab separated lines (header first)")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	query := strings.Join(fset.Args(), " ")
	if query == "-" {
		b, err := io.ReadAll(stdin)
		if err != nil {
			return fail("sql: %v", err)
		}
		query = string(b)
	}
	if strings.TrimSpace(query) == "" {
		fset.Usage()
		return 2
	}
	query = fromTerm(query)
	resp, payload, err := sendCmd(fmt.Sprintf("QUERY_SQL %d %d\n", *limit, len(query)), []byte(query))
	if err != nil {
		return fail("sql failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("sql failed: %s", resp)
	}
	if *tsv {
		stdout.Write(payload)
	} else {
		w := tabwriter.NewWriter(stdout, 0, 8, 2, ' ', 0)
		w.Write([]byte(toTerm(string(payload))))
		w.Flush()
	}
	if f := strings.Fields(resp); len(f) >= 4 && f[3] == "1" {
		fmt.Fprintf(os.Stderr, "(truncated at %s rows: -limit)\n", f[2])
	}
	return 0
}
