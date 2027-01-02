// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"bof-site/big5uao"
	"bof-site/siteconst"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
	"bof/service/nest/model"
	nest "bof/service/nest/protocol"
)

var testNow = time.Date(2027, 1, 2, 12, 0, 0, 0, time.Local)

const registered = siteconst.PERM_BASIC | siteconst.PERM_CHAT | siteconst.PERM_PAGE | siteconst.PERM_POST | siteconst.PERM_ACCEPTED

// bbs is a BBSHOME with fake services, which note what changes something.
type bbs struct {
	t        *testing.T
	home     string
	accounts []account
	posts    []nest.Post
	comments []nest.Comment
	did      []string
	mailed   string
}

func (b *bbs) serve(name string, handle func(cmd string, r *svcrpc.Request) (svcmsg.Msg, error)) {
	srv := &svcrpc.Server{Name: name, Handle: handle}
	if err := srv.Listen(filepath.Join(b.home, "run", name+".sock")); err != nil {
		b.t.Fatal(err)
	}
	go srv.Serve()
	b.t.Cleanup(func() { srv.Stop() })
}

func (b *bbs) write(path, text string) {
	path = filepath.Join(b.home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0755); err != nil {
		b.t.Fatal(err)
	}
}

func newBBS(t *testing.T) *bbs {
	old := testNow.AddDate(-1, 0, 0).Unix()
	at := func(days int) int64 { return testNow.AddDate(0, 0, -days).Unix() }
	b := &bbs{t: t, home: t.TempDir(), accounts: []account{
		{ID: 1, Name: "BadGuy", Published: old, Perms: registered, LastLogin: at(0), LastHost: "1.2.3.4"},
		{ID: 2, Name: "Friend", Published: old, Perms: registered, LastLogin: at(1), LastHost: "1.2.3.5"},
		{ID: 3, Name: "Mod", Published: old, Perms: registered | siteconst.PERM_BM, LastLogin: at(2), LastHost: "1.2.3.4"},
		{ID: 4, Name: "Other", Published: old, Perms: registered, LastLogin: at(1), LastHost: "11.2.3.4"},
		{ID: 5, Name: "Again", Published: at(1), Perms: registered, LastLogin: at(0), LastHost: "9.9.9.9"},
	}}
	post := func(id uint64, who string, person uint32, days int, board, name string) {
		b.posts = append(b.posts, nest.Post{ID: id, Community: board, Creator: who,
			CreatorID: uint64(model.PersonOf(person)), PublishedAt: at(days), Name: name})
	}
	post(10, "BadGuy", 1, 0, "Test", "買我")
	post(11, "BadGuy", 1, 1, "Ads", "買我")
	post(12, "BadGuy", 1, 2, "Ads", "\x1b[1;31m便宜\x1b[m")
	post(13, "BadGuy", 99, 3, "Ads", "以前的人")
	post(14, "BadGuy", 1, 30, "Ads", "很久以前")
	b.comments = []nest.Comment{
		{ID: 1, PostID: 50, Floor: 3, Creator: "BadGuy", PublishedAt: at(0), Content: "推我", Community: "Test"},
		{ID: 2, PostID: 50, Floor: 5, Creator: "BadGuy", PublishedAt: at(0), Content: "推我", Community: "Test"},
		{ID: 3, PostID: 51, Floor: 1, Creator: "Friend", PublishedAt: at(0), Content: "推我 too", Community: "Test"},
	}
	os.Mkdir(filepath.Join(b.home, "run"), 0755)
	b.write(mailTemplate, "作者: [系統]\n標題: [通知] {userid}\n\n{reason} {result}\n")
	b.write(postTemplate, string(big5uao.Encode("# {userid} {any}\n\n作者: [系統] 看板: ViolateLaw\n標題: [公告] {userid} {result}\n時間: {time}\n\n#1abc 因 {reason}\n")))
	b.write("bin/post", "#!/bin/sh\nprintf '%s|' \"$@\" >> "+b.home+"/posted; cat >> "+b.home+"/posted\n")
	did := func(format string, a ...any) { b.did = append(b.did, fmt.Sprintf(format, a...)) }

	b.serve("person.svc", func(cmd string, r *svcrpc.Request) (m svcmsg.Msg, _ error) {
		switch cmd {
		case "BY_NAME":
			id := uint32(0)
			for _, a := range b.accounts {
				if strings.EqualFold(a.Name, r.Text("name")) {
					id = a.ID
				}
			}
			return svcmsg.Fields("id", id), nil
		case "GET_ACCOUNT":
			return wire.Msg(b.accounts[r.Int("id")-1]), nil
		case "LIST_ACCOUNTS":
			// Two a page.
			for i := int(r.Int("from")) - 1; i < len(b.accounts) && i < int(r.Int("from"))+1; i++ {
				wire.Add(&m, b.accounts[i])
			}
		case "ADJUST":
			did("ADJUST %s vl=%s at=%s", r.Text("id"), r.Text("vl_count"), r.Text("set_timeviolatelaw"))
		case "PERMS":
			did("PERMS %s +%x -%x", r.Text("id"), r.Int("set"), r.Int("clear"))
		default:
			t.Errorf("person.svc: %s", cmd)
		}
		return m, nil
	})
	b.serve("utmp.svc", func(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
		did("%s %s", cmd, r.Text("target"))
		return nil, &svcrpc.Error{Name: "not_found"}
	})
	b.serve("nest.svc", func(cmd string, r *svcrpc.Request) (m svcmsg.Msg, _ error) {
		ours := func(creator, text, board string, at int64) bool {
			n := r.Text("creator_name")
			return (n == "" || n == creator) && at >= r.Int("bbs_since") && strings.Contains(text, r.Text("q")) &&
				(r.Text("community_name") == "" || r.Text("community_name") == board)
		}
		switch cmd {
		case "BBS_SEARCH_POSTS":
			for _, p := range b.posts {
				if ours(p.Creator, p.Name, p.Community, p.PublishedAt) {
					wire.Add(&m, p)
				}
			}
		case "BBS_SEARCH_COMMENTS":
			for _, c := range b.comments {
				if ours(c.Creator, c.Content, c.Community, c.PublishedAt) {
					wire.Add(&m, c)
				}
			}
		case "BBS_GET_PERSON_COUNTS":
			return svcmsg.Fields("post_count", 120, "comment_count", 7), nil
		case "REMOVE_POST":
			did("REMOVE_POST %s %s %s", r.Text("post_id"), r.Text("person_name"), r.Text("reason"))
		case "BBS_REMOVE_COMMENTS":
			did("REMOVE_COMMENTS %s %v", r.Text("post_id"), r.Texts("bbs_floor"))
			return svcmsg.Fields("removed", len(r.Texts("bbs_floor"))), nil
		case "BBS_SYNC_DIR":
			did("SYNC_DIR %s %v", r.Text("community_name"), r.Bool("full"))
		default:
			t.Errorf("nest.svc: %s", cmd)
		}
		return m, nil
	})
	return b
}

