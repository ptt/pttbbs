// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"pttbbs/mailbox/daemon"
)

var relTime = regexp.MustCompile(`^(\d+)([dhm])$`)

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

func currentUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return "sysop"
}

func searchMails(args []string) int {
	return runSearchMails(args, os.Stdout, time.Now())
}

func runSearchMails(args []string, stdout io.Writer, now time.Time) int {
	fset := flag.NewFlagSet("search-mails", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: mailbox.ctl search-mails [flags] [keyword...]")
		fmt.Fprintln(fset.Output(), "  The keyword (any case) is looked for in the title and the body (-title-only: the title).")
		fmt.Fprintln(fset.Output(), "  Times: today, yesterday, now, 7d/12h/30m (ago), Unix seconds, 2026-11-29[ 15:04[:05]] (local).")
		fset.PrintDefaults()
	}
	mailbox := fset.String("mailbox", "", "only this mailbox (any case)")
	creator := fset.String("creator", "", "only mails sent by this userid (any case)")
	since := fset.String("since", "", "published at or after this `time`")
	until := fset.String("until", "", "published before this `time`")
	days := fset.Int("days", 0, "published in the last `N` days (when no -since)")
	re := fset.String("re", "", "title or body matches this Go `regexp`")
	titleOnly := fset.Bool("title-only", false, "look for the keyword (or -re) in the title only")
	trash := fset.Bool("trash", false, "include mails in the trash")
	sortBy := fset.String("sort", "New", "New or Old")
	limit := fset.Int("limit", 50, "at most `N` mails (up to 10000)")
	page := fset.Int("page", 1, "page `N` of -limit mails")
	ids := fset.Bool("ids", false, "print only the mail IDs, one per line")
	tsv := fset.Bool("tsv", false, "print tab separated lines without a header")
	del := fset.Bool("delete", false, "move matched mails to their mailboxes' trash (may be restored)")
	by := fset.String("by", "", "who deleted them (with -delete; default: OS user)")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	r := daemon.SearchMailsRequest{
		Q: fromTerm(strings.Join(fset.Args(), " ")), Mailbox: *mailbox, Creator: *creator,
		TitleOnly: *titleOnly, Sort: *sortBy, Page: *page, Limit: *limit,
		ShowTrash: *trash, Regexp: fromTerm(*re),
	}
	if *del {
		r.DeleteBy = *by
		if r.DeleteBy == "" {
			r.DeleteBy = currentUser()
		}
	}
	var err error
	if r.Since, err = parseWhen(*since, now); err != nil {
		return fail(fmt.Errorf("search-mails: -since: %v", err))
	}
	if r.Until, err = parseWhen(*until, now); err != nil {
		return fail(fmt.Errorf("search-mails: -until: %v", err))
	}
	if r.Since == 0 && *days > 0 {
		r.Since = now.AddDate(0, 0, -*days).Unix()
	}
	if r.Regexp != "" {
		if _, err := regexp.Compile(r.Regexp); err != nil {
			return fail(fmt.Errorf("search-mails: -re: %v", err))
		}
	}
	payload, _ := json.Marshal(r)
	rep, err := cl.Do(fmt.Sprintf("BBS_SEARCH_PRIVATE_MESSAGES %d", len(payload)), payload)
	if err != nil {
		return fail(err)
	}
	defer rep.Close()
	count := int(rep.Int(0))
	deleted := int(rep.Int(1))
	lines, err := rep.Lines(count)
	if err != nil {
		return fail(err)
	}
	switch {
	case *tsv:
		for _, l := range lines {
			fmt.Fprintln(stdout, l)
		}
	case *ids:
		for _, l := range lines {
			if id, _, ok := strings.Cut(l, "\t"); ok {
				fmt.Fprintln(stdout, id)
			}
		}
	default:
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tMAILBOX\tFILE\tCREATOR\tTIME\tSTATE\tSIZE\tTITLE")
		for _, l := range lines {
			f := strings.SplitN(l, "\t", 8)
			if len(f) < 8 {
				continue
			}
			ts := f[4]
			if sec, err := strconv.ParseInt(ts, 10, 64); err == nil {
				ts = time.Unix(sec, 0).Format("2006-01-02 15:04")
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				f[0], f[1], f[2], f[3], ts, f[5], f[6], textToTerm(f[7]))
		}
		tw.Flush()
		if *del {
			fmt.Fprintf(stdout, "%d mails matched, %d moved to trash\n", count, deleted)
		}
	}
	return 0
}
