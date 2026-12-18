// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon is register.svc: the steps of registering and getting an
// account back that need a code sent out (email for now), so that every
// client (mbbsd, the web) shares one set of limits.
//
// Protocol (as person.svc): one command per connection, a header line and
// its payload, then "OK <n>\n" and n bytes, or "ERR <reason>\n".
//
//	PING
//	METRICS
//	EMAIL_SEND <purpose> <person> <ip> <n>\n<email>  -> <ticket>
//	EMAIL_RESEND <ticket>                            -> <sends>
//	EMAIL_CHECK <ticket> <n>\n<code>                 -> <purpose> <person> <email>
//	RECOVER_SEND, FORGOT_ID: see recover.go; SMS_*: see sms.go
//
// A ticket holds one code for one email, for CodeTTL; it is dropped once
// checked, or after Tries wrong codes. Codes live in memory only: a restart
// asks for a new one.
package daemon

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ioTimeout  = 10 * time.Second
	maxPayload = 4096
)

// SocketPath is where register.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "register.svc.sock")
}

// Purposes of a code: they differ only in the mail sent.
var Purposes = map[string]bool{
	"register": true, // a new account
	"contact":  true, // changing the contact email
	"verify":   true, // registering an account by email
	"unlock":   true, // an inactive account, to its contact email
	"confirm":  true, // the contact email now, before a new one (no 2FA)
}

// Errors, by their names on the wire.
var (
	ErrBadRequest  = errors.New("bad_request")
	ErrRateLimited = errors.New("bbs_rate_limited")
	ErrExpired     = errors.New("bbs_code_expired")
	ErrWrongCode   = errors.New("bbs_wrong_code")
	ErrTooManyTry  = errors.New("bbs_too_many_tries")
	ErrMailFailed  = errors.New("bbs_mail_failed")
	ErrDisposable  = errors.New("bbs_email_disposable")
	ErrNoMX        = errors.New("bbs_email_no_mx")
	ErrNotAllowed  = errors.New("bbs_email_not_allowed")
)

// Mail is what is mailed: a code for Purpose, or the names of the accounts
// of Email (purpose "forgot_id").
type Mail struct {
	Purpose, Email, Code, IP string
	Names                    []string
}

// Mailer sends m.
type Mailer func(m Mail) error

// Server keeps the tickets and the limits.
type Server struct {
	CodeTTL     time.Duration // how long a code is good
	Sends       int           // mails at most for a ticket
	Tries       int           // wrong codes at most for a ticket
	EmailHourly int           // mails an hour to one email (0: no limit)
	IPHourly    int           // mails an hour asked from one IP (0: no limit)
	Mail        Mailer
	Accounts    func(email string) ([]Account, error)          // person.svc
	SMS         SMS                                            // Insert nil: no SMS
	Disposable  func(email string) bool                        // a throwaway email (nil: none)
	MX          func(email string) bool                        // its domain takes mail (nil: not checked)
	Lists       func(email string) (contact, autoApprove bool) // etc/email/ (nil: yes, no)
	Delay       func()                                         // nil: 5 to 10 seconds
	Now         func() time.Time
	Verbose     bool

	mu      sync.Mutex
	smsMu   sync.Mutex // the SMS state files
	tickets map[string]*ticket
	byEmail map[string][]time.Time
	byIP    map[string][]time.Time
	stats   map[string]int

	listener net.Listener
	wg       sync.WaitGroup
	started  time.Time
}

type ticket struct {
	purpose string
	person  uint32
	email   string
	ip      string
	code    string
	expires time.Time
	sends   int
	wrong   int
	fake    bool // recover: no such account and email; never right
}

// NewServer makes a server with the defaults.
func NewServer(mail Mailer) *Server {
	return &Server{CodeTTL: time.Hour, Sends: 5, Tries: 10, EmailHourly: 6, IPHourly: 30,
		Mail: mail, Now: time.Now, tickets: map[string]*ticket{},
		byEmail: map[string][]time.Time{}, byIP: map[string][]time.Time{},
		stats: map[string]int{}, started: time.Now()}
}

