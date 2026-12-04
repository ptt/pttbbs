// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package marks

import (
	"encoding/binary"
	"sort"
)

// FromBRC3 converts the read records of the BBS before (.brc3: per board,
// bid u32, n u16, then n times (create u32, modified u32), newest first, in
// the byte order of the host, little endian on PTT's). Posts at or before
// the oldest time listed were read, as were the ones listed. Trailing bytes
// that do not make a whole board are ignored, as the BBS did.
func FromBRC3(p []byte, expire uint32) []Board {
	le := binary.LittleEndian
	var out []Board
	for len(p) >= 6 {
		bid, n := le.Uint32(p), int(le.Uint16(p[4:]))
		if len(p) < 6+n*8 {
			break
		}
		q := p[6 : 6+n*8]
		p = p[6+n*8:]
		if bid == 0 || n == 0 {
			continue
		}
		b := Board{BID: bid}
		oldest := uint32(0)
		for i := 0; i < n; i++ {
			c, m := le.Uint32(q[i*8:]), le.Uint32(q[i*8+4:])
			if i == 0 || c < oldest {
				oldest = c
			}
			b.Ranges = append(b.Ranges, Range{Lo: c, Hi: c})
			b.Recent = append(b.Recent, Seen{c, m})
		}
		b.W = oldest
		b.Normalize(expire, MaxRanges)
		out = append(out, b)
	}
	return out
}

// Post is a post of a board: the time in its file name, and when it was
// last changed (its comments).
type Post struct{ Create, Modified uint32 }

// BRC3MaxNum and BRC3MaxSize are what brc.c keeps: posts a board, bytes in
// all (BRC_MAXNUM, BRC_MAXSIZE).
const (
	BRC3MaxNum  = 80
	BRC3MaxSize = 65536
)

// ToBRC3 converts read marks back into the read records of brc.c (.brc3),
// as much as they hold. posts(bid) are the posts of a board, newest first.
// A board lists its posts read, newest first: brc.c counts a post read if
// listed, unread if newer than one listed, read if older than all. So a
// board ends with w (all before read), or with 1 if no w (all before
// unread), when there is room; past BRC3MaxNum posts, older ones count
// read, as brc.c itself does. Boards read last go first; past BRC3MaxSize
// bytes the rest are dropped, as brc.c does.
func ToBRC3(boards []Board, posts func(bid uint32) []Post, expire uint32) []byte {
	order := make([]*Board, 0, len(boards))
	for i := range boards {
		order = append(order, &boards[i])
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i].Newest() > order[j].Newest() })
	le := binary.LittleEndian
	var out []byte
	for _, b := range order {
		recent := make(map[uint32]uint32, len(b.Recent))
		for _, s := range b.Recent {
			recent[s.Create] = s.Modified
		}
		var list []Seen
		for _, p := range posts(b.BID) {
			if len(list) == BRC3MaxNum || p.Create <= expire || p.Create <= b.W {
				break
			}
			if b.Covered(p.Create) {
				list = append(list, Seen{p.Create, recent[p.Create]})
			}
		}
		if len(list) < BRC3MaxNum {
			switch {
			case b.W > expire:
				list = append(list, Seen{b.W, 0})
			case len(list) > 0:
				list = append(list, Seen{1, 0})
			}
		}
		if len(list) == 0 {
			continue
		}
		if len(out)+6+8*len(list) > BRC3MaxSize {
			break
		}
		out = le.AppendUint32(out, b.BID)
		out = le.AppendUint16(out, uint16(len(list)))
		for _, s := range list {
			out = le.AppendUint32(out, s.Create)
			out = le.AppendUint32(out, s.Modified)
		}
	}
	return out
}
