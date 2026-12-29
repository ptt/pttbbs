// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// mailer.ctl talks to mailer.svc: restart, stop, ping, and mails sent or
// delivered by hand (to test the relay, the MTA side, or to send a note).
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bof-site/big5uao"
	"bof-site/cbbs"
	"bof-site/term"
	"bof/lib/svcctl"
	"bof/service/mailer/daemon"
)

func usage() {
	fmt.Fprintf(os.Stderr, `usage: mailer.ctl [-bbshome dir] [-encoding auto|utf-8|big5|raw] <command> [args]

commands:
  ping                 checks that mailer.svc answers on both sockets
  `+svcctl.Usage+`
  `+svcctl.StopUsage+`
  send [-from F] [-text] -subject S <rcpt> [file]
                       sends a mail to the Internet, as mbbsd does (from a
                       BBS user id or an address of the site; default
                       SYSOP); the content is a BBS article, or plain text
                       with -text
  deliver <user> [file]
                       delivers a mail (RFC 822, as an MTA gives it) to a
                       BBS user, as util/bbsmail does
  ziphome <user> <rcpt>
                       packs the home of user and mails it to rcpt

The content is read from file, or stdin when there is none or it is "-".
The subject and content are taken in the terminal encoding.
`)
	os.Exit(2)
}

// call sends req and returns the reply line (OK, or an error).
func call(sock, req string, body io.Reader) error {
	c, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(60 * time.Second))
	if _, err := io.WriteString(c, req); err != nil {
		return err
	}
	if body != nil {
		if _, err := io.Copy(c, body); err != nil {
			return err
		}
	}
	c.(*net.UnixConn).CloseWrite()
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return err
	}
	if line = strings.TrimSpace(line); line != "OK" {
		return fmt.Errorf("%s", line)
	}
	return nil
}

// recode converts text from the terminal to the encoding mailer.svc takes.
func recode(b []byte, fromBig5, toBig5 bool) []byte {
	switch {
	case fromBig5 == toBig5:
		return b
	case fromBig5:
		return []byte(big5uao.DecodeSGR66(b))
	default:
		return big5uao.Encode(string(b))
	}
}

func readInput(args []string) ([]byte, error) {
	if len(args) == 0 || args[0] == "-" {
		return io.ReadAll(io.LimitReader(os.Stdin, daemon.MaxMailSize+1))
	}
	return os.ReadFile(args[0])
}

func headerSafe(s string) bool { return !strings.ContainsAny(s, "\r\n") }

func main() {
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	encoding := flag.String("encoding", "auto", term.EncodingUsage)
	flag.Usage = usage
	flag.Parse()
	if *bbsHome != "" {
		// mailer.svc (also when restarted) takes BBSHOME from there.
		os.Setenv("BBSHOME", *bbsHome)
	}
	home := cbbs.BBSHome()
	args := flag.Args()
	if len(args) == 0 {
		usage()
	}
	mbBig5, storageBig5 := cbbs.MBIsBig5(), cbbs.StorageIsBig5()
	titleBig5, err := term.TermIsBig5(*encoding, mbBig5)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mailer.ctl: %v\n", err)
		os.Exit(2)
	}
	textBig5, _ := term.TermIsBig5(*encoding, storageBig5)

	runDir := filepath.Join(home, "run")
	inSock := filepath.Join(runDir, "mailer.svc.in.sock")
	outSock := filepath.Join(runDir, "mailer.svc.out.sock")
	opts := svcctl.Options{
		Name:   "mailer.svc",
		Socket: outSock,
		Ping:   func(sock string) error { return call(sock, "PING\n", nil) },
	}

	switch {
	case args[0] == "restart":
		os.Exit(svcctl.Main(opts, args[1:]))
	case args[0] == "stop":
		os.Exit(svcctl.StopMain(opts, args[1:]))
	case args[0] == "ping" && len(args) == 1:
		if err = call(inSock, "PING\n", nil); err == nil {
			err = call(outSock, "PING\n", nil)
		}
		if err == nil {
			fmt.Println("OK")
		}
	case args[0] == "send":
		fs := flag.NewFlagSet("send", flag.ExitOnError)
		from := fs.String("from", "SYSOP", "BBS user id, or an address of the site")
		subject := fs.String("subject", "", "subject (required)")
		text := fs.Bool("text", false, "plain text rather than a BBS article")
		fs.Usage = usage
		fs.Parse(args[1:])
		rest := fs.Args()
		if *subject == "" || len(rest) < 1 || len(rest) > 2 ||
			!headerSafe(*subject) || !headerSafe(*from) || !headerSafe(rest[0]) {
			usage()
		}
		var content []byte
		if content, err = readInput(rest[1:]); err != nil {
			break
		}
		content = recode(content, textBig5, storageBig5)
		if len(content) > daemon.MaxMailSize {
			err = fmt.Errorf("larger than %d bytes", daemon.MaxMailSize)
			break
		}
		var h strings.Builder
		fmt.Fprintf(&h, "SEND\nRcpt: %s\nFrom: %s\nSubject: %s\nLength: %d\n",
			rest[0], *from, recode([]byte(*subject), titleBig5, false), len(content))
		if *text {
			h.WriteString("Format: text\n")
		}
		h.WriteString("\n")
		if err = call(outSock, h.String(), bytes.NewReader(content)); err == nil {
			fmt.Println("OK, queued")
		}
	case args[0] == "deliver" && (len(args) == 2 || len(args) == 3):
		if !headerSafe(args[1]) || strings.Contains(args[1], " ") {
			usage()
		}
		var raw []byte
		if raw, err = readInput(args[2:]); err == nil {
			err = call(inSock, "DELIVER "+args[1]+"\n", bytes.NewReader(raw))
		}
		if err == nil {
			fmt.Println("OK")
		}
	case args[0] == "ziphome" && len(args) == 3:
		if !headerSafe(args[1]) || !headerSafe(args[2]) {
			usage()
		}
		if err = call(outSock, "ZIPHOME\nUser: "+args[1]+"\nRcpt: "+args[2]+"\n\n", nil); err == nil {
			fmt.Println("OK, queued")
		}
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "mailer.ctl: %v\n", err)
		os.Exit(1)
	}
}
