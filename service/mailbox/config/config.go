// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

// Package config reads $BBSHOME/etc/mailbox.svc.conf: "key = value" lines
// for the flags of mailbox.svc, then a [backup] section for
// "mailbox.ctl daily-backup" (see svcctl.Backup). Lines starting with '#'
// or ';' are comments; '_' and '-' in keys are the same.
package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"pttbbs/svcctl"
)

// Path is the config file under BBSHOME.
func Path(bbsHome string) string { return filepath.Join(bbsHome, "etc", "mailbox.svc.conf") }

// Flag is a top-level "key = value": the flag -key=value of mailbox.svc.
type Flag struct{ Key, Value string }

// Config is the config file.
type Config struct {
	Flags  []Flag
	Backup svcctl.Backup
}

// The flags of mailbox.svc that may be set here; paths are under BBSHOME.
var flagKeys = map[string]bool{"socket": true, "datadir": true, "log": true, "cache-mb": true,
	"file-cache-dir": true, "file-cache-size": true, "mail-files": true, "import-on-use": true}
var pathKeys = map[string]bool{"socket": true, "datadir": true, "log": true, "file-cache-dir": true}

// Load reads path; a missing file is the defaults.
func Load(path, bbsHome string) (*Config, error) {
	c := &Config{Backup: svcctl.DefaultBackup()}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	section := ""
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			if section != "backup" {
				return nil, fmt.Errorf("%s:%d: unknown section [%s]", path, n, section)
			}
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: want key = value", path, n)
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		switch section {
		case "":
			key = strings.ReplaceAll(key, "_", "-")
			if !flagKeys[key] {
				return nil, fmt.Errorf("%s:%d: unknown key %q", path, n, key)
			}
			if pathKeys[key] {
				val = svcctl.BackupPath(val, bbsHome)
			}
			c.Flags = append(c.Flags, Flag{key, val})
		case "backup":
			known, err := c.Backup.Set(strings.ReplaceAll(key, "-", "_"), val, bbsHome)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %v", path, n, err)
			}
			if !known {
				return nil, fmt.Errorf("%s:%d: unknown key %q in [backup]", path, n, key)
			}
		}
	}
	return c, sc.Err()
}
