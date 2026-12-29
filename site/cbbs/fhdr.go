// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include "cmbbs.h"
*/
import "C"

import (
	"fmt"
	"unsafe"

	"bof-site/fhdr"
)

// CheckFileheader tells whether package fhdr matches fileheader_t and
// IDLEN as built (include/pttstruct.h).
func CheckFileheader() error {
	var h C.fileheader_t
	for _, f := range []struct {
		name string
		c, g uintptr
	}{
		{"IDLEN", C.IDLEN, fhdr.IDLen},
		{"sizeof", unsafe.Sizeof(h), fhdr.Size},
		{"filename", unsafe.Offsetof(h.filename), fhdr.FilenameOff},
		{"sizeof filename", unsafe.Sizeof(h.filename), fhdr.FilenameLen},
		{"downvote", unsafe.Offsetof(h.downvote), fhdr.DownvoteOff},
		{"modified", unsafe.Offsetof(h.modified), fhdr.ModifiedOff},
		{"upvote", unsafe.Offsetof(h.upvote), fhdr.UpvoteOff},
		{"owner", unsafe.Offsetof(h.owner), fhdr.OwnerOff},
		{"sizeof owner", unsafe.Sizeof(h.owner), fhdr.OwnerLen},
		{"date", unsafe.Offsetof(h.date), fhdr.DateOff},
		{"sizeof date", unsafe.Sizeof(h.date), fhdr.DateLen},
		{"title", unsafe.Offsetof(h.title), fhdr.TitleOff},
		{"sizeof title", unsafe.Sizeof(h.title), fhdr.TitleLen},
		{"money", unsafe.Offsetof(h.money), fhdr.MultiOff},
		{"filemode", unsafe.Offsetof(h.filemode), fhdr.FilemodeOff},
		{"comments", unsafe.Offsetof(h.comments), fhdr.CommentsOff},
		{"FILE_MARKED", C.FILE_MARKED, fhdr.FileMarked},
		{"FILE_REPLIED", C.FILE_REPLIED, fhdr.FileReplied},
		{"FILE_MULTI", C.FILE_MULTI, fhdr.FileMulti},
		{"FILE_SOLVED", C.FILE_SOLVED, fhdr.FileSolved},
		{"FILE_HIDE", C.FILE_HIDE, fhdr.FileHide},
		{"FILE_BM", C.FILE_BM, fhdr.FileBM},
		{"FILE_PETITION", C.FILE_PETITION, fhdr.FilePetition},
		{"FILE_LEGACY_ANONYMOUS", C.FILE_LEGACY_ANONYMOUS, fhdr.FileLegacyAnonymous},
		{"FILE_SUSPICIOUS", C.FILE_SUSPICIOUS, fhdr.FileSuspicious},
	} {
		if f.c != f.g {
			return fmt.Errorf("%s is %d in C, %d in package fhdr: rebuild with service/fhdr updated", f.name, f.c, f.g)
		}
	}
	return nil
}
