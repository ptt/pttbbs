// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include "shim.h"
*/
import "C"

import (
	"os"
	"path/filepath"

	"bof/service/bof/flow"
	"bof-site/big5uao"
)

func (BBS) CanReviewRegForm(a flow.Actor) error {
	return call(func(c []*C.char) C.int { return C.shim_can_review_regform(c[0]) }, a.Name)
}

func (BBS) RegFormDecided(person, rejection string) error {
	return call(func(c []*C.char) C.int { return C.shim_regform_decided(c[0], c[1]) }, person, rejection)
}

func (BBS) ReadRegFile(name string) string {
	raw, err := os.ReadFile(filepath.Join("etc", name))
	if err != nil {
		return ""
	}
	return big5uao.DecodeSGR66(raw)
}

func (BBS) LogRegReview(line string) error {
	f, err := os.OpenFile("log/validate_reg.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(line)
	return err
}
