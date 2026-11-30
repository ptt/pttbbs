// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package svcstats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecorder(t *testing.T) {
	r := New()
	r.Observe("LIST", 3*time.Millisecond, false)
	r.Observe("LIST", time.Millisecond, true)
	r.Observe("GET", 2*time.Millisecond, false)
	rep := r.Report(false)
	if l := rep.Commands["LIST"]; l != (Command{Count: 2, Errors: 1, Micros: 4000, MaxMicros: 3000}) {
		t.Fatalf("LIST %+v", l)
	}
	if rep = r.Report(true); rep.Commands["GET"].Count != 1 {
		t.Fatalf("GET %+v", rep.Commands)
	}
	if rep2 := r.Report(false); len(rep2.Commands) != 0 || !rep2.Since.Equal(rep.Until) {
		t.Fatalf("not taken: %+v", rep2)
	}

	path := filepath.Join(t.TempDir(), "log", "x.jsonl")
	rep.Extra = map[string]any{"cache": map[string]int{"hits": 1}}
	if err := Append(path, rep); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	var back Report
	if err := json.Unmarshal(b, &back); err != nil || back.Commands["LIST"].Count != 2 {
		t.Fatalf("%s: %v", b, err)
	}

	stop := make(chan struct{})
	done := make(chan int)
	go func() {
		n := 0
		Daily(stop, func() { n++ })
		done <- n
	}()
	close(stop)
	if n := <-done; n != 1 {
		t.Fatalf("written %d times on stop", n)
	}
}
