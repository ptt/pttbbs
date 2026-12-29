// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package ctl implements mailer.ctl with optional terminal encoding hooks.
package ctl

import (
	"bufio"
	"bytes"
	"cmp"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bof/lib/svcctl"
	"bof/service/mailer/daemon"
)

// Hooks add site terminal encoding and content recoding to mailer.ctl.
type Hooks struct {
	Output        *svcctl.OutputHook
	RecodeContent func(enc string, raw []byte) []byte
}

func printUsage(h Hooks) {
	flags := ""
	if h.Output != nil {
		flags = h.Output.UsageFlags
	}
	fmt.Fprintf(os.Stderr, `usage: mailer.ctl [-bbshome dir]`+flags+` <command> [args]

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
	if err != nil && line == "" {
		return err
	}
	if line = strings.TrimSpace(line); line != "OK" {
		return fmt.Errorf("%s", line)
	}
	return nil
}

func readInput(args []string) ([]byte, error) {
	if len(args) == 0 || args[0] == "-" {
		return io.ReadAll(io.LimitReader(os.Stdin, daemon.MaxMailSize+1))
	}
	return os.ReadFile(args[0])
}

func headerSafe(s string) bool { return !strings.ContainsAny(s, "\r\n") }

// Main runs mailer.ctl.
func Main(defaultHome string, h Hooks) {
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	encoding := h.Output.RegisterFlag(flag.CommandLine)
	flag.Usage = func() { printUsage(h) }
	flag.Parse()
	if *bbsHome != "" {
		os.Setenv("BBSHOME", *bbsHome)
	}
	home := cmp.Or(os.Getenv("BBSHOME"), defaultHome)
	args := flag.Args()
	if len(args) == 0 {
		printUsage(h)
	}
	outEnc, err := h.Output.Open(encoding)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mailer.ctl: %v\n", err)
		os.Exit(2)
	}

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
		fs.Usage = func() { printUsage(h) }
		fs.Parse(args[1:])
		rest := fs.Args()
		if *subject == "" || len(rest) < 1 || len(rest) > 2 ||
			!headerSafe(*subject) || !headerSafe(*from) || !headerSafe(rest[0]) {
			printUsage(h)
		}
		var content []byte
		if content, err = readInput(rest[1:]); err != nil {
			break
		}
		if h.RecodeContent != nil {
			enc := "auto"
			if encoding != nil {
				enc = *encoding
			}
			content = h.RecodeContent(enc, content)
		}
		if len(content) > daemon.MaxMailSize {
			err = fmt.Errorf("larger than %d bytes", daemon.MaxMailSize)
			break
		}
		var hdr strings.Builder
		fmt.Fprintf(&hdr, "SEND\nRcpt: %s\nFrom: %s\nSubject: %s\nLength: %d\n",
			rest[0], *from, outEnc.Text([]byte(*subject)), len(content))
		if *text {
			hdr.WriteString("Format: text\n")
		}
		hdr.WriteString("\n")
		if err = call(outSock, hdr.String(), bytes.NewReader(content)); err == nil {
			fmt.Println("OK, queued")
		}
	case args[0] == "deliver" && (len(args) == 2 || len(args) == 3):
		if !headerSafe(args[1]) || strings.Contains(args[1], " ") {
			printUsage(h)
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
			printUsage(h)
		}
		if err = call(outSock, "ZIPHOME\nUser: "+args[1]+"\nRcpt: "+args[2]+"\n\n", nil); err == nil {
			fmt.Println("OK, queued")
		}
	default:
		printUsage(h)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "mailer.ctl: %v\n", err)
		os.Exit(1)
	}
}
