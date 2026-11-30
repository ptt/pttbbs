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
)

var defaultBBSHome = "/home/bbs"

func usage() {
	fmt.Fprintf(os.Stderr, `usage: readmark.ctl [-bbshome dir] <command> [args]

commands:
  ping                 checks that readmark.svc answers
  dump <userid>        prints the read marks of userid (from readmark.svc)
  delete <userid>      drops the read marks of userid
  import-brc3 [-files] [-brcstore dir] (-all | <userid>...)
                       converts .brc3 (home/<c>/<id>/.brc3 and the brcstore
                       directory) into read marks, merged with those kept:
                       into readmark.svc, or with -files into
                       home/<c>/<id>/.readmark (sites without the service)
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
	case "import-brc3":
		err = importBRC3(c, *bbsHome, args[1:])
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
	conn, err := net.DialTimeout("unix", c.sock, 3*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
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
	sort.Slice(boards, func(i, j int) bool { return boards[i].BID < boards[j].BID })
	for _, b := range boards {
		fmt.Printf("board %d: w=%s reset=%s ranges=%d recent=%d\n",
			b.BID, fmtTime(b.W), fmtTime(b.Reset), len(b.Ranges), len(b.Recent))
		for _, r := range b.Ranges {
			fmt.Printf("  [%s, %s]\n", fmtTime(r.Lo), fmtTime(r.Hi))
		}
	}
	return nil
}

// brc3Files finds the .brc3 of each user: home/<c>/<id>/.brc3, and
// <brcstore>/<xx>/<yy>/brc.<id> (used instead of the home when there).
func brc3Files(bbsHome, brcstore string, ids []string) (map[string][]string, error) {
	out := map[string][]string{}
	add := func(id, path string) {
		if store.ValidUser(id) {
			out[strings.ToLower(id)] = append(out[strings.ToLower(id)], path)
		}
	}
	if len(ids) == 0 {
		homes, _ := filepath.Glob(filepath.Join(bbsHome, "home", "*", "*", ".brc3"))
		for _, p := range homes {
			add(filepath.Base(filepath.Dir(p)), p)
		}
		stored, _ := filepath.Glob(filepath.Join(brcstore, "*", "*", "brc.*"))
		for _, p := range stored {
			add(strings.TrimPrefix(filepath.Base(p), "brc."), p)
		}
		return out, nil
	}
	for _, id := range ids {
		if !store.ValidUser(id) {
			return nil, fmt.Errorf("bad userid %q", id)
		}
		if p := homeFile(bbsHome, id, ".brc3"); exists(p) {
			add(id, p)
		}
		stored, _ := filepath.Glob(filepath.Join(brcstore, "*", "*", "brc."+id))
		for _, p := range stored {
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
	done, failed := 0, 0
	for id, paths := range files {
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
			_, err = c.call(fmt.Sprintf("SAVE %s 0 %d\n", id, len(marks.Encode(boards))), marks.Encode(boards))
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", id, err)
			failed++
			continue
		}
		done++
	}
	fmt.Printf("imported %d users, %d failed\n", done, failed)
	if failed > 0 {
		return fmt.Errorf("%d failed", failed)
	}
	return nil
}

// mergeFile merges boards into a .readmark (RMK1, published u32, boards)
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
	if data, err := os.ReadFile(path); err == nil && len(data) >= 8 && string(data[:4]) == "RMK1" {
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
	out := binary.LittleEndian.AppendUint32([]byte("RMK1"), pub)
	for _, b := range kept {
		out = b.Append(out)
	}
	tmp := fmt.Sprintf("%s.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, out, 0644); err != nil {
		return err
	}
	owner(tmp)
	return os.Rename(tmp, path)
}
