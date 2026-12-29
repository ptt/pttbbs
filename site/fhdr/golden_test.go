// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package fhdr_test

import (
	"testing"
	"time"

	"bof-site/big5uao"
	"bof-site/fhdr"
	"bof-site/fhdr/fhdrtest"
	"bof/lib/svctext"
)

// strict is a text that must be of the encoding, else refused.
func strict(b []byte, escaped bool) ([]byte, error) {
	if escaped {
		return nil, svctext.ErrEncoding
	}
	return b, nil
}

func TestGoldenCodec(t *testing.T) {
	texts := fhdrtest.Texts(5000)
	for _, tc := range []struct {
		c    fhdr.Codec
		want string
	}{
		{fhdr.Codec{}, "fd265d95b54814bb2458e3e15cbda3dd"},
		{fhdr.Codec{StorageUTF8: true}, "9a1b2062a4618a167c3bfc7bffa18065"},
		{fhdr.Codec{MBUTF8: true}, "0b37e9d2de8fd0bcd7fbe2cedf67406e"},
		{fhdr.Codec{StorageUTF8: true, MBUTF8: true}, "49c816a9471f46340935557af3c5c147"},
	} {
		c, sum := tc.c, fhdrtest.NewSum()
		for i, b := range texts {
			e1, esc1 := c.EscapeContent(b)
			e2, esc2 := c.EscapeText(b)
			d1, err1 := strict(e1, esc1)
			d2, err2 := strict([]byte(e2), esc2)
			im1, im2 := c.ImportContent(b), c.ImportText(b)
			sum.Add(d1, err1, d2, err2, e1, esc1, e2, esc2, im1, im2)
			for _, s := range [][]byte{b, e1, []byte(e2), im1, []byte(im2)} {
				sum.Add(c.EncodeContent(s), c.EncodeText(string(s), i%70))
			}
			sum.Add(svctext.EscapeUTF8(b), svctext.Visible(e2), svctext.Escaped(e2), fhdr.FitText(b, i%70))
		}
		t.Run("", func(t *testing.T) { sum.Check(t, tc.want) })
	}
}

func TestGoldenCharset(t *testing.T) {
	sum := fhdrtest.NewSum()
	for _, b := range fhdrtest.Texts(5000) {
		merged, ok := big5uao.MergeSGR66(b)
		s := big5uao.Decode(b)
		enc, lost := big5uao.EncodeLossy(string(b))
		sum.Add(merged, ok, s, big5uao.DecodeSGR66(b), enc, lost, big5uao.Encode(s),
			big5uao.Valid(b), big5uao.IsBig5UAO(b))
	}
	sum.Check(t, "323d23c96d4877960cf553aff3cdc424")
}

func TestGoldenHeader(t *testing.T) {
	defer func(l *time.Location) { time.Local = l }(time.Local)
	time.Local = time.UTC // of ListDate
	sum := fhdrtest.NewSum()
	texts := fhdrtest.Texts(3000)
	for i := 0; i+2 < len(texts); i += 3 {
		var h fhdr.Header
		h.SetFilename(string(texts[i]))
		h.SetOwner(string(texts[i+1]))
		h.SetTitle(texts[i+2])
		h.SetDate(fhdr.ListDate(int64(i) * 4000000))
		h.SetModified(int64(i) * 4000000)
		h.SetMulti(uint32(i) * 99991)
		h.SetFilemode(uint16(i))
		h.SetUpvote(int16(i))
		h.SetDownvote(-int16(i))
		h.SetComments(uint16(i) * 7)
		sum.Add(h[:], h.Filename(), h.Owner(), h.Title(), h.Date(), h.Modified(), h.Multi(), h.Filemode(),
			h.Upvote(), h.Downvote(), h.Comments())
	}
	sum.Check(t, "de5c7d73acc22e74db16ea3398e4acec")
}
