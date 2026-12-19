package main

// In-app updates from GitHub Releases.
//
// eGNnet checks the GitHub release that matches the channel it was built for
// (see buildinfo.go): production builds follow the latest versioned release
// (vX.Y.Z-build.N), dev builds follow the rolling `dev` pre-release. Nothing is
// downloaded or changed without the officer's say-so:
//
//  1. check   — ask GitHub (in the background a little after start-up and every
//     few hours, or when the officer clicks "Check now") whether a newer build
//     exists. The app only *shows* that an update is available.
//  2. install — when the officer clicks "Update now", download the binary for
//     this platform next to the running exe, verify it against the release's
//     SHA256SUMS.txt, then swap it in: the running exe is renamed to *.old
//     (Windows allows renaming a running exe, not overwriting it) and the new
//     file takes its name. The running copy keeps working unchanged.
//  3. restart — the officer is asked to restart. eGNnet stops its server, starts
//     the new exe (which waits for the port to come free), and exits. If they
//     choose "Later", the new version simply starts next time they open eGNnet.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	updateRepo          = "thilina227/eGNnet"
	defaultUpdateAPI    = "https://api.github.com"
	updateFirstCheck    = 20 * time.Second // after start-up, so it never slows launch
	updateCheckInterval = 6 * time.Hour
	updateMaxBinary     = 200 << 20 // refuse anything absurdly large
)

// Updater states, as reported to the UI.
const (
	updIdle        = "idle"        // not checked yet
	updChecking    = "checking"    // asking GitHub
	updUpToDate    = "up_to_date"  // running the newest build
	updAvailable   = "available"   // a newer build exists; waiting for the officer
	updDownloading = "downloading" // officer approved; downloading + verifying
	updReady       = "ready"       // new exe in place; restart to use it
	updError       = "error"       // last check or install failed (see Error)
	updUnsupported = "unsupported" // local/unversioned build or platform with no release binary
)

// processStarted identifies this run of eGNnet, so the page can hide a banner
// the officer dismissed until eGNnet is next opened.
var processStarted = time.Now()

type releaseInfo struct {
	Tag         string `json:"tag"`
	Name        string `json:"name"`
	Notes       string `json:"notes"`
	URL         string `json:"url"`
	PublishedAt string `json:"published_at"`
	Size        int64  `json:"size"`
	assetURL    string
	sumsURL     string
}

type updater struct {
	mu        sync.Mutex
	db        *DB
	log       *appLogger
	apiBase   string
	repo      string
	client    *http.Client
	exePath   string
	channel   string // "prod", "dev" or "" (updates unsupported)
	asset     string // release asset name for this platform
	state     string
	errMsg    string
	errCode   string // machine-readable reason for some errors (e.g. "not_writable")
	latest    *releaseInfo
	installed *releaseInfo // what was swapped in, once ready
	checkedAt time.Time
	done      int64
	total     int64

	// restart is set by main: stop this copy and start the freshly installed exe.
	restart func()
}

func newUpdater(db *DB, lg *appLogger) *updater {
	u := &updater{
		db:      db,
		log:     lg,
		apiBase: defaultUpdateAPI,
		repo:    updateRepo,
		client:  &http.Client{Timeout: 10 * time.Minute},
		state:   updIdle,
		channel: updateChannel(appEnv, version, commit),
		asset:   releaseAssetName(runtime.GOOS, runtime.GOARCH),
	}
	// Testing hook: point the updater at a fake GitHub API.
	if v := strings.TrimRight(os.Getenv("EGNNET_UPDATE_API"), "/"); v != "" {
		u.apiBase = v
	}
	if exe, err := os.Executable(); err == nil {
		if p, err := filepath.EvalSymlinks(exe); err == nil {
			exe = p
		}
		u.exePath = exe
	}
	if u.channel == "" || u.asset == "" || u.exePath == "" {
		u.state = updUnsupported
	}
	return u
}

// updateChannel decides which release stream a build follows. Local builds
// (plain `go build`, no ldflags) can't be compared with releases, so they don't
// update at all.
func updateChannel(env, ver, com string) string {
	switch {
	case env == "prod" && currentBuildNumber(ver) > 0:
		return "prod"
	case env == "dev" && com != "" && com != "unknown":
		return "dev"
	}
	return ""
}

