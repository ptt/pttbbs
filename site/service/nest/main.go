// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"bof-site/cbbs"
	"bof-site/fhdr"
	"bof-site/service/nest/importer"
	"bof-site/service/person/legacyslots"
	"bof-site/siteconst"
	"bof/lib/svcmain"
	"bof/lib/svcrpc"
	"bof/service/nest/config"
	"bof/service/nest/daemon"
	"bof/service/nest/model"
	"bof/service/nest/storage"
	notifyclient "bof/service/notify/client"
	notifyconfig "bof/service/notify/config"
	personclient "bof/service/person/client"
	"bof/siteapi"
)

var (
	flagConfig         = flag.String("config", "", "Path to nest.svc.conf (default: $BBSHOME/etc/nest.svc.conf)")
	flagBBSHome        = flag.String("bbshome", "", "Path to BBSHOME (default detected or /home/bbs)")
	flagDataDir        = flag.String("datadir", "", "Path to store Pebble and SQLite databases (default $BBSHOME/db/nest.db)")
	flagCacheDir       = flag.String("cachedir", "", "Path to store materialized Cache files (default $BBSHOME/cache)")
	flagUnixSocket     = flag.String("socket", "", "Path for modern UNIX domain socket IPC (default $BBSHOME/run/nest.svc.sock)")
	flagLogPath        = flag.String("log", "", "Path to log file (default: $BBSHOME/log/nest.svc.log)")
	flagDebugMode      = flag.Bool("D", false, "Enable debug mode (log directly to stdout, foreground)")
	flagDaemonize      = flag.Bool("d", true, "Daemonize mode (fork and exit 0 after setup ok)")
	flagCacheSizeMB    = flag.Int("cache-mb", 256, "Total Pebble Block Cache limit in MB")
	flagFlushSeconds   = flag.Int("flush-seconds", 2, "Interval in seconds to batch flush scores/counts to SQLite")
	flagMinReplyRunes  = flag.Int("min-reply-runes", 20, "Minimum net new characters for a reply post before auto-demoting to comment (0 to disable)")
	flagFilterEncoding = flag.String("filter-encoding", "big5", "Encoding for legacy import/export and materialized cache files (big5 or utf-8)")
	flagMaxOpenFiles   = flag.Int("max-files", 0, "Max open files per Pebble DB (0 for auto)")
	flagWorkers        = flag.Int("workers", 0, "Default worker threads for board import (0 to use config or default 8)")
	flagRebuild        = flag.Bool("rebuild", false, "Disaster recovery: rebuild SQLite from Pebble and exit")
	flagRecount        = flag.Bool("recount", false, "Count the comments and votes of every post again, correct the counters and exit (slow; after -rebuild if both)")
	flagVerify         = flag.Bool("verify", false, "Verify backup dirs given as arguments (read-only) and exit; non-zero exit on errors")
	flagQuick          = flag.Bool("quick", false, "With -verify: check DB integrity and the newest posts only (fast after a crash)")
)

