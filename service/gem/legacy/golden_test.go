// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package legacy

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"bof-site/fhdr"
	"bof-site/fhdr/fhdrtest"
	"bof/service/gem/storage"
)

// An area of texts of all kinds: how it is kept, and the files made of it.
func TestGoldenArea(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    fhdr.Codec
		want string
	}{
		{"big5", fhdr.Codec{}, "3252a5724ce25f3cf04abdb1831f26b7"},
		{"utf8", fhdr.Codec{StorageUTF8: true, MBUTF8: true}, "0de1b55230cde40d5a4a964442db7e3e"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			in, out := filepath.Join(home, "in"), filepath.Join(home, "out")
			texts := fhdrtest.Texts(1600)
			var hs []fhdr.Header
			for i := 0; i < 200; i++ {
				b := texts[i*8 : i*8+8]
				h := hdr(fmt.Sprintf("M.%d.A.%03X", 1728000001+i, i), "")
				h.SetOwner(string(b[0]))
				h.SetTitle(b[1])
				hs = append(hs, h)
			}
			writeDir(t, in, hs...)
			for i, h := range hs {
				write(t, filepath.Join(in, h.Filename()), string(bytes.Join(texts[i*8+2:i*8+8], []byte("\n"))))
			}
			st, err := storage.Open(storage.Options{Dir: filepath.Join(home, "gem.pebble"), NoSync: true, NoReaper: true})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			if _, err := ImportRoot(st, ImportOptions{Root: "board:Test", Dir: in, Codec: tc.c}); err != nil {
				t.Fatal(err)
			}
			if _, err := ExportRoot(st, "board:Test", out, home, tc.c); err != nil {
				t.Fatal(err)
			}
			sum := fhdrtest.NewSum()
			dir, err := os.ReadFile(filepath.Join(out, ".DIR"))
			if err != nil {
				t.Fatal(err)
			}
			sum.Add(dir)
			for _, h := range hs {
				e, _, err := st.Stat("board:Test", nil, -1, h.Filename())
				if err != nil {
					t.Fatal(err)
				}
				data, _, err := st.ReadFile("board:Test", nil, -1, h.Filename())
				if err != nil {
					t.Fatal(err)
				}
				file, err := os.ReadFile(filepath.Join(out, h.Filename()))
				if err != nil {
					t.Fatal(err)
				}
				sum.Add(e.Meta.Owner, e.Meta.Title, data, file)
			}
			index, err := Index(st, "board:Test")
			if err != nil {
				t.Fatal(err)
			}
			sum.Add(index)
			sum.Check(t, tc.want)
		})
	}
}
