// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// person.ctl talks to person.svc.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bof/service/person/client"
	"bof/service/person/daemon"
	"bof-site/service/person/passwd"
	"bof-site/service/person/regmaild"
	"bof/service/register/disposable"
	"bof/lib/svcctl"
)

var defaultBBSHome = "/home/bbs"

func usage() {
	fmt.Fprintf(os.Stderr, `usage: person.ctl [-bbshome dir] <command> [args]

commands:
  ping                 checks that person.svc answers
  `+svcctl.Usage+`
  metrics              the next person ID, Pebble's metrics
  stats                command counts and latencies since last daily log
  get <id>             prints person <id>
  who <userid>         prints the person of the account userid
  create-user [file|-] creates a user from a JSON spec (default: stdin)
                       and prints its person ID
  enable-sysop [-r] <userid>
                       makes userid a site admin (-r: removes admin perms)
  accept-user <userid> grants registration perms (ACCEPTED, POST, defaults)
  history <userid>     who had userid when, why deleted, the emails, and
                       the approval (never accepted, accepted, or accepted
                       once and revoked)
  clear-disposable-emails [-n] [file]
                       clears the contact emails in disposable domains
                       (default: etc/disposable_domains), as none; -n: list
  inactive <userid>    whether the account is inactive (not used for long)
  unlock <userid>      makes an inactive account active again
  email <address>      the accounts that ever verified the email
  block-emails <file>  blocks the emails of the A lines of etc/banemail
                       (those verified stay their accounts')
  import-regmaild [file]
                       imports regmaild's emaildb and verifydb, once
                       (default: $BBSHOME/emaildb.db)
  restore-emails [-n] [backup...]
                       gives back contact emails to the accounts without
                       one: those they verified, then those of the same
                       account in old .PASSWDS (newest first); -n: count
  verifications <userid>
                       how the account verified itself (method time key)
  import-register-log <file>
                       imports register.log into the regform audit log;
                       may be run again (updates what was imported)
  regform-history [userid | -n limit]
                       regform audit log (RegFormEvent) for one user or
                       the whole site (default limit 200, 0 = all)
  backup [name]        Pebble checkpoint of core/ (and legacy_slots) under
                       db/person.db/backup/
  daily-backup [flags] [name]
                       for cron: backup, copy, verify, prune
                       ([backup] of etc/person.svc.conf; -h)
  verify-backup <dir>  checks a backup read only
  login <userid> [totp]
                       logs in (the password is read from stdin) and
                       prints the JWT, as the web would
  auth                 tells who the JWT read from stdin is of
  logout               ends the login of the JWT read from stdin
  logins <userid>      lists the logins of userid
  revoke <userid>      ends all the logins of userid
`)
	os.Exit(2)
}

