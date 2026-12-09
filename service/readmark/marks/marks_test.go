// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package marks

import (
	"encoding/binary"
	"testing"
)

func TestNormalize(t *testing.T) {
	b := Board{BID: 1, W: 100,
		Ranges: []Range{{300, 400, 0}, {101, 150, 0}, {350, 500, 0}, {501, 600, 0}, {50, 60, 0}},
		Recent: []Seen{{320, 1}, {320, 5}, {200, 1}},
	}
	b.Normalize(0, MaxRanges)
	if b.W != 150 || len(b.Ranges) != 1 || b.Ranges[0] != (Range{300, 600, 0}) {
		t.Fatalf("got w=%d ranges=%v", b.W, b.Ranges)
	}
	if len(b.Recent) != 1 || b.Recent[0] != (Seen{320, 5}) {
		t.Fatalf("recent = %v", b.Recent)
	}
	b.Ranges = append(b.Ranges, Range{1000, 1000, 0}, Range{1003, 1003, 0}, Range{2000, 2000, 0})
	b.Normalize(0, 3)
	if b.W != 600 || len(b.Ranges) != 3 || b.Ranges[1] != (Range{1003, 1003, 0}) || b.Covered(1001) {
		t.Fatalf("w=%d ranges = %v", b.W, b.Ranges)
	}
	b.Normalize(0, 1)
	if b.W != 1003 || len(b.Ranges) != 1 || b.Ranges[0].Hi != 2000 {
		t.Fatalf("w=%d ranges = %v", b.W, b.Ranges)
	}
	// Expired ranges go.
	b = Board{BID: 1, Ranges: []Range{{10, 20, 0}, {30, 40, 0}}}
	b.Normalize(25, MaxRanges)
	if len(b.Ranges) != 1 || b.Ranges[0] != (Range{30, 40, 0}) {
		t.Fatalf("ranges = %v", b.Ranges)
	}
}

func TestMerge(t *testing.T) {
	a := Board{BID: 1, W: 100, Ranges: []Range{{200, 210, 0}}}
	c := Board{BID: 1, W: 120, Ranges: []Range{{300, 300, 0}}}
	Merge(&a, &c)
	if a.W != 120 || len(a.Ranges) != 2 {
		t.Fatalf("got %+v", a)
	}
	Merge(&a, &Board{BID: 1, Reset: 5, W: 1})
	if a.Reset != 5 || a.W != 1 || len(a.Ranges) != 0 {
		t.Fatalf("newer reset: got %+v", a)
	}
	Merge(&a, &Board{BID: 1, Reset: 4, W: 900})
	if a.W != 1 {
		t.Fatalf("older reset: got %+v", a)
	}
}

func TestEncodeDecode(t *testing.T) {
	in := []Board{
		{BID: 42, Reset: 7, W: 100, WSeen: 80, Ranges: []Range{{300, 400, 90}}, Recent: []Seen{{350, 360}}},
		{BID: 43, W: 5},
	}
	p := Encode(in)
	if len(p) != 40+20 {
		t.Fatalf("len = %d", len(p))
	}
	out, err := Decode(p)
	if err != nil || len(out) != 2 || out[0].W != 100 || out[0].WSeen != 80 || out[0].Ranges[0] != (Range{300, 400, 90}) ||
		out[0].Recent[0] != (Seen{350, 360}) || out[1].BID != 43 {
		t.Fatalf("got %+v, %v", out, err)
	}
	if _, err := Decode(p[:len(p)-1]); err == nil {
		t.Fatal("truncated: no error")
	}
}

func TestFromBRC3(t *testing.T) {
	le := binary.LittleEndian
	var p []byte
	p = le.AppendUint32(p, 9)
	p = le.AppendUint16(p, 3)
	for _, c := range []uint32{500, 400, 100} {
		p = le.AppendUint32(p, c)
		p = le.AppendUint32(p, c+1)
	}
	p = append(p, 1, 2, 3) // dangling
	bs := FromBRC3(p, 0)
	if len(bs) != 1 {
		t.Fatalf("got %d boards", len(bs))
	}
	b := bs[0]
	if b.BID != 9 || b.W != 100 || len(b.Ranges) != 2 || !b.Covered(400) || b.Covered(450) || !b.Covered(50) {
		t.Fatalf("got %+v", b)
	}
	if len(b.Recent) != 3 || b.Recent[0] != (Seen{500, 501}) {
		t.Fatalf("recent = %v", b.Recent)
	}
}

