// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"time"

	"bof/service/person/client"
	personproto "bof/service/person/protocol"
	"bof/lib/wire"
)

// MailerSocket is where mailer.svc takes mails out (MAILER_OUT_PATH).
func MailerSocket(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "mailer.svc.out.sock")
}

// fallback is the body of a mail that the site has no text for.
func fallback(purpose string) []byte {
	if purpose == "forgot_id" {
		return []byte("The accounts whose contact email is this one:\n")
	}
	return []byte("Your code is in the subject.\n")
}

// MailerSVC mails codes through mailer.svc: the text of the site for the
// purpose (nil: none), with the code in the subject (siteName is in ASCII, as
// poor mail clients mangle others).
func MailerSVC(text func(purpose string) []byte, socket, siteName string) Mailer {
	return func(m Mail) error {
		body := text(m.Purpose)
		if body == nil {
			body = fallback(m.Purpose)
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
		m, err := client.New(socket).Call(personproto.CmdEmailUsers, client.Fields("email", email))
		if err != nil {
			return nil, err
		}
		users, err := wire.List[struct {
			ID      uint32 `json:"id"`
			Name    string `json:"name"`
			Current bool   `json:"current"`
			Deleted bool   `json:"deleted"`
		}](m, "id")
		var out []Account
		for _, u := range users {
			out = append(out, Account{ID: u.ID, Name: u.Name, Current: u.Current, Deleted: u.Deleted})
		}
		return out, err
	}
}
