// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package passwd

import (
	"testing"

	"bof-site/fhdr/fhdrtest"
)

// The texts of old accounts: how they are kept, and as written back.
func TestGoldenAccount(t *testing.T) {
	sum := fhdrtest.NewSum()
	texts := fhdrtest.Texts(5000)
	for i := 0; i+5 <= len(texts); i += 5 {
		rec := make([]byte, RecordSize)
		for j, o := range [][2]int{offNickname, regText[0], regText[1], regText[2], regText[3]} {
			copy(rec[o[0]:o[0]+o[1]-1], texts[i+j])
		}
		a := AccountOf(rec)
		sum.Add([]byte(a.Settings.DisplayName))
		for _, f := range regFields(&a.Registration) {
			sum.Add([]byte(*f))
		}
		PutAccount(rec, a)
		sum.Add(rec)
	}
	sum.Check(t, "f629bbe18371a12841642faa6c70301d")
}