// releaseAssetName is the file name release.yml / prerelease.yml publish for
// this platform.
func releaseAssetName(goos, goarch string) string {
	switch {
	case goos == "windows" && goarch == "amd64":
		return "eGNnet.exe"
	case goos == "linux" && goarch == "amd64":
		return "egnnet-linux-amd64"
	}
	return ""
}

var (
	reVersionBuild = regexp.MustCompile(`\+build\.(\d+)`) // 0.3.3+build.6.abc1234
	reTagBuild     = regexp.MustCompile(`-build\.(\d+)$`) // v0.3.3-build.6
	reNameCommit   = regexp.MustCompile(`\(([0-9a-f]{7,40})\)`)
	reHex40        = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func currentBuildNumber(ver string) int {
	if m := reVersionBuild.FindStringSubmatch(ver); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

func tagBuildNumber(tag string) int {
	if m := reTagBuild.FindStringSubmatch(tag); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// sameCommit compares a short and/or full commit hash.
func sameCommit(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

// ghRelease is the part of GitHub's release JSON we use.
type ghRelease struct {
	TagName         string `json:"tag_name"`
	Name            string `json:"name"`
	Body            string `json:"body"`
	HTMLURL         string `json:"html_url"`
	PublishedAt     string `json:"published_at"`
	Draft           bool   `json:"draft"`
	TargetCommitish string `json:"target_commitish"`
	Assets          []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// isNewer reports whether release r is a newer build than the running one.
func isNewer(channel string, r *ghRelease, ver, com string) bool {
	switch channel {
	case "prod":
		return tagBuildNumber(r.TagName) > currentBuildNumber(ver)
	case "dev":
		relCommit := ""
		if reHex40.MatchString(r.TargetCommitish) {
			relCommit = r.TargetCommitish
		} else if m := reNameCommit.FindStringSubmatch(r.Name); m != nil {
			relCommit = m[1]
		}
		return relCommit != "" && !sameCommit(relCommit, com)
	}
	return false
}

func (u *updater) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "eGNnet-updater")
	req.Header.Set("Accept", "application/vnd.github+json, application/octet-stream;q=0.9, */*;q=0.8")
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return resp, nil
}

// check asks GitHub for the channel's release. It never downloads the binary.
func (u *updater) check(ctx context.Context) error {
	u.mu.Lock()
	if u.state == updUnsupported || u.state == updDownloading || u.state == updReady || u.state == updChecking {
		u.mu.Unlock()
		return nil
	}
	prev := u.state
	u.state, u.errMsg, u.errCode = updChecking, "", ""
	u.mu.Unlock()

	path := "/repos/" + u.repo + "/releases/latest"
	if u.channel == "dev" {
		path = "/repos/" + u.repo + "/releases/tags/dev"
	}
	info, newer, err := u.fetchRelease(ctx, u.apiBase+path)

	u.mu.Lock()
	defer u.mu.Unlock()
	u.checkedAt = time.Now()
	switch {
	case err != nil:
		u.state, u.errMsg = updError, "could not check for updates: "+err.Error()
		if prev == updAvailable && u.latest != nil {
			u.state, u.errMsg = updAvailable, "" // keep showing the update we already know about
		}
		return err
	case newer:
		if u.latest == nil || u.latest.Tag != info.Tag || u.latest.Name != info.Name {
			u.logf("info", "update_available", "update available: %s (running %s)", info.Name, version)
		}
		u.latest, u.state = info, updAvailable
	default:
		u.latest, u.state = nil, updUpToDate
	}
	return nil
}

func (u *updater) fetchRelease(ctx context.Context, url string) (*releaseInfo, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resp, err := u.get(ctx, url)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	var r ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return nil, false, fmt.Errorf("unreadable release information: %w", err)
	}
	if r.Draft || !isNewer(u.channel, &r, version, commit) {
		return nil, false, nil
	}
	info := &releaseInfo{Tag: r.TagName, Name: r.Name, Notes: r.Body, URL: r.HTMLURL, PublishedAt: r.PublishedAt}
	for _, a := range r.Assets {
		switch a.Name {
		case u.asset:
			info.assetURL, info.Size = a.URL, a.Size
		case "SHA256SUMS.txt":
			info.sumsURL = a.URL
		}
	}
	if info.assetURL == "" || info.sumsURL == "" {
		// Release still uploading (or missing this platform): treat as no update yet.
		return nil, false, nil
	}
	return info, true, nil
}

// startInstall begins downloading the available update in the background.
// Only called after the officer approves it.
func (u *updater) startInstall(username string) error {
	u.mu.Lock()
	if u.state != updAvailable && !(u.state == updError && u.latest != nil) {
		u.mu.Unlock()
		return errors.New("no update is waiting to be installed")
	}
	info := u.latest
	u.state, u.errMsg, u.errCode, u.done, u.total = updDownloading, "", "", 0, info.Size
	u.mu.Unlock()
	u.logf("info", "update_install", "%s approved update to %s", username, info.Name)

	go func() {
		err := u.install(context.Background(), info)
		u.mu.Lock()
		defer u.mu.Unlock()
		if err != nil {
			u.state, u.errMsg = updError, err.Error()
			var nw notWritableError
			if errors.As(err, &nw) {
				u.errCode = "not_writable"
			}
			u.logf("error", "update_failed", "update to %s failed: %v", info.Name, err)
			return
		}
		u.state, u.installed = updReady, info
		u.logf("info", "update_ready", "update %s installed; waiting for restart", info.Name)
	}()
	return nil
}

type notWritableError struct{ err error }

func (e notWritableError) Error() string {
	return "eGNnet cannot write to its own folder, so it cannot update itself here. " +
		"Download the new version from the release page instead. (" + e.err.Error() + ")"
}
func (e notWritableError) Unwrap() error { return e.err }

// install downloads, verifies and swaps in the new binary.
func (u *updater) install(ctx context.Context, info *releaseInfo) error {
	want, err := u.expectedSum(ctx, info.sumsURL)
	if err != nil {
		return err
	}

	dir := filepath.Dir(u.exePath)
	tmp, err := os.CreateTemp(dir, ".egnnet-update-*.tmp")
	if err != nil {
		return notWritableError{err}
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmpPath)
		}
	}()

	resp, err := u.get(ctx, info.assetURL)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.ContentLength > 0 {
		u.mu.Lock()
		u.total = resp.ContentLength
		u.mu.Unlock()
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h, progressWriter{u}), io.LimitReader(resp.Body, updateMaxBinary+1))
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	if n > updateMaxBinary {
		return errors.New("download failed: file is unexpectedly large")
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("the downloaded file failed its checksum check (expected %s, got %s); nothing was changed", want, got)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return err
	}

	// Swap: running exe -> .old, new file -> exe name.
	old := u.exePath + ".old"
	_ = os.Remove(old)
	if err := os.Rename(u.exePath, old); err != nil {
		return notWritableError{err}
	}
	if err := os.Rename(tmpPath, u.exePath); err != nil {
		_ = os.Rename(old, u.exePath) // put the original back
		return fmt.Errorf("could not put the new version in place: %w", err)
	}
	ok = true
	return nil
}

