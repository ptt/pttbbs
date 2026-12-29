// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// Text is the encodings of the BBS, as mails need them: of its files
// (storage) and of its records (memory). UTF-8 is used inside the service.
type Text interface {
	// DecodeMail reads b, which a mail says is in charset; ok is false if
	// the BBS has no table of its own for it. "" is what gives no charset.
	DecodeMail(charset string, b []byte) (s string, ok bool)
	ToStorage(s string) []byte
	// FromStorage reads an article, keeping the characters with two colors.
	FromStorage(article []byte) string
	ToMemory(s string) []byte
	// Truncate cuts s so it takes at most n bytes in the memory encoding.
	Truncate(s string, n int) string
	// The names of the encodings, in MIME.
	StorageCharset() string
	MemoryCharset() string
}

// HomeMail is a mail as the archive of a home has it, in UTF-8.
type HomeMail struct {
	Owner   string
	Title   string
	Date    string
	Time    int64
	Read    bool
	Marked  bool
	Replied bool
	Body    string
}
