// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"bof-site/fhdr/fhdrtest"
	"bof/service/nest/storage"
)

// A board of texts of all kinds: how it is kept, and the files made of it.
func TestGoldenBoard(t *testing.T) {
	for _, tc := range []struct {
		encoding, want string
	}{
		{"big5", "31c5b7636be4e8acfc37deedde3ec6f2"},
		{"utf-8", "91f1c7c82d2774733a46d1c0b74eb40f"},
	} {
		t.Run(tc.encoding, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, "boards", "G", "Golden")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			texts := fhdrtest.Texts(2400)
			var recs []byte
			var names []string
			for i := 0; i < 200; i++ {
				b := texts[i*12 : i*12+12]
				names = append(names, fmt.Sprintf("M.%d.A.%03X", 1728000001+i*100, i))
				f := dirFixture{filename: names[i], owner: "userA", modified: uint32(1728000100 + i*100)}
				if i%3 == 0 {
					f.owner = string(b[0][:min(len(b[0]), 13)])
				}
				rec := f.record()
				header(rec).SetTitle(b[1])
				recs = append(recs, rec...)
				body := bytes.Join(b[2:8], []byte("\n"))
				if i%2 == 0 {
					body = append(legacyArticle("userA", "T"), body...)
				}
				for _, c := range b[8:] {
					body = append(body, "\n\x1b[1;37m\xb1\xc0 \x1b[33muserB\x1b[m\x1b[33m:"...)
					body = append(append(body, c...), "\x1b[m 10/05 12:34\n"...)
				}
				if err := os.WriteFile(filepath.Join(dir, names[i]), body, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, ".DIR"), recs, 0644); err != nil {
				t.Fatal(err)
			}
			engine := openGoldenEngine(t, home, tc.encoding)
			isBig5 := tc.encoding == "big5"
			if st, err := ImportBoard(engine, ImportBoardOptions{BBSHome: home, Board: "Golden", IsBig5: isBig5, Workers: 1}); err != nil || st.PostsImported != 200 {
				t.Fatalf("%+v %v", st, err)
			}
			sum := fhdrtest.NewSum()
			for _, name := range names {
				p, err := engine.GetPostByCommunityFile("Golden", name)
				if err != nil {
					t.Fatal(err)
				}
				sum.Add(p.CreatorName, p.Title, p.Content, p.HeaderNickname, p.Upvotes, p.Downvotes)
				cs, err := engine.GetCommentsByCommunityFileFiltered("Golden", name, 1, 100, "", 0)
				if err != nil {
					t.Fatal(err)
				}
				for _, c := range cs {
					sum.Add(c.CreatorName, c.Content)
				}
				for _, big5 := range []bool{true, false} {
					full, err1 := engine.RenderFullPostText(p.ID, Codec(big5))
					legacy, err2 := engine.RenderLegacyPostText(p.ID, Codec(big5 || isBig5))
					if err1 != nil || err2 != nil {
						t.Fatal(err1, err2)
					}
					sum.Add(full, legacy)
				}
			}
			if _, err := SyncDir(engine, SyncDirOptions{BBSHome: home, Board: "Golden", IsBig5: isBig5, Rebuild: true}); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(dir, ".DIR"))
			if err != nil {
				t.Fatal(err)
			}
			sum.Add(b)
			for _, text := range texts {
				owner, title := ArticleHeader(append([]byte("\xa7@\xaa\xcc: a (b)\n\xbc\xd0\xc3D: "), text...), isBig5)
				sum.Add(owner, title, decodeHeaderText(string(text), isBig5))
			}
			sum.Check(t, tc.want)
		})
	}
}

func openGoldenEngine(t *testing.T, home, encoding string) storage.Storage {
	t.Helper()
	engine, err := storage.OpenEngine(storage.Config{BBSHome: home, Files: BoardFiles(home), DataDir: filepath.Join(home, "engine"),
		CacheDir: filepath.Join(home, "cache"), Codec: Codec(IsBig5(encoding))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	return engine
}
