// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package svcmain holds the start-up boilerplate shared by services:
// resolving the home directory, loading flag configs via svcconf,
// daemonizing, opening the log file, counting -v flags, and handling
// SIGINT/SIGTERM.
package svcmain

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bof/lib/svcconf"
	"bof/lib/svcrpc"
)

// HomeOf returns the directory named by -<flagName> in args, else the value
// of envVar, else defaultHome.
func HomeOf(args []string, flagName, envVar, defaultHome string) string {
	if flagName != "" {
		single, double := "-"+flagName, "--"+flagName
		for i, a := range args {
			if (a == single || a == double) && i+1 < len(args) {
				return args[i+1]
			}
			if k, v, ok := strings.Cut(a, "="); ok && (k == single || k == double) {
				return v
			}
		}
	}
	if envVar != "" {
		if h := os.Getenv(envVar); h != "" {
			return h
		}
	}
	return defaultHome
}

// StripDaemonFlags returns args with -d / --d flags removed and -d=false
// appended, ready for re-executing as a daemon child.
func StripDaemonFlags(args []string) []string {
	res := make([]string, 0, len(args)+1)
	for _, a := range args {
		if a == "-d" || strings.HasPrefix(a, "-d=") || a == "--d" || strings.HasPrefix(a, "--d=") {
			continue
		}
		res = append(res, a)
	}
	return append(res, "-d=false")
}

// ForkOptions controls ForkDaemon.
type ForkOptions struct {
	// Args to pass to the child; defaults to os.Args[1:] when nil.
	Args []string
	// LogPath, if non-empty, receives the child's stdout and stderr.
	LogPath string
	// WaitSocket, if non-empty, waits until the child listens on this socket.
	WaitSocket string
	// WaitTimeout bounds waiting for WaitSocket (0: wait indefinitely).
	WaitTimeout time.Duration
	// SlowAfter, if positive with WaitSocket, calls OnSlow once after waiting
	// this long.
	SlowAfter time.Duration
	OnSlow    func()
}

// ForkDaemon re-executes the current binary in a new session with -d=false.
func ForkDaemon(opts ForkOptions) error {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	in := opts.Args
	if in == nil {
		in = os.Args[1:]
	}
	cmd := exec.Command(exe, StripDaemonFlags(in)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if opts.LogPath != "" {
		_ = os.MkdirAll(filepath.Dir(opts.LogPath), 0755)
		if lf, err := os.OpenFile(opts.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			cmd.Stdout = lf
			cmd.Stderr = lf
		}
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if opts.WaitSocket == "" {
		return nil
	}
	return waitSocket(cmd, opts)
}

func waitSocket(cmd *exec.Cmd, opts ForkOptions) error {
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	start := time.Now()
	var deadline time.Time
	if opts.WaitTimeout > 0 {
		deadline = start.Add(opts.WaitTimeout)
	}
	told := false
	for {
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return fmt.Errorf("not listening after %v; see the log", opts.WaitTimeout)
		}
		select {
		case err := <-exited:
			return fmt.Errorf("exited before listening (%v); see the log", err)
		case <-time.After(100 * time.Millisecond):
		}
		if svcrpc.IsSocketOccupied(opts.WaitSocket) {
			return nil
		}
		if !told && opts.SlowAfter > 0 && opts.OnSlow != nil && time.Since(start) > opts.SlowAfter {
			opts.OnSlow()
			told = true
		}
	}
}

// OpenLog creates path's parent directory, opens it for append, and redirects
// the standard logger to it.
func OpenLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, err
	}
	log.SetOutput(f)
	return f, nil
}

// Verbose is a flag.Value that counts -v / -vv or accepts an integer level.
type Verbose int

func (v *Verbose) String() string { return fmt.Sprintf("%d", int(*v)) }

func (v *Verbose) Set(s string) error {
	if s == "true" {
		*v++
		return nil
	}
	if s == "false" {
		return nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		*v = Verbose(n)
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
		*v += Verbose(count)
	}
	return nil
}

func (v *Verbose) IsBoolFlag() bool { return true }

// WaitSignal blocks until SIGINT or SIGTERM is received and returns it.
func WaitSignal() os.Signal {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	return <-sig
}

// OnSignal runs fn in a goroutine when SIGINT or SIGTERM is received.
func OnSignal(fn func(os.Signal)) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		fn(<-sig)
	}()
}

