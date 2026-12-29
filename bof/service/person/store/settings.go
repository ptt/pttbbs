// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// The personal settings of an account, in core/:
//
//	'o' id -> settings (JSON): the nickname (Lemmy's person.display_name),
//	          show_nsfw (Lemmy's; the BBS's over 18) and the BBS-only flags, login view, signature, comment
//	          theme, pager and invisibility; synced
//	'x' id -> extra (JSON, BBS-only): the angel, bought mailboxes and
//	          chess records; synced
//
// The settings are what counts; the record of the BBS ('l') has a copy. The
// extra comes from the record until it changes.

import (
	"encoding/json"

	"github.com/cockroachdb/pebble"
)

// Settings are what an account chose for itself.
type Settings struct {
	DisplayName  Text   `json:"display_name"`
	ShowNSFW     uint8  `json:"show_nsfw"`
	UFlag        uint32 `json:"bbs_uflag"`
	LoginView    uint32 `json:"bbs_loginview"`
	Signature    uint8  `json:"bbs_signature"`
	CommentTheme uint8  `json:"bbs_comment_theme"`
	Pager        uint8  `json:"bbs_pager"`
	Invisible    uint8  `json:"bbs_invisible"`
}

// Chess is the record of a game: won, lost, tied.
type Chess struct {
	Win  int `json:"win"`
	Lose int `json:"lose"`
	Tie  int `json:"tie"`
}

// Extra are the BBS-only odds and ends of an account.
type Extra struct {
	MyAngel        Text  `json:"bbs_myangel"`
	TimeSetAngel   int64 `json:"bbs_timesetangel,omitempty"`
	TimePlayAngel  int64 `json:"bbs_timeplayangel,omitempty"`
	ExMailbox      int64 `json:"bbs_exmailbox"`
	Five           Chess `json:"bbs_five"`
	Chc            Chess `json:"bbs_chc"`
	ChessEloRating int   `json:"bbs_chess_elo_rating"`
}

// SettingsChange sets the fields not nil, sets and clears flags, and adds
// the deltas (results below 0 are 0), at once.
type SettingsChange struct {
	DisplayName    *Text   `json:"display_name,omitempty"`
	ShowNSFW       *uint8  `json:"show_nsfw,omitempty"`
	UFlagSet       uint32  `json:"bbs_uflag_set,omitempty"`
	UFlagClear     uint32  `json:"bbs_uflag_clear,omitempty"`
	LoginView      *uint32 `json:"bbs_loginview,omitempty"`
	Signature      *uint8  `json:"bbs_signature,omitempty"`
	CommentTheme   *uint8  `json:"bbs_comment_theme,omitempty"`
	Pager          *uint8  `json:"bbs_pager,omitempty"`
	Invisible      *uint8  `json:"bbs_invisible,omitempty"`
	MyAngel        *Text   `json:"bbs_myangel,omitempty"`
	TimeSetAngel   *int64  `json:"bbs_timesetangel,omitempty"`
	TimePlayAngel  *int64  `json:"bbs_timeplayangel,omitempty"`
	ExMailbox      int64   `json:"bbs_exmailbox,omitempty"`
	Five           Chess   `json:"bbs_five,omitempty"`
	Chc            Chess   `json:"bbs_chc,omitempty"`
	ChessEloRating *int    `json:"bbs_chess_elo_rating,omitempty"`
}

func (c *SettingsChange) settingsChanged() bool {
	return c.DisplayName != nil || c.ShowNSFW != nil || c.UFlagSet|c.UFlagClear != 0 || c.LoginView != nil ||
		c.Signature != nil || c.CommentTheme != nil || c.Pager != nil || c.Invisible != nil
}

func (c *SettingsChange) extraChanged() bool {
	return c.MyAngel != nil || c.TimeSetAngel != nil || c.TimePlayAngel != nil ||
		c.ExMailbox != 0 || c.Five != (Chess{}) || c.Chc != (Chess{}) || c.ChessEloRating != nil
}

func setIf[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

func (g *Chess) add(d Chess) {
	g.Win = max(g.Win+d.Win, 0)
	g.Lose = max(g.Lose+d.Lose, 0)
	g.Tie = max(g.Tie+d.Tie, 0)
}

func (c *SettingsChange) apply(s *Settings, x *Extra) {
	if c.DisplayName != nil {
		s.DisplayName = append(Text{}, *c.DisplayName...)
	}
	s.UFlag = (s.UFlag | c.UFlagSet) &^ c.UFlagClear
	setIf(&s.ShowNSFW, c.ShowNSFW)
	setIf(&s.LoginView, c.LoginView)
	setIf(&s.Signature, c.Signature)
	setIf(&s.CommentTheme, c.CommentTheme)
	setIf(&s.Pager, c.Pager)
	setIf(&s.Invisible, c.Invisible)
	if c.MyAngel != nil {
		x.MyAngel = append(Text{}, *c.MyAngel...)
	}
	setIf(&x.TimeSetAngel, c.TimeSetAngel)
	setIf(&x.TimePlayAngel, c.TimePlayAngel)
	x.ExMailbox = max(x.ExMailbox+c.ExMailbox, 0)
	x.Five.add(c.Five)
	x.Chc.add(c.Chc)
	setIf(&x.ChessEloRating, c.ChessEloRating)
}

// Settings returns the settings and extra of person id; those not kept
// yet come from fs and fx (as .PASSWDS has them).
func (s *Store) Settings(id uint32, fs *Settings, fx *Extra) (*Settings, *Extra, error) {
	var st Settings
	var x Extra
	if fs != nil {
		st = *fs
	}
	if fx != nil {
		x = *fx
	}
	if _, err := getJSON(s.db, idKey('o', id), &st); err != nil {
		return nil, nil, err
	}
	if _, err := getJSON(s.db, idKey('x', id), &x); err != nil {
		return nil, nil, err
	}
	return &st, &x, nil
}

// ChangeSettings changes the settings and extra of person id at once.
func (s *Store) ChangeSettings(id uint32, c *SettingsChange, fs *Settings, fx *Extra) (*Settings, *Extra, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	st, x, err := s.Settings(id, fs, fx)
	if err != nil {
		return nil, nil, err
	}
	c.apply(st, x)
	b := s.db.NewBatch()
	defer b.Close()
	if c.settingsChanged() {
		v, _ := json.Marshal(st)
		b.Set(idKey('o', id), v, nil)
	}
	if c.extraChanged() {
		v, _ := json.Marshal(x)
		b.Set(idKey('x', id), v, nil)
	}
	return st, x, b.Commit(pebble.Sync)
}

// Restore puts back what an account had (from a backup of its record), in
// one write: money, counters, permissions and role (not the 2FA),
// registration, settings and extra.
func (s *Store) Restore(id uint32, c *Counters, userlevel, role uint32, r *Registration,
	st *Settings, x *Extra) error {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	p, err := s.perms(id)
	if err != nil {
		return err
	}
	p.Userlevel, p.Role = &userlevel, &role
	b := s.db.NewBatch()
	defer b.Close()
	s.putMoney(b, id, c.Money)
	for _, kv := range []struct {
		k byte
		v any
	}{{'b', c.Moderation}, {'c', c.Activity}, {'w', p}, {'r', r}, {'o', st}, {'x', x}} {
		v, _ := json.Marshal(kv.v)
		b.Set(idKey(kv.k, id), v, nil)
	}
	return b.Commit(pebble.Sync)
}
