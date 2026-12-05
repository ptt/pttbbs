// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// readmark.ctl manages the read marks: talks to readmark.svc, and converts
// the read records of the BBS before (.brc3) into read marks.
package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"pttbbs/readmark/daemon"
	"pttbbs/readmark/marks"
	"pttbbs/readmark/store"
	"pttbbs/svcctl"
)

var defaultBBSHome = "/home/bbs"

func usage() {
	fmt.Fprintf(os.Stderr, `usage: readmark.ctl [-bbshome dir] <command> [args]

commands:
  ping                 checks that readmark.svc answers
  `+svcctl.Usage+`
  metrics              counts and times of the requests, Pebble's metrics
  dump <userid>        prints the read marks of userid (from readmark.svc)
  delete <userid>      drops the read marks of userid
  rename <from> <to>   moves the read marks of from to to (an account renamed)
  import-brc3 [-files] [-brcstore dir] (-all | <userid>...)
                       converts .brc3 (the brcstore directory, else
                       home/<c>/<id>/.brc3) into read marks, merged
                       with those kept: into readmark.svc, or with -files into
                       home/<c>/<id>/.readmark (sites without the service)
  export-brc3 [-dry-run] [-brcstore dir] (-percent N | -all | <userid>...)
                       writes the read marks (from readmark.svc) back as the
                       .brc3 of brc.c, as much as it holds, to go back to
                       brc.c: -percent N is the people readmark_percent N
                       moved (usernum %% 100 < N); run with mbbsd on brc.c
  backup [name]        Pebble checkpoint under db/readmark.db/backup/
  daily-backup [flags] [name]
                       for cron: checkpoint, copy, verify, prune
                       ([backup] of etc/readmark.svc.conf; -h)
  verify-backup <dir>  checks a backup read only
  extract-backup [-o file] <userid> <dir> | -list <dir>
                       prints the read marks of userid in a backup (as dump),
                       or writes them as a .readmark; -list lists the people
`)
	os.Exit(2)
}

func main() {
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	flag.Usage = usage
	flag.Parse()
	if *bbsHome == "" {
		if *bbsHome = os.Getenv("BBSHOME"); *bbsHome == "" {
			*bbsHome = defaultBBSHome
		}
	}
	args := flag.Args()
	if len(args) == 0 {
		usage()
	}
	c := client{sock: daemon.SocketPath(*bbsHome)}
	var err error
	switch args[0] {
	case "restart":
		os.Exit(svcctl.Main(svcctl.Options{
			Name:   "readmark.svc",
			Socket: c.sock,
			Args:   []string{"-bbshome", *bbsHome},
			Ping: func(sock string) error {
				_, err := client{sock: sock}.call("PING\n", nil)
				return err
			},
		}, args[1:]))
	case "metrics":
		var out []byte
		if out, err = c.call("METRICS\n", nil); err == nil {
			os.Stdout.Write(out)
		}
	case "ping":
		_, err = c.call("PING\n", nil)
		if err == nil {
			fmt.Println("OK")
		}
	case "dump":
		if len(args) != 2 {
			usage()
		}
		err = dump(c, args[1])
	case "delete":
		if len(args) != 2 {
			usage()
		}
		_, err = c.call(fmt.Sprintf("DELETE %s\n", args[1]), nil)
	case "rename":
		if len(args) != 3 {
			usage()
		}
		_, err = c.call(fmt.Sprintf("RENAME %s %s\n", args[1], args[2]), nil)
	case "import-brc3":
		err = importBRC3(c, *bbsHome, args[1:])
	case "export-brc3":
		err = exportBRC3(c, *bbsHome, args[1:])
	case "backup":
		if len(args) > 2 {
			usage()
		}
		var dir string
		if dir, err = c.backup(strings.Join(args[1:], "")); err == nil {
			fmt.Println(dir)
		}
	case "daily-backup":
		os.Exit(dailyBackup(c, *bbsHome, args[1:]))
	case "extract-backup":
		err = extractBackup(args[1:])
	case "verify-backup":
		if len(args) != 2 {
			usage()
		}
		var ok bool
		if ok, err = verifyBackup(args[1]); err == nil && !ok {
			fmt.Println("PROBLEMS FOUND")
			os.Exit(1)
		} else if err == nil {
			fmt.Println("OK")
		}
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "readmark.ctl: %v\n", err)
		os.Exit(1)
	}
}

