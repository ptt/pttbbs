package marks

import (
	"encoding/binary"
	"testing"
)

func TestNormalize(t *testing.T) {
	b := Board{BID: 1, W: 100,
		Ranges: []Range{{300, 400}, {101, 150}, {350, 500}, {501, 600}, {50, 60}},
		Recent: []Seen{{320, 1}, {320, 5}, {200, 1}},
	}
	b.Normalize(0, MaxRanges)
	if b.W != 150 || len(b.Ranges) != 1 || b.Ranges[0] != (Range{300, 600}) {
		t.Fatalf("got w=%d ranges=%v", b.W, b.Ranges)
	}
	if len(b.Recent) != 1 || b.Recent[0] != (Seen{320, 5}) {
		t.Fatalf("recent = %v", b.Recent)
	}
	b.Ranges = append(b.Ranges, Range{1000, 1000}, Range{1003, 1003}, Range{2000, 2000})
	b.Normalize(0, 3)
	if len(b.Ranges) != 3 || b.Ranges[1] != (Range{1000, 1003}) {
		t.Fatalf("ranges = %v", b.Ranges)
	}
	b.Normalize(0, 1)
	if len(b.Ranges) != 1 || b.Ranges[0].Hi != 2000 {
		t.Fatalf("ranges = %v", b.Ranges)
	}
	// Expired ranges go.
	b = Board{BID: 1, Ranges: []Range{{10, 20}, {30, 40}}}
	b.Normalize(25, MaxRanges)
	if len(b.Ranges) != 1 || b.Ranges[0] != (Range{30, 40}) {
		t.Fatalf("ranges = %v", b.Ranges)
	}
}

func TestMerge(t *testing.T) {
	a := Board{BID: 1, W: 100, Ranges: []Range{{200, 210}}}
	c := Board{BID: 1, W: 120, Ranges: []Range{{300, 300}}}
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
		{BID: 42, Reset: 7, W: 100, Ranges: []Range{{300, 400}}, Recent: []Seen{{350, 360}}},
		{BID: 43, W: 5},
	}
	p := Encode(in)
	if len(p) != 32+16 {
		t.Fatalf("len = %d", len(p))
	}
	out, err := Decode(p)
	if err != nil || len(out) != 2 || out[0].W != 100 || out[0].Ranges[0] != (Range{300, 400}) ||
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