type progressWriter struct{ u *updater }

func (p progressWriter) Write(b []byte) (int, error) {
	p.u.mu.Lock()
	p.u.done += int64(len(b))
	p.u.mu.Unlock()
	return len(b), nil
}

// expectedSum reads this platform's hash from SHA256SUMS.txt
// (sha256sum format: "<hex>  <name>" or "<hex> *<name>").
func (u *updater) expectedSum(ctx context.Context, url string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := u.get(cctx, url)
	if err != nil {
		return "", fmt.Errorf("could not download checksums: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", fmt.Errorf("could not download checksums: %w", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && len(f[0]) == 64 && sumsFileName(f[1]) == u.asset {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("the release has no checksum for %s", u.asset)
}

// sumsFileName normalises a file name from SHA256SUMS.txt: sha256sum marks
// binary mode with "*", and release.yml runs `sha256sum ./*`, so names come out
// as "./eGNnet.exe".
func sumsFileName(name string) string {
	name = strings.TrimPrefix(name, "*")
	name = strings.ReplaceAll(name, "\\", "/")
	return path.Base(name)
}

// cleanup removes leftovers of a previous update: the replaced exe (*.old) and
// any abandoned partial downloads. Run a little after start-up, once the copy
// that was replaced has certainly exited.
func (u *updater) cleanup() {
	if u.exePath == "" {
		return
	}
	_ = os.Remove(u.exePath + ".old")
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(u.exePath), ".egnnet-update-*.tmp")); m != nil {
		for _, f := range m {
			_ = os.Remove(f)
		}
	}
}

// autoCheckEnabled reads the officer's "check for updates automatically" setting.
func (u *updater) autoCheckEnabled() bool {
	on := 1
	if u.db != nil {
		_ = u.db.QueryRow(`SELECT update_check FROM app_config WHERE id=1`).Scan(&on)
	}
	return on != 0
}

// run is the background loop: clean up, then check now and then periodically.
func (u *updater) run(ctx context.Context) {
	t := time.NewTimer(updateFirstCheck)
	defer t.Stop()
	first := true
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if first {
			u.cleanup()
			first = false
		}
		if u.autoCheckEnabled() {
			_ = u.check(ctx)
		}
		t.Reset(updateCheckInterval)
	}
}

func (u *updater) logf(level, action, format string, args ...any) {
	if u.log != nil {
		u.log.write(level, "system", "", "", action, fmt.Sprintf(format, args...))
	}
}

// status is what GET /api/update/status returns.
func (u *updater) status() map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	st := map[string]any{
		"state":           u.state,
		"channel":         u.channel,
		"current_version": version,
		"commit":          commit,
		"auto_check":      u.autoCheckEnabled(),
		"error":           u.errMsg,
		"error_code":      u.errCode,
		"releases_url":    "https://github.com/" + u.repo + "/releases",
		"started_at":      processStarted.UTC().Format(time.RFC3339Nano),
		"progress":        map[string]int64{"done": u.done, "total": u.total},
	}
	if !u.checkedAt.IsZero() {
		st["last_checked"] = u.checkedAt.UTC().Format(time.RFC3339)
	}
	if u.latest != nil {
		st["latest"] = u.latest
	}
	if u.installed != nil {
		st["installed"] = u.installed
	}
	return st
}

