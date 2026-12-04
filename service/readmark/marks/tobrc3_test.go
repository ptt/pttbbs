package marks

import (
	"encoding/binary"
	"math/rand"
	"testing"
)

// brcUnread is brc_unread_time() of mbbsd/brc.c on one board's list: 0
// read, 1 unread, 2 changed since read.
func brcUnread(list []Seen, expire, t, modified uint32) int {
	if t <= expire {
		return 0
	}
	if len(list) == 0 {
		return 1
	}
	for _, s := range list {
		if t > s.Create {
			return 1
		}
		if t == s.Create {
			if modified == 0 || s.Modified == 0 {
				return 0
			}
			if modified > s.Modified {
				return 2
			}
			return 0
		}
	}
	return 0
}

func parseBRC3(p []byte) map[uint32][]Seen {
	le := binary.LittleEndian
	out := map[uint32][]Seen{}
	for len(p) >= 6 {
		bid, n := le.Uint32(p), int(le.Uint16(p[4:]))
		q := p[6 : 6+n*8]
		p = p[6+n*8:]
		for i := 0; i < n; i++ {
			out[bid] = append(out[bid], Seen{le.Uint32(q[i*8:]), le.Uint32(q[i*8+4:])})
		}
	}
	return out
}

// What fits in brc.c (at most BRC3MaxNum posts read past w) comes back
// as the marks tell, for every post.
func TestToBRC3(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	const expire = 1000
	for round := 0; round < 200; round++ {
		var posts []Post // newest first
		for c := uint32(5000); c > 900; c -= uint32(1 + r.Intn(20)) {
			posts = append(posts, Post{c, c + uint32(r.Intn(50))})
		}
		b := Board{BID: 7}
		if r.Intn(2) == 0 {
			b.W = posts[len(posts)/2+r.Intn(len(posts)/2)].Create
		}
		for i := 0; i < r.Intn(BRC3MaxNum-1); i++ {
			p := posts[r.Intn(len(posts))]
			b.Ranges = append(b.Ranges, Range{Lo: p.Create, Hi: p.Create})
			if r.Intn(2) == 0 {
				b.Recent = append(b.Recent, Seen{p.Create, p.Modified - 10})
			}
		}
		b.Normalize(expire, MaxRanges)
		got := parseBRC3(ToBRC3([]Board{b}, func(uint32) []Post { return posts }, expire))[7]
		for _, p := range posts {
			want := 1
			if p.Create <= expire || b.Covered(p.Create) {
				want = 0
			}
			if u := brcUnread(got, expire, p.Create, 0); u != want {
				t.Fatalf("round %d post %d: brc %d, marks %d (w %d, list %v)", round, p.Create, u, want, b.W, got)
			}
		}
	}
}

func TestToBRC3Limits(t *testing.T) {
	var posts []Post
	for c := uint32(10000); c > 9000; c-- {
		posts = append(posts, Post{c, c})
	}
	// All read in one range: the newest BRC3MaxNum listed, older count read.
	b := Board{BID: 1, Ranges: []Range{{Lo: 9001, Hi: 10000}}}
	got := parseBRC3(ToBRC3([]Board{b}, func(uint32) []Post { return posts }, 0))[1]
	if len(got) != BRC3MaxNum || got[0].Create != 10000 || brcUnread(got, 0, 9001, 0) != 0 {
		t.Fatalf("got %d entries from %d", len(got), got[0].Create)
	}
	// Changed since read: told as brc.c tells it.
	b = Board{BID: 1, W: 9500, Ranges: []Range{{Lo: 9900, Hi: 9900}}, Recent: []Seen{{9900, 9905}}}
	got = parseBRC3(ToBRC3([]Board{b}, func(uint32) []Post { return posts }, 0))[1]
	if brcUnread(got, 0, 9900, 9906) != 2 || brcUnread(got, 0, 9900, 9905) != 0 || brcUnread(got, 0, 9499, 0) != 0 {
		t.Fatalf("got %v", got)
	}
	// Past BRC3MaxSize, boards read least lately are dropped.
	var many []Board
	for bid := uint32(1); bid <= 200; bid++ {
		many = append(many, Board{BID: bid, Ranges: []Range{{Lo: 9001, Hi: 10000}}, W: bid})
	}
	if out := ToBRC3(many, func(uint32) []Post { return posts }, 0); len(out) > BRC3MaxSize || len(out) == 0 {
		t.Fatalf("%d bytes", len(out))
	}
	// Nothing read: no record (all unread).
	if out := ToBRC3([]Board{{BID: 3}}, func(uint32) []Post { return posts }, 0); len(out) != 0 {
		t.Fatalf("empty board: %v", out)
	}
}