// codeChars leave out o, O, l and I, as random_text_code() did.
const codeChars = "qwertyuipasdfghjkzxcvbnmoQWERTYUPASDFGHJKLZXCVBNM"

// NewCode is "v6" and 11 random letters (13 in all, as before).
func NewCode() string {
	b := make([]byte, 11)
	rand.Read(b)
	for i := range b {
		b[i] = codeChars[int(b[i])%len(codeChars)]
	}
	return "v6" + string(b)
}

func newTicketID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// allow tells whether one more event fits in the last hour of times (as
// max), dropping the older ones; it adds now if so.
func allow(m map[string][]time.Time, key string, max int, now time.Time) bool {
	if max <= 0 || key == "" {
		return true
	}
	ts := m[key]
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= time.Hour {
		i++
	}
	ts = ts[i:]
	if len(ts) >= max {
		m[key] = ts
		return false
	}
	m[key] = append(ts, now)
	return true
}

func normEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

// rateOK checks and counts one mail to email asked from ip; s.mu is held.
func (s *Server) rateOK(email, ip string, now time.Time) bool {
	e := normEmail(email)
	if !allow(s.byEmail, e, s.EmailHourly, now) {
		return false
	}
	if !allow(s.byIP, ip, s.IPHourly, now) {
		// Give back the one counted for the email.
		if ts := s.byEmail[e]; len(ts) > 0 {
			s.byEmail[e] = ts[:len(ts)-1]
		}
		return false
	}
	return true
}

func validEmail(e string) bool {
	at := strings.LastIndexByte(e, '@')
	return at > 0 && at < len(e)-1 && strings.IndexByte(e, '@') == at &&
		!strings.ContainsAny(e, " \t\r\n") && len(e) < 128
}

// Send makes a ticket for purpose and mails its code to email.
func (s *Server) Send(purpose string, person uint32, ip, email string) (string, error) {
	email = strings.TrimSpace(email)
	if !Purposes[purpose] || !validEmail(email) {
		return "", ErrBadRequest
	}
	// No code goes to a throwaway email, nor to a domain taking no mail: a
	// new one is refused, and one an account has counts as none (the
	// client tells).
	if s.Disposable != nil && s.Disposable(email) {
		s.mu.Lock()
		s.stats["disposable"]++
		s.mu.Unlock()
		return "", ErrDisposable
	}
	if s.MX != nil && !s.MX(email) {
		s.mu.Lock()
		s.stats["no_mx"]++
		s.mu.Unlock()
		return "", ErrNoMX
	}
	// A new email (not the account's own) must be one the site takes.
	if newEmail[purpose] && s.Lists != nil {
		if ok, _ := s.Lists(email); !ok {
			s.mu.Lock()
			s.stats["not_allowed"]++
			s.mu.Unlock()
			return "", ErrNotAllowed
		}
	}
	now := s.Now()
	t := &ticket{purpose: purpose, person: person, email: email, ip: ip,
		code: NewCode(), expires: now.Add(s.CodeTTL), sends: 1}
	s.mu.Lock()
	s.prune(now)
	if !s.rateOK(email, ip, now) {
		s.stats["rate_limited"]++
		s.mu.Unlock()
		return "", ErrRateLimited
	}
	id := newTicketID()
	s.tickets[id] = t
	s.stats["send_"+purpose]++
	s.mu.Unlock()
	if err := s.Mail(Mail{Purpose: purpose, Email: email, Code: t.code, IP: ip}); err != nil {
		log.Printf("[register.svc] EMAIL_SEND %s #%d %s: %v", purpose, person, email, err)
		s.mu.Lock()
		delete(s.tickets, id)
		s.mu.Unlock()
		return "", ErrMailFailed
	}
	log.Printf("[register.svc] EMAIL_SEND %s #%d %s from %s", purpose, person, email, ip)
	return id, nil
}

