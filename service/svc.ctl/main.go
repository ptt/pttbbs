// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// svc.ctl manages all BBS services at once: start-all, stop-all, restart-all,
// and ping-all.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bof-site/siteconst"
	"bof/lib/svcctl"
	"bof/lib/svcmain"
)

var defaultBBSHome = "/home/bbs"

type service struct {
	name    string
	enabled bool
}

// Single source of truth for service order and compile-time enablement.
func defaultServices() []service {
	return []service{
		{name: "person", enabled: true}, // first: the others ask it about accounts
		{name: "utmp", enabled: true},
		{name: "friend", enabled: true},
		{name: "search", enabled: true},
		{name: "stat", enabled: true},
		{name: "ipc", enabled: true},
		// Before mailer.svc, which delivers into it.
		{name: "mailbox", enabled: true},
		{name: "mailer", enabled: true},
		{name: "register", enabled: true}, // after mailer.svc, which sends its codes
		{name: "entropy", enabled: siteconst.CONFIG_ENTROPY_SVC},
		{name: "activity", enabled: siteconst.CONFIG_ACTIVITY_SVC},
		{name: "content", enabled: siteconst.CONFIG_CONTENT_SVC},
		{name: "uquery", enabled: siteconst.CONFIG_UQUERY_SVC},
		{name: "geoip", enabled: siteconst.CONFIG_GEOIP_SVC},
		{name: "notify", enabled: true},
		{name: "nest", enabled: siteconst.CONFIG_NEST},
		{name: "poll", enabled: true},
		{name: "gem", enabled: true},
		{name: "readmark", enabled: true},
		{name: "stash", enabled: true},
		{name: "bof", enabled: true}, // last: it calls the others
	}
}

type runner struct {
	bbsHome      string
	timeout      time.Duration
	pollInterval time.Duration
	services     []service
	stdout       io.Writer
	stderr       io.Writer
	env          []string
}

func newRunner(bbsHome string, timeout time.Duration, svcs []service, stdout, stderr io.Writer) *runner {
	return &runner{
		bbsHome:      bbsHome,
		timeout:      timeout,
		pollInterval: 100 * time.Millisecond,
		services:     svcs,
		stdout:       stdout,
		stderr:       stderr,
		env:          withBBSHome(os.Environ(), bbsHome),
	}
}

func withBBSHome(base []string, home string) []string {
	out := make([]string, 0, len(base)+1)
	for _, e := range base {
		if !strings.HasPrefix(e, "BBSHOME=") {
			out = append(out, e)
		}
	}
	return append(out, "BBSHOME="+home)
}

func usage(w io.Writer) {
	fmt.Fprintf(w, `usage: svc.ctl [-bbshome dir] [-timeout D] <command>

commands:
  start-all    start enabled services in order and wait until each answers ping
  stop-all     stop running services in reverse order
  restart-all  stop-all, then start-all (aborts if any service fails to stop)
  ping-all     check whether each service answers ping

flags:
  -bbshome dir  BBSHOME (default: $BBSHOME, else as built)
  -timeout D    timeout for waiting on start/stop (default: %v)
`, svcctl.DefaultTimeout)
}

func main() {
	os.Exit(runCLI(os.Args[1:], defaultServices(), os.Stdout, os.Stderr))
}

func runCLI(args []string, svcs []service, stdout, stderr io.Writer) int {
	var bbsHome string
	timeout := svcctl.DefaultTimeout

	newFS := func() *flag.FlagSet {
		fs := flag.NewFlagSet("svc.ctl", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.StringVar(&bbsHome, "bbshome", bbsHome, "")
		fs.DurationVar(&timeout, "timeout", timeout, "")
		return fs
	}

	fs := newFS()
	if err := fs.Parse(args); err != nil {
		usage(stderr)
		return 2
	}
	rest := fs.Args()
	if len(rest) == 0 {
		usage(stderr)
		return 2
	}
	cmd := rest[0]
	fs2 := newFS()
	if err := fs2.Parse(rest[1:]); err != nil || fs2.NArg() > 0 {
		usage(stderr)
		return 2
	}
	if timeout <= 0 {
		fmt.Fprintf(stderr, "svc.ctl: -timeout must be positive\n")
		return 2
	}
	if bbsHome == "" {
		bbsHome = svcmain.HomeOf(nil, "", "BBSHOME", defaultBBSHome)
	}

	r := newRunner(bbsHome, timeout, svcs, stdout, stderr)
	switch cmd {
	case "start-all":
		return r.startAll()
	case "stop-all":
		return r.stopAll()
	case "restart-all":
		return r.restartAll()
	case "ping-all":
		return r.pingAll()
	default:
		usage(stderr)
		return 2
	}
}

func (r *runner) binPath(name, ext string) string {
	return filepath.Join(r.bbsHome, "bin", name+ext)
}

func isExecutable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Mode()&0111 != 0
}

