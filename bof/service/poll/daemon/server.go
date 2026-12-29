// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon serves the board polls on a UNIX socket, one request per
// connection, as the other services of the BBS. Persons are person IDs of
// person.svc (0: nobody); times are Unix seconds; text is UTF-8.
//
//	CREATE_POLL <community> <creator> <n>\n + n   -> OK <n>\n + the poll ID
//	SET_POLL_POST <poll> <post_id>\n               -> OK 0\n
//	GET_POLLS <community> <person>\n               -> OK <n>\n + a poll line each
//	GET_POLL <poll> <person>\n                     -> OK <n>\n + the poll
//	GET_POLL_BY_POST <post_id> <person>\n          -> OK <n>\n + the poll
//	HAS_UNVOTED <community> <person>\n             -> OK 1\n + "1" or "0"
//	CREATE_POLL_VOTE <poll> <person> <n>\n + n     -> OK 0\n
//	SKIP_POLL <poll> <person>\n                    -> OK 0\n
//	CLOSE_POLL <poll>\n                            -> OK 0\n (report due)
//	REMOVE_POLL <poll>\n                           -> OK 0\n (cancelled)
//	REMOVE_COMMUNITY_POLLS <community>\n           -> OK <n>\n + how many open
//	                                                 polls were cancelled
//	GET_POLL_RESULTS <poll>\n                      -> OK <n>\n + the results
//	LIST_DUE_REPORTS\n                             -> OK <n>\n + a poll ID a line
//	LIST_POLLS <open|all>\n                        -> OK <n>\n + a list line each
//	ACK_POLL_REPORT <poll> <post_id>\n             -> OK 0\n
//	BACKUP [name]\n                               -> OK <n>\n + the backup dir
//	METRICS\n, PING\n
//
// Errors are "ERR <code>\n", with Lemmy's names where it has them. When
// polls close (on time or by CLOSE_POLL) the server runs ReportCmd, which
// takes the due reports with LIST_DUE_REPORTS and ACK_POLL_REPORT.
//
// Payloads are lines "<key> <value>"; a "body <m>" or "comment <m>" line is
// followed by m raw bytes. CREATE_POLL takes board (its name), title,
// close_at, max_choices, private, registered_before, min_login_days,
// "log <voter> <ip> <time> <choice>", an option line per option, and body.
// CREATE_POLL_VOTE takes a choice line per option ID, ip and comment.
//
// A poll line is "<id>\t<close_at>\t<max_choices>\t<flags>\t<post_id>\t<title>",
// flags being v (voted), s (skipped), p (private) or "-". GET_POLL sends
// "poll <community> <creator> <status> <removed> <published> <closed>
// <board>",
// the poll line, "limits <private> <registered_before> <min_login_days>",
// "log ...", "option <id>\t<text>" each, and body. GET_POLL_RESULTS sends the
// same with "option <id>\t<votes>\t<text>", "voters <n>", then a line
// "voter <person>\t<time>\t<ip>\t<choice,...>" each, with what the poll does
// not log left empty (the person 0), and "comment <person> <m>" + m bytes.
// LIST_POLLS (all boards, for operators) sends "<id>\t<community>\t<board>\t
// <status>\t<flags>\t<published>\t<close_at>\t<closed>\t<voters>\t<post_id>\t
// <title>", flags being r (removed), p (private), d (report due) or "-".
package daemon

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bof/service/poll/store"
)

const (
	maxPayload = 2 << 20
	ioTimeout  = 5 * time.Second
	// backupTimeout bounds a BACKUP, which copies the whole database.
	backupTimeout = 10 * time.Minute
)

// SocketPath is where poll.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "poll.svc.sock")
}

type Server struct {
	store    *store.Store
	listener net.Listener
	wg       sync.WaitGroup
	done     chan struct{}
	wake     chan struct{}
	report   chan struct{}
	// ReportCmd posts the reports of closed polls (see Report), run in
	// ReportDir; "" for none.
	ReportCmd string
	ReportDir string
	// BackupDir holds what BACKUP <name> makes; "" for no BACKUP.
	BackupDir string
	Verbose   bool
	// Now is the clock (tests set it).
	Now     func() time.Time
	started time.Time

	mu    sync.Mutex
	stats map[string]*stat
}

type stat struct {
	n, slow int64
	total   time.Duration
	max     time.Duration
}

