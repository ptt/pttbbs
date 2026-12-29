// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0755); err != nil {
		t.Fatal(err)
	}
}

// installFakeService installs a fake bin/<name>.svc and bin/<name>.ctl backed
// by state files under <home>/state/<name>.running, logging actions to
// <home>/events.log.
func installFakeService(t *testing.T, home, name string, opts struct {
	slowStart   bool // starts (exit 0) but never answers ping
	refuseStop  bool // stop exits 1
	failStart   bool // .svc exits 2
	failExitOne bool // .svc exits 1 while NOT running
}) {
	t.Helper()
	stateDir := filepath.Join(home, "state")
	if err := os.MkdirAll(stateDir, 0755); err != nil {
		t.Fatal(err)
	}
	runFile := filepath.Join(stateDir, name+".running")
	evLog := filepath.Join(home, "events.log")

	var svcBody string
	switch {
	case opts.failStart:
		svcBody = `echo "boom" >&2; exit 2`
	case opts.failExitOne:
		svcBody = `echo "bad config" >&2; exit 1`
	case opts.slowStart:
		svcBody = `echo "start ` + name + ` $BBSHOME $(pwd)" >> "` + evLog + `"` + "\nexit 0\n"
	default:
		svcBody = `
echo "start ` + name + ` $BBSHOME $(pwd)" >> "` + evLog + `"
if [ -f "` + runFile + `" ]; then
    echo "already running" >&2
    exit 1
fi
: > "` + runFile + `"
exit 0
`
	}
	writeScript(t, filepath.Join(home, "bin", name+".svc"), svcBody)

	stopBranch := `
        if [ ! -f "` + runFile + `" ]; then
            echo "` + name + `.svc: not running"
            exit 0
        fi
        echo "stop ` + name + `" >> "` + evLog + `"
        rm -f "` + runFile + `"
        echo "` + name + `.svc: stopped"
        exit 0
`
	if opts.refuseStop {
		stopBranch = `
        echo "stop ` + name + `" >> "` + evLog + `"
        echo "` + name + `.svc: stop FAILED: refused" >&2
        exit 1
`
	}

	ctlBody := `
case "$1" in
    ping)
        if [ -f "` + runFile + `" ]; then
            echo "OK"
            exit 0
        fi
        echo "not running" >&2
        exit 1
        ;;
    stop)
` + stopBranch + `
        ;;
    *)
        exit 2
        ;;
esac
`
	writeScript(t, filepath.Join(home, "bin", name+".ctl"), ctlBody)
}

func TestUsageErrors(t *testing.T) {
	svcs := []service{{name: "a", enabled: true}}
	for _, args := range [][]string{
		nil,
		{"unknown"},
		{"start-all", "extra"},
		{"-timeout", "0s", "start-all"},
		{"-timeout", "-1s", "start-all"},
		{"-bogus", "start-all"},
	} {
		var out, errBuf bytes.Buffer
		if code := runCLI(args, svcs, &out, &errBuf); code != 2 {
			t.Errorf("runCLI(%v) = %d, want 2 (stderr=%q)", args, code, errBuf.String())
		}
	}
}

