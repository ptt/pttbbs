// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// bof.svc is the logic of the BBS as a service. See README.md.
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

	"bof-site/service/bof/bbs"
	"bof/service/bof/flow"
	"bof/service/bof/rpc"
	personclient "bof/service/person/client"
	"bof/service/poll/client"
	"bof/lib/svcconf"
)

// defaultBBSHome is set by the Makefile. libbof has the same built in, so
// unlike other services there is no -bbshome.
var defaultBBSHome = "/home/bbs"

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

func main() {
	home := defaultBBSHome
	conf, confErr := svcconf.Load(home, "bof.svc", os.Args[1:], nil)
	flag.String("conf", conf.Path, "config file (default: $BBSHOME/etc/bof.svc.conf; none: no file)")
	flag.String("c", conf.Path, "same as -conf")
	logPath := flag.String("log", "", "log file (default: $BBSHOME/log/bof.svc.log)")
	debug := flag.Bool("D", false, "debug: stay in the foreground, log to stdout")
	daemonize := flag.Bool("d", true, "daemonize")
	verbose := flag.Bool("v", false, "log each request")
	flag.CommandLine.Parse(append(conf.Args, os.Args[1:]...))

	sock := rpc.SocketPath(home)
	if *daemonize && !*debug {
		if rpc.IsSocketOccupied(sock) {
			fmt.Fprintf(os.Stderr, "[bof.svc] %s is in use by another instance\n", sock)
			os.Exit(1)
		}
		if err := forkDaemon(); err != nil {
			fmt.Fprintf(os.Stderr, "[bof.svc] daemonize: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if !*debug {
		if *logPath == "" {
			*logPath = filepath.Join(home, "log", "bof.svc.log")
		}
		os.MkdirAll(filepath.Dir(*logPath), 0755)
		if f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			log.SetOutput(f)
			defer f.Close()
		}
	}
	if confErr != nil {
		log.Fatalf("[bof.svc] config %s: %v", conf.Path, confErr)
	}

	if _, err := bbs.Open(); err != nil { // enters BBSHOME
		log.Fatalf("[bof.svc] %v", err)
	}
	srv := rpc.New(&flow.Flows{
		BBS:      bbs.BBS{},
		Polls:    &client.Client{SockPath: filepath.Join(home, "run", "poll.svc.sock")},
		RegForms: personclient.New(personclient.SocketPath(home)),
	})
	srv.Verbose = *verbose || *debug
	if err := srv.Listen(sock); err != nil {
		log.Fatalf("[bof.svc] %v", err)
	}
	log.Printf("[bof.svc] listening on %s", sock)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		srv.Stop()
	}()
	srv.Serve()
	log.Printf("[bof.svc] stopped")
}
