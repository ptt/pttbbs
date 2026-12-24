// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"fmt"
	"log"
	"time"
)

type muteBBS interface {
	// MutedUntil is when a person may write in a board again, 0 if now.
	MutedUntil(person, board string) (int64, error)
	// SetMuted mutes a person until then (0: no more), with the modlog.
	SetMuted(a Actor, board, person string, until int64, reason string, r ModRecord) error
	// NoteMuted adds a line to what the person was muted for, everywhere.
	NoteMuted(person, line string) error
	// Notify sends a mail of the system.
	Notify(person, title, body string) error
}

const (
	maxMuteDays   = 100 * 365
	maxMuteReason = 200 // bytes
	// The actions in the modlog. The history of a board is made from them,
	// and nest.svc imports them.
	actionMute   = "暫停發言"
	actionUnmute = "開放發言"
)

// Muted is what came of muting or unmuting. Notified is false if the person
// could not be told; it is done all the same.
type Muted struct {
	Until    int64
	Notified bool
}

func siteTime(t int64) string { return time.Unix(t, 0).Format("01/02/2006 15:04:05") }

// daysLeft is as time_days_remaining() of mbbsd, which shows it before.
func daysLeft(until, now int64) int { return int((until-now)/86400 + 1) }

// muting gives the board and the person, and until when they are muted.
func (f *Flows) muting(a Actor, board, person, reason string) (b Board, p Person, until int64, err error) {
	if reason == "" || len(reason) > maxMuteReason {
		return b, p, 0, &Error{"invalid_body_field", fmt.Sprintf("reason is required (max %d bytes)", maxMuteReason)}
	}
	if b, err = f.moderated(a, board); err != nil {
		return
	}
	if p, err = f.BBS.Person(person); err != nil {
		return
	}
	until, err = f.BBS.MutedUntil(p.Name, b.Name)
	return
}

func (f *Flows) Mute(a Actor, board, person string, days int, reason string) (Muted, error) {
	reason = oneLine(reason)
	if days < 1 || days > maxMuteDays {
		return Muted{}, &Error{"invalid_body_field", fmt.Sprintf("days: 1 to %d", maxMuteDays)}
	}
	b, p, was, err := f.muting(a, board, person, reason)
	if err != nil {
		return Muted{}, err
	}
	if was > 0 {
		return Muted{}, &Error{"bbs_already_muted", ""}
	}
	start := now()
	m := Muted{Until: start + int64(days)*86400}
	err = f.BBS.SetMuted(a, b.Name, p.Name, m.Until, reason,
		ModRecord{Action: fmt.Sprintf("%s: %s %d天", actionMute, p.Name, days)})
	if err != nil {
		return Muted{}, err
	}
	m.Notified = f.tellMuted(p.Name,
		fmt.Sprintf("\x1b[1m\x1b[33m%s\x1b[m看板 暫停 \x1b[1;31m%s\x1b[m 發言，期限為 %d天\n  理由: %s\n",
			b.Name, p.Name, days, reason),
		b.Name+" 看板暫停發言通知",
		fmt.Sprintf("%s 看板已暫時停止讓您發表意見。\n"+
			"開始時間: %s (期限 %d天，此為執行時間，非原始犯規時間)\n"+
			"原因: %s\n其它資訊請洽該看板板規與公告。\n\n%s",
			b.Name, siteTime(start), days, reason, muteTerms))
	return m, nil
}

func (f *Flows) Unmute(a Actor, board, person, reason string) (Muted, error) {
	reason = oneLine(reason)
	b, p, was, err := f.muting(a, board, person, reason)
	if err != nil {
		return Muted{}, err
	}
	if was == 0 {
		return Muted{}, &Error{"bbs_not_muted", ""}
	}
	at := now()
	left := daysLeft(was, at)
	err = f.BBS.SetMuted(a, b.Name, p.Name, 0, reason,
		ModRecord{Action: fmt.Sprintf("%s: %s 原剩%d天", actionUnmute, p.Name, left)})
	if err != nil {
		return Muted{}, err
	}
	return Muted{Notified: f.tellMuted(p.Name,
		fmt.Sprintf("\x1b[1m\x1b[33m%s\x1b[m看板 解除 \x1b[1;32m%s\x1b[m 的禁言限制 (距原期限尚有 %d 天)\n  理由: %s\n",
			b.Name, p.Name, left, reason),
		b.Name+" 看板提前解除禁言通知",
		fmt.Sprintf("%s 看板已提前解除對您的禁言限制。\n解除時間: %s (距原期限尚有 %d 天)\n"+
			"原因: %s\n\n最晚於您重新上站後生效。\n",
			b.Name, siteTime(at), left, reason))}, nil
}

// tellMuted keeps it for the person, and mails them. The mail is from the
// system: who did it is not told, as the modlog only tells their role.
func (f *Flows) tellMuted(person, line, title, body string) bool {
	if err := f.BBS.NoteMuted(person, line); err != nil {
		log.Printf("[bof.svc] mute history of %s: %v", person, err)
	}
	if err := f.BBS.Notify(person, title, body); err != nil {
		log.Printf("[bof.svc] %s not told %q: %v", person, title, err)
		return false
	}
	return true
}

const muteTerms = "請注意，\n" +
	"\x1b[1;31m您目前使用的網站服務乃本站無償提供,\n" +
	"本站可隨時停止對您提供本站的免費服務.\n\x1b[m\n" +
	"依照您過去已親自同意之使用者條款," +
	"您已同意本站板主基於管理之考量,\n" +
	"得將您之帳號設定停止看板服務(水桶或暫停發言)、\n" +
	"刪除您發表之特定文章,\n" +
	"以及退回您發表之特定文章。\n\n" +
	"此乃本站與您之民事關係,\n" +
	"水桶或暫停發言設定、刪文設定、退文設定等,\n" +
	"\x1b[1;31m乃本站依民事契約終止部分原先無償提供予您之服務,\n\x1b[m" +
	"板主所為此類設定非為無權或無故,\n" +
	"應無由成立刑法妨礙電腦使用罪、公然侮辱罪、誹謗罪。\n\n" +
	"請勿濫行提告。\n"
