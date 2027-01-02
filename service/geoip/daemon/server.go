// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon is geoip.svc: where an address is, by the names the site has
// for networks (故鄉) and a database of countries.
//
//	LOOKUP  ip  -> [place] [country_code] [country]
//
// What is not known is left out. bad_request is for what is no address.
package daemon

import (
	"fmt"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
)

const CmdLookup = "LOOKUP"

func SocketPath(home string) string { return filepath.Join(home, "run", "geoip.svc.sock") }

// Server answers from the files at Places and Country. They are read again
// when they change; one that cannot be read leaves what was there.
type Server struct {
	*svcrpc.Server
	places, country file
}

func NewServer(placesPath, countryPath string) *Server {
	s := &Server{places: file{path: placesPath, load: loadPlaces}, country: file{path: countryPath, load: loadCountries}}
	s.Server = &svcrpc.Server{Name: "geoip.svc", MaxRequest: 4 << 10, Handle: s.handle, Status: s.status}
	s.places.get()
	s.country.get()
	return s
}

// Place is where an address is, as far as it is known.
type Place struct{ Place, CountryCode, Country string }

func (s *Server) Lookup(ip netip.Addr) (p Place) {
	ip = ip.Unmap().WithZone("")
	if ps, ok := s.places.get().(places); ok {
		p.Place = ps.find(ip)
	}
	if c, ok := s.country.get().(*countries); ok {
		p.CountryCode = strings.ToUpper(c.find(ip))
		p.Country = countryName(p.CountryCode)
	}
	return p
}

func (s *Server) handle(cmd string, r *svcrpc.Request) (m svcmsg.Msg, err error) {
	if cmd != CmdLookup {
		return nil, svcrpc.ErrUnknownCommand
	}
	ip, err := netip.ParseAddr(r.Text("ip"))
	if err != nil {
		return nil, &svcrpc.Error{Name: svcrpc.BadRequest, Message: "ip"}
	}
	p := s.Lookup(ip)
	for _, f := range []struct{ key, v string }{
		{"place", p.Place}, {"country_code", p.CountryCode}, {"country", p.Country},
	} {
		if f.v != "" {
			m.Add(f.key, f.v)
		}
	}
	return m, nil
}

func (s *Server) status() (string, svcmsg.Msg) {
	ps, _ := s.places.get().(places)
	text := fmt.Sprintf("places: %d networks (%s)\n", len(ps), s.places.path)
	if c, ok := s.country.get().(*countries); ok {
		text += fmt.Sprintf("countries: %s, made %s (%s)\n", c.db.Metadata.DatabaseType,
			time.Unix(int64(c.db.Metadata.BuildEpoch), 0).Format("2006-01-02"), s.country.path)
	} else {
		text += "countries: none, run geoip.ctl update (" + s.country.path + ")\n"
	}
	return text, nil
}

// file is what load makes of the file at path, made again after it changes.
type file struct {
	path string
	load func(path string) (any, error)

	mu      sync.Mutex
	checked time.Time
	modTime time.Time
	size    int64
	missing bool
	v       any
}

// checkEach is how long a change may go unseen.
var checkEach = 5 * time.Second

func (f *file) get() any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if time.Since(f.checked) < checkEach {
		return f.v
	}
	f.checked = time.Now()
	st, err := os.Stat(f.path)
	if err != nil {
		if !f.missing {
			log.Printf("[geoip.svc] %v", err)
		}
		f.missing = true
		return f.v
	}
	if !f.missing && st.ModTime().Equal(f.modTime) && st.Size() == f.size {
		return f.v
	}
	f.missing, f.modTime, f.size = false, st.ModTime(), st.Size()
	v, err := f.load(f.path)
	if err != nil {
		log.Printf("[geoip.svc] %s: %v", f.path, err)
		return f.v
	}
	log.Printf("[geoip.svc] loaded %s", f.path)
	f.v = v
	return f.v
}
