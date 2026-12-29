// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"archive/zip"
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	mbclient "bof/service/mailbox/client"
	mbdaemon "bof/service/mailbox/daemon"
)

const (
	zipQueueSize    = 100
	defaultZipLimit = 25 << 20 // the attachment limit of Gmail
)

var (
	//go:embed assets/index.html
	exportIndexHTML []byte
	//go:embed assets/mail.css
	exportMailCSS []byte

	validHomeID   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{1,11}$`)
	errBusy       = errors.New("busy")
	errTooLarge   = errors.New("too large")
	errQueued     = errors.New("already queued")
	errNoSuchUser = errors.New("no such user")
)

type zipJob struct {
	user string
	rcpt string
}

type mailExportMeta struct {
	User     string `json:"user"`
	Exported int64  `json:"exported"`
	Count    int    `json:"count"`
}

type mailIndexEntry struct {
	Seq     int    `json:"i"`
	File    string `json:"f"`
	Owner   string `json:"o"`
	Title   string `json:"s"`
	Date    string `json:"d"`
	Time    int64  `json:"t"`
	Read    bool   `json:"r,omitempty"`
	Marked  bool   `json:"m,omitempty"`
	Replied bool   `json:"re,omitempty"`
}

// zipper exports and packs mailboxes, one job per user at a time.
type zipper struct {
	s       *Server
	jobs    chan zipJob
	mu      sync.Mutex
	pending map[string]bool
}

func newZipper(s *Server) *zipper {
	return &zipper{
		s:       s,
		jobs:    make(chan zipJob, zipQueueSize),
		pending: make(map[string]bool),
	}
}

func (z *zipper) start(stop <-chan struct{}) {
	for i := 0; i < z.s.cfg.ZipWorkers; i++ {
		go func() {
			for {
				select {
				case <-stop:
					return
				case job := <-z.jobs:
					guard("packing the mailbox of "+job.user, func() { z.run(job) })
					z.mu.Lock()
					delete(z.pending, strings.ToLower(job.user))
					z.mu.Unlock()
				}
			}
		}()
	}
}

// add queues packing the mailbox of user (as registered) for rcpt.
func (z *zipper) add(user, rcpt string) error {
	if !validHomeID.MatchString(user) {
		return fmt.Errorf("bad user")
	}
	addr, err := checkRcpt(rcpt)
	if err != nil {
		return err
	}
	if uid, registered, _ := z.s.bbs.LoadMailUser(user); uid < 1 || registered != user {
		return errNoSuchUser
	}
	key := strings.ToLower(user)
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.pending[key] {
		return errQueued
	}
	select {
	case z.jobs <- zipJob{user: user, rcpt: addr}:
		z.pending[key] = true
		log.Printf("[mailer.svc] Queued the mailbox of %s for %s", user, addr)
		return nil
	default:
		return errBusy
	}
}

// limitWriter fails once more than n bytes are written.
type limitWriter struct {
	w io.Writer
	n int64
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.n {
		return 0, errTooLarge
	}
	l.n -= int64(len(p))
	return l.w.Write(p)
}

func (z *zipper) exportFromMailboxSvc(user string) ([]HomeMail, error) {
	cl := &mbclient.Client{
		Socket:  mbdaemon.SocketPath(z.s.cfg.BBSHome),
		Timeout: 30 * time.Second,
	}
	_, list, err := cl.List(user, false, false, 0, 0)
	if err != nil {
		if mbclient.IsCode(err, "bbs_couldnt_find_mailbox") {
			return nil, nil
		}
		return nil, err
	}
	mails := make([]HomeMail, 0, len(list))
	for _, m := range list {
		_, data, err := cl.Get(user, m.File)
		if err != nil {
			log.Printf("[mailer.svc] The mailbox of %s: %s: %v", user, m.File, err)
			continue
		}
		mails = append(mails, HomeMail{
			Owner:   m.Owner,
			Title:   m.Title,
			Date:    m.ListDate(),
			Time:    m.Published,
			Read:    m.Read,
			Marked:  m.Marked,
			Replied: m.Replied,
			Body:    string(data),
		})
	}
	return mails, nil
}

func writeZipFile(zw *zip.Writer, name string, mod time.Time, data []byte) error {
	hdr := &zip.FileHeader{
		Name:     name,
		Method:   zip.Deflate,
		Modified: mod,
	}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func packMailboxZip(w io.Writer, user string, now time.Time, mails []HomeMail) error {
	zw := zip.NewWriter(w)
	if err := writeZipFile(zw, path.Join("mails", "mail.css"), now, exportMailCSS); err != nil {
		return err
	}

	entries := make([]mailIndexEntry, 0, len(mails))
	for i, m := range mails {
		seq := i + 1
		fname := fmt.Sprintf("%04d.html", seq)
		mod := now
		if m.Time > 0 {
			mod = time.Unix(m.Time, 0)
		}
		if err := writeZipFile(zw, path.Join("mails", fname), mod, []byte(mailHTML(m.Title, m.Body))); err != nil {
			return err
		}
		entries = append(entries, mailIndexEntry{
			Seq:     seq,
			File:    fname,
			Owner:   m.Owner,
			Title:   m.Title,
			Date:    m.Date,
			Time:    m.Time,
			Read:    m.Read,
			Marked:  m.Marked,
			Replied: m.Replied,
		})
	}

	metaJSON, err := json.Marshal(mailExportMeta{
		User:     user,
		Exported: now.Unix(),
		Count:    len(entries),
	})
	if err != nil {
		return err
	}
	indexJSON, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	dataJS := fmt.Sprintf("window.MAIL_META = %s;\nwindow.MAIL_INDEX = %s;", metaJSON, indexJSON)
	indexHTML := strings.Replace(string(exportIndexHTML), "/*__MAIL_DATA__*/", dataJS, 1)
	if err := writeZipFile(zw, "index.html", now, []byte(indexHTML)); err != nil {
		return err
	}
	return zw.Close()
}

func (z *zipper) run(job zipJob) {
	cfg := z.s.cfg
	zipPath := filepath.Join(cfg.SpoolDir, fmt.Sprintf("mail.%s.%d.zip", job.user, time.Now().UnixNano()))
	defer os.Remove(zipPath)

	err := func() error {
		var (
			mails []HomeMail
			err   error
		)
		if cfg.Mailbox {
			mails, err = z.exportFromMailboxSvc(job.user)
		} else {
			mails, err = z.s.bbs.HomeMails(job.user)
		}
		if err != nil {
			return err
		}

		f, err := os.Create(zipPath)
		if err != nil {
			return err
		}
		bw := bufio.NewWriter(f)
		err = packMailboxZip(&limitWriter{w: bw, n: cfg.ZipLimit}, job.user, time.Now(), mails)
		if err == nil {
			err = bw.Flush()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	}()

	limitMB := float64(cfg.ZipLimit) / (1 << 20)
	switch {
	case errors.Is(err, errTooLarge):
		log.Printf("[mailer.svc] The mailbox of %s is larger than %g MB", job.user, limitMB)
		z.s.notify(job.user, "個人信箱打包過大，無法寄出", fmt.Sprintf(
			"您的個人信箱壓縮後超過 %g MB，大部分的信箱都收不下，所以沒有寄出。\n\n"+
				"請先清理信箱，再試一次。\n", limitMB))
		return
	case err != nil:
		log.Printf("[mailer.svc] Pack the mailbox of %s: %v", job.user, err)
		z.s.notify(job.user, "個人信箱打包失敗", "打包您的個人信箱時發生錯誤，"+
			"沒有寄出。請稍後再試，或向站長回報。\n")
		return
	}

	f, err := os.Open(zipPath)
	if err != nil {
		log.Printf("[mailer.svc] Open %s: %v", zipPath, err)
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	filename := fmt.Sprintf("mail.%s.zip", job.user)
	subject := job.user + " 個人信箱備份"
	body := fmt.Sprintf("附件是 %s 的個人信箱備份 (%s)，解壓縮後請用瀏覽器開啟 index.html 閱讀。\n",
		job.user, filename)
	err = z.s.out.enqueue(z.s.out.sender(job.user), job.rcpt, subject,
		func(w io.Writer) error {
			return z.s.out.composeAttachment(w, job.user, job.rcpt, subject, body,
				filename, "application/zip", f)
		})
	if err != nil {
		z.s.notify(job.user, "個人信箱打包失敗", "無法寄出您的個人信箱備份，"+
			"請稍後再試，或向站長回報。\n")
		return
	}
	log.Printf("[mailer.svc] Packed the mailbox of %s (%d bytes) for %s", job.user,
		st.Size(), job.rcpt)
}
