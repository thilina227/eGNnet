//go:build windows

package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// On Windows eGNnet opens in its own desktop window: a native Win32 window that
// hosts Microsoft Edge WebView2 (the browser engine built into Windows 10/11).
// The officer sees an ordinary application — no address bar, tabs, browser
// menus or browser shortcuts — while the UI is still the same local web app
// served by this process. Closing the window shuts eGNnet down.
//
// If the WebView2 Runtime is missing (rare: it ships with Windows 11 and with
// Edge on Windows 10), eGNnet explains, offers Microsoft's download page, and
// falls back to the default browser so work is never blocked.

const (
	windowTitle  = "eGNnet"
	windowClass  = "webview" // class name registered by go-webview2
	windowIconID = 1         // icon resource ID written by tools/genwinres

	webView2DownloadURL = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	procFindWindowW         = user32.NewProc("FindWindowW")
	procShowWindow          = user32.NewProc("ShowWindow")
	procIsIconic            = user32.NewProc("IsIconic")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procGetDpiForSystem     = user32.NewProc("GetDpiForSystem")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
)

const (
	swMaximize = 3
	swRestore  = 9
	smCXScreen = 0
	smCYScreen = 1
)

func init() {
	// Win32 windows and their message loop must stay on the process's main
	// OS thread; main() runs on it as long as it is locked here in init.
	runtime.LockOSThread()
}

// nativeShellJS runs before the page's own scripts on every load inside the
// app window. It removes the remaining "this is a browser" behaviours that
// WebView2 settings don't cover.
const nativeShellJS = `(function () {
  document.documentElement.setAttribute("data-shell", "native");
  // No reload / back / forward shortcuts: they would drop unsaved form input.
  window.addEventListener("keydown", function (e) {
    var k = e.key, ctrl = e.ctrlKey || e.metaKey;
    if (k === "F5" || (ctrl && (k === "r" || k === "R")) ||
        (e.altKey && (k === "ArrowLeft" || k === "ArrowRight")) ||
        k === "BrowserBack" || k === "BrowserForward" || k === "BrowserRefresh" ||
        (ctrl && (k === "n" || k === "N" || k === "t" || k === "T" || k === "u" || k === "U"))) {
      e.preventDefault(); e.stopPropagation();
    }
  }, true);
  // Mouse back/forward side buttons.
  window.addEventListener("mouseup", function (e) {
    if (e.button === 3 || e.button === 4) { e.preventDefault(); }
  }, true);
  // Dropping a file anywhere except a file input must not navigate away.
  ["dragover", "drop"].forEach(function (t) {
    window.addEventListener(t, function (e) {
      var el = e.target;
      if (!(el && el.tagName === "INPUT" && el.type === "file")) { e.preventDefault(); }
    });
  });
})();`

func runUI(o uiOptions) {
	if !o.Browser {
		if v, err := webviewloader.GetInstalledVersion(); err == nil && v != "" {
			if runWindow(o) {
				return
			}
			log.Printf("app window could not start; falling back to the browser")
		} else {
			log.Printf("WebView2 runtime not found (%v); falling back to the browser", err)
			if askYesNo("eGNnet",
				"eGNnet opens in its own window using the Microsoft Edge WebView2 Runtime, "+
					"which is not installed on this computer.\n\n"+
					"Yes: open Microsoft's free download page now (install it, then start eGNnet again).\n"+
					"No: continue in your web browser for now.") {
				openBrowser(webView2DownloadURL)
			}
		}
	}
	runBrowserMode(o)
}

