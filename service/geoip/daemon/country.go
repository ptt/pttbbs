// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	mmdb "github.com/oschwald/maxminddb-golang"
)

// Where geoip.ctl update gets the countries by default: user-country of
// https://github.com/sapics/ip-location-db, made every day, which is in the
// public domain (PDDL). Others do as well if they have country.iso_code, as
// GeoLite2-Country of MaxMind and DB-IP Lite have; see their licenses.
const (
	DefaultURL = "https://github.com/sapics/ip-location-db/releases/download/latest/user-country.mmdb"
	DefaultSum = "https://github.com/sapics/ip-location-db/releases/download/checksum/user-country.mmdb.sha256"
)

// CountryPath is the database of countries; PlacesPath the names of networks.
func CountryPath(home string) string { return filepath.Join(home, "db", "geoip.db", "country.mmdb") }
func PlacesPath(home string) string  { return filepath.Join(home, "etc", "domain_name_query.cidr") }

type countries struct{ db *mmdb.Reader }

func loadCountries(path string) (any, error) {
	// All of it in memory, as the file may be written over.
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseCountries(b)
}

func parseCountries(b []byte) (*countries, error) {
	db, err := mmdb.FromBytes(b)
	if err != nil {
		return nil, err
	}
	return &countries{db}, nil
}

// find gives the code of the country of ip, "" if it is not known.
func (c *countries) find(ip netip.Addr) string {
	var r struct {
		Country struct {
			Code string `maxminddb:"iso_code"`
		} `maxminddb:"country"`
	}
	if c == nil || ip.Is6() && c.db.Metadata.IPVersion == 4 || c.db.Lookup(net.IP(ip.AsSlice()), &r) != nil {
		return ""
	}
	return r.Country.Code
}

// check is for a database just fetched: does it know addresses that have been
// where they are for long?
func (c *countries) check() error {
	for _, a := range []struct{ ip, code string }{
		{"140.112.1.1", "TW"}, {"168.95.1.1", "TW"}, {"8.8.8.8", "US"}, {"133.11.1.1", "JP"},
	} {
		if got := c.find(netip.MustParseAddr(a.ip)); got != a.code {
			return fmt.Errorf("it has %s in %q, not %s", a.ip, got, a.code)
		}
	}
	return nil
}

const maxCountryFile = 256 << 20

func fetch(url string) ([]byte, error) {
	c := http.Client{Timeout: 5 * time.Minute}
	resp, err := c.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxCountryFile+1))
	if err == nil && len(b) > maxCountryFile {
		err = fmt.Errorf("%s: too large", url)
	}
	return b, err
}

// Update fetches the database of countries from url to path, if it is what
// the file at sum ("": none) says and can be used. Else the one there stays.
// It tells when the database was made.
func Update(path, url, sum string) (built time.Time, err error) {
	b, err := fetch(url)
	if err != nil {
		return built, err
	}
	if sum != "" {
		s, err := fetch(sum)
		if err != nil {
			return built, err
		}
		got := sha256.Sum256(b)
		if f := strings.Fields(string(s)); len(f) == 0 || !strings.EqualFold(f[0], hex.EncodeToString(got[:])) {
			return built, fmt.Errorf("%s: not the one in %s", url, sum)
		}
	}
	c, err := parseCountries(b)
	if err == nil {
		err = c.check()
	}
	if err != nil {
		return built, fmt.Errorf("%s: %w", url, err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return built, err
	}
	tmp := path + ".tmp"
	defer os.Remove(tmp)
	if err = os.WriteFile(tmp, b, 0644); err == nil {
		err = os.Rename(tmp, path)
	}
	return time.Unix(int64(c.db.Metadata.BuildEpoch), 0), err
}
