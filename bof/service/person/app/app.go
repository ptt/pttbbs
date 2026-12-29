// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package app runs person.svc with explicit site hooks.
package app

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"path/filepath"
	"time"

	"bof/lib/svcmain"
	"bof/service/person/daemon"
	"bof/service/person/jwt"
	"bof/service/person/store"
	"bof/service/register/disposable"
	"bof/siteapi"
)

// LegacyAccounts connects person.svc to a BBS site's account files, SHM, and
// legacy import sources. Nil means standalone BoF mode (person.db only).
type LegacyAccounts interface {
	Open(bbsHome string, st *store.Store) (daemon.Accounts, error)
	Parse(rec []byte) daemon.Fields
	MatchID(rec []byte, id uint32) bool
	TOTPPerms() uint32
	LegacySlots(bbsHome string) (path string, write func(string, []siteapi.LegacySlot, []siteapi.LegacySlotHolder) error)
	LoadImport(bbsHome string, unregDays int64, regLog string) (*daemon.Prune, *daemon.Evidence, error)
}

// Hooks connect person.svc to the host site.
type Hooks struct {
	Legacy    siteapi.LegacyText // required
	ChdirHome bool               // chdir to BBSHOME (for C libraries using relative paths)
	Accounts  LegacyAccounts     // optional; nil uses standalone person.db account store
}

// Main runs person.svc.
func Main(defaultHome string, h Hooks) {
	if h.Legacy == nil {
		fmt.Fprintln(os.Stderr, "[person.svc] site legacy text codec must be set")
		os.Exit(1)
	}
	siteapi.Legacy = h.Legacy

	app := svcmain.New("person.svc", svcmain.Options{
		HomeFlag:    "bbshome",
		HomeEnv:     "BBSHOME",
		DefaultHome: defaultHome,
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
	importForce := flag.Bool("import-force", false, "mark legacy accounts imported even if some could not be, or there is none (they are lost)")
	importPrune := flag.Bool("import-prune", true, "leave out of the import the accounts the old site was about to expire that have no email, and unregistered ones (see UPDATING.md)")
	pruneUnreg := flag.Int("import-prune-unreg-days", 30, "with -import-prune, accounts never registered kept since their last login")
	regLog := flag.String("import-register-log", "", "the log of registration forms reviewed (default: $BBSHOME/register.log), telling the accounts imported that registered once")
	app.Parse(nil)

	bbsHome := app.Home
	sock := daemon.SocketPath(bbsHome)
	app.DaemonizeIfNeeded(sock, svcmain.ForkOptions{
		WaitSocket: sock,
		SlowAfter:  10 * time.Second,
		OnSlow: func() {
			fmt.Fprintf(os.Stderr, "[person.svc] not listening yet (importing legacy accounts or building person SHM?); waiting, see the log\n")
		},
	}, 1)
	if f := app.SetupLog(); f != nil {
		defer f.Close()
	}

	if h.ChdirHome {
		if err := os.Chdir(bbsHome); err != nil {
			log.Fatalf("[person.svc] %v", err)
		}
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
	st, err := store.OpenWith(store.Dir(bbsHome), store.Options{CacheMB: *cacheMB})
	if err != nil {
		log.Fatalf("[person.svc] open %s: %v", store.Dir(bbsHome), err)
	}
	st.EmailMaxAccounts = *emailMax

	var accts daemon.Accounts
	var parseFn func([]byte) daemon.Fields
	if h.Accounts != nil {
		accts, err = h.Accounts.Open(bbsHome, st)
		if err != nil {
			log.Fatalf("[person.svc] %v", err)
		}
		parseFn = h.Accounts.Parse
	} else {
		accts = daemon.NewStoreAccounts(st)
		parseFn = daemon.ParseStoreAccount
	}

	sess, err := store.OpenSessions(store.Dir(bbsHome))
	if err != nil {
		log.Fatalf("[person.svc] open sessions: %v", err)
	}
	defer sess.Close()
	srv := daemon.NewServer(st, sess, accts, parseFn)
	srv.Verbose = app.Verbose
	srv.BBSHome = bbsHome
	if h.Accounts != nil {
		srv.MatchID = h.Accounts.MatchID
		srv.LegacySlots, srv.WriteSlots = h.Accounts.LegacySlots(bbsHome)
	}
	srv.StatsLog = filepath.Join(bbsHome, "log", "person.stats.jsonl")
	srv.ShmCapacity = *shmCapacity
	srv.ImportForce = *importForce
	srv.Disposable = (&disposable.Watcher{Path: disposable.Path(bbsHome)}).Has
	srv.Inactivity = daemon.DefaultInactivity
	srv.Inactivity.UnregDays, srv.Inactivity.MinDays, srv.Inactivity.MaxDays = *inUnreg, *inMin, max(*inMax, *inMin)
	srv.Inactivity.Day = *inDay

	if h.Accounts != nil {
		if done, err := st.Imported(); err != nil {
			log.Fatalf("[person.svc] %v", err)
		} else if !done {
			var prune *daemon.Prune
			if prune, srv.Evidence, err = h.Accounts.LoadImport(bbsHome, int64(*pruneUnreg), *regLog); err != nil {
				log.Fatalf("[person.svc] import legacy accounts: %v", err)
			}
			if *importPrune {
				srv.Prune = prune
			}
		}
		if err := srv.Import(); err != nil {
			log.Fatalf("[person.svc] import legacy accounts: %v", err)
		}
	}
	if err := srv.BackfillEmails(); err != nil {
		log.Fatalf("[person.svc] emails of the accounts: %v", err)
	}
	if err := srv.IndexSkeletons(); err != nil {
		log.Fatalf("[person.svc] look-alike names: %v", err)
	}
	srv.StartShm()
	srv.JWTKey, srv.Issuer = key, *issuer
	if *requireStaff2FA && h.Accounts != nil {
		srv.TOTPPerms = h.Accounts.TOTPPerms()
	} else if !*requireStaff2FA {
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
