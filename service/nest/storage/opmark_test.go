// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"strings"
	"testing"
	"time"

	"pttbbs/nest/model"
)

// TestCommentOPMark checks that every line of a comment of the OP opens with
// "|*", that further lines repeat the userid, so that each line can be
// drawn alone; and that anonymous posts never mark them.
func TestCommentOPMark(t *testing.T) {
	at := time.Date(2026, 11, 27, 1, 0, 0, 0, time.Local).Unix()
	post := &model.Post{CreatorName: "Alice", CreatorID: 7}
	anon := &model.Post{CreatorName: "Anonymous.", CreatorID: 7, Filemode: model.FileAnonymous}
	legacy := &model.Post{CreatorName: "alice"} // creator_id unknown: by name

	op := &model.Comment{Sequence: 1, CreatorName: "alice", CreatorID: 7, CreatedAt: at, Content: "one\ntwo\nthree"}
	other := &model.Comment{Sequence: 2, CreatorName: "bob", CreatorID: 8, CreatedAt: at, Content: "one\ntwo"}
	gone := &model.Comment{Sequence: 3, CreatorName: "alice", CreatorID: 7, CreatedAt: at,
		Deletion: model.Deletion{Deleted: true}}

	for _, tc := range []struct {
		name string
		p    *model.Post
		c    *model.Comment
		want string
	}{
		{"op", post, op, "\x1e*alice|1|11/27/2026 01:00||one\n\x1e*+alice|two\n\x1e*+alice|three\n"},
		{"other", post, other, "\x1ebob|2|11/27/2026 01:00||one\n\x1e+bob|two\n"},
		{"op deleted", post, gone, "\x1e*-alice|3|11/27/2026 01:00||留言已刪除\n"},
		{"anonymous", anon, op, "\x1ealice|1|11/27/2026 01:00||one\n\x1e+alice|two\n\x1e+alice|three\n"},
		{"legacy by name", legacy, op, "\x1e*alice|1|11/27/2026 01:00||one\n\x1e*+alice|two\n\x1e*+alice|three\n"},
		{"no post", nil, op, "\x1ealice|1|11/27/2026 01:00||one\n\x1e+alice|two\n\x1e+alice|three\n"},
	} {
		if got := FormatCommentBlock(tc.p, tc.c); got != tc.want {
			t.Errorf("%s: FormatCommentBlock = %q, want %q", tc.name, got, tc.want)
		}
	}

	if got, want := FormatMergedCommentLines(post, op, "four\nfive"), "\x1e*+alice|four\n\x1e*+alice|five\n"; got != want {
		t.Errorf("merged by the OP = %q, want %q", got, want)
	}
	if got, want := FormatMergedCommentLines(post, other, "four"), "\x1e+bob|four\n"; got != want {
		t.Errorf("merged by others = %q, want %q", got, want)
	}
}

// TestCommentSoftWrap checks that a line longer than a row goes on in
// further rows marked "\", which keep its blanks (a word that just fits
// leaves the blank after it to the next row), while a line of its own (or
// a blank one) is still "+".
func TestCommentSoftWrap(t *testing.T) {
	at := time.Date(2026, 12, 2, 11, 0, 0, 0, time.Local).Unix()
	post := &model.Post{CreatorName: "op", CreatorID: 1}
	long := strings.Repeat("中", 40)                         // 80 columns: rows of 30 and 10
	words := "today " + strings.Repeat("word ", 14) + "end" // 79 columns
	c := &model.Comment{Sequence: 4, CreatorName: "bob", CreatorID: 2, CreatedAt: at,
		Content: long + "\n\n\n" + words}
	want := "\x1ebob|4|12/02/2026 11:00||" + strings.Repeat("中", 30) + "\n" +
		"\x1e\\bob|" + strings.Repeat("中", 10) + "\n" +
		"\x1e+bob|\n" +
		"\x1e+bob|today " + strings.Repeat("word ", 10) + "word\n" +
		"\x1e\\bob| word word word end\n"
	if got := FormatCommentBlock(post, c); got != want {
		t.Errorf("FormatCommentBlock = %q, want %q", got, want)
	}
	if got, want := FormatMergedCommentLines(post, c, words), "\x1e+bob|today "+
		strings.Repeat("word ", 10)+"word\n\x1e\\bob| word word word end\n"; got != want {
		t.Errorf("merged = %q, want %q", got, want)
	}
}
