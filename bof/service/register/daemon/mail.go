// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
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
	"register":  "etc/reg/verification",
	"contact":   "etc/reg/verification",
	"verify":    "etc/reg/verification",
	"unlock":    "etc/reg/verification",
	"confirm":   "etc/reg/verification",
	"recover":   "etc/reg/recover",
	"forgot_id": "etc/reg/recover_id",
}

// fallbacks are the bodies when the template is missing.
var fallbacks = map[string]string{
	"forgot_id": "The accounts whose contact email is this one:\n",
}

func init() {
	for p := range templates {
		if fallbacks[p] == "" {
			fallbacks[p] = "Your code is in the subject.\n"
		}
	}
}

// MailerSVC mails codes through mailer.svc: the template of the purpose,
// with the code in the subject (BBSENAME, as poor mail clients mangle the
// Chinese BBSNAME).
func MailerSVC(bbsHome, socket, siteName string) Mailer {
	return func(m Mail) error {
		body, err := os.ReadFile(filepath.Join(bbsHome, templates[m.Purpose]))
		if err != nil {
			body = []byte(fallbacks[m.Purpose])
		}
		subject := fmt.Sprintf(" %s - [ %s ]", siteName, m.Code)
		switch m.Purpose {
		case "recover":
			subject = fmt.Sprintf(" %s - password reset [ %s ] @ IP %s", siteName, m.Code, m.IP)
		case "forgot_id":
			subject = fmt.Sprintf(" %s - your IDs", siteName)
			body = append(append(body, '\n'), []byte("  "+strings.Join(m.Names, "\n  ")+"\n")...)
		}
		return mailerSend(socket, m.Email, "non-exist", subject, body)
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

// PersonAccounts asks person.svc (EMAIL_USERS) for the accounts that
// verified an email.
func PersonAccounts(socket string) func(email string) ([]Account, error) {
	return func(email string) ([]Account, error) {
		conn, err := net.DialTimeout("unix", socket, 2*time.Second)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := fmt.Fprintf(conn, "EMAIL_USERS %d\n%s", len(email), email); err != nil {
			return nil, err
		}
		r := bufio.NewReader(conn)
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		var n int
		if _, err := fmt.Sscanf(line, "OK %d", &n); err != nil {
			return nil, fmt.Errorf("person.svc: %s", strings.TrimSpace(line))
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		var out []Account
		for _, l := range strings.Split(string(b), "\n") {
			var a Account
			var cur, del int
			if _, err := fmt.Sscanf(l, "%d %s %d %d %d", &a.ID, &a.Name, new(int64), &cur, &del); err == nil {
				a.Current, a.Deleted = cur == 1, del == 1
				out = append(out, a)
			}
		}
		return out, nil
	}
}
