// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"errors"
	"log"
	"regexp"
	"unicode/utf8"

	"bof/lib/textfix"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

func (s *Server) repair(spec protocol.Repair, communities []string) (storage.RepairStats, error) {
	if !spec.StripNUL && spec.Filter == "" {
		return storage.RepairStats{}, errors.New("nothing to do: give -strip-nul or -filter")
	}
	var re *regexp.Regexp
	if spec.Match != "" {
		var err error
		if re, err = regexp.Compile(spec.Match); err != nil {
			return storage.RepairStats{}, err
		}
	}
	var ext *textfix.Filter
	if spec.Filter != "" {
		var err error
		if ext, err = textfix.StartFilter(spec.Filter, "utf8"); err != nil {
			return storage.RepairStats{}, err
		}
		defer ext.Close()
	}
	fix := func(text string) (string, bool, error) {
		if re != nil && !re.MatchString(text) {
			return text, false, nil
		}
		b, changed := []byte(text), false
		if spec.StripNUL {
			if out, ok := textfix.StripNUL(b); ok {
				b, changed = out, true
			}
		}
		if ext != nil {
			out, ok, err := ext.Call(b)
			if err != nil {
				return "", false, err
			}
			if ok {
				if !utf8.Valid(out) {
					return "", false, errors.New("the filter answered text that is not UTF-8")
				}
				b, changed = out, true
			}
		}
		return string(b), changed, nil
	}
	return s.storage.Repair(storage.RepairOptions{
		Communities: communities, Comments: spec.Comments, DryRun: spec.DryRun, Fix: fix,
		Progress: func(msg string) { log.Printf("[nest.svc] repair: %s", msg) },
	})
}
