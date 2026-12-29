// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// 2FA (Lemmy's totp_2fa_secret; backup codes are BBS-only), kept by
// person.svc ('p'+id+'z') with an optional .otpauth copy via SiteHooks.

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
// .otpauth only is taken in first when LoadTOTP hook is configured.
func (s *Server) totpOf(id uint32, userid string) (*store.TOTP, error) {
	t, ok, err := s.store.TOTP(id)
	if err != nil || ok {
		return t, err
	}
	if s.hooks.LoadTOTP == nil {
		return nil, nil
	}
	if t, ok = s.hooks.LoadTOTP(userid); !ok {
		return nil, nil
	}
	return t, s.store.PutTOTP(id, t)
}

func (s *Server) has2FA(id uint32, userid string) bool {
	t, err := s.totpOf(id, userid)
	return err == nil && t != nil && t.Secret != ""
}

// verify2FA checks a 6-digit RFC 6238 TOTP code, or an 8-digit backup code.
func (s *Server) verify2FA(id uint32, userid string, code []byte) bool {
	t, err := s.totpOf(id, userid)
	if err != nil || t == nil || t.Secret == "" {
		return false
	}
	switch len(code) {
	case 6:
		return checkTOTPCode(t.Secret, code, s.clock())
	case 8:
		after, ok, err := s.store.UseBackupCode(id, string(code))
		if err != nil || !ok {
			return false
		}
		if s.hooks.SaveTOTP != nil {
			if err := s.hooks.SaveTOTP(userid, after); err != nil {
				log.Printf("[person.svc] .otpauth of %s: %v", userid, err)
			}
		}
		return true
	}
	return false
}

// SetTwoFA sets the 2FA mode of account id, with the new t if not nil;
// mode 0 drops the secret.
func (s *Server) SetTwoFA(id uint32, mode uint8, t *store.TOTP) error {
	defer s.lockAccts(id)()
	p, err := s.livePerson(id)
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
	case !s.has2FA(id, p.Name):
		return errNo2FA
	default:
		err = s.store.SetTwoFA(id, mode)
	}
	if err != nil {
		return err
	}
	if (mode == 0 || t != nil) && s.hooks.SaveTOTP != nil {
		if err := s.hooks.SaveTOTP(p.Name, t); err != nil {
			log.Printf("[person.svc] .otpauth of %s: %v", p.Name, err)
		}
	}
	n := 0
	if mode != 0 || t == nil {
		n, _ = s.sess.DeleteTokens(id)
	}
	log.Printf("[person.svc] SET_2FA %s #%d: %d%s, %d logins ended", p.Name, id, mode,
		map[bool]string{true: " (new secret)"}[t != nil], n)
	s.notifyAuthChanged(id, "2fa")
	return nil
}

// Verify2FA checks a code of account id (inside a session); failures
// count as those of logins.
func (s *Server) Verify2FA(id uint32, code []byte) error {
	p, err := s.livePerson(id)
	if err != nil {
		return err
	}
	now := s.clock()
	if err := s.attempt(id, now); err != nil {
		return err
	}
	if !s.verify2FA(id, p.Name, code) {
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