// Resend mails the code of ticket id again; it returns how many were sent.
func (s *Server) Resend(id string) (int, error) {
	now := s.Now()
	s.mu.Lock()
	s.prune(now)
	t := s.tickets[id]
	switch {
	case t == nil:
		s.mu.Unlock()
		return 0, ErrExpired
	case t.sends >= s.Sends || !s.rateOK(t.email, t.ip, now):
		s.stats["rate_limited"]++
		s.mu.Unlock()
		return 0, ErrRateLimited
	}
	t.sends++
	n, m := t.sends, Mail{Purpose: t.purpose, Email: t.email, Code: t.code, IP: t.ip}
	s.mu.Unlock()
	if t.fake {
		return n, nil
	}
	if err := s.Mail(m); err != nil {
		log.Printf("[register.svc] EMAIL_RESEND %s %s: %v", m.Purpose, m.Email, err)
		return 0, ErrMailFailed
	}
	return n, nil
}

// Checked is what a ticket was for, once its code was right.
type Checked struct {
	Purpose string
	Person  uint32
	Email   string
}

// Check checks code for ticket id (not case sensitive, as before).
func (s *Server) Check(id, code string) (*Checked, error) {
	now := s.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(now)
	t := s.tickets[id]
	if t == nil {
		return nil, ErrExpired
	}
	if t.fake || !strings.EqualFold(strings.TrimSpace(code), t.code) {
		t.wrong++
		s.stats["wrong_code"]++
		if t.wrong >= s.tries(t.purpose) {
			delete(s.tickets, id)
			return nil, ErrTooManyTry
		}
		return nil, ErrWrongCode
	}
	delete(s.tickets, id)
	s.stats["checked_"+t.purpose]++
	return &Checked{t.purpose, t.person, t.email}, nil
}

// prune drops the tickets expired; s.mu is held.
func (s *Server) prune(now time.Time) {
	for id, t := range s.tickets {
		if now.After(t.expires) {
			delete(s.tickets, id)
		}
	}
}

// Metrics is a few lines for people.
func (s *Server) Metrics() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "up %s\ntickets %d\n", time.Since(s.started).Round(time.Second), len(s.tickets))
	for _, k := range []string{"send_register", "send_contact", "send_verify", "send_unlock",
		"send_recover", "send_confirm", "checked_register", "checked_contact", "checked_verify",
		"checked_unlock", "checked_recover", "checked_confirm", "forgot_id", "send_sms", "checked_sms",
		"wrong_code", "rate_limited", "disposable", "no_mx", "not_allowed"} {
		fmt.Fprintf(&b, "%s %d\n", k, s.stats[k])
	}
	return b.String()
}

// IsSocketOccupied tells whether something answers on path.
func IsSocketOccupied(path string) bool {
	conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err == nil {
		conn.Close()
		return true
	}
	return false
}

// Listen listens on path.
func (s *Server) Listen(path string) error {
	if IsSocketOccupied(path) {
		return fmt.Errorf("another register.svc is listening on %s", path)
	}
	os.MkdirAll(filepath.Dir(path), 0755)
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	os.Chmod(path, 0660)
	s.listener = l
	return nil
}

// Serve answers until Stop.
func (s *Server) Serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				break
			}
			log.Printf("[register.svc] accept: %v", err)
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(conn)
		}()
	}
	s.wg.Wait()
}

// Stop stops listening.
func (s *Server) Stop() {
	if s.listener != nil {
		addr := s.listener.Addr().String()
		s.listener.Close()
		os.Remove(addr)
	}
}

func reply(w io.Writer, payload string) { fmt.Fprintf(w, "OK %d\n%s", len(payload), payload) }

func replyErr(w io.Writer, err error) {
	for _, e := range []error{ErrBadRequest, ErrRateLimited, ErrExpired, ErrWrongCode,
		ErrTooManyTry, ErrMailFailed, ErrDisposable, ErrNoMX, ErrNotAllowed, ErrBadPhone, ErrPhoneUsed, ErrSMSPending, ErrSMSFailed, ErrNoSMS} {
		if errors.Is(err, e) {
			fmt.Fprintf(w, "ERR %s\n", e)
			return
		}
	}
	fmt.Fprintf(w, "ERR bbs_register_unavailable\n")
}

