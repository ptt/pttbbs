// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
	"bof/service/mailbox/protocol"
	"bof/service/mailbox/store"
)

// request is a command, with what names a mail, as most have.
type request struct {
	*svcrpc.Request
	cmd       string
	box, file string
}

type command func(s *Server, r *request) (svcmsg.Msg, error)

// needs is do for a request that has the fields keys.
func needs(do command, keys ...string) command {
	return func(s *Server, r *request) (svcmsg.Msg, error) {
		r.Need(keys...)
		if err := r.Err(); err != nil {
			return nil, err
		}
		return do(s, r)
	}
}

func ofBox(do command, more ...string) command { return needs(do, append(more, "bbs_mailbox")...) }

func ofMail(do command) command { return needs(do, "bbs_mailbox", "bbs_mail_file") }

func numbers(err error, kv ...any) (m svcmsg.Msg, _ error) {
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(kv); i += 2 {
		m.AddInt(kv[i].(string), int64(kv[i+1].(int)))
	}
	return m, nil
}

func count(n int, err error) (svcmsg.Msg, error) { return numbers(err, "count", n) }

func mail(mail *store.Mail, err error) (m svcmsg.Msg, _ error) {
	if err != nil {
		return nil, err
	}
	mail.AddTo(&m)
	return m, nil
}

