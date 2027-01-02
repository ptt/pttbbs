// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof-site/big5uao"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
)

// makeDB is a MaxMind DB (IPv6, records of 24 bits) of the codes of networks.
func makeDB(nets map[string]string) []byte {
	str := func(s string) string { return string(rune(0x40+len(s))) + s } // below 29 bytes
	num := func(typ string, n uint32) string {
		return typ + string([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
	}
	type node struct {
		to   [2]*node
		data [2]int // its offset + 1
	}
	root := &node{}
	nodes := []*node{root}
	var data bytes.Buffer
	for n, code := range nets {
		p := netip.MustParsePrefix(n)
		at, bits := p.Addr().As16(), p.Bits()
		if p.Addr().Is4() { // as ::a.b.c.d
			at[10], at[11] = 0, 0
			bits += 96
		}
		cur := root
		for i := 0; ; i++ {
			b := at[i/8] >> (7 - i%8) & 1
			if i == bits-1 {
				cur.data[b] = data.Len() + 1
				break
			}
			if cur.to[b] == nil {
				cur.to[b] = &node{}
				nodes = append(nodes, cur.to[b])
			}
			cur = cur.to[b]
		}
		data.WriteString("\xe1" + str("country") + "\xe1" + str("iso_code") + str(code))
	}
	index := map[*node]int{}
	for i, n := range nodes {
		index[n] = i
	}
	var b bytes.Buffer
	for _, n := range nodes {
		for i := range n.to {
			v := len(nodes) // nothing
			if n.to[i] != nil {
				v = index[n.to[i]]
			} else if n.data[i] > 0 {
				v = len(nodes) + 16 + n.data[i] - 1
			}
			b.Write([]byte{byte(v >> 16), byte(v >> 8), byte(v)})
		}
	}
	b.Write(make([]byte, 16))
	b.Write(data.Bytes())
	b.WriteString("\xab\xcd\xefMaxMind.com\xe5" +
		str("node_count") + num("\xc4", uint32(len(nodes))) + str("record_size") + "\xa1\x18" +
		str("ip_version") + "\xa1\x06" + str("database_type") + str("Test") +
		str("binary_format_major") + "\xa1\x02")
	return b.Bytes()
}

var known = map[string]string{"140.112.0.0/16": "TW", "168.95.0.0/16": "TW", "8.8.8.0/24": "US",
	"133.11.0.0/16": "JP", "2001:b000::/20": "TW", "9.9.9.0/24": "ZZ"}

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0755)
	if err := os.WriteFile(path, b, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestLookup(t *testing.T) {
	checkEach = 0
	home := t.TempDir()
	places := string(big5uao.Encode("# 註解 1.2.3.4\n\n@x\n140.112.1.0/24 台大計中 說明\n140.112.0.0/16\t台灣大學\n" +
		"10.0.0.1 某人家\r\n10.0.0.0/8\nbad.example 壞的\n2001:b000::/20 中華電信\n"))
	write(t, PlacesPath(home), []byte(places))
	s := NewServer(PlacesPath(home), CountryPath(home))
	ask := func(ip string) string {
		m, err := s.handle(CmdLookup, &svcrpc.Request{Msg: svcmsg.Fields("ip", ip)})
		if err != nil {
			return err.Error()
		}
		return m.Text("place") + "|" + m.Text("country_code") + "|" + m.Text("country")
	}
	if got := ask("140.112.1.1"); got != "台大計中||" {
		t.Errorf("without countries: %q", got)
	}
	if text, _ := s.status(); !strings.Contains(text, "places: 5 networks") || !strings.Contains(text, "geoip.ctl update") {
		t.Errorf("status: %s", text)
	}
	write(t, CountryPath(home), makeDB(known))
	for ip, want := range map[string]string{
		"140.112.1.1":        "台大計中|TW|臺灣",
		"140.112.2.1":        "台灣大學|TW|臺灣",
		"::ffff:140.112.2.1": "台灣大學|TW|臺灣",
		"10.0.0.1":           "某人家||",
		"10.0.0.2":           "雲深不知處||",
		"2001:b011::1":       "中華電信|TW|臺灣",
		"8.8.8.8":            "|US|美國",
		"9.9.9.9":            "|ZZ|",
		"127.0.0.1":          "||",
		"localhost":          "bad_request: ip",
		"":                   "bad_request: ip",
	} {
		if got := ask(ip); got != want {
			t.Errorf("%s: %q, want %q", ip, got, want)
		}
	}
	// A broken or missing file leaves what was there; a good one is taken.
	write(t, CountryPath(home), []byte("broken"))
	os.Remove(PlacesPath(home))
	if got := ask("140.112.1.1"); got != "台大計中|TW|臺灣" {
		t.Errorf("kept: %q", got)
	}
	write(t, PlacesPath(home), []byte("140.112.0.0/16 台大 (UTF-8)\n"))
	if got := ask("140.112.1.1"); got != "台大|TW|臺灣" {
		t.Errorf("again: %q", got)
	}
}

func TestUpdate(t *testing.T) {
	db, sum := makeDB(known), ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/db":
			w.Write(db)
		case "/sum":
			fmt.Fprintf(w, "%s  country.mmdb\n", sum)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "db", "country.mmdb")
	try := func(what, sumPath, want string) {
		t.Helper()
		if sumPath != "" {
			sumPath = srv.URL + sumPath
		}
		_, err := Update(path, srv.URL+"/db", sumPath)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", what, err, want)
		}
		if _, err := os.Stat(path + ".tmp"); err == nil {
			t.Errorf("%s: left the file made", what)
		}
	}
	try("wrong sum", "/sum", "not the one in")
	try("no sum", "/none", "404")
	if _, err := os.Stat(path); err == nil {
		t.Error("written")
	}
	sum = fmt.Sprintf("%x", sha256.Sum256(db))
	try("good", "/sum", "")
	was, _ := os.ReadFile(path)
	db = []byte("<html>busy</html>")
	try("not a database", "", "invalid")
	db = makeDB(map[string]string{"8.8.8.0/24": "US"})
	try("too little", "", `140.112.1.1 in ""`)
	if now, _ := os.ReadFile(path); !bytes.Equal(was, now) || len(now) == 0 {
		t.Error("replaced by a bad one")
	}
}

func TestServe(t *testing.T) {
	home := t.TempDir()
	write(t, PlacesPath(home), []byte("10.0.0.0/8 here\n"))
	os.Mkdir(filepath.Join(home, "run"), 0755)
	s := NewServer(PlacesPath(home), CountryPath(home))
	if err := s.Listen(SocketPath(home)); err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	defer s.Stop()
	m, err := svcrpc.Call(SocketPath(home), time.Second, CmdLookup, svcmsg.Fields("ip", "10.1.2.3"))
	if err != nil || m.Text("place") != "here" {
		t.Errorf("%v %v", m, err)
	}
}

func TestCountryName(t *testing.T) {
	for code, want := range map[string]string{"TW": "臺灣", "HK": "香港", "MO": "澳門", "JP": "日本", "US": "美國",
		"AU": "澳洲", "KR": "南韓", "XK": "科索沃", "ZZ": "", "": "", "??": ""} {
		if got := countryName(code); got != want {
			t.Errorf("%q: %q, want %q", code, got, want)
		}
	}
}
