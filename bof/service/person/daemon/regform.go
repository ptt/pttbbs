// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"bof/lib/flags"
	"bof/lib/svcmsg"
	"bof/lib/svctext"
	"bof/lib/wire"
	"bof/service/person/profile"
	"bof/service/person/protocol"
	"bof/service/person/store"
	"bof/siteapi"
)

// RegFormView is a registration form enriched with account metadata.
type RegFormView struct {
	store.RegForm
	Username      string `json:"username,omitempty"`
	AdminName     string `json:"admin_name,omitempty"`
	NeedApproval  bool   `json:"bbs_need_approval,omitempty"`
	IsBM          bool   `json:"bbs_is_bm,omitempty"`
	Nickname      string `json:"bbs_nickname,omitempty"`
	FirstLoginAt  int64  `json:"bbs_firstlogin_at,omitempty"`
	LastLoginAt   int64  `json:"bbs_lastlogin_at,omitempty"`
	NumLoginDays  int64  `json:"bbs_numlogindays,omitempty"`
	NumPosts      int64  `json:"bbs_numposts,omitempty"`
	Over18        bool   `json:"bbs_over_18,omitempty"`
	Justify       string `json:"bbs_justify,omitempty"`
	EmailVerified bool   `json:"bbs_email_verified,omitempty"`
}

// truncate cuts s to maxBytes, as the record of the BBS has it.
func truncate(s string, maxBytes int) store.Text {
	s = strings.TrimSpace(s)
	n := 0
	for i, r := range s {
		if n += profile.Width(string(r)); n > maxBytes {
			return store.Text(s[:i])
		}
	}
	return store.Text(s)
}

func (s *Server) regFormView(rf *store.RegForm) RegFormView {
	v := RegFormView{RegForm: *rf}
	if p, err := s.store.Get(rf.PersonID); err == nil {
		v.Username = p.Name
	}
	if f, err := s.accountRec(rf.PersonID); err == nil {
		v.NeedApproval = (f.Userlevel & flags.PersonBBSNeedsApproval) != 0
		v.IsBM = (f.Userlevel & flags.PersonBBSModeratorAllowed) != 0
		v.Nickname = svctext.Visible(string(f.Settings.DisplayName))
		v.FirstLoginAt = int64(f.Firstlogin)
		v.Over18 = f.Settings.ShowNSFW != 0
		v.Justify = svctext.Visible(string(f.Registration.Justify))
		if c, err := s.store.Counters(rf.PersonID, &f.Counters); err == nil {
			v.LastLoginAt = c.LastLogin
			v.NumLoginDays = c.NumLoginDays
			v.NumPosts = c.NumPosts
		}
		if e := string(f.Registration.Email); store.NormalizeEmail(e) != "" {
			// Of a decided form, the one it had then.
			if v.Email == "" || rf.Status == store.RegFormPending {
				v.Email = e
			}
			if users, err := s.store.EmailUsers(e); err == nil {
				for _, u := range users {
					if u.ID == rf.PersonID {
						v.EmailVerified = true
						break
					}
				}
			}
		}
	}
	if rf.AdminID != 0 {
		if p, err := s.store.Get(rf.AdminID); err == nil {
			v.AdminName = p.Name
		}
	}
	return v
}

// readEtc is the text of a file in etc/; "": none.
func (s *Server) readEtc(name string) string {
	raw, err := os.ReadFile(filepath.Join(s.BBSHome, "etc", name))
	if s.BBSHome == "" || err != nil {
		return ""
	}
	return siteapi.Legacy.Show(raw)
}

// Profile is what account id has told of itself, for the next form.
func (s *Server) Profile(id uint32) (profile.Profile, error) {
	f, err := s.accountRec(id)
	if err != nil {
		return profile.Profile{}, err
	}
	r := &f.Registration
	return profile.Profile{Realname: svctext.Visible(string(r.Realname)),
		Career: svctext.Visible(string(r.Career)), Address: svctext.Visible(string(r.Address))}, nil
}

