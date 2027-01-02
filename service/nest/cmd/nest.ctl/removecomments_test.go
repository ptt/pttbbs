// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
	"bof/service/nest/protocol"
)

func TestRemoveComments(t *testing.T) {
	now := time.Unix(1800000000, 0)
	var asked protocol.SearchComments
	var removed []string
	broken := ""
	fakeDaemon(t, func(cmd string, r *svcrpc.Request) (m svcmsg.Msg, _ error) {
		switch cmd {
		case "BBS_SEARCH_COMMENTS":
			asked = protocol.SearchComments{}
			r.Into(&asked)
			for _, c := range []protocol.Comment{{ID: 1, PostID: 7, Floor: 2}, {ID: 2, PostID: 8, Floor: 1}, {ID: 3, PostID: 7, Floor: 5}} {
				c.Creator, c.Content, c.Community, c.File = "Spam", "buy", "B", "M.1.A.001"
				wire.Add(&m, c)
			}
		case "BBS_REMOVE_COMMENTS":
			if r.Text("post_id") == broken {
				return nil, errors.New("broken")
			}
			fl := r.Texts("bbs_floor")
			removed = append(removed, strings.Join([]string{r.Text("post_id"), strings.Join(fl, ","), r.Text("person_name"), r.Text("reason")}, " "))
			m = svcmsg.Fields("removed", len(fl))
		default:
			t.Errorf("unexpected %s", cmd)
		}
		return m, nil
	})
	run := func(args ...string) (int, string) {
		asked, removed = protocol.SearchComments{}, nil
		var out bytes.Buffer
		rc := runRemoveComments(args, &out, now)
		return rc, out.String()
	}

	// As before there were flags.
	if rc, out := run("spam", "3"); rc != 0 || out != "OK 3\n" {
		t.Errorf("rc %d, %q", rc, out)
	}
	if want := []string{"7 2,5 sysop ", "8 1 sysop "}; !reflect.DeepEqual(removed, want) {
		t.Errorf("removed %q, want %q", removed, want)
	}
	if asked.CreatorName != "spam" || !asked.CurrentCreator || asked.Since != now.AddDate(0, 0, -3).Unix() || asked.ShowRemoved {
		t.Errorf("asked %+v", asked)
	}

	run("-community", "B", "-since", "1700000000", "-until", "1700000100", "-q", "buy", "-re", "b.y", "-mod", "m", "-reason", "ad", "-")
	if asked.CreatorName != "" || asked.CurrentCreator || asked.CommunityName != "B" || asked.Q != "buy" || asked.Regexp != "b.y" ||
		asked.Since != 1700000000 || asked.Until != 1700000100 {
		t.Errorf("asked %+v", asked)
	}
	if len(removed) != 2 || removed[0] != "7 2,5 m ad" {
		t.Errorf("removed %q", removed)
	}

	if rc, out := run("-n", "spam"); rc != 0 || removed != nil || !strings.Contains(out, "3 comments found, none removed") {
		t.Errorf("-n: rc %d, removed %q, %q", rc, removed, out)
	}

	// Nothing is searched or removed for what it does not understand.
	for _, args := range [][]string{{}, {"-"}, {""}, {"spam", "-n"}, {"spam", "0"}, {"spam", "7", "x"}, {"-re", "(", "spam"}} {
		if rc, _ := run(args...); rc == 0 || removed != nil || asked.Limit != 0 {
			t.Errorf("%q: rc %d, asked %+v, removed %q", args, rc, asked, removed)
		}
	}

	// The other posts are still done.
	broken = "7"
	if rc, out := run("spam"); rc != 1 || out != "OK 1\n" {
		t.Errorf("broken: rc %d, %q", rc, out)
	}
}
