// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bof-site/siteconst"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
)

type tool struct {
	options
	home     string
	now      time.Time
	out, err io.Writer
	confirm  func() bool
	failed   bool // something could not be done; the rest was
}

// job is content to take down.
type job struct {
	kind  *kind
	query query
	items []item
}

func (t *tool) since() int64 {
	if t.days == 0 {
		return 0
	}
	return t.now.AddDate(0, 0, -t.days).Unix()
}

func (t *tool) span() string {
	if t.days == 0 {
		return "全部"
	}
	return fmt.Sprintf("%d 天內", t.days)
}

func (t *tool) warn(format string, a ...any) {
	t.failed = true
	fmt.Fprintf(t.err, "spam_admin: "+format+"\n", a...)
}

func (t *tool) run() error {
	// Before anything is done.
	if t.ban || t.suspend {
		if err := t.checkNotices(); err != nil {
			return fmt.Errorf("範本有問題，什麼都沒有做: %w", err)
		}
	}

	byKeyword := t.userids == "" && t.ip == "" && t.email == ""
	var who []*account
	var jobs []job
	var err error
	if byKeyword {
		who, jobs, err = t.findKeyword()
	} else {
		who, err = t.targets()
		if err == nil && len(who) == 0 {
			fmt.Fprintln(t.out, "沒有符合的帳號。")
			return nil
		}
		for i, a := range who {
			if i > 0 {
				fmt.Fprintln(t.out)
			}
			t.showAccount(a)
			for _, k := range t.kinds() {
				if j, ok := t.show(k, a); ok {
					jobs = append(jobs, j)
				}
			}
		}
		if len(who) > 1 {
			fmt.Fprintf(t.out, "\n共 %d 個帳號。\n", len(who))
		}
	}
	if err != nil {
		return err
	}
	return t.act(who, jobs)
}

// show tells what a sent of kind k; the job is to remove that of t.days.
func (t *tool) show(k *kind, a *account) (job, bool) {
	q := query{who: a, keyword: t.keyword, board: t.board}
	filtered := t.keyword != "" || t.board != ""
	last, err := k.find(t, q, 1, recent)
	if err != nil {
		if down(err) && !t.remove {
			fmt.Fprintf(t.out, "  %s: 查不到 (%v)\n", k.label, err)
		} else {
			t.warn("%s 的%s: %v", a.Name, k.label, err)
		}
		return job{}, false
	}
	q.since = t.since()
	var inSpan []item
	if len(last) < recent {
		for _, it := range wanted(last) {
			if it.at >= q.since {
				inSpan = append(inSpan, it)
			}
		}
	} else if inSpan, err = k.all(t, q); err != nil {
		t.warn("%s 的%s: %v", a.Name, k.label, err)
		return job{}, false
	}
	line := fmt.Sprintf("  %s: %s %d %s", k.label, t.span(), len(inSpan), k.unit)
	if filtered {
		line = fmt.Sprintf("  %s: %s符合的 %d %s", k.label, t.span(), len(inSpan), k.unit)
	} else if n, err := k.total(t, a); err == nil {
		line = fmt.Sprintf("  %s: 共 %d %s (含已刪除)，%s %d %s", k.label, n, k.unit, t.span(), len(inSpan), k.unit)
	}
	fmt.Fprintln(t.out, line)
	for _, s := range titles(wanted(last)) {
		fmt.Fprintf(t.out, "    %s\n", s)
	}
	return job{k, q, inSpan}, len(inSpan) > 0
}

// findKeyword looks for the keyword in what anyone sent; the accounts are its
// authors, those with the most first.
func (t *tool) findKeyword() (who []*account, jobs []job, _ error) {
	n := map[string]int{}
	for _, k := range t.kinds() {
		q := query{since: t.since(), keyword: t.keyword, board: t.board}
		items, err := k.all(t, q)
		if err != nil {
			return nil, nil, err
		}
		fmt.Fprintf(t.out, "%s: %s符合的 %d %s\n", k.label, t.span(), len(items), k.unit)
		for _, s := range titles(items) {
			fmt.Fprintf(t.out, "    %s\n", s)
		}
		for _, it := range items {
			n[it.creator]++
		}
		if len(items) > 0 {
			jobs = append(jobs, job{k, q, items})
		}
	}
	names := make([]string, 0, len(n))
	for name := range n {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if n[names[i]] != n[names[j]] {
			return n[names[i]] > n[names[j]]
		}
		return names[i] < names[j]
	})
	if len(names) > 0 {
		fmt.Fprintf(t.out, "\n來自 %d 個作者:\n", len(names))
	}
	for _, name := range names {
		a, err := t.byName(name)
		if err != nil {
			return nil, nil, err
		}
		fmt.Fprintf(t.out, "%5d  ", n[name])
		t.showAccount(a)
		who = append(who, a)
	}
	return who, jobs, nil
}

