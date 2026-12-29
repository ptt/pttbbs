// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package homes

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"bof-site/siteconst"
	"bof-site/fhdr"
	"bof-site/fhdr/fhdrtest"
	"bof/service/mailbox/store"
	"bof/siteapi"
)

// As main does.
func init() { siteapi.SiteLimits = siteconst.Limits() }

// A home of texts of all kinds: how it is kept, and the files made of it.
func TestGoldenHome(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    fhdr.Codec
		want string
	}{
		{"big5", fhdr.Codec{}, "a488632b365ef1eab0770f46a94751c6"},
		{"utf8", fhdr.Codec{StorageUTF8: true, MBUTF8: true}, "34cc01f2e0bc1fe1cb997bafa1a24668"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			cache := NewFileCache(root, tc.c)
			st, err := store.Open(store.Options{Dir: filepath.Join(root, "db"), Cache: cache, NoSync: true, Codec: tc.c})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			texts := fhdrtest.Texts(1600)
			var hs []fhdr.Header
			for i := 0; i < 200; i++ {
				b := texts[i*8 : i*8+8]
				var h fhdr.Header
				h.SetFilename(fmt.Sprintf("M.%d.A.%03X", 1728000001+i, i))
				h.SetOwner(string(b[0]))
				h.SetTitle(b[1])
				h.SetFilemode(uint16(i))
				h.SetMulti(uint32(i))
				h.SetModified(int64(1728000001 + i*2))
				hs = append(hs, h)
			}
			dirFile := filepath.Join(root, "home", "G", "Golden", ".DIR")
			if err := os.MkdirAll(filepath.Dir(dirFile), 0755); err != nil {
				t.Fatal(err)
			}
			var b []byte
			for i := range hs {
				b = append(b, hs[i][:]...)
			}
			if err := os.WriteFile(dirFile, b, 0644); err != nil {
				t.Fatal(err)
			}
			for i, h := range hs {
				if err := os.WriteFile(cache.Path("Golden", h.Filename()), bytes.Join(texts[i*8+2:i*8+8], []byte("\n")), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if n, missing, err := st.Import("Golden", false, true); n != 200 || missing != 0 || err != nil {
				t.Fatal(n, missing, err)
			}
			for _, h := range hs {
				os.Remove(cache.Path("Golden", h.Filename()))
			}
			if n, restored, err := st.Render("Golden"); n != 200 || restored != 200 || err != nil {
				t.Fatal(n, restored, err)
			}
			sum := fhdrtest.NewSum()
			dir, err := os.ReadFile(dirFile)
			if err != nil {
				t.Fatal(err)
			}
			sum.Add(dir)
			for _, h := range hs {
				m, content, err := st.Get("Golden", h.Filename())
				if err != nil {
					t.Fatal(err)
				}
				file, err := os.ReadFile(cache.Path("Golden", h.Filename()))
				if err != nil {
					t.Fatal(err)
				}
				sum.Add(m.Owner, m.Title, m.Creator, m.Filemode(), m.Money, m.Published, m.Updated, m.FileSize, content, file)
			}
			sum.Check(t, tc.want)
		})
	}
}
