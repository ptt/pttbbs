// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package big5uao

import (
	"bytes"
	"unicode/utf8"
)

func parseSGR(buf []byte, pos int) int {
	if pos+2 >= len(buf) || buf[pos] != 0x1b || buf[pos+1] != '[' {
		return 0
	}
	k := pos + 2
	for k < len(buf) && ((buf[k] >= '0' && buf[k] <= '9') || buf[k] == ';') {
		k++
	}
	if k < len(buf) && buf[k] == 'm' {
		return (k - pos) + 1
	}
	return 0
}

// DecodeSGR66 converts Big5-UAO bytes with possible split ANSI SGR
// into SGR 66 ANSI sequences followed by valid UTF-8 characters.
func DecodeSGR66(buf []byte) string {
	var out bytes.Buffer
	prevWasSGR := false
	i := 0
	length := len(buf)

	for i < length {
		sgrLen := parseSGR(buf, i)
		if sgrLen > 0 {
			out.Write(buf[i : i+sgrLen])
			prevWasSGR = true
			i += sgrLen
			continue
		}

		if buf[i] < 0x80 {
			out.WriteByte(buf[i])
			prevWasSGR = false
			i++
			continue
		}

		hi := buf[i]
		j := i + 1
		sgrCount := 0
		for j < length {
			midLen := parseSGR(buf, j)
			if midLen == 0 {
				break
			}
			j += midLen
			sgrCount++
		}

		if j >= length {
			break // a dangling lead byte
		}

		lo := buf[j]
		if lo < 0x40 {
			// Not a trail byte: keep it, it may be a newline.
			out.WriteByte('?')
			prevWasSGR = false
			i++
			continue
		}
		if sgrCount > 0 {
			// Merge split SGR sequences into SGR 66
			outBytes := out.Bytes()
			if prevWasSGR && len(outBytes) > 0 && outBytes[len(outBytes)-1] == 'm' {
				// Replace trailing 'm' with ';66'
				out.Truncate(out.Len() - 1)
				out.WriteString(";66")
			} else {
				out.WriteString("\x1b[66")
			}

			k := i + 1
			for k < j {
				midLen := parseSGR(buf, k)
				out.WriteString(";")
				// Parameters between \x1b[ and m
				out.Write(buf[k+2 : k+midLen-1])
				k += midLen
			}
			out.WriteString("m")
		}

		// Convert (hi, lo) to UTF-8
		b5 := (uint16(hi) << 8) | uint16(lo)
		u := b2uTable[b5]
		if u != 0 {
			var utf8Buf [4]byte
			n := utf8.EncodeRune(utf8Buf[:], rune(u))
			out.Write(utf8Buf[:n])
		} else {
			out.WriteByte('?')
		}

		prevWasSGR = false
		i = j + 1
	}

	return out.String()
}

// splitDBCS finds the trail byte of the DBCS character led by buf[i],
// past any SGR between them: its index and how many SGR were skipped, or
// -1 when buf ends first.
func splitDBCS(buf []byte, i int) (j, sgrs int) {
	j = i + 1
	for j < len(buf) {
		n := parseSGR(buf, j)
		if n == 0 {
			return j, sgrs
		}
		j += n
		sgrs++
	}
	return -1, sgrs
}

func validUAO(hi, lo byte) bool {
	b5 := uint16(hi)<<8 | uint16(lo)
	u := b2uTable[b5]
	return u != 0 && u != b5
}

// scanValid tells whether every byte >= 0x80 of buf leads a Big5-UAO
// character (split by SGR allowed), whether there is one, and whether any
// is split.
func scanValid(buf []byte) (ok, dbcs, split bool) {
	for i := 0; i < len(buf); i++ {
		if buf[i] < 0x80 {
			continue
		}
		j, sgrs := splitDBCS(buf, i)
		if j < 0 || !validUAO(buf[i], buf[j]) {
			return false, false, false
		}
		dbcs = true
		split = split || sgrs > 0
		i = j
	}
	return true, dbcs, split
}

// Valid tells whether buf is Big5-UAO (ASCII included; characters split
// by SGR allowed), whether or not it is also UTF-8.
func Valid(buf []byte) bool {
	ok, _, _ := scanValid(buf)
	return ok
}

// Split calls text with each run of buf that is Big5-UAO (Valid) and bad
// with each byte >= 0x80 that does not lead a Big5-UAO character, in
// order.
func Split(buf []byte, text func([]byte), bad func(byte)) {
	start := 0
	for i := 0; i < len(buf); i++ {
		if buf[i] < 0x80 {
			continue
		}
		if j, _ := splitDBCS(buf, i); j >= 0 && validUAO(buf[i], buf[j]) {
			i = j
			continue
		}
		if start < i {
			text(buf[start:i])
		}
		bad(buf[i])
		start = i + 1
	}
	if start < len(buf) {
		text(buf[start:])
	}
}

// scanUAO tells whether buf is Big5-UAO with at least one DBCS character
// (characters split by SGR allowed) and not UTF-8, and whether any is split.
func scanUAO(buf []byte) (ok, split bool) {
	ok, dbcs, split := scanValid(buf)
	if !ok || !dbcs || utf8.Valid(buf) {
		return false, false
	}
	return true, split
}

// IsBig5UAO tells whether buf is Big5-UAO text (as upgrade/convert_utf8
// takes it): valid, with a DBCS character, and not UTF-8.
func IsBig5UAO(buf []byte) bool {
	ok, _ := scanUAO(buf)
	return ok
}

// maySplit tells whether buf may have a character split by SGR: an ESC
// right after an odd run of bytes >= 0x80, i.e. a lead byte (a run starts
// on a character, as no lead byte is below 0x80). Most contents have none
// and skip the full scan.
func maySplit(buf []byte) bool {
	for i := 0; ; i++ {
		j := bytes.IndexByte(buf[i:], 0x1b)
		if j < 0 {
			return false
		}
		i += j
		run := 0
		for k := i - 1; k >= 0 && buf[k] >= 0x80; k-- {
			run++
		}
		if run%2 == 1 {
			return true
		}
	}
}

// MergeSGR66 rewrites the Big5-UAO characters split by ANSI colors (two
// colors in one character) as SGR 66 before the character, keeping Big5.
// As upgrade/convert_sgr_66, it changes only valid Big5-UAO that is not
// UTF-8 and has such a character; else it returns buf and false.
func MergeSGR66(buf []byte) ([]byte, bool) {
	if !maySplit(buf) {
		return buf, false
	}
	if ok, split := scanUAO(buf); !ok || !split {
		return buf, false
	}

	out := make([]byte, 0, len(buf)+64)
	prevWasSGR := false
	for i := 0; i < len(buf); {
		if n := parseSGR(buf, i); n > 0 {
			out = append(out, buf[i:i+n]...)
			prevWasSGR = true
			i += n
			continue
		}
		if buf[i] < 0x80 {
			out = append(out, buf[i])
			prevWasSGR = false
			i++
			continue
		}
		j, sgrs := splitDBCS(buf, i)
		if sgrs > 0 {
			if prevWasSGR && out[len(out)-1] == 'm' {
				out = append(out[:len(out)-1], ";66"...)
			} else {
				out = append(out, "\x1b[66"...)
			}
			for k := i + 1; k < j; {
				n := parseSGR(buf, k)
				out = append(out, ';')
				out = append(out, buf[k+2:k+n-1]...)
				k += n
			}
			out = append(out, 'm')
		}
		out = append(out, buf[i], buf[j])
		prevWasSGR = false
		i = j + 1
	}
	return out, true
}
