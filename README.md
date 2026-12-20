# eGNnet

[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/thilina227/eGNnet?label=Release&color=green)](https://github.com/thilina227/eGNnet/releases)
[![Platforms](https://img.shields.io/badge/Platforms-Windows%20%7C%20Linux-informational.svg)](#branches-ci--releases)

**Grama Niladhari household records.**

A trilingual (English / Sinhala / Tamil-ready) household records system for Sri Lankan
Grama Niladhari divisions. Single self-contained executable with an embedded web server and
an embedded SQLite database — no separate web or database server, no runtime to install.

This is **v0.1**, a working vertical slice. See _Status_ below for what's implemented.

## Run it

**Windows (as shipped to officers):** download `eGNnet-Setup-<version>.exe` from the latest
[release](https://github.com/thilina227/eGNnet/releases/latest) and run it. The installer:

- installs for the signed-in Windows user into `%LOCALAPPDATA%\Programs\eGNnet`, with **no
  administrator rights** needed (so the in-app updater can keep replacing `eGNnet.exe` there);
- adds **eGNnet** to the **Start menu** and, if the box is ticked (it is by default), a
  **desktop shortcut**;
- adds an uninstaller under **Windows Settings → Apps → eGNnet**;
- never touches the records in `%LOCALAPPDATA%\eGNnet` — uninstalling or reinstalling keeps
  them, and a PC that already ran the plain `eGNnet.exe` keeps its data after installing;
- closes a running eGNnet before upgrading or uninstalling, and warns if WebView2 is missing.

The plain `eGNnet.exe` still works on its own without installing: double-click it. eGNnet opens in its **own app
window** (icon, title bar and taskbar entry of its own, no address bar or browser menus); closing
the window closes eGNnet. Starting it again while it's open just brings the window to the front.
All data is stored in one file under `%LOCALAPPDATA%\eGNnet\eGNnet.db`.

The window uses Microsoft Edge **WebView2**, the browser engine built into Windows 11 and installed
with Edge on Windows 10, so there's nothing extra to install. On the rare PC without it, eGNnet
offers Microsoft's free download page and meanwhile opens in the default browser instead.

Windows options (from a shortcut or Command Prompt): `eGNnet.exe -browser` to use the default
browser instead of the window, `eGNnet.exe -devtools` to enable right-click/developer tools for
troubleshooting.

**From source (any platform):**

```bash
go build -o egnnet .     # produces a single binary
./egnnet                 # starts http://127.0.0.1:8777 and opens a browser
./egnnet --no-open       # server only: don't open a window or browser
./egnnet --addr 127.0.0.1:9000 --db /path/to/eGNnet.db
```

First launch shows a **setup wizard**: choose your Province → District → DS → GN division(s),
enter the officer's details, pick a language and create a login. The app then opens to the
dashboard.

## What's inside

```
main.go              entry point, flags, app-data folder, browser launch
server.go            routes, static UI, session middleware
auth.go              first-run setup, login/logout, sessions (bcrypt)
handlers.go          hierarchy, lookups, stats, household list/search/CRUD
members_welfare.go   members, member flags, welfare enrolments, i18n endpoint
db.go                SQLite open/migrate/seed, UUIDs, audit log
buildinfo.go         build-time env/version/commit; GET /api/version
internal/db/schema.sql   full schema (~34 tables)
internal/db/seed.sql     admin hierarchy + 200+ lookup options (EN+Sinhala) + welfare programs
internal/web/            embedded UI: index.html, app.js, styles.css, i18n/{en,si,ta}.json
```

- **Database:** SQLite via `modernc.org/sqlite` (pure Go — no CGO, no DLL).
- **Keys:** UUID primary keys; every table carries `created_at` / `updated_at` / `deleted_at`
  (soft delete). An `audit_log` records every change — the foundation for the future central sync.
- **Localisation:** coded option lists live in `lookup_option` with `name_en` / `name_si` /
  `name_ta`; UI chrome is in `internal/web/i18n/*.json`. Tamil columns/files are present and empty,
  ready to fill.
- **Multi-division:** officers are linked to divisions through `officer_assignment`, so one officer
  can hold several current assignments.

## Status (v0.1)

Implemented end-to-end: first-run setup, login, dashboard, household list + multi-criteria search,
household + housing capture, members (with special-category flags), welfare enrolments, and the
English/Sinhala language switch.

Schema and seed data cover the **whole** household form (land, crops, livestock, appliances,
vehicles, equipment, permits, income/expenses, state aid). The data-entry **screens** for those
asset/economy sections are the next iteration — the tables, APIs pattern and lookups are already in
place.

## Packaging for Windows

- **Native window (done):** `ui_windows.go` hosts the UI in a Win32 window with WebView2 via the
  pure-Go [go-webview2](https://github.com/jchv/go-webview2) binding, so the build stays CGO-free
  and a single `.exe`. Browser shortcuts (reload, back/forward), the browser right-click menu and
  developer tools are switched off. Linux/macOS builds still open the default browser.
- **Windows resources:** `rsrc_windows_amd64.syso` (icon, per-monitor DPI manifest, file version)
  is generated by `go run ./tools/genwinres` from `winres/icon.png`; CI regenerates it with the
  release version before each Windows build.
- **Installer (done):** [`installer/eGNnet.iss`](installer/eGNnet.iss) is an
  [Inno Setup 6](https://jrsoftware.org/isinfo.php) script (per-user, Start menu + optional desktop
  shortcut, uninstaller). `installer/build-installer.ps1` builds `eGNnet-Setup-<version>.exe` on a
  Windows runner, and `installer/test-install.ps1` tests install → shortcuts → launch → upgrade →
  uninstall (run by CI on every PR, with screenshots). The database is created and seeded by the
  app on first start, so the installer ships only the exe.
- **Encryption (optional):** SQLCipher for the database file, or rely on Windows BitLocker.

## Cross-compile

Thanks to the pure-Go SQLite driver there is no CGO, so every target builds from any host:

```bash
# Windows (GUI build: app window, no console)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-H=windowsgui" -o eGNnet.exe .

# Linux (Ubuntu / amd64)
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o egnnet .
```

On Ubuntu you can also just run `go build -o egnnet .` natively.

## Branches, CI & releases

- **`dev`** — development line. Every push and PR runs `.github/workflows/build.yml`, which
  compiles the Windows + Linux binaries (tagged `env=dev`) and uploads them as build artifacts.
- **`main`** — production line. Merging `dev` → `main` runs `.github/workflows/release.yml`, which
  builds the production (`env=prod`) binaries and the Windows installer and publishes a
  **GitHub Release** with `eGNnet-Setup-<version>.exe`, `eGNnet.exe`, `egnnet-linux-amd64` and
  `SHA256SUMS.txt` attached. The rolling `dev` pre-release carries `eGNnet-Setup-dev.exe`.

The release version comes from the [`VERSION`](VERSION) file; each release is tagged
`v<VERSION>-build.<run>`. Bump `VERSION` to roll the base version. Every binary reports its
own build at `GET /api/version`.

## In-app updates

A running eGNnet checks GitHub for a newer build of its own channel: production builds follow
the latest versioned release, dev builds follow the rolling `dev` pre-release. It checks about
20 seconds after start-up and then every 6 hours (officers can turn this off, or click
**Check now**, under **Settings → App updates**). It only *tells* the officer; nothing changes
until they approve:

1. **Update now** downloads the binary for this platform next to the running exe and verifies it
   against the release's `SHA256SUMS.txt`. The running exe is renamed to `*.old` and the new file
   takes its place (a failed checksum leaves everything untouched).
2. **Restart now** stops the server, starts the new exe and exits. **Later** is fine too: the new
   version starts the next time eGNnet is opened. The `*.old` file is removed on the next start.

Notes: local builds without release ldflags don't update. If eGNnet sits in a folder the officer
can't write to (e.g. Program Files without admin rights), the app links to the release page
instead. For testing, `EGNNET_UPDATE_API=http://127.0.0.1:PORT` points the updater at a fake
GitHub API. Code: `updater.go`.