// SubmitRegForm validates and queues a registration form for account id.
func (s *Server) SubmitRegForm(id uint32, in store.RegForm) (*RegFormView, error) {
	f, err := s.accountRec(id)
	if err != nil {
		return nil, err
	}
	if f.Userlevel&flags.PersonAcceptedApplication != 0 {
		return nil, store.ErrRegFormDecided
	}
	in.IsLivingInTW = nil // no longer asked: the address is in Taiwan
	p := profile.Profile{Realname: in.Realname, Career: in.Career, Address: in.Address}
	if err := p.Check(profile.Form, s.readEtc); err != nil {
		return nil, err
	}
	if in.Lasthost == "" {
		in.Lasthost = f.LastHost
	}
	rf, err := s.store.SubmitRegForm(id, in)
	if err != nil {
		return nil, err
	}
	realname := truncate(rf.Realname, profile.Account[profile.Realname])
	career := truncate(rf.Career, profile.Account[profile.Career])
	address := truncate(rf.Address, profile.Account[profile.Address])
	justify := store.Text("<Manual>")
	if _, _, err := s.ChangeRegistration(id, &store.RegistrationChange{
		Realname: &realname,
		Career:   &career,
		Address:  &address,
		Justify:  &justify,
	}, "regform submitted"); err != nil {
		log.Printf("[person.svc] REGFORM_SUBMIT #%d: ChangeRegistration failed: %v", id, err)
	}
	v := s.regFormView(rf)
	log.Printf("[person.svc] REGFORM_SUBMIT %s #%d: app #%d", f.UserID, id, rf.ID)
	return &v, nil
}

// GetRegForm returns the latest registration form of account id.
func (s *Server) GetRegForm(id uint32) (*RegFormView, error) {
	rf, err := s.store.GetRegForm(id)
	if err != nil {
		return nil, err
	}
	v := s.regFormView(rf)
	return &v, nil
}

// ListRegForms returns registration forms ordered oldest-first for pending items.
func (s *Server) ListRegForms(unreadOnly bool, limit int, cursor string) ([]RegFormView, string, error) {
	forms, next, err := s.store.ListRegForms(unreadOnly, limit, cursor)
	if err != nil {
		return nil, "", err
	}
	apps := make([]RegFormView, 0, len(forms))
	for i := range forms {
		apps = append(apps, s.regFormView(&forms[i]))
	}
	return apps, next, nil
}

// ApproveRegForm approves or denies appID on behalf of adminID.
func (s *Server) ApproveRegForm(appID, adminID uint32, approve bool, denyReason string) (*RegFormView, error) {
	if !approve && strings.TrimSpace(denyReason) == "" {
		return nil, fmt.Errorf("%w: deny_reason is required", errBadRequest)
	}
	email := ""
	if pid, err := s.store.RegFormPersonID(appID); err == nil {
		if f, err := s.accountRec(pid); err == nil {
			email = string(f.Registration.Email)
		}
	}
	rf, err := s.store.DecideRegForm(appID, adminID, approve, denyReason, email)
	if err != nil {
		return nil, err
	}
	adminName := strconv.FormatUint(uint64(adminID), 10)
	if p, err := s.store.Get(adminID); err == nil && p.Name != "" {
		adminName = p.Name
	}
	if approve {
		realname := truncate(rf.Realname, profile.Account[profile.Realname])
		career := truncate(rf.Career, profile.Account[profile.Career])
		address := truncate(rf.Address, profile.Account[profile.Address])
		justify := store.Text(fmt.Sprintf("[%s] %s", adminName, time.Now().Format("01/02/2006 15:04:05 Mon")))
		c := &store.RegistrationChange{
			Realname: &realname,
			Career:   &career,
			Address:  &address,
			Justify:  &justify,
			Set:      flags.PersonAcceptedApplication | flags.PersonCanCreatePost,
		}
		if _, _, err := s.ChangeRegistration(rf.PersonID, c, "regform approved by "+adminName); err != nil {
			log.Printf("[person.svc] REGFORM_APPROVE #%d: ChangeRegistration failed: %v", appID, err)
			return nil, err
		}
	}
	v := s.regFormView(rf)
	action := "denied"
	if approve {
		action = "approved"
	}
	log.Printf("[person.svc] REGFORM_APPROVE app #%d (%s #%d): %s by %s", appID, v.Username, rf.PersonID, action, adminName)
	return &v, nil
}

// ImportRegFormEventInput is an entry of register.log.
type ImportRegFormEventInput struct {
	Username  string `json:"username"`
	AdminName string `json:"admin_name,omitempty"`
	store.RegFormEvent
}

