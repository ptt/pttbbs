// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// shownAs are the countries not by the names that Unicode CLDR has for
// Taiwan: the character that posts always had, and without "special
// administrative region".
var shownAs = map[string]string{"TW": "臺灣", "HK": "香港", "MO": "澳門"}

var regions = display.Regions(language.MustParse("zh-TW"))

// countryName is the name of the country of a code of ISO 3166-1, "" if there
// is none.
func countryName(code string) string {
	if v := shownAs[code]; v != "" {
		return v
	}
	r, err := language.ParseRegion(code)
	if err != nil || !r.IsCountry() {
		return ""
	}
	return regions.Name(r)
}
