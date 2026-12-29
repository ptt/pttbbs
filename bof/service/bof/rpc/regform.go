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
		// mode is for log/validate_reg.log, none: not logged. notified: 0 if
		// the person could not be mailed.
		protocol.CmdApproveRegistrationApplication: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			appID := uint32(r.ID("app_id", 32))
			approve := r.Bool("approve")
			if _, ok := r.Get("approve"); !ok {
				r.Bad("approve")
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			v, notified, err := f.ReviewRegForm(r.Actor, appID, approve, r.Text("deny_reason"), r.Text("mode"))
			if err != nil {
				return nil, err
			}
			m.AddInt("notified", b2i(notified))
			m.AddInt("id", int64(v.ID))
			m.AddInt("person_id", int64(v.PersonID))
			m.Add("username", v.Username)
			m.Add("status", v.Status)
			m.Add("bbs_realname", v.Realname)
			m.Add("bbs_career", v.Career)
			m.Add("bbs_address", v.Address)
			m.Add("bbs_email", v.Email)
			m.Add("bbs_lasthost", v.Lasthost)
			m.AddInt("admin_id", int64(v.AdminID))
			m.Add("admin_name", v.AdminName)
			m.Add("deny_reason", v.DenyReason)
			m.AddInt("submitted_at", v.SubmittedAt)
			m.AddInt("decided_at", v.DecidedAt)
			return m, nil
		},
	})
}
