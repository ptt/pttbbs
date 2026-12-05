// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package marks is the read marks of a person per board, as bof/readmarks.c
// keeps them: an "all read up to" time w, ranges of posts read (each with
// when it was first read), and the newest posts read with the time they
// were changed, and the posts marked unread (or read again) by hand. See
// readmarks.c for the model; Normalize and Merge here must do as
// rdmk_normalize() and rdmk_board_merge() there.
//
// Encoding (little endian), a board:
//
//	bid u32, reset u32, w u32, wseen u32, nrange u16, nrecent u16,
//	nrange * (lo u32, hi u32, seen u32), nrecent * (create u32, modified u32)
//
// If nrange has HasToggles, ntoggle u16 and ntoggle * (create u32, at u32,
// unread u8) follow; boards with no toggles are as before (RMK2).
package marks

import (
	"cmp"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"sort"
)

const (
	MaxRanges = 96
	MaxRecent = 80
	// MaxToggles is how many posts marked unread or read again a board
	// keeps; past it the oldest toggles go (their posts are as the ranges).
	MaxToggles = 32
	// HasToggles in nrange of the encoding: toggles follow the recent.
	HasToggles = 0x8000
	// Year is how far before login posts count as read.
	Year = 365 * 24 * 3600
)

var ErrMalformed = errors.New("malformed read marks")

// Range is the posts made from Lo to Hi, read; Seen is when the first of
// them was read (0: not known), to tell those changed since.
type Range struct{ Lo, Hi, Seen uint32 }

type Seen struct{ Create, Modified uint32 }

// Toggle is a post marked unread (Unread) or read again at At, as Lemmy's
// MarkPostAsRead with read false or true. It wins over the ranges, and the
// later toggle of a post wins on merging, so that sessions do not undo it.
type Toggle struct {
	Create, At uint32
	Unread     bool
}

type Board struct {
	BID    uint32
	Reset  uint32
	W      uint32
	WSeen  uint32  // Seen of the posts up to W
	Ranges []Range // newest first, disjoint, above W
	Recent []Seen  // newest create first
	// Toggles is newest create first, one per post; at or after Reset.
	Toggles []Toggle
}

// MinSeen is the earlier of two Seen, 0 (not known) only if both are.
func MinSeen(a, b uint32) uint32 {
	if a == 0 || (b != 0 && b < a) {
		return b
	}
	return a
}

// Covered tells whether the post made at t is read.
func (b *Board) Covered(t uint32) bool {
	if t <= b.W {
		return true
	}
	for _, r := range b.Ranges {
		if r.Hi < t {
			break
		}
		if r.Lo <= t {
			return true
		}
	}
	return false
}

// Read tells whether the post made at t is read: covered and not marked
// unread.
func (b *Board) Read(t uint32) bool {
	for _, g := range b.Toggles {
		if g.Create == t {
			if g.Unread {
				return false
			}
			break
		}
	}
	return b.Covered(t)
}

// Newest is the latest time in b, for dropping marks that expired.
func (b *Board) Newest() uint32 {
	t := b.W
	if b.Reset > t {
		t = b.Reset
	}
	if len(b.Ranges) > 0 && b.Ranges[0].Hi > t {
		t = b.Ranges[0].Hi
	}
	for _, g := range b.Toggles {
		if g.At > t {
			t = g.At
		}
	}
	return t
}

