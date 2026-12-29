// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package client talks to person.svc (see service/person/README.md) for
// other services, e.g. nest.svc for the person IDs it shows.
package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"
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

type Client struct {
	Socket  string
	Timeout time.Duration // 0: 3s
}

func New(socket string) *Client { return &Client{Socket: socket} }

// Call sends hdr (a line) and payload, and returns the reply payload.
func (c *Client) Call(hdr string, payload []byte) ([]byte, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	conn, err := net.DialTimeout("unix", c.Socket, timeout)
	if err != nil {
		return nil, fmt.Errorf("person.svc: %w", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(timeout))
	if _, err := io.WriteString(conn, hdr+"\n"); err != nil {
		return nil, err
	}
	if len(payload) > 0 {
		if _, err := conn.Write(payload); err != nil {
			return nil, err
		}
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("person.svc: %w", err)
	}
	f := strings.Fields(line)
	if len(f) == 2 && f[0] == "ERR" {
		return nil, Error(f[1])
	}
	if len(f) != 2 || f[0] != "OK" {
		return nil, fmt.Errorf("person.svc: bad reply %q", strings.TrimSpace(line))
	}
	n, err := strconv.Atoi(f[1])
	if err != nil || n < 0 || n > 1<<20 {
		return nil, fmt.Errorf("person.svc: bad reply %q", strings.TrimSpace(line))
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func (c *Client) id(hdr string, payload []byte) (int64, error) {
	out, err := c.Call(hdr, payload)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(string(out), 10, 64)
}

func word(s string) bool { return s != "" && !strings.ContainsAny(s, " \t\r\n") }

// Anonymous is the person of the nickname of anonymous posts.
func (c *Client) Anonymous(nickname string) (int64, error) {
	if nickname == "" || strings.ContainsAny(nickname, "\r\n") {
		return 0, errors.New("invalid_name")
	}
	return c.id(fmt.Sprintf("ANONYMOUS %d", len(nickname)), []byte(nickname))
}

// Legacy is the person of a userid whose account cannot be told any more.
func (c *Client) Legacy(name string) (int64, error) {
	if !word(name) {
		return 0, errors.New("invalid_name")
	}
	return c.id("LEGACY "+name, nil)
}

// ByName is the account named name, 0 if none.
func (c *Client) ByName(name string) (int64, error) {
	if !word(name) {
		return 0, errors.New("invalid_name")
	}
	return c.id("BY_NAME "+name, nil)
}

// Person returns person id.
func (c *Client) Person(id int64) (*Person, error) {
	out, err := c.Call(fmt.Sprintf("PERSON %d", id), nil)
	if err != nil {
		return nil, err
	}
	var p Person
	if err := json.Unmarshal(out, &p); err != nil {
		return nil, err
	}
	return &p, nil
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
	payload := []byte(strings.Join([]string{userid, password, totp, ip, userAgent}, "\x00"))
	defer clear(payload)
	out, err := c.Call(fmt.Sprintf("LOGIN %d", len(payload)), payload)
	return string(out), err
}

// Auth tells who a JWT is of, if it is still good.
func (c *Client) Auth(token string) (*Who, error) {
	out, err := c.Call(fmt.Sprintf("AUTH %d", len(token)), []byte(token))
	if err != nil {
		return nil, err
	}
	var w Who
	if err := json.Unmarshal(out, &w); err != nil {
		return nil, err
	}
	return &w, nil
}

// Logout ends the login of a JWT.
func (c *Client) Logout(token string) error {
	_, err := c.Call(fmt.Sprintf("LOGOUT %d", len(token)), []byte(token))
	return err
}

// ListLogins returns the logins of person id, newest first.
func (c *Client) ListLogins(id int64) ([]LoginView, error) {
	out, err := c.Call(fmt.Sprintf("LIST_LOGINS %d", id), nil)
	if err != nil {
		return nil, err
	}
	var ls []LoginView
	err = json.Unmarshal(out, &ls)
	return ls, err
}

// RevokeAll ends all the logins of person id, returning how many.
func (c *Client) RevokeAll(id int64) (int, error) {
	n, err := c.id(fmt.Sprintf("REVOKE_ALL %d", id), nil)
	return int(n), err
}

// RevokeLogin ends a single login session owned by person id.
func (c *Client) RevokeLogin(id int64, sessionID string) error {
	_, err := c.Call(fmt.Sprintf("REVOKE_LOGIN %d %s", id, sessionID), nil)
	return err
}

// Blocks returns the persons blocked by id.
func (c *Client) Blocks(id int64) ([]Person, error) {
	out, err := c.Call(fmt.Sprintf("BLOCKS %d", id), nil)
	if err != nil {
		return nil, err
	}
	var ps []Person
	if len(out) == 0 || string(out) == "null" {
		return nil, nil
	}
	if err := json.Unmarshal(out, &ps); err != nil {
		return nil, err
	}
	return ps, nil
}

// Block adds or removes target from id's block list and returns target.
func (c *Client) Block(id, target int64, block bool) (*Person, error) {
	b := 0
	if block {
		b = 1
	}
	out, err := c.Call(fmt.Sprintf("BLOCK %d %d %d", id, target, b), nil)
	if err != nil {
		return nil, err
	}
	var p Person
	if err := json.Unmarshal(out, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Unlock makes an inactive account active again.
func (c *Client) Unlock(id int64, by string) error {
	if !word(by) {
		by = "email"
	}
	_, err := c.Call(fmt.Sprintf("UNLOCK %d %s", id, by), nil)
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
	if _, err := conn.Write([]byte("WATCH\n")); err != nil {
		return err
	}
	sc := bufio.NewScanner(conn)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return err
		}
		return io.EOF
	}
	if !strings.HasPrefix(sc.Text(), "OK ") {
		return fmt.Errorf("person.svc WATCH: %s", sc.Text())
	}
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 3 && f[0] == "INVALIDATE" {
			if id, err := strconv.ParseUint(f[1], 10, 32); err == nil && id > 0 {
				onInvalidate(uint32(id), f[2])
			}
		}
	}
	return sc.Err()
}

// RegFormInput is the payload for SubmitRegForm.
type RegFormInput struct {
	Realname     string `json:"bbs_realname"`
	Career       string `json:"bbs_career"`
	Address      string `json:"bbs_address"`
	Email        string `json:"bbs_email,omitempty"`
	Lasthost     string `json:"bbs_lasthost,omitempty"`
	IsLivingInTW *bool  `json:"bbs_is_living_in_tw,omitempty"`
}

// RegFormView is a registration form returned by person.svc.
type RegFormView struct {
	ID           uint32 `json:"id"`
	PersonID     uint32 `json:"person_id"`
	Status       string `json:"status"`
	Realname     string `json:"bbs_realname"`
	Career       string `json:"bbs_career"`
	Address      string `json:"bbs_address"`
	Email        string `json:"bbs_email,omitempty"`
	Lasthost     string `json:"bbs_lasthost,omitempty"`
	IsLivingInTW *bool  `json:"bbs_is_living_in_tw,omitempty"`
	AdminID      uint32 `json:"admin_id,omitempty"`
	DenyReason   string `json:"deny_reason,omitempty"`
	SubmittedAt  int64  `json:"submitted_at"`
	DecidedAt    int64  `json:"decided_at,omitempty"`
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
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	out, err := c.Call(fmt.Sprintf("REGFORM_SUBMIT %d %d", id, len(b)), b)
	if err != nil {
		return nil, err
	}
	var rf RegFormView
	if err := json.Unmarshal(out, &rf); err != nil {
		return nil, err
	}
	return &rf, nil
}

// GetRegForm returns the latest registration form of person id.
func (c *Client) GetRegForm(id int64) (*RegFormView, error) {
	out, err := c.Call(fmt.Sprintf("REGFORM_GET %d", id), nil)
	if err != nil {
		return nil, err
	}
	var rf RegFormView
	if err := json.Unmarshal(out, &rf); err != nil {
		return nil, err
	}
	return &rf, nil
}

// CountPendingRegForms returns the number of pending registration forms.
func (c *Client) CountPendingRegForms() (int, error) {
	n, err := c.id("REGFORM_COUNT", nil)
	return int(n), err
}

// ListRegForms lists pending (unreadOnly=true) or all registration forms.
func (c *Client) ListRegForms(unreadOnly bool, limit int, cursor string) (*RegFormListResponse, error) {
	unread := 0
	if unreadOnly {
		unread = 1
	}
	hdr := fmt.Sprintf("REGFORM_LIST %d %d", unread, limit)
	if cursor != "" && word(cursor) {
		hdr += " " + cursor
	}
	out, err := c.Call(hdr, nil)
	if err != nil {
		return nil, err
	}
	var res RegFormListResponse
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// ApproveRegForm approves or denies appID on behalf of adminID.
func (c *Client) ApproveRegForm(appID, adminID uint32, approve bool, denyReason string) (*RegFormView, error) {
	app := 0
	if approve {
		app = 1
	}
	b := []byte(denyReason)
	out, err := c.Call(fmt.Sprintf("REGFORM_APPROVE %d %d %d %d", appID, adminID, app, len(b)), b)
	if err != nil {
		return nil, err
	}
	var rf RegFormView
	if err := json.Unmarshal(out, &rf); err != nil {
		return nil, err
	}
	return &rf, nil
}

// VerifiedByEmail is VMETHOD_EMAIL of mbbsd.
const VerifiedByEmail = 1

// SetVerification records that person id verified key by method, now.
func (c *Client) SetVerification(id int64, method int, key string) error {
	_, err := c.Call(fmt.Sprintf("VERIFY_SET %d %d 0 %d", id, method, len(key)), []byte(key))
	return err
}

// FirstAccepted is when the account of person id was first accepted, even if
// that was taken back; 0: never.
func (c *Client) FirstAccepted(id int64) (int64, error) {
	out, err := c.Call(fmt.Sprintf("REG_HISTORY %d", id), nil)
	if err != nil {
		return 0, err
	}
	var h struct {
		FirstAccepted int64 `json:"bbs_first_accepted"`
	}
	err = json.Unmarshal(out, &h)
	return h.FirstAccepted, err
}
