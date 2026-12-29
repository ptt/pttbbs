// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"bof-site/service/person/passwd"
	"bof-site/service/person/regmaild"
	"bof/service/person/protocol"
)

// importRegmaild sends the emaildb and verifydb tables of regmaild's
// SQLite file to person.svc (IMPORT_REGMAILD), in chunks.
func (c ctlClient) importRegmaild(path string) ([]byte, error) {
	db, err := regmaild.Open(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var chunk bytes.Buffer
	var out []byte
	flush := func() error {
		if chunk.Len() == 0 {
			return nil
		}
		r, err := c.call("text", protocol.CmdImportRegmaild, 5*time.Minute, "text", chunk.String())
		chunk.Reset()
		out = append(out, r...)
		return err
	}
	add := func(line string) error {
		chunk.WriteString(line)
		if chunk.Len() > 900<<10 {
			return flush()
		}
		return nil
	}
	if err := db.Emails(func(u, e string) error {
		if word(u) && word(e) {
			return add(fmt.Sprintf("E %s %s\n", u, e))
		}
		return nil
	}); err != nil {
		return out, err
	}
	if err := db.Verifications(func(u string, gen, method, t int64, k string) error {
		if word(u) && word(k) {
			return add(fmt.Sprintf("V %s %d %d %d %s\n", u, gen, method, t, k))
		}
		return nil
	}); err != nil {
		return out, err
	}
	return out, flush()
}

// restoreEmails gives back contact emails to the accounts without one:
// first those they verified (person.svc), then those old records
// (backups of .PASSWDS, newest first) had for the same account.
func (c ctlClient) restoreEmails(dry bool, backups []string) ([]byte, error) {
	type acct struct{ id, firstlogin string }
	need := func() (map[string]acct, []string, error) {
		b, err := c.call("text", protocol.CmdNoEmail, 5*time.Minute)
		if err != nil {
			return nil, nil, err
		}
		m := map[string]acct{}
		var ids []string
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) == 3 {
				m[strings.ToLower(f[1])] = acct{f[0], f[2]}
				ids = append(ids, f[0])
			}
		}
		return m, ids, nil
	}
	send := func(lines []string) ([]byte, error) {
		var out []byte
		for i := 0; i < len(lines); i += 20000 {
			chunk := strings.Join(lines[i:min(i+20000, len(lines))], "\n")
			r, err := c.call("text", protocol.CmdRestoreEmails, 5*time.Minute, "dry", dry, "text", chunk)
			if err != nil {
				return out, err
			}
			out = append(out, r...)
		}
		return out, nil
	}
	m, ids, err := need()
	if err != nil {
		return nil, err
	}
	out := fmt.Appendf(nil, "%d accounts without a contact email\nverified: ", len(ids))
	lines := make([]string, len(ids))
	for i, id := range ids {
		lines[i] = id + " -"
	}
	r, err := send(lines)
	out = append(out, r...)
	if err != nil || len(backups) == 0 {
		return out, err
	}
	if !dry {
		if m, _, err = need(); err != nil {
			return out, err
		}
	}
	for _, path := range backups {
		f, err := os.Open(path)
		if err != nil {
			return out, err
		}
		var lines []string
		rec := make([]byte, passwd.RecordSize)
		br := bufio.NewReaderSize(f, 1<<20)
		for {
			if _, err := io.ReadFull(br, rec); err != nil {
				break
			}
			p := passwd.Parse(rec)
			a, ok := m[strings.ToLower(p.UserID)]
			email := string(p.Registration.Email)
			if !ok || a.firstlogin != strconv.FormatUint(uint64(p.Firstlogin), 10) ||
				!word(email) || !strings.Contains(email, "@") {
				continue
			}
			lines = append(lines, a.id+" "+email)
			delete(m, strings.ToLower(p.UserID))
		}
		f.Close()
		r, err := send(lines)
		out = fmt.Appendf(out, "%s: ", path)
		out = append(out, r...)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

func word(s string) bool { return s != "" && !strings.ContainsAny(s, " \t\r\n") }