func TestOrderAndEnv(t *testing.T) {
	home := t.TempDir()
	svcs := []service{
		{name: "alpha", enabled: true},
		{name: "beta", enabled: true},
		{name: "gamma", enabled: false},
		{name: "delta", enabled: true},
	}
	for _, s := range svcs {
		installFakeService(t, home, s.name, struct {
			slowStart, refuseStop, failStart, failExitOne bool
		}{})
	}

	var out, errBuf bytes.Buffer
	code := runCLI([]string{"-bbshome", home, "-timeout", "2s", "start-all"}, svcs, &out, &errBuf)
	if code != 0 {
		t.Fatalf("start-all code = %d, out:\n%s\nerr:\n%s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "+alpha") || !strings.Contains(out.String(), "-gamma") {
		t.Errorf("unexpected start-all output:\n%s", out.String())
	}

	// Verify start order, cwd, and BBSHOME env.
	evBytes, err := os.ReadFile(filepath.Join(home, "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	wantStart := []string{
		"start alpha " + home + " " + home,
		"start beta " + home + " " + home,
		"start delta " + home + " " + home,
	}
	gotStart := strings.Split(strings.TrimSpace(string(evBytes)), "\n")
	if !reflect.DeepEqual(gotStart, wantStart) {
		t.Errorf("start events = %v, want %v", gotStart, wantStart)
	}

	// Second start-all: already running, must not fail.
	out.Reset()
	code = runCLI([]string{"start-all", "-bbshome", home, "-timeout", "2s"}, svcs, &out, &errBuf)
	if code != 0 {
		t.Fatalf("second start-all code = %d, out:\n%s", code, out.String())
	}
	if !strings.Contains(out.String(), "already running") {
		t.Errorf("expected already running in output:\n%s", out.String())
	}

	// ping-all: all enabled OK.
	out.Reset()
	code = runCLI([]string{"-bbshome", home, "ping-all"}, svcs, &out, &errBuf)
	if code != 0 {
		t.Fatalf("ping-all code = %d, out:\n%s", code, out.String())
	}
	if !strings.Contains(out.String(), "3/3 enabled OK") {
		t.Errorf("unexpected ping-all output:\n%s", out.String())
	}

	// Simulate disabled service running: ping-all flags it, stop-all stops it too.
	if err := os.WriteFile(filepath.Join(home, "state", "gamma.running"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	code = runCLI([]string{"-bbshome", home, "ping-all"}, svcs, &out, &errBuf)
	if code != 0 {
		t.Errorf("ping-all with disabled running should still exit 0 when all enabled OK, got %d", code)
	}
	if !strings.Contains(out.String(), "!gamma") || !strings.Contains(out.String(), "running (disabled)") {
		t.Errorf("expected disabled-running marker in ping-all:\n%s", out.String())
	}

	// stop-all: reverse order, including running disabled service.
	_ = os.Remove(filepath.Join(home, "events.log"))
	out.Reset()
	code = runCLI([]string{"-bbshome", home, "-timeout", "2s", "stop-all"}, svcs, &out, &errBuf)
	if code != 0 {
		t.Fatalf("stop-all code = %d, out:\n%s", code, out.String())
	}
	evBytes, err = os.ReadFile(filepath.Join(home, "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	wantStop := []string{"stop delta", "stop gamma", "stop beta", "stop alpha"}
	gotStop := strings.Split(strings.TrimSpace(string(evBytes)), "\n")
	if !reflect.DeepEqual(gotStop, wantStop) {
		t.Errorf("stop events = %v, want %v", gotStop, wantStop)
	}
	if !strings.Contains(out.String(), "stopped (disabled)") {
		t.Errorf("expected stopped (disabled) in stop-all output:\n%s", out.String())
	}
}

func TestMissingAndStartFailuresContinue(t *testing.T) {
	home := t.TempDir()
	svcs := []service{
		{name: "missing", enabled: true},
		{name: "badexit1", enabled: true},
		{name: "good", enabled: true},
	}
	installFakeService(t, home, "badexit1", struct {
		slowStart, refuseStop, failStart, failExitOne bool
	}{failExitOne: true})
	installFakeService(t, home, "good", struct {
		slowStart, refuseStop, failStart, failExitOne bool
	}{})

	var out, errBuf bytes.Buffer
	code := runCLI([]string{"-bbshome", home, "-timeout", "1s", "start-all"}, svcs, &out, &errBuf)
	if code != 1 {
		t.Fatalf("start-all code = %d, want 1\n%s", code, out.String())
	}
	s := out.String()
	if !strings.Contains(s, "!missing") || !strings.Contains(s, "!badexit1") || !strings.Contains(s, "+good") {
		t.Errorf("expected missing/badexit1 to fail and good to start:\n%s", s)
	}
}

func TestTimeoutStillStarting(t *testing.T) {
	home := t.TempDir()
	svcs := []service{
		{name: "slow", enabled: true},
		{name: "fast", enabled: true},
	}
	installFakeService(t, home, "slow", struct {
		slowStart, refuseStop, failStart, failExitOne bool
	}{slowStart: true})
	installFakeService(t, home, "fast", struct {
		slowStart, refuseStop, failStart, failExitOne bool
	}{})

	var out, errBuf bytes.Buffer
	r := newRunner(home, 200*time.Millisecond, svcs, &out, &errBuf)
	r.pollInterval = 20 * time.Millisecond
	code := r.startAll()
	if code != 1 {
		t.Fatalf("startAll code = %d, want 1\n%s", code, out.String())
	}
	s := out.String()
	if !strings.Contains(s, "!slow") || !strings.Contains(s, "still starting") || !strings.Contains(s, "+fast") {
		t.Errorf("unexpected timeout output:\n%s", s)
	}
}

func TestRestartAbortsWhenStopFails(t *testing.T) {
	home := t.TempDir()
	svcs := []service{
		{name: "oksvc", enabled: true},
		{name: "stuck", enabled: true},
	}
	installFakeService(t, home, "oksvc", struct {
		slowStart, refuseStop, failStart, failExitOne bool
	}{})
	installFakeService(t, home, "stuck", struct {
		slowStart, refuseStop, failStart, failExitOne bool
	}{refuseStop: true})
	_ = os.WriteFile(filepath.Join(home, "state", "oksvc.running"), nil, 0644)
	_ = os.WriteFile(filepath.Join(home, "state", "stuck.running"), nil, 0644)

	var out, errBuf bytes.Buffer
	code := runCLI([]string{"-bbshome", home, "-timeout", "1s", "restart-all"}, svcs, &out, &errBuf)
	if code != 1 {
		t.Fatalf("restart-all code = %d, want 1\n%s", code, out.String())
	}
	evBytes, _ := os.ReadFile(filepath.Join(home, "events.log"))
	if strings.Contains(string(evBytes), "start ") {
		t.Errorf("restart-all must not start services after stop-all failed; events:\n%s", string(evBytes))
	}
}
