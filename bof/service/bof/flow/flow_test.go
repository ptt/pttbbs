// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"strings"
	"testing"

	"bof/service/poll/client"
)

type bbs struct {
	postBBS
	accountBBS
	settingsBBS
	contentBBS
	log      []string
	title    string
	body     string
	refuse   bool
	undoFail bool
	npolls   int
	list     string
	vote     VoteLimits
	record   PollRecord
	days     int
	muted    int64
	staff    []uint64
	changes  [2]Staff
	reason   string
	mails    fakeMails
	forwards []string
	saves    []error // what SavePetitionList gives, in turn
}

func (b *bbs) Board(a Actor, name string) (Board, error) {
	switch name {
	case "Test":
		return Board{Name: "Test", ID: 5, Petition: true, CanModerate: a.Name == "mod",
			PetitionMinLogins: 20, PetitionMaxBadpost: 3}, nil
	case "Plain":
		return Board{Name: "Plain", ID: 6}, nil
	}
	return Board{}, errors.New("couldnt_find_community")
}
func (b *bbs) PostID(_, file string) (int32, error) { return 11, nil }
func (b *bbs) UndoPost(_ Actor, id int32) error {
	b.log = append(b.log, "undo")
	if b.undoFail {
		return errors.New("bbs_not_allowed")
	}
	return nil
}
func (b *bbs) Person(name string) (Person, error) {
	if name == "nobody" {
		return Person{}, errors.New("couldnt_find_person")
	}
	return Person{Name: name, ID: 7 + uint64(len(name)) + 100*uint64(name[0]-'a')}, nil
}
func (b *bbs) SavePetitionList(_ Actor, _ int32, list string) error {
	b.list = list
	if len(b.saves) == 0 {
		return nil
	}
	err := b.saves[0]
	b.saves = b.saves[1:]
	return err
}
func (b *bbs) CheckVotePerm(_ Actor, _ string, v VoteLimits) (string, error) {
	b.vote = v
	if b.refuse {
		return "why", errors.New("bbs_not_allowed")
	}
	return "", nil
}
func (b *bbs) CreateAnnouncement(_ Actor, _, title, body string) (string, error) {
	b.log = append(b.log, "announce")
	b.title, b.body = title, body
	if b.undoFail {
		return "", errors.New("locked")
	}
	return "M.1.A.1", nil
}
func (b *bbs) ModlogPoll(_ Actor, _ string, r PollRecord) error {
	b.log = append(b.log, "modlog")
	b.record = r
	return nil
}
func (b *bbs) PersonName(id uint64) (string, error)               { return "abc", nil }
func (b *bbs) CanReviewRegForm(Actor) error                       { return nil }
func (b *bbs) RegFormDecided(_, _ string) error                   { return nil }
func (b *bbs) ReadRegFile(string) string                          { return "" }
func (b *bbs) LogRegReview(string) error                          { return nil }
func (b *bbs) Contact(string) (Contact, error)                    { return Contact{}, nil }
func (b *bbs) EmailAccepts(string) (bool, error)                  { return false, nil }
func (b *bbs) SetContact(Actor, string, string) error             { return nil }
func (b *bbs) ContactChanged(Actor, string, string, string) error { return nil }
func (b *bbs) IsModerator(board, userid string) bool              { return userid == "Mod" }
func (b *bbs) SetNpolls(_ string, n int) error                    { b.npolls = n; return nil }
func (b *bbs) CreatePetitionPost(_ Actor, _, title, body string) (string, error) {
	b.log = append(b.log, "post")
	b.title, b.body = title, body
	return "M.1.A.1", nil
}
func (b *bbs) CheckPetitionPerm(_ Actor, _ string) (string, error) {
	if b.refuse {
		return "why", errors.New("bbs_not_allowed")
	}
	return "", nil
}

type polls struct {
	bbs    *bbs
	fail   error
	made   client.NewPoll
	detail client.Detail
	voted  []int64
	postID int32
	ip     string
}

