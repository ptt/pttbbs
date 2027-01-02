// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bof-site/siteconst"
	"bof/lib/archive"
	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/person/client"
	"bof/service/person/protocol"
)

// account is what is used of an account of person.svc.
type account struct {
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	Published int64  `json:"published_at"` // when it registered
	Perms     uint32 `json:"bbs_userlevel"`
	VLCount   int    `json:"bbs_vl_count"`
	LoginDays int64  `json:"bbs_numlogindays"`
	LastLogin int64  `json:"bbs_lastlogin"`
	LastHost  string `json:"bbs_lasthost"`

	// uses is how it used the address asked for, by the log of logins.
	uses    int
	lastUse int64
	useHost string
}

const staffPerms = siteconst.PERM_BM | siteconst.PERM_ACCOUNTS | siteconst.PERM_CHATROOM |
	siteconst.PERM_BOARDS | siteconst.PERM_SYSOP | siteconst.PERM_BBSADM | siteconst.PERM_GROUP_OP |
	siteconst.PERM_GROUP_LEAD | siteconst.PERM_POLICE | siteconst.PERM_POLICE_MAN

func (a *account) staff() bool { return a.Perms&staffPerms != 0 }

func (a *account) suspended() bool { return a.Perms&siteconst.PERM_BASIC == 0 }

func (a *account) status() string {
	var s []string
	if a.Perms&siteconst.PERM_ACCEPTED != 0 {
		s = append(s, "已認證")
	} else {
		s = append(s, "未認證")
	}
	if a.staff() {
		s = append(s, "站務或板主")
	}
	if a.suspended() {
		s = append(s, "停權中")
	}
	if a.Perms&siteconst.PERM_VIOLATELAW != 0 {
		s = append(s, "罰單未繳")
	}
	if a.VLCount > 0 {
		s = append(s, fmt.Sprintf("違規 %d 次", a.VLCount))
	}
	return strings.Join(s, "，")
}

func (t *tool) person() *client.Client { return client.New(client.SocketPath(t.home)) }

// byName is the account name has, or one with the name alone if none does
// (removed: what it sent is still found by the name).
func (t *tool) byName(name string) (*account, error) {
	id, err := t.person().ByName(name)
	if err != nil {
		return nil, fmt.Errorf("person.svc: %w", err)
	}
	if id == 0 {
		return &account{Name: name}, nil
	}
	return t.byID(uint32(id))
}

