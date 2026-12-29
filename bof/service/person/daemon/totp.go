// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// 2FA (Lemmy's totp_2fa_secret; backup codes are BBS-only), kept by
// person.svc ('z') with its copy in the home of the account (.otpauth):
//
//	SET_2FA id mode [totp_2fa_secret bbs_backup_code...]: the mode (u_2fa),
//	        with a new secret if given; mode 0 drops the secret, or keeps the
//	        one given as not on yet (Lemmy's GenerateTotpSecret, then
//	        UpdateTotp turns it on). Ends the logins of the web.
//	VERIFY_2FA id code: incorrect_totp_token if it is not a TOTP code, or a
//	        backup code (then used up); failures lock as those of logins
//	        (bbs_account_locked)

import (
	"errors"
	"log"
	"strings"

	"bof/lib/svcmsg"
	"bof/service/person/protocol"
	"bof/service/person/store"
)

var (
	errNo2FA      = errors.New("bbs_no_2fa")
	errBadRequest = errors.New("invalid_body_field")
)

// totpOf returns the 2FA of person id (account userid); one kept in its
// .otpauth only is taken in first.
func (s *Server) totpOf(id uint32, userid string) (*store.TOTP, error) {
	t, ok, err := s.store.TOTP(id)
	if err != nil || ok {
		return t, err
	}
	if t, ok = s.accts.LoadTOTP(userid); !ok {
		return nil, nil
	}
	return t, s.store.PutTOTP(id, t)
}

func (s *Server) has2FA(id uint32, userid string) bool {
	t, err := s.totpOf(id, userid)
	return err == nil && t != nil && t.Secret != ""
}

// verify2FA checks a TOTP code, or a backup code (used up then).
func (s *Server) verify2FA(id uint32, userid string, code []byte) bool {
	t, err := s.totpOf(id, userid)
	if err != nil || t == nil || t.Secret == "" {
		return false
	}
	switch len(code) {
	case 6:
		return s.accts.CheckTOTP(t.Secret, code)
	case 8:
		after, ok, err := s.store.UseBackupCode(id, string(code))
		if err != nil || !ok {
			return false
		}
		if err := s.accts.SaveTOTP(userid, after); err != nil {
			log.Printf("[person.svc] .otpauth of %s: %v", userid, err)
		}
		return true
	}
	return false
}

// SetTwoFA sets the 2FA mode of account id, with the new t if
// not nil; mode 0 drops the secret. Its record and .otpauth get copies, and
// the logins of the web, which did not ask the 2FA it has now, end; not for
// a new t that is not on yet (mode 0), as who made it on the web is still to
// turn it on.
func (s *Server) SetTwoFA(id uint32, mode uint8, t *store.TOTP) error {
	defer s.lockAccts(id)()
	f, err := s.accountRec(id)
	if err != nil {
		return err
	}
	switch {
	case t != nil:
		if t.Secret == "" || strings.ContainsAny(t.Secret, "\r\n") {
			return errBadRequest
		}
		err = s.store.SetTOTP(id, t, mode)
	case mode == 0:
		err = s.store.SetTOTP(id, nil, 0)
	case !s.has2FA(id, f.UserID):
		return errNo2FA
	default:
		err = s.store.SetTwoFA(id, mode)
	}
	if err != nil {
		return err
	}
	if mode == 0 || t != nil {
		if err := s.accts.SaveTOTP(f.UserID, t); err != nil {
			log.Printf("[person.svc] .otpauth of %s: %v", f.UserID, err)
		}
	}
	if err := s.accts.SetTwoFA(id, mode); err != nil {
		log.Printf("[person.svc] u_2fa of #%d to its record: %v", id, err)
	}
	n := 0
	if mode != 0 || t == nil {
		n, _ = s.sess.DeleteTokens(id)
	}
	log.Printf("[person.svc] SET_2FA %s #%d: %d%s, %d logins ended", f.UserID, id, mode,
		map[bool]string{true: " (new secret)"}[t != nil], n)
	s.notifyAuthChanged(id, "2fa")
	return nil
}

// Verify2FA checks a code of account id (inside a session); failures
// count as those of logins.
func (s *Server) Verify2FA(id uint32, code []byte) error {
	f, err := s.accountRec(id)
	if err != nil {
		return err
	}
	now := s.clock()
	if err := s.attempt(id, now); err != nil {
		return err
	}
	if !s.verify2FA(id, f.UserID, code) {
		return errIncorrectTOTP
	}
	s.sess.SetFailures(id, store.Failures{})
	return nil
}

func init() {
	register(map[string]command{
		protocol.CmdSet2FA: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			id, mode := r.ID("id"), r.U32("mode")
			if mode > 255 {
				r.Bad("mode")
			}
			var t *store.TOTP
			if secret, ok := r.Get("totp_2fa_secret"); ok {
				t = &store.TOTP{Secret: string(secret)}
				for _, c := range r.Texts("bbs_backup_code") {
					t.Backup = append(t.Backup, store.BackupCode{Code: c})
				}
			}
			return checked(r, func() (svcmsg.Msg, error) { return nil, s.SetTwoFA(id, uint8(mode), t) })
		}},
		protocol.CmdVerify2FA: {run: func(s *Server, r *request) (svcmsg.Msg, error) {
			id := r.ID("id")
			return checked(r, func() (svcmsg.Msg, error) { return nil, s.Verify2FA(id, []byte(r.Raw("code"))) })
		}},
	})
}