func (p *polls) OpenPolls(int32, uint64) ([]client.Brief, error) {
	return make([]client.Brief, 3), nil
}
func (p *polls) Get(int64, uint64) (client.Detail, error)       { return p.detail, p.fail }
func (p *polls) GetByPost(int32, uint64) (client.Detail, error) { return p.detail, p.fail }
func (p *polls) Results(int64) (client.Detail, error)           { return p.detail, p.fail }
func (p *polls) Create(n client.NewPoll) (int64, error) {
	p.bbs.log = append(p.bbs.log, "poll")
	p.made = n
	return 9, p.fail
}
func (p *polls) SetPostID(id int64, post int32) error { p.postID = post; return nil }
func (p *polls) Vote(_ int64, _ uint64, c []int64, ip, _ string) error {
	p.voted, p.ip = c, ip
	return nil
}
func (p *polls) Close(int64) error  { p.bbs.log = append(p.bbs.log, "close"); return nil }
func (p *polls) Remove(int64) error { p.bbs.log = append(p.bbs.log, "remove"); return nil }

func setup() (*Flows, *bbs, *polls) {
	b := &bbs{}
	p := &polls{bbs: b}
	return &Flows{BBS: b, Polls: p}, b, p
}

var activity = NewPetition{Community: "Test", Type: "activity", Topic: "t\nx", Description: "a\r\n----------b"}

func TestCreatePetition(t *testing.T) {
	f, b, p := setup()
	got, err := f.CreatePetition(Actor{"abc", "1.2.3.4"}, activity)
	if err != nil || got != (CreatedPetition{PostID: 11, PollID: 9, File: "M.1.A.1"}) {
		t.Fatalf("%+v %v", got, err)
	}
	if strings.Join(b.log, " ") != "post poll" {
		t.Error(b.log)
	}
	if b.title != "[活動連署] t x" || !strings.Contains(b.body, "a\n ----------b\n") {
		t.Errorf("%q %q", b.title, b.body)
	}
	if m := p.made; m.PostID != 11 || m.CreatorID != 10 || m.CommunityID != 5 || m.Kind != "petition" ||
		m.MinLoginDays != 20 || m.MaxBadpost != 3 || len(m.Options) != 2 || m.CloseAt <= now() {
		t.Errorf("%+v", m)
	}
}

func TestCreatePetitionUndone(t *testing.T) {
	for _, undoFail := range []bool{false, true} {
		f, b, p := setup()
		b.undoFail, p.fail = undoFail, errors.New("bbs_poll_unavailable: down")
		if _, err := f.CreatePetition(Actor{"abc", ""}, activity); AsError(err).Name != "bbs_poll_unavailable" {
			t.Error(err)
		}
		if strings.Join(b.log, " ") != "post poll undo" {
			t.Error(b.log)
		}
	}
}

func TestCreatePetitionRefused(t *testing.T) {
	with := func(change func(*NewPetition)) NewPetition {
		r := activity
		change(&r)
		return r
	}
	for name, c := range map[string]struct {
		user   string
		req    NewPetition
		refuse bool
		want   string
	}{
		"unknown user": {"nobody", activity, false, "couldnt_find_person"},
		"limits":       {"abc", activity, true, "bbs_not_allowed"},
		"plain board":  {"abc", with(func(r *NewPetition) { r.Community = "Plain" }), false, "bbs_not_allowed"},
		"no board":     {"abc", with(func(r *NewPetition) { r.Community = "x" }), false, "couldnt_find_community"},
		"no text":      {"abc", with(func(r *NewPetition) { r.Description = " " }), false, "invalid_body_field"},
		"no topic":     {"abc", with(func(r *NewPetition) { r.Topic = "" }), false, "invalid_body_field"},
		"bad type":     {"abc", with(func(r *NewPetition) { r.Type = "x" }), false, "invalid_body_field"},
		"board is there": {"abc", with(func(r *NewPetition) {
			r.Type, r.BoardName, r.BoardTitle, r.BoardClass = "new_board", "Test", "t", "c"
		}), false, "invalid_body_field"},
		"board is not there": {"abc", with(func(r *NewPetition) { r.Type, r.BoardName = "remove_board", "x" }), false, "couldnt_find_community"},
		"not a moderator": {"abc", with(func(r *NewPetition) {
			r.Type, r.BoardName, r.TargetUser = "remove_bm", "Test", "abc"
		}), false, "invalid_body_field"},
	} {
		f, b, _ := setup()
		b.refuse = c.refuse
		if _, err := f.CreatePetition(Actor{c.user, ""}, c.req); err == nil || AsError(err).Name != c.want {
			t.Errorf("%s: %v, want %s", name, err, c.want)
		}
		if len(b.log) > 0 {
			t.Errorf("%s: did %v", name, b.log)
		}
	}
}

