// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package app runs nest.svc with explicit site hooks.
package app

import (
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"bof/lib/svcmain"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/nest/config"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/storage"
	notifyclient "bof/service/notify/client"
	notifyconfig "bof/service/notify/config"
	personclient "bof/service/person/client"
	personproto "bof/service/person/protocol"
	"bof/siteapi"
)

// LegacySite bundles BBS-specific integrations for nest.svc (legacy files,
// encoding, SHM/legacyslots resolution, and board sync). Nil runs standalone.
type LegacySite interface {
	CheckHost() error
	Codec(filterEncoding string) siteapi.Codec
	BoardFiles(bbsHome string) storage.SiteFiles
	LegacyFiles(bbsHome, filterEncoding string) daemon.LegacyFiles
	PreparePersons(bbsHome string) (LegacyPersons, error)
}

// LegacyPersons wires site person resolution into an open Storage and server.
type LegacyPersons interface {
	Bind(st storage.Storage, personSock string) (model.UserResolver, func(userid string) (uint32, bool), error)
}

// Hooks connect nest.svc to the host site.
type Hooks struct {
	Limits   siteapi.Limits     // required
	Legacy   siteapi.LegacyText // required
	SiteName string             // required (model.SetSite name)
	Hostname string             // required (model.SetSite host)
	Codec    siteapi.Codec      // required when Site == nil
	Site     LegacySite         // optional; nil runs standalone with person.svc lookups
}

func raiseFDLimit() {
	var rlim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &rlim); err != nil {
		log.Printf("[nest.svc] warning: failed to query RLIMIT_NOFILE: %v", err)
		return
	}
	target := uint64(65536)
	if rlim.Max > 0 && rlim.Max < target {
		target = rlim.Max
	}
	if rlim.Cur < target {
		oldCur := rlim.Cur
		rlim.Cur = target
		if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &rlim); err != nil {
			rlim.Cur = rlim.Max
			_ = unix.Setrlimit(unix.RLIMIT_NOFILE, &rlim)
		}
		_ = unix.Getrlimit(unix.RLIMIT_NOFILE, &rlim)
		log.Printf("[nest.svc] Adjusted RLIMIT_NOFILE from %d to %d (max: %d)", oldCur, rlim.Cur, rlim.Max)
	}
	if rlim.Cur < 4096 {
		log.Printf("[nest.svc] WARNING: RLIMIT_NOFILE is low (%d). Pebble may exhaust file descriptors during heavy loads. Run 'ulimit -n 65536' before launching nest.svc.", rlim.Cur)
	}
}

