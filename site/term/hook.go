// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package term

import (
	"unicode/utf8"

	"bof-site/big5uao"
	"bof/lib/svcctl"
)

// OutputHook returns a svcctl.OutputHook for Big5/UTF-8 terminals.
func OutputHook(keptBig5 bool, note string) *svcctl.OutputHook {
	return &svcctl.OutputHook{
		FlagUsage:  EncodingUsage,
		UsageFlags: " [-encoding auto|utf-8|big5]",
		UsageNote:  note,
		Prepare: func(enc string) (*svcctl.Output, error) {
			big5, err := TermIsBig5(enc, keptBig5)
			if err != nil {
				return nil, err
			}
			if !big5 {
				return &svcctl.Output{}, nil
			}
			return &svcctl.Output{
				Encode: big5uao.Encode,
				Decode: func(b []byte) string {
					// A locale that says Big5 must not garble what is UTF-8.
					if utf8.Valid(b) {
						return string(b)
					}
					return big5uao.DecodeSGR66(b)
				},
			}, nil
		},
	}
}
