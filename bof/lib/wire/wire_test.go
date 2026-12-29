// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package wire

import (
	"math"
	"reflect"
	"testing"

	"bof/lib/svcmsg"
)

type text []byte

type inner struct {
	Win int `json:"win"`
}

type Flat struct {
	Level uint32 `json:"level"`
}

type Counts struct {
	Posts int64 `json:"posts"`
}

type all struct {
	ID     uint32 `json:"id"`
	Name   string `json:"name"`
	Raw    text   `json:"raw"`
	On     bool   `json:"on"`
	Small  uint8  `json:"small"`
	Zero   int    `json:"zero"`
	Ptr    *int64 `json:"ptr,omitempty"`
	Nil    *int64 `json:"nil,omitempty"`
	Game   inner  `json:"game"`
	Opt    *inner `json:"opt,omitempty"`
	OptNil *inner `json:"opt2,omitempty"`
	Flat
	Counts `json:"bbs"`
	List   []string `json:"list"`
	Nested []int    `json:"nested"`
	hidden int
	NoTag  int
}

func TestRoundTrip(t *testing.T) {
	zero := int64(0)
	v := all{Name: "x\ny", Raw: text{0xa4, 0, 0xff}, On: true, Small: 255, Ptr: &zero,
		Game: inner{-3}, Opt: &inner{2}, Flat: Flat{math.MaxUint32}, Counts: Counts{math.MinInt64},
		List: []string{"a", "b"}, Nested: []int{1, 2}, hidden: 1, NoTag: 1}
	m := Msg(&v)
	var keys []string
	for _, f := range m {
		keys = append(keys, f.Key+"="+string(f.Value))
	}
	want := []string{"id=0", "name=x\ny", "raw=\xa4\x00\xff", "on=1", "small=255", "ptr=0",
		"game_win=-3", "opt_win=2", "level=4294967295", "bbs_posts=-9223372036854775808", "list=a", "list=b", "nested=[1,2]"}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("%q", keys)
	}
	var got all
	if err := Get(m, &got); err != nil {
		t.Fatal(err)
	}
	v.hidden, v.NoTag = 0, 0
	if !reflect.DeepEqual(got, v) {
		t.Errorf("%+v, want %+v", got, v)
	}
}

func TestBad(t *testing.T) {
	for k, v := range map[string]string{"id": "-1", "small": "256", "on": "yes", "ptr": "", "nested": "x"} {
		var a all
		if err := Get(svcmsg.Msg{{Key: k, Value: []byte(v)}}, &a); err != ErrField {
			t.Errorf("%s %q: %v", k, v, err)
		}
	}
}

func TestList(t *testing.T) {
	var m svcmsg.Msg
	m.Add("next_page", "x")
	Add(&m, all{ID: 1, Name: "a"})
	Add(&m, all{})
	Add(&m, all{ID: 3})
	l, err := List[all](m, "id")
	if err != nil || len(l) != 3 || l[0].Name != "a" || l[1].ID != 0 || l[2].ID != 3 {
		t.Errorf("%+v %v", l, err)
	}
	if l, err := List[all](nil, "id"); err != nil || len(l) != 0 {
		t.Errorf("%+v %v", l, err)
	}
}

type custom []byte

func (c custom) MarshalWire() []byte { return append([]byte("w:"), c...) }
func (c *custom) UnmarshalWire(b []byte) error {
	if len(b) < 2 || b[0] != 'w' || b[1] != ':' {
		return ErrField
	}
	*c = append(custom{}, b[2:]...)
	return nil
}

func TestMarshaler(t *testing.T) {
	type box struct {
		A custom  `json:"a"`
		B *custom `json:"b,omitempty"`
	}
	b := custom("hi")
	m := Msg(box{A: custom("ok"), B: &b})
	if m.Text("a") != "w:ok" || m.Text("b") != "w:hi" {
		t.Fatalf("got %q", m)
	}
	var got box
	if err := Get(m, &got); err != nil {
		t.Fatal(err)
	}
	if string(got.A) != "ok" || got.B == nil || string(*got.B) != "hi" {
		t.Fatalf("got %+v", got)
	}
	if err := Get(svcmsg.Msg{{Key: "a", Value: []byte("bad")}}, &got); err != ErrField {
		t.Fatalf("err = %v, want ErrField", err)
	}
}
