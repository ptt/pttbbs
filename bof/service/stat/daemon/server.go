// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/stat/model"
	"bof/service/stat/protocol"
	"bof/service/stat/storage"
)

type Server struct {
	socketPath   string
	store        *storage.Storage
	saveInterval time.Duration
	startTime    time.Time
	stopCh       chan struct{}
	rpc          *svcrpc.Server
}

func NewServer(socketPath string, store *storage.Storage, saveInterval time.Duration) *Server {
	if saveInterval <= 0 {
		saveInterval = 1 * time.Hour
	}
	s := &Server{
		socketPath:   socketPath,
		store:        store,
		saveInterval: saveInterval,
		startTime:    time.Now(),
		stopCh:       make(chan struct{}),
	}
	s.rpc = &svcrpc.Server{Name: "stat.svc", MaxRequest: 64 << 10, MaxConns: 512, Handle: s.handle,
		Status: func() (string, svcmsg.Msg) { return "", s.ProcessRequest(model.Request{Action: "STATUS"}).Msg() }}
	return s
}

func (s *Server) Start() error {
	if err := s.rpc.Listen(s.socketPath); err != nil {
		return err
	}
	log.Printf("[stat.svc] Listening on UNIX socket: %s", s.socketPath)

	// Start background save/prune ticker
	go s.backgroundLoop()

	// Setup graceful shutdown signal handler
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		sig := <-sigCh
		log.Printf("[stat.svc] Received signal %v, shutting down...", sig)
		s.Stop()
	}()

	s.rpc.Serve()
	// Only now, when nothing changes any more.
	if s.store.IsDirty() {
		n, err := s.store.Save()
		if err != nil {
			log.Printf("[stat.svc] Final save error: %v", err)
		} else {
			log.Printf("[stat.svc] Final save finished: %d entries saved", n)
		}
	}
	return nil
}

// Stop makes Start return, once the requests being served are done.
func (s *Server) Stop() {
	close(s.stopCh)
	s.rpc.Stop()
}

func (s *Server) handle(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
	req := model.Request{Action: cmd, Key: r.Text("key"), UserID: r.Text("userid"), Count: int(r.Int("count"))}
	set := func(key string) *int32 {
		if _, ok := r.Get(key); !ok {
			return nil
		}
		v := int32(r.Int(key))
		return &v
	}
	req.PostCount, req.MailCount, req.SongCount = set("post_count"), set("mail_count"), set("song_count")
	if err := r.Err(); err != nil {
		return nil, err
	}
	resp := s.ProcessRequest(req)
	if !resp.Success {
		return nil, &svcrpc.Error{Name: resp.Error, Message: resp.Message}
	}
	return resp.Msg(), nil
}

// failed is a request that makes no sense.
func failed(why string) model.Response {
	return model.Response{Error: svcrpc.BadRequest, Message: why}
}

