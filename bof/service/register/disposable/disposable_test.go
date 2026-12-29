// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package disposable

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseHas(t *testing.T) {
	ds := Parse(strings.NewReader("# comment\nTrash.Example\n@mail.tld\nbad domain\n.x\nok.io # c\n"))
	if !reflect.DeepEqual(ds, []string{"trash.example", "mail.tld", "ok.io"}) {
		t.Fatalf("parse %v", ds)
	}
	l := List{}
	for _, d := range ds {
		l[d] = true
	}
	for e, want := range map[string]bool{"a@trash.example": true, "a@X.TRASH.example": true,
		"a@example": false, "a@ok.io": true, "a@notok.io": false, "a@io": false} {
		if l.Has(e) != want {
			t.Errorf("%s: %v", e, !want)
		}
	}
}

func TestUpdate(t *testing.T) {
	big := make([]string, 100)
	for i := range big {
		big[i] = fmt.Sprintf("d%d.example", i)
	}
	body := strings.Join(big, "\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(body))
	}))
	defer srv.Close()
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "etc"), 0755)
	os.WriteFile(LocalPath(home), []byte("nowni.com\n"), 0644)
	os.WriteFile(AllowPath(home), []byte("d1.example\n"), 0644)
	if old, n, err := Update(home, []string{srv.URL}, false, false); err != nil || old != 0 || n != 100 {
		t.Fatalf("update %d %d %v", old, n, err)
	}
	l, _ := Load(Path(home))
	if !l.Has("x@nowni.com") || l.Has("x@d1.example") || !l.Has("x@d2.example") {
		t.Fatalf("list %v", len(l))
	}
	body = "d0.example\n"
	if _, _, err := Update(home, []string{srv.URL}, false, false); err == nil {
		t.Fatal("took a list much smaller")
	}
	if _, n, err := Update(home, []string{srv.URL}, true, false); err != nil || n != 2 {
		t.Fatalf("force %d %v", n, err)
	}
	w := &Watcher{Path: Path(home)}
	if !w.Has("a@nowni.com") || w.Has("a@d2.example") {
		t.Fatal("watcher")
	}
}
