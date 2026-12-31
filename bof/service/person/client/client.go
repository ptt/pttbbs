// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package client talks to person.svc (see bof/service/person/README.md) for
// other services, e.g. nest.svc for the person IDs it shows.
package client

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
	"bof/service/person/protocol"
)

// SocketPath is where person.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "person.svc.sock")
}

// Error is a reason person.svc gave, a Lemmy error name.
type Error string

func (e Error) Error() string { return string(e) }

// ErrNotFound is person.svc's couldnt_find_person.
const ErrNotFound = Error("couldnt_find_person")

// Person is a person as person.svc gives it.
type Person struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Kind       int    `json:"bbs_kind"` // 0 account, 1 anonymous, 2 legacy
	Firstlogin uint32 `json:"bbs_firstlogin,omitempty"`
	Published  int64  `json:"published"`
	Deleted    int64  `json:"deleted,omitempty"`
	Updated    int64  `json:"updated,omitempty"`
}

const (
	KindAccount   = 0
	KindAnonymous = 1
	KindLegacy    = 2
)

// maxEvent is the largest message of WATCH.
const maxEvent = 4 << 10

type Client struct {
	Socket  string
	Timeout time.Duration // 0: 3s
}

func New(socket string) *Client { return &Client{Socket: socket} }

// Fields makes the fields of a message: keys, each before its value (a
// string, a bool or an integer).
func Fields(kv ...any) (m svcmsg.Msg) {
	for i := 0; i+1 < len(kv); i += 2 {
		k := kv[i].(string)
		switch v := kv[i+1].(type) {
		case string:
			m.Add(k, v)
		case bool:
			if v {
				m.AddInt(k, 1)
			}
		default:
			m.Add(k, fmt.Sprint(v))
		}
	}
	return m
}

// Call sends a command with its fields, and gives those of the reply.
func (c *Client) Call(cmd string, req svcmsg.Msg) (svcmsg.Msg, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	m, err := svcrpc.Call(c.Socket, timeout, cmd, req)
	var e *svcrpc.Error
	if errors.As(err, &e) {
		return nil, Error(e.Name)
	}
	if err != nil {
		return nil, fmt.Errorf("person.svc: %w", err)
	}
	return m, nil
}

// Get is Call with the reply into out (package wire).
func (c *Client) Get(out any, cmd string, req svcmsg.Msg) error {
	m, err := c.Call(cmd, req)
	if err != nil {
		return err
	}
	return wire.Get(m, out)
}

// number is Call for the number key of the reply.
func (c *Client) number(key, cmd string, req svcmsg.Msg) (int64, error) {
	m, err := c.Call(cmd, req)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(m.Text(key), 10, 64)
}

func word(s string) bool { return s != "" && !strings.ContainsAny(s, " \t\r\n") }

// Anonymous is the person of the nickname of anonymous posts.
func (c *Client) Anonymous(nickname string) (int64, error) {
	if nickname == "" || strings.ContainsAny(nickname, "\r\n") {
		return 0, errors.New("invalid_name")
	}
	return c.number("id", protocol.CmdAnonymous, Fields("name", nickname))
}

// Legacy is the person of a userid whose account cannot be told any more.
func (c *Client) Legacy(name string) (int64, error) {
	if !word(name) {
		return 0, errors.New("invalid_name")
	}
	return c.number("id", protocol.CmdLegacy, Fields("name", name))
}

// ByName is the account named name, 0 if none.
func (c *Client) ByName(name string) (int64, error) {
	if !word(name) {
		return 0, errors.New("invalid_name")
	}
	return c.number("id", protocol.CmdByName, Fields("name", name))
}

// AccountState reports whether name is "active", "removed", "purged", or "none",
// along with its person ID and published timestamp.
func (c *Client) AccountState(name string) (state string, id int64, published uint32, err error) {
	if !word(name) {
		return "", 0, 0, errors.New("invalid_name")
	}
	m, err := c.Call(protocol.CmdAccountState, Fields("name", name))
	if err != nil {
		return "", 0, 0, err
	}
	state = m.Text("state")
	id, _ = strconv.ParseInt(m.Text("id"), 10, 64)
	pub, _ := strconv.ParseUint(m.Text("published"), 10, 32)
	return state, id, uint32(pub), nil
}

// Person returns person id.
func (c *Client) Person(id int64) (*Person, error) {
	var p Person
	if err := c.Get(&p, protocol.CmdPerson, Fields("id", id)); err != nil {
		return nil, err
	}
	return &p, nil
}

