// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package app runs mailer.svc with explicit site hooks.
package app

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"bof/lib/svcmain"
	mailboxclient "bof/service/mailbox/client"
	"bof/service/mailer/daemon"
	personclient "bof/service/person/client"
	"bof/siteapi"
)

// Hooks connect mailer.svc to the host site.
type Hooks struct {
	Limits         siteapi.Limits                                 // required
	Hostname       string                                         // required
	DefaultRelay   string                                         // optional; default "localhost:25"
	MailboxEnabled bool                                           // deliver via mailbox.svc
	Text           daemon.Text                                    // required
	MailLog        string                                         // optional; empty disables legacy mailog
	CheckHost      func(bbsHome string) error                     // optional (chdir, AttachSHM)
	BBS            func(bbsHome string, tx daemon.Text) daemon.BBS // optional; nil asks person.svc + mailbox.svc
}

// personBBS implements daemon.BBS via person.svc and mailbox.svc for standalone sites.
type personBBS struct {
	persons *personclient.Client
	mailbox *mailboxclient.Client
}

func (b personBBS) LoadMailUser(userid string) (int, string, bool) {
	id, err := b.persons.ByName(userid)
	if err != nil || id <= 0 {
		return 0, "", false
	}
	p, err := b.persons.Person(id)
	if err != nil || p.Deleted != 0 {
		return 0, "", false
	}
	return int(p.ID), p.Name, false
}

func (personBBS) DeliverHomeMail(string, string, string, string) error {
	return errors.New("no legacy home mail store")
}

func (personBBS) HomeMails(string) ([]daemon.HomeMail, error) {
	return nil, errors.New("no legacy home mail store")
}

func (b personBBS) DeliverMailboxUTF8(userid, owner, title, content string) error {
	_, err := b.mailbox.Create(userid, owner, userid, mailboxclient.Texts{Owner: owner, Title: title}, []byte(content), nil)
	return err
}

func confArg(args []string, def string) string {
	for i, arg := range args {
		name, val, hasVal := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if !strings.HasPrefix(arg, "-") || (name != "conf" && name != "c") {
			continue
		}
		if hasVal {
			return val
		}
		if i+1 < len(args) {
			return args[i+1]
		}
	}
	return def
}

func withConfig(args []string, def string) []string {
	path := confArg(args, def)
	conf, err := daemon.ParseConfig(path)
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "[mailer.svc] Warning: config %s: %v\n", path, err)
		}
		return args
	}
	var res []string
	for _, e := range conf {
		switch {
		case e.Key == "plain" || e.Key == "conf" || e.Key == "c":
		case e.Value == "":
			res = append(res, "-"+e.Key)
		default:
			res = append(res, "-"+e.Key+"="+e.Value)
		}
	}
	return append(res, args...)
}

// Main runs mailer.svc.
func Main(defaultHome string, h Hooks) {
	if h.Limits.ActorNameMaxLength <= 0 || h.Hostname == "" || h.Text == nil {
		fmt.Fprintln(os.Stderr, "[mailer.svc] site limits, hostname, and text codec must be set")
		os.Exit(1)
	}
	siteapi.SiteLimits = h.Limits
	bbsHome := cmp.Or(os.Getenv("BBSHOME"), defaultHome)
	runDir := filepath.Join(bbsHome, "run")

	inSocket := flag.String("in-socket", filepath.Join(runDir, "mailer.svc.in.sock"), "UNIX socket for util/bbsmail")
	outSocket := flag.String("out-socket", filepath.Join(runDir, "mailer.svc.out.sock"), "UNIX socket for mbbsd")
	spoolDir := flag.String("spool", filepath.Join(bbsHome, "out", "mailer.svc"), "Spool of mails to send")
	relay := flag.String("smtp", cmp.Or(h.DefaultRelay, "localhost:25"), "SMTP relay, host[:port]")
	zipLimitMB := flag.Int64("zip-limit", 25, "Largest home backup to mail, in MB")
	zipWorkers := flag.Int("zip-workers", 1, "Homes packed at the same time")
	maxAge := flag.Duration("max-age", 24*time.Hour, "Give up a mail not sent after this long")
	confFile := flag.String("conf", filepath.Join(bbsHome, daemon.ConfigPath),
		"Config file: \"key = value\" for these flags, and \"plain = pattern\" for receivers of plain mails")
	flag.StringVar(confFile, "c", *confFile, "Alias for -conf")
	logPath := flag.String("log", filepath.Join(bbsHome, "log", "mailer.svc.log"), "Path to log file")
	debugMode := flag.Bool("D", false, "Debug mode (log to stdout, do not daemonize)")
	flag.BoolVar(debugMode, "debug", false, "Alias for -D")
	daemonize := flag.Bool("d", true, "Daemonize mode (fork and exit 0 after setup ok)")
	verbose := flag.Bool("v", false, "Verbose")
	if err := flag.CommandLine.Parse(withConfig(os.Args[1:], *confFile)); err != nil {
		os.Exit(2)
	}

	if *debugMode {
		*daemonize = false
	}
	if _, _, err := net.SplitHostPort(*relay); err != nil {
		*relay = net.JoinHostPort(*relay, "25")
	}

	if *daemonize {
		if daemon.IsSocketOccupied(*inSocket) || daemon.IsSocketOccupied(*outSocket) {
			fmt.Fprintf(os.Stderr, "[mailer.svc] Error: another instance is running\n")
			os.Exit(1)
		}
		if err := svcmain.ForkDaemon(svcmain.ForkOptions{}); err != nil {
			fmt.Fprintf(os.Stderr, "[mailer.svc] Failed to daemonize: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("[mailer.svc] Starting PTT BBS Mail Service in background...\n")
		os.Exit(0)
	}

	if !*debugMode {
		if f, err := svcmain.OpenLog(*logPath); err == nil {
			if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
				log.Printf("[mailer.svc] Warning: SetCrashOutput: %v", err)
			}
		}
	}
	log.Printf("[mailer.svc] Starting PTT BBS Mail Service... BBSHOME: %s", bbsHome)

	if h.CheckHost != nil {
		if err := h.CheckHost(bbsHome); err != nil {
			log.Fatalf("[mailer.svc] %v", err)
		}
	}

	var bbs daemon.BBS
	if h.BBS != nil {
		bbs = h.BBS(bbsHome, h.Text)
	} else {
		bbs = personBBS{
			persons: personclient.New(personclient.SocketPath(bbsHome)),
			mailbox: &mailboxclient.Client{Socket: mailboxclient.Socket(bbsHome)},
		}
	}
	srv, err := daemon.NewServer(daemon.Config{
		BBSHome:    bbsHome,
		InSocket:   *inSocket,
		OutSocket:  *outSocket,
		SpoolDir:   *spoolDir,
		Relay:      *relay,
		Hostname:   h.Hostname,
		Text:       h.Text,
		MailLog:    h.MailLog,
		ZipLimit:   *zipLimitMB << 20,
		ZipWorkers: *zipWorkers,
		MaxAge:     *maxAge,
		ConfFile:   *confFile,
		Verbose:    *verbose,
		Mailbox:    h.MailboxEnabled,
	}, bbs)
	if err != nil {
		log.Fatalf("[mailer.svc] %v", err)
	}
	if err := srv.Start(); err != nil {
		log.Fatalf("[mailer.svc] Stopped: %v", err)
	}
	log.Printf("[mailer.svc] Mail Service terminated.")
}