func (b *bbs) run(stdin string, args ...string) (rc int, out string) {
	b.did = nil
	os.Remove(filepath.Join(b.home, "posted"))
	var o bytes.Buffer
	rc = run(append([]string{"--encoding", "utf-8"}, args...), strings.NewReader(stdin), &o, &o, b.home, testNow)
	return rc, o.String()
}

func (b *bbs) posted() string {
	s, _ := os.ReadFile(filepath.Join(b.home, "posted"))
	return string(s)
}

func has(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("no %q in:\n%s", w, out)
		}
	}
}

func TestShow(t *testing.T) {
	b := newBBS(t)
	rc, out := b.run("", "--userid", "badguy", "--posts", "--comments")
	has(t, out, "BadGuy  #1", "來自 1.2.3.4", "文章: 共 120 篇 (含已刪除)，7 天內 3 篇", "買我  (x2)", "便宜\n", "很久以前",
		"推文: 共 7 則", "推我  (x2)")
	if rc != 0 || b.did != nil || strings.Contains(out, "以前的人") || strings.Contains(out, "\x1b") {
		t.Errorf("rc %d, did %q:\n%s", rc, b.did, out)
	}
	// Without mailbox.svc the rest is still told.
	rc, out = b.run("", "--userid", "BadGuy", "--all")
	has(t, out, "信件: 查不到", "文章: 共 120")
	if rc != 0 {
		t.Errorf("rc %d", rc)
	}
	rc, out = b.run("", "--userid", "NoSuch")
	has(t, out, "沒有這個帳號")
	if rc != 0 {
		t.Errorf("rc %d", rc)
	}
}

func TestRemove(t *testing.T) {
	b := newBBS(t)
	args := []string{"--userid", "BadGuy", "--posts", "--comments", "--remove", "--reason", "廣告"}
	for _, answer := range []string{"", "n\n", "yes please\n"} {
		if rc, out := b.run(answer, args...); rc != 1 || b.did != nil {
			t.Errorf("answer %q: rc %d, did %q\n%s", answer, rc, b.did, out)
		}
	}
	want := []string{"REMOVE_POST 10 sysop 廣告", "REMOVE_POST 11 sysop 廣告", "REMOVE_POST 12 sysop 廣告",
		"SYNC_DIR Ads true", "SYNC_DIR Test true", "REMOVE_COMMENTS 50 [3 5]"}
	if rc, out := b.run("y\n", args...); rc != 0 || !reflect.DeepEqual(b.did, want) {
		t.Errorf("rc %d, did %q, want %q\n%s", rc, b.did, want, out)
	}
	if b.run("", "--userid", "BadGuy", "--posts", "--remove", "--days", "0", "--board", "Ads", "-y"); len(b.did) != 4 {
		t.Errorf("all of Ads: did %q", b.did)
	}
}