// runWindow shows the native app window and blocks until it is closed.
// It returns false if the window could not be created.
func runWindow(o uiOptions) bool {
	if o.Restarted {
		// Give the previous copy's WebView2 processes a moment to exit before
		// this copy opens the same WebView2 profile.
		time.Sleep(time.Second)
	}
	width, height, maximize := initialWindowSize()

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     o.DevTools,
		AutoFocus: true,
		// Keep WebView2's cache/cookies with eGNnet's data, not next to the exe
		// (which may sit in read-only Program Files).
		DataPath: filepath.Join(o.DataDir, "WebView2"),
		WindowOptions: webview2.WindowOptions{
			Title:  windowTitle,
			Width:  width,
			Height: height,
			IconId: windowIconID,
			Center: true,
		},
	})
	if w == nil {
		// go-webview2 leaves its half-made window on screen when embedding fails.
		if hwnd := findAppWindow(); hwnd != 0 {
			procDestroyWindow.Call(hwnd)
		}
		return false
	}
	defer w.Destroy()

	hwnd := uintptr(w.Window())
	if maximize {
		procShowWindow.Call(hwnd, swMaximize)
	}
	w.SetSize(scale(900), scale(600), webview2.HintMin)
	w.Init(nativeShellJS)

	// If the embedded server dies, close the window rather than leave a blank one.
	go func() {
		if err := <-o.Stopped; err != nil && err != http.ErrServerClosed {
			log.Printf("server stopped: %v", err)
			w.Dispatch(func() {
				showMessage("eGNnet", fmt.Sprintf("eGNnet stopped unexpectedly.\n\n%v", err), windows.MB_ICONERROR)
				w.Terminate()
			})
		}
	}()

	w.Navigate(o.URL)
	w.Run()
	return true
}

// runBrowserMode opens the default browser and keeps eGNnet running until the
// officer dismisses the "eGNnet is running" message — there's no console window
// in a GUI build, so this message is how they close it.
func runBrowserMode(o uiOptions) {
	if !o.Restarted { // after an update restart the officer's open tab reconnects by itself
		openBrowser(o.URL)
	}
	done := make(chan struct{})
	go func() {
		select {
		case err := <-o.Stopped:
			if err != nil && err != http.ErrServerClosed {
				fatalf("eGNnet stopped unexpectedly.\n\n%v", err)
			}
		case <-done:
		}
	}()
	showMessage("eGNnet",
		"eGNnet is open in your web browser at "+o.URL+"\n\n"+
			"Keep this message open while you work. Click OK to close eGNnet.",
		windows.MB_ICONINFORMATION)
	close(done)
}

// showExisting brings an already-running eGNnet window to the front, or opens
// the browser if the running copy is in browser mode.
func showExisting(url string) {
	hwnd := findAppWindow()
	if hwnd == 0 {
		openBrowser(url)
		return
	}
	if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
		procShowWindow.Call(hwnd, swRestore)
	}
	procSetForegroundWindow.Call(hwnd)
}

func findAppWindow() uintptr {
	cls, _ := windows.UTF16PtrFromString(windowClass)
	title, _ := windows.UTF16PtrFromString(windowTitle)
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)))
	return hwnd
}

// initialWindowSize returns a comfortable starting size (1280x800 at 100%
// scaling), maximizing instead on screens too small for it.
func initialWindowSize() (w, h uint, maximize bool) {
	sw, _, _ := procGetSystemMetrics.Call(smCXScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCYScreen)
	w, h = uint(scale(1280)), uint(scale(800))
	if sw > 0 && sh > 0 && (w > uint(sw)*9/10 || h > uint(sh)*85/100) {
		return uint(sw) * 9 / 10, uint(sh) * 85 / 100, true
	}
	return w, h, false
}

// scale converts a size at 96 DPI (100%) to the system's DPI.
func scale(px int) int {
	if err := procGetDpiForSystem.Find(); err != nil {
		return px // Windows 7/8: no per-DPI API
	}
	dpi, _, _ := procGetDpiForSystem.Call()
	if dpi == 0 {
		return px
	}
	return px * int(dpi) / 96
}

func showMessage(title, text string, icon uint32) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	windows.MessageBox(0, m, t, icon|windows.MB_OK|windows.MB_SETFOREGROUND)
}

func askYesNo(title, text string) bool {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	r, _ := windows.MessageBox(0, m, t, windows.MB_ICONWARNING|windows.MB_YESNO|windows.MB_SETFOREGROUND)
	return r == 6 // IDYES
}

// fatalf reports a startup error in a message box (a GUI build has no console)
// and exits.
func fatalf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	log.Print(msg)
	showMessage("eGNnet", msg, windows.MB_ICONERROR)
	os.Exit(1)
}