func main() {
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	flag.Usage = usage
	flag.Parse()
	if *bbsHome == "" {
		if *bbsHome = os.Getenv("BBSHOME"); *bbsHome == "" {
			*bbsHome = defaultBBSHome
		}
	}
	args := flag.Args()
	if len(args) == 0 {
		usage()
	}
	c := ctlClient{sock: daemon.SocketPath(*bbsHome)}
	pc := client.New(c.sock)
	var out []byte
	var err error
	switch args[0] {
	case "restart":
		os.Exit(svcctl.Main(svcctl.Options{
			Name:   "person.svc",
			Socket: c.sock,
			Args:   []string{"-bbshome", *bbsHome},
			Ping: func(sock string) error {
				_, err := ctlClient{sock: sock}.call("PING\n", 5*time.Second)
				return err
			},
		}, args[1:]))
	case "ping":
		if _, err = c.call("PING\n", 5*time.Second); err == nil {
			fmt.Println("OK")
		}
	case "metrics":
		out, err = c.call("METRICS\n", 30*time.Second)
	case "stats":
		out, err = c.call("STATS\n", 5*time.Second)
	case "import-register-log":
		if len(args) != 2 {
			usage()
		}
		err = importRegisterLog(c, args[1])
	case "regform-history":
		if len(args) == 1 {
			out, err = c.call("REGFORM_HISTORY_ALL 200\n", 30*time.Second)
		} else if len(args) == 3 && args[1] == "-n" {
			out, err = c.call(fmt.Sprintf("REGFORM_HISTORY_ALL %s\n", args[2]), 30*time.Second)
		} else if len(args) == 2 {
			if out, err = c.call(fmt.Sprintf("BY_NAME %s\n", args[1]), 5*time.Second); err == nil {
				if string(out) == "0" {
					err = errors.New("no such account")
				} else {
					out, err = c.call(fmt.Sprintf("REGFORM_HISTORY %s\n", out), 5*time.Second)
				}
			}
		} else {
			usage()
		}
	case "get":
		if len(args) != 2 {
			usage()
		}
		out, err = c.call(fmt.Sprintf("PERSON %s\n", args[1]), 5*time.Second)
	case "who":
		if len(args) != 2 {
			usage()
		}
		if out, err = c.call(fmt.Sprintf("BY_NAME %s\n", args[1]), 5*time.Second); err == nil {
			if string(out) == "0" {
				err = errors.New("no such account")
			} else {
				out, err = c.call(fmt.Sprintf("PERSON %s\n", out), 5*time.Second)
			}
		}
	case "create-user":
		if len(args) > 2 {
			usage()
		}
		path := "-"
		if len(args) == 2 {
			path = args[1]
		}
		out, err = c.createUser(path)
	case "enable-sysop":
		added, rest := true, args[1:]
		if len(rest) > 0 && rest[0] == "-r" {
			added, rest = false, rest[1:]
		}
		if len(rest) != 1 || strings.HasPrefix(rest[0], "-") {
			usage()
		}
		set, clr, why := passwd.PermSiteAdmin, uint32(0), "person.ctl enable-sysop"
		msg := "now"
		if !added {
			set, clr, why = 0, passwd.PermAdminOnly, "person.ctl enable-sysop -r"
			msg = "no longer"
		}
		if err = c.changePerms(rest[0], set, clr, why); err == nil {
			out = fmt.Appendf(nil, "%s is %s a site admin (on the next login)", rest[0], msg)
		}
	case "accept-user":
		if len(args) != 2 || strings.HasPrefix(args[1], "-") {
			usage()
		}
		if err = c.changePerms(args[1], passwd.PermAcceptSet, passwd.PermNeedApproval, "person.ctl accept-user"); err == nil {
			out = fmt.Appendf(nil, "%s is now accepted (on the next login)", args[1])
		}
	case "clear-disposable-emails":
		dry, rest := false, args[1:]
		if len(rest) > 0 && rest[0] == "-n" {
			dry, rest = true, rest[1:]
		}
		path := disposable.Path(*bbsHome)
		if len(rest) == 1 {
			path = rest[0]
		} else if len(rest) > 1 {
			usage()
		}
		// The list (about 110k domains) is larger than a payload: send its path.
		if path, err = filepath.Abs(path); err == nil {
			out, err = c.call(fmt.Sprintf("CLEAR_EMAILS %d %d\n%s", map[bool]int{false: 0, true: 1}[dry],
				len(path), path), 10*time.Minute)
		}
	case "inactive", "unlock":
		if len(args) != 2 {
			usage()
		}
		if out, err = c.call(fmt.Sprintf("BY_NAME %s\n", args[1]), 5*time.Second); err == nil {
			if string(out) == "0" {
				err = errors.New("no such account")
			} else if args[0] == "unlock" {
				_, err = c.call(fmt.Sprintf("UNLOCK %s person.ctl\n", out), 5*time.Second)
				out = []byte("unlocked")
			} else {
				out, err = c.call(fmt.Sprintf("INACTIVE %s\n", out), 5*time.Second)
				out = []byte(map[string]string{"0": "active", "1": "inactive"}[string(out)])
			}
		}
	case "history":
		if len(args) != 2 {
			usage()
		}
		out, err = c.history(args[1])
	case "email":
		if len(args) != 2 {
			usage()
		}
		out, err = c.emailUsers(args[1])
	case "block-emails":
		if len(args) != 2 {
			usage()
		}
		var b []byte
		if b, err = os.ReadFile(args[1]); err == nil {
			emails, added := banEmails(b), 0
			for i := 0; i < len(emails) && err == nil; i += 10000 {
				chunk := emails[i:min(i+10000, len(emails))]
				body := strings.Join(chunk, "\n")
				if out, err = c.call(fmt.Sprintf("BLOCK_EMAILS %d\n%s", len(body), body), 5*time.Minute); err == nil {
					n, _ := strconv.Atoi(string(out))
					added += n
				}
			}
			out = fmt.Appendf(nil, "%d emails, %d newly blocked", len(emails), added)
		}
	case "import-regmaild":
		if len(args) > 2 {
			usage()
		}
		path := regmaild.Path(*bbsHome)
		if len(args) == 2 {
			path = args[1]
		}
		out, err = c.importRegmaild(path)
	case "restore-emails":
		dry, files := false, args[1:]
		if len(files) > 0 && files[0] == "-n" {
			dry, files = true, files[1:]
		}
		out, err = c.restoreEmails(dry, files)
	case "verifications":
		if len(args) != 2 {
			usage()
		}
		if out, err = c.call(fmt.Sprintf("BY_NAME %s\n", args[1]), 5*time.Second); err == nil {
			out, err = c.call(fmt.Sprintf("VERIFICATIONS %s\n", out), 5*time.Second)
		}
	case "login":
		if len(args) != 2 && len(args) != 3 {
			usage()
		}
		totp := ""
		if len(args) == 3 {
			totp = args[2]
		}
		var tok string
		if tok, err = pc.Login(args[1], readLine(), totp, "person.ctl", "person.ctl"); err == nil {
			out = []byte(tok)
		}
	case "auth":
		var who *client.Who
		if who, err = pc.Auth(readLine()); err == nil {
			out, _ = json.Marshal(who)
		}
	case "logout":
		err = pc.Logout(readLine())
	case "logins", "revoke":
		if len(args) != 2 {
			usage()
		}
		var id int64
		if id, err = pc.ByName(args[1]); err == nil && id == 0 {
			err = errors.New("no such account")
		}
		if err == nil && args[0] == "revoke" {
			var n int
			if n, err = pc.RevokeAll(id); err == nil {
				out = []byte(fmt.Sprintf("%d logins ended", n))
			}
		} else if err == nil {
			var ls []client.LoginView
			if ls, err = pc.ListLogins(id); err == nil {
				for _, l := range ls {
					out = fmt.Appendf(out, "%s  last %s  %s  %s\n", fmtTime(l.Published), fmtTime(l.LastUsed), l.IP, l.UserAgent)
				}
			}
		}
	case "backup":
		if len(args) > 2 {
			usage()
		}
		var dir string
		if dir, err = c.backup(*bbsHome, strings.Join(args[1:], "")); err == nil {
			out = []byte(dir)
		}
	case "daily-backup":
		os.Exit(dailyBackup(c, *bbsHome, args[1:]))
	case "verify-backup":
		if len(args) != 2 {
			usage()
		}
		var ok bool
		if ok, err = verifyBackup(args[1]); err == nil && !ok {
			os.Exit(1)
		}
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "person.ctl %s: %v\n", args[0], err)
		os.Exit(1)
	}
	if len(out) > 0 {
		os.Stdout.Write(out)
		if out[len(out)-1] != '\n' {
			fmt.Println()
		}
	}
}

