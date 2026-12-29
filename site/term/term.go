// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package term is the encoding of the terminal of "<service>.ctl".
package term

import (
	"fmt"
	"os"
	"strings"
)

// The encoding of the terminal of "<service>.ctl", for the text it prints
// and takes. It is the person's (their locale, or -encoding), not the
// service's: what a service keeps is in its own encoding (UTF-8 for
// nest.svc and mailbox.svc, the storage encoding of the site for gem.svc),
// converted only when the two differ.

// EncodingUsage is the help of -encoding.
const EncodingUsage = "Terminal encoding: auto (Big5 when the locale says Big5, else UTF-8), utf-8, big5 or raw (as the service keeps it)"

// LocaleIsBig5 tells whether the locale ($LC_ALL, then $LC_CTYPE, then
// $LANG) says Big5. Any other terminal, also one without a locale (e.g.
// cron), takes UTF-8.
func LocaleIsBig5() bool {
	for _, v := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if l := os.Getenv(v); l != "" {
			return strings.Contains(strings.ToLower(l), "big5")
		}
	}
	return false
}

// TermIsBig5 tells whether the terminal takes Big5 by enc, the value of
// -encoding: auto (from the locale), utf-8, big5, or raw for what the
// service keeps (keptBig5), shown and taken as it is.
func TermIsBig5(enc string, keptBig5 bool) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "auto", "":
		return LocaleIsBig5(), nil
	case "utf-8", "utf8":
		return false, nil
	case "big5", "big5-uao", "uao":
		return true, nil
	case "raw":
		return keptBig5, nil
	}
	return false, fmt.Errorf("unknown -encoding %q (auto, utf-8, big5 or raw)", enc)
}
