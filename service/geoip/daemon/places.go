// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"log"
	"net/netip"
	"os"
	"strings"
	"unicode/utf8"

	"bof-site/big5uao"
)

// unnamed is the place of a network listed without a name.
const unnamed = "雲深不知處"

// places are the networks the site has names for (故鄉). The first in the file
// that has an address names it.
type places []place

type place struct {
	net  netip.Prefix
	name string
}

// loadPlaces reads the file at path, in Big5 or UTF-8: on each line a network
// (a.b.c.d/n, or an address) and its name. What follows, and lines that start
// with # or @, are comments.
func loadPlaces(path string) (any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := string(b)
	if !utf8.Valid(b) {
		text = big5uao.Decode(b)
	}
	var ps places
	bad := 0
	for _, l := range strings.Split(text, "\n") {
		f := strings.Fields(l)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") || strings.HasPrefix(f[0], "@") {
			continue
		}
		p, err := netip.ParsePrefix(f[0])
		if err != nil {
			a, err := netip.ParseAddr(f[0])
			if err != nil {
				if bad++; bad <= 5 {
					log.Printf("[geoip.svc] %s: not a network: %q", path, f[0])
				}
				continue
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		name := unnamed
		if len(f) > 1 {
			name = f[1]
		}
		ps = append(ps, place{p.Masked(), name})
	}
	return ps, nil
}

func (ps places) find(ip netip.Addr) string {
	for _, p := range ps {
		if p.net.Contains(ip) {
			return p.name
		}
	}
	return ""
}