// readLine reads a line from stdin (a password or a JWT).
func readLine() string {
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimRight(line, "\r\n")
}

func fmtTime(t int64) string { return time.Unix(t, 0).Format("2006-01-02 15:04") }

type ctlClient struct{ sock string }

func (c ctlClient) call(hdr string, wait time.Duration) ([]byte, error) {
	conn, err := net.DialTimeout("unix", c.sock, 3*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(wait))
	if _, err := io.WriteString(conn, hdr); err != nil {
		return nil, err
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	f := strings.Fields(line)
	if len(f) != 2 || f[0] != "OK" {
		return nil, errors.New(strings.TrimSpace(line))
	}
	n, err := strconv.Atoi(f[1])
	if err != nil {
		return nil, err
	}
	buf := make([]byte, n)
	_, err = io.ReadFull(r, buf)
	return buf, err
}

// history tells who had userid, from when to when, and each deletion.
func (c ctlClient) history(userid string) ([]byte, error) {
	js, err := c.call(fmt.Sprintf("NAME_HISTORY %s\n", userid), 5*time.Second)
	if err != nil {
		return nil, err
	}
	var uses []struct {
		ID       int64 `json:"person_id"`
		Since    int64 `json:"since"`
		Until    int64 `json:"until"`
		Released bool  `json:"released"`
	}
	if err := json.Unmarshal(js, &uses); err != nil {
		return nil, err
	}
	var out []byte
	for _, u := range uses {
		until := "now"
		if u.Until != 0 {
			until = fmtTime(u.Until)
		}
		if u.Released {
			until += " (released)"
		}
		out = fmt.Appendf(out, "#%d  %s - %s\n", u.ID, fmtTime(u.Since), until)
		if p, err := c.call(fmt.Sprintf("PERSON %d\n", u.ID), 5*time.Second); err == nil {
			out = fmt.Appendf(out, "  %s\n", p)
		}
		if e, err := c.call(fmt.Sprintf("EMAILS %d\n", u.ID), 5*time.Second); err == nil {
			out = fmt.Appendf(out, "  emails %s\n", e)
		}
		out = append(out, c.regHistory(u.ID)...)
	}
	if len(uses) == 0 {
		out = []byte("never had\n")
	}
	return out, nil
}

// regHistory is the registration state and changes of account id, as
// lines for history (none for a deleted account).
func (c ctlClient) regHistory(id int64) []byte {
	js, err := c.call(fmt.Sprintf("REG_HISTORY %d\n", id), 5*time.Second)
	if err != nil {
		return nil
	}
	var h struct {
		EmailVerified bool  `json:"email_verified"`
		Accepted      bool  `json:"accepted_application"`
		First         int64 `json:"bbs_first_accepted"`
		Events        []struct {
			Time     int64  `json:"time"`
			Accepted bool   `json:"accepted"`
			Justify  string `json:"bbs_justify"`
			Why      string `json:"why"`
		} `json:"bbs_events"`
	}
	if json.Unmarshal(js, &h) != nil {
		return nil
	}
	state := "never accepted"
	switch {
	case h.Accepted:
		state = "accepted"
	case h.First != 0:
		state = "accepted once, revoked now"
	}
	if h.First != 0 {
		state += ", first " + fmtTime(h.First)
	}
	out := fmt.Appendf(nil, "  registration: %s; email verified: %v\n", state, h.EmailVerified)
	for _, e := range h.Events {
		when, what := "(before the upgrade)", "revoked"
		if e.Time != 0 {
			when = fmtTime(e.Time)
		}
		if e.Accepted {
			what = "accepted"
		}
		out = fmt.Appendf(out, "    %s %s %s %s\n", when, what, e.Justify, e.Why)
	}
	return out
}

// emailUsers lists the accounts that ever verified email, and whether it
// is blocked.
func (c ctlClient) emailUsers(email string) ([]byte, error) {
	b, err := c.callPayload("EMAIL_USERS", []byte(email))
	if err != nil {
		return nil, err
	}
	var out []byte
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Fields(l)
		switch {
		case len(f) == 2 && f[0] == "blocked":
			if f[1] == "1" {
				out = append(out, "blocked: no new account may verify it\n"...)
			}
		case len(f) == 5:
			t, _ := strconv.ParseInt(f[2], 10, 64)
			note := ""
			if f[3] == "1" {
				note += " (its contact email)"
			}
			if f[4] == "1" {
				note += " (deleted)"
			}
			out = fmt.Appendf(out, "#%s %-12s since %s%s\n", f[0], f[1], fmtTime(t), note)
		}
	}
	if len(out) == 0 {
		out = []byte("never verified\n")
	}
	return out, nil
}

