// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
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

	"bof/service/stash/store"
)

const maxRequestBytes = 1 << 20 // 1 MiB

// SocketPath returns $BBSHOME/run/stash.svc.sock.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "stash.svc.sock")
}

// IsSocketOccupied reports whether another instance is listening on sock.
func IsSocketOccupied(sock string) bool {
	c, err := net.DialTimeout("unix", sock, 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// Request/response types shared with stash/client.
type GetRequest struct {
	Root string `json:"root"`
	Name string `json:"name"`
}

type GetResponse struct {
	Found bool       `json:"found"`
	Item  store.Item `json:"item,omitempty"`
}

type PutRequest struct {
	Root      string `json:"root"`
	Name      string `json:"name"`
	Value     []byte `json:"value"`
	TTLSec    int64  `json:"ttl_sec,omitempty"`
	IfUpdated *int64 `json:"if_updated,omitempty"`
}

type PutResponse struct {
	Item store.Item `json:"item"`
}

type DeleteRequest struct {
	Root string `json:"root"`
	Name string `json:"name"`
}

type DeleteResponse struct {
	Deleted bool `json:"deleted"`
}

type ListRequest struct {
	Root         string `json:"root"`
	Prefix       string `json:"prefix,omitempty"`
	Cursor       string `json:"cursor,omitempty"`
	Limit        int    `json:"limit,omitempty"`
	IncludeValue bool   `json:"include_value,omitempty"`
}

type ListResponse struct {
	Items      []store.Item `json:"items"`
	NextCursor string       `json:"next_cursor,omitempty"`
}

type ListRootsRequest struct {
	Prefix string `json:"prefix,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type ListRootsResponse struct {
	Roots      []store.RootInfo `json:"roots"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

type PurgeRequest struct {
	Root string `json:"root"`
}

type PurgeResponse struct {
	Removed int64 `json:"removed"`
}

// Server serves stash.svc over a Unix domain socket.
type Server struct {
	store   *store.Store
	ln      net.Listener
	wg      sync.WaitGroup
	Verbose bool
}

func NewServer(st *store.Store) *Server {
	return &Server{store: st}
}

func (s *Server) Listen(sock string) error {
	if err := os.MkdirAll(filepath.Dir(sock), 0755); err != nil {
		return err
	}
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	_ = os.Chmod(sock, 0660)
	s.ln = ln
	return nil
}

func (s *Server) Serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				break
			}
			log.Printf("[stash.svc] accept: %v", err)
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(conn)
		}()
	}
	s.wg.Wait()
}

func (s *Server) Stop() {
	if s.ln != nil {
		_ = s.ln.Close()
	}
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return
	}
	line = strings.TrimSpace(line)
	if line == "PING" {
		_, _ = io.WriteString(conn, "OK\n")
		return
	}
	parts := strings.Fields(line)
	if len(parts) != 3 || parts[0] != "API" {
		writeErr(conn, "bad_request")
		return
	}
	method := parts[1]
	n, err := strconv.Atoi(parts[2])
	if err != nil || n < 0 || n > maxRequestBytes {
		writeErr(conn, "bad_length")
		return
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return
	}
	if s.Verbose {
		log.Printf("[stash.svc] %s (%d bytes)", method, n)
	}
	resp, err := s.dispatch(method, body)
	if err != nil {
		writeErr(conn, err.Error())
		return
	}
	out, err := json.Marshal(resp)
	if err != nil {
		writeErr(conn, "internal_error")
		return
	}
	_, _ = fmt.Fprintf(conn, "OK %d\n%s", len(out), out)
}

func writeErr(w io.Writer, code string) {
	_, _ = fmt.Fprintf(w, "ERR %s\n", code)
}

func (s *Server) dispatch(method string, body []byte) (any, error) {
	switch method {
	case "Get":
		var req GetRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, errors.New("bad_json")
		}
		item, found, err := s.store.Get(req.Root, req.Name)
		if err != nil {
			return nil, err
		}
		return GetResponse{Found: found, Item: item}, nil

	case "Put":
		var req PutRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, errors.New("bad_json")
		}
		item, err := s.store.Put(req.Root, req.Name, req.Value, req.TTLSec, req.IfUpdated)
		if err != nil {
			return nil, err
		}
		return PutResponse{Item: item}, nil

	case "Delete":
		var req DeleteRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, errors.New("bad_json")
		}
		deleted, err := s.store.Delete(req.Root, req.Name)
		if err != nil {
			return nil, err
		}
		return DeleteResponse{Deleted: deleted}, nil

	case "List":
		var req ListRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, errors.New("bad_json")
		}
		items, next, err := s.store.List(req.Root, req.Prefix, req.Cursor, req.Limit, req.IncludeValue)
		if err != nil {
			return nil, err
		}
		return ListResponse{Items: items, NextCursor: next}, nil

	case "ListRoots":
		var req ListRootsRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, errors.New("bad_json")
		}
		roots, next, err := s.store.ListRoots(req.Prefix, req.Cursor, req.Limit)
		if err != nil {
			return nil, err
		}
		return ListRootsResponse{Roots: roots, NextCursor: next}, nil

	case "Purge":
		var req PurgeRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, errors.New("bad_json")
		}
		removed, err := s.store.Purge(req.Root)
		if err != nil {
			return nil, err
		}
		return PurgeResponse{Removed: removed}, nil

	default:
		return nil, errors.New("unknown_method")
	}
}