// ---- HTTP handlers ----

// GET /api/update/status
func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.updater.status())
}

// POST /api/update/check — "Check now".
func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	_ = s.updater.check(r.Context())
	writeJSON(w, 200, s.updater.status())
}

// POST /api/update/install — the officer approved installing the update.
func (s *Server) handleUpdateInstall(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	if err := s.updater.startInstall(sess.username); err != nil {
		writeJSON(w, 409, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, s.updater.status())
}

// POST /api/update/restart — restart into the installed update.
func (s *Server) handleUpdateRestart(w http.ResponseWriter, r *http.Request) {
	s.updater.mu.Lock()
	ready, restart := s.updater.state == updReady, s.updater.restart
	s.updater.mu.Unlock()
	if !ready {
		writeJSON(w, 409, map[string]string{"error": "no installed update is waiting for a restart"})
		return
	}
	if restart == nil {
		writeJSON(w, 409, map[string]string{"error": "restart eGNnet yourself to start the new version"})
		return
	}
	sess := sessionFrom(r)
	s.updater.logf("info", "update_restart", "%s restarted eGNnet to finish the update", sess.username)
	writeJSON(w, 200, map[string]any{"ok": true})
	// Let the response reach the page before the server goes away.
	go func() { time.Sleep(500 * time.Millisecond); restart() }()
}

// PUT /api/update/config {auto_check}
func (s *Server) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var body struct {
		AutoCheck bool `json:"auto_check"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	on := 0
	if body.AutoCheck {
		on = 1
	}
	if _, err := s.db.Exec(`UPDATE app_config SET update_check=?, updated_at=? WHERE id=1`, on, nowISO()); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if s.log != nil {
		s.log.write("info", "admin", sess.userID, sess.username, "update_check_changed",
			fmt.Sprintf("automatic update checks %s", map[bool]string{true: "on", false: "off"}[body.AutoCheck]))
	}
	writeJSON(w, 200, s.updater.status())
}
