// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// mailer.svc delivers mails from the Internet to BBS users (for
// util/bbsmail), sends mails to the Internet and packs homes (for mbbsd).
// See the daemon package for the protocol.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"bof-site/cbbs"
	"bof-site/siteconst"
	"bof/service/mailer/app"
	"bof/service/mailer/daemon"
	"bof/siteapi"
)

// bbsLib is daemon.BBS on libcmbbs.
type bbsLib struct {
	bbsHome string
	text    text
}

func (bbsLib) LoadMailUser(userid string) (int, string, bool) {
	return cbbs.LoadMailUser(userid)
}

func (b bbsLib) DeliverHomeMail(userid, owner, title, content string) error {
	t, limits := b.text, siteapi.SiteLimits
	return cbbs.DeliverHomeMail(userid, t.truncateMB(t.ToMemory(owner), limits.ActorNameMaxLength+1),
		t.truncateMB(t.ToMemory(title), limits.MaxPostTitleLength), t.ToStorage(content))
}

func (b bbsLib) HomeMails(userid string) ([]daemon.HomeMail, error) {
	return homeMails(b.bbsHome, userid, b.text)
}

func (bbsLib) DeliverMailboxUTF8(userid, owner, title, content string) error {
	return cbbs.DeliverMailboxUTF8(userid, owner, title, content)
}

func main() {
	bbsHome := cbbs.BBSHome()
	tx := text{storageBig5: cbbs.StorageIsBig5(), mbBig5: cbbs.MBIsBig5()}
	app.Main(bbsHome, app.Hooks{
		Limits:         siteconst.Limits(),
		Hostname:       cbbs.MyHostname(),
		DefaultRelay:   cbbs.RelayServer(),
		MailboxEnabled: cbbs.MailboxEnabled(),
		Text:           tx,
		MailLog:        filepath.Join(bbsHome, "etc/mailog"),
		CheckHost: func(home string) error {
			// libcmbbs works with paths relative to BBSHOME.
			if err := os.Chdir(home); err != nil {
				return fmt.Errorf("chdir %s: %w", home, err)
			}
			_, err := cbbs.AttachSHM()
			return err
		},
		BBS: func(home string, _ daemon.Text) daemon.BBS {
			return bbsLib{home, tx}
		},
	})
}