func TestSeen(t *testing.T) {
	b := Board{BID: 1, W: 100, WSeen: 0, Ranges: []Range{{200, 210, 900}, {211, 220, 800}, {101, 150, 0}}}
	b.Normalize(0, MaxRanges)
	if len(b.Ranges) != 1 || b.Ranges[0] != (Range{200, 220, 800}) || b.W != 150 || b.WSeen != 0 {
		t.Fatalf("got %+v", b)
	}
	b = Board{BID: 1, W: 100, WSeen: 700, Ranges: []Range{{101, 150, 600}}}
	b.Normalize(0, MaxRanges)
	if b.W != 150 || b.WSeen != 600 {
		t.Fatalf("fold: %+v", b)
	}
	// Folding the oldest into W when over the limit.
	b = Board{BID: 1, Ranges: []Range{{500, 500, 5}, {300, 300, 3}, {290, 290, 9}}}
	b.Normalize(0, 2)
	if b.W != 290 || b.WSeen != 9 || len(b.Ranges) != 2 || b.Ranges[1] != (Range{300, 300, 3}) {
		t.Fatalf("fold: %+v", b)
	}
}

func TestTrim(t *testing.T) {
	bs := []Board{{BID: 1, W: 10}, {BID: 2, W: 30}, {BID: 3, W: 20}}
	bs = Trim(bs, 2*headerSize)
	if len(bs) != 2 || bs[0].BID != 2 || bs[1].BID != 3 {
		t.Fatalf("got %+v", bs)
	}
}

func TestHasExpired(t *testing.T) {
	b := Board{BID: 1, Ranges: []Range{{Lo: 300, Hi: 400}, {Lo: 100, Hi: 200}},
		Recent: []Seen{{Create: 350, Modified: 350}}}
	b.Normalize(0, MaxRanges)
	if b.HasExpired(50) {
		t.Fatal("nothing expires at 50")
	}
	if !b.HasExpired(200) {
		t.Fatal("range 100-200 expires at 200")
	}
	c := b
	c.Ranges = append([]Range(nil), b.Ranges...)
	c.Normalize(50, MaxRanges)
	if len(c.Ranges) != len(b.Ranges) || len(c.Recent) != len(b.Recent) {
		t.Fatalf("Normalize dropped %+v", c)
	}
}

func TestToggles(t *testing.T) {
	b := Board{BID: 1, Ranges: []Range{{100, 200, 0}},
		Toggles: []Toggle{{150, 10, true}, {150, 5, false}, {120, 7, false}, {50, 9, true}}}
	b.Normalize(60, MaxRanges)
	// The latest toggle of 150 (unread) wins; 50 expired.
	if len(b.Toggles) != 2 || b.Toggles[0] != (Toggle{150, 10, true}) || b.Toggles[1] != (Toggle{120, 7, false}) {
		t.Fatalf("toggles = %v", b.Toggles)
	}
	if b.Read(150) || !b.Read(120) || !b.Read(151) || b.Read(250) {
		t.Fatal("Read")
	}

	// A later read again (another session) wins on merging; a later
	// unread wins over an earlier read again.
	other := Board{BID: 1, Ranges: []Range{{150, 150, 0}}, Toggles: []Toggle{{150, 20, false}, {120, 21, true}}}
	Merge(&b, &other)
	if !b.Read(150) || b.Read(120) {
		t.Fatalf("merged toggles = %v", b.Toggles)
	}

	// A newer reset drops the toggles before it.
	Merge(&b, &Board{BID: 1, Reset: 30, W: 300})
	if len(b.Toggles) != 0 || !b.Read(120) {
		t.Fatalf("after reset: %+v", b)
	}

	// At most MaxToggles, the latest.
	b = Board{BID: 1}
	for i := uint32(0); i < MaxToggles+5; i++ {
		b.Toggles = append(b.Toggles, Toggle{1000 + i, 100 - i, true})
	}
	b.Normalize(0, MaxRanges)
	if len(b.Toggles) != MaxToggles || b.Toggles[0].Create != 1000+MaxToggles-1 || b.Toggles[MaxToggles-1].Create != 1000 {
		t.Fatalf("capped = %v", b.Toggles)
	}
}

func TestEncodeToggles(t *testing.T) {
	in := []Board{
		{BID: 42, W: 100, Toggles: []Toggle{{300, 400, true}, {200, 401, false}}},
		{BID: 43, W: 5},
	}
	p := Encode(in)
	if len(p) != 20+2+2*9+20 || in[0].Size()+in[1].Size() != len(p) {
		t.Fatalf("len = %d", len(p))
	}
	out, err := Decode(p)
	if err != nil || len(out) != 2 || len(out[0].Toggles) != 2 || out[0].Toggles[0] != (Toggle{300, 400, true}) ||
		out[0].Toggles[1] != (Toggle{200, 401, false}) || len(out[1].Toggles) != 0 || out[1].W != 5 {
		t.Fatalf("got %+v, %v", out, err)
	}
	if _, err := Decode(p[:20+2+9]); err == nil {
		t.Fatal("truncated toggles: no error")
	}
	if !out[0].HasExpired(300) || out[0].HasExpired(199) {
		t.Fatal("HasExpired of toggles")
	}
}
