// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// Whether the domain of an email takes mail: codes mailed to domains that
// cannot (typos, parked or dead domains) bounce or hit spam traps, which
// hurts the site's sending reputation (blocklists such as Spamhaus CSS).

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"
)

// MXChecker tells whether a domain has MX records other than the null MX
// (RFC 7505). A lookup failing otherwise (timeout, SERVFAIL) counts as
// yes, so that a DNS outage refuses nobody.
type MXChecker struct {
	Lookup  func(ctx context.Context, domain string) ([]*net.MX, error) // nil: the system resolver
	Timeout time.Duration                                               // 0: 5 seconds
	Now     func() time.Time                                            // nil: time.Now

	mu    sync.Mutex
	cache map[string]mxEntry
}

type mxEntry struct {
	ok      bool
	expires time.Time
}

const (
	mxGoodFor = time.Hour        // a domain found taking mail
	mxBadFor  = 10 * time.Minute // a domain found not to
	mxMaxKept = 10000
)

// NewResolverLookup looks up MX records at the DNS server addr
// (host:port), or the system's when addr is empty.
func NewResolverLookup(addr string) func(context.Context, string) ([]*net.MX, error) {
	r := net.DefaultResolver
	if addr != "" {
		r = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		}}
	}
	return r.LookupMX
}

// HasMX tells whether the domain of email takes mail.
func (c *MXChecker) HasMX(email string) bool {
	domain := strings.ToLower(strings.TrimSuffix(email[strings.LastIndexByte(email, '@')+1:], "."))
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	c.mu.Lock()
	if e, ok := c.cache[domain]; ok && now.Before(e.expires) {
		c.mu.Unlock()
		return e.ok
	}
	c.mu.Unlock()

	lookup, timeout := c.Lookup, c.Timeout
	if lookup == nil {
		lookup = net.DefaultResolver.LookupMX
	}
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	mxs, err := lookup(ctx, domain)
	var dnsErr *net.DNSError
	if err != nil && !(errors.As(err, &dnsErr) && dnsErr.IsNotFound) {
		return true // not known: not kept either
	}
	ok := false
	for _, mx := range mxs {
		ok = ok || strings.TrimSuffix(mx.Host, ".") != ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cache == nil || len(c.cache) >= mxMaxKept {
		c.cache = map[string]mxEntry{}
	}
	ttl := mxBadFor
	if ok {
		ttl = mxGoodFor
	}
	c.cache[domain] = mxEntry{ok, now.Add(ttl)}
	return ok
}