func NewServer(st *store.Store) *Server {
	return &Server{store: st, Now: time.Now, started: time.Now(),
		stats: map[string]*stat{}, done: make(chan struct{}),
		wake: make(chan struct{}, 1), report: make(chan struct{}, 1)}
}

func (s *Server) now() int64 { return s.Now().Unix() }

func (s *Server) record(cmd string, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.stats[cmd]
	if c == nil {
		c = &stat{}
		s.stats[cmd] = c
	}
	c.n++
	c.total += d
	c.max = max(c.max, d)
	if d > 100*time.Millisecond {
		c.slow++
	}
}

func (s *Server) statsLine() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	cmds := make([]string, 0, len(s.stats))
	for k := range s.stats {
		cmds = append(cmds, k)
	}
	sort.Strings(cmds)
	var b strings.Builder
	for _, k := range cmds {
		c := s.stats[k]
		fmt.Fprintf(&b, " %s=%d avg=%s max=%s >100ms=%d", k, c.n,
			(c.total / time.Duration(c.n)).Round(time.Microsecond),
			c.max.Round(time.Microsecond), c.slow)
	}
	return strings.ReplaceAll(b.String(), "\u00b5s", "us")
}

// maxSleep bounds a wait for the next close_at, against clock jumps.
const maxSleep = time.Hour

// CloseDue closes each poll when its time is up: it sleeps until the next
// close_at, or until a poll is opened, until Stop.
func (s *Server) CloseDue() {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
		case <-s.wake:
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
		}
		if ids, err := s.store.CloseDue(s.now()); err != nil {
			log.Printf("[poll.svc] close due: %v", err)
		} else if len(ids) > 0 {
			log.Printf("[poll.svc] closed %v", ids)
			s.requestReport()
		}
		wait := maxSleep
		if next, err := s.store.NextCloseAt(); err != nil {
			log.Printf("[poll.svc] next close: %v", err)
			wait = time.Minute
		} else if next > 0 {
			wait = min(wait, max(time.Duration(next-s.now())*time.Second, 0))
		}
		t.Reset(wait)
	}
}

// poke wakes CloseDue to look at the next close_at again.
func (s *Server) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// IsSocketOccupied tells whether another instance is listening there.
func IsSocketOccupied(path string) bool {
	conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err == nil {
		conn.Close()
		return true
	}
	return false
}

// Listen starts listening at path.
func (s *Server) Listen(path string) error {
	if IsSocketOccupied(path) {
		return fmt.Errorf("another poll.svc is listening on %s", path)
	}
	os.MkdirAll(filepath.Dir(path), 0755)
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	os.Chmod(path, 0660)
	s.listener = l
	return nil
}

// Serve accepts until Stop.
func (s *Server) Serve() error {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				break
			}
			log.Printf("[poll.svc] accept: %v", err)
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(conn)
		}()
	}
	s.wg.Wait()
	return nil
}

func (s *Server) Stop() {
	select {
	case <-s.done:
	default:
		close(s.done)
	}
	if s.listener != nil {
		addr := s.listener.Addr().String()
		s.listener.Close()
		os.Remove(addr)
	}
}

func reply(w io.Writer, payload []byte) {
	fmt.Fprintf(w, "OK %d\n", len(payload))
	w.Write(payload)
}

func replyErr(w io.Writer, err error) {
	code := "couldnt_update_poll"
	for _, e := range []error{store.ErrNotFound, store.ErrClosed, store.ErrAlreadyVoted,
		store.ErrBadChoice, store.ErrInvalid} {
		if errors.Is(err, e) {
			code = e.Error()
		}
	}
	if code == "couldnt_update_poll" {
		log.Printf("[poll.svc] %v", err)
	}
	fmt.Fprintf(w, "ERR %s\n", code)
}

var errBadRequest = store.ErrInvalid

func parseInt(s string) (int64, bool) {
	v, err := strconv.ParseInt(s, 10, 64)
	return v, err == nil
}

func parsePerson(s string) (uint64, bool) {
	v, err := strconv.ParseUint(s, 10, 64)
	return v, err == nil
}

// fields is a parsed payload: the last value of each key, the values of
// repeated keys, and the raw blocks.
type fields struct {
	one    map[string]string
	many   map[string][]string
	blocks map[string]string
}

