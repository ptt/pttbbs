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
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bof-site/fhdr"
	"bof-site/term"
	"pttbbs/person/passwd"
	"pttbbs/person/regmaild"
	"bof/lib/svcctl"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
	bofproto "bof/service/bof/protocol"
	bofrpc "bof/service/bof/rpc"
	"bof/service/person/client"
	"bof/service/person/daemon"
	"bof/service/person/protocol"
	"bof/service/person/store"
	"bof/service/register/disposable"
	"bof/siteapi"
)

var defaultBBSHome = "/home/bbs"

func usage() {
	fmt.Fprintf(os.Stderr, `usage: person.ctl [-bbshome dir] [-encoding auto|utf-8|big5] <command> [args]

commands:
  `+svcctl.CommonUsage+`
  status               the commands done, the next person ID, Pebble's metrics
  stats                command counts and latencies since last daily log
  get <id>             prints person <id>
  who <userid>         prints the person of the account userid
  create-user [file|-] creates a user from a JSON spec (default: stdin)
                       and prints its person ID
  enable-sysop [-r] <userid>
                       makes userid a site admin (-r: removes admin perms)
  accept-user [-phone 09xxxxxxxx] <userid>
                       grants registration perms (ACCEPTED, POST, defaults);
                       -phone: as verified by that phone, which no other
                       account may verify then
  remove <userid> <reason>
                       marks an account removed (reversible via restore)
  restore <userid>     restores a previously removed account (moderator roles
                       removed earlier are not restored automatically)
  purge [-y] [-as admin] <userid> <reason>
                       permanently wipes an account via bof.svc (home, mail,
                       readmarks, person.db; requires bof.svc running)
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
  upgrade              brings the database of an older person.svc to the
                       current layout, while person.svc is stopped; the old
                       ones stay as db/person.db/core.big5 and core.v6
  login <userid> [totp]
                       logs in (the password is read from stdin) and
                       prints the JWT, as the web would
  auth                 tells who the JWT read from stdin is of
  logout               ends the login of the JWT read from stdin
  logins <userid>      lists the logins of userid
  revoke <userid>      ends all the logins of userid

person.svc keeps texts in UTF-8. Reasons typed and what is printed are
converted from and to Big5 when the locale ($LC_ALL, $LC_CTYPE, $LANG) says
Big5, or with -encoding big5. Files (create-user) are UTF-8.
`)
	os.Exit(2)
}

