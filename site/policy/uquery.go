// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package policy

import (
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"
)

// Shared limits for uquery login history queries (used by uquery.svc and gw-http).
const (
	UQueryMaxTerms = 16
	UQueryMinYear  = 2000
)

// LoginQuery is a normalized login history query.
type LoginQuery struct {
	Year    int
	MDS     int
	MDE     int
	UserIDs []string
	IPs     []string
	Sort    []string
	Related string
}

var validLoginQueryUserID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,12}$`)

var validLoginQuerySort = map[string]bool{"md": true, "t": true, "ip": true, "userid": true}

func validLoginQueryMD(md int) bool {
	m, d := md/100, md%100
	return m >= 1 && m <= 12 && d >= 1 && d <= 31
}

// NormalizeLoginQuery validates and fills defaults for a login history query.
func NormalizeLoginQuery(q *LoginQuery, now time.Time) error {
	if q.Year == 0 {
		q.Year = now.Year()
	}
	if q.Year < UQueryMinYear || q.Year > now.Year() {
		return fmt.Errorf("bad year %d", q.Year)
	}
	if q.MDS == 0 {
		q.MDS = 101
	}
	if q.MDE == 0 {
		q.MDE = 1231
	}
	if !validLoginQueryMD(q.MDS) || !validLoginQueryMD(q.MDE) || q.MDS > q.MDE {
		return fmt.Errorf("bad days %04d-%04d", q.MDS, q.MDE)
	}

	var ids []string
	seenID := map[string]bool{}
	for _, id := range q.UserIDs {
		id = strings.TrimSpace(id)
		if id == "" || seenID[id] {
			continue
		}
		if !validLoginQueryUserID.MatchString(id) {
			return fmt.Errorf("bad user id %q", id)
		}
		seenID[id] = true
		ids = append(ids, id)
	}
	if len(ids) > UQueryMaxTerms {
		return fmt.Errorf("too many user ids (at most %d)", UQueryMaxTerms)
	}

	var ips []string
	seenIP := map[string]bool{}
	for _, s := range q.IPs {
		s = strings.TrimSpace(s)
		if s == "" || seenIP[s] {
			continue
		}
		ip := net.ParseIP(s).To4()
		if ip == nil {
			return fmt.Errorf("bad IPv4 address %q", s)
		}
		norm := ip.String()
		if seenIP[norm] {
			continue
		}
		seenIP[norm] = true
		ips = append(ips, norm)
	}
	if len(ips) > UQueryMaxTerms {
		return fmt.Errorf("too many IPs (at most %d)", UQueryMaxTerms)
	}
	q.UserIDs, q.IPs = ids, ips
	if len(ids) == 0 && len(ips) == 0 {
		return fmt.Errorf("a login query needs user ids or IPs")
	}

	var sortCols []string
	for _, c := range q.Sort {
		c = strings.ToLower(strings.TrimSpace(c))
		if !validLoginQuerySort[c] {
			return fmt.Errorf("bad sort column %q", c)
		}
		sortCols = append(sortCols, c)
	}
	if len(sortCols) == 0 {
		sortCols = []string{"md", "t"}
	}
	q.Sort = sortCols

	q.Related = strings.ToLower(strings.TrimSpace(q.Related))
	switch q.Related {
	case "", "0", "none":
		q.Related = ""
	case "sameip":
	default:
		return fmt.Errorf("bad related %q", q.Related)
	}
	return nil
}
