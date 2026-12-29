// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"bof-site/cbbs"
	"bof-site/siteconst"
	"bof/lib/svcconf"
	"bof/lib/svcmain"
	"bof/lib/svcrpc"
	"bof/service/friend/daemon"
	"bof/siteapi"
)

type site struct {
	*cbbs.SHMClient
	*cbbs.UserResolver
}

func (site) PersonSHMReady() bool { return cbbs.PersonSHMReady() }

// attachSite gives nil if there is no BBS running at bbsHome.
func attachSite(bbsHome string) daemon.Site {
	if _, err := os.Stat(filepath.Join(bbsHome, ".BRD")); bbsHome == "" || err != nil {
		return nil
	}
	c, err := cbbs.AttachSHM()
	if err != nil {
		log.Printf("[friend.svc] Warning: failed to attach SHM: %v", err)
		return nil
	}
	return site{c, cbbs.NewUserResolver(c)}
}

func main() {
	siteapi.SiteLimits = siteconst.Limits()
	bbsHome := os.Getenv("BBSHOME")
	if bbsHome == "" {
		bbsHome = cbbs.BBSHome()
	}

	var verbose svcmain.Verbose

	defaultReconcile := 1 * time.Hour
	defaultUIDTag := true

	logPath := flag.String("log", "", "Path to log file (default: $BBSHOME/log/friend.svc.log)")
	debugMode := flag.Bool("D", false, "Enable debug mode (log directly to stdout)")
	flag.BoolVar(debugMode, "debug", false, "Enable debug mode (alias for -D)")
	daemonize := flag.Bool("d", true, "Daemonize mode (fork and exit 0 after setup ok)")
	maxProcs := flag.Int("maxprocs", 2, "GOMAXPROCS limit (default: 2)")
	maxThreads := flag.Int("maxthreads", 1000, "Max OS threads limit (default: 1000)")
	gcPercent := flag.Int("gcpercent", 50, "GC percent target (default: 50)")
	reconcileInterval := flag.Duration("reconcile-interval", defaultReconcile, "Interval for periodic session reconciliation (default: 1h). Set to 0 to disable.")
	flag.DurationVar(reconcileInterval, "reconcile", defaultReconcile, "Alias for -reconcile-interval")
	enableUIDTag := flag.Bool("uid-tag", defaultUIDTag, "Pack 6-bit uid_tag in friend_online[18..23] (default: true)")
	flag.Var(&verbose, "v", "Verbose mode (can be specified multiple times, e.g. -v -v or -vv)")
	flag.Var(&verbose, "verbose", "Alias for -v")

	os.Args = append([]string{os.Args[0]}, svcconf.ExpandVerbose(os.Args[1:])...)
	flag.Parse()

	reconcileFlagSet := false
	uidTagFlagSet := false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "reconcile", "reconcile-interval":
			reconcileFlagSet = true
		case "uid-tag":
			uidTagFlagSet = true
		}
	})

	if *debugMode {
		*daemonize = false
		verbose += 10
	}

	socketPath := filepath.Join(bbsHome, "run", "friend.svc.sock")

	if *daemonize {
		if svcrpc.IsSocketOccupied(socketPath) {
			fmt.Fprintf(os.Stderr, "[friend.svc] Error: UNIX domain socket %s is already occupied by another instance\n", socketPath)
			os.Exit(1)
		}

		if err := svcmain.ForkDaemon(svcmain.ForkOptions{}); err != nil {
			fmt.Fprintf(os.Stderr, "[friend.svc] Failed to daemonize: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("[friend.svc] Starting PTT BBS Friend Service in background...\n")
		os.Exit(0)
	}

	if *logPath == "" {
		*logPath = filepath.Join(bbsHome, "log", "friend.svc.log")
	}

	if *maxProcs > 0 {
		runtime.GOMAXPROCS(*maxProcs)
	}
	if *maxThreads > 0 {
		debug.SetMaxThreads(*maxThreads)
	}
	if *gcPercent > 0 {
		debug.SetGCPercent(*gcPercent)
	}

	log.SetFlags(log.LstdFlags)

	// Print startup banner so stdout receives startup feedback when running directly or in debug
	fmt.Printf("[friend.svc] Starting PTT BBS Friend Service...\n")
	fmt.Printf("[friend.svc] BBSHOME: %s, Log: %s\n", bbsHome, *logPath)
	fmt.Printf("[friend.svc] Performance settings: GOMAXPROCS=%d, MaxThreads=%d, GCPercent=%d, ReconcileInterval=%v, UIDTag=%v, Verbose=%d\n", runtime.GOMAXPROCS(0), *maxThreads, *gcPercent, *reconcileInterval, *enableUIDTag, int(verbose))

	if *debugMode {
		log.SetOutput(os.Stdout)
		log.Printf("[friend.svc] Debug mode enabled (-D/-debug): logging directly to stdout (Verbose=%d)", int(verbose))
	} else {
		// Configure logger to write to log file for all subsequent operational logs
		if _, err := svcmain.OpenLog(*logPath); err == nil {
			// Write startup banner to log file as well
			log.Printf("[friend.svc] Starting PTT BBS Friend Service...")
			log.Printf("[friend.svc] BBSHOME: %s, Log: %s", bbsHome, *logPath)
			log.Printf("[friend.svc] Performance settings: GOMAXPROCS=%d, MaxThreads=%d, GCPercent=%d, ReconcileInterval=%v, UIDTag=%v, Verbose=%d", runtime.GOMAXPROCS(0), *maxThreads, *gcPercent, *reconcileInterval, *enableUIDTag, int(verbose))
		} else {
			log.Printf("[friend.svc] Warning: failed to open log file %s: %v", *logPath, err)
		}
	}

	service, err := daemon.NewService(daemon.Config{
		BBSHome: bbsHome, Socket: socketPath, Site: attachSite(bbsHome), Lists: lists{bbsHome},
	})
	if err != nil {
		log.Fatalf("[friend.svc] Failed to initialize Friend Service: %v", err)
	}

	service.SetVerbose(int(verbose))
	if reconcileFlagSet {
		service.SetReconcileInterval(*reconcileInterval)
	}
	if uidTagFlagSet {
		service.SetEnableUIDTag(*enableUIDTag)
	}

	svcmain.OnSignal(func(sig os.Signal) {
		log.Printf("[friend.svc] Received signal %v, shutting down...", sig)
		service.Stop()
	})

	if err := service.Start(); err != nil {
		log.Fatalf("[friend.svc] Service stopped with error: %v", err)
	}
	log.Printf("[friend.svc] Friend Service terminated.")
}
