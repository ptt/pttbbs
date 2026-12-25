// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

import "strings"

// Bits of fileheader_t.filemode (include/pttstruct.h) for board posts that
// decide how fileheader_t.multi is interpreted.
const (
	FilePetition  = 0x0040 // FILE_PETITION: multi is not used (petitions follow the board's limits)
	FileAnonymous = 0x0080 // FILE_ANONYMOUS: multi holds the usernum of the author
)

// Other bits of fileheader_t.filemode for board posts.
const (
	FileMarked = 0x0002 // FILE_MARKED: kept (m)
	FileDigest = 0x0004 // FILE_DIGEST: in the board digest
	FileBottom = 0x0008 // FILE_BOTTOM: pinned to the bottom of the list (Lemmy featured_community)
	FileSolved = 0x0010 // FILE_SOLVED
	// FILE_HIDE: a hidden post (what PTT calls locked), kept as Post.Hidden
	// rather than in Filemode.
	FileHide = 0x0020
)

// Locked is Lemmy's locked: a post that takes no replies, comments or votes.
// The same as bof_bbs_post_locked() of libbof.
func (p *Post) Locked() bool {
	const modes = FileMarked | FileSolved
	return p.Filemode&modes == modes
}

// PackMulti returns fileheader_t.multi for a post.
func (p *Post) PackMulti() uint32 {
	switch {
	case p.Filemode&FilePetition != 0:
		return 0
	case p.Filemode&FileAnonymous != 0:
		if id, ok := NormPersonAt(p.CreatorID, p.CreatedAt).Person(); ok {
			return userPersonTag | id
		}
		// A bare slot is no longer read as the author (anon_post_author).
		return 0
	default:
		return uint32(int32(p.Money))
	}
}

// HiddenPostBody replaces the body of a hidden post in storage, and is
// shown unless the site has etc/hidden_post; the original is kept as the
// last revision of its history.
const HiddenPostBody = "※ 本文已被隱藏，無法檢視內容。"

// HiddenPostText is content with its body replaced by HiddenPostBody.
func HiddenPostText(content string) string {
	return HiddenPostTextWith(content, HiddenPostBody)
}

// HiddenPostTextWith is content with its body replaced by body, keeping
// the header lines of a BBS post (作者:, 標題:, 時間:).
func HiddenPostTextWith(content, body string) string {
	header := ""
	if strings.HasPrefix(content, "作者:") || strings.HasPrefix(content, "發信人:") {
		lines := strings.SplitAfter(content, "\n")
		for i := 0; i < len(lines) && i < 8; i++ {
			if strings.TrimRight(lines[i], "\r\n") == "" {
				header = strings.Join(lines[:i], "")
				break
			}
		}
	}
	if header != "" && !strings.HasSuffix(header, "\n") {
		header += "\n"
	}
	if header != "" {
		header += "\n"
	}
	return header + strings.TrimRight(body, "\n") + "\n"
}

// ShownContent is the content of p that readers may get: HiddenPostText
// if p is hidden, even when an older lock kept the text.
func (p *Post) ShownContent() string {
	if p.Hidden {
		return HiddenPostText(p.Content)
	}
	return p.Content
}

// IsHiddenPostText reports whether content is already HiddenPostText.
func IsHiddenPostText(content string) bool {
	return content == HiddenPostText(content)
}