func parsePayload(buf []byte) (*fields, error) {
	f := &fields{one: map[string]string{}, many: map[string][]string{}, blocks: map[string]string{}}
	for len(buf) > 0 {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			i = len(buf)
		}
		line := string(buf[:i])
		buf = buf[min(i+1, len(buf)):]
		k, v, _ := strings.Cut(line, " ")
		if k == "body" || k == "comment" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > len(buf) {
				return nil, errBadRequest
			}
			f.blocks[k] = string(buf[:n])
			buf = buf[n:]
			continue
		}
		f.one[k] = v
		f.many[k] = append(f.many[k], v)
	}
	return f, nil
}

func (f *fields) int(k string) int64 {
	v, _ := strconv.ParseInt(f.one[k], 10, 64)
	return v
}

func (f *fields) bool(k string) bool { return f.int(k) != 0 }

func readPayload(r *bufio.Reader, s string) (*fields, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > maxPayload {
		return nil, errBadRequest
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, errBadRequest
	}
	return parsePayload(buf)
}

func b01(b bool) int {
	if b {
		return 1
	}
	return 0
}

func pollLine(p *store.Poll) string {
	flags := ""
	if p.Voted {
		flags += "v"
	}
	if p.Skipped {
		flags += "s"
	}
	if p.Private {
		flags += "p"
	}
	if flags == "" {
		flags = "-"
	}
	return fmt.Sprintf("%d\t%d\t%d\t%s\t%d\t%s\n", p.ID, p.CloseAt, p.MaxChoices, flags,
		p.PostID, store.OneLine(p.Title))
}

func listLine(p *store.Poll) string {
	flags := ""
	if p.Removed {
		flags += "r"
	}
	if p.Private {
		flags += "p"
	}
	if p.Status == "closed" && !p.Reported {
		flags += "d"
	}
	if flags == "" {
		flags = "-"
	}
	board := store.OneLine(p.Board)
	if board == "" {
		board = "-"
	}
	return fmt.Sprintf("%d\t%d\t%s\t%s\t%s\t%d\t%d\t%d\t%d\t%d\t%s\n", p.ID, p.CommunityID,
		board, p.Status, flags, p.Published, p.CloseAt, p.Closed, p.VoterCount, p.PostID,
		store.OneLine(p.Title))
}

func pollHead(b *bytes.Buffer, p *store.Poll) {
	board := strings.ReplaceAll(store.OneLine(p.Board), " ", "")
	if board == "" {
		board = "-"
	}
	fmt.Fprintf(b, "poll %d %d %s %d %d %d %s\n", p.CommunityID, p.CreatorID, p.Status,
		b01(p.Removed), p.Published, p.Closed, board)
	b.WriteString(pollLine(p))
	fmt.Fprintf(b, "limits %d %d %d\n", b01(p.Private), p.RegisteredBefore, p.MinLoginDays)
	fmt.Fprintf(b, "log %d %d %d %d\n", b01(p.LogVoter), b01(p.LogIP), b01(p.LogTime), b01(p.LogChoice))
	if p.Kind == "petition" || p.MaxBadpost >= 0 {
		kind := p.Kind
		if kind == "" {
			kind = "poll"
		}
		fmt.Fprintf(b, "kind %s %d\n", kind, p.MaxBadpost)
	}
	if p.PetitionType != "" {
		fmt.Fprintf(b, "petition_type %s\n", store.OneLine(p.PetitionType))
	}
}

func block(b *bytes.Buffer, key, text string) {
	fmt.Fprintf(b, "%s %d\n", key, len(text))
	b.WriteString(text)
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(ioTimeout))
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return
	}
	f := strings.Fields(line)
	w := bufio.NewWriter(conn)
	defer w.Flush()
	if len(f) == 0 {
		replyErr(w, errBadRequest)
		return
	}
	if f[0] == "BACKUP" {
		conn.SetDeadline(time.Now().Add(backupTimeout))
	}
	start := time.Now()
	defer func() { s.record(f[0], time.Since(start)) }()
	if err := s.dispatch(w, r, f); err != nil {
		replyErr(w, err)
	}
	if s.Verbose {
		log.Printf("[poll.svc] %s (%v)", strings.TrimSpace(line), err)
	}
}

// args parses the numbers after the command: want of them, persons or IDs.
func args(f []string, want int) ([]int64, error) {
	if len(f) != want+1 {
		return nil, errBadRequest
	}
	out := make([]int64, want)
	for i := range out {
		if p, ok := parsePerson(f[i+1]); ok {
			out[i] = int64(p)
		} else if v, ok := parseInt(f[i+1]); ok {
			out[i] = v
		} else {
			return nil, errBadRequest
		}
	}
	return out, nil
}

