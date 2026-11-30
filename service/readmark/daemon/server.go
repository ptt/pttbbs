// Package daemon serves the read marks on a UNIX socket, one request per
// connection, as the other services of the BBS:
//
//	LOAD <userid> <published>\n          -> OK <n>\n + n bytes of boards
//	SAVE <userid> <published> <n>\n + n  -> OK 0\n (merged per board)
//	DELETE <userid>\n                    -> OK 0\n
//	PING\n                               -> OK 0\n
//
// Errors are "ERR <reason>\n". The boards are in the marks encoding.
package daemon

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"pttbbs/readmark/marks"
	"pttbbs/readmark/store"
)

const (
	maxPayload = 8 << 20
	ioTimeout  = 5 * time.Second
)

// SocketPath is where readmark.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "readmark.svc.sock")
}

type Server struct {
	store    *store.Store
	listener net.Listener
	wg       sync.WaitGroup
	Verbose  bool
}

func NewServer(st *store.Store) *Server { return &Server{store: st} }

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
		return fmt.Errorf("another readmark.svc is listening on %s", path)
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
			if strings.Contains(err.Error(), "use of closed network connection") {
				break
			}
			log.Printf("[readmark.svc] accept: %v", err)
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

func replyErr(w io.Writer, reason string) {
	fmt.Fprintf(w, "ERR %s\n", reason)
}

func parsePublished(s string) (uint32, bool) {
	v, err := strconv.ParseUint(s, 10, 32)
	return uint32(v), err == nil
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
	if len(f) == 0 {
		replyErr(conn, "bad_request")
		return
	}
	w := bufio.NewWriter(conn)
	defer w.Flush()

	switch f[0] {
	case "PING":
		reply(w, nil)
	case "LOAD":
		if len(f) != 3 {
			replyErr(w, "bad_request")
			return
		}
		pub, ok := parsePublished(f[2])
		if !ok {
			replyErr(w, "bad_request")
			return
		}
		boards, err := s.store.Load(f[1], pub)
		if err != nil {
			log.Printf("[readmark.svc] LOAD %s: %v", f[1], err)
			replyErr(w, "couldnt_load")
			return
		}
		reply(w, marks.Encode(boards))
		if s.Verbose {
			log.Printf("[readmark.svc] LOAD %s: %d boards", f[1], len(boards))
		}
	case "SAVE":
		if len(f) != 4 {
			replyErr(w, "bad_request")
			return
		}
		pub, ok := parsePublished(f[2])
		n, err := strconv.Atoi(f[3])
		if !ok || err != nil || n < 0 || n > maxPayload {
			replyErr(w, "bad_request")
			return
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			replyErr(w, "bad_request")
			return
		}
		boards, err := marks.Decode(buf)
		if err != nil {
			replyErr(w, "malformed")
			return
		}
		if err := s.store.Save(f[1], pub, boards); err != nil {
			log.Printf("[readmark.svc] SAVE %s: %v", f[1], err)
			replyErr(w, "couldnt_save")
			return
		}
		reply(w, nil)
		if s.Verbose {
			log.Printf("[readmark.svc] SAVE %s: %d boards", f[1], len(boards))
		}
	case "DELETE":
		if len(f) != 2 {
			replyErr(w, "bad_request")
			return
		}
		if err := s.store.Delete(f[1]); err != nil {
			replyErr(w, "couldnt_delete")
			return
		}
		reply(w, nil)
	default:
		replyErr(w, "unknown_command")
	}
}
