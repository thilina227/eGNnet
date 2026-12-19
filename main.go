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
	"syscall"
	"time"
)

func main() {
	var (
		addr     = flag.String("addr", "127.0.0.1:8777", "listen address")
		dbPath   = flag.String("db", "", "path to SQLite database file (default: alongside the executable)")
		noOpen   = flag.Bool("no-open", false, "server only: do not open an app window or browser")
		browser  = flag.Bool("browser", false, "open in the default web browser instead of the app window (Windows)")
		devtools = flag.Bool("devtools", false, "enable the right-click menu and developer tools in the app window (Windows)")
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

	if *noOpen {
		// Plain server mode: run until the server fails or is killed.
		if err := <-serveErr; err != nil && err != http.ErrServerClosed {
			fatalf("eGNnet server stopped: %v", err)
		}
		return
	}

	// Show the UI. This blocks until the officer closes eGNnet: the app window
	// on Windows, or (browser mode) until the process is stopped.
	runUI(uiOptions{
		URL:      url,
		DataDir:  dataDir,
		Browser:  *browser,
		DevTools: *devtools,
		Stopped:  serveErr,
	})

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