// EmailAvailable tells whether account id (0: a new one) may verify email.
func (c *Client) EmailAvailable(email string, id int64) error {
	_, err := c.Call(protocol.CmdEmailAvailable, Fields("email", email, "id", id))
	return err
}

// Who is the person behind a login (AUTH).
type Who struct {
	PersonID   int64  `json:"person_id"`
	Name       string `json:"name"`
	Firstlogin uint32 `json:"bbs_firstlogin"`
	Userlevel  uint32 `json:"bbs_userlevel"`
}

// LoginView is a login of a person (Lemmy's LoginToken).
type LoginView struct {
	ID        string `json:"id,omitempty"`
	Published int64  `json:"published"`
	LastUsed  int64  `json:"last_used"`
	IP        string `json:"ip,omitempty"`
	UserAgent string `json:"user_agent,omitempty"`
}

// Login checks userid and password (and totp, "" if none), returning a JWT.
func (c *Client) Login(userid, password, totp, ip, userAgent string) (string, error) {
	for _, s := range []string{userid, password, totp, ip, userAgent} {
		if strings.ContainsRune(s, 0) {
			return "", errors.New("bad_request")
		}
	}
	m, err := c.Call(protocol.CmdLogin, Fields("name", userid, "password", password, "totp_2fa_token", totp,
		"ip", ip, "user_agent", userAgent))
	return m.Text("jwt"), err
}

// Auth tells who a JWT is of, if it is still good.
func (c *Client) Auth(token string) (*Who, error) {
	var w Who
	if err := c.Get(&w, protocol.CmdAuth, Fields("jwt", token)); err != nil {
		return nil, err
	}
	return &w, nil
}

// Logout ends the login of a JWT.
func (c *Client) Logout(token string) error {
	_, err := c.Call(protocol.CmdLogout, Fields("jwt", token))
	return err
}

// ListLogins returns the logins of person id, newest first.
func (c *Client) ListLogins(id int64) ([]LoginView, error) {
	m, err := c.Call(protocol.CmdListLogins, Fields("id", id))
	if err != nil {
		return nil, err
	}
	return wire.List[LoginView](m, "id")
}

// RevokeAll ends all the logins of person id, returning how many.
func (c *Client) RevokeAll(id int64) (int, error) {
	n, err := c.number("count", protocol.CmdRevokeAll, Fields("id", id))
	return int(n), err
}

// RevokeLogin ends a single login session owned by person id.
func (c *Client) RevokeLogin(id int64, sessionID string) error {
	_, err := c.Call(protocol.CmdRevokeLogin, Fields("id", id, "login_id", sessionID))
	return err
}

// Blocks returns the persons blocked by id.
func (c *Client) Blocks(id int64) ([]Person, error) {
	m, err := c.Call(protocol.CmdBlocks, Fields("id", id))
	if err != nil {
		return nil, err
	}
	return wire.List[Person](m, "id")
}

// Block adds or removes target from id's block list and returns target.
func (c *Client) Block(id, target int64, block bool) (*Person, error) {
	var p Person
	if err := c.Get(&p, protocol.CmdBlock, Fields("id", id, "target_id", target, "block", block)); err != nil {
		return nil, err
	}
	return &p, nil
}

// Unlock makes an inactive account active again.
func (c *Client) Unlock(id int64, by string) error {
	if !word(by) {
		by = "email"
	}
	_, err := c.Call(protocol.CmdUnlock, Fields("id", id, "by", by))
	return err
}

// Watch subscribes to account auth invalidation events from person.svc.
func (c *Client) Watch(ctx context.Context, onInvalidate func(personID uint32, reason string)) error {
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()
	if _, err := conn.Write(svcmsg.Encode(protocol.CmdWatch, nil)); err != nil {
		return err
	}
	r := bufio.NewReader(conn)
	head, m, err := svcmsg.Read(r, maxEvent)
	if err != nil {
		return err
	}
	if head != "OK" {
		return fmt.Errorf("person.svc WATCH: %s", m.Text("error"))
	}
	for {
		head, m, err := svcmsg.Read(r, maxEvent)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if head != "INVALIDATE" {
			continue
		}
		if id, err := strconv.ParseUint(m.Text("person_id"), 10, 32); err == nil && id > 0 {
			onInvalidate(uint32(id), m.Text("reason"))
		}
	}
}

// RegFormInput is the payload for SubmitRegForm.
type RegFormInput struct {
	Realname string `json:"bbs_realname"`
	Career   string `json:"bbs_career"`
	Address  string `json:"bbs_address"`
	Email    string `json:"bbs_email,omitempty"`
	Lasthost string `json:"bbs_lasthost,omitempty"`
}

