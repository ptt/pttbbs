// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package daemon

// WMSG sorts the wmsg log (熱線記錄, kept by mbbsd/wmsg.c) of a user by the
// person each message was exchanged with, and mails one log per person.
// It replaces util/waterball.pl and its jobspool. The lines are
//
//	ESC[1;33;46m★<from>ESC[37;45m <message> ESC[m [MM/DD/YYYY HH:MM:SS]
//	To <to>: <message> [MM/DD/YYYY HH:MM:SS]

import (
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
)

const (
	// A new paragraph, with the time, after this long without a message.
	wmsgGap        = 30 * time.Minute
	wmsgTimeLayout = "01/02/2006 15:04:05"
	ctimeLayout    = "Mon Jan _2 15:04:05 2006"
)

var (
	ansiSeq     = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	wmsgInRe    = regexp.MustCompile(`^★(\S+) (.*?)\s*\[(\d\d/\d\d/\d{4} \d\d:\d\d:\d\d)\]$`)
	wmsgOutRe   = regexp.MustCompile(`^To (\S+?): ?(.*?)\s*\[(\d\d/\d\d/\d{4} \d\d:\d\d:\d\d)\]$`)
	loginNotice = regexp.MustCompile(`<<(上|下)站通知>> -- 我(走|來)囉！`)
	errNoWmsg   = errors.New("no messages")
)

type wmsgLine struct {
	peer string
	in   bool // from peer, else to peer
	t    time.Time
	text string // without colors
	orig string // as in the log
}

// parseWmsg gives the messages in log (UTF-8); other lines (e.g. the
// header of the mail) are skipped.
func parseWmsg(log string) []wmsgLine {
	var lines []wmsgLine
	for _, orig := range strings.Split(log, "\n") {
		orig = strings.TrimRight(orig, "\r")
		plain := ansiSeq.ReplaceAllString(orig, "")
		in := true
		m := wmsgInRe.FindStringSubmatch(plain)
		if m == nil {
			in = false
			if m = wmsgOutRe.FindStringSubmatch(plain); m == nil {
				continue
			}
		}
		t, err := time.ParseInLocation(wmsgTimeLayout, m[3], time.Local)
		if err != nil {
			continue
		}
		lines = append(lines, wmsgLine{peer: m[1], in: in, t: t, text: m[2], orig: orig})
	}
	return lines
}

// sortWmsg gives the log with each peer of me, in the order they first
// appear: the lines as they are if colored, else in plain text with the
// time of each conversation.
func sortWmsg(lines []wmsgLine, me string, colored bool) ([]string, map[string]string) {
	var peers []string
	logs := map[string]*strings.Builder{}
	last := map[string]time.Time{}
	for _, l := range lines {
		if !colored && loginNotice.MatchString(l.text) {
			continue
		}
		b := logs[l.peer]
		if b == nil {
			b = &strings.Builder{}
			logs[l.peer] = b
			peers = append(peers, l.peer)
		}
		if colored {
			b.WriteString(l.orig + "\n")
			continue
		}
		if prev, ok := last[l.peer]; !ok || l.t.Sub(prev) > wmsgGap {
			if ok {
				b.WriteString(prev.Format(ctimeLayout) + "\n\n")
			}
			b.WriteString(l.t.Format(ctimeLayout) + "\n")
		}
		who := me
		if l.in {
			who = l.peer
		}
		fmt.Fprintf(b, "%-*s %s\n", max(len(l.peer), len(me))+1, who+":", l.text)
		last[l.peer] = l.t
	}
	out := make(map[string]string, len(logs))
	for p, b := range logs {
		if t, ok := last[p]; ok {
			b.WriteString(t.Format(ctimeLayout) + "\n")
		}
		out[p] = b.String()
	}
	return peers, out
}

// localReceiver gives the BBS user id in rcpt if it is <id>.bbs@MYHOSTNAME,
// so it is delivered without going through the relay.
func (s *Server) localReceiver(rcpt string) string {
	i := strings.LastIndexByte(rcpt, '@')
	if i < 0 || !strings.EqualFold(rcpt[i+1:], s.cfg.Hostname) ||
		!strings.HasSuffix(strings.ToLower(rcpt[:i]), ".bbs") {
		return ""
	}
	return receiverID(rcpt[:i])
}

// wmsg mails the wmsg log of user (content, in the storage encoding) to
// rcpt, one mail per peer.
func (s *Server) wmsg(user, rcpt string, colored bool, content []byte) error {
	if !validHomeID.MatchString(user) {
		return fmt.Errorf("bad user")
	}
	if uid, registered, _ := s.bbs.LoadMailUser(user); uid < 1 || registered != user {
		return errNoSuchUser
	}
	addr, err := checkRcpt(rcpt)
	if err != nil {
		return err
	}
	peers, logs := sortWmsg(parseWmsg(s.codec.fromStorageArticle(content)), user, colored)
	if len(peers) == 0 {
		return errNoWmsg
	}

	local := s.localReceiver(addr)
	var registered string
	if local != "" {
		uid, id, rejects := s.bbs.LoadMailUser(local)
		if uid < 1 {
			return errNoSuchUser
		}
		// As the relay would have: others may refuse mails from outside.
		if rejects && id != user {
			return fmt.Errorf("%s rejects outside mails", id)
		}
		registered = id
	}
	for _, p := range peers {
		subject := "和 " + p + " 的水球記錄"
		if registered != "" {
			title := subject
			if !s.cfg.Mailbox {
				title = s.codec.truncate(title, ttLen)
			}
			err = s.deliverHome(registered, user, title,
				mailHeader(user, title, time.Now())+logs[p])
		} else {
			err = s.out.sendFormat(user, addr, s.codec.toMB(subject),
				s.codec.toStorage(logs[p]), !colored)
		}
		if err != nil {
			return err
		}
	}
	log.Printf("[mailer.svc] Sorted the wmsg log of %s into %d mails for %s",
		user, len(peers), addr)
	return nil
}