func TestSignPetition(t *testing.T) {
	open := client.Detail{Brief: client.Brief{ID: 9, CloseAt: now() + 100}, Kind: "petition",
		Status: "open", Board: "Test", Options: []client.Option{{ID: 1}, {ID: 2}}}
	f, b, p := setup()
	p.detail = open
	for support, want := range map[bool]int64{true: 1, false: 2} {
		if _, err := f.SignPetition(Actor{"abc", ""}, 11, support, "r"); err != nil || p.voted[0] != want {
			t.Errorf("%v: %v %v", support, p.voted, err)
		}
	}
	p.voted = nil
	if _, err := f.SignPetition(Actor{"abc", ""}, 11, true, " "); err == nil {
		t.Error("no reason")
	}
	p.detail.CloseAt = now() - 1
	if _, err := f.SignPetition(Actor{"abc", ""}, 11, true, "r"); err == nil || err.Error() != "poll_closed" {
		t.Error(err)
	}
	p.detail = open
	b.refuse = true
	if _, err := f.SignPetition(Actor{"abc", ""}, 11, true, "r"); err == nil || AsError(err).Message != "why" {
		t.Error(err)
	}
	if p.voted != nil {
		t.Error("voted")
	}
}

func TestManagePoll(t *testing.T) {
	f, b, p := setup()
	p.detail = client.Detail{Brief: client.Brief{ID: 9, Title: "T"}, Board: "Test",
		Options: []client.Option{{ID: 1, Votes: 2}, {ID: 2, Votes: 3}}}
	for name, act := range map[string]func(string) error{
		"close":      func(u string) error { return f.ClosePoll(Actor{u, ""}, 9) },
		"remove":     func(u string) error { return f.RemovePoll(Actor{u, ""}, 9, "r\n") },
		"remove all": func(u string) error { _, err := f.RemovePolls(Actor{u, ""}, "Test", "r"); return err },
	} {
		b.log = nil
		if err := act("abc"); err == nil || err.Error() != "not_a_moderator" || len(b.log) > 0 {
			t.Errorf("%s by abc: %v %v", name, err, b.log)
		}
		if err := act("mod"); err != nil || b.npolls != 3 || b.log[len(b.log)-1] != "modlog" {
			t.Errorf("%s: %v %v npolls %d", name, err, b.log, b.npolls)
		}
		want := map[string]PollRecord{
			"close":      {Action: PollClosed, Title: "T"},
			"remove":     {PollRemoved, "T", 5, "r"},
			"remove all": {PollsRemoved, "", 3, "r"},
		}[name]
		if b.record != want {
			t.Errorf("%s: %+v", name, b.record)
		}
	}
}

