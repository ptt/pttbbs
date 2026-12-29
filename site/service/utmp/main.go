// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bof-site/cbbs"
	"bof/lib/svcconf"
	"bof-site/service/utmp/daemon"
)

type verboseValue int

func (v *verboseValue) String() string {
	return fmt.Sprintf("%d", int(*v))
}

func (v *verboseValue) Set(s string) error {
	if s == "true" {
		*v++
		return nil
	}
	if s == "false" {
		return nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		*v = verboseValue(n)
		return nil
	}
	count := 0
	for _, r := range s {
		if r == 'v' || r == 'V' {
			count++
		} else {
			return fmt.Errorf("invalid verbose value: %s", s)
		}
	}
	if count > 0 {
		*v += verboseValue(count)
		return nil
	}
	return nil
}

func (v *verboseValue) IsBoolFlag() bool {
	return true
}

// utmpFix takes durations without a unit as shmctl did: microseconds if
// 100000 or more, else seconds.
func utmpFix(key, val string) string {
	if key != "interval" && key != "fix-interval" {
		return val
	}
	n, err := strconv.Atoi(val)
	if err != nil {
		return val
	}
	if n >= 100000 {
		return fmt.Sprintf("%dus", n)
	}
	return fmt.Sprintf("%ds", n)
}

