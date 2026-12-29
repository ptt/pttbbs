// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

// The protocol of stat.svc, by package svcrpc. The counts are of a user
// today; key is post, mail or song (or lastsong, for GET).
//
//	GET       userid key?        -> json (DailyStats) if there is no key
//	INC       userid key
//	ADD       userid key count
//	INC_POST, INC_SONG  userid
//	ADD_MAIL  userid count
//	SET       userid post_count? mail_count? song_count?
//	SAVE, PRUNE
//	STATUS                       -> json (ServiceStatus)
//
// All give value (what was asked for by its key, or changed), post_count,
// mail_count, song_count, and maybe last_song_time and a message. Errors:
// bad_request, save_failed, unknown_command, and overloaded.

import (
	"errors"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
)

// Msg is a success as it is sent.
func (r Response) Msg() (m svcmsg.Msg) {
	m.AddInt("value", int64(r.Value))
	m.AddInt("post_count", int64(r.PostCount))
	m.AddInt("mail_count", int64(r.MailCount))
	m.AddInt("song_count", int64(r.SongCount))
	if r.LastSongTime != 0 {
		m.AddInt("last_song_time", r.LastSongTime)
	}
	if r.Message != "" {
		m.Add("message", r.Message)
	}
	switch {
	case r.Stats != nil:
		m.AddJSON(r.Stats)
	case r.Status != nil:
		m.AddJSON(r.Status)
	}
	return m
}

// Ask sends a request to the stat.svc at sock. An error it replied with is a
// Response without Success.
func Ask(sock string, req Request) (*Response, error) {
	var m svcmsg.Msg
	m.Add("userid", req.UserID)
	m.Add("key", req.Key)
	m.AddInt("count", int64(req.Count))
	set := func(key string, v *int32) {
		if v != nil {
			m.AddInt(key, int64(*v))
		}
	}
	set("post_count", req.PostCount)
	set("mail_count", req.MailCount)
	set("song_count", req.SongCount)
	cmd := req.Action
	r, err := svcrpc.Call(sock, time.Minute, cmd, m)
	var e *svcrpc.Error
	if errors.As(err, &e) {
		return &Response{Error: e.Name, Message: e.Message}, nil
	}
	if err != nil {
		return nil, err
	}
	resp := &Response{Success: true, Value: int32(r.Int("value")), Message: r.Text("message"),
		PostCount: int32(r.Int("post_count")), MailCount: int32(r.Int("mail_count")),
		SongCount: int32(r.Int("song_count")), LastSongTime: r.Int("last_song_time")}
	if _, ok := r.Get("json"); ok {
		if cmd == "STATUS" {
			resp.Status = &ServiceStatus{}
			err = r.JSON(resp.Status)
		} else {
			resp.Stats = &DailyStats{}
			err = r.JSON(resp.Stats)
		}
	}
	return resp, err
}