func (r *runner) servicePID(name string) int {
	runDir := filepath.Join(r.bbsHome, "run")
	for _, suffix := range []string{".svc.sock", ".svc.ctlsock", ".svc.out.sock"} {
		if pid, err := svcctl.ServerPID(filepath.Join(runDir, name+suffix)); err == nil && pid > 0 {
			return pid
		}
	}
	return 0
}

func (r *runner) execCmd(ctx context.Context, path string, args ...string) (int, string, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = r.bbsHome
	cmd.Env = r.env
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if err == nil {
		return 0, buf.String(), nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), buf.String(), err
	}
	return -1, buf.String(), err
}

func firstLine(s string, fallback error) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	if fallback != nil {
		return fallback.Error()
	}
	return ""
}

func (r *runner) pingOne(name string) (ok, missing bool, errMsg string) {
	ctl := r.binPath(name, ".ctl")
	if !isExecutable(ctl) {
		return false, true, "bin/" + name + ".ctl not found"
	}
	limit := svcctl.PingTimeout + 2*time.Second
	if r.timeout > 0 && r.timeout < limit {
		limit = r.timeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	_, out, err := r.execCmd(ctx, ctl, "ping")
	if err == nil {
		return true, false, ""
	}
	return false, false, firstLine(out, err)
}

func formatPID(pid int) string {
	if pid > 0 {
		return fmt.Sprintf(" (pid %d)", pid)
	}
	return ""
}

type startResult struct {
	mark       byte
	status     string
	pid        int
	wasRunning bool
	pending    bool
}

func (r *runner) startAll() int {
	res := make([]startResult, len(r.services))
	var pending []int

	for i, svc := range r.services {
		if !svc.enabled {
			res[i] = startResult{mark: '-', status: "disabled"}
			continue
		}
		bin := r.binPath(svc.name, ".svc")
		if !isExecutable(bin) {
			res[i] = startResult{mark: '!', status: "missing (bin/" + svc.name + ".svc)"}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
		code, out, err := r.execCmd(ctx, bin)
		cancel()
		switch code {
		case 0:
			res[i] = startResult{pending: true}
			pending = append(pending, i)
		case 1:
			// Exit 1 usually means already running; verify with ping or live socket.
			ok, _, _ := r.pingOne(svc.name)
			if ok {
				res[i] = startResult{
					mark:       '+',
					status:     "already running",
					pid:        r.servicePID(svc.name),
					wasRunning: true,
				}
			} else if r.servicePID(svc.name) > 0 {
				res[i] = startResult{pending: true, wasRunning: true}
				pending = append(pending, i)
			} else {
				res[i] = startResult{mark: '!', status: "failed: " + firstLine(out, err)}
			}
		default:
			res[i] = startResult{mark: '!', status: "failed: " + firstLine(out, err)}
		}
	}

	if len(pending) > 0 {
		deadline := time.Now().Add(r.timeout)
		for len(pending) > 0 {
			type check struct {
				idx     int
				ok      bool
				missing bool
				errMsg  string
			}
			checks := make([]check, len(pending))
			var wg sync.WaitGroup
			for j, idx := range pending {
				wg.Add(1)
				go func(j, idx int) {
					defer wg.Done()
					ok, missing, errMsg := r.pingOne(r.services[idx].name)
					checks[j] = check{idx: idx, ok: ok, missing: missing, errMsg: errMsg}
				}(j, idx)
			}
			wg.Wait()

			next := pending[:0]
			for _, c := range checks {
				switch {
				case c.ok:
					st := "started"
					if res[c.idx].wasRunning {
						st = "already running"
					}
					res[c.idx] = startResult{
						mark:       '+',
						status:     st,
						pid:        r.servicePID(r.services[c.idx].name),
						wasRunning: res[c.idx].wasRunning,
					}
				case c.missing:
					res[c.idx] = startResult{
						mark:   '!',
						status: "failed (" + c.errMsg + ")",
					}
				default:
					next = append(next, c.idx)
				}
			}
			pending = next
			if len(pending) == 0 || !time.Now().Before(deadline) {
				break
			}
			time.Sleep(r.pollInterval)
		}
		for _, idx := range pending {
			res[idx] = startResult{
				mark:   '!',
				status: fmt.Sprintf("still starting (timed out after %v)", r.timeout),
			}
		}
	}

	var started, running, disabled, failed int
	for i, svc := range r.services {
		st := res[i]
		fmt.Fprintf(r.stdout, "%c%-10s %s%s\n", st.mark, svc.name, st.status, formatPID(st.pid))
		switch {
		case st.mark == '-':
			disabled++
		case st.mark == '!':
			failed++
		case st.wasRunning:
			running++
		default:
			started++
		}
	}
	fmt.Fprintf(r.stdout, "summary: %d started, %d already running, %d disabled, %d failed\n",
		started, running, disabled, failed)
	if failed > 0 {
		return 1
	}
	return 0
}

func (r *runner) stopAll() int {
	var stopped, skipped, disabled, failed int

	for i := len(r.services) - 1; i >= 0; i-- {
		svc := r.services[i]
		ctl := r.binPath(svc.name, ".ctl")
		if !isExecutable(ctl) {
			if !svc.enabled {
				fmt.Fprintf(r.stdout, "-%-10s disabled\n", svc.name)
				disabled++
			} else {
				fmt.Fprintf(r.stdout, "!%-10s missing (bin/%s.ctl)\n", svc.name, svc.name)
				failed++
			}
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), r.timeout+5*time.Second)
		_, out, err := r.execCmd(ctx, ctl, "stop", "-timeout", r.timeout.String())
		cancel()
		if err != nil {
			fmt.Fprintf(r.stdout, "!%-10s failed: %s\n", svc.name, firstLine(out, err))
			failed++
			continue
		}
		if strings.Contains(out, "not running") {
			if !svc.enabled {
				fmt.Fprintf(r.stdout, "-%-10s disabled\n", svc.name)
				disabled++
			} else {
				fmt.Fprintf(r.stdout, "-%-10s not running\n", svc.name)
				skipped++
			}
			continue
		}
		if !svc.enabled {
			fmt.Fprintf(r.stdout, "+%-10s stopped (disabled)\n", svc.name)
		} else {
			fmt.Fprintf(r.stdout, "+%-10s stopped\n", svc.name)
		}
		stopped++
	}

	fmt.Fprintf(r.stdout, "summary: %d stopped, %d not running, %d disabled, %d failed\n",
		stopped, skipped, disabled, failed)
	if failed > 0 {
		return 1
	}
	return 0
}

func (r *runner) restartAll() int {
	if code := r.stopAll(); code != 0 {
		fmt.Fprintf(r.stderr, "svc.ctl: stop-all failed; not starting services\n")
		return code
	}
	fmt.Fprintln(r.stdout)
	return r.startAll()
}

type pingResult struct {
	mark            byte
	status          string
	pid             int
	enabledOK       bool
	enabledFailed   bool
	disabledRunning bool
}

func (r *runner) pingAll() int {
	res := make([]pingResult, len(r.services))
	var wg sync.WaitGroup
	for i, svc := range r.services {
		wg.Add(1)
		go func(i int, svc service) {
			defer wg.Done()
			ok, missing, _ := r.pingOne(svc.name)
			pid := 0
			if ok || (!svc.enabled && missing) {
				pid = r.servicePID(svc.name)
			}
			if !svc.enabled {
				if ok || pid > 0 {
					res[i] = pingResult{
						mark:            '!',
						status:          "running (disabled)",
						pid:             pid,
						disabledRunning: true,
					}
				} else {
					res[i] = pingResult{mark: '-', status: "disabled"}
				}
				return
			}
			if ok {
				res[i] = pingResult{mark: '+', status: "OK", pid: pid, enabledOK: true}
			} else if missing {
				res[i] = pingResult{
					mark:          '!',
					status:        "missing (bin/" + svc.name + ".ctl)",
					enabledFailed: true,
				}
			} else {
				res[i] = pingResult{mark: '!', status: "no response", enabledFailed: true}
			}
		}(i, svc)
	}
	wg.Wait()

	var okCount, failCount, disabledCount, disabledRunning int
	for i, svc := range r.services {
		pr := res[i]
		fmt.Fprintf(r.stdout, "%c%-10s %s%s\n", pr.mark, svc.name, pr.status, formatPID(pr.pid))
		switch {
		case pr.enabledOK:
			okCount++
		case pr.enabledFailed:
			failCount++
		case pr.disabledRunning:
			disabledCount++
			disabledRunning++
		default:
			disabledCount++
		}
	}
	extra := ""
	if disabledRunning > 0 {
		extra = fmt.Sprintf(" (%d running)", disabledRunning)
	}
	fmt.Fprintf(r.stdout, "summary: %d/%d enabled OK, %d disabled%s\n",
		okCount, okCount+failCount, disabledCount, extra)
	if failCount > 0 {
		return 1
	}
	return 0
}
