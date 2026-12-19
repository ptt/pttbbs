// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// person.svc keeps the persons of the BBS (Lemmy's person and local_user)
// in $BBSHOME/db/person.db/, and gives the accounts their person IDs.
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

	"pttbbs/person/daemon"
	"pttbbs/person/jwt"
	"pttbbs/person/legacyslots"
	"pttbbs/person/passwd"
	"pttbbs/person/regmaild"
	"pttbbs/person/store"
	"pttbbs/register/disposable"
	"pttbbs/svcconf"
)

// defaultBBSHome is set by the Makefile (BBSHOME of pttbbs.conf).
var defaultBBSHome = "/home/bbs"

// homeOf is the BBSHOME of -bbshome in args, else $BBSHOME, else as built.
func homeOf(args []string) string {
	for i, a := range args {
		if (a == "-bbshome" || a == "--bbshome") && i+1 < len(args) {
			return args[i+1]
		}
		if k, v, ok := strings.Cut(a, "="); ok && (k == "-bbshome" || k == "--bbshome") {
			return v
		}
	}
	if h := os.Getenv("BBSHOME"); h != "" {
		return h
	}
	return defaultBBSHome
}

func main() {
	conf, confErr := svcconf.Load(homeOf(os.Args[1:]), "person.svc", os.Args[1:], nil)
	flag.String("conf", conf.Path, "config file (default: $BBSHOME/etc/person.svc.conf; none: no file)")
	flag.String("c", conf.Path, "same as -conf")
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	logPath := flag.String("log", "", "log file (default: $BBSHOME/log/person.svc.log)")
	debug := flag.Bool("D", false, "debug: stay in the foreground, log to stdout")
	daemonize := flag.Bool("d", true, "daemonize")
	verbose := flag.Bool("v", false, "log each request")
	keyPath := flag.String("jwt-key", "", "key of the JWTs of logins, made if none (default: $BBSHOME/etc/person.svc.key)")
	issuer := flag.String("jwt-issuer", "", "iss of the JWTs, the site's host name (default: this host's name)")
	regDaily := flag.Int("register-daily-max", 250, "registrations a day (0: no limit)")
	regHourly := flag.Int("register-hourly-max", 60, "registrations an hour (0: no limit)")
	regIP := flag.Int("register-ip-daily-max", 10, "registrations a day from one IP (0: no limit)")
	emailMax := flag.Int("email-max-accounts", 1, "accounts that may verify one email (Reddit: many, Lemmy: 1)")
	shmCapacity := flag.Int("shm-capacity", 0, "accounts the person SHM holds, with room for new ones; more accounts stop person.svc (0: MAX_USERS)")
	inUnreg := flag.Int64("inactive-unreg-days", daemon.DefaultInactivity.UnregDays, "unregistered accounts not used for that long are inactive (0: never)")
	inMin := flag.Int64("inactive-days", daemon.DefaultInactivity.MinDays, "registered accounts not used for that long are inactive, a day more for each 10 login days past 365 (0: never)")
	inMax := flag.Int64("inactive-max-days", daemon.DefaultInactivity.MaxDays, "at most that long for registered accounts")
	inDay := flag.Duration("inactive-day", 24*time.Hour, "the length of a day of -inactive-*days (shorter only for tests)")
	importForce := flag.Bool("import-force", false, "mark .PASSWDS imported even if some accounts could not be, or there is none (they are lost)")
	importPrune := flag.Bool("import-prune", true, "leave out of the import the accounts the old site was about to expire that have no email, and unregistered ones (see UPDATING.md)")
	pruneUnreg := flag.Int("import-prune-unreg-days", 30, "with -import-prune, unregistered accounts kept since their last login")
	flag.CommandLine.Parse(append(conf.Args, os.Args[1:]...))

	if *bbsHome == "" {
		if *bbsHome = os.Getenv("BBSHOME"); *bbsHome == "" {
			*bbsHome = defaultBBSHome
		}
	}
	sock := daemon.SocketPath(*bbsHome)
	if *debug {
		*daemonize = false
	}
	if *daemonize {
		if daemon.IsSocketOccupied(sock) {
			fmt.Fprintf(os.Stderr, "[person.svc] %s is in use by another instance\n", sock)
			os.Exit(1)
		}
		if err := forkDaemon(sock); err != nil {
			fmt.Fprintf(os.Stderr, "[person.svc] daemonize: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if !*debug {
		if *logPath == "" {
			*logPath = filepath.Join(*bbsHome, "log", "person.svc.log")
		}
		os.MkdirAll(filepath.Dir(*logPath), 0755)
		if f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			log.SetOutput(f)
			defer f.Close()
		}
	}

	// libcmbbs takes paths (homes, logins.bad) from BBSHOME.
	if err := os.Chdir(*bbsHome); err != nil {
		log.Fatalf("[person.svc] %v", err)
	}
	if *keyPath == "" {
		*keyPath = filepath.Join(*bbsHome, "etc", "person.svc.key")
	}
	key, err := jwt.LoadKey(*keyPath)
	if err != nil {
		log.Fatalf("[person.svc] %v", err)
	}
	if *issuer == "" {
		*issuer, _ = os.Hostname()
	}
	pw, err := passwd.Open()
	if err != nil {
		log.Fatalf("[person.svc] %v", err)
	}
	st, err := store.Open(store.Dir(*bbsHome))
	if err != nil {
		log.Fatalf("[person.svc] open %s: %v", store.Dir(*bbsHome), err)
	}
	st.EmailMaxAccounts = *emailMax
	pw.SetLocal(passwd.StoreLocal(st))
	sess, err := store.OpenSessions(store.Dir(*bbsHome))
	if err != nil {
		log.Fatalf("[person.svc] open sessions: %v", err)
	}
	defer sess.Close()
	srv := daemon.NewServer(st, sess, pw, passwd.RecordSize, func(rec []byte) daemon.Fields {
		f := passwd.Parse(rec)
		return daemon.Fields{UserID: f.UserID, Firstlogin: f.Firstlogin, PersonID: f.PersonID,
			Userlevel: f.Userlevel, Role: f.Role, TwoFA: f.TwoFA, PasswordFP: f.PasswordFP, LastHost: f.LastHost,
			Money: f.Money, Counters: f.Counters, Registration: f.Registration,
			Settings: f.Settings, Extra: f.Extra}
	})
	srv.Verbose = *verbose || *debug
	srv.ShmCapacity = *shmCapacity
	srv.LegacySlots = legacyslots.Path(*bbsHome)
	srv.ImportForce = *importForce
	srv.Disposable = (&disposable.Watcher{Path: disposable.Path(*bbsHome)}).Has
	srv.Inactivity = daemon.DefaultInactivity
	srv.Inactivity.UnregDays, srv.Inactivity.MinDays, srv.Inactivity.MaxDays = *inUnreg, *inMin, max(*inMax, *inMin)
	srv.Inactivity.Day = *inDay
	if done, err := st.Imported(); err != nil {
		log.Fatalf("[person.svc] %v", err)
	} else if !done && *importPrune {
		if srv.Prune, err = loadPrune(*bbsHome, int64(*pruneUnreg)); err != nil {
			log.Fatalf("[person.svc] import .PASSWDS: %v", err)
		}
	}
	// The first start imports the accounts of .PASSWDS, before serving.
	if err := srv.Import(); err != nil {
		log.Fatalf("[person.svc] import .PASSWDS: %v", err)
	}
	if err := srv.BackfillEmails(); err != nil {
		log.Fatalf("[person.svc] emails of the accounts: %v", err)
	}
	if err := srv.IndexSkeletons(); err != nil {
		log.Fatalf("[person.svc] look-alike names: %v", err)
	}
	srv.WatchAuthority(2 * time.Second)
	srv.JWTKey, srv.Issuer, srv.TOTPPerms = key, *issuer, passwd.TOTPPerms
	srv.RegisterDailyMax, srv.RegisterHourlyMax, srv.RegisterIPDailyMax = *regDaily, *regHourly, *regIP
	if err := srv.Listen(sock); err != nil {
		st.Close()
		log.Fatalf("[person.svc] %v", err)
	}
	if confErr != nil {
		log.Printf("[person.svc] config %s: %v", conf.Path, confErr)
	} else if conf.Loaded {
		log.Printf("[person.svc] config %s", conf.Path)
	}
	log.Printf("[person.svc] listening on %s, database %s", sock, store.Dir(*bbsHome))

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		log.Printf("[person.svc] shutting down")
		srv.Stop()
	}()
	go func() {
		for {
			// Registrations are kept a week, for the limits.
			if err := st.PruneRegistrations(time.Now().Add(-7 * 24 * time.Hour).Unix()); err != nil {
				log.Printf("[person.svc] prune registrations: %v", err)
			}
			if n, err := srv.ExpireLogins(); err != nil {
				log.Printf("[person.svc] expire logins: %v", err)
			} else if n > 0 {
				log.Printf("[person.svc] expired %d logins", n)
			}
			time.Sleep(24 * time.Hour)
		}
	}()
	srv.Serve()
	st.Close()
}

