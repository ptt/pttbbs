// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// register.svc sends and checks the codes of registering and getting an
// account back (see daemon), for every client of the BBS.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"bof-site/cbbs"
	"bof/service/register/daemon"
	"bof/service/register/disposable"
	"bof/service/register/emaillist"
	"bof/lib/svcconf"
)

func homeOf(args []string) string {
	for i, a := range args {
		if (a == "-bbshome" || a == "--bbshome") && i+1 < len(args) {
			return args[i+1]
		}
		if k, v, ok := strings.Cut(a, "="); ok && (k == "-bbshome" || k == "--bbshome") {
			return v
		}
	}
	return bbs.BBSHome()
}

func main() {
	conf, confErr := svcconf.Load(homeOf(os.Args[1:]), "register.svc", os.Args[1:], nil)
	flag.String("conf", conf.Path, "config file (default: $BBSHOME/etc/register.svc.conf; none: no file)")
	flag.String("c", conf.Path, "same as -conf")
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	logPath := flag.String("log", "", "log file (default: $BBSHOME/log/register.svc.log)")
	debug := flag.Bool("D", false, "debug: stay in the foreground, log to stdout")
	daemonize := flag.Bool("d", true, "daemonize")
	verbose := flag.Bool("v", false, "log each request")
	mailer := flag.String("mailer", "", "socket of mailer.svc (default: $BBSHOME/run/mailer.svc.out.sock)")
	person := flag.String("person", "", "socket of person.svc (default: $BBSHOME/run/person.svc.sock)")
	codeTTL := flag.Duration("code-ttl", time.Hour, "how long a code is good")
	sends := flag.Int("sends", 5, "mails at most for one code")
	tries := flag.Int("tries", 10, "wrong codes at most for one code")
	emailHourly := flag.Int("email-hourly-max", 6, "mails an hour to one email (0: no limit)")
	ipHourly := flag.Int("ip-hourly-max", 30, "mails an hour asked from one IP (0: no limit)")
	requireMX := flag.Bool("require-mx", true, "mail no code to an email whose domain has no MX record")
	dnsAddr := flag.String("dns", "", "host:port of the DNS server for require-mx (default: the system's)")
	smsAddr := flag.String("sms-insert-addr", "", "host:port of the SMS service (SMS_INSERT_SERVER_ADDR); none: no SMS")
	smsHost := flag.String("sms-insert-host", "", "Host header for the SMS service (default: sms-insert-addr)")
	smsURI := flag.String("sms-insert-uri", "/sms/insert", "path of the SMS service")
	smsSecret := flag.String("sms-insert-secret", "", "secret for the SMS service")
	smsTTL := flag.Duration("sms-code-ttl", 15*time.Minute, "how long an SMS code is good")
	smsCooldown := flag.Duration("sms-cooldown", 3*24*time.Hour, "one SMS try per account each")
	flag.CommandLine.Parse(append(conf.Args, os.Args[1:]...))

	if *bbsHome == "" {
		*bbsHome = bbs.BBSHome()
	}
	sock := daemon.SocketPath(*bbsHome)
	if *debug {
		*daemonize = false
	}
	if *daemonize {
		if daemon.IsSocketOccupied(sock) {
			fmt.Fprintf(os.Stderr, "[register.svc] %s is in use by another instance\n", sock)
			os.Exit(1)
		}
		if err := forkDaemon(sock); err != nil {
			fmt.Fprintf(os.Stderr, "[register.svc] daemonize: %v\n", err)
			os.Exit(2)
		}
		os.Exit(0)
	}
	if !*debug {
		if *logPath == "" {
			*logPath = filepath.Join(*bbsHome, "log", "register.svc.log")
		}
		os.MkdirAll(filepath.Dir(*logPath), 0755)
		if f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			log.SetOutput(f)
			defer f.Close()
		}
	}
	if *mailer == "" {
		*mailer = daemon.MailerSocket(*bbsHome)
	}
	if *person == "" {
		*person = filepath.Join(*bbsHome, "run", "person.svc.sock")
	}
	srv := daemon.NewServer(daemon.MailerSVC(*bbsHome, *mailer, bbs.BBSEName()))
	srv.Accounts = daemon.PersonAccounts(*person)
	srv.Disposable = (&disposable.Watcher{Path: disposable.Path(*bbsHome)}).Has
	for _, p := range []string{emaillist.ContactPath(*bbsHome), emaillist.AutoApprovePath(*bbsHome)} {
		if _, err := os.Stat(p); err != nil {
			log.Printf("[register.svc] no %s: every contact email, no auto-approval", p)
		}
	}
	srv.Lists = emaillist.NewPolicy(*bbsHome).Check
	if *requireMX {
		srv.MX = (&daemon.MXChecker{Lookup: daemon.NewResolverLookup(*dnsAddr)}).HasMX
	}
	if *smsAddr != "" {
		if *smsHost == "" {
			*smsHost = *smsAddr
		}
		srv.SMS = daemon.SMS{Dir: filepath.Join(*bbsHome, "db", "register.db", "sms"),
			CodeTTL: *smsTTL, Cooldown: *smsCooldown,
			Insert: daemon.SMSInsert(*smsAddr, *smsHost, *smsURI, *smsSecret),
			Used:   daemon.PersonPhoneUsed(*person), Record: daemon.PersonRecordPhone(*person)}
	}
	srv.CodeTTL, srv.Sends, srv.Tries = *codeTTL, *sends, *tries
	srv.EmailHourly, srv.IPHourly, srv.Verbose = *emailHourly, *ipHourly, *verbose || *debug
	if err := srv.Listen(sock); err != nil {
		log.Fatalf("[register.svc] %v", err)
	}
	if confErr != nil {
		log.Printf("[register.svc] config %s: %v", conf.Path, confErr)
	} else if conf.Loaded {
		log.Printf("[register.svc] config %s", conf.Path)
	}
	log.Printf("[register.svc] listening on %s", sock)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		log.Printf("[register.svc] shutting down")
		srv.Stop()
	}()
	srv.Serve()
}

// forkDaemon returns once the child listens on sock.
func forkDaemon(sock string) error {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	var args []string
	for _, a := range os.Args[1:] {
		if a == "-d" || strings.HasPrefix(a, "-d=") || a == "--d" || strings.HasPrefix(a, "--d=") {
			continue
		}
		args = append(args, a)
	}
	cmd := exec.Command(exe, append(args, "-d=false")...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-exited:
			return fmt.Errorf("exited before listening (%v); see the log", err)
		case <-time.After(100 * time.Millisecond):
		}
		if daemon.IsSocketOccupied(sock) {
			return nil
		}
	}
	return fmt.Errorf("not listening after 10s; see the log")
}
