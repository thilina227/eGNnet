# eGNnet — Tech stack

_Technical reference: what eGNnet is built with, why, and how to build, test and release it.
Describes the code as built (v0.4.3)._

Related documents: [Architecture](architecture.md) · [Database design](database.md)

---

## 1. Summary

| Layer | Choice | Version (go.mod / tool) |
|---|---|---|
| Language (backend) | Go | 1.26 |
| HTTP server | Go standard library `net/http` (method + path patterns) | stdlib |
| Database | SQLite, embedded | `modernc.org/sqlite` v1.63.0 (pure Go) |
| Password hashing | bcrypt | `golang.org/x/crypto` v0.59.0 |
| Desktop window (Windows) | Microsoft Edge WebView2 in a Win32 window | `github.com/jchv/go-webview2` |
| Win32 calls | | `golang.org/x/sys` v0.50.0 |
| Windows resources (icon, manifest, version) | `.syso` generated at build time | `github.com/tc-hib/winres` v0.3.1 (build tool only) |
| Frontend | Vanilla JavaScript SPA, HTML, CSS; no framework, no build step | — |
| Localisation | JSON language files (en / si / ta) + trilingual lookup table | — |
| Reports / PDF | Server-rendered HTML with print CSS; browser "Save as PDF" | — |
| Installer | Inno Setup 6 | `installer/eGNnet.iss` |
| CI / CD | GitHub Actions (ubuntu-latest + windows-latest runners) | `.github/workflows/` |
| Distribution and updates | GitHub Releases + in-app updater | — |
| Supported targets | Windows 10/11 x64 (primary), Linux x64 | — |

Everything compiles into **one binary** with no CGO. The binary embeds the schema and seed SQL,
the national division list, the GN number table, the web UI and the language files.

---

## 2. Why this stack

eGNnet replaces an older Java Swing + MySQL application that needed a JRE, a MySQL server and
its password, and that broke when any of those were lost. The requirements for the rebuild were:
deploy on an ordinary Windows PC with minimal dependencies, work offline, support Sinhala and
Tamil, be reusable for any GN division, and be ready for a future central tier.

| Decision | Reason | Alternatives considered |
|---|---|---|
| **Go, single binary** | Compiles to one self-contained exe for Windows and Linux from any host; no runtime to install; strong standard library (HTTP, JSON, zip, gzip, crypto). | Java (needs a JRE, the old problem), .NET (runtime or large self-contained bundle), Node/Electron (large, many dependencies), Python (packaging on Windows). |
| **SQLite, pure-Go driver** | Zero-admin, one file, easy to back up; `modernc.org/sqlite` avoids CGO, so cross-compiling and the single-exe goal keep working. | MySQL/PostgreSQL (a server to install and secure), `mattn/go-sqlite3` (needs CGO and a C toolchain). |
| **Local web UI** | HTML/CSS renders Sinhala and Tamil correctly with system fonts, is quick to build forms in, and is the same UI a future central portal can reuse. | Native GUI toolkits (weak complex-script support, more code). |
| **WebView2 via `go-webview2`** | Gives a real app window (own icon, title bar, taskbar entry, no browser chrome) using the engine already in Windows 10/11, while staying pure Go. | Wails (its own CLI toolchain and build step), Electron (bundles Chromium, ~100 MB+), plain browser (browser chrome, officers close the wrong tab). |
| **Vanilla JS, no build step** | Nothing to install to work on the UI; the files are embedded as-is; no npm supply chain in the shipped product. | React/Vue/Svelte (a Node toolchain and a build step for a small app). |
| **HTML print reports** | The browser shapes Sinhala/Tamil properly and produces PDFs; keeps the binary small and dependency-free. | A Go PDF library (complex-script shaping is poor), bundling headless Chromium (size). |
| **Inno Setup** | Free, scriptable, produces a small per-user installer with shortcuts and an uninstaller; runs on CI. | MSI/WiX (heavier), NSIS (similar, less readable scripts). |
| **GitHub Releases for updates** | Already where builds are published; no server to run; checksums published with each release. | Own update server. |

---

## 3. Repository layout

```
.
├── main.go, server.go, auth.go, db.go, ...   Go backend (package main), one file per module
├── *_test.go                                  Go tests (standard testing package)
├── ui_windows.go / ui_other.go                Platform UI shells (build tags)
├── rsrc_windows_amd64.syso                    Generated Windows resources (icon, manifest, version)
├── internal/
│   ├── db/
│   │   ├── schema.sql                         All tables and indexes (runs on every start)
│   │   ├── seed.sql                           Lookup options + welfare programmes (empty DB only)
│   │   ├── lookup_updates.sql                 Idempotent lookup changes after v0.1
│   │   ├── divisions.sql                      National admin hierarchy (14,020 GN divisions)
│   │   └── gn_numbers.csv                     Traditional GN numbers by LIFe code
│   └── web/
│       ├── index.html, app.js, styles.css     The SPA
│       └── i18n/en.json, si.json, ta.json     UI text
├── tools/
│   ├── genwinres/                             Go tool: builds the .syso and .ico from winres/icon.png
│   └── gnnumbers/gen_gn_numbers.py            Regenerates gn_numbers.csv from the NSDI GN layer
├── winres/icon.png                            Source icon
├── installer/
│   ├── eGNnet.iss                             Inno Setup script
│   ├── build-installer.ps1                    Builds eGNnet-Setup-<version>.exe
│   └── test-install.ps1                       Install / launch / upgrade / uninstall test
├── .github/workflows/                         build.yml, prerelease.yml, release.yml
├── docs/                                      Technical documentation (this folder)
├── VERSION                                    Base version, e.g. 0.4.3
└── go.mod, go.sum
```