func readPayload(r *bufio.Reader, f string) (string, bool) {
	n, err := strconv.Atoi(f)
	if err != nil || n < 0 || n > maxPayload {
		return "", false
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", false
	}
	return string(buf), true
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(ioTimeout))
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return
	}
	f := strings.Fields(line)
	w := bufio.NewWriter(conn)
	defer w.Flush()
	if s.Verbose && len(f) > 0 {
		log.Printf("[register.svc] %s", f[0])
	}
	switch {
	case len(f) == 1 && f[0] == "PING":
		reply(w, "")
	case len(f) == 1 && f[0] == "METRICS":
		reply(w, s.Metrics())
	case len(f) == 5 && f[0] == "EMAIL_SEND":
		person, err := strconv.ParseUint(f[2], 10, 32)
		email, ok := readPayload(r, f[4])
		if err != nil || !ok {
			replyErr(w, ErrBadRequest)
			return
		}
		id, err := s.Send(f[1], uint32(person), f[3], email)
		if err != nil {
			replyErr(w, err)
			return
		}
		reply(w, id)
	case len(f) == 3 && f[0] == "RECOVER_SEND":
		body, ok := readPayload(r, f[2])
		userid, email, ok2 := strings.Cut(body, " ")
		if !ok || !ok2 {
			replyErr(w, ErrBadRequest)
			return
		}
		id, err := s.Recover(f[1], userid, email)
		if err != nil {
			replyErr(w, err)
			return
		}
		reply(w, id)
	case len(f) == 3 && f[0] == "FORGOT_ID":
		email, ok := readPayload(r, f[2])
		if !ok {
			replyErr(w, ErrBadRequest)
			return
		}
		if err := s.ForgotID(f[1], email); err != nil {
			replyErr(w, err)
			return
		}
		reply(w, "")
	case len(f) == 2 && f[0] == "SMS_STATUS":
		person, err := strconv.ParseUint(f[1], 10, 32)
		if err != nil {
			replyErr(w, ErrBadRequest)
			return
		}
		st, err := s.SMSStatus(uint32(person))
		if err != nil {
			replyErr(w, err)
			return
		}
		reply(w, st)
	case len(f) == 4 && f[0] == "SMS_SEND":
		person, err := strconv.ParseUint(f[1], 10, 32)
		phone, ok := readPayload(r, f[3])
		if err != nil || !ok {
			replyErr(w, ErrBadRequest)
			return
		}
		session, err := s.SMSSend(uint32(person), f[2], phone)
		if err != nil {
			replyErr(w, err)
			return
		}
		reply(w, session)
	case len(f) == 3 && f[0] == "SMS_CHECK":
		person, err := strconv.ParseUint(f[1], 10, 32)
		code, ok := readPayload(r, f[2])
		if err != nil || !ok {
			replyErr(w, ErrBadRequest)
			return
		}
		phone, err := s.SMSCheck(uint32(person), code)
		if err != nil {
			replyErr(w, err)
			return
		}
		reply(w, phone)
	case len(f) == 2 && f[0] == "EMAIL_POLICY":
		email, ok := readPayload(r, f[1])
		if !ok || !validEmail(strings.TrimSpace(email)) {
			replyErr(w, ErrBadRequest)
			return
		}
		contact, approve := s.Policy(email)
		reply(w, fmt.Sprintf("%d %d", b2i(contact), b2i(approve)))
	case len(f) == 2 && f[0] == "EMAIL_RESEND":
		n, err := s.Resend(f[1])
		if err != nil {
			replyErr(w, err)
			return
		}
		reply(w, strconv.Itoa(n))
	case len(f) == 3 && f[0] == "EMAIL_CHECK":
		code, ok := readPayload(r, f[2])
		if !ok {
			replyErr(w, ErrBadRequest)
			return
		}
		c, err := s.Check(f[1], code)
		if err != nil {
			replyErr(w, err)
			return
		}
		reply(w, fmt.Sprintf("%s %d %s", c.Purpose, c.Person, c.Email))
	default:
		replyErr(w, ErrBadRequest)
	}
}

// newEmail are the purposes that mail a new email (not the account's own).
var newEmail = map[string]bool{"register": true, "contact": true, "verify": true}

// Policy tells whether email may be a contact email, and whether it
// completes the registration (Lists).
func (s *Server) Policy(email string) (contact, autoApprove bool) {
	if s.Lists == nil {
		return true, false
	}
	return s.Lists(strings.TrimSpace(email))
}

func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}
