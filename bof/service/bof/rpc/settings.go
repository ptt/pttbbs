// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"bof/lib/svcmsg"
	"bof/service/bof/flow"
	"bof/service/bof/protocol"
)

func init() {
	register(map[string]command{
		// Those not there stay as they are.
		protocol.CmdSaveUserSettings: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			var s flow.Settings
			if v, ok := r.Get("display_name"); ok {
				t := string(v)
				s.DisplayName = &t
			}
			if _, ok := r.Get("show_nsfw"); ok {
				b := r.Bool("show_nsfw")
				s.ShowNSFW = &b
			}
			if v, ok := r.Get("bio"); ok {
				t := string(v)
				s.Bio = &t
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.SaveSettings(r.Actor, s)
		},
		protocol.CmdChangePassword: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.ChangePassword(r.Actor, r.Text("old_password"), r.Text("new_password"), r.Text("new_password_verify"))
		},
		// The caller checked the code mailed to email.
		protocol.CmdPasswordChangeAfterReset: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.ResetPassword(r.Actor, r.Text("new_password"), r.Text("email"))
		},
		protocol.CmdBBSSetPassword: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.SetPassword(r.Actor, r.Text("new_password"))
		},
		protocol.CmdBBSVerifyPassword: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.VerifyPassword(r.Actor, r.Text("password"))
		},
		protocol.CmdGenerateTOTPSecret: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			t, err := f.GenerateTotp(r.Actor, r.Text("password"))
			if err != nil {
				return nil, err
			}
			m.Add("totp_secret_url", t.URL)
			m.Add("bbs_secret", t.Secret)
			for _, c := range t.BackupCodes {
				m.Add("bbs_backup_code", c)
			}
			return m, nil
		},
		protocol.CmdUpdateTOTP: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			on := r.Bool("enabled")
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.UpdateTotp(r.Actor, r.Text("password"), r.Text("totp_token"), on)
		},
		// A backup code is used up.
		protocol.CmdBBSVerifyTOTP: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.BBS.VerifyTotp(r.Actor, r.Text("totp_token"))
		},
		protocol.CmdBBSAcceptUserAgreement: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			v := r.Int("version")
			if v < 0 || v > 255 {
				r.Bad("version")
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.BBS.SetAgreement(r.Actor, int(v))
		},
		// The caller had person.svc unlock the account, by an email.
		protocol.CmdBBSAccountUnlocked: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.BBS.LogUnlocked(r.Actor)
		},
		// user is the name.
		protocol.CmdBBSCheckNewName: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.BBS.CheckNewName(r.Name)
		},
	})
}
