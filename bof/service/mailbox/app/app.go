// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package app runs mailbox.svc with explicit site hooks.
package app

import (
	"cmp"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"bof/lib/filecache"
	"bof/lib/svcmain"
	"bof/lib/svcrpc"
	"bof/service/mailbox/config"
	"bof/service/mailbox/daemon"
	"bof/service/mailbox/store"
	personclient "bof/service/person/client"
	"bof/siteapi"
)

// Hooks connect mailbox.svc to the host site.
type Hooks struct {
	Limits    siteapi.Limits                    // required
	Codec     siteapi.Codec                     // required
	CheckHost func(bbsHome string) error        // optional (fileheader check, chdir, SHM)
	Cache     func(c siteapi.Codec) store.Cache // optional; nil uses NoCache + NoMailFiles
	Users     daemon.Users                      // optional; nil asks person.svc
	Published func(box string) (uint32, error)  // optional; nil asks person.svc
}

// personUsers resolves mailboxes via person.svc when no BBS SHM is provided.
type personUsers struct{ c *personclient.Client }

func (u personUsers) LoadMailUser(userid string) (int, string, bool) {
	id, err := u.c.ByName(userid)
	if err != nil || id <= 0 {
		return 0, "", false
	}
	p, err := u.c.Person(id)
	if err != nil || p.Deleted != 0 {
		return 0, "", false
	}
	return int(p.ID), p.Name, false
}

func (u personUsers) Published(box string) (uint32, error) {
	id, err := u.c.ByName(box)
	if err != nil || id <= 0 {
		return 0, &store.Error{Code: store.ErrNoMailbox.Code, Detail: box}
	}
	p, err := u.c.Person(id)
	if err != nil || p.Deleted != 0 {
		return 0, &store.Error{Code: store.ErrNoMailbox.Code, Detail: box}
	}
	if p.Firstlogin != 0 {
		return p.Firstlogin, nil
	}
	return uint32(p.Published), nil
}

func confArg(args []string, def string) string {
	for i, arg := range args {
		name, val, hasVal := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if !strings.HasPrefix(arg, "-") || name != "conf" {
			continue
		}
		if hasVal {
			return val
		}
		if i+1 < len(args) {
			return args[i+1]
		}
	}
	return def
}

// Main runs mailbox.svc.
func Main(defaultHome string, h Hooks) {
	if h.Limits.ActorNameMaxLength <= 0 || h.Codec == nil {
		fmt.Fprintln(os.Stderr, "[mailbox.svc] site limits and codec must be set")
		os.Exit(1)
	}
	siteapi.SiteLimits = h.Limits
	bbsHome := cmp.Or(os.Getenv("BBSHOME"), defaultHome)

	confPath := flag.String("conf", config.Path(bbsHome), "Config file (its flags, then [backup] for mailbox.ctl)")
	socket := flag.String("socket", daemon.SocketPath(bbsHome), "UNIX socket")
	dataDir := flag.String("datadir", store.DefaultDir(bbsHome), "Directory of the database")
	cacheMB := flag.Int("cache-mb", 256, "Pebble block cache, in MB")
	logPath := flag.String("log", filepath.Join(bbsHome, "log", "mailbox.svc.log"), "Path to log file")
	debugMode := flag.Bool("D", false, "Debug mode (log to stdout, do not daemonize)")
	daemonize := flag.Bool("d", true, "Daemonize mode (fork and exit 0 after setup ok)")
	verbose := flag.Bool("v", false, "Verbose")
	fileCacheDir := flag.String("file-cache-dir", filepath.Join(bbsHome, "cache", "mail"),
		"Files of BBS_GET_CACHED_PRIVATE_MESSAGE")
	fileCacheSize := flag.String("file-cache-size", "1G", "Bytes of the file cache (K, M, G; 0: none)")
	importOnUse := flag.Bool("import-on-use", false,
		"Import a mailbox never imported from its files on its first use (moving a running site)")
	mailFiles := flag.Bool("mail-files", true,
		"Write the mail files in the homes (false: index only, once mbbsd reads the file cache)")
	conf, err := config.Load(confArg(os.Args[1:], *confPath), bbsHome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[mailbox.svc] %v\n", err)
		os.Exit(2)
	}
	var args []string
	for _, f := range conf.Flags {
		args = append(args, "-"+f.Key+"="+f.Value)
	}
	if err := flag.CommandLine.Parse(append(args, os.Args[1:]...)); err != nil {
		os.Exit(2)
	}

	if *debugMode {
		*daemonize = false
	}
	if *daemonize {
		if svcrpc.IsSocketOccupied(*socket) {
			fmt.Fprintf(os.Stderr, "[mailbox.svc] Error: another instance is running\n")
			os.Exit(1)
		}
		if err := svcmain.ForkDaemon(svcmain.ForkOptions{}); err != nil {
			fmt.Fprintf(os.Stderr, "[mailbox.svc] Failed to daemonize: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("[mailbox.svc] Starting in background...\n")
		os.Exit(0)
	}

	if !*debugMode {
		if f, err := svcmain.OpenLog(*logPath); err == nil {
			if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
				log.Printf("[mailbox.svc] Warning: SetCrashOutput: %v", err)
			}
		}
	}
	log.Printf("[mailbox.svc] Starting... BBSHOME: %s", bbsHome)

	if h.CheckHost != nil {
		if err := h.CheckHost(bbsHome); err != nil {
			log.Fatalf("[mailbox.svc] %v", err)
		}
	}
	if err := os.MkdirAll(*dataDir, 0755); err != nil {
		log.Fatalf("[mailbox.svc] %v", err)
	}

	var cache store.Cache
	noMailFiles := !*mailFiles
	if h.Cache != nil {
		cache = h.Cache(h.Codec)
	} else {
		cache = store.NewNoCache()
		noMailFiles = true
	}
	users := h.Users
	published := h.Published
	if users == nil || published == nil {
		pu := personUsers{personclient.New(personclient.SocketPath(bbsHome))}
		if users == nil {
			users = pu
		}
		if published == nil {
			published = pu.Published
		}
	}

	st, err := store.Open(store.Options{
		Dir:         store.DBPath(*dataDir),
		CacheMB:     *cacheMB,
		Cache:       cache,
		NoMailFiles: noMailFiles,
		ImportOnUse: *importOnUse,
		Logf:        log.Printf,
		Codec:       h.Codec,
		Published:   published,
	})
	if err != nil {
		log.Fatalf("[mailbox.svc] Open the database: %v", err)
	}
	defer st.Close()

	var files *filecache.Cache
	if size, err := filecache.ParseSize(*fileCacheSize); err != nil {
		log.Fatalf("[mailbox.svc] -file-cache-size: %v", err)
	} else if size > 0 {
		if files, err = filecache.Open(*fileCacheDir, size); err != nil {
			log.Printf("[mailbox.svc] No file cache: %v", err)
		} else {
			n, total := files.Stats()
			log.Printf("[mailbox.svc] File cache %s: %d files, %d of %d bytes", files.Dir, n, total, files.Max)
		}
	}
	srv, err := daemon.NewServer(daemon.Config{
		Socket:   *socket,
		DataDir:  *dataDir,
		Store:    st,
		Verbose:  *verbose,
		StatsLog: filepath.Join(bbsHome, "log", "mailbox.stats.jsonl"),
		Files:    files,
	}, users)
	if err != nil {
		log.Fatalf("[mailbox.svc] %v", err)
	}
	if err := srv.Start(); err != nil {
		st.Close()
		log.Fatalf("[mailbox.svc] Stopped: %v", err)
	}
	log.Printf("[mailbox.svc] Terminated.")
}