var commands = map[string]command{
	protocol.CmdCreatePrivateMessage: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		t, err := readTexts(r.cmd, r.Request)
		if err == nil {
			err = r.Err()
		}
		if err != nil {
			return nil, err
		}
		req := store.CreateRequest{Mailbox: s.userid(r.box), Creator: r.Text("creator_name"), Recipient: r.Text("recipient_name"),
			Filemode: t.modes, Money: t.money, Owner: t.owner, Title: t.name, Content: t.content}
		if box, file := r.Text("bbs_copy_mailbox"), r.Text("bbs_copy_mail_file"); box != "" || file != "" {
			req.CopyOf = &store.Ref{Mailbox: s.userid(box), Filename: file}
			req.Content = []byte{}
		} else if t.content == nil {
			return nil, boxBad("no content")
		}
		return mail(s.cfg.Store.Create(req))
	}),
	protocol.CmdEditPrivateMessage: ofMail(func(s *Server, r *request) (svcmsg.Msg, error) {
		t, err := readTexts(r.cmd, r.Request)
		if err == nil {
			err = r.Err()
		}
		if err != nil {
			return nil, err
		}
		return mail(s.cfg.Store.Edit(s.userid(r.box), r.file, store.EditRequest{Owner: t.owner, Title: t.name,
			Filemode: t.modes, Money: t.money, Content: t.content}))
	}),
	protocol.CmdMarkPrivateMessageAsRead: ofMail(func(s *Server, r *request) (svcmsg.Msg, error) {
		read := r.Bool("read")
		if err := r.Err(); err != nil {
			return nil, err
		}
		return count(s.cfg.Store.MarkRead(s.userid(r.box), r.file, read))
	}),
	protocol.CmdBBSSetMailModes: ofMail(func(s *Server, r *request) (svcmsg.Msg, error) {
		set, clr := uint16(r.Uint("set", 16)), uint16(r.Uint("clear", 16))
		if err := r.Err(); err != nil {
			return nil, err
		}
		return mail(s.cfg.Store.SetModes(s.userid(r.box), r.file, set, clr))
	}),
	protocol.CmdDeletePrivateMessage: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		names := r.Texts("bbs_mail_file")
		if len(names) > maxDeleteNames {
			return nil, boxBad("%d file names", len(names))
		}
		return count(s.cfg.Store.Delete(s.userid(r.box), r.Text("bbs_deleted_by"), names))
	}),
	protocol.CmdBBSRestorePrivateMessage: ofMail(func(s *Server, r *request) (svcmsg.Msg, error) {
		return mail(s.cfg.Store.Restore(s.userid(r.box), r.file))
	}),
	protocol.CmdBBSPurgePrivateMessage: ofMail(func(s *Server, r *request) (svcmsg.Msg, error) {
		return count(s.cfg.Store.Purge(s.userid(r.box), r.file))
	}),
	protocol.CmdBBSPurgeOldPrivateMessages: needs(func(s *Server, r *request) (svcmsg.Msg, error) {
		days := int(r.Int("days"))
		if err := r.Err(); err != nil {
			return nil, err
		}
		return count(s.cfg.Store.PurgeOlder(days))
	}, "days"),
	protocol.CmdGetPrivateMessages: ofBox(func(s *Server, r *request) (m svcmsg.Msg, err error) {
		trash, unread, offset, limit := r.Bool("bbs_trash"), r.Bool("unread_only"), int(r.Int("offset")), int(r.Int("limit"))
		if err := r.Err(); err != nil {
			return nil, err
		}
		total, ms, err := s.cfg.Store.List(s.userid(r.box), trash, unread, offset, limit)
		if err != nil {
			return nil, err
		}
		m.AddInt("total", int64(total))
		for _, v := range ms {
			v.AddTo(&m)
		}
		return m, nil
	}),
	protocol.CmdGetPrivateMessage: ofMail(func(s *Server, r *request) (m svcmsg.Msg, err error) {
		v, data, err := s.cfg.Store.Get(s.userid(r.box), r.file)
		if err != nil {
			return nil, err
		}
		v.AddTo(&m)
		m.AddBytes("content", data)
		return m, nil
	}),
	protocol.CmdBBSGetCachedPrivateMessage: ofMail(func(s *Server, r *request) (svcmsg.Msg, error) {
		return s.getCached(s.userid(r.box), r.file)
	}),
	protocol.CmdBBSSearchPrivateMessages: func(s *Server, r *request) (svcmsg.Msg, error) {
		var q store.SearchMailsRequest
		r.Into(&q)
		if err := r.Err(); err != nil {
			return nil, err
		}
		return s.searchMails(&q)
	},
	protocol.CmdBBSEnsureMailbox: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		imported, err := s.cfg.Store.Ensure(s.userid(r.box))
		return numbers(err, "imported", btoi(imported))
	}),
	protocol.CmdBBSPruneFiles: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		return count(s.cfg.Store.PruneFiles(s.userid(r.box)))
	}),
	protocol.CmdBBSStatMailbox: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		t, err := s.cfg.Store.Stat(s.userid(r.box))
		return numbers(err, "mails", t.Mails, "unread", t.Unread, "bbs_bytes", int(t.Bytes), "trash", t.Trash)
	}),
	protocol.CmdBBSRenderMailbox: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		n, restored, err := s.cfg.Store.Render(s.userid(r.box))
		return numbers(err, "count", n, "restored", restored)
	}),
	protocol.CmdBBSImportMailbox: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		replace, noSync := r.Bool("replace"), r.Bool("nosync")
		if err := r.Err(); err != nil {
			return nil, err
		}
		n, missing, err := s.cfg.Store.Import(s.userid(r.box), replace, noSync)
		return numbers(err, "count", n, "missing", missing)
	}),
	protocol.CmdBBSSync: func(s *Server, r *request) (svcmsg.Msg, error) { return nil, s.cfg.Store.Sync() },
	protocol.CmdBBSDropMailbox: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		return count(s.cfg.Store.Drop(r.box))
	}),
	protocol.CmdBBSExportMailbox: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		n, written, err := s.cfg.Store.Export(r.box, r.Raw("dir"))
		return numbers(err, "count", n, "written", written)
	}, "dir"),
	protocol.CmdBBSRenameMailbox: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		return count(s.cfg.Store.Rename(r.box, s.userid(r.Text("new_mailbox"))))
	}, "new_mailbox"),
	protocol.CmdBBSMailboxes: func(s *Server, r *request) (m svcmsg.Msg, err error) {
		boxes, err := s.cfg.Store.Mailboxes()
		for _, b := range boxes {
			m.Add("bbs_mailbox", b)
		}
		return m, err
	},
	protocol.CmdVerify: func(s *Server, r *request) (m svcmsg.Msg, err error) {
		fix := r.Bool("fix")
		if err := r.Err(); err != nil {
			return nil, err
		}
		rep, err := s.cfg.Store.VerifyProgress(fix, func(format string, args ...any) {
			log.Printf("[mailbox.svc] "+format, args...)
		})
		if err != nil {
			return nil, err
		}
		m.AddBool("ok", rep.OK)
		m.AddInt("records", int64(rep.Records))
		m.AddInt("blobs", int64(rep.Blobs))
		for _, p := range rep.Problems {
			m.Add("problem", p)
		}
		return m, nil
	},
	protocol.CmdBackup: func(s *Server, r *request) (m svcmsg.Msg, err error) {
		dest := r.Raw("name")
		if dest == "" {
			dest = time.Now().Format("20060102-150405")
		}
		if !filepath.IsAbs(dest) {
			if strings.ContainsAny(dest, "/\\") || dest == "." || dest == ".." {
				return nil, boxBad("BACKUP: %q", dest)
			}
			dest = filepath.Join(s.cfg.DataDir, "backup", dest)
		}
		if _, err := os.Stat(dest); err == nil {
			return nil, boxBad("BACKUP: %s exists", dest)
		}
		if err := s.cfg.Store.Checkpoint(dest); err != nil {
			return nil, err
		}
		log.Printf("[mailbox.svc] Backup in %s", dest)
		m.Add("path", dest)
		return m, nil
	},
	protocol.CmdBBSLockMailbox: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		reason := r.Raw("reason")
		if !utf8.ValidString(reason) {
			return nil, boxBad("BBS_LOCK_MAILBOX: reason is not UTF-8")
		}
		box := r.box
		reason = strings.Join(strings.Fields(reason), " ")
		if box != store.AllMailboxes {
			box = s.userid(box)
		}
		if err := s.cfg.Store.Lock(box, reason); err != nil {
			return nil, err
		}
		log.Printf("[mailbox.svc] Locked %s: %s", box, reason)
		return nil, nil
	}),
	protocol.CmdBBSUnlockMailbox: ofBox(func(s *Server, r *request) (svcmsg.Msg, error) {
		ok, err := s.cfg.Store.Unlock(r.box)
		if ok {
			log.Printf("[mailbox.svc] Unlocked %s", r.box)
		}
		return numbers(err, "unlocked", btoi(ok))
	}),
	protocol.CmdBBSMailboxLocks: func(s *Server, r *request) (m svcmsg.Msg, err error) {
		for _, l := range s.cfg.Store.Locks() {
			wire.Add(&m, l)
		}
		return m, nil
	},
	protocol.CmdStats: func(s *Server, r *request) (m svcmsg.Msg, err error) {
		b, err := json.MarshalIndent(s.report(false), "", "  ")
		m.Add("text", string(b)+"\n")
		return m, err
	},
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
