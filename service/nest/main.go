// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"log"

	"bof-site/cbbs"
	"bof-site/fhdr"
	"bof-site/legacyslots"
	"bof-site/siteconst"
	"bof/service/nest/app"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/storage"
	personclient "bof/service/person/client"
	"bof/siteapi"
	"pttbbs/nest/importer"
)

type bbsSite struct{}

func (bbsSite) CheckHost() error { return cbbs.CheckFileheader() }

func (bbsSite) Codec(filterEncoding string) siteapi.Codec {
	isBig5 := importer.IsBig5(filterEncoding)
	if isBig5 != cbbs.StorageIsBig5() || isBig5 != cbbs.MBIsBig5() {
		log.Printf("[nest.svc] Warning: filter_encoding %q does not match the BBS (STORAGE_IS_BIG5 %v, MB_IS_BIG5 %v)",
			filterEncoding, cbbs.StorageIsBig5(), cbbs.MBIsBig5())
	}
	return importer.Codec(isBig5)
}

func (bbsSite) BoardFiles(bbsHome string) storage.SiteFiles {
	return importer.BoardFiles(bbsHome)
}

func (bbsSite) LegacyFiles(bbsHome, filterEncoding string) daemon.LegacyFiles {
	return &importer.Files{BBSHome: bbsHome, IsBig5: importer.IsBig5(filterEncoding), AllPost: cbbs.AllPostBoard()}
}

func (bbsSite) PreparePersons(bbsHome string) (app.LegacyPersons, error) {
	slots, err := legacyslots.LoadIfAny(legacyslots.Path(bbsHome))
	if err != nil {
		return nil, err
	}
	if slots != nil {
		model.SetPersonForms(newPersonForms(slots))
	}
	return &bbsPersons{slots: slots}, nil
}

type bbsPersons struct {
	slots *legacyslots.Table
}

func (p *bbsPersons) Bind(st storage.Storage, personSock string) (model.UserResolver, func(string) (uint32, bool), error) {
	if done, err := st.Communities().PersonsConverted(); err != nil {
		return nil, nil, fmt.Errorf("persons converted: %w", err)
	} else if done {
		model.SetPersonForms(nil)
		p.slots = nil
	} else if p.slots != nil {
		log.Printf("[nest.svc] records with old persons are read as person IDs (nest.ctl convert-persons)")
	}

	var users model.UserResolver
	if shm, err := cbbs.AttachSHM(); err == nil {
		resolver := cbbs.NewUserResolver(shm)
		resolver.Slots = p.slots
		users = resolver
		st.Communities().SetPersonLookup(func(user model.PersonID) (string, string, bool) {
			if id, ok := user.Person(); ok {
				pr, ok := cbbs.LookupPersonID(id)
				return pr.UserID, "", ok
			}
			id, ok := resolver.PersonOfAccount(user.Usernum(), user.Firstlogin())
			if !ok {
				return "", "", false
			}
			return resolver.LookupAccount(id)
		})
	} else {
		log.Printf("[nest.svc] Warning: %v; person IDs of legacy authors will not be resolved", err)
	}
	if personSock != "" {
		if err := st.Communities().SetPersonIDs(personIDs{personclient.New(personSock), p.slots}); err != nil {
			return nil, nil, fmt.Errorf("person IDs from person.svc: %w", err)
		}
		log.Printf("[nest.svc] person IDs from person.svc (%s)", personSock)
	} else if err := st.Communities().SetPersonIDs(nil); err != nil {
		return nil, nil, fmt.Errorf("person IDs: %w", err)
	}
	lookupPerson := func(userid string) (uint32, bool) {
		pr, ok := cbbs.LookupPerson(userid)
		return pr.ID, ok
	}
	return users, lookupPerson, nil
}

// personIDs gives the person IDs of person.svc to the community registry;
// an account of an old form by the table of legacy slots, else as the
// userid of an account that cannot be told any more.
type personIDs struct {
	c     *personclient.Client
	slots *legacyslots.Table
}

func (p personIDs) Account(user model.PersonID, name string) (int64, error) {
	if id, ok := user.Person(); ok {
		return int64(id), nil
	}
	if id, ok := p.slots.Person(user.Usernum(), user.Firstlogin()); ok && user.Firstlogin() != 0 {
		return int64(id), nil
	}
	if name == "" {
		return 0, personclient.ErrNotFound
	}
	return p.c.Legacy(name)
}

func (p personIDs) Anonymous(nickname string) (int64, error) { return p.c.Anonymous(nickname) }
func (p personIDs) Legacy(name string) (int64, error)        { return p.c.Legacy(name) }

func main() {
	app.Main(cbbs.BBSHome(), app.Hooks{
		Limits:   siteconst.Limits(),
		Legacy:   fhdr.NewLegacy(),
		SiteName: fhdr.Codec{MBUTF8: !cbbs.MBIsBig5()}.ImportText(cbbs.BBSName()),
		Hostname: cbbs.MyHostname(),
		Site:     bbsSite{},
	})
}
