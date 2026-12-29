// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strconv"

	"bof/service/nest/client"
	"bof/service/nest/protocol"
)

// archivePosts is "archive-posts": it tells only of the boards that change,
// and goes on with the others if one fails.
func archivePosts(args []string) int {
	keep, dry, all := 0, false, false
	var names []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "-keep", "--keep":
			if i++; i < len(args) {
				keep, _ = strconv.Atoi(args[i])
			}
		case "-dry-run", "--dry-run":
			dry = true
		case "-all", "--all":
			all = true
		default:
			names = append(names, a)
		}
	}
	if keep <= 0 || all == (len(names) > 0) {
		return fail("Usage: nest.ctl archive-posts -keep <posts> [-dry-run] <community>...|--all")
	}
	if all {
		list, _, err := client.List[protocol.Community](nest(), "community_id", protocol.CmdListCommunities)
		if err != nil {
			return fail("archive-posts failed: %v", err)
		}
		for _, c := range list {
			if c.DeletedAt == 0 {
				names = append(names, c.Name)
			}
		}
	}
	rc := 0
	for _, name := range names {
		m, err := ask(protocol.CmdBBSArchivePosts, "community_name", name, "bbs_keep", keep, "dry", dry)
		if err != nil {
			rc = fail("archive-posts %s failed: %v", name, err)
			continue
		}
		n, dropped := m.Int("count"), m.Int("bbs_dropped")
		switch {
		case dry && n > 0:
			fmt.Printf("%s: %d posts would be archived\n", name, n)
		case n > 0 || dropped > 0:
			fmt.Printf("%s: %d posts archived, %d out of the list\n", name, n, dropped)
		}
	}
	return rc
}
