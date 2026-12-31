// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"fmt"
	"slices"
	"strings"
)

// The ways to have an account accepted that a site may open (methods of the
// config). Whether an account may use one is up to who asks.
var allMethods = []string{"manual", "email", "sms"}

// ParseMethods takes a list of methods, in the order to offer them.
func ParseMethods(list string) ([]string, error) {
	out := []string{}
	for _, m := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		if !slices.Contains(allMethods, m) {
			return nil, fmt.Errorf("unknown method %q (known: %s)", m, strings.Join(allMethods, ", "))
		}
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out, nil
}

// OpenMethods are s.Methods without those that cannot work now: sms needs
// its terms, and an SMS service unless noSMS.
func (s *Server) OpenMethods(noSMS bool) []string {
	return slices.DeleteFunc(slices.Clone(s.Methods), func(m string) bool {
		return m == "sms" && ((s.SMS.Insert == nil && !noSMS) || s.SMS.Terms == nil || !s.SMS.Terms())
	})
}