// Main runs nest.svc.
func Main(defaultHome string, h Hooks) {
	if h.Limits.ActorNameMaxLength <= 0 || h.Legacy == nil || h.SiteName == "" || h.Hostname == "" || (h.Site == nil && h.Codec == nil) {
		fmt.Fprintln(os.Stderr, "[nest.svc] site limits, legacy text, site name, hostname, and codec must be set")
		os.Exit(1)
	}
	siteapi.SiteLimits, siteapi.Legacy = h.Limits, h.Legacy

	flagConfig := flag.String("config", "", "Path to nest.svc.conf (default: $BBSHOME/etc/nest.svc.conf)")
	flag.StringVar(flagConfig, "c", "", "Path to nest.svc.conf (alias for -config)")
	flagBBSHome := flag.String("bbshome", "", "Path to BBSHOME (default detected or /home/bbs)")
	flagDataDir := flag.String("datadir", "", "Path to store Pebble and SQLite databases (default $BBSHOME/db/nest.db)")
	flagCacheDir := flag.String("cachedir", "", "Path to store materialized Cache files (default $BBSHOME/cache)")
	flagUnixSocket := flag.String("socket", "", "Path for modern UNIX domain socket IPC (default $BBSHOME/run/nest.svc.sock)")
	flagLogPath := flag.String("log", "", "Path to log file (default: $BBSHOME/log/nest.svc.log)")
	flagDebugMode := flag.Bool("D", false, "Enable debug mode (log directly to stdout, foreground)")
	flag.BoolVar(flagDebugMode, "debug", false, "Enable debug mode (alias for -D)")
	flagDaemonize := flag.Bool("d", true, "Daemonize mode (fork and exit 0 after setup ok)")
	flagCacheSizeMB := flag.Int("cache-mb", 256, "Total Pebble Block Cache limit in MB")
	flagFlushSeconds := flag.Int("flush-seconds", 2, "Interval in seconds to batch flush scores/counts to SQLite")
	flagMinReplyRunes := flag.Int("min-reply-runes", 20, "Minimum net new characters for a reply post before auto-demoting to comment (0 to disable)")
	flagFilterEncoding := flag.String("filter-encoding", "big5", "Encoding for legacy import/export and materialized cache files (big5 or utf-8)")
	flagMaxOpenFiles := flag.Int("max-files", 0, "Max open files per Pebble DB (0 for auto)")
	flagWorkers := flag.Int("workers", 0, "Default worker threads for board import (0 to use config or default 8)")
	flagRebuild := flag.Bool("rebuild", false, "Disaster recovery: rebuild SQLite from Pebble and exit")
	flagRecount := flag.Bool("recount", false, "Count the comments and votes of every post again, correct the counters and exit (slow; after -rebuild if both)")
	flagVerify := flag.Bool("verify", false, "Verify backup dirs given as arguments (read-only) and exit; non-zero exit on errors")
	flagQuick := flag.Bool("quick", false, "With -verify: check DB integrity and the newest posts only (fast after a crash)")
	flag.Parse()

	if h.Site != nil {
		if err := h.Site.CheckHost(); err != nil {
			fmt.Fprintf(os.Stderr, "[nest.svc] %v\n", err)
			os.Exit(1)
		}
	}
	model.SetSite(h.SiteName, h.Hostname)
	if *flagVerify {
		os.Exit(runVerify(flag.Args(), *flagQuick))
	}
	raiseFDLimit()

	bbshome := cmp.Or(*flagBBSHome, os.Getenv("BBSHOME"), defaultHome, "/home/bbs")
	confPath := config.FindConfigFile(*flagConfig, bbshome)
	var svcConf *config.ServiceConfig
	if confPath != "" {
		loaded, err := config.LoadConfigFile(confPath, bbshome)
		if err != nil {
			log.Printf("[nest.svc] Warning: failed to load config %s: %v", confPath, err)
			svcConf = config.DefaultConfig(bbshome)
		} else {
			svcConf = loaded
			log.Printf("[nest.svc] Loaded configuration from %s (%d engines, %d pinned boards)",
				confPath, len(svcConf.Engines), len(svcConf.Pins))
		}
	} else {
		svcConf = config.DefaultConfig(bbshome)
	}

	if *flagDataDir != "" && len(svcConf.Engines) <= 1 {
		svcConf.Engines[0].DataDir = *flagDataDir
	}
	if *flagCacheDir != "" && len(svcConf.Engines) <= 1 {
		svcConf.Engines[0].CacheDir = *flagCacheDir
	}
	if *flagUnixSocket != "" {
		svcConf.UnixSocket = *flagUnixSocket
	}
	if *flagLogPath != "" {
		svcConf.LogPath = *flagLogPath
	}
	if *flagCacheSizeMB != 256 {
		svcConf.CacheSizeMB = *flagCacheSizeMB
	}
	if *flagFlushSeconds != 2 {
		svcConf.FlushSeconds = *flagFlushSeconds
	}
	if *flagMinReplyRunes != 20 {
		svcConf.MinReplyRunes = *flagMinReplyRunes
	}
	if *flagFilterEncoding != "big5" {
		svcConf.FilterEncoding = *flagFilterEncoding
	}
	svcConf.FilterEncoding = cmp.Or(svcConf.FilterEncoding, "big5")
	if *flagMaxOpenFiles > 0 {
		svcConf.MaxOpenFiles = *flagMaxOpenFiles
	}
	if *flagWorkers > 0 {
		svcConf.ImportWorkers = *flagWorkers
	}

	sockPath := svcConf.UnixSocket
	logPath := svcConf.LogPath

	if *flagDebugMode || *flagRebuild || *flagRecount {
		*flagDaemonize = false
	}

	if *flagDaemonize {
		if svcrpc.IsSocketOccupied(sockPath) {
			fmt.Fprintf(os.Stderr, "[nest.svc] Error: UNIX domain socket %s is already occupied by another instance\n", sockPath)
			os.Exit(1)
		}
		if err := svcmain.ForkDaemon(svcmain.ForkOptions{LogPath: logPath}); err != nil {
			fmt.Fprintf(os.Stderr, "[nest.svc] Failed to daemonize: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("[nest.svc] Starting PTT BBS Post Service in background...\n")
		os.Exit(0)
	}

	if *flagDebugMode {
		log.SetOutput(os.Stdout)
		log.Printf("[nest.svc] Debug mode enabled (-D/-debug): logging directly to stdout")
	} else {
		if logFile, err := svcmain.OpenLog(logPath); err == nil {
			_ = unix.Dup2(int(logFile.Fd()), 1)
			_ = unix.Dup2(int(logFile.Fd()), 2)
		} else {
			log.Printf("[nest.svc] Warning: failed to open log file %s: %v", logPath, err)
		}
	}

	log.Printf("[nest.svc] Initializing Reddit-aligned post & comment service...")
	log.Printf("[nest.svc] BBSHOME: %s, Engines: %d, Socket: %s, Log: %s, FilterEncoding: %s",
		svcConf.BBSHome, len(svcConf.Engines), sockPath, logPath, svcConf.FilterEncoding)

	codec := h.Codec
	var boardFiles storage.SiteFiles
	var legacyFiles daemon.LegacyFiles = daemon.NoLegacyFiles{}
	if h.Site != nil {
		codec = h.Site.Codec(svcConf.FilterEncoding)
		boardFiles = h.Site.BoardFiles(svcConf.BBSHome)
		legacyFiles = h.Site.LegacyFiles(svcConf.BBSHome, svcConf.FilterEncoding)
	}
	for i, eng := range svcConf.Engines {
		log.Printf("[nest.svc]   Engine[%d]: DataDir=%s, CacheDir=%s", i, eng.DataDir, eng.CacheDir)
	}
	if len(svcConf.Engines) > 0 {
		log.Printf("[nest.svc]   Communities: %s", filepath.Join(svcConf.Engines[0].DataDir, storage.CommunitiesDBName))
	}

	var legacyPersons LegacyPersons
	if h.Site != nil {
		var err error
		legacyPersons, err = h.Site.PreparePersons(svcConf.BBSHome)
		if err != nil {
			log.Fatalf("[nest.svc] %v", err)
		}
	}
	st, err := storage.OpenStorage(svcConf, codec, boardFiles)
	if err != nil {
		log.Fatalf("[nest.svc] Failed to open storage: %v", err)
	}
	defer st.Close()

	if *flagRebuild {
		log.Printf("[nest.svc] Starting disaster recovery rebuild of SQLite from Pebble...")
		topics, posts, err := st.RebuildSQLiteFromPebble()
		if err != nil {
			log.Fatalf("[nest.svc] Rebuild failed: %v", err)
		}
		log.Printf("[nest.svc] Successfully rebuilt SQLite metadata! Topics: %d, Posts: %d", topics, posts)
	}
	if *flagRecount {
		log.Printf("[nest.svc] Recounting the comments and votes of every post...")
		fixed, err := st.RecountPosts()
		if err != nil {
			log.Fatalf("[nest.svc] Recount failed: %v", err)
		}
		log.Printf("[nest.svc] Recount corrected %d posts", fixed)
	}
	if *flagRebuild || *flagRecount {
		return
	}

	var users model.UserResolver
	var lookupPerson func(userid string) (uint32, bool)
	if legacyPersons != nil {
		users, lookupPerson, err = legacyPersons.Bind(st, svcConf.PersonSvc)
		if err != nil {
			log.Fatalf("[nest.svc] %v", err)
		}
	} else {
		pc := personclient.New(cmp.Or(svcConf.PersonSvc, personclient.SocketPath(svcConf.BBSHome)))
		st.Communities().SetPersonLookup(func(user model.PersonID) (string, string, bool) {
			id, ok := user.Person()
			if !ok {
				return "", "", false
			}
			p, err := pc.Person(int64(id))
			if err != nil {
				return "", "", false
			}
			return p.Name, "", true
		})
		if err := st.Communities().SetPersonIDs(standalonePersonIDs{pc}); err != nil {
			log.Fatalf("[nest.svc] person IDs from person.svc: %v", err)
		}
		lookupPerson = func(userid string) (uint32, bool) {
			id, err := pc.ByName(userid)
			return uint32(id), err == nil && id > 0
		}
	}

	var personHadName func(uint32, string) (bool, error)
	if personSock := cmp.Or(svcConf.PersonSvc, personclient.SocketPath(svcConf.BBSHome)); personSock != "" {
		pc := personclient.New(personSock)
		personHadName = func(id uint32, name string) (bool, error) {
			if users != nil {
				if cur, ok := users.LookupPersonName(id); ok && strings.EqualFold(cur, name) {
					return true, nil
				}
			}
			if p, err := pc.Person(int64(id)); err == nil && strings.EqualFold(p.Name, name) {
				return true, nil
			}
			m, err := pc.Call(personproto.CmdNameHistory, svcmsg.Fields("name", name))
			if err != nil {
				return false, err
			}
			var uses []struct {
				ID uint32 `json:"person_id"`
			}
			if raw := m.Text("history"); raw != "" {
				if err := json.Unmarshal([]byte(raw), &uses); err != nil {
					return false, err
				}
			}
			for _, u := range uses {
				if u.ID == id {
					return true, nil
				}
			}
			return false, nil
		}
	}

	srv := daemon.NewServer(daemon.ServerConfig{
		BBSHome:           svcConf.BBSHome,
		UnixSocket:        sockPath,
		Codec:             codec,
		ImportWorkers:     svcConf.ImportWorkers,
		Users:             users,
		SyncBoardsAtStart: h.Site != nil,
		Crosspost: storage.CrosspostLimits{
			Window:       int64(svcConf.CrosspostWindowSec),
			PersonMax:    svcConf.CrosspostPersonMax,
			PostMax:      svcConf.CrosspostPostMax,
			ExemptBoards: svcConf.CrosspostExemptBoards,
		},
		Legacy:        legacyFiles,
		NotifyClient:  notifyclient.New(notifyconfig.SocketPath(svcConf.BBSHome)),
		LookupPerson:  lookupPerson,
		PersonHadName: personHadName,
	}, st)

	if err := srv.Start(); err != nil {
		log.Fatalf("[nest.svc] Failed to start server: %v", err)
	}

	sig := svcmain.WaitSignal()
	log.Printf("[nest.svc] Received signal %v, shutting down gracefully...", sig)
	srv.Stop()
	log.Printf("[nest.svc] Service stopped cleanly.")
}

type standalonePersonIDs struct{ c *personclient.Client }

func (p standalonePersonIDs) Account(user model.PersonID, name string) (int64, error) {
	if id, ok := user.Person(); ok {
		return int64(id), nil
	}
	if name == "" {
		return 0, personclient.ErrNotFound
	}
	if id, err := p.c.ByName(name); err == nil && id > 0 {
		return id, nil
	}
	return p.c.Legacy(name)
}

func (p standalonePersonIDs) Anonymous(nickname string) (int64, error) { return p.c.Anonymous(nickname) }
func (p standalonePersonIDs) Legacy(name string) (int64, error)        { return p.c.Legacy(name) }

func printVerifyProgress(dir, msg string) {
	fmt.Fprintf(os.Stderr, "%s %s: %s\n", time.Now().Format("15:04:05"), dir, msg)
}

func runVerify(args []string, quick bool) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: nest.svc -verify [-quick] <backup_dir>...")
		return 2
	}
	dirs, err := storage.ExpandVerifyDirs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	communities := storage.FindCommunitiesDB(dirs)
	storage.VerifyProgress = printVerifyProgress
	rc := 0
	for _, dir := range dirs {
		var r *storage.VerifyReport
		if quick {
			r = storage.VerifyDataDirQuick(dir, communities, storage.DefaultQuickVerifyTail)
		} else {
			r = storage.VerifyDataDir(dir, communities)
		}
		r.Print(os.Stdout)
		if !r.OK() {
			rc = 1
		}
	}
	if !quick && len(dirs) > 1 && rc == 0 {
		r := storage.VerifyShards(dirs, communities)
		r.Print(os.Stdout)
		if !r.OK() {
			rc = 1
		}
	}
	return rc
}
