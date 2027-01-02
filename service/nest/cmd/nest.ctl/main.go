// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"bof-site/cbbs"
	"bof-site/fhdr"
	"bof-site/term"
	"bof/lib/svcctl"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
	"bof/service/nest/client"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/siteapi"
)

var (
	flagSocket   = flag.String("socket", "", "Path to nest.svc UNIX socket (default $BBSHOME/run/nest.svc.sock)")
	flagEncoding = flag.String("encoding", "auto", term.EncodingUsage)
)

func getSocketPath() string {
	if *flagSocket != "" {
		return *flagSocket
	}
	env := os.Getenv("NEST_SOCK")
	if env != "" {
		return env
	}
	bbshome := cbbs.BBSHome()
	if bbshome != "" {
		candidate := filepath.Join(bbshome, "run", "nest.svc.sock")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	if _, err := os.Stat("/tmp/post.sock"); err == nil {
		return "/tmp/post.sock"
	}
	if bbshome != "" {
		return filepath.Join(bbshome, "run", "nest.svc.sock")
	}
	return "/tmp/post.sock"
}

func nest() *client.Client { return &client.Client{Socket: getSocketPath()} }

// ask sends a command to nest.svc, and waits as long as it takes.
func ask(cmd string, kv ...any) (svcmsg.Msg, error) { return nest().Call(cmd, kv...) }

// table prints lines, whose fields have tabs between, in columns.
func table(out io.Writer, lines []string) {
	w := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	for _, l := range lines {
		fmt.Fprintln(w, l)
	}
	w.Flush()
}

// clean makes a text one field of a table.
func clean(s string) string {
	return strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(strings.TrimRight(s, "\r\n"))
}

// oneLine is clean that loses nothing: what it replaces is escaped.
func oneLine(s string) string {
	return strings.NewReplacer("\\", "\\\\", "\t", "\\t", "\n", "\\n", "\r", "\\r").Replace(s)
}

func orDash(s string) string { return cmp.Or(s, "-") }

func when(t int64, layout string) string { return time.Unix(t, 0).Format(layout) }

// splitOpts separates the -options in args (anywhere) from the rest.
func splitOpts(args []string) (pos []string, opts map[string]bool) {
	opts = map[string]bool{}
	for _, a := range args {
		if len(a) > 1 && strings.HasPrefix(a, "-") {
			opts[a] = true
		} else {
			pos = append(pos, a)
		}
	}
	return pos, opts
}

// noDash is an argument that "-" leaves out.
func noDash(s string) string {
	if s == "-" {
		return ""
	}
	return s
}

// formatOpt is the body format -markdown asks for ("bbs" without it).
func formatOpt(opts map[string]bool) string {
	if opts["-markdown"] {
		return model.BodyFormatMarkdown.Name()
	}
	return model.BodyFormatBBS.Name()
}

// getRecord returns a post, and its body if asked.
func getRecord(t postTarget, withBody bool) (p protocol.Post, body []byte, err error) {
	m, err := ask(protocol.CmdBBSGetPostRecord, t.fields("with_body", withBody)...)
	if err != nil {
		return p, nil, err
	}
	body, _ = m.Get("body")
	return p, body, wire.Get(m, &p)
}

// -----------------------------------------------------------------------------
// Unified Post Target (<post_id> or <post_file>@<community>)
// -----------------------------------------------------------------------------

type postTarget struct {
	postID    uint64
	community string
	postFile  string
	isFile    bool
}

// fields is the fields that name the post, and more.
func (t postTarget) fields(more ...any) []any {
	if t.isFile {
		return append([]any{"community_name", t.community, "bbs_post_file", t.postFile}, more...)
	}
	return append([]any{"post_id", t.postID}, more...)
}

// parsePostArg parses the post argument from args starting at index `idx`.
// Supports:
//  1. "<post_file>@<community>" (e.g. M.111.A.001@Marginalman)
//  2. "<post_id>" (e.g. 123)
//  3. 2-argument legacy fallback: "<community> <post_file>" (e.g. "Marginalman M.111.A.001")
func parsePostArg(args []string, idx int) (postTarget, int, error) {
	if idx >= len(args) {
		return postTarget{}, 0, fmt.Errorf("missing post argument (<post_id> or <post_file>@<community>)")
	}

	arg := args[idx]

	// 1. post_file@community
	if atIdx := strings.Index(arg, "@"); atIdx != -1 {
		postFile := arg[:atIdx]
		community := arg[atIdx+1:]
		if postFile == "" || community == "" {
			return postTarget{}, 0, fmt.Errorf("invalid post format '%s', expected <post_file>@<community>", arg)
		}
		return postTarget{
			community: community,
			postFile:  postFile,
			isFile:    true,
		}, 1, nil
	}

	// 2. numeric post_id
	if id, err := strconv.ParseUint(arg, 10, 64); err == nil {
		return postTarget{
			postID: id,
			isFile: false,
		}, 1, nil
	}

	// 3. 2-argument legacy fallback: args[idx] is community, args[idx+1] is post_file
	if idx+1 < len(args) {
		community := args[idx]
		postFile := args[idx+1]
		if strings.Contains(postFile, ".") {
			return postTarget{
				community: community,
				postFile:  postFile,
				isFile:    true,
			}, 2, nil
		}
	}

	return postTarget{}, 0, fmt.Errorf("invalid post identifier '%s': must be numeric <post_id> or <post_file>@<community>", arg)
}

func main() {
	svcctl.Exit(run())
}

// fail prints the message with log and returns exit code 1.
func fail(format string, a ...any) int {
	log.Printf(format, a...)
	return 1
}

// refused is for the commands whose errors from nest.svc scripts read on
// stdout, with exit code 0.
func refused(what string, err error) int {
	var e *client.Error
	if errors.As(err, &e) {
		fmt.Printf("ERR %v\n", e)
		return 0
	}
	return fail("%s failed: %v", what, err)
}

// refusedOn is refused, but a post ID that is not there is a failure.
func refusedOn(t postTarget, what string, err error) int {
	var e *client.Error
	if !t.isFile && errors.As(err, &e) && e.Name == "couldnt_find_post" && e.Message != "not a crosspost" {
		return fail("Error: post %d not found", t.postID)
	}
	return refused(what, err)
}

func run() int {
	flag.Parse()
	siteapi.Legacy = fhdr.NewLegacy()
	model.SetSite(fhdr.Codec{MBUTF8: !cbbs.MBIsBig5()}.ImportText(cbbs.BBSName()), cbbs.MyHostname())
	args := flag.Args()

	if len(args) == 0 {
		printUsage()
		return 0
	}
	if err := setTermEncoding(*flagEncoding); err != nil {
		return fail("Error: %v", err)
	}

	cmd := args[0]
	switch cmd {
	case "restart":
		return svcctl.Main(svcctl.Options{Name: "nest.svc", Socket: getSocketPath(), Ping: svcrpc.Ping}, args[1:])

	case "stop":
		return svcctl.StopMain(svcctl.Options{Name: "nest.svc", Socket: getSocketPath()}, args[1:])

	case "ping":
		if err := svcrpc.Ping(getSocketPath()); err != nil {
			return fail("Error: %v", err)
		}
		fmt.Println("OK")

	case "daily-backup", "inc-backup":
		return dailyBackup(args[1:])

	case "import-moderation":
		return importModeration(args[1:])

	case "render-modlog":
		return renderModlog(args[1:])

	case "reports":
		return listReports(args[1:])

	case "modlog":
		return listModlog(args[1:])

	case "bans":
		return listBans(args[1:])

	case "import-bans":
		return importBans()

	case "render-bans":
		return renderBans(args[1:])

	case "extract-backup", "export-community":
		return extractBackup(args[0], args[1:])

	case "dump":
		return dump(args[1:])

	case "search-posts":
		return searchPosts(args[1:])

	case "search-comments":
		return searchComments(args[1:])

	case "reindex-comments":
		return reindexComments(args[1:])

	case "upgrade-hidden":
		return convertHidden(args[1:])
	case "upgrade-persons":
		return convertPersons(args[1:])
	case "count-persons":
		return countPersons()

	case "sql":
		return querySQL(args[1:])

	case "backup":
		// nest.ctl backup [name | dir]
		//   name: each engine writes to <DataDir>/backup/<name> on its own disk.
		//   dir:  anything containing a '/' is a directory, resolved here because
		//         the daemon has its own working directory.
		dest := ""
		if len(args) >= 2 {
			dest = args[1]
		}
		if strings.Contains(dest, "/") {
			abs, err := filepath.Abs(dest)
			if err != nil {
				return fail("Error: %v", err)
			}
			dest = abs
		}
		dirs, took, err := backup(dest)
		if err != nil {
			return fail("backup failed: %v", err)
		}
		fmt.Printf("Backup completed in %v:\n%s\n", took, strings.Join(dirs, "\n"))
		fmt.Println("To restore: stop nest.svc, copy each directory's *.pebble (and communities.db,")
		fmt.Println("in the first one) back into its engine's data dir, remove meta.sqlite3*")
		fmt.Println("there and start nest.svc: it rebuilds meta.sqlite3 (about 25 minutes for")
		fmt.Println("48M posts) before serving. communities.db cannot be rebuilt at all.")

	case "add-file":
		if len(args) < 5 {
			return fail("Usage: nest.ctl add-file <community> <post_file> <author> <title> [creator_id]")
		}
		var uid uint64
		if len(args) >= 6 {
			val, _ := strconv.ParseUint(args[5], 10, 64)
			uid = val
		}
		m, err := ask(protocol.CmdCreatePost, "community_name", args[1], "bbs_post_file", args[2], "creator_name", args[3],
			"creator_id", uid, "published_at", time.Now().Unix(), "name", fromTerm(args[4]))
		if err != nil {
			return refused("add-file", err)
		}
		fmt.Printf("OK %s\n", m.Text("post_id"))

	case "add":
		pos, opts := splitOpts(args[1:])
		if len(pos) != 4 {
			return fail("Usage: nest.ctl add <community> <author> <title> <content> [-markdown]")
		}
		now := time.Now().Unix()
		file := fmt.Sprintf("M.%d.A.%03X", now, rand.IntN(0x1000))
		m, err := ask(protocol.CmdCreatePost, "community_name", pos[0], "bbs_post_file", file, "creator_name", pos[1],
			"published_at", now, "name", fromTerm(pos[2]), "body", fromTerm(pos[3]),
			"bbs_body_format", formatOpt(opts))
		if err != nil {
			return refused("add", err)
		}
		fmt.Printf("OK %s\n", m.Text("post_id"))

	case "comment":
		if len(args) < 4 {
			return fail("Usage: nest.ctl comment <post> <author> <content> [ip] [creator_id]\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		if len(args) <= nextIdx+1 {
			return fail("Usage: nest.ctl comment <post> <author> <content> [ip] [creator_id]")
		}
		author := args[nextIdx]
		content := fromTerm(args[nextIdx+1])
		ip := "127.0.0.1"
		if len(args) > nextIdx+2 {
			ip = noDash(args[nextIdx+2])
		}
		var uid uint64
		if len(args) > nextIdx+3 {
			val, _ := strconv.ParseUint(args[nextIdx+3], 10, 64)
			uid = val
		}
		var legType uint8 = 3 // default 箭頭
		if len(args) > nextIdx+4 {
			val, _ := strconv.Atoi(args[nextIdx+4])
			legType = uint8(val)
		}
		p, _, err := getRecord(target, false) // for its score
		if err != nil {
			return refusedOn(target, "comment", err)
		}
		m, err := ask(protocol.CmdCreateComment, "post_id", p.ID, "creator_name", author, "creator_id", uid, "bbs_ip", ip,
			"published_at", time.Now().Unix(), "content", content, "bbs_type", uint32(legType))
		if err != nil {
			return refused("comment", err)
		}
		status := "NEW"
		if m.Int("bbs_merged") == 1 {
			status = "MERGED"
		}
		fmt.Printf("OK %d %d %d %s %s\n", m.Int("bbs_floor"), m.Int("published_at"), p.Upvotes-p.Downvotes, status, m.Text("comment_id"))

	case "api":
		// Any command, e.g. nest.ctl api GET_POSTS community_name=Test
		if len(args) < 2 {
			return fail("Usage: nest.ctl api <COMMAND> [field=value ...]")
		}
		var kv []any
		for _, a := range args[2:] {
			k, v, ok := strings.Cut(fromTerm(a), "=")
			if !ok || k == "" {
				return fail("api: not field=value: %s", a)
			}
			kv = append(kv, k, v)
		}
		m, err := ask(args[1], kv...)
		if err != nil {
			return fail("api failed: %v", err)
		}
		for _, f := range m {
			fmt.Printf("%s=%s\n", f.Key, toTerm(string(f.Value)))
		}

	case "get-comment":
		if len(args) < 2 {
			return fail("Usage: nest.ctl get-comment <comment_id>")
		}
		if _, err := strconv.ParseUint(args[1], 10, 64); err != nil {
			return fail("Invalid comment ID: %s", args[1])
		}
		m, err := ask(protocol.CmdBBSGetCommentRecord, "comment_id", args[1])
		var c protocol.Comment
		if err == nil {
			err = wire.Get(m, &c)
		}
		if err != nil {
			return fail("get-comment failed: %v", err)
		}
		fmt.Printf("Comment #%s is floor %d of post %d:\n", args[1], c.Floor, c.PostID)
		fmt.Println(toTerm(commentLine(c)))

	case "vote", "vote-file":
		if len(args) < 3 {
			return fail("Usage: nest.ctl vote <post> <user> [1|-1|0] [creator_id] [ip] [ctime]\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		if len(args) <= nextIdx {
			return fail("Usage: nest.ctl vote <post> <user> [1|-1|0] [creator_id] [ip] [ctime]")
		}
		user := args[nextIdx]
		voteVal := 1
		if len(args) > nextIdx+1 {
			voteVal, _ = strconv.Atoi(args[nextIdx+1])
		}
		var uid uint64
		if len(args) > nextIdx+2 {
			v, _ := strconv.ParseUint(args[nextIdx+2], 10, 64)
			uid = v
		}
		var ip string
		var ctime int64
		if len(args) > nextIdx+3 {
			ip = noDash(args[nextIdx+3])
		}
		if len(args) > nextIdx+4 {
			ctime, _ = strconv.ParseInt(args[nextIdx+4], 10, 64)
		}
		m, err := ask(protocol.CmdCreatePostLike, target.fields("creator_name", user, "creator_id", uid, "score", voteVal,
			"bbs_ip", ip, "published_at", ctime)...)
		if err != nil {
			return refused("vote", err)
		}
		fmt.Printf("OK %d %d\n", m.Int("bbs_upvotes_change"), m.Int("bbs_downvotes_change"))

	case "votes", "votes-file":
		if len(args) < 2 {
			return fail("Usage: nest.ctl votes <post>\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, _, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		votes, _, err := client.List[protocol.PostLike](nest(), "person_name", protocol.CmdListPostLikes, target.fields()...)
		if err != nil {
			return fail("votes failed: %v", err)
		}
		if len(votes) == 0 {
			fmt.Println("No votes")
			return 0
		}
		lines := []string{"USER\tTOKEN\tVOTE\tTIME\tIP"}
		for _, v := range votes {
			vote := "+1"
			if v.Score == -1 {
				vote = "-1"
			}
			lines = append(lines, fmt.Sprintf("%s\t%d\t%s\t%s\t%s", v.Person, v.PersonID, vote, when(v.PublishedAt, "01/02 15:04:05"), v.IP))
		}
		table(os.Stdout, lines)

	case "get", "get-post":
		if len(args) < 2 {
			return fail("Usage: nest.ctl get <post>\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, _, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		p, body, err := getRecord(target, true)
		if err != nil {
			return refused("get", err)
		}
		fmt.Println(toTerm(fmt.Sprintf("OK %d %d %s %s %s %d %d %d %d %d %d %d %d", p.ID, p.ParentID, p.Community, p.File,
			p.Creator, p.CreatorID, p.PublishedAt, p.Modes, p.Upvotes, p.Downvotes, p.Comments, len(p.Name), len(body))))
		if len(p.Name)+len(body) > 0 {
			fmt.Println(toTerm(p.Name + string(body)))
		}

	case "get-content":
		// The content as nest.svc keeps it (UTF-8), not the rendered article.
		pos, opts := splitOpts(args[1:])
		if len(pos) < 1 || len(pos) > 2 {
			return fail("Usage: nest.ctl get-content <post> [file] [-big5]")
		}
		target, _, err := parsePostArg(pos, 0)
		if err != nil {
			return fail("get-content failed: %v", err)
		}
		_, body, err := getRecord(target, true)
		if err != nil {
			return fail("get-content failed: %v", err)
		}
		if opts["-big5"] {
			body = fhdr.Codec{}.EncodeContent(body)
		}
		if len(pos) == 2 && pos[1] != "-" {
			if err := os.WriteFile(pos[1], body, 0644); err != nil {
				return fail("get-content failed: %v", err)
			}
		} else {
			os.Stdout.Write(body)
		}

	case "repair":
		return repair(args[1:])

	case "repair-names":
		return repairNames(args[1:])

	case "overwrite-content":
		pos, opts := splitOpts(args[1:])
		if len(pos) != 2 {
			return fail("Usage: nest.ctl overwrite-content <post> <file|-> [-touch] [-big5]")
		}
		var body []byte
		var err error
		if pos[1] == "-" {
			body, err = io.ReadAll(os.Stdin)
		} else {
			body, err = os.ReadFile(pos[1])
		}
		if err != nil {
			return fail("overwrite-content failed: %v", err)
		}
		if opts["-big5"] {
			var escaped bool
			if body, escaped = (fhdr.Codec{}).EscapeContent(body); escaped {
				fmt.Fprintln(os.Stderr, "nest.ctl: bytes that are not Big5-UAO kept as escapes")
			}
		}
		target, _, err := parsePostArg(pos[:1], 0)
		if err != nil {
			return fail("overwrite-content failed: %v", err)
		}
		m, err := ask(protocol.CmdBBSSetPostBody, target.fields("body", body, "touch", opts["-touch"])...)
		if err != nil {
			return fail("overwrite-content failed: %v", err)
		}
		fmt.Printf("OK %d\n", m.Int("updated_at"))

	case "remove-comments":
		return removeComments(args[1:])

	case "remove-posts":
		if len(args) < 2 {
			return fail("Usage: nest.ctl remove-posts <author> [within_days=7]")
		}
		days := 7
		if len(args) >= 3 {
			days, _ = strconv.Atoi(args[2])
		}
		m, err := ask(protocol.CmdBBSRemovePersonPosts, "creator_name", args[1], "days", days)
		if err != nil {
			return refused(cmd, err)
		}
		fmt.Printf("OK %d\n", m.Int("count"))

	case "archive-posts":
		return archivePosts(args[1:])

	case "archive-deleted", "purge-deleted":
		// archive-deleted hides old taken-down posts from recycle bins while
		// keeping their data; purge-deleted deletes them permanently.
		cmd := protocol.CmdBBSArchiveDeletedPosts
		if args[0] == "purge-deleted" {
			cmd = protocol.CmdBBSPurgeDeletedPosts
		}
		usage := "Usage: nest.ctl " + args[0] + " -days <more_than_days>"
		days := 0
		switch {
		case len(args) == 3 && args[1] == "-days":
			days, _ = strconv.Atoi(args[2])
		case len(args) == 2:
			days, _ = strconv.Atoi(args[1])
		}
		if days <= 0 {
			return fail("%s", usage)
		}
		if _, err := ask(cmd, "days", days); err != nil {
			return fail("%s failed: %v", args[0], err)
		}

	case "list":
		if len(args) < 2 {
			return fail("Usage: nest.ctl list <community> [count [start]]")
		}
		comm := args[1]
		count := 20
		if len(args) >= 3 {
			if c, err := strconv.Atoi(args[2]); err == nil && c > 0 {
				count = c
			}
		}
		start := 0
		if len(args) >= 4 {
			if s, err := strconv.Atoi(args[3]); err == nil && s >= 0 {
				start = s
			}
		}
		deleted := len(args) >= 5 && strings.EqualFold(args[4], "deleted")
		posts, m, err := client.List[protocol.Post](nest(), "post_id", protocol.CmdBBSGetPostRecords,
			"community_name", comm, "limit", count, "offset", start, "deleted", deleted)
		if err != nil {
			return fail("List failed: %v", err)
		}
		if len(posts) == 0 {
			fmt.Printf("No posts found in %s\n", comm)
			return 0
		}
		lines := []string{"ID\tPOST_FILE\tAUTHOR\tDATE\tSCORE\tCOMMENTS\tTITLE"}
		for _, p := range posts {
			lines = append(lines, toTerm(fmt.Sprintf("%d\t%s\t%s\t%s\t%d\t%d\t%s", p.ID, p.File, p.Creator,
				when(p.PublishedAt, "01/02 15:04"), p.Upvotes-p.Downvotes, p.Comments, clean(p.Name))))
		}
		table(os.Stdout, lines)
		fmt.Printf("(Showing %d of %d posts)\n", len(posts), m.Int("total"))

	case "render", "render-file":
		if len(args) < 2 {
			return fail("Usage: nest.ctl render <post> [output] [--legacy-format]\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		outPath := "" // to stdout
		legacyFormat := false
		for i := 1 + consumed; i < len(args); i++ {
			arg := args[i]
			if arg == "--legacy-format" || arg == "-legacy-format" || arg == "--legacy" {
				legacyFormat = true
			} else if !strings.HasPrefix(arg, "-") && outPath == "" {
				outPath = arg
				if abs, err := filepath.Abs(outPath); err == nil {
					outPath = abs
				}
			}
		}
		m, err := ask(protocol.CmdBBSRenderPost, target.fields("path", outPath, "legacy", legacyFormat)...)
		if err != nil {
			return fail("Render failed: %v", err)
		}
		if outPath == "" {
			content, _ := m.Get("content")
			os.Stdout.Write(toTermBytes(content))
		} else {
			fmt.Printf("OK %d\n", m.Int("bbs_bytes"))
		}

	case "import-board":
		if len(args) < 2 {
			return fail("Usage: nest.ctl import-board <board>|--all [render_target] [--overwrite] [--dry-run] [--workers N] [--jobs N] [--limit N] [--offset N] [--no-merge] [--commentd-db PATH]")
		}
		comm := args[1]
		renderTarget := "-"
		overwrite := false
		limit := 0
		offset := 0
		noMerge := false
		commentdDB := "-"
		legacyFormat := false
		dryRun := false
		workers := 0
		jobs := 1

		for i := 2; i < len(args); i++ {
			arg := args[i]
			if (arg == "--jobs" || arg == "-jobs" || arg == "-j") && i+1 < len(args) {
				jobs, _ = strconv.Atoi(args[i+1])
				i++
			} else if strings.HasPrefix(arg, "--jobs=") {
				jobs, _ = strconv.Atoi(strings.TrimPrefix(arg, "--jobs="))
			} else if arg == "--overwrite" || arg == "-overwrite" {
				overwrite = true
			} else if arg == "--dry-run" || arg == "-dry-run" || arg == "--dryrun" || arg == "-n" {
				dryRun = true
			} else if (arg == "--workers" || arg == "-workers" || arg == "-w") && i+1 < len(args) {
				workers, _ = strconv.Atoi(args[i+1])
				i++
			} else if strings.HasPrefix(arg, "--workers=") {
				workers, _ = strconv.Atoi(strings.TrimPrefix(arg, "--workers="))
			} else if strings.HasPrefix(arg, "-workers=") {
				workers, _ = strconv.Atoi(strings.TrimPrefix(arg, "-workers="))
			} else if strings.HasPrefix(arg, "-w=") {
				workers, _ = strconv.Atoi(strings.TrimPrefix(arg, "-w="))
			} else if arg == "--limit" && i+1 < len(args) {
				limit, _ = strconv.Atoi(args[i+1])
				i++
			} else if strings.HasPrefix(arg, "--limit=") {
				limit, _ = strconv.Atoi(strings.TrimPrefix(arg, "--limit="))
			} else if arg == "--offset" && i+1 < len(args) {
				offset, _ = strconv.Atoi(args[i+1])
				i++
			} else if strings.HasPrefix(arg, "--offset=") {
				offset, _ = strconv.Atoi(strings.TrimPrefix(arg, "--offset="))
			} else if arg == "--no-merge" || arg == "--no-merge-consecutive" {
				noMerge = true
			} else if (arg == "--commentd-db" || arg == "-commentd-db") && i+1 < len(args) {
				commentdDB = args[i+1]
				i++
			} else if strings.HasPrefix(arg, "--commentd-db=") {
				commentdDB = strings.TrimPrefix(arg, "--commentd-db=")
			} else if strings.HasPrefix(arg, "-commentd-db=") {
				commentdDB = strings.TrimPrefix(arg, "-commentd-db=")
			} else if arg == "--re-render" || arg == "-re-render" {
				if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					renderTarget = args[i+1]
					i++
				} else {
					renderTarget = "boards"
				}
			} else if (arg == "--render-target" || arg == "-render-target") && i+1 < len(args) {
				renderTarget = args[i+1]
				i++
			} else if strings.HasPrefix(arg, "--render-target=") {
				renderTarget = strings.TrimPrefix(arg, "--render-target=")
			} else if arg == "--legacy-format" || arg == "-legacy-format" || arg == "--legacy" {
				legacyFormat = true
			} else if !strings.HasPrefix(arg, "-") && renderTarget == "-" {
				renderTarget = arg
				if abs, err := filepath.Abs(renderTarget); err == nil {
					renderTarget = abs
				}
			}
		}

		if commentdDB != "-" && commentdDB != "" {
			if abs, err := filepath.Abs(commentdDB); err == nil {
				commentdDB = abs
			}
		}

		importOne := func(board, prefix string, out io.Writer) (func(io.Writer), error) {
			return importBoard(prefix, out, dryRun, "community_name", board, "dir", noDash(renderTarget), "overwrite", overwrite,
				"limit", limit, "offset", offset, "no_merge", noMerge, "commentd_db", noDash(commentdDB),
				"legacy", legacyFormat, "dry", dryRun, "workers", workers)
		}
		printMode := func() {
			if dryRun {
				fmt.Println("    Mode: dry-run (simulation only, database and disk will not be modified)")
			}
			if workers > 0 {
				fmt.Printf("    Workers: %d\n", workers)
			}
			if renderTarget != "-" && renderTarget != "" {
				fmt.Printf("    Render target: %s\n", renderTarget)
			} else {
				fmt.Println("    Re-render: disabled (default, import to DB only)")
			}
			if overwrite {
				fmt.Println("    Mode: overwrite (clearing existing board data)")
			}
			if commentdDB != "-" && commentdDB != "" {
				fmt.Printf("    Commentd DB: %s\n", commentdDB)
			}
		}

		if comm == "--all" || comm == "-all" {
			// Every board in .BRD, one after another, e.g. before
			// switching the backend to nest.svc.
			if renderTarget != "-" && renderTarget != "boards" && renderTarget != "cache" {
				return fail("import-board --all: the render target must be boards or cache (one directory per board), not %s", renderTarget)
			}
			boards, skipped, err := boardsToImport(cbbs.BBSHome(), filepath.Join(cbbs.BBSHome(), ".BRD"))
			if err != nil {
				return fail("import-board --all: read .BRD failed: %v", err)
			}
			fmt.Printf("[*] Importing %d boards from .BRD (%d without .DIR skipped)...\n", len(boards), len(skipped))
			printMode()
			if jobs > 1 {
				fmt.Printf("    Jobs: %d boards at a time\n", jobs)
			}
			failed := eachBoard(boards, jobs, importOne)
			fmt.Printf("[+] %d boards done, %d failed\n", len(boards)-len(failed), len(failed))
			if !dryRun {
				// Copies imported before their sources.
				if err := linkCrossposts(); err != nil {
					fmt.Printf("[!] link-crossposts failed: %v\n", err)
				}
				// Also communities imported before (with the import time).
				if err := fixCommunityPublished(); err != nil {
					fmt.Printf("[!] fix-published failed: %v\n", err)
				}
			}
			if len(failed) > 0 {
				fmt.Printf("    Failed: %s\n", strings.Join(failed, " "))
				return 1
			}
			break
		}

		fmt.Printf("[*] Starting fast Go migration for board '%s'...\n", comm)
		printMode()
		report, err := importOne(comm, "", os.Stdout)
		if err != nil {
			return fail("[!] Migration failed: %v", err)
		}
		report(os.Stdout)

	case "render-community":
		// render-community <community>|--all [output_dir|boards|cache] [--legacy-format] [--jobs N]
		//   boards: into the board directories, the cache that mbbsd reads.
		//   cache (the default for one community): $BBSHOME/cache/<community>.
		if len(args) < 2 {
			return fail("Usage: nest.ctl render-community <community>|--all [output_dir|boards|cache] [--legacy-format] [--jobs N]")
		}
		comm := args[1]
		target := ""
		legacyFormat := false
		jobs := 1
		for i := 2; i < len(args); i++ {
			arg := args[i]
			if arg == "--legacy-format" || arg == "-legacy-format" || arg == "--legacy" {
				legacyFormat = true
			} else if (arg == "--jobs" || arg == "-jobs" || arg == "-j") && i+1 < len(args) {
				jobs, _ = strconv.Atoi(args[i+1])
				i++
			} else if strings.HasPrefix(arg, "--jobs=") {
				jobs, _ = strconv.Atoi(strings.TrimPrefix(arg, "--jobs="))
			} else if !strings.HasPrefix(arg, "-") {
				target = arg
			}
		}
		fmtStr := "modern"
		if legacyFormat {
			fmtStr = "legacy"
		}
		// outDir is where the files of board go, as sent to nest.svc.
		outDir := func(board string) string {
			switch target {
			case "boards":
				return "boards"
			case "", "cache":
				return filepath.Join(cbbs.BBSHome(), "cache", board)
			}
			if abs, err := filepath.Abs(target); err == nil {
				return abs
			}
			return target
		}
		render := func(board, prefix string, out io.Writer) (func(io.Writer), error) {
			dir := outDir(board)
			if dir != "boards" {
				_ = os.MkdirAll(dir, 0755)
			}
			m, err := watch(prefix, out, protocol.CmdBBSRenderCommunity, "community_name", board, "dir", dir, "legacy", legacyFormat)
			if err != nil {
				return nil, err
			}
			return func(w io.Writer) {
				fmt.Fprintf(w, "[+] Render completed in %ss: %d posts rendered into %s (format: %s)\n", seconds(m), m.Int("posts"), dir, fmtStr)
			}, nil
		}

		if comm == "--all" || comm == "-all" {
			// Every board in .BRD that has a .DIR, e.g. after import-board
			// --all and sync-dir --all when switching to nest.svc.
			if target != "boards" && target != "cache" {
				return fail("render-community --all: the target must be boards or cache (one directory per board), not %q", target)
			}
			boards, skipped, err := boardsToImport(cbbs.BBSHome(), filepath.Join(cbbs.BBSHome(), ".BRD"))
			if err != nil {
				return fail("render-community --all: read .BRD failed: %v", err)
			}
			fmt.Printf("[*] Rendering %d boards from .BRD into %s (format: %s; %d without .DIR skipped)...\n", len(boards), target, fmtStr, len(skipped))
			if jobs > 1 {
				fmt.Printf("    Jobs: %d boards at a time\n", jobs)
			}
			failed := eachBoard(boards, jobs, render)
			fmt.Printf("[+] %d boards done, %d failed\n", len(boards)-len(failed), len(failed))
			if len(failed) > 0 {
				fmt.Printf("    Failed: %s\n", strings.Join(failed, " "))
				return 1
			}
			break
		}

		fmt.Printf("[*] Rendering community '%s' into %s (format: %s)...\n", comm, outDir(comm), fmtStr)
		report, err := render(comm, "", os.Stdout)
		if err != nil {
			return fail("[!] Render failed: %v", err)
		}
		report(os.Stdout)

	case "update", "update-file", "edit", "edit-file":
		args, opts := splitOpts(args)
		if len(args) < 4 {
			return fail("Usage: nest.ctl update <post> <title> <content> [editor] [-markdown|-bbs]\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		if len(args) < nextIdx+2 {
			return fail("Usage: nest.ctl update <post> <title> <content> [editor]")
		}
		editor := "sysop"
		if len(args) >= nextIdx+3 {
			editor = args[nextIdx+2]
		}
		kv := target.fields("person_name", editor, "name", fromTerm(args[nextIdx]), "body", fromTerm(args[nextIdx+1]))
		// The format only if asked: none keeps it.
		if opts["-markdown"] || opts["-bbs"] {
			kv = append(kv, "bbs_body_format", formatOpt(opts))
		}
		m, err := ask(protocol.CmdEditPost, kv...)
		if err != nil {
			return refused("update", err)
		}
		if rev := m.Int("bbs_revision"); rev == 0 {
			fmt.Printf("OK 0 NO_CHANGE %d\n", m.Int("updated_at"))
		} else {
			fmt.Printf("OK %d %d\n", rev, m.Int("updated_at"))
		}

	case "update-title", "update-title-file", "edit-title", "edit-title-file":
		if len(args) < 3 {
			return fail("Usage: nest.ctl update-title <post> <title> [editor]\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		if len(args) <= nextIdx {
			return fail("Usage: nest.ctl update-title <post> <title> [editor]")
		}
		editor := "sysop"
		if len(args) >= nextIdx+2 {
			editor = args[nextIdx+1]
		}
		m, err := ask(protocol.CmdEditPost, target.fields("person_name", editor, "name", fromTerm(args[nextIdx]))...)
		if err != nil {
			return refused("update-title", err)
		}
		fmt.Printf("OK %d\n", m.Int("bbs_revision"))

	case "comments", "comments-file":
		if len(args) < 2 {
			return fail("Usage: nest.ctl comments <post> [start [limit]]\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		start := 1
		limit := 1000
		if len(args) > nextIdx {
			if s, err := strconv.Atoi(args[nextIdx]); err == nil && s > 0 {
				start = s
			}
		}
		if len(args) > nextIdx+1 {
			if l, err := strconv.Atoi(args[nextIdx+1]); err == nil && l > 0 {
				limit = l
			}
		}
		comments, m, err := client.List[protocol.Comment](nest(), "comment_id", protocol.CmdBBSGetCommentRecords,
			target.fields("bbs_start", start, "limit", limit)...)
		if err != nil {
			return refused("comments", err)
		}
		printComments(comments, m.Int("total"))

	case "update-comment", "update-comment-file", "edit-comment", "edit-comment-file":
		if len(args) < 4 {
			return fail("Usage: nest.ctl update-comment <post> <seq> <content> [editor]\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		if len(args) <= nextIdx+1 {
			return fail("Usage: nest.ctl update-comment <post> <seq> <content> [editor]")
		}
		seq := args[nextIdx]
		editor := "sysop"
		if len(args) > nextIdx+2 {
			editor = args[nextIdx+2]
		}
		m, err := ask(protocol.CmdEditComment, target.fields("bbs_floor", seq, "person_name", editor, "content", fromTerm(args[nextIdx+1]))...)
		if err != nil {
			return refusedOn(target, "update-comment", err)
		}
		if rev := m.Int("bbs_revision"); rev == 0 {
			fmt.Println("OK 0 NO_CHANGE")
		} else {
			fmt.Printf("OK %d\n", rev)
		}

	case "history", "history-file", "post-history", "post-history-file":
		if len(args) < 2 {
			return fail("Usage: nest.ctl history <post> [rev]\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		rev := 0
		if len(args) > nextIdx {
			rev, _ = strconv.Atoi(args[nextIdx])
		}
		if err := printPostHistory(target, rev); err != nil {
			return fail("History failed: %v", err)
		}

	case "comment-history", "comment-history-file":
		if len(args) < 3 {
			return fail("Usage: nest.ctl comment-history <post> <seq> [rev]\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		if len(args) <= nextIdx {
			return fail("Usage: nest.ctl comment-history <post> <seq> [rev]")
		}
		seq := args[nextIdx]
		rev := 0
		if len(args) > nextIdx+1 {
			rev, _ = strconv.Atoi(args[nextIdx+1])
		}
		if err := printCommentHistory(target, seq, rev); err != nil {
			return fail("Comment history failed: %v", err)
		}

	case "crosspost", "share":
		if len(args) < 3 {
			return fail("Usage: nest.ctl crosspost <src_post> <target_post> <operator> [person_id]\n  <post>: <post_id> or <post_file>@<community>")
		}
		srcTarget, srcConsumed, srcErr := parsePostArg(args, 1)
		if srcErr != nil {
			return fail("Error parsing src_post: %v", srcErr)
		}
		tgtTarget, tgtConsumed, tgtErr := parsePostArg(args, 1+srcConsumed)
		if tgtErr != nil {
			return fail("Error parsing target_post: %v", tgtErr)
		}
		if !tgtTarget.isFile {
			p, _, err := getRecord(tgtTarget, false)
			if err != nil {
				return fail("Error: target_post: %v", err)
			}
			tgtTarget.community, tgtTarget.postFile = p.Community, p.File
		}
		nextIdx := 1 + srcConsumed + tgtConsumed
		operator := "sysop"
		if len(args) > nextIdx {
			operator = args[nextIdx]
		}
		token := "0"
		if len(args) > nextIdx+1 {
			token = args[nextIdx+1]
		}
		m, err := ask(protocol.CmdBBSCreateCrosspost, srcTarget.fields("to_community_name", tgtTarget.community,
			"to_bbs_post_file", tgtTarget.postFile, "creator_name", operator, "creator_id", token,
			"published_at", time.Now().Unix())...)
		if err != nil {
			return refused("crosspost", err)
		}
		fmt.Printf("OK %s %d\n", m.Text("id"), m.Int("count"))

	case "link-crossposts":
		if err := linkCrossposts(); err != nil {
			return fail("link-crossposts failed: %v", err)
		}

	case "fix-published":
		if err := fixCommunityPublished(args[1:]...); err != nil {
			return fail("fix-published failed: %v", err)
		}

	case "crossposts", "shares", "list-crossposts":
		if len(args) < 2 {
			fmt.Fprintf(os.Stderr, "Usage: nest.ctl crossposts <post>\n  <post>: <post_id> or <post_file>@<community>\n")
			return 1
		}
		target, _, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		copies, _, err := client.List[protocol.Crosspost](nest(), "community_name", protocol.CmdBBSGetCrossposts, target.fields()...)
		if err != nil {
			return refusedOn(target, "get crossposts", err)
		}
		lines := []string{"COMMUNITY\tPOST_FILE\tOPERATOR\tCREATED_AT"}
		for _, c := range copies {
			lines = append(lines, fmt.Sprintf("%s\t%s\t%s\t%s", c.Community, c.File, c.Creator, when(c.PublishedAt, "01/02/2006 15:04:05")))
		}
		table(os.Stdout, lines)

	case "origin", "source":
		if len(args) < 2 {
			fmt.Fprintf(os.Stderr, "Usage: nest.ctl origin <post>\n  <post>: <post_id> or <post_file>@<community>\n")
			return 1
		}
		target, _, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		m, err := ask(protocol.CmdBBSGetCrosspostParent, target.fields()...)
		var p protocol.Post
		if err == nil {
			err = wire.Get(m, &p)
		}
		if err != nil {
			return refusedOn(target, "get origin", err)
		}
		fmt.Printf("Origin Community : %s\n", p.Community)
		fmt.Printf("Origin Post File : %s\n", p.File)
		fmt.Printf("Original CreatorName  : %s\n", p.Creator)
		fmt.Printf("Original Title   : %s\n", toTerm(p.Name))
		fmt.Printf("Crossposted By   : %s\n", m.Text("bbs_crossposted_by"))
		fmt.Printf("Crossposted At   : %s\n", when(m.Int("bbs_crossposted_at"), "01/02/2006 15:04:05"))

	case "fetch", "fetch-file", "pull", "pull-file":
		if len(args) < 3 {
			fmt.Fprintf(os.Stderr, "Usage: nest.ctl fetch <post> <output_path>\n  <post>: <post_id> or <post_file>@<community>\n")
			return 1
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		if len(args) <= nextIdx {
			return fail("Usage: nest.ctl fetch <post> <output_path>")
		}
		m, err := ask(protocol.CmdBBSFetchPost, target.fields("path", args[nextIdx])...)
		if err != nil {
			return refusedOn(target, "fetch", err)
		}
		name, _ := m.Get("name")
		fmt.Printf("OK %d %d %s\n", m.Int("updated_at"), len(name), m.Text("bbs_body_format"))

	case "split-site-sig":
		// Takes the site signatures (origin, address, edit lines) out of
		// the bodies kept with them, before nest.svc kept them apart.
		var comms []string
		dryRun, all := false, false
		for _, arg := range args[1:] {
			switch strings.TrimLeft(arg, "-") {
			case "dry-run", "dryrun", "n":
				dryRun = true
			case "all":
				all = true
			default:
				comms = append(comms, arg)
			}
		}
		if all {
			boards, _, err := boardsToImport(cbbs.BBSHome(), filepath.Join(cbbs.BBSHome(), ".BRD"))
			if err != nil {
				return fail("split-site-sig --all: read .BRD failed: %v", err)
			}
			comms = append(comms, boards...)
		}
		if len(comms) == 0 {
			return fail("Usage: nest.ctl split-site-sig <community>...|--all [--dry-run]")
		}
		var posts, split, rendered int64
		var failed []string
		for i, c := range comms {
			m, err := ask(protocol.CmdBBSSplitSiteSig, "community_name", c, "dry", dryRun)
			if err != nil {
				fmt.Printf("[%d/%d] [!] %s: %v\n", i+1, len(comms), c, err)
				failed = append(failed, c)
				continue
			}
			p, sp, r := m.Int("posts"), m.Int("split"), m.Int("rendered")
			fmt.Printf("[%d/%d] %s: %d posts, %d split, %d rendered\n", i+1, len(comms), c, p, sp, r)
			posts, split, rendered = posts+p, split+sp, rendered+r
		}
		fmt.Printf("[+] %d posts, %d split, %d rendered again", posts, split, rendered)
		if dryRun {
			fmt.Print(" (dry run: nothing written)")
		}
		fmt.Println()
		if len(failed) > 0 {
			return fail("split-site-sig: %d failed: %s", len(failed), strings.Join(failed, " "))
		}

	case "sync-dir":
		if len(args) < 2 {
			return fail("Usage: nest.ctl sync-dir <board>|--all [--only-scores | --full | --rebuild] [--prune] [--prune-missing] [--add-missing] [--dry-run]")
		}
		comm := args[1]
		dryRun := false
		modes := map[string]bool{}
		for _, arg := range args[2:] {
			switch mode := strings.TrimLeft(arg, "-"); mode {
			case "dry-run", "dryrun", "n":
				dryRun = true
			case "only-scores":
				// default
			case "full", "prune", "add-missing", "prune-missing", "rebuild":
				modes[mode] = true
			default:
				return fail("sync-dir: unknown argument: %s", arg)
			}
		}
		// --all: every board of .BRD with posts of its own, e.g. to write
		// the scores and numbers of comments of nest.svc into the .DIR of
		// every board after import-board --all.
		if comm == "--all" || comm == "-all" {
			boards, _, err := boardsToImport(cbbs.BBSHome(), filepath.Join(cbbs.BBSHome(), ".BRD"))
			if err != nil {
				return fail("sync-dir --all: read .BRD failed: %v", err)
			}
			var failed []string
			for i, b := range boards {
				fmt.Printf("[%d/%d] ", i+1, len(boards))
				if err := syncDir(b, dryRun, modes); err != nil {
					fmt.Printf("[!] %s: %v\n", b, err)
					failed = append(failed, b)
				}
			}
			if len(failed) > 0 {
				return fail("sync-dir --all: %d board(s) failed: %s", len(failed), strings.Join(failed, " "))
			}
			break
		}
		if err := syncDir(comm, dryRun, modes); err != nil {
			return fail("sync-dir failed: %v", err)
		}

	case "remove-community":
		// Lemmy's RemoveCommunity, by the system (mod 0), as mbbsd does
		// when a board is deleted.
		if len(args) < 2 {
			return fail("Usage: nest.ctl remove-community <community> [reason]")
		}
		comm := args[1]
		m, err := ask(protocol.CmdRemoveCommunity, "community_name", comm, "reason", fromTerm(strings.Join(args[2:], " ")))
		if err != nil {
			return fail("remove-community failed: %v", err)
		}
		if id := m.Int("community_id"); id == 0 {
			fmt.Printf("Community '%s' is unknown to nest.svc; nothing removed.\n", comm)
		} else {
			fmt.Printf("Community '%s' (#%d) removed; its posts are kept until 'nest.ctl purge-community #%d'.\n", comm, id, id)
		}

	case "purge-community":
		if len(args) < 2 {
			return fail("Usage: nest.ctl purge-community <community>|#<id>")
		}
		m, err := ask(protocol.CmdPurgeCommunity, "community_name", args[1])
		if err != nil {
			return fail("purge-community failed: %v", err)
		}
		fmt.Printf("Community '%s' (#%d) purged: %d posts and %d comments removed.\n", args[1], m.Int("community_id"), m.Int("posts"), m.Int("comments"))

	case "rename-community":
		if len(args) < 3 {
			return fail("Usage: nest.ctl rename-community <old> <new>")
		}
		m, err := ask(protocol.CmdBBSRenameCommunity, "community_name", args[1], "new_community_name", args[2])
		if err != nil {
			return fail("rename-community failed: %v", err)
		}
		if id := m.Int("community_id"); id == 0 {
			fmt.Printf("Community '%s' is unknown to nest.svc; nothing renamed.\n", args[1])
		} else {
			fmt.Printf("Community #%d renamed from '%s' to '%s'.\n", id, args[1], args[2])
		}

	case "merge-community":
		if len(args) < 3 {
			return fail("Usage: nest.ctl merge-community <from> <to>")
		}
		m, err := ask(protocol.CmdBBSMergeCommunity, "community_name", args[1], "to_community_name", args[2])
		if err != nil {
			return fail("merge-community failed: %v", err)
		}
		fmt.Printf("Moved %d posts from '%s' to '%s'.\n", m.Int("moved"), args[1], args[2])
		if n := m.Int("collisions"); n != 0 {
			fmt.Printf("%d posts were left in '%s' as '%s' already has their post files.\n", n, args[1], args[2])
		}

	case "restore-community":
		return restoreCommunity(args[1:])

	case "lock-community":
		return lockCommunity(args[1:])

	case "unlock-community":
		return unlockCommunity(args[1:])

	case "locks", "community-locks":
		return listCommunityLocks()

	case "move-community":
		if len(args) < 3 {
			return fail("Usage: nest.ctl move-community <community> <engine>")
		}
		m, err := ask(protocol.CmdBBSMoveCommunity, "community_name", args[1], "shard", args[2])
		if err != nil {
			return fail("move-community failed: %v", err)
		}
		fmt.Printf("Moved '%s' with %d posts to engine %s.\n", args[1], m.Int("moved"), args[2])

	case "communities", "list-communities":
		list, _, err := client.List[protocol.Community](nest(), "community_id", protocol.CmdListCommunities)
		if err != nil {
			return fail("communities failed: %v", err)
		}
		lines := []string{"ID\tNAME\tCATEGORY\tFLAGS\tCREATED\tDELETED\tMODERATORS\tTITLE"}
		for _, c := range list {
			deleted := "-"
			if c.DeletedAt != 0 {
				deleted = when(c.DeletedAt, "2006-01-02 15:04")
			}
			lines = append(lines, toTerm(fmt.Sprintf("%d\t%s\t%s\t0x%08x\t%s\t%s\t%s\t%s", c.ID, c.Name, clean(c.Category), c.Attr,
				when(c.PublishedAt, "2006-01-02 15:04"), deleted, c.Moderators, clean(c.Title))))
		}
		table(os.Stdout, lines)

	case "community", "get-community":
		if len(args) < 2 {
			return fail("Usage: nest.ctl community <community>|#<id>")
		}
		m, err := ask(protocol.CmdGetCommunity, "community_name", args[1])
		if err != nil {
			return fail("community failed: %v", err)
		}
		text, _ := m.Get("text")
		fmt.Print(toTerm(string(text)))
		if len(text) > 0 && text[len(text)-1] != '\n' {
			fmt.Println()
		}

	case "import-boards":
		dryRun := len(args) >= 2 && strings.TrimLeft(args[1], "-") == "dry-run"
		m, err := ask(protocol.CmdBBSSyncBoards, "dry", dryRun)
		if err != nil {
			return fail("import-boards failed: %v", err)
		}
		for _, p := range m.Texts("problem") {
			fmt.Printf("[!] %s\n", p)
		}
		verb := "Imported"
		if dryRun {
			verb = "Would import"
		}
		fmt.Printf("%s %d boards of %d records in .BRD (%d empty or links skipped, %d failed).\n", verb,
			m.Int("upserted"), m.Int("records"), m.Int("skipped"), m.Int("failed"))

	case "purge", "purge-post", "purge-post-file":
		if len(args) < 2 {
			return fail("Usage: nest.ctl purge <post>\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, _, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		if _, err := ask(protocol.CmdPurgePost, target.fields()...); err != nil {
			return refused("purge", err)
		}
		fmt.Print("OK")

	case "remove", "remove-post":
		// Lemmy's RemovePost, as the site's operator (or mod): nest.svc
		// keeps the post as removed, with the reason.
		if len(args) < 2 {
			return fail("Usage: nest.ctl remove <post> [mod] [reason]\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		mod := "sysop"
		if len(args) > nextIdx {
			mod = args[nextIdx]
		}
		reason := ""
		if len(args) > nextIdx+1 {
			reason = fromTerm(strings.Join(args[nextIdx+1:], " "))
		}
		m, err := ask(protocol.CmdRemovePost, target.fields("person_name", mod, "reason", reason)...)
		if err != nil {
			return refused("remove", err)
		}
		fmt.Printf("OK %d", m.Int("bbs_revision"))

	case "recover", "recover-post":
		// Puts a deleted or removed post back (Discourse's recover).
		if len(args) < 2 {
			return fail("Usage: nest.ctl recover <post>\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, _, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		if _, err := ask(protocol.CmdBBSRestorePost, target.fields()...); err != nil {
			return refused("recover", err)
		}
		fmt.Print("OK")

	case "remove-comment":
		// Lemmy's RemoveComment, as the site's operator (or mod).
		if len(args) < 3 {
			return fail("Usage: nest.ctl remove-comment <post> <seq> [mod] [reason]\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		if len(args) <= nextIdx {
			return fail("Usage: nest.ctl remove-comment <post> <seq> [mod] [reason]")
		}
		seq := args[nextIdx]
		mod := "sysop"
		if len(args) > nextIdx+1 {
			mod = args[nextIdx+1]
		}
		reason := ""
		if len(args) > nextIdx+2 {
			reason = fromTerm(strings.Join(args[nextIdx+2:], " "))
		}
		m, err := ask(protocol.CmdRemoveComment, target.fields("bbs_floor", seq, "person_name", mod, "reason", reason)...)
		if err != nil {
			return refusedOn(target, "remove-comment", err)
		}
		fmt.Printf("OK %d", m.Int("bbs_revision"))

	case "recover-comment":
		if len(args) < 3 {
			return fail("Usage: nest.ctl recover-comment <post> <seq>\n  <post>: <post_id> or <post_file>@<community>")
		}
		target, consumed, err := parsePostArg(args, 1)
		if err != nil {
			return fail("Error: %v", err)
		}
		nextIdx := 1 + consumed
		if len(args) <= nextIdx {
			return fail("Usage: nest.ctl recover-comment <post> <seq>")
		}
		if _, err := ask(protocol.CmdBBSRestoreComment, target.fields("bbs_floor", args[nextIdx])...); err != nil {
			return refusedOn(target, "recover-comment", err)
		}
		fmt.Print("OK")

	default:
		printUsage()
	}
	return 0
}

func printUsage() {
	fmt.Printf(`nest.ctl - CLI administration tool for nest.svc

Post Identifiers:
  <post> can be specified as:
    <post_file>@<community>  (e.g. M.1479981956.A.D0D@Marginalman)
    <post_id>                (e.g. 1, 79986)

Encoding:
  nest.svc keeps text in UTF-8. Titles, contents, comments, reasons and
  queries typed, and what list, get, comments, history, search-* (but not
  -tsv/-ids), sql (but not -tsv), render and the like print, are converted
  from and to Big5 when the locale ($LC_ALL, $LC_CTYPE, $LANG) says Big5,
  or with -encoding big5 (otherwise, or with -encoding utf-8: as kept).
  get-content,
  overwrite-content, api, dump and extract-backup are not converted.

Usage:
  nest.ctl [-socket path] [-encoding auto|utf-8|big5] <command> [args...]
  nest.ctl ping
  nest.ctl restart [-timeout D] [--] [svc args...]
  nest.ctl stop [-timeout D]   (waits until the nest.svc process has exited)
  nest.ctl backup [name | dir]   (name: <engine data dir>/backup/<name>; default: timestamp)
  nest.ctl daily-backup [-dest DIR | -cross] [-keep N] [-keep-local N] [-verify] [-log FILE] [name]   (defaults: [backup] of nest.svc.conf)
  nest.ctl list <community> [count [start]] [deleted]
  nest.ctl search-posts [-community B] [-author U] [-since T] [-until T] [-days N] [-re RE] [-title-only] [-removed] [-sort S] [-limit N] [-page N] [-ids|-tsv] [keyword...]
  nest.ctl search-comments [-community B] [-author U] [-since T] [-until T] [-days N] [-re RE] [-removed] [-history] [-sort New|Old] [-limit N] [-page N] [-ids|-tsv] [keyword...]
  nest.ctl reindex-comments [-since T | -days N]   (backfills the comment time index for search-comments)
  nest.ctl upgrade-hidden [start|stop|status] [--dry-run] [--wait] [--list]
                                            (online: posts hidden before their text went into the history)
  nest.ctl upgrade-persons start [batch [pause_ms [seconds]]] | stop | status | restore <file.tsv.gz>...
  nest.ctl count-persons   (read-only count of old/zero/person_id formats across all stores)
                                            (rewrites the persons kept before person IDs, online;
                                             goes on where it stopped)
  nest.ctl sql [-limit N] [-tsv] <query...|->   (read-only SELECT on meta.sqlite3; communities.db as c)
  nest.ctl get <post>
  nest.ctl get-content <post> [file] [-big5]   (the content as kept, UTF-8; for overwrite-content)
  nest.ctl repair [-n] [-comments] [-community A,B] [-strip-nul] [-match RE] [-filter CMD]
                                            (fixes the text of posts, as overwrite-content: no revision,
                                             no modlog, times kept; -filter: a program, see the RUNBOOK)
  nest.ctl repair-names [-n] [-comments]   (creator names kept in Big5 by older BoF, to UTF-8; online,
                                            safe to run again; -comments: scans every comment, slow)
  nest.ctl overwrite-content <post> <file|-> [-touch] [-big5]   (replaces the content: no revision, no modlog; -touch moves modified)
  nest.ctl render <post> [output] [--legacy-format]
  nest.ctl render-community <community>|--all [output_dir|boards|cache] [--legacy-format] [--jobs N]
  nest.ctl extract-backup [-o DIR] [-id N] [-deleted] [-utf8] [-legacy-format] <community> <backup_dir>...   (files of a community from a backup; read only, without nest.svc)
  nest.ctl extract-backup -list <backup_dir>...   (the communities in a backup)
  nest.ctl dump [-comments] [-votes] [-body] [-ip] [-dir DIR[,DIR...]] [community|#id ...]   (JSON Lines of the posts; without -dir, of a temporary checkpoint of nest.svc)
  nest.ctl import-board <board>|--all [--overwrite] [--dry-run] [--workers N] [--jobs N (with --all: boards at a time)] [--limit N] [--offset N] [--no-merge] [--commentd-db PATH] [--re-render [target_dir]] [--legacy-format]
  nest.ctl import-moderation <board>|--all [--jobs N] [--reset]   (modlog.audit and reports of the boards into nest.svc, once;
                                            --reset: the modlog again, e.g. after old records were moved into modlog.audit)
  nest.ctl render-modlog <board>|--all [--jobs N]   (modlog.audit again from nest.svc)
  nest.ctl reports <board>|- [-open] [limit [offset]]   (-: those against the rules of the site)
  nest.ctl modlog <board>|- [kind|-] [limit [before_id]]   (newest first; -: all boards)
  nest.ctl bans <board>|- [person]   (the bans in effect)
  nest.ctl import-bans   (the bans in the homes, muted/b_<board>, into nest.svc, once)
  nest.ctl render-bans [<board>|--all]   (the muted/b_<board> files of the bans again)
  nest.ctl sync-dir <board>|--all [--only-scores | --full | --rebuild] [--prune] [--prune-missing] [--add-missing] [--dry-run]
  nest.ctl split-site-sig <community>...|--all [--dry-run]   (site signatures out of the bodies kept with them)
  nest.ctl fetch <post> <output_path>      (output under $BBSHOME; relative to it)
  nest.ctl update <post> <title> <content> [editor] [-markdown|-bbs]
  nest.ctl update-title <post> <title> [editor]
  nest.ctl remove <post> [mod] [reason]     (Lemmy's RemovePost)
  nest.ctl recover <post>                   (puts a deleted or removed post back)
  nest.ctl purge <post>
  nest.ctl communities
  nest.ctl community <community>|#<id>
  nest.ctl import-boards [--dry-run]
  nest.ctl rename-community <old> <new>
  nest.ctl merge-community <from> <to>
  nest.ctl move-community <community> <engine> (move to another engine)
  nest.ctl restore-community [-keep-newer] [-dry-run] [-id N] <community> <backup_dir>...   (its posts as the backup has them)
  nest.ctl lock-community <community>|-all [reason]   (refuse writes, e.g. while restoring)
  nest.ctl unlock-community <community>|#<id>|-all
  nest.ctl locks                             (the locked communities)
  nest.ctl remove-community <community> [reason] (posts are kept)
  nest.ctl purge-community <community>|#<id>  (removes all posts)
  nest.ctl vote <post> <user> [1|-1|0] [person_id] [ip] [ctime]
  nest.ctl votes <post>
  nest.ctl comments <post> [start [limit]]
  nest.ctl get-comment <comment_id>
  nest.ctl api <COMMAND> [field=value ...]   (a command of README.md, Protocol, as it is; e.g. GET_POSTS community_name=Test)
  nest.ctl comment <post> <author> <content> [ip] [person_id]
  nest.ctl remove-comment <post> <seq> [mod] [reason]
  nest.ctl recover-comment <post> <seq>
  nest.ctl update-comment <post> <seq> <content> [editor]
  nest.ctl history <post> [rev]
  nest.ctl comment-history <post> <seq> [rev]
  nest.ctl crosspost <src_post> <target_post> <operator> [person_id]
  nest.ctl crossposts <post>
  nest.ctl link-crossposts                   (record the imported copies at their sources)
  nest.ctl fix-published [community...]      (date communities from their oldest post)
  nest.ctl origin <post>
  nest.ctl add <community> <author> <title> <content> [-markdown]
  nest.ctl add-file <community> <post_file> <author> <title> [person_id]
  nest.ctl remove-posts <author> [within_days=7]
  nest.ctl remove-comments [-n] [-community B] [-since T] [-until T] [-q KEYWORD] [-re RE] [-mod M] [-reason R] <author>|- [within_days=7]   (-n: only list them)
  nest.ctl archive-posts -keep <posts> [-dry-run] <community>...|--all   (for cron: keep the newest posts in the list of a board, archive the rest)
  nest.ctl archive-deleted -days <more_than_days> (for cron: archive posts out of recycle bin, keep data)
  nest.ctl purge-deleted -days <more_than_days>   (permanently delete posts taken down more than days ago)
`)
}

// contentFields is the lines of a comment (blank ones too) as fields.
func contentFields(s string) string {
	return cmp.Or(strings.ReplaceAll(strings.ReplaceAll(s, "\t", " "), "\n", "\t"), " ")
}

// commentLine is a comment as fields: its floor, creator, when it was made
// [/ edited], IP, type (-1: removed, -2: deleted, -3: both), reason, ID and
// lines.
func commentLine(c protocol.Comment) string {
	kind := c.Type
	switch {
	case c.Removed && c.Deleted:
		kind = -3
	case c.Removed:
		kind = -1
	case c.Deleted:
		kind = -2
	}
	at := strconv.FormatInt(c.PublishedAt, 10)
	if c.UpdatedAt > 0 {
		at += "/" + strconv.FormatInt(c.UpdatedAt, 10)
	}
	return fmt.Sprintf("%d\t%s\t%s\t%s\t%d\t%s\t%d\t%s", c.Floor, c.Creator, at, orDash(c.IP), kind, clean(c.Reason), c.ID,
		contentFields(c.Content))
}

func printComments(comments []protocol.Comment, total int64) {
	if len(comments) == 0 {
		fmt.Printf("No comments (total: %d)\n", total)
		return
	}
	lines := []string{"SEQ\tID\tAUTHOR\tDATE\tIP\tSTATUS\tCONTENT"}
	for _, c := range comments {
		date := when(c.PublishedAt, "01/02 15:04")
		if c.UpdatedAt > 0 {
			date += " (edited " + when(c.UpdatedAt, "01/02 15:04") + ")"
		}
		content := strings.ReplaceAll(toTerm(contentFields(c.Content)), "\t", " / ")
		status := "ACTIVE"
		switch {
		case c.Removed:
			status = "REMOVED"
			if c.Reason != "" {
				content = "[" + toTerm(clean(c.Reason)) + "] " + content
			}
		case c.Deleted:
			status = "DELETED"
		}
		lines = append(lines, fmt.Sprintf("[%d]\t#%d\t%s\t%s\t%s\t%s\t%s", c.Floor, c.ID, c.Creator, date, orDash(c.IP), status, content))
	}
	table(os.Stdout, lines)
	fmt.Printf("(Showing %d of %d comments)\n", len(comments), total)
}

// printPostHistory lists the revisions of a post, or shows rev.
func printPostHistory(t postTarget, rev int) error {
	const layout = "01/02/2006 15:04:05"
	if rev == 0 {
		revs, _, err := client.List[protocol.PostRevision](nest(), "bbs_revision", protocol.CmdBBSGetPostRevisions, t.fields()...)
		if err != nil {
			return err
		}
		lines := []string{"REV\tEDITED_AT\tEDITOR\tTITLE"}
		for _, r := range revs {
			lines = append(lines, toTerm(fmt.Sprintf("%d\t%s\t%s\t%s", r.Revision, when(r.EditedAt, layout), r.Editor, clean(r.Name))))
		}
		table(os.Stdout, lines)
		return nil
	}
	// By its file, a post is as the BBS shows it.
	m, err := ask(protocol.CmdBBSGetPostRevision, t.fields("bbs_revision", rev, "as_bbs", t.isFile)...)
	if err != nil {
		return err
	}
	name, _ := m.Get("name")
	body, _ := m.Get("body")
	fmt.Printf("[Revision %d by %s at %s]\nTitle: %s\n\n%s\n", m.Int("bbs_revision"), m.Text("editor_name"),
		when(m.Int("edited_at"), layout), toTerm(string(name)), toTerm(string(body)))
	return nil
}

// printCommentHistory lists the revisions of the comment at floor seq, or
// shows rev.
func printCommentHistory(t postTarget, seq string, rev int) error {
	const layout = "01/02/2006 15:04:05"
	if rev == 0 {
		revs, _, err := client.List[protocol.CommentRevision](nest(), "bbs_revision", protocol.CmdBBSGetCommentRevisions, t.fields("bbs_floor", seq)...)
		if err != nil {
			return err
		}
		lines := []string{"REV\tEDITED_AT\tEDITOR\tCONTENT"}
		for _, r := range revs {
			// CONTENT has always been the action; rev shows the text.
			lines = append(lines, fmt.Sprintf("%d\t%s\t%s\t%s", r.Revision, when(r.EditedAt, layout), r.Editor, r.Action))
		}
		table(os.Stdout, lines)
		return nil
	}
	m, err := ask(protocol.CmdBBSGetCommentRevision, t.fields("bbs_floor", seq, "bbs_revision", rev)...)
	if err != nil {
		return err
	}
	content, _ := m.Get("content")
	fmt.Printf("[Comment Revision %d by %s at %s]\n%s\n", m.Int("bbs_revision"), m.Text("editor_name"),
		when(m.Int("edited_at"), layout), toTerm(string(content)))
	return nil
}

// syncDir writes .DIR of board comm from nest.svc, with modes (as the
// options), and prints what it did.
func syncDir(comm string, dryRun bool, modes map[string]bool) error {
	kv := []any{"community_name", comm, "dry", dryRun}
	for mode := range modes {
		kv = append(kv, strings.ReplaceAll(mode, "-", "_"), true)
	}
	pruned, m, err := client.List[protocol.DirRecord](nest(), "bbs_post_file", protocol.CmdBBSSyncDIR, kv...)
	if err != nil {
		return err
	}
	// The records without content (prune-missing), listed before the rest.
	if len(pruned) > 0 {
		verb := "pruned"
		if dryRun {
			verb = "would be pruned"
		}
		fmt.Printf("[+] '%s': %d records without content (not in nest.svc, no article file) %s\n", comm, len(pruned), verb)
		for _, r := range pruned {
			fmt.Printf("    %s %-12s %s\n", r.File, toTerm(oneLine(r.Creator)), toTerm(oneLine(r.Name)))
		}
	}
	if modes["rebuild"] {
		if dryRun {
			fmt.Printf("[+] Dry-run of rebuilding .DIR of '%s' from nest.svc (nothing written):\n", comm)
		} else {
			fmt.Printf("[+] Rebuilt .DIR of '%s' from nest.svc:\n", comm)
		}
		fmt.Printf("    Records before:     %d (%d known by nest.svc, %d dropped)\n", m.Int("records"), m.Int("matched"), m.Int("pruned"))
		fmt.Printf("    Legacy posts:       %d imported first, %d records kept as they are\n", m.Int("imported"), m.Int("kept"))
		fmt.Printf("    Records written:    %d (%d new)\n", m.Int("updated"), m.Int("added"))
		fmt.Printf("    Articles rendered:  %d (%d failed)\n", m.Int("rendered"), m.Int("added_no_file"))
		if !dryRun {
			fmt.Println("    The previous .DIR is kept as .DIR.bak-<time>.")
		}
		return nil
	}
	what := "score and comments"
	if modes["full"] {
		what = "all fields"
	}
	if dryRun {
		fmt.Printf("[+] Dry-run of syncing %s of '%s' to .DIR (nothing written):\n", what, comm)
	} else {
		fmt.Printf("[+] Synced %s of '%s' to .DIR:\n", what, comm)
	}
	fmt.Printf("    Records in .DIR:    %d\n    Known by nest.svc:  %d\n    Records updated:    %d\n", m.Int("records"), m.Int("matched"), m.Int("updated"))
	if modes["prune"] {
		fmt.Printf("    Records pruned:     %d\n", m.Int("pruned"))
	}
	if modes["add-missing"] {
		fmt.Printf("    Records added:      %d (%d without article file)\n", m.Int("added"), m.Int("added_no_file"))
	}
	if !dryRun && (modes["prune"] || modes["add-missing"] || modes["prune-missing"]) {
		fmt.Println("    The previous .DIR is kept as .DIR.bak-<time>.")
	}
	return nil
}

// convertPersons asks nest.svc to start, stop, restore or tell the conversion
// of the persons kept before person IDs.
func convertPersons(args []string) int {
	if len(args) == 0 || (args[0] != "start" && args[0] != "stop" && args[0] != "status" && args[0] != "restore") {
		return fail("Usage: nest.ctl upgrade-persons start [batch [pause_ms [seconds]]] | stop | status | restore <file.tsv.gz>...")
	}
	kv := []any{"do", args[0]}
	if args[0] == "restore" {
		if len(args) < 2 {
			return fail("Usage: nest.ctl upgrade-persons restore <file.tsv.gz>...")
		}
		for _, p := range args[1:] {
			abs, err := filepath.Abs(p)
			if err != nil {
				return fail("upgrade-persons restore: %v", err)
			}
			kv = append(kv, "path", abs)
		}
	} else {
		for i, a := range args[1:min(len(args), 4)] {
			n, _ := strconv.Atoi(a)
			kv = append(kv, []string{"batch", "pause_ms", "seconds"}[i], n)
		}
	}
	m, err := ask(protocol.CmdBBSConvertPersons, kv...)
	if err != nil {
		return fail("upgrade-persons failed: %v", err)
	}
	fmt.Println(m.Text("text"))
	return 0
}

// countPersons scans every store read-only and prints actual counts of
// old-format, 0, and personTag IDs (ignoring the done marker).
func countPersons() int {
	m, err := watch("", os.Stderr, protocol.CmdBBSCountPersons)
	if err != nil {
		return fail("count-persons failed: %v", err)
	}
	type row struct {
		Store     string `json:"store"`
		Field     string `json:"field"`
		OldWithFL int64  `json:"old_with_fl"`
		OldAnon   int64  `json:"old_anon"`
		Zero      int64  `json:"zero"`
		PersonID  int64  `json:"person_id"`
	}
	rows, err := wire.List[row](m, "store")
	if err != nil {
		return fail("count-persons decode failed: %v", err)
	}
	lines := []string{"STORE\tFIELD\tOLD_FL\tOLD_ANON\tZERO\tPERSON_ID"}
	for _, r := range rows {
		lines = append(lines, fmt.Sprintf("%s\t%s\t%d\t%d\t%d\t%d",
			r.Store, r.Field, r.OldWithFL, r.OldAnon, r.Zero, r.PersonID))
	}
	table(os.Stdout, lines)
	return 0
}