// act does what was asked for, once confirmed: accounts first, or they go on
// while their content is removed.
func (t *tool) act(who []*account, jobs []job) error {
	var plan []string
	var names []string
	var accounts []*account
	verb := ""
	switch {
	case t.ban:
		verb = "開罰單"
	case t.suspend:
		verb = "永久停權"
	case t.unban:
		verb = "取消罰單與停權"
	case t.kick:
		verb = "踢下線"
	}
	if verb != "" {
		for _, a := range who {
			switch {
			case a.ID == 0:
				fmt.Fprintf(t.out, "(%s 沒有帳號，不%s)\n", a.Name, verb)
			case a.staff() && t.userids == "" && (t.ban || t.suspend):
				fmt.Fprintf(t.out, "(%s 是站務或板主，不%s；真的要的話用 --userid)\n", a.Name, verb)
			case t.ban && a.Perms&siteconst.PERM_VIOLATELAW != 0:
				fmt.Fprintf(t.out, "(%s 的罰單還沒繳，不再開)\n", a.Name)
			case t.suspend && a.suspended():
				fmt.Fprintf(t.out, "(%s 已經停權)\n", a.Name)
			case t.unban && !a.suspended() && a.Perms&siteconst.PERM_VIOLATELAW == 0:
				fmt.Fprintf(t.out, "(%s 沒有罰單，也沒有停權)\n", a.Name)
			default:
				accounts = append(accounts, a)
				names = append(names, a.Name)
			}
		}
		if len(names) > 0 {
			plan = append(plan, fmt.Sprintf("%s: %s", verb, strings.Join(names, " ")))
		}
	}
	if t.remove {
		for _, j := range jobs {
			whose := "不限帳號"
			if j.query.who != nil {
				whose = j.query.who.Name
			}
			plan = append(plan, fmt.Sprintf("移除%s: %s %s的 %d %s", j.kind.label, whose, t.span(), len(j.items), j.kind.unit))
		}
	}
	if len(plan) == 0 {
		if t.remove || verb != "" {
			fmt.Fprintln(t.out, "\n沒有要做的事。")
		}
		return nil
	}
	fmt.Fprintf(t.out, "\n即將:\n  %s\n", strings.Join(plan, "\n  "))
	if t.reason != "" {
		fmt.Fprintf(t.out, "理由: %s\n", t.reason)
	}
	if !t.yes && !t.confirm() {
		return fmt.Errorf("取消，什麼都沒有做")
	}
	for _, a := range accounts {
		if err := t.punish(a); err != nil {
			t.warn("%s: %v", a.Name, err)
			continue
		}
		fmt.Fprintf(t.out, "%s: 已%s\n", a.Name, verb)
	}
	if t.remove {
		for _, j := range jobs {
			n, err := j.kind.remove(t, j.query, j.items)
			fmt.Fprintf(t.out, "%s: 移除了 %d %s\n", j.kind.label, n, j.kind.unit)
			if err != nil {
				t.warn("有些%s沒有移除: %v", j.kind.label, err)
			}
		}
	}
	return nil
}

func (t *tool) kickOff(a *account) error {
	_, err := svcrpc.Call(filepath.Join(t.home, "run", "utmp.svc.sock"), time.Minute, "KICK", svcmsg.Fields("target", a.Name))
	if err != nil && down(err) {
		return fmt.Errorf("沒有踢下線: utmp.svc: %w", err)
	}
	return nil // or was not online
}

func (t *tool) punish(a *account) error {
	const suspended = siteconst.PERM_POST | siteconst.PERM_CHAT | siteconst.PERM_PAGE | siteconst.PERM_BASIC
	var set, clear uint32
	var adjust svcmsg.Msg
	result, reason := "", "spam_admin: "+t.reason
	switch {
	case t.ban:
		set, result = siteconst.PERM_VIOLATELAW, "罰單一張"
		adjust = svcmsg.Fields("vl_count", 1, "set_timeviolatelaw", t.now.Unix())
	case t.suspend:
		set, clear, result = siteconst.PERM_VIOLATELAW|siteconst.PERM_NEED_APPROVAL, suspended, "永久停權"
	case t.unban:
		clear, reason = siteconst.PERM_VIOLATELAW, "spam_admin --unban"
		if a.suspended() {
			clear |= siteconst.PERM_NEED_APPROVAL
			set = suspended
			if a.Perms&siteconst.PERM_ACCEPTED == 0 {
				set &^= siteconst.PERM_POST // it never had
			}
		} else if a.VLCount > 0 {
			adjust = svcmsg.Fields("vl_count", -1)
		}
		return t.setPerms(a, set, clear, adjust, reason)
	case t.kick:
		return t.kickOff(a)
	}
	// Kicked first, as its sessions could save over it; and again, if it came
	// back meanwhile.
	kicked := t.kickOff(a)
	if err := t.setPerms(a, set, clear, adjust, reason); err != nil {
		return err
	}
	if kicked == nil {
		kicked = t.kickOff(a)
	}
	if kicked != nil {
		t.warn("%s: %v", a.Name, kicked)
	}
	if err := t.post(a, result); err != nil {
		t.warn("%s: 沒有公告: %v", a.Name, err)
	}
	// How to pay; there is no way out of a suspension.
	if t.ban {
		if err := t.mail(a, result); err != nil {
			t.warn("%s: 沒有寄信給他: %v", a.Name, err)
		}
	}
	return nil
}
