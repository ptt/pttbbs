// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// geoip.ctl asks geoip.svc where addresses are, and gets its database of
// countries.
package main

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"bof-site/term"
	"bof/lib/svcconf"
	"bof/lib/svcctl"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"pttbbs/geoip/daemon"
)

var defaultBBSHome = "/home/bbs"

const usage = `Usage: geoip.ctl [-bbshome dir] [-socket path]%s <command> [args...]

Commands:
  lookup <ip>...   Where each is: its place (etc/domain_name_query.cidr), the
                   code of its country and the name of it ("-": not known)
  update [-url URL] [-sha256-url URL]
                   Get the database of countries, for a monthly cron. It is
                   used at once. By default from country-url of
                   etc/geoip.svc.conf, or user-country of ip-location-db
  status           What it has loaded
  %s
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	hook := term.OutputHook(false, "")
	fs := flag.NewFlagSet("geoip.ctl", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintf(stderr, usage, hook.UsageFlags, svcctl.CommonUsage) }
	home := fs.String("bbshome", cmp.Or(os.Getenv("BBSHOME"), defaultBBSHome), "BBS home")
	sock := fs.String("socket", "", "socket of geoip.svc")
	enc := hook.RegisterFlag(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	out, err := hook.Open(enc)
	if err != nil {
		fmt.Fprintln(stderr, "geoip.ctl:", err)
		return 2
	}
	stdout = out.Writer(stdout)
	if *sock == "" {
		*sock = daemon.SocketPath(*home)
	}
	if args = fs.Args(); len(args) == 0 {
		fs.Usage()
		return 2
	}
	if code, done := svcctl.Common(svcctl.Options{Name: "geoip.svc", Socket: *sock, Ping: svcrpc.Ping}, args); done {
		return code
	}
	switch args[0] {
	case "lookup":
		err = lookup(*sock, args[1:], stdout)
	case "update":
		err = update(*home, args[1:], stdout, stderr)
	case "status":
		var m svcmsg.Msg
		if m, err = svcrpc.Call(*sock, 5*time.Second, "STATUS", nil); err == nil {
			fmt.Fprintln(stdout, strings.TrimRight(m.Text("text"), "\n"))
		}
	default:
		fs.Usage()
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "geoip.ctl:", err)
		return 1
	}
	return 0
}

func lookup(sock string, ips []string, stdout io.Writer) error {
	if len(ips) == 0 {
		return fmt.Errorf("lookup: no address given")
	}
	for _, ip := range ips {
		m, err := svcrpc.Call(sock, 5*time.Second, daemon.CmdLookup, svcmsg.Fields("ip", ip))
		if err != nil {
			return fmt.Errorf("%s: %w", ip, err)
		}
		fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\n", ip, cmp.Or(m.Text("place"), "-"),
			cmp.Or(m.Text("country_code"), "-"), cmp.Or(m.Text("country"), "-"))
	}
	return nil
}

func update(home string, args []string, stdout, stderr io.Writer) error {
	url, sum, path := daemon.DefaultURL, daemon.DefaultSum, daemon.CountryPath(home)
	conf, err := svcconf.Load(home, "geoip.svc", nil, nil)
	if err != nil {
		return err
	}
	for _, a := range conf.Args {
		k, v, _ := strings.Cut(a, "=")
		switch k {
		case "-country-url":
			url, sum = v, ""
		case "-country":
			path = v
		}
	}
	for _, a := range conf.Args {
		if v, ok := strings.CutPrefix(a, "-country-sha256-url="); ok {
			sum = v
		}
	}
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	u := fs.String("url", "", "a MaxMind DB of countries (instead of the one set; not checked without -sha256-url)")
	s := fs.String("sha256-url", "", "its checksum, as sha256sum writes it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *u != "" {
		url, sum = *u, ""
	}
	sum = cmp.Or(*s, sum)
	built, err := daemon.Update(path, url, sum)
	if err != nil {
		return fmt.Errorf("%w (kept the one there)", err)
	}
	fmt.Fprintf(stdout, "%s: made %s\n", path, built.Format("2006-01-02"))
	return nil
}