func (s *Server) dispatch(w io.Writer, r *bufio.Reader, f []string) error {
	switch f[0] {
	case "PING":
		reply(w, nil)
	case "METRICS":
		reply(w, []byte(fmt.Sprintf("up %s\nsince start:%s\n",
			time.Since(s.started).Round(time.Second), s.statsLine())))
	case "CREATE_POLL":
		if len(f) != 4 {
			return errBadRequest
		}
		a, err := args(f[:3], 2)
		if err != nil {
			return err
		}
		pl, err := readPayload(r, f[3])
		if err != nil {
			return err
		}
		logs := strings.Fields(pl.one["log"])
		lg := func(i int) bool { return i < len(logs) && logs[i] == "1" }
		maxBadpost := -1
		if _, ok := pl.one["max_badpost"]; ok {
			maxBadpost = int(pl.int("max_badpost"))
		}
		p := &store.Poll{
			CommunityID: int32(a[0]), CreatorID: uint64(a[1]), Board: pl.one["board"],
			PostID: int32(pl.int("post_id")),
			Title:  pl.one["title"], Body: pl.blocks["body"],
			MaxChoices: int(pl.int("max_choices")), Published: s.now(),
			CloseAt: pl.int("close_at"), Private: pl.bool("private"),
			RegisteredBefore: pl.int("registered_before"),
			MinLoginDays:     int(pl.int("min_login_days")),
			LogVoter:         lg(0), LogIP: lg(1), LogTime: lg(2), LogChoice: lg(3),
			Kind: pl.one["kind"], PetitionType: pl.one["petition_type"],
			MaxBadpost: maxBadpost,
		}
		id, err := s.store.Create(p, pl.many["option"])
		if err != nil {
			return err
		}
		s.poke()
		reply(w, []byte(strconv.FormatInt(id, 10)))
	case "SET_POLL_POST":
		a, err := args(f, 2)
		if err != nil {
			return err
		}
		if err := s.store.SetPost(a[0], int32(a[1])); err != nil {
			return err
		}
		reply(w, nil)
	case "GET_POLLS":
		a, err := args(f, 2)
		if err != nil {
			return err
		}
		polls, err := s.store.OpenPolls(int32(a[0]), uint64(a[1]), s.now())
		if err != nil {
			return err
		}
		var b bytes.Buffer
		for _, p := range polls {
			b.WriteString(pollLine(p))
		}
		reply(w, b.Bytes())
	case "HAS_UNVOTED":
		a, err := args(f, 2)
		if err != nil {
			return err
		}
		ok, err := s.store.HasUnvoted(int32(a[0]), uint64(a[1]), s.now())
		if err != nil {
			return err
		}
		reply(w, []byte(strconv.Itoa(b01(ok))))
	case "GET_POLL":
		a, err := args(f, 2)
		if err != nil {
			return err
		}
		p, err := s.store.Get(a[0], uint64(a[1]))
		if err != nil {
			return err
		}
		var b bytes.Buffer
		pollHead(&b, p)
		for _, o := range p.Options {
			fmt.Fprintf(&b, "option %d\t%s\n", o.ID, store.OneLine(o.Text))
		}
		block(&b, "body", p.Body)
		reply(w, b.Bytes())
	case "GET_POLL_BY_POST":
		a, err := args(f, 2)
		if err != nil {
			return err
		}
		p, err := s.store.GetByPost(int32(a[0]), uint64(a[1]))
		if err != nil {
			return err
		}
		var b bytes.Buffer
		pollHead(&b, p)
		for _, o := range p.Options {
			fmt.Fprintf(&b, "option %d\t%d\t%s\n", o.ID, o.Votes, store.OneLine(o.Text))
		}
		block(&b, "body", p.Body)
		reply(w, b.Bytes())
	case "CREATE_POLL_VOTE":
		if len(f) != 4 {
			return errBadRequest
		}
		a, err := args(f[:3], 2)
		if err != nil {
			return err
		}
		pl, err := readPayload(r, f[3])
		if err != nil {
			return err
		}
		var choices []int64
		for _, c := range pl.many["choice"] {
			v, ok := parseInt(c)
			if !ok {
				return errBadRequest
			}
			choices = append(choices, v)
		}
		if err := s.store.Vote(a[0], uint64(a[1]), choices, pl.one["ip"],
			pl.blocks["comment"], s.now()); err != nil {
			return err
		}
		reply(w, nil)
	case "SKIP_POLL":
		a, err := args(f, 2)
		if err != nil {
			return err
		}
		if err := s.store.Skip(a[0], uint64(a[1])); err != nil {
			return err
		}
		reply(w, nil)
	case "CLOSE_POLL", "REMOVE_POLL":
		a, err := args(f, 1)
		if err != nil {
			return err
		}
		op := s.store.ClosePoll
		if f[0] == "REMOVE_POLL" {
			op = s.store.RemovePoll
		}
		if err := op(a[0], s.now()); err != nil {
			return err
		}
		if f[0] == "CLOSE_POLL" {
			s.requestReport()
		}
		reply(w, nil)
	case "REMOVE_COMMUNITY_POLLS":
		a, err := args(f, 1)
		if err != nil {
			return err
		}
		n, err := s.store.RemoveOpen(int32(a[0]), s.now())
		if err != nil {
			return err
		}
		reply(w, []byte(strconv.Itoa(n)))
	case "GET_POLL_RESULTS":
		a, err := args(f, 1)
		if err != nil {
			return err
		}
		res, err := s.store.Results(a[0])
		if err != nil {
			return err
		}
		reply(w, results(res))
	case "LIST_DUE_REPORTS":
		ids, err := s.store.DueReports()
		if err != nil {
			return err
		}
		var b bytes.Buffer
		for _, id := range ids {
			fmt.Fprintf(&b, "%d\n", id)
		}
		reply(w, b.Bytes())
	case "LIST_POLLS":
		if len(f) != 2 || (f[1] != "open" && f[1] != "all") {
			return errBadRequest
		}
		polls, err := s.store.ListPolls(f[1] == "open")
		if err != nil {
			return err
		}
		var b bytes.Buffer
		for _, p := range polls {
			b.WriteString(listLine(p))
		}
		reply(w, b.Bytes())
	case "ACK_POLL_REPORT":
		a, err := args(f, 2)
		if err != nil {
			return err
		}
		if err := s.store.AckReport(a[0], int32(a[1])); err != nil {
			return err
		}
		reply(w, nil)
	case "BACKUP":
		if len(f) > 2 || s.BackupDir == "" {
			return errBadRequest
		}
		name := s.Now().Format("20060102-150405")
		if len(f) == 2 {
			name = f[1]
		}
		if strings.ContainsAny(name, "/\\") || name == "." || name == ".." ||
			name == "latest" || strings.Contains(name, ".tmp-") {
			return errBadRequest
		}
		dir := filepath.Join(s.BackupDir, name)
		if err := os.MkdirAll(s.BackupDir, 0755); err != nil {
			return err
		}
		if err := s.store.Backup(dir); err != nil {
			return err
		}
		log.Printf("[poll.svc] backup in %s", dir)
		reply(w, []byte(dir))
	default:
		fmt.Fprintf(w, "ERR unknown_command\n")
	}
	return nil
}