---

## 4. Developer set-up

Requirements: Go (the version in `go.mod`). Nothing else is needed to build, run and test on
Linux, macOS or Windows. Inno Setup 6 is only needed to build the installer (Windows).

```bash
git clone https://github.com/thilina227/eGNnet.git
cd eGNnet
go run . --db /tmp/dev.db             # serves http://127.0.0.1:8777 and opens the browser
go run . --no-open --addr 127.0.0.1:9000 --db /tmp/dev.db   # server only, other port
```

A fresh database shows the first-run setup wizard. Use a throw-away `--db` path during
development so your own install's data is not touched.

Command-line flags:

| Flag | Default | Purpose |
|---|---|---|
| `-addr` | `127.0.0.1:8777` | Listen address |
| `-db` | `<app-data>/eGNnet.db` | Database file |
| `-no-open` | off | Server only; no window or browser |
| `-browser` | off | Windows: use the default browser instead of the app window |
| `-devtools` | off | Windows: enable right-click menu and WebView2 developer tools |
| `-update-restart` | — | Internal: set by the updater when it restarts the app |

Environment variable: `EGNNET_UPDATE_API` replaces `https://api.github.com` for updater tests.

UI changes need no build step: edit files under `internal/web/` and restart (`go run .`), since
they are embedded at compile time.

### Tests

```bash
go vet ./...
go test ./...
```

The test suite (13 test files, 25 test functions plus subtests) opens real SQLite
databases in temp folders and calls handlers through `httptest`. It covers division management,
officer accounts, password recovery, handover and restore, household delete, the criteria filter, income brackets, employment/welfare fields, document
reports, inventory assets, backups and retention, the updater (against a fake GitHub API),
division-data migration, GN numbers, and query plans (`search_index_test.go`).

Note: CI currently runs `go vet` and the builds but **not** `go test`; run the tests locally
before opening a pull request.

---

## 5. Building

Because there is no CGO, every target cross-compiles from any host.

```bash
# Linux
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o egnnet .

# Windows GUI build (app window, no console)
go run ./tools/genwinres -version 0.4.3 -ico dist/eGNnet.ico   # refresh icon/version resources
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -H=windowsgui -X main.appEnv=dev -X main.version=0.4.3-dev -X main.commit=$(git rev-parse --short HEAD)" \
  -o eGNnet.exe .
```

Build metadata (`buildinfo.go`):

| Variable | Meaning | Local default |
|---|---|---|
| `main.appEnv` | `dev` or `prod`; selects the update channel | `dev` |
| `main.version` | Shown in the app and used by the updater | `0.1.0-dev` |
| `main.commit` | Short git commit | `unknown` |

A local build without these ldflags reports `0.1.0-dev` and never offers updates.
`GET /api/version` returns all three.

### Installer

On Windows with Inno Setup 6 (the script installs it with Chocolatey if missing):

```powershell
installer\build-installer.ps1    # expects dist\eGNnet.exe and dist\eGNnet.ico
installer\test-install.ps1       # optional: install, shortcuts, launch, upgrade, uninstall
```

Installer facts: per-user install to `%LOCALAPPDATA%\Programs\eGNnet` with no admin rights
(`PrivilegesRequired=lowest`), so the in-app updater can replace the exe; Start-menu shortcut and
optional desktop shortcut; uninstaller in Windows Settings → Apps; closes a running eGNnet before
upgrading or uninstalling and waits (up to 15 s) for the process to exit so the exe can be
replaced; warns if WebView2 is missing; never touches the app-data folder. The
`AppId` in `eGNnet.iss` identifies the product for upgrades and must never change.

---

## 6. CI/CD and releases

| Workflow | Trigger | Jobs |
|---|---|---|
| `build.yml` | Every pull request to `dev` or `main` (and manual) | `go vet`; build Windows + Linux (`env=dev`) as artifacts; **windows-smoke**: launch `eGNnet.exe` on a Windows runner, check the WebView2 window and the server, upload a screenshot; **installer**: build the installer and run `test-install.ps1` with screenshots |
| `prerelease.yml` | Push to `dev` | Vet, build dev binaries and the installer, publish them to the rolling **`dev`** pre-release with `SHA256SUMS.txt` |
| `release.yml` | Push to `main` | Vet, build production binaries (`env=prod`) and the installer, publish a GitHub Release tagged `v<VERSION>-build.<run number>` with `eGNnet-Setup-<version>.exe`, `eGNnet.exe`, `egnnet-linux-amd64` and `SHA256SUMS.txt` |

Branching: feature branch → pull request to `dev` → promote `dev` to `main` to release. The base
version is the `VERSION` file; bump it to start a new version line.

The in-app updater consumes these releases: production builds follow
`/releases/latest`, dev builds follow `/releases/tags/dev`, and both verify the download
against `SHA256SUMS.txt` (see [architecture.md §5.7](architecture.md#57-in-app-updates)).

---

## 7. Runtime requirements (officer's PC)

| Item | Requirement |
|---|---|
| OS | Windows 10 or 11, 64-bit (Linux x64 also works, in browser mode) |
| Windows components | Microsoft Edge WebView2 Runtime (included in Windows 11 and with Edge on Windows 10; without it eGNnet falls back to the browser) |
| Rights | Standard user; no administrator rights needed |
| Disk | About 20 MB for the program; the database grows with records; photos and backups need extra space |
| Network | None to work. Internet only for update checks and downloads |
| Port | `127.0.0.1:8777` free (another eGNnet already on it is detected and brought forward) |
