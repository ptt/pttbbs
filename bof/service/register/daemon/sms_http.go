// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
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

// personCall sends a command to person.svc and returns the reply payload.
func personCall(socket, hdr, payload string) (string, error) {
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(conn, hdr+payload); err != nil {
		return "", err
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	var n int
	if _, err := fmt.Sscanf(line, "OK %d", &n); err != nil {
		return "", fmt.Errorf("person.svc: %s", strings.TrimSpace(line))
	}
	b := make([]byte, n)
	_, err = io.ReadFull(r, b)
	return string(b), err
}

// methodSMS is the verification method of a phone (VMETHOD_SMS).
const methodSMS = 2

// PersonPhoneUsed tells (person.svc VERIFIED_BY) whether any account,
// even a deleted one, verified phone.
func PersonPhoneUsed(socket string) func(phone string) (bool, error) {
	return func(phone string) (bool, error) {
		out, err := personCall(socket, fmt.Sprintf("VERIFIED_BY %d %d\n", methodSMS, len(phone)), phone)
		return strings.TrimSpace(out) != "", err
	}
}

// PersonRecordPhone records (person.svc VERIFY_SET) that person verified phone.
func PersonRecordPhone(socket string) func(person uint32, phone string) error {
	return func(person uint32, phone string) error {
		_, err := personCall(socket, fmt.Sprintf("VERIFY_SET %d %d 0 %d\n", person, methodSMS, len(phone)), phone)
		return err
	}
}
