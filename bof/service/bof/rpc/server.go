// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package rpc is the protocol of bof.svc, by package svcrpc.
//
// A request is a command with the fields "user", the userid of who asks,
// "from", the address they are at, and those of the command, which are in
// the file of its flow.
package rpc

import (
	"log"
	"path/filepath"
	"strings"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/bof/flow"
)

// SocketPath is where bof.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "bof.svc.sock")
}

// request is a command as it came.
type request struct {
	flow.Actor
	*svcrpc.Request
}

// A command reads its fields, checks r.Err, and gives those of the reply.
type command func(f *flow.Flows, r *request) (svcmsg.Msg, error)

var commands = map[string]command{}

// register adds the commands of a flow.
func register(cmds map[string]command) {
	for k, c := range cmds {
		commands[k] = c
	}
}

type Server struct {
	svcrpc.Server
	Flows   *flow.Flows
	Verbose bool // log each request, not only those that fail
}

func New(f *flow.Flows) *Server {
	s := &Server{Flows: f}
	s.Server = svcrpc.Server{Name: "bof.svc", Handle: s.handle, Invalid: flow.ErrInvalid.Name}
	return s
}

func (s *Server) handle(name string, req *svcrpc.Request) (svcmsg.Msg, error) {
	c, ok := commands[name]
	if !ok {
		return nil, svcrpc.ErrUnknownCommand
	}
	r := &request{flow.Actor{Name: req.Text("user"), From: req.Text("from")}, req}
	if r.Name == "" {
		return nil, &svcrpc.Error{Name: flow.ErrInvalid.Name}
	}
	start := time.Now()
	out, err := c(s.Flows, r)
	if s.Verbose || err != nil {
		log.Printf("[bof.svc] %s by %s: %v, err=%v", name, r.Name, time.Since(start).Round(time.Microsecond), err)
	}
	if err == nil {
		return out, nil
	}
	e := flow.AsError(err)
	if strings.HasSuffix(e.Name, "_unavailable") {
		return nil, &svcrpc.Error{Name: e.Name} // why is about the site
	}
	return nil, &svcrpc.Error{Name: e.Name, Message: e.Message}
}
