//go:build !windows

package main

import (
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// runUI on Linux/macOS opens the default browser and keeps serving until the
// process is interrupted (Ctrl+C / SIGTERM) or the server fails.
func runUI(o uiOptions) {
	if !o.Restarted { // after an update restart the officer's open tab reconnects by itself
		go func() { time.Sleep(600 * time.Millisecond); openBrowser(o.URL) }()
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sig:
	case err := <-o.Stopped:
		if err != nil && err != http.ErrServerClosed {
			log.Printf("server stopped: %v", err)
		}
	}
}

// showExisting opens another browser tab on the already-running instance.
func showExisting(url string) { openBrowser(url) }

// fatalf logs and exits; on Linux the terminal shows the message.
func fatalf(format string, args ...any) { log.Fatalf(format, args...) }