// serveMail is mailbox.svc, for what is mailed by tickets.
func (b *bbs) serveMail() {
	b.serve("mailbox.svc", func(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
		if cmd == "CREATE_PRIVATE_MESSAGE" {
			b.did = append(b.did, fmt.Sprintf("MAIL %s %s %s", r.Text("bbs_mailbox"), r.Text("bbs_owner"), r.Text("name")))
			b.mailed = r.Text("content")
		}
		return nil, nil
	})
}

func TestBan(t *testing.T) {
	b := newBBS(t)
	b.serveMail()
	rc, out := b.run("", "--userid", "BadGuy", "--ban", "--reason", "張貼廣告", "-y")
	want := []string{"KICK BadGuy", fmt.Sprintf("ADJUST 1 vl=1 at=%d", testNow.Unix()),
		fmt.Sprintf("PERMS 1 +%x -0", siteconst.PERM_VIOLATELAW), "KICK BadGuy",
		"MAIL BadGuy [系統] [通知] BadGuy"}
	if rc != 0 || !reflect.DeepEqual(b.did, want) {
		t.Errorf("rc %d, did %q, want %q\n%s", rc, b.did, want, out)
	}
	has(t, b.posted(), "-encoding|utf-8|-|作者: [系統] 看板: ViolateLaw\n標題: [公告] BadGuy 罰單一張\n時間: Sat Jan  2 12:00:00 2027\n\n#1abc 因 張貼廣告\n")
	if strings.Contains(b.posted(), "{") {
		t.Errorf("posted the comments: %q", b.posted())
	}

	rc, _ = b.run("", "--userid", "BadGuy", "--suspend", "--reason", "x", "-y")
	if rc != 0 || len(b.did) != 3 || !strings.HasSuffix(b.did[1], "-f") {
		t.Errorf("suspend: rc %d, did %q", rc, b.did)
	}
	// Back to what it was, and nobody gets accepted by it.
	b.accounts[0].Perms = siteconst.PERM_VIOLATELAW | siteconst.PERM_NEED_APPROVAL
	b.run("", "--userid", "BadGuy", "--unban", "-y")
	if want := fmt.Sprintf("PERMS 1 +7 -%x", siteconst.PERM_VIOLATELAW|siteconst.PERM_NEED_APPROVAL); len(b.did) != 1 || b.did[0] != want {
		t.Errorf("unban: did %q, want %q", b.did, want)
	}
	// A second ticket before the first is paid.
	if b.run("", "--userid", "BadGuy", "--ban", "--reason", "x", "-y"); b.did != nil || b.posted() != "" {
		t.Errorf("banned again: %q", b.did)
	}

	// Nor without that of the mail; a suspension has none.
	b.write(mailTemplate, "作者: [系統]\n標題: x\n\n{code}\n")
	rc, out = b.run("", "--userid", "Friend", "--ban", "--reason", "x", "-y")
	if rc != 1 || b.did != nil || b.posted() != "" {
		t.Errorf("bad mail: rc %d, did %q", rc, b.did)
	}
	has(t, out, "etc/mails/spam_ban: 不認得 {code}，可以用的有 {userid}")
	if rc, _ := b.run("", "--userid", "Friend", "--suspend", "--reason", "x", "-y"); rc != 0 {
		t.Errorf("suspend: rc %d", rc)
	}

	// Without a text of the post that works nothing is done.
	const header = "作者: [系統] 看板: ViolateLaw\n標題: x\n\n"
	for text, want := range map[string]string{
		header + "{userid} {reson}": "不認得 {reson}，可以用的有 {userid}",
		header + "{user}":           "不認得 {user}",
		"[公告] {userid}\n因 {reason}": "看板",
		"作者: [系統] 看板:\n標題: x\n":     "看板",
		"作者: [系統] 看板: A\n標題:\n\nx":  "標題",
		"# only comments":           "看板",
	} {
		b.write(postTemplate, text)
		rc, out := b.run("", "--userid", "Friend", "--ban", "--reason", "x", "-y")
		if rc != 1 || b.did != nil || b.posted() != "" {
			t.Errorf("template %q: rc %d, did %q", text, rc, b.did)
		}
		has(t, out, want)
	}
	os.Remove(filepath.Join(b.home, postTemplate))
	if rc, _ := b.run("", "--userid", "Friend", "--ban", "--reason", "x", "-y"); rc != 1 || b.did != nil {
		t.Errorf("no template: rc %d, did %q", rc, b.did)
	}
}

