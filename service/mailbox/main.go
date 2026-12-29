// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// mailbox.svc keeps the mailboxes of people (CONFIG_MAILBOX) in
// $BBSHOME/db/mailbox.db/, with home/<c>/<id>/.DIR and its M.* files as the
// cache. See README.md for the protocol.
package main

import (
	"fmt"
	"os"

	"bof-site/cbbs"
	"bof-site/fhdr"
	"bof-site/siteconst"
	"bof/service/mailbox/app"
	"bof/service/mailbox/store"
	personclient "bof/service/person/client"
	"bof/siteapi"
	"pttbbs/mailbox/homes"
)

// bbsUsers is daemon.Users on libcmbbs.
type bbsUsers struct{}

func (bbsUsers) LoadMailUser(userid string) (int, string, bool) {
	return cbbs.LoadMailUser(userid)
}

// bbsCache is store.Cache on libcmbbs (paths relative to BBSHOME).
type bbsCache struct{ codec siteapi.Codec }

func (bbsCache) Stamp(box string) (file, path string, err error) {
	path, fh, err := cbbs.StampHomeMail(box)
	h := fhdr.Header(fh)
	return h.Filename(), path, err
}

func (bbsCache) Path(box, filename string) string { return cbbs.HomeFile(box, filename) }

func (c bbsCache) StatDir(box string) (mtime, size int64, ok bool) {
	return store.StatFile(c.Path(box, ".DIR"))
}

func (c bbsCache) Append(box string, r *store.Record) error {
	fh := cbbs.FileHeader(homes.Header(r, c.codec))
	return cbbs.AppendHomeDir(box, &fh)
}

func (c bbsCache) Replace(box string, r *store.Record) error {
	fh := cbbs.FileHeader(homes.Header(r, c.codec))
	return cbbs.ReplaceHomeDir(box, &fh)
}

func (bbsCache) Remove(box string, filenames []string) error {
	return cbbs.RemoveHomeDir(box, filenames)
}

func (c bbsCache) ReadDir(box string) ([]store.Record, error) {
	fhs, err := cbbs.ReadHomeDir(box)
	rs := make([]store.Record, len(fhs))
	for i := range fhs {
		h := fhdr.Header(fhs[i])
		rs[i] = homes.Record(&h, c.codec)
	}
	return rs, err
}

func (c bbsCache) WriteDir(box string, rs []store.Record) error {
	fhs := make([]cbbs.FileHeader, len(rs))
	for i := range rs {
		fhs[i] = cbbs.FileHeader(homes.Header(&rs[i], c.codec))
	}
	return cbbs.WriteHomeDir(box, fhs)
}

func (bbsCache) RecordSize() int { return fhdr.Size }

func (bbsCache) Alert(box string) { cbbs.AlertNewMail(box) }

func main() {
	bbsHome := cbbs.BBSHome()
	pc := personclient.New(personclient.SocketPath(bbsHome))
	app.Main(bbsHome, app.Hooks{
		Limits: siteconst.Limits(),
		Codec:  fhdr.Codec{StorageUTF8: !cbbs.StorageIsBig5(), MBUTF8: !cbbs.MBIsBig5()},
		CheckHost: func(bbsHome string) error {
			if err := cbbs.CheckFileheader(); err != nil {
				return err
			}
			// libcmbbs works with paths relative to BBSHOME.
			if err := os.Chdir(bbsHome); err != nil {
				return fmt.Errorf("chdir %s: %w", bbsHome, err)
			}
			if _, err := cbbs.AttachSHM(); err != nil {
				return err
			}
			return nil
		},
		Cache: func(c siteapi.Codec) store.Cache { return bbsCache{c} },
		Users: bbsUsers{},
		Published: func(box string) (uint32, error) {
			if pub, ok := cbbs.UserPublished(box); ok {
				return pub, nil
			}
			// SHM holds active accounts only; check person.svc before treating
			// a removed (reversible) account's mailbox as gone.
			state, _, pub, err := pc.AccountState(box)
			if err != nil {
				return 0, err
			}
			if state == "active" || state == "removed" {
				return pub, nil
			}
			return 0, &store.Error{Code: store.ErrNoMailbox.Code, Detail: box}
		},
	})
}
