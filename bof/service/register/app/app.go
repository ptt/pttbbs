// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package app runs register.svc with explicit site hooks.
package app

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"bof/lib/svcmain"
	"bof/service/register/daemon"
	"bof/service/register/disposable"
	"bof/service/register/emaillist"
)

// Hooks connect register.svc to the host site.
type Hooks struct {
	SiteName string                                           // required; ASCII site name in mail subjects
	MailText func(bbsHome string) func(purpose string) []byte // optional; nil uses built-in fallback
}

// Main runs register.svc.
func Main(defaultHome string, h Hooks) {
	if h.SiteName == "" {
		fmt.Fprintln(os.Stderr, "[register.svc] site name not set")
		os.Exit(1)
	}
	app := svcmain.New("register.svc", svcmain.Options{
		HomeFlag:    "bbshome",
		HomeEnv:     "BBSHOME",
		DefaultHome: defaultHome,
		HomeLabel:   "$BBSHOME",
	})
	mailer := flag.String("mailer", "", "socket of mailer.svc (default: $BBSHOME/run/mailer.svc.out.sock)")
	person := flag.String("person", "", "socket of person.svc (default: $BBSHOME/run/person.svc.sock)")
	methods := flag.String("methods", "", "how accounts may be accepted, in the order offered: manual, email, sms (none: closed)")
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
	smsURL := flag.String("sms-url", "", "page where people get their code, shown with ?id=<session> (none: the SMS service sends it to them)")
	smsTTL := flag.Duration("sms-code-ttl", 15*time.Minute, "how long an SMS code is good")
	smsCooldown := flag.Duration("sms-cooldown", 3*24*time.Hour, "one SMS try per account each")
	app.Parse(nil)
	open, err := daemon.ParseMethods(*methods)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[register.svc] methods: %v\n", err)
		os.Exit(1)
	}

	bbsHome := app.Home
	sock := daemon.SocketPath(bbsHome)
	app.DaemonizeIfNeeded(sock, svcmain.ForkOptions{
		WaitSocket:  sock,
		WaitTimeout: 10 * time.Second,
	}, 2)
	if f := app.SetupLog(); f != nil {
		defer f.Close()
	}
	if *mailer == "" {
		*mailer = daemon.MailerSocket(bbsHome)
	}
	if *person == "" {
		*person = filepath.Join(bbsHome, "run", "person.svc.sock")
	}
	textFn := func(string) []byte { return nil }
	if h.MailText != nil {
		textFn = h.MailText(bbsHome)
	}
	texts := daemon.Texts(textFn)
	srv := daemon.NewServer(daemon.MailerSVC(texts, *mailer, h.SiteName))
	srv.CheckText = func(purpose string) error {
		_, err := texts(purpose)
		return err
	}
	srv.CheckTexts()
	srv.Accounts = daemon.PersonAccounts(*person)
	srv.Disposable = (&disposable.Watcher{Path: disposable.Path(bbsHome)}).Has
	for _, p := range []string{emaillist.ContactPath(bbsHome), emaillist.AutoApprovePath(bbsHome)} {
		if _, err := os.Stat(p); err != nil {
			log.Printf("[register.svc] no %s: every contact email, no auto-approval", p)
		}
	}
	srv.Lists = emaillist.NewPolicy(bbsHome).Check
	if *requireMX {
		srv.MX = (&daemon.MXChecker{Lookup: daemon.NewResolverLookup(*dnsAddr)}).HasMX
	}
	srv.SMS = daemon.SMS{URL: *smsURL, Dir: filepath.Join(bbsHome, "db", "register.db", "sms"),
		CodeTTL: *smsTTL, Cooldown: *smsCooldown,
		Terms: func() bool {
			b, _ := os.ReadFile(filepath.Join(bbsHome, "etc", "reg.sms.notes"))
			return len(bytes.TrimSpace(b)) > 0
		},
		Used: daemon.PersonPhoneUsed(*person), Record: daemon.PersonRecordPhone(*person)}
	if *smsAddr != "" {
		if *smsHost == "" {
			*smsHost = *smsAddr
		}
		srv.SMS.Insert = daemon.SMSInsert(*smsAddr, *smsHost, *smsURI, *smsSecret)
	}
	srv.Methods = open
	if len(open) == 0 {
		log.Printf("[register.svc] no methods set: no account can be accepted (etc/reg.methods is not read any more)")
	}
	if slices.Contains(open, "sms") && !slices.Contains(srv.OpenMethods(false), "sms") {
		log.Printf("[register.svc] sms is not open: it needs sms-insert-addr and etc/reg.sms.notes")
	}
	srv.CodeTTL, srv.Sends, srv.Tries = *codeTTL, *sends, *tries
	srv.EmailHourly, srv.IPHourly, srv.Verbose = *emailHourly, *ipHourly, app.Verbose
	if err := srv.Listen(sock); err != nil {
		log.Fatalf("[register.svc] %v", err)
	}
	app.LogConfig()
	log.Printf("[register.svc] listening on %s", sock)
	svcmain.OnSignal(func(os.Signal) {
		log.Printf("[register.svc] shutting down")
		srv.Stop()
	})
	srv.Serve()
}
