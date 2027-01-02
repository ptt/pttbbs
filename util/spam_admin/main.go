// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Command spam_admin deals with those who abuse the BBS: it finds who they are
// and what they sent (from person.svc, nest.svc and mailbox.svc), takes that
// down, and gives tickets or suspends them.
//
// Without an action it changes nothing. An action tells first what it is about
// to do, and asks.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"bof-site/cbbs"
	siteterm "bof-site/term"
)

const usageText = `用法: spam_admin <對象> [內容] [動作] [選項]

對象 (選一種):
  --userid ID[,ID...]   這些帳號
  --ip ADDR             最後一次上站用這個 IP 的帳號；ADDR 可以是 1.2.3.4、
                        1.2.3.* 或 1.2.3.0/24。加了 --days N 則是 N 天內
                        用過的 (查 usies 記錄)
  --email ADDR          認證過這個信箱的帳號
  --keyword TEXT        不限帳號，內容有這些字的 (不分大小寫)。也可以和上面
                        的一起用，只看他們有這些字的內容

內容:
  --posts  --comments  --mails  --all
                        文章、推文、寄出的信件、全部。列出總數、最近幾天的
                        數量，和最近 10 種標題 (重複的併成一筆)

動作 (都會先列出來再問，-y 不問):
  --remove              移除最近幾天內的上述內容 (可以復原)
  --ban                 開罰單，踢下線，公告 (etc/posts/spam_ban) 並寄信
                        告訴他怎麼繳 (etc/mails/spam_ban)
  --suspend             永久停權，並公告，踢下線
  --unban               取消罰單或停權 (只能用 --userid)
  --kick                踢下線

選項:
  --reason TEXT         理由，--ban 和 --suspend 一定要有
  --days N              最近幾天，預設 7；0 是不限
  --board NAME          只看這個看板的文章和推文
  -y                    不要問
  --encoding ENC        終端機的編碼: auto, utf-8 或 big5

例:
  spam_admin --userid BadGuy --all
  spam_admin --userid BadGuy --all --remove --ban --reason '張貼廣告'
  spam_admin --ip 1.2.3.4 --days 7
  spam_admin --keyword 'spam.example' --posts --comments --days 1 --remove
`

type options struct {
	userids, ip, email, keyword                     string
	posts, comments, mails, all                     bool
	remove, ban, suspend, unban, kick, yes, daysSet bool
	reason, board                                   string
	days                                            int
}

func (o *options) kinds() (out []*kind) {
	for _, k := range []struct {
		on bool
		k  *kind
	}{{o.posts, postKind}, {o.comments, commentKind}, {o.mails, mailKind}} {
		if k.on || o.all {
			out = append(out, k.k)
		}
	}
	return out
}

// check refuses what does not go together.
func (o *options) check() error {
	who := 0
	for _, s := range []string{o.userids, o.ip, o.email} {
		if s != "" {
			who++
		}
	}
	punish := 0
	for _, b := range []bool{o.ban, o.suspend, o.unban} {
		if b {
			punish++
		}
	}
	switch {
	case who > 1:
		return fmt.Errorf("--userid、--ip、--email 只能選一種")
	case who == 0 && o.keyword == "":
		return fmt.Errorf("要指定 --userid、--ip、--email 或 --keyword")
	case o.days < 0:
		return fmt.Errorf("--days 不能是負的")
	case punish > 1:
		return fmt.Errorf("--ban、--suspend、--unban 只能選一種")
	case (o.ban || o.suspend) && strings.TrimSpace(o.reason) == "":
		return fmt.Errorf("--ban 和 --suspend 要用 --reason 寫理由")
	case o.unban && o.userids == "":
		return fmt.Errorf("--unban 只能用 --userid")
	case (o.remove || o.keyword != "") && len(o.kinds()) == 0:
		return fmt.Errorf("要指定 --posts、--comments、--mails 或 --all")
	case who == 0 && o.days == 0:
		return fmt.Errorf("只有 --keyword 時不能 --days 0 (要找遍全站)")
	case o.board != "" && (o.mails || o.all):
		return fmt.Errorf("--board 只能和 --posts、--comments 一起用")
	}
	return nil
}

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, cbbs.BBSHome(), time.Now())) }

func run(args []string, stdin io.Reader, stdout, stderr io.Writer, home string, now time.Time) int {
	var o options
	fs := flag.NewFlagSet("spam_admin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.userids, "userid", "", "")
	fs.StringVar(&o.ip, "ip", "", "")
	fs.StringVar(&o.email, "email", "", "")
	fs.StringVar(&o.keyword, "keyword", "", "")
	fs.BoolVar(&o.posts, "posts", false, "")
	fs.BoolVar(&o.comments, "comments", false, "")
	fs.BoolVar(&o.mails, "mails", false, "")
	fs.BoolVar(&o.all, "all", false, "")
	fs.BoolVar(&o.remove, "remove", false, "")
	fs.BoolVar(&o.ban, "ban", false, "")
	fs.BoolVar(&o.suspend, "suspend", false, "")
	fs.BoolVar(&o.unban, "unban", false, "")
	fs.BoolVar(&o.kick, "kick", false, "")
	fs.StringVar(&o.reason, "reason", "", "")
	fs.IntVar(&o.days, "days", 7, "")
	fs.StringVar(&o.board, "board", "", "")
	fs.BoolVar(&o.yes, "y", false, "")
	hook := siteterm.OutputHook(false, "")
	encoding := hook.RegisterFlag(fs)
	fs.Usage = func() {
		if tty, err := hook.Open(encoding); err == nil {
			tty.Write(stderr, usageText)
		}
	}
	if err := fs.Parse(args); err == flag.ErrHelp {
		return 0
	} else if err != nil {
		return 2
	}
	tty, err := hook.Open(encoding)
	if err != nil {
		fmt.Fprintf(stderr, "spam_admin: %v\n", err)
		return 2
	}
	stdout, stderr = tty.Writer(stdout), tty.Writer(stderr)
	for _, s := range []*string{&o.keyword, &o.reason} {
		*s = tty.Text([]byte(*s))
	}
	fs.Visit(func(f *flag.Flag) { o.daysSet = o.daysSet || f.Name == "days" })
	if fs.NArg() > 0 {
		err = fmt.Errorf("不認得 %q", fs.Arg(0))
	} else {
		err = o.check()
	}
	if err != nil {
		fmt.Fprintf(stderr, "spam_admin: %v (spam_admin -h 看用法)\n", err)
		return 2
	}

	t := &tool{options: o, home: home, now: now, out: stdout, err: stderr}
	t.confirm = func() bool {
		f, ok := stdin.(*os.File)
		if ok && !term.IsTerminal(int(f.Fd())) {
			fmt.Fprintln(stderr, "spam_admin: 不是終端機，沒有執行 (要直接執行請加 -y)")
			return false
		}
		fmt.Fprint(stdout, "確定嗎? [y/N] ")
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		return strings.EqualFold(strings.TrimSpace(line), "y")
	}
	if err := t.run(); err != nil {
		fmt.Fprintf(stderr, "spam_admin: %v\n", err)
		return 1
	}
	if t.failed {
		return 1
	}
	return 0
}
