// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package marks

import "encoding/binary"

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
