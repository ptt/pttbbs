// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package siteconst

import (
	"slices"
	"strings"
	"testing"

	"bof/siteapi"
)

func same[T ~string](t *testing.T, what string, got []T, c []string) {
	texts := make([]string, len(got))
	for i, s := range got {
		texts[i] = string(s)
	}
	if !slices.Equal(texts, c) {
		t.Errorf("%s: %q, C has %q", what, texts, c)
	}
}

func TestAbilitiesOfC(t *testing.T) {
	same(t, "abilities", siteapi.Abilities, abilities)
	same(t, "denials", siteapi.Denials, denials)
}

func TestFieldsOfC(t *testing.T) {
	seen := map[siteapi.FieldKey]bool{}
	var got []string
	for _, f := range siteapi.Fields {
		k := siteapi.FieldKey{Scope: f.Scope, Field: f.Name}
		if seen[k] {
			t.Errorf("duplicate field %v", k)
		}
		seen[k] = true
		got = append(got, string(f.Name)+" "+strings.ToUpper(string(f.Scope)+" "+string(f.Type)))
		if FieldFiles[k] == "" {
			t.Errorf("no file has %v", k)
		}
	}
	same(t, "fields", got, fields)
	if len(FieldFiles) != len(got) {
		t.Errorf("%d files for %d fields", len(FieldFiles), len(got))
	}
}
