// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
	"bof/service/person/store"
)

func TestVerifyPhone(t *testing.T) {
	// The phones of persons 1 (deleted) and 2.
	phones := map[uint32]string{1: "886911111111", 2: "886922222222"}
	var did []string
	sock := filepath.Join(t.TempDir(), "s")
	srv := &svcrpc.Server{Name: "person.svc", Handle: func(cmd string, r *svcrpc.Request) (m svcmsg.Msg, _ error) {
		switch cmd {
		case "BY_NAME":
			return svcmsg.Fields("id", map[string]int{"two": 2, "three": 3}[r.Text("name")]), nil
		case "VERIFIED_BY", "VERIFICATIONS":
			for id, key := range phones {
				if key == r.Text("key") || cmd == "VERIFICATIONS" && int64(id) == r.Int("id") {
					wire.Add(&m, store.Verification{Person: id, Method: 2, Key: key, Deleted: id == 1})
				}
			}
		case "VERIFY_SET":
			did = append(did, fmt.Sprintf("%s %s %s", r.Text("id"), r.Text("method"), r.Text("key")))
		case "SET_REGISTRATION":
			did = append(did, r.Text("id")+" "+r.Text("bbs_justify"))
		default:
			t.Errorf("unexpected %s", cmd)
		}
		return m, nil
	}}
	if err := srv.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	t.Cleanup(func() { srv.Stop() })
	c := ctlClient{sock: sock}
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.Local)

	for _, tc := range []struct{ who, phone string }{
		{"three", "0911111111"}, // of a deleted account
		{"three", "0922222222"}, // of another
		{"two", "0933333333"},   // has one already
		{"nobody", "0933333333"}, {"three", "12345"}, {"three", "0212345678"}, {"three", "88691234"},
	} {
		if err := c.verifyPhone(tc.who, tc.phone, now); err == nil || did != nil {
			t.Errorf("%v: %v, did %q", tc, err, did)
		}
	}
	for _, phone := range []string{"0933333333", "886933333333"} {
		did = nil
		err := c.verifyPhone("three", phone, now)
		if want := []string{"3 2 886933333333", "3 <SMS>: 01/02/2027 10:00:00 Sat"}; err != nil || !reflect.DeepEqual(did, want) {
			t.Errorf("%s: %v, did %q, want %q", phone, err, did, want)
		}
	}
	// Again the same is fine.
	if err := c.verifyPhone("two", "0922222222", now); err != nil {
		t.Error(err)
	}
}
