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
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"

	"bof-site/cbbs"
	"bof/lib/filecache"
	"bof/service/mailbox/config"
	"bof/service/mailbox/daemon"
	"bof/service/mailbox/store"
)

// bbsUsers is daemon.Users on libcmbbs.
type bbsUsers struct{}

func (bbsUsers) LoadMailUser(userid string) (int, string, bool) {
	return bbs.LoadMailUser(userid)
}

// bbsCache is store.Cache on libcmbbs (paths relative to BBSHOME).
type bbsCache struct{}

func (bbsCache) Stamp(box string, h *store.Header) (string, error) {
	path, fh, err := bbs.StampHomeMail(box)
	*h = store.Header(fh)
	return path, err
}

func (bbsCache) Path(box, filename string) string { return bbs.HomeFile(box, filename) }

func (bbsCache) Append(box string, h *store.Header) error {
	fh := bbs.FileHeader(*h)
	return bbs.AppendHomeDir(box, &fh)
}

func (bbsCache) Replace(box string, h *store.Header) error {
	fh := bbs.FileHeader(*h)
	return bbs.ReplaceHomeDir(box, &fh)
}

func (bbsCache) Remove(box string, filenames []string) error {
	return bbs.RemoveHomeDir(box, filenames)
}

func (bbsCache) ReadDir(box string) ([]store.Header, error) {
	fhs, err := bbs.ReadHomeDir(box)
	hs := make([]store.Header, len(fhs))
	for i := range fhs {
		hs[i] = store.Header(fhs[i])
	}
	return hs, err
}

func (bbsCache) WriteDir(box string, hs []store.Header) error {
	fhs := make([]bbs.FileHeader, len(hs))
	for i := range hs {
		fhs[i] = bbs.FileHeader(hs[i])
	}
	return bbs.WriteHomeDir(box, fhs)
}

func (bbsCache) Alert(box string) { bbs.AlertNewMail(box) }

func forkDaemon() error {
	execPath, err := os.Executable()
	if err != nil {
		execPath = os.Args[0]
	}
	var args []string
	for _, arg := range os.Args[1:] {
		if arg == "-d" || strings.HasPrefix(arg, "-d=") || arg == "--d" || strings.HasPrefix(arg, "--d=") {
			continue
		}
		args = append(args, arg)
	}
	args = append(args, "-d=false")
	cmd := exec.Command(execPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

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
	bbsHome := bbs.BBSHome()
	confPath := flag.String("conf", config.Path(bbsHome), "Config file (its flags, then [backup] for mailbox.ctl)")
	socket := flag.String("socket", daemon.SocketPath(bbsHome), "UNIX socket")
	dataDir := flag.String("datadir", store.DefaultDir(bbsHome), "Directory of the database")
	cacheMB := flag.Int("cache-mb", 256, "Pebble block cache, in MB")
	logPath := flag.String("log", filepath.Join(bbsHome, "log", "mailbox.svc.log"), "Path to log file")
	debugMode := flag.Bool("D", false, "Debug mode (log to stdout, do not daemonize)")
	daemonize := flag.Bool("d", true, "Daemonize mode (fork and exit 0 after setup ok)")
	verbose := flag.Bool("v", false, "Verbose")
	fileCacheDir := flag.String("file-cache-dir", filepath.Join(bbsHome, "cache", "mail"),
		"Files of GET_PRIVATE_MESSAGE_CACHED")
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
	if err := bbs.CheckFileheader(); err != nil {
		fmt.Fprintf(os.Stderr, "[mailbox.svc] %v\n", err)
		os.Exit(1)
	}

	if *debugMode {
		*daemonize = false
	}
	if *daemonize {
		if daemon.IsSocketOccupied(*socket) {
			fmt.Fprintf(os.Stderr, "[mailbox.svc] Error: another instance is running\n")
			os.Exit(1)
		}
		if err := forkDaemon(); err != nil {
			fmt.Fprintf(os.Stderr, "[mailbox.svc] Failed to daemonize: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("[mailbox.svc] Starting in background...\n")
		os.Exit(0)
	}

	if !*debugMode {
		if err := os.MkdirAll(filepath.Dir(*logPath), 0755); err == nil {
			if f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
				log.SetOutput(f)
				// The daemon has no stderr: crash reports go to the log too.
				if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
					log.Printf("[mailbox.svc] Warning: SetCrashOutput: %v", err)
				}
			}
		}
	}
	log.Printf("[mailbox.svc] Starting... BBSHOME: %s", bbsHome)

	// libcmbbs works with paths relative to BBSHOME.
	if err := os.Chdir(bbsHome); err != nil {
		log.Fatalf("[mailbox.svc] chdir %s: %v", bbsHome, err)
	}
	if _, err := bbs.AttachSHM(); err != nil {
		log.Fatalf("[mailbox.svc] %v", err)
	}
	if err := os.MkdirAll(*dataDir, 0755); err != nil {
		log.Fatalf("[mailbox.svc] %v", err)
	}
	st, err := store.Open(store.Options{
		Dir:         store.DBPath(*dataDir),
		CacheMB:     *cacheMB,
		Cache:       bbsCache{},
		NoMailFiles: !*mailFiles,
		ImportOnUse: *importOnUse,
		Logf:        log.Printf,
		Codec:       store.Codec{StorageUTF8: !bbs.StorageIsBig5(), MBUTF8: !bbs.MBIsBig5()},
		Published: func(box string) (uint32, error) {
			if pub, ok := bbs.UserPublished(box); ok {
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
