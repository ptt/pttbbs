// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"bof/service/nest/protocol"
)

const removeCommentsBatch = 10000 // what a search gives at most

// nest.ctl remove-comments: takes down the comments of a person that a
// search finds (BBS_SEARCH_COMMENTS), post by post (BBS_REMOVE_COMMENTS),
// as a moderator would: with the history, and each post rendered again.
func removeComments(args []string) int {
	return runRemoveComments(args, os.Stdout, time.Now())
}

func runRemoveComments(args []string, stdout io.Writer, now time.Time) int {
	fset := flag.NewFlagSet("remove-comments", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: nest.ctl remove-comments [flags] <author> [within_days=7]")
		fmt.Fprintln(fset.Output(), "  <author>: who has the name now (any case); - is anyone, and needs -q or -re.")
		fmt.Fprintln(fset.Output(), "  Times: today, yesterday, now, 7d/12h/30m (ago), Unix seconds, 2026-11-29[ 15:04[:05]] (local).")
		fset.PrintDefaults()
	}
	dryRun := fset.Bool("n", false, "only list the comments, remove nothing")
	community := fset.String("community", "", "only this community (board)")
	since := fset.String("since", "", "created at or after this `time` (instead of within_days)")
	until := fset.String("until", "", "created before this `time`")
	keyword := fset.String("q", "", "content has this `keyword` (any case)")
	re := fset.String("re", "", "content matches this Go `regexp`")
	mod := fset.String("mod", "sysop", "who removes them")
	reason := fset.String("reason", "", "shown in place of the comments")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	if fset.NArg() < 1 || fset.NArg() > 2 || fset.Arg(0) == "" {
		fset.Usage()
		return 2
	}
	days := 7
	if fset.NArg() == 2 {
		var err error
		if days, err = strconv.Atoi(fset.Arg(1)); err != nil || days <= 0 {
			return fail("remove-comments: bad within_days %q (flags go before <author>)", fset.Arg(1))
		}
	}
	author := fset.Arg(0)
	if author == "-" {
		if *keyword == "" && *re == "" {
			return fail("remove-comments: the comments of anyone need -q or -re")
		}
		author = ""
	}
	from, to, pattern, err := searchScope(*since, *until, days, *re, now)
	if err != nil {
		return fail("remove-comments: %v", err)
	}

	// All of them first: those removed would shift the pages.
	var found []protocol.Comment
	for page := 1; ; page++ {
		cs, err := search[protocol.Comment]("comment_id", protocol.CmdBBSSearchComments, protocol.SearchComments{
			Q: fromTerm(*keyword), CommunityName: *community, CreatorName: author, CurrentCreator: author != "",
			Sort: "Old", Page: page, Limit: removeCommentsBatch, Since: from, Until: to, Regexp: pattern,
		})
		if err != nil {
			return refused("remove-comments", err)
		}
		found = append(found, cs...)
		if len(cs) < removeCommentsBatch {
			break
		}
	}
	if *dryRun {
		var lines []string
		for _, c := range found {
			lines = append(lines, fmt.Sprintf("%d\t%s\t%s\t%d\t%s\t%d\t%s", c.ID, c.Community, c.File, c.Floor,
				oneLine(c.Creator), c.PublishedAt, oneLine(c.Content)))
		}
		printFound(stdout, lines, false, false, "ID\tCOMMUNITY\tPOST_FILE\tFLOOR\tAUTHOR\tDATE\tCONTENT", 5)
		fmt.Fprintf(stdout, "%d comments found, none removed (-n)\n", len(found))
		return 0
	}

	var posts []uint64
	floors := map[uint64][]string{}
	for _, c := range found {
		if floors[c.PostID] == nil {
			posts = append(posts, c.PostID)
		}
		floors[c.PostID] = append(floors[c.PostID], strconv.FormatUint(uint64(c.Floor), 10))
	}
	removed, rc := int64(0), 0
	for _, id := range posts {
		m, err := ask(protocol.CmdBBSRemoveComments, "post_id", id, "bbs_floor", floors[id],
			"person_name", *mod, "reason", fromTerm(*reason))
		if err != nil {
			rc = fail("remove-comments: post %d: %v", id, err)
			continue
		}
		removed += m.Int("removed")
	}
	fmt.Fprintf(stdout, "OK %d\n", removed)
	return rc
}