func forkDaemon(cliArgs []string) error {
	execPath, err := os.Executable()
	if err != nil {
		execPath = os.Args[0]
	}

	var args []string
	for _, arg := range cliArgs {
		if arg == "-d" || strings.HasPrefix(arg, "-d=") || arg == "--d" || strings.HasPrefix(arg, "--d=") {
			continue
		}
		args = append(args, arg)
	}
	args = append(args, "-d=false")

	cmd := exec.Command(execPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil

	return cmd.Start()
}

func main() {
	bbsHome := os.Getenv("BBSHOME")
	if bbsHome == "" {
		bbsHome = bbs.BBSHome()
	}

	rawArgs := os.Args[1:]

	conf, err := svcconf.Load(bbsHome, "utmp.svc", rawArgs, utmpFix)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[utmp.svc] Warning: failed to read config %s: %v\n", conf.Path, err)
	}
	confPath, configArgs := conf.Path, conf.Args
	var loadedConf string
	if conf.Loaded {
		loadedConf = conf.Path
	}

	var verbose verboseValue

	confFlag := flag.String("conf", confPath, "Path to configuration file")
	flag.StringVar(confFlag, "c", confPath, "Alias for -conf")
	logPath := flag.String("log", "", "Path to log file (default: $BBSHOME/log/utmp.svc.log)")
	debugMode := flag.Bool("D", false, "Enable debug mode (log directly to stdout)")
	flag.BoolVar(debugMode, "debug", false, "Enable debug mode (alias for -D)")
	daemonize := flag.Bool("d", true, "Daemonize mode (fork and exit 0 after setup ok)")
	maxProcs := flag.Int("maxprocs", 2, "GOMAXPROCS limit (default: 2)")
	maxThreads := flag.Int("maxthreads", 1000, "Max OS threads limit (default: 1000)")
	gcPercent := flag.Int("gcpercent", 50, "GC percent target (default: 50)")
	interval := flag.Duration("interval", 1*time.Second, "Update interval for sortutmp (default: 1s)")
	niceVal := flag.Int("nice", -10, "OS nice priority level for utmp daemon (default: -10)")
	fixInterval := flag.Duration("fix-interval", 0, "Periodic utmpfix interval (default: 0 / disabled)")
	flag.Var(&verbose, "v", "Verbose mode (can be specified multiple times, e.g. -v -v or -vv)")
	flag.Var(&verbose, "verbose", "Alias for -v")

	cliArgs := svcconf.ExpandVerbose(rawArgs)
	allArgs := append(configArgs, cliArgs...)
	os.Args = append([]string{os.Args[0]}, allArgs...)
	flag.Parse()

	if *debugMode {
		*daemonize = false
		verbose += 10
	}

	socketPath := filepath.Join(bbsHome, "run", "utmp.svc.sock")

	if *daemonize {
		if daemon.IsSocketOccupied(socketPath) {
			fmt.Fprintf(os.Stderr, "[utmp.svc] Error: UNIX domain socket %s is already occupied by another instance\n", socketPath)
			os.Exit(1)
		}

		if err := forkDaemon(cliArgs); err != nil {
			fmt.Fprintf(os.Stderr, "[utmp.svc] Failed to daemonize: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("[utmp.svc] Starting PTT BBS UTMP Service in background...\n")
		os.Exit(0)
	}

	// Try to set OS nice level if requested
	if *niceVal != 0 {
		if err := syscall.Setpriority(syscall.PRIO_PROCESS, 0, *niceVal); err != nil {
			if *debugMode || verbose > 0 {
				log.Printf("[utmp.svc] Notice: failed to set nice %d: %v (requires root or CAP_SYS_NICE)", *niceVal, err)
			}
		} else {
			if *debugMode || verbose > 0 {
				log.Printf("[utmp.svc] OS priority set to nice %d successfully", *niceVal)
			}
		}
	}

	if *logPath == "" {
		*logPath = filepath.Join(bbsHome, "log", "utmp.svc.log")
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

	fmt.Printf("[utmp.svc] Starting PTT BBS UTMP Service...\n")
	fmt.Printf("[utmp.svc] BBSHOME: %s, Config: %s, Log: %s\n", bbsHome, loadedConf, *logPath)
	fmt.Printf("[utmp.svc] Settings: Interval=%v, Nice=%d, GOMAXPROCS=%d, FixInterval=%v\n",
		*interval, *niceVal, runtime.GOMAXPROCS(0), *fixInterval)

	if *debugMode {
		log.SetOutput(os.Stdout)
		log.Printf("[utmp.svc] Debug mode enabled: logging directly to stdout (Verbose=%d)", int(verbose))
	} else {
		if err := os.MkdirAll(filepath.Dir(*logPath), 0755); err == nil {
			logFile, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
			if err == nil {
				log.SetOutput(logFile)
				log.Printf("[utmp.svc] Starting PTT BBS UTMP Service...")
				log.Printf("[utmp.svc] BBSHOME: %s, Config: %s, Log: %s", bbsHome, loadedConf, *logPath)
				log.Printf("[utmp.svc] Settings: Interval=%v, Nice=%d, GOMAXPROCS=%d, FixInterval=%v",
					*interval, *niceVal, runtime.GOMAXPROCS(0), *fixInterval)
			}
		}
	}

	// Attach and reuse the utmp SHM if compatible, else make a new one.
	if _, err := bbs.AttachSHM(); err != nil {
		log.Printf("[utmp.svc] No SHM (%v): utmp SHM not made", err)
	} else if err := bbs.MakeUtmpSHM(); err != nil {
		log.Fatalf("[utmp.svc] %v", err)
	} else {
		log.Printf("[utmp.svc] utmp SHM ready")
	}

	var opts []daemon.ServiceOption
	opts = append(opts, daemon.WithInterval(*interval))
	opts = append(opts, daemon.WithVerbose(int(verbose)))
	if *fixInterval > 0 {
		opts = append(opts, daemon.WithFixInterval(*fixInterval))
	}

	service, err := daemon.NewService(bbsHome, socketPath, opts...)
	if err != nil {
		log.Fatalf("[utmp.svc] Failed to initialize UTMP Service: %v", err)
	}

	stopped := make(chan struct{})
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		sig := <-sigCh
		log.Printf("[utmp.svc] Received signal %v, shutting down...", sig)
		service.Stop()
		close(stopped)
	}()

	if err := service.Start(); err != nil {
		log.Fatalf("[utmp.svc] Service stopped with error: %v", err)
	}
	<-stopped // Start returns once Stop closed the listener; let Stop finish.
}
