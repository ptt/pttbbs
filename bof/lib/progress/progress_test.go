// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package progress

import (
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/vfs"
)

func TestETA(t *testing.T) {
	for _, c := range []struct {
		done, total float64
		took        time.Duration
		want        string
	}{
		{1, 4, time.Hour, "25.0%, about 3h0m0s left"},
		{50, 100, 20 * time.Second, "50.0%, about 20s left"},
		{2, 3, 61 * time.Minute, "66.7%, about 31m0s left"},
		{0, 100, time.Minute, ""},
		{5, 0, time.Minute, ""},
		{101, 100, time.Minute, ""},
	} {
		if got := ETA(c.done, c.total, c.took); got != c.want {
			t.Errorf("ETA(%v, %v, %v) = %q, want %q", c.done, c.total, c.took, got, c.want)
		}
	}
}

func TestDisk(t *testing.T) {
	db, err := pebble.Open("", &pebble.Options{FS: vfs.NewMem()})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rnd := rand.New(rand.NewPCG(1, 2))
	key := func(i int) []byte { return binary.BigEndian.AppendUint32([]byte{'C'}, uint32(i)) }
	for i := range 400 {
		v := make([]byte, 8<<10)
		for j := range v {
			v[j] = byte(rnd.Uint32())
		}
		db.Set(key(i), v, nil)
	}
	if err := db.Flush(); err != nil {
		t.Fatal(err)
	}
	d := NewDisk(db, []byte{'C'}, []byte{'D'})
	got := d.ETA(key(100), time.Hour)
	var pct float64
	if _, err := fmt.Sscanf(got, "%f%%", &pct); err != nil || pct < 15 || pct > 35 {
		t.Errorf("ETA at a quarter = %q", got)
	}
	if got := NewDisk(db, nil, nil).ETA(key(200), time.Hour); got == "" {
		t.Errorf("ETA of the whole db = %q", got)
	}
	if got := (*Disk)(nil).ETA(key(1), time.Hour); got != "" {
		t.Errorf("nil Disk: %q", got)
	}
}