func TestIP(t *testing.T) {
	b := newBBS(t)
	_, out := b.run("", "--ip", "1.2.3.4")
	has(t, out, "BadGuy", "Mod", "共 2 個帳號")
	_, out = b.run("", "--ip", "1.2.3.*")
	has(t, out, "Friend", "共 3 個帳號")

	// Moderators are not banned for sharing an address.
	_, out = b.run("", "--ip", "1.2.3.4", "--ban", "--reason", "x", "-y")
	has(t, out, "Mod 是站務或板主", "開罰單: BadGuy\n")

	line := func(days int, who, ip string) string {
		return testNow.AddDate(0, 0, -days).Format("01/02/2006 15:04:05 Mon") + fmt.Sprintf(" ENTER %-12s %s cc=0\n", who, ip)
	}
	b.write("usies", line(0, "Friend", "5.6.7.8")+"01/02/2027 12:00:01 Sat EXIT  Friend       Stay:1\n"+line(0, "Other", "15.6.7.8"))
	b.write("log/usies", line(1, "BadGuy", "5.6.7.8")+line(1, "badguy", "5.6.7.8"))
	b.write("adm/2026/usies/usies-20261231", line(2, "Again", "5.6.7.8"))
	b.write("adm/2026/usies/usies-20261225", line(8, "Mod", "5.6.7.8"))
	rc, out := b.run("", "--ip", "5.6.7.8", "--days", "3")
	has(t, out, "Friend  #2", "3 天內從 5.6.7.8 上站 2 次", "Again 是之後重新註冊的", "共 2 個帳號")
	if rc != 0 || strings.Contains(out, "Mod") || strings.Contains(out, "Other") {
		t.Errorf("rc %d:\n%s", rc, out)
	}
}

func TestKeyword(t *testing.T) {
	b := newBBS(t)
	rc, out := b.run("", "--keyword", "推我", "--comments", "--remove", "-y")
	has(t, out, "推文: 7 天內符合的 3 則", "來自 2 個作者", "不限帳號")
	if want := []string{"REMOVE_COMMENTS 50 [3 5]", "REMOVE_COMMENTS 51 [1]"}; rc != 0 || !reflect.DeepEqual(b.did, want) {
		t.Errorf("rc %d, did %q, want %q", rc, b.did, want)
	}
}

func TestOptions(t *testing.T) {
	b := newBBS(t)
	for _, args := range [][]string{
		{}, {"x"}, {"--userid", "a", "--ip", "1.2.3.4"}, {"--userid", "a", "--ban"}, {"--userid", "a", "--ban", "--reason", " "},
		{"--userid", "a", "--remove"}, {"--keyword", "x"}, {"--keyword", "x", "--posts", "--days", "0"},
		{"--ip", "1.2.3.4", "--unban"}, {"--userid", "a", "--ban", "--suspend", "--reason", "x"}, {"--userid", "a", "--days", "-1"},
	} {
		if rc, out := b.run("y\n", args...); rc != 2 || b.did != nil {
			t.Errorf("%q: rc %d, did %q\n%s", args, rc, b.did, out)
		}
	}
	for _, ip := range []string{"1.2.3", "1.*", "1.2.3.4.*", "a.b.c.*", "1.2.3.400"} {
		if _, err := ipMatcher(ip); err == nil {
			t.Errorf("ipMatcher(%q) accepted", ip)
		}
	}
	if m, err := ipMatcher("1.2.3.0/25"); err != nil || !m("1.2.3.4") || m("1.2.3.200") || m("") {
		t.Errorf("network: %v", err)
	}
}

func TestSampleNotices(t *testing.T) {
	b := newBBS(t)
	b.serveMail()
	for _, f := range []string{postTemplate, mailTemplate} {
		text, err := os.ReadFile("../../sample/" + f)
		if err != nil {
			t.Fatal(err)
		}
		b.write(f, string(text))
	}
	if rc, out := b.run("", "--userid", "BadGuy", "--ban", "--reason", "x\ny", "-y"); rc != 0 {
		t.Errorf("rc %d\n%s", rc, out)
	}
	has(t, b.posted(), "|-|作者: [Ptt法院] 看板: ViolateLaw\n標題: [報告] BadGuy:x y 判決\n", "     BadGuy因x y行為，\n違反本站站規，處以罰單一張，特此公告\n\n")
	has(t, b.mailed, "作者: [系統通知]\n標題: [報告] 違法判決報告\n", "BadGuy因x y行為", "繳交罰單")
}
