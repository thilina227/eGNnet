package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpdateChannelAndVersions(t *testing.T) {
	cases := []struct{ env, ver, com, want string }{
		{"prod", "0.3.3+build.6.abc1234", "abc1234", "prod"},
		{"prod", "0.1.0-dev", "unknown", ""}, // local build with env forced
		{"dev", "0.3.3-dev+abc1234.12", "abc1234", "dev"},
		{"dev", "0.1.0-dev", "unknown", ""}, // plain `go build`
	}
	for _, c := range cases {
		if got := updateChannel(c.env, c.ver, c.com); got != c.want {
			t.Errorf("updateChannel(%q,%q,%q)=%q want %q", c.env, c.ver, c.com, got, c.want)
		}
	}
	if n := tagBuildNumber("v0.3.4-build.7"); n != 7 {
		t.Errorf("tagBuildNumber=%d", n)
	}
	prod := func(tag string) *ghRelease { return &ghRelease{TagName: tag} }
	if !isNewer("prod", prod("v0.3.4-build.7"), "0.3.3+build.6.abc1234", "abc1234") {
		t.Error("build 7 should be newer than build 6")
	}
	if isNewer("prod", prod("v0.3.3-build.6"), "0.3.3+build.6.abc1234", "abc1234") {
		t.Error("same build is not newer")
	}
	dev := &ghRelease{TagName: "dev", Name: "eGNnet dev build (bd8e1ca)", TargetCommitish: "bd8e1ca251882c31b25c08c9ce5a14bd8b5fd0fd"}
	if isNewer("dev", dev, "", "bd8e1ca") {
		t.Error("dev build of the same commit is not newer")
	}
	if !isNewer("dev", dev, "", "1234567") {
		t.Error("dev build of another commit is an update")
	}
	dev.TargetCommitish = "main" // fall back to the commit in the title
	if !isNewer("dev", dev, "", "1234567") || isNewer("dev", dev, "", "bd8e1ca") {
		t.Error("dev title commit fallback")
	}
}

// fakeGitHub serves a release for the prod channel plus its asset and checksums.
func fakeGitHub(t *testing.T, asset string, payload []byte, sum string) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/thilina227/eGNnet/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v9.9.9-build.99", "name": "eGNnet v9.9.9-build.99", "body": "notes",
			"html_url": srv.URL + "/release",
			"assets": []map[string]any{
				{"name": asset, "browser_download_url": srv.URL + "/dl/" + asset, "size": len(payload)},
				{"name": "SHA256SUMS.txt", "browser_download_url": srv.URL + "/dl/SHA256SUMS.txt"},
			},
		})
	})
	mux.HandleFunc("/dl/"+asset, func(w http.ResponseWriter, r *http.Request) { w.Write(payload) })
	mux.HandleFunc("/dl/SHA256SUMS.txt", func(w http.ResponseWriter, r *http.Request) {
		// exactly what release.yml's `sha256sum ./*` writes
		fmt.Fprintf(w, "%s  ./other-file\n%s  ./%s\n", sum, sum, asset)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func testUpdater(t *testing.T, api string) (*updater, string) {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "eGNnet.exe")
	if err := os.WriteFile(exe, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	u := &updater{
		apiBase: api, repo: updateRepo, client: http.DefaultClient,
		exePath: exe, channel: "prod", asset: "eGNnet.exe", state: updIdle,
	}
	return u, exe
}

func waitState(t *testing.T, u *updater, states ...string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := u.status()["state"].(string)
		for _, s := range states {
			if st == s {
				return st
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("updater stuck in %v", u.status())
	return ""
}

func TestUpdaterCheckInstallSwap(t *testing.T) {
	orig := version
	version = "0.3.3+build.6.abc1234"
	defer func() { version = orig }()

	payload := []byte("new binary contents")
	h := sha256.Sum256(payload)
	gh := fakeGitHub(t, "eGNnet.exe", payload, hex.EncodeToString(h[:]))
	u, exe := testUpdater(t, gh.URL)

	// Install is refused until a check has found something.
	if err := u.startInstall("tester"); err == nil {
		t.Fatal("install without an available update should fail")
	}
	if err := u.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := u.status(); st["state"] != updAvailable || st["latest"].(*releaseInfo).Tag != "v9.9.9-build.99" {
		t.Fatalf("after check: %v", st)
	}
	// Checking only notifies: the exe is untouched.
	if b, _ := os.ReadFile(exe); string(b) != "old binary" {
		t.Fatal("check must not change the exe")
	}

	if err := u.startInstall("tester"); err != nil {
		t.Fatal(err)
	}
	if st := waitState(t, u, updReady, updError); st != updReady {
		t.Fatalf("install failed: %v", u.status())
	}
	if b, _ := os.ReadFile(exe); string(b) != string(payload) {
		t.Fatalf("exe not replaced: %q", b)
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "old binary" {
		t.Fatalf("old exe not kept: %q", b)
	}
	// A further check while ready does nothing.
	_ = u.check(context.Background())
	if u.status()["state"] != updReady {
		t.Fatal("ready state should stick until restart")
	}
	u.cleanup()
	if _, err := os.Stat(exe + ".old"); !os.IsNotExist(err) {
		t.Fatal("cleanup should remove the .old exe")
	}
}

func TestUpdaterChecksumMismatchKeepsExe(t *testing.T) {
	orig := version
	version = "0.3.3+build.6.abc1234"
	defer func() { version = orig }()

	gh := fakeGitHub(t, "eGNnet.exe", []byte("tampered"), "0000000000000000000000000000000000000000000000000000000000000000")
	u, exe := testUpdater(t, gh.URL)
	if err := u.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := u.startInstall("tester"); err != nil {
		t.Fatal(err)
	}
	if st := waitState(t, u, updReady, updError); st != updError {
		t.Fatal("checksum mismatch must fail")
	}
	if b, _ := os.ReadFile(exe); string(b) != "old binary" {
		t.Fatal("exe must be untouched after a failed verification")
	}
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".egnnet-update-*")); len(m) != 0 {
		t.Fatalf("partial download left behind: %v", m)
	}
	// The update is still offered so the officer can retry.
	if u.status()["latest"] == nil {
		t.Fatal("failed install should keep the offered update")
	}
}

func TestSumsFileName(t *testing.T) {
	for _, in := range []string{"eGNnet.exe", "./eGNnet.exe", "*eGNnet.exe", "*./eGNnet.exe", "dist/eGNnet.exe"} {
		if got := sumsFileName(in); got != "eGNnet.exe" {
			t.Errorf("sumsFileName(%q)=%q", in, got)
		}
	}
}

func TestUpdaterUpToDate(t *testing.T) {
	orig := version
	version = "9.9.9+build.99.abc1234"
	defer func() { version = orig }()
	gh := fakeGitHub(t, "eGNnet.exe", []byte("x"), "00")
	u, _ := testUpdater(t, gh.URL)
	if err := u.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := u.status(); st["state"] != updUpToDate {
		t.Fatalf("want up_to_date, got %v", st)
	}
}