// Normalize sorts, joins what overlaps or touches, folds into W what
// reaches it, drops what expired, then keeps at most maxRanges (joining the
// closest) and MaxRecent.
func (b *Board) Normalize(expire uint32, maxRanges int) {
	slices.SortStableFunc(b.Ranges, func(x, y Range) int { return cmp.Compare(y.Hi, x.Hi) })
	out := b.Ranges[:0]
	for _, r := range b.Ranges {
		if r.Lo > r.Hi {
			continue
		}
		if n := len(out); n > 0 && uint64(r.Hi)+1 >= uint64(out[n-1].Lo) {
			if r.Lo < out[n-1].Lo {
				out[n-1].Lo = r.Lo
			}
			out[n-1].Seen = MinSeen(out[n-1].Seen, r.Seen)
			continue
		}
		out = append(out, r)
	}
	b.Ranges = out
	for n := len(b.Ranges); n > 0 && uint64(b.Ranges[n-1].Lo) <= uint64(b.W)+1; n = len(b.Ranges) {
		if b.Ranges[n-1].Hi > b.W {
			b.W = b.Ranges[n-1].Hi
		}
		b.WSeen = MinSeen(b.WSeen, b.Ranges[n-1].Seen)
		b.Ranges = b.Ranges[:n-1]
	}
	for n := len(b.Ranges); n > 0 && b.Ranges[n-1].Hi <= expire; n = len(b.Ranges) {
		b.Ranges = b.Ranges[:n-1]
	}

	for len(b.Ranges) > maxRanges {
		best, bestGap := -1, uint64(math.MaxUint64)
		for i := 0; i+1 < len(b.Ranges); i++ {
			if gap := uint64(b.Ranges[i].Lo) - uint64(b.Ranges[i+1].Hi); gap < bestGap {
				best, bestGap = i, gap
			}
		}
		n := len(b.Ranges)
		if gap := uint64(b.Ranges[n-1].Lo) - uint64(b.W); b.W != 0 && gap < bestGap {
			b.W = b.Ranges[n-1].Hi
			b.WSeen = MinSeen(b.WSeen, b.Ranges[n-1].Seen)
			b.Ranges = b.Ranges[:n-1]
			continue
		}
		b.Ranges[best].Lo = b.Ranges[best+1].Lo
		b.Ranges[best].Seen = MinSeen(b.Ranges[best].Seen, b.Ranges[best+1].Seen)
		b.Ranges = append(b.Ranges[:best+1], b.Ranges[best+2:]...)
	}

	slices.SortStableFunc(b.Recent, func(x, y Seen) int {
		if c := cmp.Compare(y.Create, x.Create); c != 0 {
			return c
		}
		return cmp.Compare(y.Modified, x.Modified)
	})
	rec := b.Recent[:0]
	for _, s := range b.Recent {
		if n := len(rec); n > 0 && rec[n-1].Create == s.Create {
			continue
		}
		if s.Create <= expire || !b.Covered(s.Create) {
			continue
		}
		if len(rec) >= MaxRecent {
			break
		}
		rec = append(rec, s)
	}
	b.Recent = rec
	b.normalizeToggles(expire)
}

// normalizeToggles keeps the latest toggle of each post (unread wins a
// tie), drops those expired, and keeps the MaxToggles latest.
func (b *Board) normalizeToggles(expire uint32) {
	if len(b.Toggles) == 0 {
		return
	}
	byCreate := func(x, y Toggle) int {
		if c := cmp.Compare(y.Create, x.Create); c != 0 {
			return c
		}
		if c := cmp.Compare(y.At, x.At); c != 0 {
			return c
		}
		if x.Unread != y.Unread {
			if x.Unread {
				return -1
			}
			return 1
		}
		return 0
	}
	slices.SortStableFunc(b.Toggles, byCreate)
	out := b.Toggles[:0]
	for _, g := range b.Toggles {
		if n := len(out); n > 0 && out[n-1].Create == g.Create {
			continue
		}
		if g.Create <= expire || g.At < b.Reset {
			continue
		}
		out = append(out, g)
	}
	if len(out) > MaxToggles {
		slices.SortStableFunc(out, func(x, y Toggle) int {
			if c := cmp.Compare(y.At, x.At); c != 0 {
				return c
			}
			return byCreate(x, y)
		})
		out = out[:MaxToggles]
		slices.SortStableFunc(out, byCreate)
	}
	b.Toggles = out
}

// HasExpired tells if Normalize(expire, ...) would drop anything from b,
// normalized already.
func (b *Board) HasExpired(expire uint32) bool {
	n, m, g := len(b.Ranges), len(b.Recent), len(b.Toggles)
	return n > 0 && b.Ranges[n-1].Hi <= expire || m > 0 && b.Recent[m-1].Create <= expire ||
		g > 0 && b.Toggles[g-1].Create <= expire
}

// Merge merges src into dst (both of a board): the newer reset wins whole,
// else what either has read is read, but for the later toggle of a post.
func Merge(dst *Board, src *Board) {
	if src.Reset < dst.Reset {
		return
	}
	if src.Reset > dst.Reset {
		dst.Reset = src.Reset
		dst.W, dst.WSeen = 0, 0
		dst.Ranges = dst.Ranges[:0]
		dst.Recent = dst.Recent[:0]
		dst.Toggles = dst.Toggles[:0]
	}
	if src.W > dst.W {
		dst.W = src.W
	}
	if src.W != 0 {
		dst.WSeen = MinSeen(dst.WSeen, src.WSeen)
	}
	dst.Ranges = append(dst.Ranges, src.Ranges...)
	dst.Recent = append(dst.Recent, src.Recent...)
	dst.Toggles = append(dst.Toggles, src.Toggles...)
	dst.Normalize(0, MaxRanges)
}

