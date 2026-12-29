// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// stash.svc keeps flat (root, name) -> value entries for person:<id>,
// community:<id>, and site roots in $BBSHOME/db/stash.db/.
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

	"bof/service/stash/daemon"
	"bof/service/stash/store"
	"bof/lib/svcconf"
)

var defaultBBSHome = "/home/bbs"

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
	conf, confErr := svcconf.Load(homeOf(os.Args[1:]), "stash.svc", os.Args[1:], nil)
	flag.String("conf", conf.Path, "config file (default: $BBSHOME/etc/stash.svc.conf; none: no file)")
	flag.String("c", conf.Path, "same as -conf")
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	logPath := flag.String("log", "", "log file (default: $BBSHOME/log/stash.svc.log)")
	debug := flag.Bool("D", false, "debug: stay in the foreground, log to stdout")
	daemonize := flag.Bool("d", true, "daemonize")
	verbose := flag.Bool("v", false, "log each request")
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
			fmt.Fprintf(os.Stderr, "[stash.svc] %s is in use by another instance\n", sock)
			os.Exit(1)
		}
		if err := forkDaemon(); err != nil {
			fmt.Fprintf(os.Stderr, "[stash.svc] daemonize: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if !*debug {
		if *logPath == "" {
			*logPath = filepath.Join(*bbsHome, "log", "stash.svc.log")
		}
		_ = os.MkdirAll(filepath.Dir(*logPath), 0755)
		if f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			log.SetOutput(f)
			defer f.Close()
		}
	}

	st, err := store.Open(store.Path(*bbsHome), store.Options{})
	if err != nil {
		log.Fatalf("[stash.svc] open %s: %v", store.Path(*bbsHome), err)
	}
	srv := daemon.NewServer(st)
	srv.Verbose = *verbose || *debug
	if err := srv.Listen(sock); err != nil {
		_ = st.Close()
		log.Fatalf("[stash.svc] %v", err)
	}
	if confErr != nil {
		log.Printf("[stash.svc] config %s: %v", conf.Path, confErr)
	} else if conf.Loaded {
		log.Printf("[stash.svc] config %s", conf.Path)
	}
	log.Printf("[stash.svc] listening on %s, database %s", sock, store.Path(*bbsHome))

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		log.Printf("[stash.svc] shutting down")
		srv.Stop()
	}()
	srv.Serve()
	_ = st.Close()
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
