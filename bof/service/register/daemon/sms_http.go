// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bof/service/person/client"
	personproto "bof/service/person/protocol"
)

// SMSInsert gives a code to the site's SMS service, as register_sms.cc
// did (SMS_INSERT_*): a form POST of secret, phone, ip and code to addr
// (host:port) and uri, with Host host; the session is the header
// X-Aotp-Session-Id of a 200.
func SMSInsert(addr, host, uri, secret string) func(phone, ip, code string) (string, error) {
	c := &http.Client{Timeout: 10 * time.Second}
	return func(phone, ip, code string) (string, error) {
		form := url.Values{"secret": {secret}, "phone": {phone}, "ip": {ip}, "code": {code}}
		req, err := http.NewRequest("POST", "http://"+addr+uri, strings.NewReader(form.Encode()))
		if err != nil {
			return "", err
		}
		req.Host = host
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := c.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("SMS service: %s", resp.Status)
		}
		sid := strings.TrimSpace(resp.Header.Get("X-Aotp-Session-Id"))
		if sid == "" || strings.ContainsAny(sid, " \t\r\n") {
			return "", fmt.Errorf("SMS service: no session")
		}
		return sid, nil
	}
}

// methodSMS is the verification method of a phone (VMETHOD_SMS).
const methodSMS = 2

// PersonPhoneUsed tells (person.svc VERIFIED_BY) whether any account,
// even a deleted one, verified phone.
func PersonPhoneUsed(socket string) func(phone string) (bool, error) {
	return func(phone string) (bool, error) {
		m, err := client.New(socket).Call(personproto.CmdVerifiedBy, client.Fields("method", methodSMS, "key", phone))
		return len(m) > 0, err
	}
}

// PersonRecordPhone records (person.svc VERIFY_SET) that person verified phone.
func PersonRecordPhone(socket string) func(person uint32, phone string) error {
	return func(person uint32, phone string) error {
		return client.New(socket).SetVerification(int64(person), methodSMS, phone)
	}
}
