// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// person.svc keeps the persons of the BBS (Lemmy's person and local_user)
// in $BBSHOME/db/person.db/, and gives the accounts their person IDs.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bof-site/fhdr"
	"bof-site/legacyslots"
	"bof/service/person/app"
	"bof/service/person/daemon"
	"bof/service/person/store"
	"bof/siteapi"
	"pttbbs/person/passwd"
	"pttbbs/person/regmaild"
)

// defaultBBSHome is set by the Makefile (BBSHOME of pttbbs.conf).
var defaultBBSHome = "/home/bbs"

type bbsAccounts struct{}

func (bbsAccounts) Open(_ string, st *store.Store) (daemon.Accounts, error) {
	pw, err := passwd.Open()
	if err != nil {
		return nil, err
	}
	pw.SetLocal(passwd.StoreLocal(st))
	return pw, nil
}

func (bbsAccounts) Parse(rec []byte) daemon.Fields {
	f := passwd.Parse(rec)
	return daemon.Fields{
		UserID: f.UserID, Firstlogin: f.Firstlogin, PersonID: f.PersonID,
		Userlevel: f.Userlevel, Role: f.Role, TwoFA: f.TwoFA, PasswordFP: f.PasswordFP,
		LastHost: f.LastHost, Money: f.Money, Counters: f.Counters,
		Registration: f.Registration, Settings: f.Settings, Extra: f.Extra,
	}
}

func (bbsAccounts) MatchID(rec []byte, id uint32) bool { return passwd.MatchID(rec, id) }
func (bbsAccounts) TOTPPerms() uint32                  { return passwd.TOTPPerms }
func (bbsAccounts) LegacySlots(bbsHome string) (string, func(string, []siteapi.LegacySlot, []siteapi.LegacySlotHolder) error) {
	return legacyslots.Path(bbsHome), legacyslots.WriteAll
}
func (bbsAccounts) LoadImport(bbsHome string, unregDays int64, regLog string) (*daemon.Prune, *daemon.Evidence, error) {
	return loadImport(bbsHome, unregDays, regLog)
}

func main() {
	app.Main(defaultBBSHome, app.Hooks{
		Legacy:    fhdr.NewLegacy(),
		ChdirHome: true,
		Accounts:  bbsAccounts{},
	})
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
