// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

// Package svcconf reads the <service>.conf of the services configured by
// flags only (e.g. search.svc, utmp.svc). Each line is a flag:
//
//	key = value    key: value    key value    -flag value    -flag=value
//
// with # ; // comments. Keys are lower cased with _ as -; "daemon" or
// "daemonize" is -d, "debug" is -D. The flags read go before those of the
// command line, so that the command line wins. The flags end at the first
// [section] (e.g. [backup], see svcctl.LoadBackup).
package svcconf

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Fix rewrites the value of a key (e.g. a duration without a unit).
type Fix func(key, val string) string

// Config is what Load read.
type Config struct {
	Path   string   // the file: -conf, else $BBSHOME/etc/<name>.conf if there
	Loaded bool     // Path was read
	Args   []string // its flags
}

// Load reads the config of name (e.g. "utmp.svc"): the file of -conf or -c
// in cli, else $BBSHOME/etc/<name>.conf if there; "none" reads none. A
// file missing is no error.
func Load(bbsHome, name string, cli []string, fix Fix) (Config, error) {
	c := Config{Path: filepath.Join(bbsHome, "etc", name+".conf")}
	if _, err := os.Stat(c.Path); err != nil {
		c.Path = ""
	}
	for i, arg := range cli {
		if (arg == "-conf" || arg == "--conf" || arg == "-c") && i+1 < len(cli) {
			c.Path = cli[i+1]
			break
		}
		if k, v, ok := strings.Cut(arg, "="); ok && (k == "-conf" || k == "--conf" || k == "-c") {
			c.Path = v
			break
		}
	}
	if c.Path == "" || c.Path == "none" {
		return c, nil
	}
	args, err := ParseFile(c.Path, fix)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	c.Loaded, c.Args = true, args
	return c, nil
}

// ParseFile returns the flags of a config file; fix may be nil.
func ParseFile(path string, fix Fix) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var args []string
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "//") {
			continue
		}
		// Sections (e.g. [backup]) are for the .ctl tool, not flags.
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			break
		}

		if strings.HasPrefix(line, "-") {
			if eqIdx := strings.Index(line, "="); eqIdx != -1 {
				k := strings.TrimSpace(line[:eqIdx])
				v := strings.Trim(strings.TrimSpace(line[eqIdx+1:]), `"'`)
				args = append(args, fmt.Sprintf("%s=%s", k, v))
				continue
			}
			parts := strings.Fields(line)
			if len(parts) == 1 {
				args = append(args, parts[0])
			} else {
				args = append(args, parts[0], strings.Trim(parts[1], `"'`))
			}
			continue
		}

		var key, val string
		if eqIdx := strings.IndexAny(line, "=:"); eqIdx != -1 {
			key = strings.TrimSpace(line[:eqIdx])
			val = strings.TrimSpace(line[eqIdx+1:])
		} else {
			parts := strings.Fields(line)
			key = parts[0]
			if len(parts) > 1 {
				val = strings.Join(parts[1:], " ")
			}
		}

		key = strings.ToLower(key)
		key = strings.ReplaceAll(key, "_", "-")
		val = strings.Trim(val, `"'`)

		switch key {
		case "daemon", "daemonize":
			key = "d"
		case "debug":
			key = "D"
		}
		if fix != nil {
			val = fix(key, val)
		}

		flagKey := "-" + key
		if val == "" {
			args = append(args, flagKey)
		} else {
			args = append(args, fmt.Sprintf("%s=%s", flagKey, val))
		}
	}
	return args, nil
}

// ExpandVerbose turns -vv (any number of v) into that many -v.
func ExpandVerbose(args []string) []string {
	var res []string
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && len(arg) > 2 {
			allV := true
			for _, r := range arg[1:] {
				if r != 'v' && r != 'V' {
					allV = false
					break
				}
			}
			if allV {
				for i := 0; i < len(arg)-1; i++ {
					res = append(res, "-v")
				}
				continue
			}
		}
		res = append(res, arg)
	}
	return res
}
