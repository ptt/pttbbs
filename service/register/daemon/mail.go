// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MailerSocket is where mailer.svc takes mails out (MAILER_OUT_PATH).
func MailerSocket(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "mailer.svc.out.sock")
}

// templates are the files mailed for each purpose, in BBSHOME.
var templates = map[string]string{
	"register": "etc/registermail",
	"contact":  "etc/registermail",
	"verify":   "etc/registermail",
	"unlock":   "etc/registermail",
	"confirm":  "etc/registermail",
}

// MailerSVC mails codes through mailer.svc: the template of the purpose,
// with the code in the subject (BBSENAME, as poor mail clients mangle the
// Chinese BBSNAME).
func MailerSVC(bbsHome, socket, siteName string) Mailer {
	return func(purpose, email, code string) error {
		body, err := os.ReadFile(filepath.Join(bbsHome, templates[purpose]))
		if err != nil {
			body = []byte("Your code is in the subject.\n")
		}
		subject := fmt.Sprintf(" %s - [ %s ]", siteName, code)
		return mailerSend(socket, email, "non-exist", subject, body)
	}
}

func oneLine(s string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(s) }

// mailerSend is mail_internet() of common/bbs/mail.c.
func mailerSend(socket, rcpt, from, subject string, body []byte) error {
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	var b bytes.Buffer
	fmt.Fprintf(&b, "SEND\nRcpt: %s\nFrom: %s\nSubject: %s\nLength: %d\n\n",
		oneLine(rcpt), oneLine(from), oneLine(subject), len(body))
	b.Write(body)
	if _, err := conn.Write(b.Bytes()); err != nil {
		return err
	}
	if uc, ok := conn.(*net.UnixConn); ok {
		uc.CloseWrite()
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil && line == "" {
		return err
	}
	if line = strings.TrimSpace(line); line != "OK" && !strings.HasPrefix(line, "OK ") {
		return fmt.Errorf("mailer.svc: %s", line)
	}
	return nil
}