// createUser reads a JSON user spec from path ("-" for stdin) and creates
// the account via person.svc REGISTER.
func (c ctlClient) createUser(path string) ([]byte, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	var spec struct {
		passwd.UserSpec
		IP string `json:"ip"`
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		return nil, err
	}
	rec, err := passwd.BuildRecord(spec.UserSpec)
	if err != nil {
		return nil, err
	}
	cmd := "REGISTER"
	if spec.IP != "" {
		return c.call(fmt.Sprintf("%s %d %s\n%s", cmd, len(rec), spec.IP, rec), 30*time.Second)
	}
	return c.callPayload(cmd, rec)
}

// changePerms updates userlevel bits of userid via person.svc PERMS.
func (c ctlClient) changePerms(userid string, set, clr uint32, why string) error {
	id, err := c.call(fmt.Sprintf("BY_NAME %s\n", userid), 5*time.Second)
	if err != nil {
		return err
	}
	if string(id) == "0" {
		return errors.New("no such account")
	}
	reqID := fmt.Sprintf("person.ctl-%d-%d", os.Getpid(), time.Now().UnixNano())
	_, err = c.call(fmt.Sprintf("PERMS %s %d %d %s %d\n%s", id, set, clr, reqID, len(why), why), 5*time.Second)
	return err
}

// callPayload sends cmd with payload, as "<cmd> <n>\n" + payload.
func (c ctlClient) callPayload(cmd string, payload []byte) ([]byte, error) {
	return c.call(fmt.Sprintf("%s %d\n%s", cmd, len(payload), payload), 30*time.Second)
}

// banEmails are the emails of the A lines (one address each) of banemail.
func banEmails(b []byte) []string {
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if e := strings.TrimSpace(strings.TrimSuffix(l, "\r")); strings.HasPrefix(e, "A") && strings.Contains(e, "@") {
			out = append(out, e[1:])
		}
	}
	return out
}
