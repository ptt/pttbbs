// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// The protocol of friend.svc, by package svcrpc. Fields left out are empty
// or 0; brdname finds a board if there is no bid, and userid a person if
// there is no uid (a person ID).
//
//	LOGIN        userid pid sid uid
//	FRIEND_SYNC  userid uid pid sid
//	LOGOUT       userid pid
//	RELOAD       userid
//	HBFL_USER    uid userid             -> bid... (the hidden boards), gen
//	HBFL_CHECK   bid brdname uid userid -> allowed, gen
//	HBFL_RELOAD  bid brdname (all if neither)  -> gen
//	HBFL_BOARD   bid brdname            -> gen
//	QUERY        userid
//
// All give a message for people, and most more of it in json, as STATUS
// does. Errors: bad_request, not_found, unavailable (person.svc or the SHM
// is not there), unknown_command, and overloaded.

import (
	"encoding/json"
	"errors"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
)

func (s *Service) handle(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
	req := Request{Action: cmd, UserID: r.Text("userid"), Community: r.Text("brdname"),
		BID: int(r.Int("bid")), UID: int(r.Int("uid")), PID: int(r.Int("pid")), SID: int(r.Int("sid"))}
	if err := r.Err(); err != nil {
		return nil, err
	}
	resp := s.ProcessRequest(req)
	if !resp.Success {
		if resp.Error == "" {
			resp.Error = svcrpc.BadRequest
		}
		return nil, &svcrpc.Error{Name: resp.Error, Message: resp.Message}
	}
	return resp.msg(), nil
}

// msg is a success as it is sent.
func (r Response) msg() (m svcmsg.Msg) {
	m.Add("message", r.Message)
	if r.Gen != 0 {
		m.AddInt("gen", int64(r.Gen))
	}
	for _, bid := range r.BIDs {
		m.AddInt("bid", int64(bid))
	}
	if r.Allowed != nil {
		m.AddBool("allowed", *r.Allowed)
	}
	if r.Data != nil {
		m.AddJSON(r.Data)
	}
	return m
}

// Ask sends a request to the friend.svc at sock. An error
// it replied with is a Response without Success.
func Ask(sock string, req Request) (*Response, error) {
	var m svcmsg.Msg
	add := func(key string, v int) {
		if v != 0 {
			m.AddInt(key, int64(v))
		}
	}
	m.Add("userid", req.UserID)
	m.Add("brdname", req.Community)
	add("bid", req.BID)
	add("uid", req.UID)
	add("pid", req.PID)
	add("sid", req.SID)
	cmd := req.Action
	// A reload of all hidden boards takes long.
	r, err := svcrpc.Call(sock, 5*time.Minute, cmd, m)
	var e *svcrpc.Error
	if errors.As(err, &e) {
		return &Response{Error: e.Name, Message: e.Message}, nil
	}
	if err != nil {
		return nil, err
	}
	resp := &Response{Success: true, Message: r.Text("message"), Gen: int(r.Int("gen"))}
	for _, f := range r {
		if f.Key == "bid" {
			resp.BIDs = append(resp.BIDs, int(svcmsg.Msg{f}.Int("bid")))
		}
	}
	if _, ok := r.Get("allowed"); ok {
		allowed := r.Int("allowed") != 0
		resp.Allowed = &allowed
	}
	if v, ok := r.Get("json"); ok {
		resp.Data = json.RawMessage(v)
	}
	return resp, nil
}
