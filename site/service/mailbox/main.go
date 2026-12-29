// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// mailbox.svc keeps the mailboxes of people (CONFIG_MAILBOX) in
// $BBSHOME/db/mailbox.db/, with home/<c>/<id>/.DIR and its M.* files as the
// cache. See README.md for the protocol.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"bof-site/cbbs"
	"bof-site/fhdr"
	"bof-site/service/mailbox/homes"
	"bof-site/siteconst"
	"bof/lib/filecache"
	"bof/lib/svcmain"
	"bof/lib/svcrpc"
	"bof/service/mailbox/config"
	"bof/service/mailbox/daemon"
	"bof/service/mailbox/store"
	"bof/siteapi"
)

// bbsUsers is daemon.Users on libcmbbs.
type bbsUsers struct{}

func (bbsUsers) LoadMailUser(userid string) (int, string, bool) {
	return cbbs.LoadMailUser(userid)
}

// bbsCache is store.Cache on libcmbbs (paths relative to BBSHOME).
type bbsCache struct{ codec siteapi.Codec }

func (bbsCache) Stamp(box string) (file, path string, err error) {
	path, fh, err := cbbs.StampHomeMail(box)
	h := fhdr.Header(fh)
	return h.Filename(), path, err
}

func (bbsCache) Path(box, filename string) string { return cbbs.HomeFile(box, filename) }

func (c bbsCache) StatDir(box string) (mtime, size int64, ok bool) {
	return store.StatFile(c.Path(box, ".DIR"))
}

func (c bbsCache) Append(box string, r *store.Record) error {
	fh := cbbs.FileHeader(homes.Header(r, c.codec))
	return cbbs.AppendHomeDir(box, &fh)
}

func (c bbsCache) Replace(box string, r *store.Record) error {
	fh := cbbs.FileHeader(homes.Header(r, c.codec))
	return cbbs.ReplaceHomeDir(box, &fh)
}

func (bbsCache) Remove(box string, filenames []string) error {
	return cbbs.RemoveHomeDir(box, filenames)
}

func (c bbsCache) ReadDir(box string) ([]store.Record, error) {
	fhs, err := cbbs.ReadHomeDir(box)
	rs := make([]store.Record, len(fhs))
	for i := range fhs {
		h := fhdr.Header(fhs[i])
		rs[i] = homes.Record(&h, c.codec)
	}
	return rs, err
}

func (c bbsCache) WriteDir(box string, rs []store.Record) error {
	fhs := make([]cbbs.FileHeader, len(rs))
	for i := range rs {
		fhs[i] = cbbs.FileHeader(homes.Header(&rs[i], c.codec))
	}
	return cbbs.WriteHomeDir(box, fhs)
}

func (bbsCache) RecordSize() int { return fhdr.Size }

func (bbsCache) Alert(box string) { cbbs.AlertNewMail(box) }

// confArg finds -conf in args.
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

func main() {
	siteapi.SiteLimits = siteconst.Limits()
	bbsHome := cbbs.BBSHome()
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
		"Write the mail files in the homes (false: only .DIR, once mbbsd reads the file cache)")
	// The flags of the config file first, so the command line overrides them.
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
	if err := cbbs.CheckFileheader(); err != nil {
		fmt.Fprintf(os.Stderr, "[mailbox.svc] %v\n", err)
		os.Exit(1)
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
			// The daemon has no stderr: crash reports go to the log too.
			if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
				log.Printf("[mailbox.svc] Warning: SetCrashOutput: %v", err)
			}
		}
	}
	log.Printf("[mailbox.svc] Starting... BBSHOME: %s", bbsHome)

	// libcmbbs works with paths relative to BBSHOME.
	if err := os.Chdir(bbsHome); err != nil {
		log.Fatalf("[mailbox.svc] chdir %s: %v", bbsHome, err)
	}
	if _, err := cbbs.AttachSHM(); err != nil {
		log.Fatalf("[mailbox.svc] %v", err)
	}
	if err := os.MkdirAll(*dataDir, 0755); err != nil {
		log.Fatalf("[mailbox.svc] %v", err)
	}
	codec := fhdr.Codec{StorageUTF8: !cbbs.StorageIsBig5(), MBUTF8: !cbbs.MBIsBig5()}
	st, err := store.Open(store.Options{
		Dir:         store.DBPath(*dataDir),
		CacheMB:     *cacheMB,
		Cache:       bbsCache{codec},
		NoMailFiles: !*mailFiles,
		ImportOnUse: *importOnUse,
		Logf:        log.Printf,
		Codec:       codec,
		Published: func(box string) (uint32, error) {
			if pub, ok := cbbs.UserPublished(box); ok {
				return pub, nil
			}
			return 0, &store.Error{Code: store.ErrNoMailbox.Code, Detail: box}
		},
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
		Socket:  *socket,
		DataDir: *dataDir,
		Store:   st,
		Verbose: *verbose,
		// Archived by rotatelog (sample/etc/rotatelog.conf).
		StatsLog: filepath.Join(bbsHome, "log", "mailbox.stats.jsonl"),
		Files:    files,
	}, bbsUsers{})
	if err != nil {
		log.Fatalf("[mailbox.svc] %v", err)
	}
	if err := srv.Start(); err != nil {
		st.Close()
		log.Fatalf("[mailbox.svc] Stopped: %v", err)
	}
	log.Printf("[mailbox.svc] Terminated.")
}
