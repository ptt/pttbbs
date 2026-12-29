// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// person.svc keeps the persons of the BBS (Lemmy's person and local_user)
// in $BBSHOME/db/person.db/, and gives the accounts their person IDs.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bof-site/fhdr"
	"bof-site/service/person/legacyslots"
	"bof-site/service/person/passwd"
	"bof-site/service/person/regmaild"
	"bof/lib/svcmain"
	"bof/service/person/daemon"
	"bof/service/person/jwt"
	"bof/service/person/store"
	"bof/service/register/disposable"
	"bof/siteapi"
)

// defaultBBSHome is set by the Makefile (BBSHOME of pttbbs.conf).
var defaultBBSHome = "/home/bbs"

func main() {
	siteapi.Legacy = fhdr.NewLegacy()
	app := svcmain.New("person.svc", svcmain.Options{
		HomeFlag:    "bbshome",
		HomeEnv:     "BBSHOME",
		DefaultHome: defaultBBSHome,
		HomeLabel:   "$BBSHOME",
	})
	devSite := flag.Bool("dev-site", false, "dev site: skip 2FA checks and staff 2FA requirement on login")
	requireStaff2FA := flag.Bool("require-staff-2fa", false, "require site staff to have 2FA enabled for web login")
	cacheMB := flag.Int("cache-mb", store.DefaultCacheMB, "Pebble block cache for core/, in MB")
	pprofAddr := flag.String("pprof-addr", "", "HTTP pprof address (e.g. 127.0.0.1:6062), off if empty")
	keyPath := flag.String("jwt-key", "", "key of the JWTs of logins, made if none (default: $BBSHOME/etc/person.svc.key)")
	issuer := flag.String("jwt-issuer", "", "iss of the JWTs, the site's host name (default: this host's name)")
	regDaily := flag.Int("register-daily-max", 250, "registrations a day (0: no limit)")
	regHourly := flag.Int("register-hourly-max", 60, "registrations an hour (0: no limit)")
	regIP := flag.Int("register-ip-daily-max", 10, "registrations a day from one IP (0: no limit)")
	emailMax := flag.Int("email-max-accounts", 1, "accounts that may verify one email (Reddit: many, Lemmy: 1)")
	shmCapacity := flag.Int("shm-capacity", 0, "accounts the person SHM holds, with room for new ones; more accounts stop person.svc (0: MAX_USERS)")
	inUnreg := flag.Int64("inactive-unreg-days", daemon.DefaultInactivity.UnregDays, "accounts never approved (no PERM_ACCEPTED ever) not used for that long are inactive (0: never)")
	inMin := flag.Int64("inactive-days", daemon.DefaultInactivity.MinDays, "registered accounts not used for that long are inactive, a day more for each 10 login days past 365 (0: never)")
	inMax := flag.Int64("inactive-max-days", daemon.DefaultInactivity.MaxDays, "at most that long for registered accounts")
	inDay := flag.Duration("inactive-day", 24*time.Hour, "the length of a day of -inactive-*days (shorter only for tests)")
	importForce := flag.Bool("import-force", false, "mark .PASSWDS imported even if some accounts could not be, or there is none (they are lost)")
	importPrune := flag.Bool("import-prune", true, "leave out of the import the accounts the old site was about to expire that have no email, and unregistered ones (see UPDATING.md)")
	pruneUnreg := flag.Int("import-prune-unreg-days", 30, "with -import-prune, accounts never registered kept since their last login")
	regLog := flag.String("import-register-log", "", "the log of registration forms reviewed (FN_REGISTER_LOG; default: $BBSHOME/register.log), telling the accounts imported that registered once")
	app.Parse(nil)

	bbsHome := app.Home
	sock := daemon.SocketPath(bbsHome)
	// Return once the child listens on sock, so services started after it
	// (shmctl init) find it; the first start imports .PASSWDS before listening.
	app.DaemonizeIfNeeded(sock, svcmain.ForkOptions{
		WaitSocket: sock,
		SlowAfter:  10 * time.Second,
		OnSlow: func() {
			fmt.Fprintf(os.Stderr, "[person.svc] not listening yet (importing .PASSWDS or building person SHM?); waiting, see the log\n")
		},
	}, 1)
	if f := app.SetupLog(); f != nil {
		defer f.Close()
	}

	// libcmbbs takes paths (homes, logins.bad) from BBSHOME.
	if err := os.Chdir(bbsHome); err != nil {
		log.Fatalf("[person.svc] %v", err)
	}
	if *keyPath == "" {
		*keyPath = filepath.Join(bbsHome, "etc", "person.svc.key")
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
	st, err := store.OpenWith(store.Dir(bbsHome), store.Options{CacheMB: *cacheMB})
	if err != nil {
		log.Fatalf("[person.svc] open %s: %v", store.Dir(bbsHome), err)
	}
	st.EmailMaxAccounts = *emailMax
	pw.SetLocal(passwd.StoreLocal(st))
	sess, err := store.OpenSessions(store.Dir(bbsHome))
	if err != nil {
		log.Fatalf("[person.svc] open sessions: %v", err)
	}
	defer sess.Close()
	srv := daemon.NewServer(st, sess, pw, func(rec []byte) daemon.Fields {
		f := passwd.Parse(rec)
		return daemon.Fields{UserID: f.UserID, Firstlogin: f.Firstlogin, PersonID: f.PersonID,
			Userlevel: f.Userlevel, Role: f.Role, TwoFA: f.TwoFA, PasswordFP: f.PasswordFP, LastHost: f.LastHost,
			Money: f.Money, Counters: f.Counters, Registration: f.Registration,
			Settings: f.Settings, Extra: f.Extra}
	})
	srv.Verbose = app.Verbose
	srv.BBSHome = bbsHome
	srv.MatchID = passwd.MatchID
	srv.StatsLog = filepath.Join(bbsHome, "log", "person.stats.jsonl")
	srv.ShmCapacity = *shmCapacity
	srv.LegacySlots, srv.WriteSlots = legacyslots.Path(bbsHome), legacyslots.WriteAll
	srv.ImportForce = *importForce
	srv.Disposable = (&disposable.Watcher{Path: disposable.Path(bbsHome)}).Has
	srv.Inactivity = daemon.DefaultInactivity
	srv.Inactivity.UnregDays, srv.Inactivity.MinDays, srv.Inactivity.MaxDays = *inUnreg, *inMin, max(*inMax, *inMin)
	srv.Inactivity.Day = *inDay
	if done, err := st.Imported(); err != nil {
		log.Fatalf("[person.svc] %v", err)
	} else if !done {
		var prune *daemon.Prune
		if prune, srv.Evidence, err = loadImport(bbsHome, int64(*pruneUnreg), *regLog); err != nil {
			log.Fatalf("[person.svc] import .PASSWDS: %v", err)
		}
		if *importPrune {
			srv.Prune = prune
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
	srv.StartShm()
	srv.JWTKey, srv.Issuer = key, *issuer
	if *requireStaff2FA {
		srv.TOTPPerms = passwd.TOTPPerms
	} else {
		log.Printf("[person.svc] require-staff-2fa=false; staff without 2FA may log in on web")
	}
	srv.DevSite = *devSite
	if srv.DevSite {
		log.Printf("[person.svc] WARNING: -dev-site enabled; skipping 2FA checks on login")
	}
	srv.RegisterDailyMax, srv.RegisterHourlyMax, srv.RegisterIPDailyMax = *regDaily, *regHourly, *regIP
	if err := srv.Listen(sock); err != nil {
		st.Close()
		log.Fatalf("[person.svc] %v", err)
	}
	app.LogConfig()
	log.Printf("[person.svc] listening on %s, database %s", sock, store.Dir(bbsHome))
	if *pprofAddr != "" {
		go func() {
			log.Printf("[person.svc] pprof on http://%s/debug/pprof/", *pprofAddr)
			if err := http.ListenAndServe(*pprofAddr, nil); err != nil {
				log.Printf("[person.svc] pprof: %v", err)
			}
		}()
	}

	svcmain.OnSignal(func(os.Signal) {
		log.Printf("[person.svc] shutting down")
		srv.Stop()
	})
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

// loadImport gets what the first import needs from the old site: the
// waiting registration forms, the emails regmaild had, and who ever
// registered (regmaild's verifications, the forms approved in regLog).
func loadImport(bbsHome string, unregDays int64, regLog string) (*daemon.Prune, *daemon.Evidence, error) {
	p := &daemon.Prune{Now: time.Now().Unix(), UnregDays: unregDays}
	var err error
	if p.Pending, err = daemon.ReadPending(filepath.Join(bbsHome, "reg.wait")); err != nil {
		return nil, nil, err
	}
	key := func(u string, gen int64) string { return fmt.Sprintf("%s %d", strings.ToLower(u), gen) }
	names, gens, verified := map[string]bool{}, map[string]bool{}, map[string]bool{}
	path := regmaild.Path(bbsHome)
	if _, err := os.Stat(path); err == nil {
		db, err := regmaild.Open(path)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		defer db.Close()
		if err := db.Emails(func(u, e string) error {
			if daemon.HasEmail(e) {
				names[strings.ToLower(u)] = true
			}
			return nil
		}); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		if err := db.Verifications(func(u string, gen, method, _ int64, k string) error {
			verified[key(u, gen)] = true
			if method == regmaild.MethodEmail && daemon.HasEmail(k) {
				gens[key(u, gen)] = true
			}
			return nil
		}); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if regLog == "" {
		regLog = filepath.Join(bbsHome, "register.log")
	}
	approved, err := daemon.ReadApprovals(regLog)
	if err != nil {
		return nil, nil, err
	}
	p.OldEmail = func(u string, fl uint32) bool {
		return names[strings.ToLower(u)] || gens[key(u, int64(fl))]
	}
	ev := &daemon.Evidence{Extra: func(u string, fl uint32) string {
		switch {
		case verified[key(u, int64(fl))]:
			return "verified (regmaild)"
		case approved[strings.ToLower(u)] >= int64(fl) && fl != 0:
			return "form approved (" + filepath.Base(regLog) + ")"
		}
		return ""
	}}
	log.Printf("[person.svc] IMPORT: %s: %d emails, %d verifications; %s: %d approved; %d forms waiting",
		path, len(names), len(verified), regLog, len(approved), len(p.Pending))
	return p, ev, nil
}
