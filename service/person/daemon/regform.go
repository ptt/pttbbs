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

	"pttbbs/big5uao"
	"pttbbs/person/store"
)

const (
	permPost         uint32 = 0o00000000010
	permBM           uint32 = 0o00000002000
	permNeedApproval uint32 = 0o00002000000
	maxRealnameLen          = 60
	maxCareerLen            = 120
	maxAddressLen           = 160
	recRealnameLen          = 19
	recCareerLen            = 39
	recAddressLen           = 49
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

// RegFormListResponse is returned by REGFORM_LIST.
type RegFormListResponse struct {
	Applications []RegFormView `json:"applications"`
	NextPage     string        `json:"next_page,omitempty"`
}

func truncateBig5(s string, maxBytes int) store.Text {
	out := make([]byte, 0, maxBytes)
	for _, r := range strings.TrimSpace(s) {
		b, _ := big5uao.EncodeLossy(string(r))
		if len(out)+len(b) > maxBytes {
			break
		}
		out = append(out, b...)
	}
	return store.Text(out)
}

func (s *Server) regFormView(rf *store.RegForm) RegFormView {
	v := RegFormView{RegForm: *rf}
	if p, err := s.store.Get(rf.PersonID); err == nil {
		v.Username = p.Name
	}
	if f, err := s.accountRec(rf.PersonID); err == nil {
		v.NeedApproval = (f.Userlevel & permNeedApproval) != 0
		v.IsBM = (f.Userlevel & permBM) != 0
		v.Nickname = big5uao.DecodeSGR66(f.Settings.DisplayName)
		v.FirstLoginAt = int64(f.Firstlogin)
		v.Over18 = f.Settings.ShowNSFW != 0
		v.Justify = big5uao.DecodeSGR66(f.Registration.Justify)
		if c, err := s.store.Counters(rf.PersonID, &f.Counters); err == nil {
			v.LastLoginAt = c.LastLogin
			v.NumLoginDays = c.NumLoginDays
			v.NumPosts = c.NumPosts
		}
		if e := string(f.Registration.Email); store.NormalizeEmail(e) != "" {
			if v.Email == "" {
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

func big5LenNoSpace(s string) int {
	n := 0
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '\u3000' {
			continue
		}
		b, _ := big5uao.EncodeLossy(string(r))
		n += len(b)
	}
	return n
}

func big5Len(s string) int {
	b, _ := big5uao.EncodeLossy(strings.TrimSpace(s))
	return len(b)
}

func validateRegForm(in store.RegForm) error {
	realname := strings.TrimSpace(in.Realname)
	career := strings.TrimSpace(in.Career)
	addr := strings.TrimSpace(in.Address)
	isTW := in.IsLivingInTW == nil || *in.IsLivingInTW

	if realname == "" || career == "" || addr == "" {
		return fmt.Errorf("%w: realname, career and address are required", errBadRequest)
	}
	if n := big5LenNoSpace(realname); n < 4 {
		return fmt.Errorf("%w: realname too short", errBadRequest)
	}
	if big5Len(realname) > maxRealnameLen {
		return fmt.Errorf("%w: realname too long (max %d Big5 bytes)", errBadRequest, maxRealnameLen)
	}
	if n := big5LenNoSpace(career); n < 6 {
		return fmt.Errorf("%w: career too short", errBadRequest)
	}
	if big5Len(career) > maxCareerLen {
		return fmt.Errorf("%w: career too long (max %d Big5 bytes)", errBadRequest, maxCareerLen)
	}
	if strings.Contains(addr, "信箱") || strings.Contains(addr, "郵政") {
		return fmt.Errorf("%w: P.O. box address is not allowed", errBadRequest)
	}
	if n := big5LenNoSpace(addr); n < 15 {
		return fmt.Errorf("%w: address too short", errBadRequest)
	}
	if big5Len(addr) > maxAddressLen {
		return fmt.Errorf("%w: address too long (max %d Big5 bytes)", errBadRequest, maxAddressLen)
	}
	if isTW {
		hasCity := strings.ContainsAny(addr, "市巿縣室")
		if !hasCity {
			return fmt.Errorf("%w: domestic address must include city or county", errBadRequest)
		}
		for _, bad := range []string{"段", "路", "巷", "弄", "區", "市", "街"} {
			if strings.HasSuffix(addr, bad) {
				return fmt.Errorf("%w: address appears incomplete", errBadRequest)
			}
		}
	}
	return nil
}

func loadRejectWords(path string) []string {
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	text := big5uao.DecodeSGR66(raw)
	var out []string
	for _, line := range strings.Split(text, "\n") {
		w := strings.TrimSpace(line)
		if w == "" || strings.HasPrefix(w, "#") {
			continue
		}
		out = append(out, w)
	}
	return out
}

func hasRejectWord(s string, words []string) string {
	for _, w := range words {
		if strings.Contains(s, w) {
			return w
		}
	}
	return ""
}

func (s *Server) validateRegFormWithRejects(in store.RegForm) error {
	if err := validateRegForm(in); err != nil {
		return err
	}
	if s.BBSHome == "" {
		return nil
	}
	etc := filepath.Join(s.BBSHome, "etc")
	if w := hasRejectWord(in.Realname, loadRejectWords(filepath.Join(etc, "reg_reject_str.name"))); w != "" {
		return fmt.Errorf("%w: realname contains rejected word", errBadRequest)
	}
	if w := hasRejectWord(in.Career, loadRejectWords(filepath.Join(etc, "reg_reject_str.career"))); w != "" {
		return fmt.Errorf("%w: career contains rejected word", errBadRequest)
	}
	if w := hasRejectWord(in.Address, loadRejectWords(filepath.Join(etc, "reg_reject_str.addr"))); w != "" {
		return fmt.Errorf("%w: address contains rejected word", errBadRequest)
	}
	return nil
}

// SubmitRegForm validates and queues a registration form for account id.
func (s *Server) SubmitRegForm(id uint32, in store.RegForm) (*RegFormView, error) {
	f, err := s.accountRec(id)
	if err != nil {
		return nil, err
	}
	if f.Userlevel&store.PermAccepted != 0 {
		return nil, store.ErrRegFormDecided
	}
	if err := s.validateRegFormWithRejects(in); err != nil {
		return nil, err
	}
	if in.Lasthost == "" {
		in.Lasthost = f.LastHost
	}
	rf, err := s.store.SubmitRegForm(id, in)
	if err != nil {
		return nil, err
	}
	realname := truncateBig5(rf.Realname, recRealnameLen)
	career := truncateBig5(rf.Career, recCareerLen)
	address := truncateBig5(rf.Address, recAddressLen)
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
func (s *Server) ListRegForms(unreadOnly bool, limit int, cursor string) (*RegFormListResponse, error) {
	forms, next, err := s.store.ListRegForms(unreadOnly, limit, cursor)
	if err != nil {
		return nil, err
	}
	apps := make([]RegFormView, 0, len(forms))
	for i := range forms {
		apps = append(apps, s.regFormView(&forms[i]))
	}
	return &RegFormListResponse{Applications: apps, NextPage: next}, nil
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
		realname := truncateBig5(rf.Realname, recRealnameLen)
		career := truncateBig5(rf.Career, recCareerLen)
		address := truncateBig5(rf.Address, recAddressLen)
		justify := store.Text(fmt.Sprintf("<Manual>: %s by %s", time.Now().Format("2006/01/02"), adminName))
		c := &store.RegistrationChange{
			Realname: &realname,
			Career:   &career,
			Address:  &address,
			Justify:  &justify,
			Set:      store.PermAccepted | permPost,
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

// ImportRegFormEventInput is one parsed register.log entry sent online.
type ImportRegFormEventInput struct {
	Username string `json:"username"`
	store.RegFormEvent
}

// ImportRegFormEvents appends parsed register.log entries online,
// deduplicating by (person_id, time, action, realname, career, address).
func (s *Server) ImportRegFormEvents(entries []ImportRegFormEventInput) (imported, dups, skipped int, err error) {
	type dedupKey struct {
		Time     int64
		Action   string
		Realname string
		Career   string
		Address  string
	}
	makeKey := func(e store.RegFormEvent) dedupKey {
		return dedupKey{
			Time:     e.Time,
			Action:   e.Action,
			Realname: e.Realname,
			Career:   e.Career,
			Address:  e.Address,
		}
	}
	seenByPID := map[uint32]map[dedupKey]struct{}{}
	for _, in := range entries {
		if in.Username == "" {
			skipped++
			continue
		}
		pid, err := s.store.ByName(in.Username)
		if err != nil || pid == 0 {
			skipped++
			continue
		}
		ev := in.RegFormEvent
		if ev.Action == "" {
			if ev.DenyReason != "" {
				ev.Action = "deny"
			} else {
				ev.Action = "import"
			}
		}
		seen, ok := seenByPID[pid]
		if !ok {
			seen = map[dedupKey]struct{}{}
			if existing, err := s.store.RegFormHistory(pid); err == nil {
				for _, e := range existing {
					seen[makeKey(e)] = struct{}{}
				}
			}
			seenByPID[pid] = seen
		}
		dk := makeKey(ev)
		if _, dup := seen[dk]; dup {
			dups++
			continue
		}
		if err := s.store.ImportRegFormEvent(pid, ev); err != nil {
			return imported, dups, skipped, err
		}
		seen[dk] = struct{}{}
		imported++
	}
	return imported, dups, skipped, nil
}

func (s *Server) handleRegForm(cmd string, f []string, r interface{ Read([]byte) (int, error) }, fail func(string, error), replyFn func([]byte), errFn func(string)) bool {
	switch cmd {
	case "REGFORM_SUBMIT":
		if len(f) != 3 {
			errFn("bad_request")
			return true
		}
		id, ok := parseU32(f[1])
		n, err := strconv.Atoi(f[2])
		if !ok || err != nil || n < 0 || n > maxPayload {
			errFn("bad_request")
			return true
		}
		buf := make([]byte, n)
		if _, err := readFull(r, buf); err != nil {
			errFn("bad_request")
			return true
		}
		var in store.RegForm
		if err := json.Unmarshal(buf, &in); err != nil {
			errFn("bad_request")
			return true
		}
		out, err := s.SubmitRegForm(id, in)
		if err != nil {
			fail(cmd, err)
			return true
		}
		b, _ := json.Marshal(out)
		replyFn(b)
		return true
	case "REGFORM_GET":
		if len(f) != 2 {
			errFn("bad_request")
			return true
		}
		id, ok := parseU32(f[1])
		if !ok {
			errFn("bad_request")
			return true
		}
		out, err := s.GetRegForm(id)
		if err != nil {
			fail(cmd, err)
			return true
		}
		b, _ := json.Marshal(out)
		replyFn(b)
		return true
	case "REGFORM_HISTORY":
		if len(f) != 2 {
			errFn("bad_request")
			return true
		}
		id, ok := parseU32(f[1])
		if !ok {
			errFn("bad_request")
			return true
		}
		hist, err := s.store.RegFormHistory(id)
		if err != nil {
			fail(cmd, err)
			return true
		}
		b, _ := json.Marshal(hist)
		replyFn(b)
		return true
	case "REGFORM_HISTORY_ALL":
		limit := 200
		if len(f) == 2 {
			n, err := strconv.Atoi(f[1])
			if err != nil || n < 0 {
				errFn("bad_request")
				return true
			}
			limit = n
		} else if len(f) > 2 {
			errFn("bad_request")
			return true
		}
		type histItem struct {
			store.RegFormEvent
			PersonID  uint32 `json:"person_id"`
			Username  string `json:"username,omitempty"`
			AdminName string `json:"admin_name,omitempty"`
		}
		names := map[uint32]string{}
		resolve := func(id uint32) string {
			if id == 0 {
				return ""
			}
			if n, ok := names[id]; ok {
				return n
			}
			if p, err := s.store.Get(id); err == nil {
				names[id] = p.Name
				return p.Name
			}
			names[id] = ""
			return ""
		}
		var items []histItem
		err := s.store.ScanRegFormHistory(func(pid uint32, e store.RegFormEvent) bool {
			items = append(items, histItem{
				RegFormEvent: e,
				PersonID:     pid,
				Username:     resolve(pid),
				AdminName:    resolve(e.AdminID),
			})
			return true
		})
		if err != nil {
			fail(cmd, err)
			return true
		}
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
		b, _ := json.Marshal(items)
		replyFn(b)
		return true
	case "IMPORT_REGFORM_EVENTS":
		if len(f) != 2 {
			errFn("bad_request")
			return true
		}
		n, err := strconv.Atoi(f[1])
		if err != nil || n < 0 || n > maxPayload {
			errFn("bad_request")
			return true
		}
		buf := make([]byte, n)
		if _, err := readFull(r, buf); err != nil {
			errFn("bad_request")
			return true
		}
		var entries []ImportRegFormEventInput
		if err := json.Unmarshal(buf, &entries); err != nil {
			errFn("bad_request")
			return true
		}
		imported, dups, skipped, err := s.ImportRegFormEvents(entries)
		if err != nil {
			fail(cmd, err)
			return true
		}
		b, _ := json.Marshal(struct {
			Imported int `json:"imported"`
			Dups     int `json:"dups"`
			Skipped  int `json:"skipped"`
		}{Imported: imported, Dups: dups, Skipped: skipped})
		replyFn(b)
		return true
	case "REGFORM_COUNT":
		n, err := s.store.CountPendingRegForms()
		if err != nil {
			fail(cmd, err)
			return true
		}
		replyFn([]byte(strconv.Itoa(n)))
		return true
	case "REGFORM_LIST":
		if len(f) < 3 || len(f) > 4 {
			errFn("bad_request")
			return true
		}
		unread := f[1] == "1"
		limit, err := strconv.Atoi(f[2])
		if err != nil {
			errFn("bad_request")
			return true
		}
		cursor := ""
		if len(f) == 4 {
			cursor = f[3]
		}
		out, err := s.ListRegForms(unread, limit, cursor)
		if err != nil {
			fail(cmd, err)
			return true
		}
		b, _ := json.Marshal(out)
		replyFn(b)
		return true
	case "REGFORM_APPROVE":
		if len(f) != 5 {
			errFn("bad_request")
			return true
		}
		appID, ok1 := parseU32(f[1])
		adminID, ok2 := parseU32(f[2])
		approve := f[3] == "1"
		n, err := strconv.Atoi(f[4])
		if !ok1 || !ok2 || err != nil || n < 0 || n > maxPayload {
			errFn("bad_request")
			return true
		}
		buf := make([]byte, n)
		if _, err := readFull(r, buf); err != nil {
			errFn("bad_request")
			return true
		}
		out, err := s.ApproveRegForm(appID, adminID, approve, string(buf))
		if err != nil {
			fail(cmd, err)
			return true
		}
		b, _ := json.Marshal(out)
		replyFn(b)
		return true
	}
	return false
}

func readFull(r interface{ Read([]byte) (int, error) }, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
