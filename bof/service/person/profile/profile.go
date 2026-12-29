// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package profile checks what people tell of themselves to have an account:
// their real name, where they study or work, and an address in Taiwan. The
// rules are the same for new accounts and registration forms, and for mbbsd
// and the web: bof.svc and person.svc both use this.
package profile

import (
	"fmt"
	"math"
	"strings"

	"bof/siteapi"
)

// Field is a field, by its name in requests.
type Field string

const (
	Realname Field = "bbs_realname"
	Career   Field = "bbs_career"
	Address  Field = "bbs_address"
)

// Limits are the longest texts taken, in bytes of the records of the BBS.
type Limits map[Field]int

var (
	// Account is what the record of an account holds (userec_t).
	Account = Limits{Realname: 19, Career: 39, Address: 49}
	// Form is what a registration form holds.
	Form = Limits{Realname: 60, Career: 120, Address: 160}
)

// Error is a field that is not taken: a name (bbs_invalid_realname, ...),
// and why, for the user.
type Error struct{ Name, Message string }

func (e *Error) Error() string { return e.Name }

type rule struct {
	err     string // the name of the error
	min     int    // in those bytes, but spaces
	short   string
	bad     string
	label   string
	rejects string // the file of words not taken, in etc/
}

var rules = map[Field]rule{
	Realname: {"bbs_invalid_realname", 4, "請填寫真實姓名（至少 2 個中文字）。",
		"這個姓名似乎不正確。", "真實姓名", "reg_reject_str.name"},
	Career: {"bbs_invalid_career", 6, "請填寫完整的學校系所或服務單位。",
		"這個學校系所或服務單位似乎不正確。", "學校系所或服務單位", "reg_reject_str.career"},
	Address: {"bbs_invalid_address", 15, "這個地址似乎不完整。",
		"這個地址似乎不正確。", "聯絡地址", "reg_reject_str.addr"},
}

// Check tells what is wrong with one field; nil: nothing. read gives the
// text of a file in etc/ ("": none).
func Check(f Field, value string, lim Limits, read func(name string) string) error {
	r, ok := rules[f]
	if !ok {
		return &Error{"invalid_body_field", string(f)}
	}
	value = strings.TrimSpace(value)
	fail := func(why string) error { return &Error{r.err, why} }
	if f == Address && (strings.Contains(value, "信箱") || strings.Contains(value, "郵政")) {
		return fail("聯絡地址不接受郵政信箱。")
	}
	if Width(strings.Join(strings.Fields(value), "")) < r.min {
		return fail(r.short)
	}
	if n := lim[f]; Width(value) > n {
		return fail(fmt.Sprintf("%s太長了，最多 %d 個中文字。", r.label, n/2))
	}
	if f == Address {
		if !strings.ContainsAny(value, "市巿縣") {
			return fail("請填台灣的地址（含縣市及門牌），人在海外請填戶籍或親友地址。")
		}
		for _, end := range []string{"段", "路", "巷", "弄", "區", "市", "街"} {
			if strings.HasSuffix(value, end) {
				return fail("這個地址似乎不完整，請填到門牌號碼。")
			}
		}
	}
	lower := strings.ToLower(value)
	for _, w := range strings.Split(read(r.rejects), "\n") {
		w = strings.TrimSpace(w)
		if w != "" && !strings.HasPrefix(w, "#") && strings.Contains(lower, strings.ToLower(w)) {
			return fail(r.bad)
		}
	}
	return nil
}

// Profile has them all.
type Profile struct{ Realname, Career, Address string }

// Check is the first field that is wrong, or nil.
func (p Profile) Check(lim Limits, read func(name string) string) error {
	for _, f := range []struct {
		field Field
		value string
	}{{Realname, p.Realname}, {Career, p.Career}, {Address, p.Address}} {
		if err := Check(f.field, f.value, lim, read); err != nil {
			return err
		}
	}
	return nil
}

// Width is the bytes of s in the records of the BBS.
func Width(s string) int { return len(siteapi.Legacy.EncodeText(s, math.MaxInt)) }
