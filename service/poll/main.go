// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// poll.svc keeps the board polls (mbbsd/poll.c with CONFIG_POLL_SVC) in
// $BBSHOME/db/poll.db/, closes each when its time is up, and runs
// bin/pollreport to post the reports.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"pttbbs/poll/daemon"
	"pttbbs/poll/store"
	"pttbbs/svcconf"
)

// defaultBBSHome is set by the Makefile (BBSHOME of pttbbs.conf).
var defaultBBSHome = "/home/bbs"

// homeOf is the BBSHOME of -bbshome in args, else $BBSHOME, else as built.
func homeOf(args []string) string {
	for i, a := range args {
		if (a == "-bbshome" || a == "--bbshome") && i+1 < len(args) {
			return args[i+1]
		}
		if k, v, ok := strings.Cut(a, "="); ok && (k == "-bbshome" || k == "--bbshome") {
			return v
		}
	}
	if h := os.Getenv("BBSHOME"); h != "" {
		return h
	}
	return defaultBBSHome
}

func main() {
	conf, confErr := svcconf.Load(homeOf(os.Args[1:]), "poll.svc", os.Args[1:], nil)
	flag.String("conf", conf.Path, "config file (default: $BBSHOME/etc/poll.svc.conf; none: no file)")
	flag.String("c", conf.Path, "same as -conf")
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	logPath := flag.String("log", "", "log file (default: $BBSHOME/log/poll.svc.log)")
	debug := flag.Bool("D", false, "debug: stay in the foreground, log to stdout")
	daemonize := flag.Bool("d", true, "daemonize")
	verbose := flag.Bool("v", false, "log each request")
	reportCmd := flag.String("report-cmd", "", "posts the reports of closed polls (default: $BBSHOME/bin/pollreport; none: no reports)")
	flag.CommandLine.Parse(append(conf.Args, os.Args[1:]...))

	if *bbsHome == "" {
		*bbsHome = homeOf(nil)
	}
	sock := daemon.SocketPath(*bbsHome)
	if *debug {
		*daemonize = false
	}
	if *daemonize {
		if daemon.IsSocketOccupied(sock) {
			fmt.Fprintf(os.Stderr, "[poll.svc] %s is in use by another instance\n", sock)
			os.Exit(1)
		}
		if err := forkDaemon(); err != nil {
			fmt.Fprintf(os.Stderr, "[poll.svc] daemonize: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if !*debug {
		if *logPath == "" {
			*logPath = filepath.Join(*bbsHome, "log", "poll.svc.log")
		}
		os.MkdirAll(filepath.Dir(*logPath), 0755)
		if f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			log.SetOutput(f)
			defer f.Close()
		}
	}

	st, err := store.Open(store.Path(*bbsHome))
	if err != nil {
		log.Fatalf("[poll.svc] open %s: %v", store.Path(*bbsHome), err)
	}
	srv := daemon.NewServer(st)
	srv.Verbose = *verbose || *debug
	switch *reportCmd {
	case "":
		srv.ReportCmd = filepath.Join(*bbsHome, "bin", "pollreport")
	case "none":
	default:
		srv.ReportCmd = *reportCmd
	}
	srv.ReportDir = *bbsHome
	srv.BackupDir = filepath.Join(store.Dir(*bbsHome), "backup")
	if err := srv.Listen(sock); err != nil {
		st.Close()
		log.Fatalf("[poll.svc] %v", err)
	}
	if confErr != nil {
		log.Printf("[poll.svc] config %s: %v", conf.Path, confErr)
	} else if conf.Loaded {
		log.Printf("[poll.svc] config %s", conf.Path)
	}
	log.Printf("[poll.svc] listening on %s, database %s", sock, store.Path(*bbsHome))

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		log.Printf("[poll.svc] shutting down")
		srv.Stop()
	}()
	go srv.CloseDue()
	go srv.Report()
	srv.Serve()
	st.Close()
}

func forkDaemon() error {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	var args []string
	for _, a := range os.Args[1:] {
		if a == "-d" || strings.HasPrefix(a, "-d=") || a == "--d" || strings.HasPrefix(a, "--d=") {
			continue
		}
		args = append(args, a)
	}
	cmd := exec.Command(exe, append(args, "-d=false")...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}