func (s *Server) ProcessRequest(req model.Request) model.Response {
	switch req.Action {
	case protocol.CmdGet:
		stats := s.store.Get(req.UserID)
		if req.Key != "" {
			var val int32
			var lastSong int64
			switch req.Key {
			case "post":
				val = stats.PostCount
			case "mail":
				val = stats.MailCount
			case "song":
				val = stats.SongCount
			case "lastsong":
				// Value is int32 (wraps after 2038, read as uint32);
				// the full 64-bit timestamp is in LastSongTime.
				val = int32(stats.LastSongTime)
				lastSong = stats.LastSongTime
			default:
				return failed("unknown stat key: " + req.Key)
			}
			return model.Response{
				Success:      true,
				Value:        val,
				LastSongTime: lastSong,
			}
		}
		return model.Response{
			Success:      true,
			Stats:        stats,
			PostCount:    stats.PostCount,
			MailCount:    stats.MailCount,
			SongCount:    stats.SongCount,
			LastSongTime: stats.LastSongTime,
		}

	case protocol.CmdInc:
		switch req.Key {
		case "post":
			cnt, err := s.store.IncPost(req.UserID)
			if err != nil {
				return failed(err.Error())
			}
			return model.Response{Success: true, Value: cnt, PostCount: cnt}
		case "song":
			cnt, err := s.store.IncSong(req.UserID)
			if err != nil {
				return failed(err.Error())
			}
			return model.Response{Success: true, Value: cnt, SongCount: cnt, LastSongTime: time.Now().Unix()}
		default:
			return failed("unsupported inc stat key: " + req.Key)
		}

	case protocol.CmdAdd:
		switch req.Key {
		case "mail":
			cnt, err := s.store.AddMail(req.UserID, req.Count)
			if err != nil {
				return failed(err.Error())
			}
			return model.Response{Success: true, Value: cnt, MailCount: cnt}
		default:
			return failed("unsupported add stat key: " + req.Key)
		}

	case protocol.CmdIncPost:
		cnt, err := s.store.IncPost(req.UserID)
		if err != nil {
			return failed(err.Error())
		}
		return model.Response{Success: true, Value: cnt, PostCount: cnt}

	case protocol.CmdAddMail:
		cnt, err := s.store.AddMail(req.UserID, req.Count)
		if err != nil {
			return failed(err.Error())
		}
		return model.Response{Success: true, Value: cnt, MailCount: cnt}

	case protocol.CmdIncSong:
		cnt, err := s.store.IncSong(req.UserID)
		if err != nil {
			return failed(err.Error())
		}
		return model.Response{Success: true, Value: cnt, SongCount: cnt, LastSongTime: time.Now().Unix()}

	case protocol.CmdSet:
		if err := s.store.Set(req.UserID, req.PostCount, req.MailCount, req.SongCount); err != nil {
			return failed(err.Error())
		}
		return model.Response{Success: true, Message: "updated"}

	case "STATUS":
		today := model.TodayDate()
		lastSavedStr := "never"
		if !s.store.LastSaved().IsZero() {
			lastSavedStr = s.store.LastSaved().Format(time.RFC3339)
		}
		return model.Response{
			Success: true,
			Status: &model.ServiceStatus{
				Now:          time.Now().Format(time.RFC3339),
				Date:         today,
				TrackedUsers: s.store.CountTracked(),
				Uptime:       time.Since(s.startTime).Truncate(time.Second).String(),
				LastSave:     lastSavedStr,
			},
		}

	case protocol.CmdSave:
		n, err := s.store.Save()
		if err != nil {
			return model.Response{Error: "save_failed", Message: err.Error()}
		}
		return model.Response{
			Success: true,
			Message: fmt.Sprintf("saved %d active entries to disk", n),
		}

	case protocol.CmdPrune:
		n := s.store.Prune(model.TodayDate())
		return model.Response{
			Success: true,
			Message: fmt.Sprintf("pruned %d expired entries", n),
		}

	default:
		return model.Response{
			Error:   "unknown_command",
			Message: fmt.Sprintf("unknown action: %s", req.Action),
		}
	}
}

func (s *Server) backgroundLoop() {
	saveTicker := time.NewTicker(s.saveInterval)
	pruneTicker := time.NewTicker(1 * time.Hour)
	defer saveTicker.Stop()
	defer pruneTicker.Stop()

	for {
		select {
		case <-s.stopCh:
			return

		case <-saveTicker.C:
			if s.store.IsDirty() {
				n, err := s.store.Save()
				if err != nil {
					log.Printf("[stat.svc] Periodic save error: %v", err)
				} else {
					log.Printf("[stat.svc] Periodic save: %d entries saved", n)
				}
			}

		case <-pruneTicker.C:
			today := model.TodayDate()
			pruned := s.store.Prune(today)
			if pruned > 0 {
				log.Printf("[stat.svc] Pruned %d expired entries for date < %d", pruned, today)
			}
		}
	}
}