func TestCreatePoll(t *testing.T) {
	f, b, p := setup()
	req := NewPoll{Community: "Test", Title: " 午  餐\u3000 ", Body: "吃什麼", Options: []string{" 飯\u3000\u3000A ", "", "麵  B"},
		MaxChoices: 9, CloseAt: now() + 100, VoteLimits: VoteLimits{Private: true}, LogIP: true}
	if _, err := f.CreatePoll(Actor{"abc", ""}, req); err == nil || len(b.log) > 0 {
		t.Errorf("by abc: %v %v", err, b.log)
	}
	got, err := f.CreatePoll(Actor{"mod", ""}, req)
	if err != nil || got != (CreatedPoll{PollID: 9, PostID: 11}) || p.postID != 11 {
		t.Errorf("%+v %v post %d", got, err, p.postID)
	}
	if m := p.made; m.MaxChoices != 2 || len(m.Options) != 2 || !m.Private || !m.LogIP || m.MaxBadpost != -1 || m.Kind != "" {
		t.Errorf("%+v", m)
	}
	if strings.Join(b.log, " ") != "poll modlog announce" || b.title != "[公告] 投票：午  餐" ||
		!strings.Contains(b.body, "吃什麼\n\n◆ 選項:\n\n      1) 飯\u3000\u3000A\n      2) 麵  B\n") {
		t.Errorf("%v %q %q", b.log, b.title, b.body)
	}
	// The poll stays when it cannot be announced.
	b.undoFail = true
	if got, err := f.CreatePoll(Actor{"mod", ""}, req); err != nil || got.PollID != 9 || got.PostID != 0 {
		t.Errorf("%+v %v", got, err)
	}
	p.fail = errors.New("bbs_poll_unavailable: down")
	b.log = nil
	if _, err := f.CreatePoll(Actor{"mod", ""}, req); err == nil || strings.Join(b.log, " ") != "poll" {
		t.Errorf("%v %v", err, b.log)
	}
}

func TestVotePoll(t *testing.T) {
	f, b, p := setup()
	p.detail = client.Detail{Brief: client.Brief{Private: true}, Board: "Test", RegisteredBefore: 5, MinLoginDays: 6}
	if err := f.VotePoll(Actor{"abc", "1.2.3.4"}, 9, []int64{1}, ""); err != nil || p.voted == nil || p.ip != "" ||
		b.vote != (VoteLimits{true, 5, 6}) {
		t.Errorf("%v %v %q %+v", err, p.voted, p.ip, b.vote)
	}
	p.detail.LogIP = true
	if err := f.VotePoll(Actor{"abc", "1.2.3.4"}, 9, []int64{1}, ""); err != nil || p.ip != "1.2.3.4" {
		t.Errorf("%v %q", err, p.ip)
	}
	p.voted, b.refuse = nil, true
	if err := f.VotePoll(Actor{"abc", ""}, 9, []int64{1}, ""); err == nil || AsError(err).Message != "why" || p.voted != nil {
		t.Errorf("%v %v", err, p.voted)
	}
	b.refuse, p.detail.Kind = false, "petition"
	if err := f.VotePoll(Actor{"abc", ""}, 9, []int64{1}, ""); err == nil || p.voted != nil {
		t.Error("voted in a petition")
	}
}

func TestSignaturesListed(t *testing.T) {
	f, b, p := setup()
	p.detail = client.Detail{Brief: client.Brief{ID: 9, CloseAt: now() + 100}, Kind: "petition",
		Status: "open", Board: "Test", Options: []client.Option{{ID: 1}, {ID: 2}},
		VoterList: []client.Voter{
			{PersonID: 7, Choices: []int64{1}, Comment: "好\n\x1b[31m-", IP: "1.2.3.4"},
			{PersonID: 8, Choices: []int64{2}, IP: "1.2.3.5"}}}
	changed := errors.New("couldnt_update_post")
	b.saves = []error{changed, changed, nil}
	if listed, err := f.SignPetition(Actor{"abc", ""}, 11, true, "r"); err != nil || !listed {
		t.Fatal(listed, err)
	}
	want := "----------支持----------\n" +
		"  1.abc            好 [31m-" + strings.Repeat(" ", 26) + " 來源:1.2.3.4\n" +
		"----------反對----------\n" +
		"  1.abc            " + strings.Repeat(" ", 34) + " 來源:1.2.3.5\n" +
		"----------總計----------\n支持人數:1        反對人數:1        \n"
	if b.list != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.list, want)
	}
	// Signed is signed, even if the post stays as it was.
	b.saves = []error{errors.New("locked")}
	if listed, err := f.SignPetition(Actor{"abc", ""}, 11, true, "r"); err != nil || listed {
		t.Error(listed, err)
	}
}