func init() {
	flag.BoolVar(flagDebugMode, "debug", false, "Enable debug mode (alias for -D)")
	flag.StringVar(flagConfig, "c", "", "Path to nest.svc.conf (alias for -config)")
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

func main() {
	siteapi.SiteLimits, siteapi.Legacy = siteconst.Limits(), fhdr.NewLegacy()
	flag.Parse()
	if err := cbbs.CheckFileheader(); err != nil {
		fmt.Fprintf(os.Stderr, "[nest.svc] %v\n", err)
		os.Exit(1)
	}
	model.SetSite(fhdr.Codec{MBUTF8: !cbbs.MBIsBig5()}.ImportText(cbbs.BBSName()), cbbs.MyHostname())
	if *flagVerify {
		os.Exit(runVerify(flag.Args(), *flagQuick))
	}
	raiseFDLimit()

	bbshome := *flagBBSHome
	if bbshome == "" {
		bbshome = cbbs.BBSHome()
		if bbshome == "" {
			bbshome = "/home/bbs"
		}
	}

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

	// CLI flags override config file values if explicitly specified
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
	// One encoding for files and fileheader_t.
	isBig5 := importer.IsBig5(svcConf.FilterEncoding)
	codec := importer.Codec(isBig5)
	if isBig5 != cbbs.StorageIsBig5() || isBig5 != cbbs.MBIsBig5() {
		log.Printf("[nest.svc] Warning: filter_encoding %q does not match the BBS (STORAGE_IS_BIG5 %v, MB_IS_BIG5 %v)",
			svcConf.FilterEncoding, cbbs.StorageIsBig5(), cbbs.MBIsBig5())
	}
	for i, eng := range svcConf.Engines {
		log.Printf("[nest.svc]   Engine[%d]: DataDir=%s, CacheDir=%s", i, eng.DataDir, eng.CacheDir)
	}
	if len(svcConf.Engines) > 0 {
		log.Printf("[nest.svc]   Communities: %s", filepath.Join(svcConf.Engines[0].DataDir, storage.CommunitiesDBName))
	}

	// Records written before person IDs name accounts (user_t): reading
	// gives person IDs (by the table of legacy slots person.svc wrote)
	// until ConvertPersons has rewritten them all.
	slots, err := legacyslots.LoadIfAny(legacyslots.Path(svcConf.BBSHome))
	if err != nil {
		log.Fatalf("[nest.svc] %v", err)
	}
	if slots != nil {
		model.SetPersonForms(newPersonForms(slots))
	}
	st, err := storage.OpenStorage(svcConf, codec, importer.BoardFiles(svcConf.BBSHome))
	if err != nil {
		log.Fatalf("[nest.svc] Failed to open storage: %v", err)
	}
	defer st.Close()
	if done, err := st.Communities().PersonsConverted(); err != nil {
		log.Fatalf("[nest.svc] persons converted: %v", err)
	} else if done {
		model.SetPersonForms(nil)
		slots = nil
	} else if slots != nil {
		log.Printf("[nest.svc] records with old persons are read as person IDs (nest.ctl convert-persons)")
	}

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

	// Resolves the person IDs of the users in legacy articles; without SHM they are
	// imported as unknown.
	var users model.UserResolver
	if shm, err := cbbs.AttachSHM(); err == nil {
		resolver := cbbs.NewUserResolver(shm)
		resolver.Slots = slots
		users = resolver
		// Persons shown by the Lemmy API get their BBS userid and nickname.
		st.Communities().SetPersonLookup(func(user model.PersonID) (string, string, bool) {
			if id, ok := user.Person(); ok {
				p, ok := cbbs.LookupPersonID(id)
				return p.UserID, "", ok
			}
			id, ok := resolver.PersonOfAccount(user.Usernum(), user.Firstlogin())
			if !ok {
				return "", "", false
			}
			return resolver.LookupAccount(id)
		})
	} else {
		log.Printf("[nest.svc] Warning: %v; person IDs of legacy authors will not be resolved", err)
	}
	if svcConf.PersonSvc != "" {
		if err := st.Communities().SetPersonIDs(personIDs{personclient.New(svcConf.PersonSvc), slots}); err != nil {
			log.Fatalf("[nest.svc] person IDs from person.svc: %v", err)
		}
		log.Printf("[nest.svc] person IDs from person.svc (%s)", svcConf.PersonSvc)
	} else if err := st.Communities().SetPersonIDs(nil); err != nil {
		log.Fatalf("[nest.svc] person IDs: %v", err)
	}

	srv := daemon.NewServer(daemon.ServerConfig{
		BBSHome:       svcConf.BBSHome,
		UnixSocket:    sockPath,
		Codec:         codec,
		ImportWorkers: svcConf.ImportWorkers,
		Users:         users,
		// The communities follow .BRD: what changed while nest.svc was down.
		SyncBoardsAtStart: true,
		Crosspost: storage.CrosspostLimits{
			Window:       int64(svcConf.CrosspostWindowSec),
			PersonMax:    svcConf.CrosspostPersonMax,
			PostMax:      svcConf.CrosspostPostMax,
			ExemptBoards: svcConf.CrosspostExemptBoards,
		},
		Legacy:       &importer.Files{BBSHome: svcConf.BBSHome, IsBig5: isBig5, AllPost: cbbs.AllPostBoard()},
		NotifyClient: notifyclient.New(notifyconfig.SocketPath(svcConf.BBSHome)),
		LookupPerson: func(userid string) (uint32, bool) {
			p, ok := cbbs.LookupPerson(userid)
			return p.ID, ok
		},
	}, st)

	if err := srv.Start(); err != nil {
		log.Fatalf("[nest.svc] Failed to start server: %v", err)
	}

	sig := svcmain.WaitSignal()

	log.Printf("[nest.svc] Received signal %v, shutting down gracefully...", sig)
	srv.Stop()
	log.Printf("[nest.svc] Service stopped cleanly.")
}

// printVerifyProgress shows the progress of a verification on stderr, apart
// from the report on stdout.
func printVerifyProgress(dir, msg string) {
	fmt.Fprintf(os.Stderr, "%s %s: %s\n", time.Now().Format("15:04:05"), dir, msg)
}

// runVerify implements `nest.svc -verify [-quick] <dir>...`. Each dir is an
// engine data dir (posts.pebble, ..., meta.sqlite3) or a dir with shard-<N> subdirs.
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

// personIDs gives the person IDs of person.svc to the community registry;
// an account of an old form by the table of legacy slots, else as the
// userid of an account that cannot be told any more.
type personIDs struct {
	c     *personclient.Client
	slots *legacyslots.Table
}

func (p personIDs) Account(user model.PersonID, name string) (int64, error) {
	if id, ok := user.Person(); ok {
		return int64(id), nil
	}
	if id, ok := p.slots.Person(user.Usernum(), user.Firstlogin()); ok && user.Firstlogin() != 0 {
		return int64(id), nil
	}
	if name == "" {
		return 0, personclient.ErrNotFound
	}
	return p.c.Legacy(name)
}

func (p personIDs) Anonymous(nickname string) (int64, error) { return p.c.Anonymous(nickname) }

func (p personIDs) Legacy(name string) (int64, error) { return p.c.Legacy(name) }
