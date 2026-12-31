// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"testing"
	"unicode/utf8"

	"bof-site/big5uao"
	"bof-site/fhdr/fhdrtest"
	"bof/service/mailer/daemon"
)

func TestGoldenText(t *testing.T) {
	for _, tc := range []struct {
		c    text
		want string
	}{
		{text{storageBig5: true, mbBig5: true}, "e3411de65c8f4c71b81c31667f1d690a"},
		{text{}, "6026ef06fcd4e406037163796a72fae2"},
	} {
		c, sum := tc.c, fhdrtest.NewSum()
		for i, b := range fhdrtest.Texts(5000) {
			s, u := string(b), string(b)
			if !utf8.Valid(b) {
				u, _ = c.DecodeMail("", b)
			}
			storage := s
			if c.storageBig5 {
				storage = big5uao.Decode(b)
			}
			sum.Add(c.ToStorage(s), storage, c.FromStorage(b), c.ToMemory(s), c.fromMB(b),
				c.truncateMB(b, i%70), c.Truncate(u, i%70))
		}
		t.Run("", func(t *testing.T) { sum.Check(t, tc.want) })
	}
}

// oldMails are mails with texts of all kinds: raw, in encoded words, and with
// charsets that are right, wrong, unknown or not given.
func oldMails() [][]byte {
	var mails [][]byte
	texts := fhdrtest.Texts(4000)
	charsets := []string{"", "big5", "Big5-HKSCS", "utf-8", "us-ascii", "iso-8859-1", "x-none", "CP950*zh"}
	for i := 0; i+4 <= len(texts); i += 4 {
		t, cs := texts[i:i+4], charsets[i/4%len(charsets)]
		var b bytes.Buffer
		word := func(s []byte) string {
			if i%3 == 0 || cs == "" {
				return string(s)
			}
			return "=?" + cs + "?B?" + base64.StdEncoding.EncodeToString(s) + "?="
		}
		fmt.Fprintf(&b, "From: %s <a@b.c>\nSubject: %s\n", word(t[0]), word(t[1]))
		if cs != "" {
			fmt.Fprintf(&b, "Content-Type: text/plain; charset=%s\n", cs)
		}
		if i%5 == 0 {
			fmt.Fprintf(&b, "Content-Transfer-Encoding: base64\n\n%s\n", base64.StdEncoding.EncodeToString(t[2]))
		} else {
			fmt.Fprintf(&b, "\n%s\n%s\n", t[2], t[3])
		}
		mails = append(mails, b.Bytes())
	}
	return mails
}

func TestGoldenMails(t *testing.T) {
	sum := fhdrtest.NewSum()
	for _, raw := range oldMails() {
		for _, legacy := range []bool{false, true} {
			m := daemon.ParseMail(raw, text{storageBig5: true, mbBig5: true}, legacy)
			sum.Add(m.Sender, m.Subject, m.Body)
		}
	}
	sum.Check(t, "35bef44683611281b0475dc9a678b915")
}
