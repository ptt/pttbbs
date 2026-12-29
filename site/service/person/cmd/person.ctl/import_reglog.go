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

	"bof-site/big5uao"
	"bof/service/person/protocol"
	"bof/service/person/store"
)

type importRegLogEntry struct {
	Username  string `json:"username"`
	AdminName string `json:"admin_name,omitempty"`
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
		uid, by string
		ev      store.RegFormEvent
		batch   []importRegLogEntry
		total   = map[string]int{}
	)
	sendBatch := func() error {
		if len(batch) == 0 {
			return nil
		}
		payload, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		resp, err := c.call("counts", protocol.CmdImportRegformEvents, 60*time.Second, "entries", string(payload))
		if err != nil {
			return err
		}
		var res map[string]int
		if err := json.Unmarshal(resp, &res); err != nil {
			return err
		}
		for k, n := range res {
			total[k] += n
		}
		batch = batch[:0]
		return nil
	}
	flush := func() error {
		if uid == "" {
			return nil
		}
		if ev.Action == "" {
			ev.Action = "import"
		}
		batch = append(batch, importRegLogEntry{Username: uid, AdminName: by, RegFormEvent: ev})
		uid, by = "", ""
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
		case "Approved": // admin -> userid
			ev.Action = "approve"
			by, _, _ = strings.Cut(v, " ")
		case "Rejected": // admin -> userid [reason]
			ev.Action = "deny"
			by, _, _ = strings.Cut(v, " ")
			_, reason, _ := strings.Cut(v, " [")
			ev.DenyReason = strings.TrimSuffix(reason, "]")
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
	fmt.Printf("%d added, %d updated, %d there already, %d skipped (no such account, or of an earlier one of that name)\n",
		total["added"], total["updated"], total["dup"], total["skipped"])
	return nil
}