// results formats a poll's results, with of the ballots only what the poll
// logs; comments always carry their person, as the BBS reports them.
func results(res *store.Results) []byte {
	p := res.Poll
	var b bytes.Buffer
	pollHead(&b, p)
	for _, o := range p.Options {
		fmt.Fprintf(&b, "option %d\t%d\t%s\n", o.ID, o.Votes, store.OneLine(o.Text))
	}
	fmt.Fprintf(&b, "voters %d\n", len(res.Voters))
	logs := p.LogVoter || p.LogIP || p.LogTime || p.LogChoice
	for _, v := range res.Voters {
		if logs {
			var person uint64
			var t int64
			var ip, choices string
			if p.LogVoter {
				person = v.PersonID
			}
			if p.LogTime {
				t = v.Published
			}
			if p.LogIP {
				ip = v.IP
			}
			if p.LogChoice {
				cs := make([]string, len(v.Choices))
				for i, c := range v.Choices {
					cs[i] = strconv.FormatInt(c, 10)
				}
				choices = strings.Join(cs, ",")
			}
			fmt.Fprintf(&b, "voter %d\t%d\t%s\t%s\n", person, t, store.OneLine(ip), choices)
		}
	}
	for _, v := range res.Voters {
		if v.Comment != "" {
			fmt.Fprintf(&b, "comment %d %d\n", v.PersonID, len(v.Comment))
			b.WriteString(v.Comment)
		}
	}
	block(&b, "body", p.Body)
	return b.Bytes()
}