func main() {
	siteapi.Legacy = fhdr.NewLegacy()
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	hook := term.OutputHook(false, "")
	encoding := hook.RegisterFlag(flag.CommandLine)
	flag.Usage = usage
	flag.Parse()
	tty, err := hook.Open(encoding)
	if err != nil {
		fmt.Fprintf(os.Stderr, "person.ctl: %v\n", err)
		os.Exit(2)
	}
	if *bbsHome == "" {
		if *bbsHome = os.Getenv("BBSHOME"); *bbsHome == "" {
			*bbsHome = defaultBBSHome
		}
	}
	args := tty.Args(flag.Args())
	if len(args) == 0 {
		usage()
	}
	c := ctlClient{sock: daemon.SocketPath(*bbsHome)}
	pc := client.New(c.sock)
	var out []byte
	var id int64
	if code, done := svcctl.Common(svcctl.Options{
		Name:   "person.svc",
		Socket: c.sock,
		Args:   []string{"-bbshome", *bbsHome},
		Ping:   svcrpc.Ping,
	}, args); done {
		os.Exit(code)
	}
	switch args[0] {
	case "status", "metrics":
		var text string
		text, err = svcrpc.Status(c.sock)
		out = []byte(text)
	case "stats":
		out, err = c.call("text", protocol.CmdStats, 5*time.Second)
	case "import-register-log":
		if len(args) != 2 {
			usage()
		}
		err = importRegisterLog(c, args[1])
	case "regform-history":
		if len(args) == 1 {
			out, err = c.call("history", protocol.CmdRegformHistoryAll, 30*time.Second, "limit", 200)
		} else if len(args) == 3 && args[1] == "-n" {
			out, err = c.call("history", protocol.CmdRegformHistoryAll, 30*time.Second, "limit", args[2])
		} else if len(args) == 2 {
			if id, err = c.account(args[1]); err == nil {
				out, err = c.call("history", protocol.CmdRegformHistory, 5*time.Second, "id", id)
			}
		} else {
			usage()
		}
	case "get":
		if len(args) != 2 {
			usage()
		}
		if id, err = strconv.ParseInt(args[1], 10, 64); err == nil {
			out, err = c.person(id)
		}
	case "who":
		if len(args) != 2 {
			usage()
		}
		if id, err = c.account(args[1]); err == nil {
			out, err = c.person(id)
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
		phone, rest := "", args[1:]
		if len(rest) > 1 && rest[0] == "-phone" {
			phone, rest = rest[1], rest[2:]
		}
		if len(rest) != 1 || strings.HasPrefix(rest[0], "-") || len(args) == 4 && phone == "" {
			usage()
		}
		args = append(args[:1:1], rest...)
		if phone != "" {
			if err = c.verifyPhone(args[1], phone, time.Now()); err != nil {
				break
			}
		}
		if err = c.changePerms(args[1], passwd.PermAcceptSet, passwd.PermNeedApproval, "person.ctl accept-user"); err == nil {
			out = fmt.Appendf(nil, "%s is now accepted (on the next login)", args[1])
		}
	case "remove":
		if len(args) < 3 {
			usage()
		}
		userid, reason := args[1], strings.Join(args[2:], " ")
		if id, err = c.account(userid); err == nil {
			_, err = c.call("", protocol.CmdRemove, 5*time.Second,
				"id", id, "name", userid, "kind", "REMOVE", "reason", reason)
			if err == nil {
				out = fmt.Appendf(nil, "%s (#%d) removed (restore with person.ctl restore %s)", userid, id, userid)
			}
		}
	case "restore":
		if len(args) != 2 {
			usage()
		}
		userid := args[1]
		if id, err = c.findRemovedAccount(userid); err == nil {
			_, err = c.call("", protocol.CmdRestorePerson, 5*time.Second, "id", id, "name", userid)
			if err == nil {
				out = fmt.Appendf(nil, "%s (#%d) restored (note: moderator/board roles removed earlier are not restored automatically)", userid, id)
			}
		}
	case "purge":
		yes, asAdmin, rest := false, "SYSOP", args[1:]
		for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
			switch {
			case rest[0] == "-y":
				yes, rest = true, rest[1:]
			case rest[0] == "-as" && len(rest) >= 2:
				asAdmin, rest = rest[1], rest[2:]
			default:
				usage()
			}
		}
		if len(rest) < 2 {
			usage()
		}
		userid, reason := rest[0], strings.Join(rest[1:], " ")
		if !yes {
			fmt.Fprintf(os.Stderr, "PERMANENTLY PURGE %s? Type userid to confirm: ", userid)
			if !strings.EqualFold(strings.TrimSpace(readLine()), userid) {
				fmt.Fprintln(os.Stderr, "aborted")
				os.Exit(1)
			}
		}
		var m svcmsg.Msg
		m.Add("user", asAdmin)
		m.Add("from", "person.ctl")
		m.Add("person_name", userid)
		m.Add("reason", reason)
		if _, err = svcrpc.Call(bofrpc.SocketPath(*bbsHome), 30*time.Second, bofproto.CmdPurgePerson, m); err == nil {
			out = fmt.Appendf(nil, "%s purged via bof.svc", userid)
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
		// The list (about 110k domains) is larger than a message: send its path.
		if path, err = filepath.Abs(path); err == nil {
			out, err = c.call("text", protocol.CmdClearEmails, 10*time.Minute, "dry", dry, "path", path)
		}
	case "inactive", "unlock":
		if len(args) != 2 {
			usage()
		}
		if id, err = c.account(args[1]); err == nil && args[0] == "unlock" {
			_, err = c.call("", protocol.CmdUnlock, 5*time.Second, "id", id, "by", "person.ctl")
			out = []byte("unlocked")
		} else if err == nil {
			out, err = c.call("inactive", protocol.CmdInactive, 5*time.Second, "id", id)
			out = []byte(map[string]string{"0": "active", "1": "inactive"}[string(out)])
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
				if out, err = c.call("count", protocol.CmdBlockEmails, 5*time.Minute, "text", body); err == nil {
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
		if id, err = c.account(args[1]); err == nil {
			out, err = c.verifications(id)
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
		if id, err = c.account(args[1]); err == nil && args[0] == "revoke" {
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
		var dir, histDir string
		if dir, histDir, err = c.backup(*bbsHome, strings.Join(args[1:], "")); err == nil {
			out = []byte(dir)
			if histDir != "" {
				fmt.Fprintf(os.Stderr, "history: %s\n", histDir)
			}
		}
	case "daily-backup":
		os.Exit(dailyBackup(c, *bbsHome, args[1:]))
	case "upgrade":
		if len(args) != 1 {
			usage()
		}
		err = store.Upgrade(store.Dir(*bbsHome), passwd.AccountOf, passwd.VerifyV7, func(format string, a ...any) {
			fmt.Printf(format+"\n", a...)
		})
	case "verify-backup":
		if len(args) == 3 && args[1] == "-history" {
			var ok bool
			if ok, err = verifyHistoryBackup(args[2]); err == nil && !ok {
				os.Exit(1)
			}
		} else if len(args) == 2 {
			var ok bool
			if ok, err = verifyBackup(args[1]); err == nil && !ok {
				os.Exit(1)
			}
		} else {
			usage()
		}
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "person.ctl %s: %v\n", args[0], err)
		os.Exit(1)
	}
	if len(out) > 0 {
		tty.Write(os.Stdout, string(out))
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

// call asks person.svc for the field key of the reply ("": none).
func (c ctlClient) call(key, cmd string, wait time.Duration, kv ...any) ([]byte, error) {
	pc := client.Client{Socket: c.sock, Timeout: wait}
	m, err := pc.Call(cmd, client.Fields(kv...))
	v, _ := m.Get(key)
	return v, err
}

// person is a person, as JSON.
func (c ctlClient) person(id int64) ([]byte, error) {
	var p store.Person
	if err := client.New(c.sock).Get(&p, protocol.CmdPerson, client.Fields("id", id)); err != nil {
		return nil, err
	}
	return json.Marshal(p)
}

// account is the person ID of the account userid.
func (c ctlClient) account(userid string) (int64, error) {
	id, err := client.New(c.sock).ByName(userid)
	if err == nil && id == 0 {
		err = errors.New("no such account")
	}
	return id, err
}

func (c ctlClient) findRemovedAccount(userid string) (int64, error) {
	js, err := c.call("history", protocol.CmdNameHistory, 5*time.Second, "name", userid)
	if err != nil {
		return 0, err
	}
	var uses []store.NameUse
	if err := json.Unmarshal(js, &uses); err != nil {
		return 0, err
	}
	for i := len(uses) - 1; i >= 0; i-- {
		var p store.Person
		if err := client.New(c.sock).Get(&p, protocol.CmdPerson, client.Fields("id", uses[i].ID)); err != nil {
			continue
		}
		if p.Kind == store.KindAccount && strings.EqualFold(p.Name, userid) && p.Deleted != 0 && p.Purged == 0 {
			return int64(p.ID), nil
		}
	}
	return 0, fmt.Errorf("no removed account %q", userid)
}

func (c ctlClient) findAccountOrRemoved(userid string) (int64, error) {
	if id, err := client.New(c.sock).ByName(userid); err == nil && id != 0 {
		return id, nil
	}
	return c.findRemovedAccount(userid)
}

// history tells who had userid, from when to when, and each deletion.
func (c ctlClient) history(userid string) ([]byte, error) {
	js, err := c.call("history", protocol.CmdNameHistory, 5*time.Second, "name", userid)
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
		if p, err := c.person(u.ID); err == nil {
			out = fmt.Appendf(out, "  %s\n", p)
		}
		if m, err := client.New(c.sock).Call(protocol.CmdEmails, client.Fields("id", u.ID)); err == nil {
			e, _ := json.Marshal(m.Texts("email"))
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
	if client.New(c.sock).Get(&h, protocol.CmdRegHistory, client.Fields("id", id)) != nil {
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
	m, err := client.New(c.sock).Call(protocol.CmdEmailUsers, client.Fields("email", email))
	if err != nil {
		return nil, err
	}
	users, err := wire.List[struct {
		ID      int64  `json:"id"`
		Name    string `json:"name"`
		Time    int64  `json:"time"`
		Current bool   `json:"current"`
		Deleted bool   `json:"deleted"`
	}](m, "id")
	if err != nil {
		return nil, err
	}
	var out []byte
	if m.Text("blocked") == "1" {
		out = append(out, "blocked: no new account may verify it\n"...)
	}
	for _, u := range users {
		note := ""
		if u.Current {
			note += " (its contact email)"
		}
		if u.Deleted {
			note += " (deleted)"
		}
		out = fmt.Appendf(out, "#%d %-12s since %s%s\n", u.ID, u.Name, fmtTime(u.Time), note)
	}
	if len(out) == 0 {
		out = []byte("never verified\n")
	}
	return out, nil
}

// verifications are how account id verified itself, a line each.
func (c ctlClient) verifications(id int64) ([]byte, error) {
	m, err := client.New(c.sock).Call(protocol.CmdVerifications, client.Fields("id", id))
	if err != nil {
		return nil, err
	}
	vs, err := wire.List[store.Verification](m, "person")
	var out []byte
	for _, v := range vs {
		out = fmt.Appendf(out, "%d %d %s\n", v.Method, v.Time, v.Key)
	}
	return out, err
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
	a, err := spec.Account()
	if err != nil {
		return nil, err
	}
	req := wire.Msg(a)
	req.Add("ip", spec.IP)
	m, err := client.New(c.sock).Call(protocol.CmdRegister, req)
	return []byte(m.Text("id")), err
}

// changePerms updates userlevel bits of userid via person.svc PERMS.
func (c ctlClient) changePerms(userid string, set, clr uint32, why string) error {
	id, err := c.account(userid)
	if err != nil {
		return err
	}
	reqID := fmt.Sprintf("person.ctl-%d-%d", os.Getpid(), time.Now().UnixNano())
	_, err = c.call("", protocol.CmdPerms, 5*time.Second, "id", id, "set", set, "clear", clr, "request_id", reqID, "reason", why)
	return err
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
