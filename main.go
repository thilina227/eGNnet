package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

func main() {
	var (
		addr      = flag.String("addr", "127.0.0.1:8777", "listen address")
		dbPath    = flag.String("db", "", "path to SQLite database file (default: alongside the executable)")
		noOpen    = flag.Bool("no-open", false, "server only: do not open an app window or browser")
		browser   = flag.Bool("browser", false, "open in the default web browser instead of the app window (Windows)")
		devtools  = flag.Bool("devtools", false, "enable the right-click menu and developer tools in the app window (Windows)")
		restarted = flag.Bool(restartFlag, false, "internal: started by eGNnet itself after installing an update")
	)
	flag.Parse()

	dataDir := appDataDir()
	_ = os.MkdirAll(dataDir, 0o755)
	if *dbPath == "" {
		*dbPath = filepath.Join(dataDir, "eGNnet.db")
	}
	url := "http://" + *addr + "/"

	// Claim the port first: if another copy of eGNnet already owns it, bring
	// that copy forward instead of starting a second server on the same data.
	ln, err := net.Listen("tcp", *addr)
	if err != nil && *restarted {
		// Started by the previous copy after an update: it is still shutting
		// down, so wait for it to free the port.
		ln, err = listenWhenFree(*addr, 30*time.Second)
	}
	if err != nil {
		if isAddrInUse(err) && isEGNnetRunning(url) {
			log.Printf("eGNnet is already running at %s", url)
			if !*noOpen {
				showExisting(url)
			}
			return
		}
		fatalf("eGNnet could not start: the address %s is not available.\n\n%v", *addr, err)
	}

	db, err := openDB(*dbPath)
	if err != nil {
		fatalf("eGNnet could not open its database (%s).\n\n%v", *dbPath, err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		fatalf("eGNnet could not prepare its database.\n\n%v", err)
	}

	logger := newAppLogger(db, dataDir)
	logger.start()
	logger.write("info", "system", "", "", "startup",
		fmt.Sprintf("eGNnet %s env=%s commit=%s", version, appEnv, commit))

	srv := newServer(db, logger, dataDir)
	srv.backup.start() // daily local backup + retention, in the background
	httpSrv := &http.Server{
		Handler:      srv.routes(),
		ReadTimeout:  20 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	log.Printf("eGNnet %s (env=%s, commit=%s)", version, appEnv, commit)
	log.Printf("eGNnet running at %s  (database: %s)", url, *dbPath)

	serveErr := make(chan error, 1)
	go func() { serveErr <- httpSrv.Serve(ln) }()

	// In-app updates: check GitHub Releases in the background (the officer
	// decides whether to install), and restart into the new exe on request.
	var restarting atomic.Bool
	srv.updater.restart = func() {
		// Stopping the server below also wakes the code waiting on it further
		// down in main; this flag keeps main from exiting before the new copy
		// has been started.
		restarting.Store(true)
		logger.write("info", "system", "", "", "shutdown", "eGNnet restarting to finish an update")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = httpSrv.Shutdown(ctx)
		cancel()
		srv.backup.shutdown() // let a running backup finish first
		db.Close()
		if err := startUpdatedCopy(srv.updater.exePath, os.Args[1:]); err != nil {
			fatalf("eGNnet was updated but could not restart itself. Please open eGNnet again.\n\n%v", err)
		}
		os.Exit(0)
	}
	go srv.updater.run(context.Background())

	if *noOpen {
		// Plain server mode: run until the server fails or is killed.
		err := <-serveErr
		if restarting.Load() {
			select {} // the restart goroutine exits the process
		}
		if err != nil && err != http.ErrServerClosed {
			fatalf("eGNnet server stopped: %v", err)
		}
		return
	}

	// Show the UI. This blocks until the officer closes eGNnet: the app window
	// on Windows, or (browser mode) until the process is stopped.
	runUI(uiOptions{
		URL:       url,
		DataDir:   dataDir,
		Browser:   *browser,
		DevTools:  *devtools,
		Stopped:   serveErr,
		Restarted: *restarted,
	})

	if restarting.Load() {
		select {} // the restart goroutine exits the process
	}
	logger.write("info", "system", "", "", "shutdown", "eGNnet closed")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}

// uiOptions is what the platform UI (ui_windows.go / ui_other.go) needs.
type uiOptions struct {
	URL      string
	DataDir  string
	Browser  bool       // force the default web browser instead of the app window
	DevTools bool       // allow the context menu + developer tools (troubleshooting)
	Stopped  chan error // receives if the HTTP server stops unexpectedly
	// Restarted: this copy was started by the previous one after an update.
	// In browser mode the officer's open tab reconnects by itself, so no new
	// tab is opened.
	Restarted bool
}

// restartFlag marks a copy started by eGNnet itself after an update.
const restartFlag = "update-restart"

// startUpdatedCopy launches the (newly installed) exe with the same options.
func startUpdatedCopy(exe string, args []string) error {
	out := []string{}
	for _, a := range args {
		if strings.TrimLeft(a, "-") != restartFlag {
			out = append(out, a)
		}
	}
	out = append(out, "-"+restartFlag)
	cmd := exec.Command(exe, out...)
	cmd.Dir = filepath.Dir(exe)
	if runtime.GOOS != "windows" {
		// Keep the new copy's messages in the same terminal/log (a Windows GUI
		// build has no console, so there is nothing to pass on there).
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	}
	return cmd.Start()
}

// listenWhenFree retries net.Listen until the address is free or timeout passes.
func listenWhenFree(addr string, timeout time.Duration) (net.Listener, error) {
	deadline := time.Now().Add(timeout)
	for {
		ln, err := net.Listen("tcp", addr)
		if err == nil || time.Now().After(deadline) {
			return ln, err
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// isAddrInUse reports whether a listen error means the port is already taken.
func isAddrInUse(err error) bool {
	var se *os.SyscallError
	if errors.As(err, &se) && errors.Is(se.Err, syscall.EADDRINUSE) {
		return true
	}
	// Windows reports WSAEADDRINUSE (10048), which syscall.EADDRINUSE doesn't match.
	return strings.Contains(strings.ToLower(err.Error()), "only one usage of each socket address") ||
		strings.Contains(err.Error(), "address already in use")
}

// isEGNnetRunning checks whether the server at url is an eGNnet instance.
func isEGNnetRunning(url string) bool {
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(url + "api/version")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// appDataDir returns a per-user writable folder for the database and files.
func appDataDir() string {
	switch runtime.GOOS {
	case "windows":
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "eGNnet")
		}
	case "darwin":
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, "Library", "Application Support", "eGNnet")
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".egnnet")
	}
	return "."
}

func openBrowser(url string) {
	var cmd string
	var args []string
	switch runtime.GOOS {
	case "windows":
		cmd, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
	case "darwin":
		cmd, args = "open", []string{url}
	default:
		cmd, args = "xdg-open", []string{url}
	}
	if err := exec.Command(cmd, args...).Start(); err != nil {
		fmt.Printf("Open %s in your browser.\n", url)
	}
}