// RegFormView is a registration form returned by person.svc.
type RegFormView struct {
	ID            uint32 `json:"id"`
	PersonID      uint32 `json:"person_id"`
	Status        string `json:"status"`
	Realname      string `json:"bbs_realname"`
	Career        string `json:"bbs_career"`
	Address       string `json:"bbs_address"`
	Email         string `json:"bbs_email,omitempty"`
	Lasthost      string `json:"bbs_lasthost,omitempty"`
	IsLivingInTW  *bool  `json:"bbs_is_living_in_tw,omitempty"`
	AdminID       uint32 `json:"admin_id,omitempty"`
	DenyReason    string `json:"deny_reason,omitempty"`
	SubmittedAt   int64  `json:"submitted_at"`
	DecidedAt     int64  `json:"decided_at,omitempty"`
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

// RegFormListResponse is returned by ListRegForms.
type RegFormListResponse struct {
	Applications []RegFormView `json:"applications"`
	NextPage     string        `json:"next_page,omitempty"`
}

// SubmitRegForm submits or replaces the pending registration form for person id.
func (c *Client) SubmitRegForm(id int64, in RegFormInput) (*RegFormView, error) {
	req := Fields("id", id)
	wire.Add(&req, in)
	var rf RegFormView
	if err := c.Get(&rf, protocol.CmdRegformSubmit, req); err != nil {
		return nil, err
	}
	return &rf, nil
}

// GetRegForm returns the latest registration form of person id.
func (c *Client) GetRegForm(id int64) (*RegFormView, error) {
	var rf RegFormView
	if err := c.Get(&rf, protocol.CmdRegformGet, Fields("id", id)); err != nil {
		return nil, err
	}
	return &rf, nil
}

// Profile is what person id has told of itself.
type Profile struct {
	Realname string `json:"bbs_realname"`
	Career   string `json:"bbs_career"`
	Address  string `json:"bbs_address"`
}

func (c *Client) Profile(id int64) (p Profile, err error) {
	err = c.Get(&p, protocol.CmdProfile, Fields("id", id))
	return p, err
}

// CountPendingRegForms returns the number of pending registration forms.
func (c *Client) CountPendingRegForms() (int, error) {
	n, err := c.number("count", protocol.CmdRegformCount, nil)
	return int(n), err
}

// ListRegForms lists pending (unreadOnly=true) or all registration forms.
func (c *Client) ListRegForms(unreadOnly bool, limit int, cursor string) (*RegFormListResponse, error) {
	m, err := c.Call(protocol.CmdRegformList, Fields("unread_only", unreadOnly, "limit", limit, "page_cursor", cursor))
	if err != nil {
		return nil, err
	}
	forms, err := wire.List[RegFormView](m, "id")
	if err != nil {
		return nil, err
	}
	return &RegFormListResponse{Applications: forms, NextPage: m.Text("next_page")}, nil
}

// ApproveRegForm approves or denies appID on behalf of adminID.
func (c *Client) ApproveRegForm(appID, adminID uint32, approve bool, denyReason string) (*RegFormView, error) {
	var rf RegFormView
	if err := c.Get(&rf, protocol.CmdRegformApprove, Fields("id", appID, "admin_id", adminID,
		"approve", approve, "deny_reason", denyReason)); err != nil {
		return nil, err
	}
	return &rf, nil
}

// VMETHOD_* of mbbsd.
const (
	VerifiedByEmail = 1
	VerifiedByPhone = 2
)

// SetVerification records that person id verified key by method, now.
func (c *Client) SetVerification(id int64, method int, key string) error {
	_, err := c.Call(protocol.CmdVerifySet, Fields("id", id, "method", method, "key", key))
	return err
}

// VerifiedKey is what person id verified by method, "" if nothing.
func (c *Client) VerifiedKey(id int64, method int) (string, error) {
	m, err := c.Call(protocol.CmdVerifications, Fields("id", id))
	if err != nil {
		return "", err
	}
	vs, err := wire.List[struct {
		Method int    `json:"method"`
		Key    string `json:"key"`
	}](m, "person")
	for _, v := range vs {
		if v.Method == method {
			return v.Key, err
		}
	}
	return "", err
}

// FirstAccepted is when the account of person id was first accepted, even if
// that was taken back; 0: never.
func (c *Client) FirstAccepted(id int64) (int64, error) {
	var h struct {
		FirstAccepted int64 `json:"bbs_first_accepted"`
	}
	err := c.Get(&h, protocol.CmdRegHistory, Fields("id", id))
	return h.FirstAccepted, err
}