type client struct{ sock string }

func (c client) call(hdr string, payload []byte) ([]byte, error) {
	return c.callWait(hdr, payload, 30*time.Second)
}

func (c client) callWait(hdr string, payload []byte, wait time.Duration) ([]byte, error) {
	conn, err := net.DialTimeout("unix", c.sock, 3*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(wait))
	if _, err := io.WriteString(conn, hdr); err != nil {
		return nil, err
	}
	if _, err := conn.Write(payload); err != nil {
		return nil, err
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	f := strings.Fields(line)
	if len(f) != 2 || f[0] != "OK" {
		return nil, errors.New(strings.TrimSpace(line))
	}
	n, err := strconv.Atoi(f[1])
	if err != nil {
		return nil, err
	}
	buf := make([]byte, n)
	_, err = io.ReadFull(r, buf)
	return buf, err
}

func fmtTime(t uint32) string {
	if t == 0 {
		return "-"
	}
	return time.Unix(int64(t), 0).Format("2006-01-02 15:04:05")
}

func dump(c client, id string) error {
	p, err := c.call(fmt.Sprintf("LOAD %s 0\n", id), nil)
	if err != nil {
		return err
	}
	boards, err := marks.Decode(p)
	if err != nil {
		return err
	}
	printBoards(boards)
	return nil
}

// printBoards prints boards by bid, as dump does.
func printBoards(boards []marks.Board) {
	sort.Slice(boards, func(i, j int) bool { return boards[i].BID < boards[j].BID })
	for _, b := range boards {
		fmt.Printf("board %d: w=%s reset=%s ranges=%d recent=%d toggles=%d\n",
			b.BID, fmtTime(b.W), fmtTime(b.Reset), len(b.Ranges), len(b.Recent), len(b.Toggles))
		for _, r := range b.Ranges {
			fmt.Printf("  [%s, %s] seen %s\n", fmtTime(r.Lo), fmtTime(r.Hi), fmtTime(r.Seen))
		}
		for _, g := range b.Toggles {
			fmt.Printf("  %s unread=%v at %s\n", fmtTime(g.Create), g.Unread, fmtTime(g.At))
		}
	}
}

// brc3Files finds the .brc3 of each user: <brcstore>/<xx>/<yy>/brc.<id>,
// else home/<c>/<id>/.brc3, as brc.c reads them.
func brc3Files(bbsHome, brcstore string, ids []string) (map[string][]string, error) {
	out := map[string][]string{}
	add := func(id, path string) {
		if store.ValidUser(id) {
			out[strings.ToLower(id)] = append(out[strings.ToLower(id)], path)
		}
	}
	if len(ids) == 0 {
		stored, _ := filepath.Glob(filepath.Join(brcstore, "*", "*", "brc.*"))
		for _, p := range stored {
			add(strings.TrimPrefix(filepath.Base(p), "brc."), p)
		}
		homes, _ := filepath.Glob(filepath.Join(bbsHome, "home", "*", "*", ".brc3"))
		for _, p := range homes {
			if id := filepath.Base(filepath.Dir(p)); out[strings.ToLower(id)] == nil {
				add(id, p)
			}
		}
		return out, nil
	}
	for _, id := range ids {
		if !store.ValidUser(id) {
			return nil, fmt.Errorf("bad userid %q", id)
		}
		stored, _ := filepath.Glob(filepath.Join(brcstore, "*", "*", "brc."+id))
		for _, p := range stored {
			add(id, p)
		}
		if p := homeFile(bbsHome, id, ".brc3"); len(stored) == 0 && exists(p) {
			add(id, p)
		}
	}
	return out, nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// homeFile finds the home of id (its directory name keeps the case of the
// account, which a lower case id may not).
func homeFile(bbsHome, id, name string) string {
	dir := filepath.Join(bbsHome, "home", id[:1], id)
	if !exists(dir) {
		for _, c := range []string{strings.ToUpper(id[:1]), strings.ToLower(id[:1])} {
			entries, _ := os.ReadDir(filepath.Join(bbsHome, "home", c))
			for _, e := range entries {
				if strings.EqualFold(e.Name(), id) {
					return filepath.Join(bbsHome, "home", c, e.Name(), name)
				}
			}
		}
	}
	return filepath.Join(dir, name)
}

func importBRC3(c client, bbsHome string, args []string) error {
	fs := flag.NewFlagSet("import-brc3", flag.ExitOnError)
	toFiles := fs.Bool("files", false, "write home/<c>/<id>/.readmark instead of readmark.svc")
	brcstore := fs.String("brcstore", "", "the brcstore directory (default: $BBSHOME/brcstore)")
	all := fs.Bool("all", false, "every user with a .brc3")
	fs.Parse(args)
	if *brcstore == "" {
		*brcstore = filepath.Join(bbsHome, "brcstore")
	}
	if *all == (fs.NArg() > 0) {
		return errors.New("give -all or userids")
	}
	files, err := brc3Files(bbsHome, *brcstore, fs.Args())
	if err != nil {
		return err
	}
	expire := uint32(0)
	if now := time.Now().Unix(); now > store.Keep {
		expire = uint32(now - store.Keep)
	}
	done, failed, seen := 0, 0, 0
	start := time.Now()
	fmt.Fprintf(os.Stderr, "%d users with .brc3\n", len(files))
	// In key order, with one sync at the end: a sync per user is slow.
	ids := make([]string, 0, len(files))
	for id := range files {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		paths := files[id]
		if seen++; seen%1000 == 0 {
			fmt.Fprintf(os.Stderr, "%d/%d users (%d imported, %d failed, %s)\n", seen, len(files),
				done, failed, time.Since(start).Round(time.Second))
		}
		merged := map[uint32]*marks.Board{}
		for _, p := range paths {
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			for _, b := range marks.FromBRC3(data, expire) {
				b := b
				if dst, ok := merged[b.BID]; ok {
					marks.Merge(dst, &b)
				} else {
					merged[b.BID] = &b
				}
			}
		}
		var boards []marks.Board
		for _, b := range merged {
			boards = append(boards, *b)
		}
		if len(boards) == 0 {
			continue
		}
		if *toFiles {
			err = mergeFile(homeFile(bbsHome, id, ".readmark"), boards)
		} else {
			enc := marks.Encode(boards)
			_, err = c.call(fmt.Sprintf("SAVE %s 0 %d nosync\n", id, len(enc)), enc)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", id, err)
			failed++
			continue
		}
		done++
	}
	if !*toFiles && done > 0 {
		if _, err := c.call("SYNC\n", nil); err != nil {
			return fmt.Errorf("sync: %v", err)
		}
	}
	fmt.Printf("imported %d users, %d failed in %s\n", done, failed, time.Since(start).Round(time.Second))
	if failed > 0 {
		return fmt.Errorf("%d failed", failed)
	}
	return nil
}

// mergeFile merges boards into a .readmark (RMK3 or RMK2, published u32,
// boards)
// under the lock the BBS takes (.readmark.lock), as readmarks.c does.
func mergeFile(path string, boards []marks.Board) error {
	dir := filepath.Dir(path)
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	owner := func(p string) {
		if s, ok := st.Sys().(*syscall.Stat_t); ok {
			os.Lchown(p, int(s.Uid), int(s.Gid))
		}
	}
	lockPath := filepath.Join(dir, ".readmark.lock")
	lf, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return err
	}
	defer lf.Close()
	owner(lockPath)
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)

	kept := map[uint32]*marks.Board{}
	pub := uint32(0)
	if data, err := os.ReadFile(path); err == nil && len(data) >= 8 && (string(data[:4]) == "RMK3" || string(data[:4]) == "RMK2") {
		pub = binary.LittleEndian.Uint32(data[4:])
		if bs, err := marks.Decode(data[8:]); err == nil {
			for i := range bs {
				kept[bs[i].BID] = &bs[i]
			}
		}
	}
	for i := range boards {
		if dst, ok := kept[boards[i].BID]; ok {
			marks.Merge(dst, &boards[i])
		} else {
			b := boards[i]
			kept[b.BID] = &b
		}
	}
	out := binary.LittleEndian.AppendUint32([]byte("RMK3"), pub)
	all := make([]marks.Board, 0, len(kept))
	for _, b := range kept {
		all = append(all, *b)
	}
	for _, b := range marks.Trim(all, store.MaxBytes) {
		out = b.Append(out)
	}
	tmp := fmt.Sprintf("%s.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, out, 0644); err != nil {
		return err
	}
	owner(tmp)
	return os.Rename(tmp, path)
}
