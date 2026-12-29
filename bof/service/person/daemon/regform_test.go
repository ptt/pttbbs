// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"testing"

	"bof/service/person/store"
)

func TestHasRejectWord(t *testing.T) {
	if hasRejectWord("我是 TEST", []string{"abc", "Test"}) == "" || hasRejectWord("王小明", []string{"Test"}) != "" {
		t.Fatal("reject words are matched wrong")
	}
}

func boolPtr(v bool) *bool { return &v }

func TestValidateRegForm(t *testing.T) {
	cases := []struct {
		name string
		in   store.RegForm
		ok   bool
	}{
		{
			name: "valid domestic",
			in: store.RegForm{
				Realname:     "王小明",
				Career:       "台大資工系",
				Address:      "台北市大安區羅斯福路四段1號",
				IsLivingInTW: boolPtr(true),
			},
			ok: true,
		},
		{
			name: "valid overseas",
			in: store.RegForm{
				Realname:     "王小明",
				Career:       "Software Eng",
				Address:      "1600 Amphitheatre Pkwy",
				IsLivingInTW: boolPtr(false),
			},
			ok: true,
		},
		{
			name: "realname too short",
			in: store.RegForm{
				Realname: "王",
				Career:   "台大資工系",
				Address:  "台北市大安區羅斯福路四段1號",
			},
			ok: false,
		},
		{
			name: "long domestic fits DB limit",
			in: store.RegForm{
				Realname: "王小明",
				Career:   "台大資工系",
				Address:  "台北市大安區羅斯福路四段一百二十三巷四十五弄六十七號八樓之九室",
			},
			ok: true,
		},
		{
			name: "realname too long",
			in: store.RegForm{
				Realname: "王大明明明明明明明明明明明明明明明明明明明明明明明明明明明明明",
				Career:   "台大資工系",
				Address:  "台北市大安區羅斯福路四段1號",
			},
			ok: false,
		},
		{
			name: "po box rejected",
			in: store.RegForm{
				Realname: "王小明",
				Career:   "台大資工系",
				Address:  "台北市大安區郵政信箱123號",
			},
			ok: false,
		},
		{
			name: "incomplete domestic suffix",
			in: store.RegForm{
				Realname: "王小明",
				Career:   "台大資工系",
				Address:  "台北市大安區羅斯福路",
			},
			ok: false,
		},
		{
			name: "missing city domestic",
			in: store.RegForm{
				Realname: "王小明",
				Career:   "台大資工系",
				Address:  "大安區羅斯福路四段1號",
			},
			ok: false,
		},
		{
			name: "address too long",
			in: store.RegForm{
				Realname: "王小明",
				Career:   "台大資工系",
				Address:  "台北市大安區羅斯福路四段一百二十三巷四十五弄六十七號八樓之九室" +
					"台北市大安區羅斯福路四段一百二十三巷四十五弄六十七號八樓之九室" +
					"台北市大安區羅斯福路四段一百二十三巷四十五弄六十七號八樓之九室",
			},
			ok: false,
		},
	}

	for _, tc := range cases {
		err := validateRegForm(tc.in)
		if tc.ok && err != nil {
			t.Errorf("%s: unexpected error: %v", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
}
