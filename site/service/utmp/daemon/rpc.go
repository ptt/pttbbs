// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// The protocol of utmp.svc, by package svcrpc:
//
//	STATUS, UPDATE, RESET, WATCH  -> json (UTMPStatus)
//	NUM                           -> number
//	REBUILD
//	FIX                           -> json (FixResult)
//	KICK     target               -> json (FixResult)
//
// All give a message for people. Errors: bad_request, not_found (no such
// session), unavailable (no SHM), unknown_command.

import (
	"errors"
	"time"

	"bof-site/service/utmp/protocol"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
)

const (
	errUnavailable = "unavailable"
	errNotFound    = "not_found"
	errUnknown     = "unknown_command"
)

func (s *Service) handle(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
	resp := s.ProcessRequest(Request{Action: cmd, Target: r.Text("target")})
	if !resp.Success {
		return nil, &svcrpc.Error{Name: resp.Error, Message: resp.Message}
	}
	return resp.msg(), nil
}

// msg is a success as it is sent.
func (r Response) msg() (m svcmsg.Msg) {
	m.Add("message", r.Message)
	if r.Number != nil {
		m.AddInt("number", int64(*r.Number))
	}
	switch {
	case r.Status != nil:
		m.AddJSON(r.Status)
	case r.Fix != nil:
		m.AddJSON(r.Fix)
	}
	return m
}

// Ask sends a request to the utmp.svc at sock. An error it replied with is a
// Response without Success.
func Ask(sock string, req Request) (*Response, error) {
	var m svcmsg.Msg
	if req.Target != "" {
		m.Add("target", req.Target)
	}
	cmd := req.Action
	r, err := svcrpc.Call(sock, time.Minute, cmd, m)
	var e *svcrpc.Error
	if errors.As(err, &e) {
		return &Response{Error: e.Name, Message: e.Message}, nil
	}
	if err != nil {
		return nil, err
	}
	resp := &Response{Success: true, Message: r.Text("message")}
	if _, ok := r.Get("number"); ok {
		n := int(r.Int("number"))
		resp.Number = &n
	}
	if _, ok := r.Get("json"); ok {
		if cmd == protocol.CmdFix || cmd == protocol.CmdKick {
			resp.Fix = &FixResult{}
			err = r.JSON(resp.Fix)
		} else {
			resp.Status = &UTMPStatus{}
			err = r.JSON(resp.Status)
		}
	}
	return resp, err
}
