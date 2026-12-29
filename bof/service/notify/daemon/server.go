// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"bof/service/notify/store"
)

type Server struct {
	socket string
	store  *store.Store
	ln     net.Listener
	wg     sync.WaitGroup
	quit   chan struct{}
}

func New(socket string, st *store.Store) *Server {
	return &Server{socket: socket, store: st, quit: make(chan struct{})}
}

// IsSocketOccupied tells whether another instance serves the socket.
func IsSocketOccupied(path string) bool {
	conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err == nil {
		conn.Close()
		return true
	}
	return false
}

func (s *Server) Start() error {
	if IsSocketOccupied(s.socket) {
		return fmt.Errorf("another notify.svc is listening on %s", s.socket)
	}
	if err := os.MkdirAll(filepath.Dir(s.socket), 0755); err != nil {
		return err
	}
	_ = os.Remove(s.socket)
	ln, err := net.Listen("unix", s.socket)
	if err != nil {
		return err
	}
	_ = os.Chmod(s.socket, 0660)
	s.ln = ln
	s.wg.Add(1)
	go s.acceptLoop()
	return nil
}

func (s *Server) Stop() {
	close(s.quit)
	if s.ln != nil {
		_ = s.ln.Close()
	}
	s.wg.Wait()
}

func (s *Server) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.quit:
				return
			default:
				continue
			}
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer conn.Close()
			s.handle(conn)
		}()
	}
}

type AddRequest struct {
	Notification store.Notification `json:"notification"`
}
type AddResponse struct {
	Notification store.Notification `json:"notification"`
	Created      bool               `json:"created"`
}

type ListRequest struct {
	RecipientID uint32 `json:"recipient_id"`
	Kind        uint8  `json:"kind"`
	UnreadOnly  bool   `json:"unread_only"`
	Offset      int    `json:"offset"`
	Limit       int    `json:"limit"`
}
type ListResponse struct {
	Notifications []store.Notification `json:"notifications"`
}

type UnreadCountRequest struct {
	RecipientID uint32 `json:"recipient_id"`
}
type UnreadCountResponse struct {
	Replies  int `json:"replies"`
	Mentions int `json:"mentions"`
}

type MarkReadRequest struct {
	RecipientID uint32 `json:"recipient_id"`
	ID          uint64 `json:"id"`
	Read        bool   `json:"read"`
}
type MarkReadResponse struct {
	Notification store.Notification `json:"notification"`
}

type MarkAllReadRequest struct {
	RecipientID uint32 `json:"recipient_id"`
	Kind        uint8  `json:"kind"`
}
type CountResponse struct {
	Count int `json:"count"`
}

type MarkTargetDeletedRequest struct {
	TargetKind uint8  `json:"target_kind"`
	TargetID   uint64 `json:"target_id"`
	Deleted    bool   `json:"deleted"`
}

type PurgePersonRequest struct {
	RecipientID uint32 `json:"recipient_id"`
}

func (s *Server) handle(conn net.Conn) {
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return
	}
	parts := strings.Fields(line)
	if len(parts) == 0 {
		writeErr(conn, "bad_request")
		return
	}
	if parts[0] == "PING" {
		_, _ = conn.Write([]byte("OK PONG\n"))
		return
	}
	if parts[0] != "API" || len(parts) < 3 {
		writeErr(conn, "bad_request")
		return
	}
	method := parts[1]
	n, err := strconv.Atoi(parts[2])
	if err != nil || n < 0 || n > 1<<20 {
		writeErr(conn, "bad_request")
		return
	}
	body := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(r, body); err != nil {
			writeErr(conn, "bad_request")
			return
		}
	}
	resp, err := s.dispatch(method, body)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(conn, "not_found")
		} else {
			writeErr(conn, err.Error())
		}
		return
	}
	b, err := json.Marshal(resp)
	if err != nil {
		writeErr(conn, "encode_error")
		return
	}
	_, _ = fmt.Fprintf(conn, "OK %d\n%s", len(b), b)
}

func writeErr(w io.Writer, code string) {
	_, _ = fmt.Fprintf(w, "ERR %s\n", code)
}

func decode(b []byte, v any) error {
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, v)
}

func (s *Server) dispatch(method string, body []byte) (any, error) {
	switch method {
	case "Add":
		var req AddRequest
		if err := decode(body, &req); err != nil {
			return nil, err
		}
		n, created, err := s.store.Add(req.Notification)
		if err != nil {
			return nil, err
		}
		return AddResponse{Notification: n, Created: created}, nil
	case "List":
		var req ListRequest
		if err := decode(body, &req); err != nil {
			return nil, err
		}
		items, err := s.store.List(req.RecipientID, req.Kind, req.UnreadOnly, req.Offset, req.Limit)
		if err != nil {
			return nil, err
		}
		return ListResponse{Notifications: items}, nil
	case "UnreadCount":
		var req UnreadCountRequest
		if err := decode(body, &req); err != nil {
			return nil, err
		}
		r, m := s.store.UnreadCount(req.RecipientID)
		return UnreadCountResponse{Replies: r, Mentions: m}, nil
	case "MarkRead":
		var req MarkReadRequest
		if err := decode(body, &req); err != nil {
			return nil, err
		}
		n, err := s.store.MarkRead(req.RecipientID, req.ID, req.Read)
		if err != nil {
			return nil, err
		}
		return MarkReadResponse{Notification: n}, nil
	case "MarkAllRead":
		var req MarkAllReadRequest
		if err := decode(body, &req); err != nil {
			return nil, err
		}
		c, err := s.store.MarkAllRead(req.RecipientID, req.Kind)
		if err != nil {
			return nil, err
		}
		return CountResponse{Count: c}, nil
	case "MarkTargetDeleted":
		var req MarkTargetDeletedRequest
		if err := decode(body, &req); err != nil {
			return nil, err
		}
		c, err := s.store.MarkTargetDeleted(req.TargetKind, req.TargetID, req.Deleted)
		if err != nil {
			return nil, err
		}
		return CountResponse{Count: c}, nil
	case "Clear":
		var req MarkAllReadRequest
		if err := decode(body, &req); err != nil {
			return nil, err
		}
		c, err := s.store.Clear(req.RecipientID, req.Kind)
		if err != nil {
			return nil, err
		}
		return CountResponse{Count: c}, nil
	case "PurgePerson":
		var req PurgePersonRequest
		if err := decode(body, &req); err != nil {
			return nil, err
		}
		c, err := s.store.PurgePerson(req.RecipientID)
		if err != nil {
			return nil, err
		}
		return CountResponse{Count: c}, nil
	default:
		return nil, fmt.Errorf("unknown_method")
	}
}
