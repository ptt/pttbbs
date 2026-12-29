// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bof/lib/svcrpc"
	"bof/lib/wire"
	"bof/service/nest/protocol"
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

// searchScope reads the options of when and -re that both searches have.
func searchScope(since, until string, days int, re string, now time.Time) (from, to int64, pattern string, err error) {
	if from, err = parseWhen(since, now); err != nil {
		return 0, 0, "", fmt.Errorf("-since: %v", err)
	}
	if to, err = parseWhen(until, now); err != nil {
		return 0, 0, "", fmt.Errorf("-until: %v", err)
	}
	if from == 0 && days > 0 {
		from = now.AddDate(0, 0, -days).Unix()
	}
	pattern = fromTerm(re)
	if _, err = regexp.Compile(pattern); err != nil {
		return 0, 0, "", fmt.Errorf("-re: %v", err)
	}
	return from, to, pattern, nil
}

// search sends the fields of req, and gives a list of T.
func search[T any](first, cmd string, req any) ([]T, error) {
	m, err := svcrpc.Call(getSocketPath(), 0, cmd, wire.Msg(req))
	if err != nil {
		return nil, err
	}
	return wire.List[T](m, first)
}

// printFound prints lines (each beginning with an ID): only the IDs, as they
// are, or as a table under header, with the time in column at to be read.
func printFound(stdout io.Writer, lines []string, ids, tsv bool, header string, at int) {
	if !ids && !tsv {
		for i, l := range lines {
			c := strings.Split(l, "\t")
			t, _ := strconv.ParseInt(c[at], 10, 64)
			c[at] = when(t, "2006-01-02 15:04")
			lines[i] = toTerm(strings.Join(c, "\t"))
		}
		table(stdout, append([]string{header}, lines...))
		return
	}
	for _, l := range lines {
		if ids {
			l, _, _ = strings.Cut(l, "\t")
		}
		fmt.Fprintln(stdout, l)
	}
}

func stateOf(removed, deleted bool) string {
	switch {
	case removed:
		return "removed"
	case deleted:
		return "deleted"
	}
	return "-"
}

// nest.ctl search-posts: posts by any of community, author, time,
// keyword or regexp (BBS_SEARCH_POSTS, Lemmy's Search for posts).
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
	from, to, pattern, err := searchScope(*since, *until, *days, *re, now)
	if err != nil {
		return fail("search-posts: %v", err)
	}
	posts, err := search[protocol.Post]("post_id", protocol.CmdBBSSearchPosts, protocol.SearchPosts{
		Q: fromTerm(strings.Join(fset.Args(), " ")), CommunityName: *community,
		CreatorName: *author, TitleOnly: *titleOnly, Sort: *sortBy,
		Page: *page, Limit: *limit, Since: from, Until: to, ShowRemoved: *removed, Regexp: pattern,
	})
	if err != nil {
		return fail("search-posts failed: %v", err)
	}
	var lines []string
	for _, p := range posts {
		lines = append(lines, fmt.Sprintf("%d\t%s\t%s\t%s\t%d\t%s\t%d\t%d\t%s", p.ID, p.Community, p.File, oneLine(p.Creator),
			p.PublishedAt, stateOf(p.Removed, p.Deleted), p.Upvotes-p.Downvotes, p.Comments, oneLine(p.Name)))
	}
	printFound(stdout, lines, *ids, *tsv, "ID\tCOMMUNITY\tPOST_FILE\tAUTHOR\tDATE\tSTATE\tSCORE\tCOMMENTS\tTITLE", 4)
	if !*ids && !*tsv && len(lines) >= *limit {
		fmt.Fprintf(os.Stderr, "(%d posts; there may be more: -page %d)\n", len(lines), *page+1)
	}
	return 0
}

// nest.ctl search-comments: comments by any of community, author, time,
// keyword or regexp (BBS_SEARCH_COMMENTS, Lemmy's Search for comments).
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
	from, to, pattern, err := searchScope(*since, *until, *days, *re, now)
	if err != nil {
		return fail("search-comments: %v", err)
	}
	comments, err := search[protocol.Comment]("comment_id", protocol.CmdBBSSearchComments, protocol.SearchComments{
		Q: fromTerm(strings.Join(fset.Args(), " ")), CommunityName: *community,
		CreatorName: *author, Sort: *sortBy, Page: *page, Limit: *limit,
		Since: from, Until: to, ShowRemoved: *removed, History: *history, Regexp: pattern,
	})
	if err != nil {
		return fail("search-comments failed: %v", err)
	}
	table := !*ids && !*tsv
	var lines []string
	for _, c := range comments {
		rev := strconv.FormatUint(uint64(c.Revision), 10)
		if table && c.Revision == 0 {
			rev = "-"
		}
		lines = append(lines, fmt.Sprintf("%d\t%s\t%s\t%d\t%s\t%d\t%s\t%s\t%s\t%s", c.ID, c.Community, c.File, c.Floor, oneLine(c.Creator),
			c.PublishedAt, stateOf(c.Removed, c.Deleted), orDash(oneLine(c.IP)), rev, oneLine(c.Content)))
	}
	printFound(stdout, lines, *ids, *tsv, "ID\tCOMMUNITY\tPOST_FILE\tFLOOR\tAUTHOR\tDATE\tSTATE\tIP\tREV\tCONTENT", 5)
	if table && len(lines) >= *limit {
		fmt.Fprintf(os.Stderr, "(%d comments; there may be more: -page %d)\n", len(lines), *page+1)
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
	m, err := ask(protocol.CmdBBSReindexComments, "since", max(sinceUnix, 0))
	if err != nil {
		return fail("reindex-comments failed: %v", err)
	}
	fmt.Fprintf(stdout, "scanned=%d indexed=%d\n", m.Int("scanned"), m.Int("indexed"))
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
	m, err := ask(protocol.CmdQuerySQL, "limit", *limit, "query", fromTerm(query))
	if err != nil {
		return fail("sql failed: %v", err)
	}
	var columns, values []string
	for _, f := range m {
		switch f.Key {
		case "column":
			columns = append(columns, oneLine(string(f.Value)))
		case "value":
			values = append(values, oneLine(string(f.Value)))
		}
	}
	lines := []string{strings.Join(columns, "\t")}
	for n := len(columns); n > 0 && len(values) >= n; values = values[n:] {
		lines = append(lines, strings.Join(values[:n], "\t"))
	}
	if *tsv {
		fmt.Fprintln(stdout, strings.Join(lines, "\n"))
	} else {
		for i, l := range lines {
			lines[i] = toTerm(l)
		}
		table(stdout, lines)
	}
	if m.Int("truncated") == 1 {
		fmt.Fprintf(os.Stderr, "(truncated at %d rows: -limit)\n", len(lines)-1)
	}
	return 0
}