// ImportRegFormEvents keeps entries of register.log, and counts what came of
// them (store.RegFormEvent*). It may be run again.
func (s *Server) ImportRegFormEvents(entries []ImportRegFormEventInput) (map[string]int, error) {
	n := map[string]int{}
	for _, in := range entries {
		id, err := s.store.ByName(in.Username)
		if err != nil {
			return n, err
		}
		f, err := s.accountRec(id)
		if err != nil { // no such account now
			n[store.RegFormEventSkipped]++
			continue
		}
		e := in.RegFormEvent
		if in.AdminName != "" {
			e.AdminID, _ = s.store.ByName(in.AdminName)
		}
		how, err := s.store.ImportRegFormEvent(id, e, int64(f.Firstlogin))
		if err != nil {
			return n, err
		}
		n[how]++
	}
	return n, nil
}

// regFormHistItem is an event of the whole site.
type regFormHistItem struct {
	store.RegFormEvent
	PersonID  uint32 `json:"person_id"`
	Username  string `json:"username,omitempty"`
	AdminName string `json:"admin_name,omitempty"`
}

// regFormHistoryAll gives the newest events of the site (limit 0: all).
func (s *Server) regFormHistoryAll(limit int) ([]regFormHistItem, error) {
	names := map[uint32]string{}
	resolve := func(id uint32) string {
		if id == 0 {
			return ""
		}
		n, ok := names[id]
		if !ok {
			if p, err := s.store.Get(id); err == nil {
				n = p.Name
			}
			names[id] = n
		}
		return n
	}
	var items []regFormHistItem
	err := s.store.ScanRegFormHistory(func(pid uint32, e store.RegFormEvent) bool {
		items = append(items, regFormHistItem{RegFormEvent: e, PersonID: pid,
			Username: resolve(pid), AdminName: resolve(e.AdminID)})
		return true
	})
	sort.Slice(items, func(i, j int) bool {
		if items[i].Time != items[j].Time {
			return items[i].Time > items[j].Time
		}
		if items[i].PersonID != items[j].PersonID {
			return items[i].PersonID > items[j].PersonID
		}
		return items[i].AppID > items[j].AppID
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, err
}

// The forms are lists of RegFormView; the histories JSON, for person.ctl.
func init() {
	register(map[string]command{
		protocol.CmdRegformSubmit: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			id := r.ID("id")
			in := store.RegForm{Realname: r.Text("bbs_realname"), Career: r.Text("bbs_career"),
				Address: r.Text("bbs_address"), Email: r.Text("bbs_email"), Lasthost: r.Text("bbs_lasthost")}
			return checked(r, func() (svcmsg.Msg, error) { return fields(s.SubmitRegForm(id, in)) })
		}},
		protocol.CmdRegformGet: ofID(func(s *Server, id uint32) (svcmsg.Msg, error) { return fields(s.GetRegForm(id)) }),
		protocol.CmdRegformHistory: ofID(func(s *Server, id uint32) (svcmsg.Msg, error) {
			h, err := s.store.RegFormHistory(id)
			return doc("history", h, err)
		}),
		protocol.CmdRegformHistoryAll: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			limit := r.U32("limit")
			return checked(r, func() (svcmsg.Msg, error) {
				h, err := s.regFormHistoryAll(int(limit))
				return doc("history", h, err)
			})
		}},
		// "entries" is JSON ([]ImportRegFormEventInput), "counts" too.
		protocol.CmdImportRegformEvents: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			var entries []ImportRegFormEventInput
			if json.Unmarshal([]byte(r.Raw("entries")), &entries) != nil {
				return nil, errBadField
			}
			n, err := s.ImportRegFormEvents(entries)
			return doc("counts", n, err)
		}},
		protocol.CmdRegformDelete: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			id, by := r.U32("id"), r.U32("admin_id")
			return checked(r, func() (svcmsg.Msg, error) { return nil, s.store.DropRegForm(id, by) })
		}},
		protocol.CmdRegformCount: {run: func(s *Server, _ *request) (svcmsg.Msg, error) {
			n, err := s.store.CountPendingRegForms()
			return number("count", int64(n)), err
		}},
		protocol.CmdRegformList: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			unread, limit := r.Bool("unread_only"), r.U32("limit")
			return checked(r, func() (m svcmsg.Msg, err error) {
				forms, next, err := s.ListRegForms(unread, int(limit), r.Raw("page_cursor"))
				m.Add("next_page", next)
				for _, f := range forms {
					wire.Add(&m, f)
				}
				return m, err
			})
		}},
		protocol.CmdRegformApprove: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			id, by, approve := r.U32("id"), r.U32("admin_id"), r.Bool("approve")
			return checked(r, func() (svcmsg.Msg, error) {
				return fields(s.ApproveRegForm(id, by, approve, r.Text("deny_reason")))
			})
		}},
	})
}
