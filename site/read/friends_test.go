// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"path/filepath"
	"testing"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
)

func TestFriendBoards(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "friend.sock")
	s := &svcrpc.Server{Name: "friend", Handle: func(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
		if cmd != "HBFL_USER" || r.Int("uid") != 7 {
			t.Errorf("asked %s of %d", cmd, r.Int("uid"))
			return nil, &svcrpc.Error{Name: "unknown_command"}
		}
		return svcmsg.Fields("bid", 15, "bid", 88), nil
	}}
	if err := s.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	t.Cleanup(s.Stop)
	bids, err := (&friendCache{socket: sock}).ask(7)
	if err != nil || len(bids) != 2 || !bids[15] || !bids[88] {
		t.Errorf("boards %v, %v", bids, err)
	}
}
