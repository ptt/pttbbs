// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package service_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestStandaloneServices(t *testing.T) {
	cases := []struct {
		name     string
		svcArgs  []string
		ctlArgs  []string
		sockName string
	}{
		{"notify", []string{"-D"}, nil, ""},
		{"stash", []string{"-D", "-conf", "none"}, nil, ""},
		{"poll", []string{"-D", "-conf", "none"}, nil, ""},
		{"stat", []string{"-D"}, nil, ""},
		{"readmark", []string{"-D", "-conf", "none"}, nil, ""},
		{"register", []string{"-D", "-conf", "none"}, nil, ""},
		{"friend", []string{"-D"}, nil, ""},
		{"gem", []string{"-D"}, nil, ""},
		{"mailbox", []string{"-D"}, nil, ""},
		{"mailer", []string{"-D"}, nil, "mailer.svc.out.sock"},
		{"person", []string{"-D", "-conf", "none"}, nil, ""},
		{"nest", []string{"-D"}, nil, ""},
	}

	binDir := t.TempDir()
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svcBin := filepath.Join(binDir, tc.name+".svc")
			ctlBin := filepath.Join(binDir, tc.name+".ctl")

			build := func(out, pkg string) {
				cmd := exec.Command("go", "build", "-o", out, pkg)
				cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
				if msg, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("build %s: %v\n%s", pkg, err, msg)
				}
			}
			build(svcBin, "./"+tc.name)
			build(ctlBin, "./"+tc.name+"/cmd/"+tc.name+".ctl")

			home := t.TempDir()
			env := append(os.Environ(), "BBSHOME="+home)
			sockName := tc.sockName
			if sockName == "" {
				sockName = tc.name + ".svc.sock"
			}
			sock := filepath.Join(home, "run", sockName)

			svc := exec.Command(svcBin, tc.svcArgs...)
			svc.Env = env
			logBuf := &syncBuf{}
			svc.Stdout = logBuf
			svc.Stderr = logBuf
			if err := svc.Start(); err != nil {
				t.Fatalf("start %s.svc: %v", tc.name, err)
			}
			done := make(chan struct{})
			var waitErr error
			go func() {
				waitErr = svc.Wait()
				close(done)
			}()
			t.Cleanup(func() {
				_ = svc.Process.Kill()
				<-done
			})

			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(sock); err == nil {
					break
				}
				select {
				case <-done:
					t.Fatalf("%s.svc exited early (%v):\n%s", tc.name, waitErr, logBuf.String())
				default:
					time.Sleep(25 * time.Millisecond)
				}
			}
			if _, err := os.Stat(sock); err != nil {
				t.Fatalf("%s.svc did not create %s:\n%s", tc.name, sock, logBuf.String())
			}

			runCtl := func(action string) {
				args := append(append([]string{}, tc.ctlArgs...), action)
				cmd := exec.Command(ctlBin, args...)
				cmd.Env = env
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s.ctl %s: %v\n%s\nsvc log:\n%s", tc.name, action, err, out, logBuf.String())
				}
			}
			runCtl("ping")
			runCtl("stop")

			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatalf("%s.svc did not exit after stop:\n%s", tc.name, logBuf.String())
			}
		})
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  []byte
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.b = append(s.b, p...)
	return len(p), nil
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.b)
}
