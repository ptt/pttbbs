// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"bof/lib/svcctl"
	"bof/lib/svcrpc"
	"bof/service/stat/model"
	"bof/service/stat/protocol"
)

var defaultBBSHome = "/home/bbs"

func parseUserTarget(target string, req *model.Request) {
	req.UserID = target
}

func printUsage() {
	fmt.Println("Usage: stat.ctl [-socket path] [-json] <action> [options...]")
	fmt.Println("\nActions:")
	fmt.Println("  status                         Show service status, tracked users, uptime")
	fmt.Println("  get <userid>               Show today's stats for a user")
	fmt.Println("  inc_post <userid>          Increment today's post count for a user")
	fmt.Println("  add_mail <userid> [count]  Add to today's mail count for a user (default: 1)")
	fmt.Println("  set <userid> <post> <mail> Set user's post and mail counts")
	fmt.Println("  reset <userid>             Reset user's today stats to 0")
	fmt.Println("  save                           Trigger immediate flush to disk")
	fmt.Println("  prune                          Prune expired entries for previous dates")
	fmt.Println("  " + svcctl.CommonUsage)
}

func main() { svcctl.Exit(run()) }

func run() int {
	bbsHome := cmp.Or(os.Getenv("BBSHOME"), defaultBBSHome)
	defaultSocket := filepath.Join(bbsHome, "run", "stat.svc.sock")

	socketPath := flag.String("socket", defaultSocket, "Path to UNIX domain socket")
	jsonOutput := flag.Bool("json", false, "Output results in JSON format")

	flag.Parse()

	args := flag.Args()
	if len(args) == 0 {
		printUsage()
		return 1
	}

	action := args[0]
	if code, done := svcctl.Common(svcctl.Options{Name: "stat.svc", Socket: *socketPath, Ping: svcrpc.Ping}, args); done {
		return code
	}

	var req model.Request
	req.Action = strings.ToUpper(action)

	switch action {
	case "status", "stat":
		req.Action = "STATUS"

	case "get":
		if len(args) < 2 {
			fmt.Println("Usage: stat.ctl get <userid>")
			return 1
		}
		parseUserTarget(args[1], &req)

	case "inc_post":
		if len(args) < 2 {
			fmt.Println("Usage: stat.ctl inc_post <userid>")
			return 1
		}
		parseUserTarget(args[1], &req)

	case "inc_song":
		if len(args) < 2 {
			fmt.Println("Usage: stat.ctl inc_song <userid>")
			return 1
		}
		parseUserTarget(args[1], &req)

	case "add_mail":
		if len(args) < 2 {
			fmt.Println("Usage: stat.ctl add_mail <userid> [count]")
			return 1
		}
		parseUserTarget(args[1], &req)
		count := 1
		if len(args) >= 3 {
			if n, err := strconv.Atoi(args[2]); err == nil && n > 0 {
				count = n
			}
		}
		req.Count = count

	case "set":
		if len(args) < 4 {
			fmt.Println("Usage: stat.ctl set <userid> <post_count> <mail_count>")
			return 1
		}
		parseUserTarget(args[1], &req)
		p, err1 := strconv.Atoi(args[2])
		m, err2 := strconv.Atoi(args[3])
		if err1 != nil || err2 != nil {
			fmt.Println("Error: post_count and mail_count must be integers")
			return 1
		}
		p32 := int32(p)
		m32 := int32(m)
		req.PostCount = &p32
		req.MailCount = &m32

	case "reset":
		if len(args) < 2 {
			fmt.Println("Usage: stat.ctl reset <userid>")
			return 1
		}
		parseUserTarget(args[1], &req)
		req.Action = protocol.CmdSet
		zero := int32(0)
		req.PostCount = &zero
		req.MailCount = &zero

	case "save", "flush":
		req.Action = protocol.CmdSave

	case "prune":
		req.Action = protocol.CmdPrune

	default:
		fmt.Printf("Unknown action: %s\n\n", action)
		printUsage()
		return 1
	}

	resp, err := model.Ask(*socketPath, req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if *jsonOutput {
		out, _ := json.MarshalIndent(resp, "", "  ")
		fmt.Println(string(out))
		return 0
	}

	if !resp.Success {
		fmt.Fprintf(os.Stderr, "Error: %s: %s\n", resp.Error, resp.Message)
		return 1
	}

	switch action {
	case "status", "stat":
		st := resp.Status
		if st != nil {
			fmt.Printf("Date:          %s (%d)\n", model.FormatDate(st.Date), st.Date)
			fmt.Printf("Tracked Users: %d\n", st.TrackedUsers)
			fmt.Printf("Uptime:        %s\n", st.Uptime)
			fmt.Printf("Last Save:     %s\n", st.LastSave)
			fmt.Printf("Server Time:   %s\n", st.Now)
		}

	case "get":
		st := resp.Stats
		if st != nil {
			fmt.Printf("User:          %s\n", st.UserID)
			fmt.Printf("Date:          %s (%d)\n", model.FormatDate(st.Date), st.Date)
			fmt.Printf("Post Count:    %d\n", st.PostCount)
			fmt.Printf("Mail Count:    %d\n", st.MailCount)
			fmt.Printf("Song Count:    %d\n", st.SongCount)
		}

	case "inc_post":
		fmt.Printf("Post Count updated: %d\n", resp.PostCount)

	case "add_mail":
		fmt.Printf("Mail Count updated: %d\n", resp.MailCount)

	case "inc_song":
		fmt.Printf("Song Count updated: %d\n", resp.SongCount)

	default:
		if resp.Message != "" {
			fmt.Println(resp.Message)
		} else {
			fmt.Println("Success")
		}
	}
	return 0
}
