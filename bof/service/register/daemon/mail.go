// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bof/lib/wire"
	"bof/service/person/client"
	personproto "bof/service/person/protocol"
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
	return []byte("Your code is:\n\n    {code}\n\nIt is good for {minutes} minutes. If you did not ask for it, please ignore this\nmail and tell nobody the code.\n")
}

// ErrTemplate is a text of the site that cannot be mailed: its admins have to
// correct it, so trying again later does not help.
var ErrTemplate = errors.New("bbs_mail_template_invalid")

// What the text for a purpose can have, and must ("": nothing).
func mailVars(purpose string) (known []string, must string) {
	if purpose == "forgot_id" {
		return []string{"{ids}", "{ip}"}, "" // the IDs go last without it
	}
	return []string{"{code}", "{minutes}", "{ip}"}, "{code}"
}

// stripComments is text without the lines at its start that have a #, which
// tell who edits it what it can have, and the blank ones after them.
func stripComments(text []byte) []byte {
	comment := false
	for bytes.HasPrefix(text, []byte("#")) ||
		comment && (bytes.HasPrefix(text, []byte("\n")) || bytes.HasPrefix(text, []byte("\r\n"))) {
		comment = true
		_, text, _ = bytes.Cut(text, []byte("\n"))
	}
	return text
}

// textVars are the {words} in text. In Big5 the second byte of a character may
// be a brace, which is not one.
func textVars(text []byte) (vars []string) {
	big5, start := !utf8.Valid(text), -1
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case big5 && c >= 0x81:
			i++
		case c == '{':
			start = i
		case c == '\n':
			start = -1
		case c == '}' && start >= 0:
			vars = append(vars, string(text[start:i+1]))
			start = -1
		}
	}
	return vars
}

// checkText tells what is wrong with the text for purpose, as ErrTemplate.
func checkText(purpose string, text []byte) error {
	known, must := mailVars(purpose)
	vars := textVars(text)
	for _, v := range vars {
		if !slices.Contains(known, v) {
			return fmt.Errorf("%w: unknown %q in the text for %s (known: %s)", ErrTemplate, v, purpose, strings.Join(known, " "))
		}
	}
	if must != "" && !slices.Contains(vars, must) {
		return fmt.Errorf("%w: no %s in the text for %s", ErrTemplate, must, purpose)
	}
	return nil
}

// Texts gives the text to mail for purpose, checked: that of the site (nil:
// none) without its comments.
func Texts(site func(purpose string) []byte) func(purpose string) ([]byte, error) {
	return func(purpose string) ([]byte, error) {
		text := site(purpose)
		if text == nil {
			text = fallback(purpose)
		}
		text = stripComments(text)
		return text, checkText(purpose, text)
	}
}

// fill puts what m has into the text: {code}, {minutes} (how long the code is
// good), {ip} (who asked) and {ids}.
func fill(text []byte, m Mail) []byte {
	for _, v := range []struct{ name, value string }{
		{"{code}", m.Code},
		{"{minutes}", strconv.Itoa(max(1, int(m.TTL/time.Minute)))},
		{"{ip}", cmp.Or(m.IP, "-")},
		{"{ids}", strings.Join(m.Names, "\n  ")},
	} {
		text = bytes.ReplaceAll(text, []byte(v.name), []byte(v.value))
	}
	return text
}

// MailerSVC mails codes through mailer.svc, with text (see Texts) for the
// purpose; the IDs go after one without {ids}. Subjects, and siteName, are in
// ASCII, and have no code: a locked phone may show them.
func MailerSVC(text func(purpose string) ([]byte, error), socket, siteName string) Mailer {
	return func(m Mail) error {
		body, err := text(m.Purpose)
		if err != nil {
			return err
		}
		subject := "verification code"
		switch m.Purpose {
		case "forgot_id":
			subject = "your IDs"
			if !slices.Contains(textVars(body), "{ids}") {
				body = append(append([]byte(nil), body...), "\n  {ids}\n"...)
			}
		case "recover":
			subject = "password reset"
		}
		return mailerSend(socket, m.Email, "non-exist", fmt.Sprintf(" %s - %s", siteName, subject), fill(body, m))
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
