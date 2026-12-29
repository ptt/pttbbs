// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

import "bof-site/fhdr"

// Codec is the text policy of the services (fhdr.Codec) for nest.svc's one
// encoding setting (filter_encoding): files and fileheader_t both in Big5
// (UAO), or both in UTF-8.
func Codec(isBig5 bool) fhdr.Codec {
	return fhdr.Codec{StorageUTF8: !isBig5, MBUTF8: !isBig5}
}
