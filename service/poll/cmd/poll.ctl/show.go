// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"bof/service/poll/client"
)

// flags makes a word of those set, or "-".
func flags(set map[string]bool, order string) string {
	var b strings.Builder
	for _, c := range order {
		if set[string(c)] {
			b.WriteRune(c)
		}
	}
	if b.Len() == 0 {
		return "-"
	}
	return b.String()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func b01(b bool) int {
	if b {
		return 1
	}
	return 0
}

// table is LIST_POLLS, with local times.
func table(polls []client.Listed) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tBID\tBOARD\tSTATUS\tFLAGS\tPUBLISHED\tCLOSE_AT\tCLOSED\tVOTERS\tPOST\tTITLE")
	at := func(t int64) string {
		if t <= 0 {
			return "-"
		}
		return time.Unix(t, 0).Format("2006-01-02 15:04")
	}
	for _, p := range polls {
		fmt.Fprintf(w, "%d\t%d\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%d\t%s\n", p.ID, p.CommunityID, orDash(p.Board),
			p.Status, flags(map[string]bool{"r": p.Removed, "p": p.Private, "d": p.ReportDue}, "rpd"),
			at(p.Published), at(p.CloseAt), at(p.Closed), p.Voters, p.PostID, p.Title)
	}
	w.Flush()
	return b.String()
}

// briefLine is a poll in a line, its fields split by tabs.
func briefLine(p client.Brief) string {
	return fmt.Sprintf("%d\t%d\t%d\t%s\t%d\t%s\n", p.ID, p.CloseAt, p.MaxChoices,
		flags(map[string]bool{"v": p.Voted, "s": p.Skipped, "p": p.Private}, "vsp"), p.PostID, p.Title)
}

// show is the results of a poll.
func show(d client.Detail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "poll %d %d %s %d %d %d %s\n", d.CommunityID, d.CreatorID, d.Status,
		b01(d.Removed), d.Published, d.Closed, orDash(d.Board))
	b.WriteString(briefLine(d.Brief))
	fmt.Fprintf(&b, "limits %d %d %d\n", b01(d.Private), d.RegisteredBefore, d.MinLoginDays)
	fmt.Fprintf(&b, "log %d %d %d %d\n", b01(d.LogVoter), b01(d.LogIP), b01(d.LogTime), b01(d.LogChoice))
	if d.Kind != "" {
		fmt.Fprintf(&b, "kind %s %d\n", d.Kind, d.MaxBadpost)
	}
	if d.PetitionType != "" {
		fmt.Fprintf(&b, "petition_type %s\n", d.PetitionType)
	}
	for _, o := range d.Options {
		fmt.Fprintf(&b, "option %d\t%d\t%s\n", o.ID, o.Votes, o.Text)
	}
	fmt.Fprintf(&b, "voters %d\n", d.Voters)
	for _, v := range d.VoterList {
		cs := make([]string, len(v.Choices))
		for i, c := range v.Choices {
			cs[i] = strconv.FormatInt(c, 10)
		}
		fmt.Fprintf(&b, "voter %d\t%d\t%s\t%s\n", v.PersonID, v.Time, v.IP, strings.Join(cs, ","))
	}
	for _, c := range d.Comments {
		fmt.Fprintf(&b, "comment %d %d\n%s", c.PersonID, len(c.Text), c.Text)
	}
	fmt.Fprintf(&b, "body %d\n%s", len(d.Body), d.Body)
	return b.String()
}
