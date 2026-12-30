// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"cmp"
	"encoding/binary"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type ipRange struct{ from, to uint32 }

// banList is etc/banip.conf, read again when it changes.
type banList struct {
	mu      sync.Mutex
	checked time.Time
	loaded  time.Time // mtime
	ranges  []ipRange // in order, none within or next to another
}

// IPBanned tells whether the BBS refuses connections from ip (IPv4 only).
func (s *Reader) IPBanned(ip string) bool {
	v, ok := parseIPv4(ip)
	if !ok {
		return false
	}
	l := &s.bans
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); now.Sub(l.checked) >= time.Second {
		l.checked = now
		file := filepath.Join(s.home, "etc", "banip.conf")
		var mtime time.Time
		if st, err := os.Stat(file); err == nil {
			mtime = st.ModTime()
		}
		if !mtime.Equal(l.loaded) {
			data, err := os.ReadFile(file)
			if err == nil || mtime.IsZero() {
				l.ranges, l.loaded = parseBans(string(data)), mtime
			}
		}
	}
	return inRanges(l.ranges, v)
}

func inRanges(rs []ipRange, ip uint32) bool {
	i, found := slices.BinarySearchFunc(rs, ip, func(r ipRange, ip uint32) int { return cmp.Compare(r.from, ip) })
	return found || i > 0 && ip <= rs[i-1].to
}

// parseBans gives the addresses of load_banip_list(): lines with nothing
// but addresses. The other lines are what the banned are told.
func parseBans(text string) []ipRange {
	var rs []ipRange
	for _, line := range strings.Split(text, "\n") {
		of, _ := parseBanLine(line)
		rs = append(rs, of...)
	}
	slices.SortFunc(rs, func(a, b ipRange) int { return cmp.Compare(a.from, b.from) })
	out := rs[:0]
	for _, r := range rs {
		if n := len(out); n > 0 && uint64(r.from) <= uint64(out[n-1].to)+1 {
			out[n-1].to = max(out[n-1].to, r.to)
			continue
		}
		out = append(out, r)
	}
	return out
}

func parseBanLine(line string) (rs []ipRange, ok bool) {
	line, _, _ = strings.Cut(line, "#")
	for _, w := range strings.Fields(line) {
		r, ok := parseIPRange(w)
		if !ok {
			return nil, false
		}
		rs = append(rs, r)
	}
	return rs, true
}

// SuspectBans gives the lines (from 1) of a banip.conf that start as an
// address does but ban nobody: likely a typing error.
func SuspectBans(text string) (lines []int) {
	for i, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		if _, ok := parseBanLine(s); !ok && s[0] >= '0' && s[0] <= '9' {
			lines = append(lines, i+1)
		}
	}
	return lines
}

// parseIPRange takes 1.2.3.4, 1.2.3.0/24, 1.2.3.4-1.2.3.9, 1.2.3.4-9 and
// 1.2.*.*.
func parseIPRange(s string) (r ipRange, ok bool) {
	if a, bits, cut := strings.Cut(s, "/"); cut {
		n := atoi(bits)
		ip, ok := parseIPv4(a)
		if !ok || n < 0 || n > 32 {
			return r, false
		}
		host := uint32(uint64(1)<<(32-n) - 1)
		return ipRange{ip &^ host, ip | host}, true
	}
	if a, b, cut := strings.Cut(s, "-"); cut {
		if r.from, ok = parseIPv4(a); !ok {
			return r, false
		}
		if strings.Contains(b, ".") {
			if r.to, ok = parseIPv4(b); !ok {
				return r, false
			}
		} else if n := atoi(b); n < 0 || n > 255 {
			return r, false
		} else {
			r.to = r.from&^0xff | uint32(n)
		}
		return ipRange{min(r.from, r.to), max(r.from, r.to)}, true
	}
	if r.from, ok = parseIPv4(strings.ReplaceAll(s, "*", "0")); !ok {
		return r, false
	}
	r.to, ok = parseIPv4(strings.ReplaceAll(s, "*", "255"))
	return r, ok
}

func parseIPv4(s string) (uint32, bool) {
	a, err := netip.ParseAddr(s)
	if err != nil || !a.Is4() {
		return 0, false
	}
	b := a.As4()
	return binary.BigEndian.Uint32(b[:]), true
}

// atoi is that of C: the digits that s starts with.
func atoi(s string) int {
	neg := strings.HasPrefix(s, "-")
	n := 0
	for _, c := range strings.TrimLeft(s, "+-") {
		if c < '0' || c > '9' || n > 1<<20 {
			break
		}
		n = n*10 + int(c-'0')
	}
	if neg {
		return -n
	}
	return n
}