func (t *tool) byID(id uint32) (*account, error) {
	m, err := t.person().Call(protocol.CmdGetAccount, client.Fields("id", id))
	if err != nil {
		return nil, fmt.Errorf("person.svc: %w", err)
	}
	var a account
	if err := wire.Get(m, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// targets are the accounts asked for.
func (t *tool) targets() ([]*account, error) {
	switch {
	case t.userids != "":
		var out []*account
		for _, name := range strings.FieldsFunc(t.userids, func(r rune) bool { return r == ',' || r == ' ' }) {
			a, err := t.byName(name)
			if err != nil {
				return nil, err
			}
			out = append(out, a)
		}
		return out, nil
	case t.email != "":
		return t.byEmail()
	case t.ip != "":
		match, err := ipMatcher(t.ip)
		if err != nil {
			return nil, err
		}
		if t.daysSet && t.days > 0 {
			return t.byLog(match)
		}
		return t.byLastHost(match)
	}
	return nil, nil
}

func (t *tool) byEmail() (out []*account, _ error) {
	m, err := t.person().Call(protocol.CmdEmailUsers, client.Fields("email", t.email))
	if err != nil {
		return nil, fmt.Errorf("person.svc: %w", err)
	}
	users, err := wire.List[struct {
		ID      uint32 `json:"id"`
		Name    string `json:"name"`
		Deleted bool   `json:"deleted"`
	}](m, "id")
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		if u.Deleted {
			fmt.Fprintf(t.out, "(%s #%d 已經刪除)\n", u.Name, u.ID)
			continue
		}
		a, err := t.byID(u.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// ipMatcher tells whether an address is s: one address, a network
// (1.2.3.0/24), or the beginning of one (1.2.3. or 1.2.3.*).
func ipMatcher(s string) (func(string) bool, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return func(ip string) bool {
			a, err := netip.ParseAddr(ip)
			return err == nil && p.Contains(a)
		}, nil
	}
	if a, err := netip.ParseAddr(s); err == nil {
		want := a.String()
		return func(ip string) bool { return ip == want }, nil
	}
	head := strings.TrimRight(strings.TrimRight(s, "*."), ".")
	parts := strings.Split(head, ".")
	if len(parts) < 2 || len(parts) > 3 || head == s {
		return nil, fmt.Errorf("IP %q 不對 (例如 1.2.3.4、1.2.3.* 或 1.2.3.0/24)", s)
	}
	if _, err := netip.ParseAddr(head + strings.Repeat(".0", 4-len(parts))); err != nil {
		return nil, fmt.Errorf("IP %q 不對 (例如 1.2.3.4、1.2.3.* 或 1.2.3.0/24)", s)
	}
	return func(ip string) bool { return strings.HasPrefix(ip, head+".") }, nil
}

// byLastHost reads all the accounts (a minute or so for millions).
func (t *tool) byLastHost(match func(string) bool) (out []*account, _ error) {
	fmt.Fprintln(t.err, "查所有帳號的最後上站 IP，請稍候...")
	p := t.person()
	p.Timeout = time.Minute
	for from := uint32(1); ; {
		m, err := p.Call(protocol.CmdListAccounts, client.Fields("from", from, "limit", 4096))
		if err != nil {
			return nil, fmt.Errorf("person.svc: %w", err)
		}
		page, err := wire.List[account](m, "id")
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for i := range page {
			if match(page[i].LastHost) {
				a := page[i]
				out = append(out, &a)
			}
		}
		if from = page[len(page)-1].ID + 1; from == 0 {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastLogin > out[j].LastLogin })
	return out, nil
}

const usiesTime = "01/02/2006 15:04:05"

// byLog reads the logins of the last days from usies: today's, that of
// yesterday until it is archived, and the archives of bin/rotatelog.
func (t *tool) byLog(match func(string) bool) ([]*account, error) {
	since := t.now.AddDate(0, 0, -t.days)
	files := []string{filepath.Join(t.home, "usies"), filepath.Join(t.home, "log", "usies")}
	for d := 0; d <= t.days+1; d++ {
		files = append(files, archive.Of(t.home, "usies", t.now.AddDate(0, 0, -d))...)
	}
	type use struct {
		n       int
		last    int64
		host    string
		asTyped string
	}
	uses := map[string]*use{}
	read := 0
	oldest := t.now
	for _, fn := range files {
		f, err := archive.Open(fn)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(t.err, "查 %s ...\n", strings.TrimPrefix(fn, t.home+"/"))
		read++
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<20)
		for first := true; sc.Scan(); {
			line := sc.Bytes()
			if len(line) < len(usiesTime) || (!first && !bytes.Contains(line, []byte(" ENTER "))) {
				continue
			}
			if first {
				if at, err := time.ParseInLocation(usiesTime, string(line[:len(usiesTime)]), t.now.Location()); err == nil {
					first = false
					if at.Before(oldest) {
						oldest = at
					}
				}
			}
			// 01/02/2027 00:58:04 Sat ENTER userid  1.2.3.4 cc=...
			w := strings.Fields(string(line))
			if len(w) < 6 || w[3] != "ENTER" || !match(w[5]) {
				continue
			}
			at, err := time.ParseInLocation(usiesTime, w[0]+" "+w[1], t.now.Location())
			if err != nil || at.Before(since) {
				continue
			}
			u := uses[strings.ToLower(w[4])]
			if u == nil {
				u = &use{}
				uses[strings.ToLower(w[4])] = u
			}
			u.n++
			if at.Unix() >= u.last {
				u.last, u.host, u.asTyped = at.Unix(), w[5], w[4]
			}
		}
		err = sc.Err()
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fn, err)
		}
	}
	if read == 0 {
		return nil, fmt.Errorf("找不到 usies 記錄")
	}
	if oldest.After(since.Add(24 * time.Hour)) {
		fmt.Fprintf(t.err, "注意: 記錄只到 %s，更早的查不到\n", oldest.Format("2006-01-02"))
	}
	var out []*account
	for _, u := range uses {
		a, err := t.byName(u.asTyped)
		if err != nil {
			return nil, err
		}
		if a.ID != 0 && a.Published > u.last {
			// The name was registered again since.
			fmt.Fprintf(t.out, "(%s 是之後重新註冊的，用過這個 IP 的是之前的帳號，略過)\n", a.Name)
			continue
		}
		a.uses, a.lastUse, a.useHost = u.n, u.last, u.host
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].lastUse != out[j].lastUse {
			return out[i].lastUse > out[j].lastUse
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (t *tool) showAccount(a *account) {
	if a.ID == 0 {
		fmt.Fprintf(t.out, "%s  (沒有這個帳號，或已經移除)\n", a.Name)
		return
	}
	fmt.Fprintf(t.out, "%s  #%d  %s 註冊  %s\n", a.Name, a.ID, day(a.Published), a.status())
	fmt.Fprintf(t.out, "  最後上站 %s  來自 %s  (上站 %d 天)\n", minute(a.LastLogin), orDash(a.LastHost), a.LoginDays)
	if a.uses > 0 {
		fmt.Fprintf(t.out, "  %d 天內從 %s 上站 %d 次，最後是 %s\n", t.days, a.useHost, a.uses, minute(a.lastUse))
	}
}

// setPerms changes the permissions, and the count of tickets before them (the
// permission alone would let a new ticket be paid at once).
func (t *tool) setPerms(a *account, set, clear uint32, adjust svcmsg.Msg, reason string) error {
	p := t.person()
	if len(adjust) > 0 {
		m := client.Fields("id", a.ID, "reason", reason)
		if _, err := p.Call(protocol.CmdAdjust, append(m, adjust...)); err != nil {
			return err
		}
	}
	_, err := p.Call(protocol.CmdPerms, client.Fields("id", a.ID, "set", set, "clear", clear, "reason", reason))
	return err
}

func day(at int64) string { return stamp(at, "2006-01-02") }

func minute(at int64) string { return stamp(at, "2006-01-02 15:04") }

func stamp(at int64, layout string) string {
	if at == 0 {
		return "-"
	}
	return time.Unix(at, 0).Format(layout)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
