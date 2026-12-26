// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"pttbbs/big5uao"
	"pttbbs/person/store"
)

type importRegLogEntry struct {
	Username string `json:"username"`
	store.RegFormEvent
}

// importRegisterLog sends parsed legacy Big5 register.log entries to the
// running person.svc in batches. Idempotent when rerun.
func importRegisterLog(c ctlClient, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	const batchSize = 200
	var (
		uid      string
		ev       store.RegFormEvent
		batch    []importRegLogEntry
		imported int
		dups     int
		skipped  int
	)
	sendBatch := func() error {
		if len(batch) == 0 {
			return nil
		}
		payload, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		req := fmt.Sprintf("IMPORT_REGFORM_EVENTS %d\n", len(payload)) + string(payload)
		resp, err := c.call(req, 60*time.Second)
		if err != nil {
			return err
		}
		var res struct {
			Imported int `json:"imported"`
			Dups     int `json:"dups"`
			Skipped  int `json:"skipped"`
		}
		if err := json.Unmarshal(resp, &res); err != nil {
			return err
		}
		imported += res.Imported
		dups += res.Dups
		skipped += res.Skipped
		batch = batch[:0]
		return nil
	}
	flush := func() error {
		if uid == "" {
			return nil
		}
		if ev.Action == "" {
			if ev.DenyReason != "" {
				ev.Action = "deny"
			} else {
				ev.Action = "import"
			}
		}
		batch = append(batch, importRegLogEntry{Username: uid, RegFormEvent: ev})
		uid = ""
		ev = store.RegFormEvent{}
		if len(batch) >= batchSize {
			return sendBatch()
		}
		return nil
	}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(big5uao.DecodeSGR66(sc.Bytes()))
		if line == "----" {
			if err := flush(); err != nil {
				return err
			}
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "uid":
			uid = v
		case "Date":
			if len(v) >= 19 {
				if t, err := time.ParseInLocation("01/02/2006 15:04:05", v[:19], time.Local); err == nil {
					ev.Time = t.Unix()
				}
			}
		case "Approved":
			ev.Action = "approve"
		case "name":
			ev.Realname = v
		case "career":
			ev.Career = v
		case "addr":
			ev.Address = v
		case "email":
			ev.Email = v
		case "lasthost":
			ev.Lasthost = v
		case "reason":
			ev.DenyReason = v
		}
	}
	if err := flush(); err != nil {
		return err
	}
	if err := sendBatch(); err != nil {
		return err
	}
	if err := sc.Err(); err != nil {
		return err
	}
	fmt.Printf("imported %d entries (%d dup, %d skipped)\n", imported, dups, skipped)
	return nil
}
