// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Personal settings ('p'+id+'o') and BBS-only extra ('p'+id+'x') in core/.

import (
	"encoding/json"

	"github.com/cockroachdb/pebble"
)

// Settings are what an account chose for itself.
type Settings struct {
	DisplayName  Text   `json:"display_name,omitempty"`
	ShowNSFW     uint8  `json:"show_nsfw,omitempty"`
	UFlag        uint32 `json:"bbs_uflag,omitempty"`
	LoginView    uint32 `json:"bbs_loginview,omitempty"`
	Signature    uint8  `json:"bbs_signature,omitempty"`
	CommentTheme uint8  `json:"bbs_comment_theme,omitempty"`
	Pager        uint8  `json:"bbs_pager,omitempty"`
	Invisible    uint8  `json:"bbs_invisible,omitempty"`
}

func (st *Settings) isZero() bool {
	return len(st.DisplayName) == 0 && st.ShowNSFW == 0 && st.UFlag == 0 &&
		st.LoginView == 0 && st.Signature == 0 && st.CommentTheme == 0 &&
		st.Pager == 0 && st.Invisible == 0
}

func putSettings(b *pebble.Batch, id uint32, st *Settings) {
	if st == nil || st.isZero() {
		b.Delete(subKey(id, 'o'), nil)
		return
	}
	v, _ := json.Marshal(st)
	b.Set(subKey(id, 'o'), v, nil)
}

// Chess is the record of a game: won, lost, tied.
type Chess struct {
	Win  int `json:"win,omitempty"`
	Lose int `json:"lose,omitempty"`
	Tie  int `json:"tie,omitempty"`
}

// Extra are the BBS-only odds and ends of an account.
type Extra struct {
	MyAngel        Text  `json:"bbs_myangel,omitempty"`
	TimeSetAngel   int64 `json:"bbs_timesetangel,omitempty"`
	TimePlayAngel  int64 `json:"bbs_timeplayangel,omitempty"`
	ExMailbox      int64 `json:"bbs_exmailbox,omitempty"`
	Five           Chess `json:"bbs_five,omitempty"`
	Chc            Chess `json:"bbs_chc,omitempty"`
	ChessEloRating int   `json:"bbs_chess_elo_rating,omitempty"`
}

func (x *Extra) isZero() bool {
	return len(x.MyAngel) == 0 && x.TimeSetAngel == 0 && x.TimePlayAngel == 0 &&
		x.ExMailbox == 0 && x.Five == (Chess{}) && x.Chc == (Chess{}) && x.ChessEloRating == 0
}

func putExtra(b *pebble.Batch, id uint32, x *Extra) {
	if x == nil || x.isZero() {
		b.Delete(subKey(id, 'x'), nil)
		return
	}
	v, _ := json.Marshal(x)
	b.Set(subKey(id, 'x'), v, nil)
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

// Settings returns the settings and extra of person id.
func (s *Store) Settings(id uint32) (*Settings, *Extra, error) {
	var st Settings
	var x Extra
	if _, err := getJSON(s.db, subKey(id, 'o'), &st); err != nil {
		return nil, nil, err
	}
	if _, err := getJSON(s.db, subKey(id, 'x'), &x); err != nil {
		return nil, nil, err
	}
	return &st, &x, nil
}

// ChangeSettings changes the settings and extra of person id at once.
func (s *Store) ChangeSettings(id uint32, c *SettingsChange) (*Settings, *Extra, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	st, x, err := s.Settings(id)
	if err != nil {
		return nil, nil, err
	}
	c.apply(st, x)
	b := s.db.NewBatch()
	defer b.Close()
	if c.settingsChanged() {
		putSettings(b, id, st)
	}
	if c.extraChanged() {
		putExtra(b, id, x)
	}
	return st, x, b.Commit(pebble.Sync)
}

// Restore puts back what an account had (from a backup of its record), in
// one write: money, counters, permissions and role (not the password or 2FA),
// registration, settings and extra.
func (s *Store) Restore(id uint32, c *Counters, userlevel, role uint32, r *Registration,
	st *Settings, x *Extra) error {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	p, err := s.Perms(id)
	if err != nil {
		return err
	}
	p.Userlevel, p.Role = userlevel, role
	b := s.db.NewBatch()
	defer b.Close()
	putMoney(b, id, c.Money)
	putModeration(b, id, c.Moderation)
	putActivity(b, id, c.Activity)
	putPerms(b, id, p)
	putRegistration(b, id, r)
	putSettings(b, id, st)
	putExtra(b, id, x)
	return b.Commit(pebble.Sync)
}