// forkDaemon returns once the child listens on sock, so that the services
// started after it (shmctl init) find it; the first start imports
// .PASSWDS before listening, which takes minutes.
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
	start := time.Now()
	told := false
	for {
		select {
		case err := <-exited:
			return fmt.Errorf("exited before listening (%v); see the log", err)
		case <-time.After(100 * time.Millisecond):
		}
		if daemon.IsSocketOccupied(sock) {
			return nil
		}
		if !told && time.Since(start) > 10*time.Second {
			fmt.Fprintf(os.Stderr, "[person.svc] not listening yet (importing .PASSWDS?); waiting, see the log\n")
			told = true
		}
	}
}

// loadPrune gets what Prune needs: the waiting registration forms, and
// the emails regmaild had (if its file is there).
func loadPrune(bbsHome string, unregDays int64) (*daemon.Prune, error) {
	p := &daemon.Prune{Now: time.Now().Unix(), UnregDays: unregDays}
	var err error
	if p.Pending, err = daemon.ReadPending(filepath.Join(bbsHome, "reg.wait")); err != nil {
		return nil, err
	}
	path := regmaild.Path(bbsHome)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return p, nil
	}
	db, err := regmaild.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer db.Close()
	names, gens := map[string]bool{}, map[string]bool{}
	if err := db.Emails(func(u, e string) error {
		if daemon.HasEmail(e) {
			names[strings.ToLower(u)] = true
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := db.Verifications(func(u string, gen, method, _ int64, k string) error {
		if method == regmaild.MethodEmail && daemon.HasEmail(k) {
			gens[fmt.Sprintf("%s %d", strings.ToLower(u), gen)] = true
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	p.OldEmail = func(u string, fl uint32) bool {
		u = strings.ToLower(u)
		return names[u] || gens[fmt.Sprintf("%s %d", u, fl)]
	}
	log.Printf("[person.svc] IMPORT: leaving out accounts; %s has %d emails, %d verifications by email; %d forms waiting",
		path, len(names), len(gens), len(p.Pending))
	return p, nil
}
