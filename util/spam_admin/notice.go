// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"bof-site/cbbs"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/mailbox/protocol"
)

// The templates of what is told of a ticket: in public (and of a suspension),
// and to who got it. mbbsd and bof.svc use the same for those of content.svc.
const (
	postTemplate = "etc/posts/spam_ban"
	mailTemplate = "etc/mails/spam_ban"
)

func (t *tool) notice(template, userid, result string) (title, owner, text string, err error) {
	return cbbs.TicketNotice(filepath.Join(t.home, template), template == mailTemplate,
		cbbs.Ticket{UserID: userid, Reason: t.reason, Result: result, Time: t.now})
}

// checkNotices: nobody is to be punished without templates that work.
func (t *tool) checkNotices() error {
	_, _, _, err := t.notice(postTemplate, "x", "x")
	if err == nil && t.ban {
		_, _, _, err = t.notice(mailTemplate, "x", "x")
	}
	return err
}

func (t *tool) post(a *account, result string) error {
	_, _, text, err := t.notice(postTemplate, a.Name, result)
	if err != nil {
		return err
	}
	// It takes the board, title and owner from the header.
	cmd := exec.Command(filepath.Join(t.home, "bin", "post"), "-encoding", "utf-8", "-")
	cmd.Dir, cmd.Stdin = t.home, strings.NewReader(text)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("bin/post: %v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (t *tool) mail(a *account, result string) error {
	title, owner, text, err := t.notice(mailTemplate, a.Name, result)
	if err != nil {
		return err
	}
	_, err = svcrpc.Call(filepath.Join(t.home, "run", "mailbox.svc.sock"), time.Minute, protocol.CmdCreatePrivateMessage,
		svcmsg.Fields("bbs_mailbox", a.Name, "recipient_name", a.Name, "bbs_owner", owner, "name", title, "content", text))
	if err != nil {
		return fmt.Errorf("mailbox.svc: %w", err)
	}
	return nil
}
