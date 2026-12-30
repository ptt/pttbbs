// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package content

import (
	"path/filepath"
	"testing"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
)

func TestCheck(t *testing.T) {
	in := Request{Kind: KindMail, UserID: "me", IP: "1.2.3.4", Board: "Test", Recipient: "you",
		Flags: FlagMulti | FlagNew, Recipients: 120, Title: "[通告] 😀", Text: "作者: me\n\n第一行\n", Header: true}
	say := Verdict{Deny: true, Alert: true, Ban: true, Report: true, Reporter: "a b", Reason: "廣告\n第二行", Details: "😀"}
	var got *Request
	srv := &svcrpc.Server{Name: "content.svc", Handle: func(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
		var err error
		if got, err = ParseRequest(r); err != nil || cmd != CmdCheck {
			return nil, err
		}
		return say.Msg(), nil
	}}
	sock := filepath.Join(t.TempDir(), "s")
	if err := srv.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	defer srv.Stop()
	v, err := Check(sock, time.Second, &in)
	if err != nil || v != say || *got != in {
		t.Errorf("%+v %v\n%+v", v, err, got)
	}
	if _, err := Check(sock, time.Second, &Request{Kind: "bogus"}); err == nil {
		t.Error("a kind that is none")
	}
	if _, err := Check(sock+"x", time.Second, &in); err == nil {
		t.Error("nobody there")
	}
}