// Append appends the encoding of b.
func (b *Board) Append(dst []byte) []byte {
	le := binary.LittleEndian
	dst = le.AppendUint32(dst, b.BID)
	dst = le.AppendUint32(dst, b.Reset)
	dst = le.AppendUint32(dst, b.W)
	dst = le.AppendUint32(dst, b.WSeen)
	nr := uint16(len(b.Ranges))
	if len(b.Toggles) > 0 {
		nr |= HasToggles
	}
	dst = le.AppendUint16(dst, nr)
	dst = le.AppendUint16(dst, uint16(len(b.Recent)))
	for _, r := range b.Ranges {
		dst = le.AppendUint32(dst, r.Lo)
		dst = le.AppendUint32(dst, r.Hi)
		dst = le.AppendUint32(dst, r.Seen)
	}
	for _, s := range b.Recent {
		dst = le.AppendUint32(dst, s.Create)
		dst = le.AppendUint32(dst, s.Modified)
	}
	if len(b.Toggles) > 0 {
		dst = le.AppendUint16(dst, uint16(len(b.Toggles)))
		for _, g := range b.Toggles {
			dst = le.AppendUint32(dst, g.Create)
			dst = le.AppendUint32(dst, g.At)
			var u byte
			if g.Unread {
				u = 1
			}
			dst = append(dst, u)
		}
	}
	return dst
}

// Decode decodes the boards in p, each normalized.
func Decode(p []byte) ([]Board, error) {
	le := binary.LittleEndian
	var out []Board
	for len(p) > 0 {
		if len(p) < headerSize {
			return nil, ErrMalformed
		}
		b := Board{BID: le.Uint32(p), Reset: le.Uint32(p[4:]), W: le.Uint32(p[8:]), WSeen: le.Uint32(p[12:])}
		nr, ns := int(le.Uint16(p[16:])), int(le.Uint16(p[18:]))
		toggles := nr&HasToggles != 0
		nr &^= HasToggles
		p = p[headerSize:]
		if b.BID == 0 || len(p) < nr*rangeSize+ns*seenSize {
			return nil, ErrMalformed
		}
		b.Ranges = make([]Range, nr)
		for i := range b.Ranges {
			b.Ranges[i] = Range{le.Uint32(p), le.Uint32(p[4:]), le.Uint32(p[8:])}
			p = p[rangeSize:]
		}
		b.Recent = make([]Seen, ns)
		for i := range b.Recent {
			b.Recent[i] = Seen{le.Uint32(p), le.Uint32(p[4:])}
			p = p[8:]
		}
		if toggles {
			if len(p) < 2 {
				return nil, ErrMalformed
			}
			ng := int(le.Uint16(p))
			p = p[2:]
			if len(p) < ng*toggleSize {
				return nil, ErrMalformed
			}
			b.Toggles = make([]Toggle, ng)
			for i := range b.Toggles {
				b.Toggles[i] = Toggle{le.Uint32(p), le.Uint32(p[4:]), p[8] != 0}
				p = p[toggleSize:]
			}
		}
		b.Normalize(0, MaxRanges)
		out = append(out, b)
	}
	return out, nil
}

// Sizes in the encoding.
const (
	headerSize = 20
	rangeSize  = 12
	seenSize   = 8
	toggleSize = 9
)

// Size is the length of the encoding of b.
func (b *Board) Size() int {
	n := headerSize + len(b.Ranges)*rangeSize + len(b.Recent)*seenSize
	if len(b.Toggles) > 0 {
		n += 2 + len(b.Toggles)*toggleSize
	}
	return n
}

// Encode encodes boards.
func Encode(boards []Board) []byte {
	var out []byte
	for i := range boards {
		out = boards[i].Append(out)
	}
	return out
}

// Trim keeps the boards read most lately whose encoding fits in max bytes.
func Trim(boards []Board, max int) []Board {
	sort.SliceStable(boards, func(i, j int) bool { return boards[i].Newest() > boards[j].Newest() })
	total := 0
	for i := range boards {
		if total += boards[i].Size(); total > max {
			return boards[:i]
		}
	}
	return boards
}