// Options configures a standard svcconf-backed service App.
type Options struct {
	HomeFlag    string // e.g. "bbshome"; empty if the service has no home flag
	HomeEnv     string // e.g. "BBSHOME"; empty to ignore env
	DefaultHome string // fallback home directory
	HomeLabel   string // display name in flag help (e.g. "$BBSHOME")
	ConfFix     svcconf.Fix
}

// App holds the standard flags and config state of a service.
type App struct {
	Name    string
	Conf    svcconf.Config
	ConfErr error

	Home      string
	LogPath   string
	Debug     bool
	Daemonize bool
	Verbose   bool

	opts     Options
	homeFlag *string
	logFlag  *string
	debugF   *bool
	daemonF  *bool
	verboseF *bool
}

// New loads the service's config file and registers the standard flags on
// flag.CommandLine: -conf, -c, -<HomeFlag> (if set), -log, -D, -d, -v.
func New(name string, opts Options) *App {
	label := opts.HomeLabel
	if label == "" {
		label = "$HOME"
	}
	home := HomeOf(os.Args[1:], opts.HomeFlag, opts.HomeEnv, opts.DefaultHome)
	conf, confErr := svcconf.Load(home, name, os.Args[1:], opts.ConfFix)
	a := &App{
		Name:    name,
		Conf:    conf,
		ConfErr: confErr,
		opts:    opts,
	}
	flag.String("conf", conf.Path, fmt.Sprintf("config file (default: %s; none: no file)", filepath.Join(label, "etc", name+".conf")))
	flag.String("c", conf.Path, "same as -conf")
	if opts.HomeFlag != "" {
		a.homeFlag = flag.String(opts.HomeFlag, "", fmt.Sprintf("%s (default: %s, else as built)", strings.TrimPrefix(label, "$"), label))
	}
	a.logFlag = flag.String("log", "", fmt.Sprintf("log file (default: %s)", filepath.Join(label, "log", name+".log")))
	a.debugF = flag.Bool("D", false, "debug: stay in the foreground, log to stdout")
	a.daemonF = flag.Bool("d", true, "daemonize")
	a.verboseF = flag.Bool("v", false, "log each request")
	return a
}

// Parse parses config args followed by cli args (defaulting to os.Args[1:])
// and populates Home, LogPath, Debug, Daemonize, and Verbose.
func (a *App) Parse(cli []string) {
	if cli == nil {
		cli = os.Args[1:]
	}
	_ = flag.CommandLine.Parse(append(a.Conf.Args, cli...))
	if a.homeFlag != nil && *a.homeFlag != "" {
		a.Home = *a.homeFlag
	} else {
		a.Home = HomeOf(nil, "", a.opts.HomeEnv, a.opts.DefaultHome)
	}
	a.LogPath = *a.logFlag
	a.Debug = *a.debugF
	a.Daemonize = *a.daemonF && !a.Debug
	a.Verbose = *a.verboseF || a.Debug
}

// Daemonize forks into the background and exits 0 if a.Daemonize is set.
// If sock is already occupied or forking fails, it prints to stderr and exits
// with 1 (or errorExit if non-zero on fork failure).
func (a *App) DaemonizeIfNeeded(sock string, forkOpts ForkOptions, errorExit int) {
	if !a.Daemonize {
		return
	}
	if svcrpc.IsSocketOccupied(sock) {
		fmt.Fprintf(os.Stderr, "[%s] %s is in use by another instance\n", a.Name, sock)
		os.Exit(1)
	}
	if err := ForkDaemon(forkOpts); err != nil {
		fmt.Fprintf(os.Stderr, "[%s] daemonize: %v\n", a.Name, err)
		if errorExit == 0 {
			errorExit = 1
		}
		os.Exit(errorExit)
	}
	os.Exit(0)
}

// SetupLog redirects log output to LogPath (defaulting to <Home>/log/<Name>.log)
// unless Debug is set. Returns the opened file (or nil) for the caller to close.
func (a *App) SetupLog() *os.File {
	if a.Debug {
		return nil
	}
	path := a.LogPath
	if path == "" {
		path = filepath.Join(a.Home, "log", a.Name+".log")
	}
	f, err := OpenLog(path)
	if err != nil {
		return nil
	}
	return f
}

// LogConfig logs whether the config file was loaded or failed to read.
func (a *App) LogConfig() {
	if a.ConfErr != nil {
		log.Printf("[%s] config %s: %v", a.Name, a.Conf.Path, a.ConfErr)
	} else if a.Conf.Loaded {
		log.Printf("[%s] config %s", a.Name, a.Conf.Path)
	}
}
