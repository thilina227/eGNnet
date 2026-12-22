# eGNnet — Architecture

_Technical reference for developers and maintainers. Describes eGNnet as built (v0.4.3).
Mermaid diagrams render on GitHub._

Related documents:
- [Tech stack](tech-stack.md): languages, libraries, tools, build and release pipeline.
- [Database design](database.md): data model, every table and column, migrations, seed data.

---

## 1. What eGNnet is

eGNnet is a household records system for a Sri Lankan **Grama Niladhari (GN) division**. One
household form becomes one `household` record with its housing, members, welfare, land, assets
and economy. On top of the household records it keeps the GN office's own registers: office
inventory, work diary, work transfers, officer handovers and the register of documents
(certificates, applications) issued to people.

It is a **local desktop application**, used by one officer at a time on one PC (a handover adds
the next officer's login):

- one self-contained executable (`eGNnet.exe` on Windows, `egnnet-linux-amd64` on Linux);
- an embedded web server that only listens on `127.0.0.1`;
- an embedded SQLite database in one file;
- the web UI embedded in the binary and shown in a native window (Windows, WebView2) or the
  default browser (Linux/macOS);
- trilingual UI and reference data: English, Sinhala and Tamil;
- usable in **any** GN division in the country (the full national division list ships with the
  app; the officer picks their division(s) at setup).

Nothing needs to be installed beside it: no database server, no web server, no Java or .NET
runtime. On Windows the only platform component used is Microsoft Edge WebView2, which is part
of Windows 10/11.

### Design principles

| Principle | How it shows in the code |
|---|---|
| Zero dependencies on the officer's PC | Pure-Go build (no CGO), SQLite compiled in, UI embedded with `go:embed` |
| Offline first | Everything works with no network; the network is only used for the optional update check |
| Works for any division | National admin hierarchy seeded from MOHA/Survey Dept data; no division is hard-coded |
| Mirror the paper form | Tables follow the official GN household form section by section |
| Store codes, not labels | Every dropdown value is a code in `lookup_option` with EN/SI/TA labels |
| Ready for a central tier | UUID keys, `created_at`/`updated_at`/`deleted_at` on records, audit log |
| Never lose data | Soft deletes, daily zipped backups, verified in-place updates |
| No citizen data in logs | Operational log records actors and actions only |

---

## 2. System context

```mermaid
flowchart LR
  OFF["GN officer"] -->|uses| APP["eGNnet on the officer's PC"]
  APP -->|"update check (optional, HTTPS)"| GH["GitHub Releases<br/>thilina227/eGNnet"]
  APP -->|"issue report: pre-filled email<br/>via the officer's mail client"| MAIL["Contributors' email group"]
  APP -->|"backup zips"| DISK[("Local / external backup folder")]
  APP -.->|"future: sync"| CENTRAL["Central DS / district server<br/>(not built)"]
```

eGNnet makes exactly one kind of outbound network call: the update check against the GitHub
Releases API (and the download of a new build when the officer approves it). Issue reports are
handed to the officer's own mail client through a `mailto:` link; the app never sends mail or
talks to GitHub issues itself.

---

## 3. Runtime architecture

```mermaid
flowchart TB
  subgraph PC["Officer's PC"]
    subgraph SHELL["UI shell"]
      WIN["Windows: Win32 window + WebView2<br/>(ui_windows.go)"]
      BRW["Linux/macOS or -browser: default browser<br/>(ui_other.go)"]
    end
    subgraph EXE["eGNnet process (one Go binary)"]
      HTTP["net/http server on 127.0.0.1:8777"]
      MW["Middleware: 5xx logging, session auth"]
      H["Handlers (one Go file per module)"]
      SPA["Embedded SPA: index.html, app.js,<br/>styles.css, i18n/*.json"]
      REP["Server-rendered print reports + CSV"]
      BG["Background jobs:<br/>backup scheduler, log retention,<br/>update checker"]
      DBL["DB layer: database/sql + modernc.org/sqlite<br/>1 connection, foreign keys on"]
    end
    DB[("eGNnet.db")]
    FILES[["App-data folder:<br/>photos/, documents/, logs/, backups/, WebView2/"]]
    SHELL -->|"HTTP + JSON, cookie session"| HTTP
    HTTP --> MW --> H
    HTTP --> SPA
    H --> REP
    H --> DBL --> DB
    H --> FILES
    BG --> DBL
    BG --> FILES
  end
```

### 3.1 Process start-up (`main.go`)

1. Parse flags: `-addr` (default `127.0.0.1:8777`), `-db`, `-no-open`, `-browser`, `-devtools`,
   and the internal `-update-restart`.
2. Resolve the app-data folder (`%LOCALAPPDATA%\eGNnet` on Windows, `~/.egnnet` on Linux,
   `~/Library/Application Support/eGNnet` on macOS) and the database path inside it.
3. **Single instance:** claim the TCP port first. If the port is taken and `GET /api/version`
   answers, another eGNnet is already running, so the new process brings that window forward
   (Windows: `FindWindow` on the "eGNnet" window) or opens a browser tab, then exits.
4. Open SQLite and run `migrate()` (schema, column additions, seed data, data fixes; see
   [database.md §6](database.md#6-migrations-and-seeding)).
5. Start the operational logger (`applog.go`) and its daily retention sweep.
6. Build the `Server`, start the backup scheduler, start serving HTTP.
7. Start the update checker in the background.
8. Show the UI (`runUI`). On Windows this blocks in the Win32 message loop until the window is
   closed; closing the window shuts the server down and exits.

### 3.2 UI shell

| Platform | Shell | Notes |
|---|---|---|
| Windows | Native Win32 window hosting WebView2 through the pure-Go `jchv/go-webview2` binding | Context menu, dev tools, reload and back/forward shortcuts disabled (unless `-devtools`). WebView2 user data in `<app-data>\WebView2`. Built with `-H=windowsgui`, so there is no console window. Icon, DPI manifest and version info come from `rsrc_windows_amd64.syso`. |
| Windows without WebView2 | Default browser | eGNnet explains, offers Microsoft's WebView2 download page and opens the browser so work is not blocked. `-browser` forces this mode. |
| Linux / macOS | Default browser | Runs until Ctrl+C / SIGTERM. |

The UI is always the same local web app; the shell only decides where it is displayed.

### 3.3 Backend

The backend is a single Go `main` package. `server.go` registers every route on a standard
`http.ServeMux` (Go 1.22+ method and path patterns such as `GET /api/households/{id}`). Each
functional module lives in its own file:

| File | Responsibility |
|---|---|
| `main.go` | Flags, app-data folder, single-instance check, start-up and shutdown, restart after update |
| `server.go` | `Server` struct, route table, SPA file serving, auth and logging middleware, JSON helpers |
| `auth.go` | `GET /api/config`, first-run setup, login/logout, `/api/me`, active division (workspace) |
| `officers.go` | Officer details, password change, recovery key and "Forgot password?" reset, officer handover and its printable record |
| `restore.go` | Restore from a backup zip: first-run restore on a new PC and restore from Settings |
| `db.go` | Open SQLite, `migrate()`, seeding, UUID generator, `audit()` helper |
| `divisions_migrate.go` | Versioned load of the national division list and clean-up of the v0.1 sample rows |
| `gnnumbers.go` | Sorting by traditional GN number (`645`, `621A`, `J 212`) |
| `handlers.go` | Admin hierarchy, lookups, dashboard stats, household list/search/CRUD, housing upsert |
| `members_welfare.go` | Members, member flags, welfare enrolments, i18n JSON endpoint |
| `photos.go` | Member photo upload/serve/delete (files on disk) |
| `assets.go` | The 13 household child collections (land, crops, livestock, vehicles, loans...) and finance |
| `mydivisions.go` | Add/end an officer's division assignments, edit a division's GN number |
| `filter.go` | Criteria filter engine, saved filters, CSV export and printable filter report |
| `reports.go` | Printable household and division reports (server-rendered HTML) |
| `exits.go` | Deaths and departures: record / edit / undo / moved back, register for a period with totals, CSV and printout |
| `documents.go` | Document reports register, pictures, requester search, printable register |
| `inventory.go`, `inventory_assets.go` | Office inventory: consumable stock movements; fixed-asset units and their history |
| `diary.go` | Work diary entries |
| `transfers.go` | Transfer-of-work log |
| `issues.go` | In-app issue reports and diagnostics snapshot, email composition |
| `applog.go`, `adminlog.go` | Operational log (DB table + rolling JSONL file), retention, log viewer/export endpoints |
| `backup.go`, `backup_handlers.go` | Daily backup job, retention, manual backup, download (restore is in `restore.go`) |
| `updater.go` | Update check, download + checksum verification, exe swap, restart |
| `buildinfo.go` | Build-time `appEnv` / `version` / `commit`, `GET /api/version` |
| `ui_windows.go`, `ui_other.go` | Platform UI shells |

There is no ORM. Handlers use `database/sql` directly, with two helpers: `queryMaps` (rows as
`[]map[string]any`, used for JSON responses) and `placeholders(n)`. Inserts and updates are
built from **per-table whitelists** of column names (`householdFields`, `memberFields`,
`assetCollections` ...); only whitelisted keys from the JSON body reach SQL, and all values are
bound as parameters.

### 3.4 Frontend

`internal/web/` is a vanilla-JavaScript single-page app with **no build step** and no external
CDN: `index.html`, one `app.js`, one `styles.css` and the three language files
`i18n/en.json`, `si.json`, `ta.json` (469 keys each).

- **State and navigation:** one `state` object holds the language, labels, lookups, the signed-in
  user, the officer's divisions and the current view. `renderCurrent()` switches between the
  views Dashboard, Households, Household detail, Inventory, Work diary, Work transfers, Document
  reports and Settings. There is no URL router; reloading returns to the dashboard.
- **API access:** a small `api(method, path, body)` wrapper around `fetch` sends JSON and relies
  on the session cookie.
- **Rendering:** views are built as template strings; every value is passed through `esc()`
  before it goes into HTML.
- **Localisation:** `t(key)` reads the loaded language file. Dropdowns call `options(category)`,
  which uses the lookups loaded from `/api/lookups?lang=`. Retired options are hidden from data
  entry but still show their label on records that use them. Division names come from the
  database (`name_en`/`name_si`/`name_ta`), not from the language files.
- **Printing:** reports and exports open server-rendered pages (`/report/...`, `/export/...`).

### 3.5 Request flow example

```mermaid
sequenceDiagram
  participant UI as app.js
  participant S as net/http mux
  participant A as auth middleware
  participant H as handleHouseholdCreate
  participant D as SQLite
  UI->>S: POST /api/households (JSON, egnnet_session cookie)
  S->>A: route match
  A->>A: look up session token in memory, check expiry
  A->>H: request + session in context
  H->>D: officer's current assignments
  H->>H: reject (403) if gn_division_id is not assigned
  H->>D: INSERT household (whitelisted columns), INSERT housing
  H->>D: INSERT audit_log (create)
  H-->>UI: 200 {"id": "<uuid>"}
```

---

## 4. Security and access model

| Aspect | Implementation |
|---|---|
| Network exposure | Listens on `127.0.0.1` only by default. Changing `-addr` to a LAN address would expose it and is not a supported set-up. |
| Accounts | The first-run setup creates the first officer and login; each officer handover can add the next officer's login. Passwords (4+ characters) and recovery keys are hashed with bcrypt (default cost). Setup refuses to run again once complete. |
| Password recovery | The officer creates a one-time recovery key (16 characters, shown once, kept by the DS office). `POST /api/password-reset` (public, the sign-in screen's "Forgot password?") takes username + key + new password; 5 failed attempts per username lock it for 15 minutes; a successful reset uses the key up and ends that user's sessions. The UI reminds the officer until a key exists. |
| Sessions | Random 192-bit token in an `HttpOnly`, `SameSite=Lax` cookie `egnnet_session`, valid 12 hours. Sessions live in memory, so restarting the app signs the officer out. |
| Authorisation | Every non-public route is wrapped in `s.auth`. There is one role in practice (`gn_officer`); the officer is also the administrator of their install, so Settings endpoints need only a signed-in user. `role`, `scope_level` and `scope_id` on `app_user` are reserved for the central tier. |
| Division scope | Officers are linked to GN divisions through `officer_assignment`. Lists, stats, filters, reports, inventory, diary, transfers and documents are limited to the **active division** (the "workspace"), or to all current assignments when none is chosen. Creating a household, deleting a household and the office registers check that the division is assigned. A handover only moves divisions the outgoing officer holds. |
| Sensitive actions | Handover, restore in Settings and creating a recovery key need the signed-in officer's password again; a handover to an officer already on the PC also needs that officer's password. |
| Public endpoints | Only config, version, setup, login/logout, `/api/me`, i18n, the division lists, `POST /api/password-reset`, and `POST /api/restore` (refused once setup is done). `/report/handover/{id}` accepts a session or a one-hour print token (so the outgoing officer can print right after being signed out). |
| SQL injection | Values are always bound parameters. Column and table names come from fixed whitelists in code (asset collections, filter field registry), never from requests. |
| XSS | The SPA escapes every value with `esc()`; server-rendered reports escape with `html.EscapeString`. |
| Uploads | Photos are limited to JPEG, PNG or WebP (sniffed), at most 5 MiB; files are stored under generated names; paths are reduced with `filepath.Base`. Up to 30 pictures per document report. Backup zips for restore are limited to 4 GiB and only restore into the known picture folders. |
| Logging | `app_log` and `logs/app.log` record user, action and a short detail. Request bodies and citizen data are never logged; 5xx responses log only method, path (UUIDs) and status. |
| Updates | Downloads only from the project's GitHub releases over HTTPS, verified against `SHA256SUMS.txt` before the exe is swapped. Nothing installs without the officer's approval. |
| Data at rest | The database is a plain SQLite file in the user's profile. Encryption at rest is left to Windows (BitLocker). |

**Known gaps** (acceptable for a single-officer desktop install, to close before any multi-user
or central deployment):

- Record-level endpoints that take a household, member or asset ID (get/update household,
  member and welfare CRUD, asset collections) do not re-check that the record's division is
  assigned to the officer.
- Most `audit_log` rows record the action and the record, but not a before/after diff.
- `audit_log` rows older than the log retention window (default 180 days) are pruned with the
  operational log, so the audit trail is not a permanent history.

---

## 5. Cross-cutting features

### 5.1 Workspace (active division)

An officer can be assigned to several GN divisions. After login, an officer with one division
works in it directly; an officer with several picks one (workspace picker) and can switch from
the top-bar chip. The choice is kept in `app_user.active_division_id` and in the session
(`session.activeDivision`). `scopedDivisions()` returns the active division for every read.
Divisions can be added or ended later from **Settings → My GN divisions** (`mydivisions.go`).
Ending a division sets `is_current=0` and `end_date`; the records stay.

### 5.2 Localisation

- UI text: `internal/web/i18n/{en,si,ta}.json`, served by `GET /api/i18n/{lang}` and also read
  by the server-rendered reports.
- Coded values: `lookup_option.name_en/name_si/name_ta`; `GET /api/lookups?lang=` returns the
  requested language, falling back to English when a label is empty.
- Admin hierarchy and welfare programmes carry their own `name_en/si/ta` columns.
- Labels follow the official forms (DCS Census 2024 Form F3 wording for citizen attributes).

### 5.3 Search and criteria filter

- **Quick search** (`GET /api/households?q=`): head name, household number, and any member's
  English or Sinhala name or NIC, plus a village filter. Capped at 500 rows.
- **Advanced criteria filter** (`filter.go`): the UI builds a list of conditions with
  match all/any; the server turns them into SQL from a fixed registry of 33 fields at household
  or person level (age from DOB, gender, religion, education, employment, pension, member flags,
  village, income bracket, income sources, welfare programme and number, housing materials,
  water, electricity, vehicles...). Ordinal lookups such as income bracket support ranges.
  Results list at household or person level, export to **CSV** (`/export/filter.csv`, UTF-8
  with BOM for Excel) or a printable page (`/report/filter`), and can be saved per user
  (`saved_filter`).
- Performance relies on indexes on every household child table (see
  [database.md §5](database.md#5-indexes)); a test guards the query plans. SQLite FTS was
  considered and deliberately not used.

### 5.4 Reports and printing

Reports are rendered on the server as self-contained A4 HTML pages with a print stylesheet; the
officer prints them or uses the browser's **Save as PDF**. This keeps the binary free of a PDF
engine and lets the browser shape Sinhala and Tamil text correctly. Reports:

| Route | Content |
|---|---|
| `/report/household/{id}` | Full household form with members, welfare and assets |
| `/report/division/{id}` | Division summary (dashboard print) |
| `/report/filter` | Result of a criteria filter |
| `/report/documents` | Document register for a date range |
| `/report/document/{id}` | One document record with its pictures |
| `/report/handover/{id}` | Officer handover record with both officers' accepted statements and signature lines |

Every report takes `?lang=en|si|ta` (default: the install's default language).

### 5.5 Files on disk (app-data folder)

```
%LOCALAPPDATA%\eGNnet\            (Linux: ~/.egnnet/)
├── eGNnet.db                     SQLite database (all records)
├── photos\<member-id>.<ext>      member photos (member.photo_path = file name)
├── documents\<report-id>\...     pictures attached to document reports
├── logs\app.log                  current operational log segment (JSONL)
├── logs\app-<timestamp>.log.gz   rotated segments (>5 MiB), pruned by retention
├── backups\eGNnet-backup-<stamp>.zip   daily backups (folder configurable)
└── WebView2\                     WebView2 browser profile (Windows)
```

The program itself is installed separately (`%LOCALAPPDATA%\Programs\eGNnet\eGNnet.exe` by the
installer). Uninstalling never removes the app-data folder.

### 5.6 Background jobs

| Job | Schedule | What it does |
|---|---|---|
| Backup (`backup.go`) | First run of the day, then checked hourly (also before a restore) | `VACUUM INTO` a consistent snapshot, zip it with `photos/` and `documents/` to a temp file, rename into place. Then grandfather-father-son retention: keep newest per day for 7 days, per week for 4 weeks, per month for 6 months (configurable), plus anything from the last 24 hours. Only files named like eGNnet backups are ever deleted. |
| Log retention (`applog.go`) | Daily sweep | Deletes `app_log` and `audit_log` rows and rotated log files older than `log_retention_days` (default 180). |
| Update check (`updater.go`) | 20 s after start, then every 6 h (can be turned off) | Queries GitHub for the newest build of this binary's channel and shows a banner. |

### 5.7 In-app updates

```mermaid
stateDiagram-v2
  [*] --> idle
  idle --> checking: timer / Check now
  checking --> up_to_date
  checking --> available: newer release
  available --> downloading: officer clicks Update now
  downloading --> ready: SHA-256 matches, exe swapped
  downloading --> failed: download or checksum error (nothing changed)
  ready --> restarting: Restart now
  ready --> [*]: Later (new version starts next time)
  restarting --> [*]: new exe started, old process exits
```

- **Channels:** production builds (`env=prod`) follow the latest versioned release; dev builds
  follow the rolling `dev` pre-release. Local builds without release ldflags never update.
- **Swap:** the new binary is downloaded next to the running exe, checked against
  `SHA256SUMS.txt`, the running exe is renamed to `*.old` (Windows allows renaming a running
  exe) and the new file takes its name. `*.old` is removed on the next start.
- **Restart:** the server stops, backups finish, the database closes, the new exe starts with
  `-update-restart` (it waits up to 30 s for the port) and the old process exits.
- If the exe folder is not writable, the app links to the release page instead.
- `EGNNET_UPDATE_API` points the updater at a fake GitHub API for testing.

### 5.8 Issue reporting

Officers report bugs, suggestions and questions from Settings. Each report is stored in
`issue_report` with a diagnostics block (version, commit, environment, OS and recent
operational-log lines; never citizen data). The app then opens a pre-addressed email (to the
configured group, `app_config.issue_email`) in the officer's own mail client, or lets them copy
it. `github_issue_number` and `synced` are reserved for a future mailbox-to-GitHub automation.

### 5.9 Officer accounts and handover

The records on a PC belong to the GN division, not to the officer. **Settings → Officer
handover** moves some or all of the officer's divisions to the next officer, with both officers
at the computer:

1. The outgoing officer picks the divisions, date (today or earlier) and reason (retirement,
   transfer, promotion, leave, other) and confirms with their password.
2. The incoming officer is either a **new officer** (name, NIC, contact, username, password; a
   login and a recovery key are created for them) or an **officer already on this PC** (an
   acting officer, or one coming back), who confirms with their own password.
3. Both officers tick every acceptance statement (wording in the i18n files as
   `handover_ack_<code>`; the server checks the codes).
4. In one transaction: assignments end and start on the handover date, a completed
   `work_transfer` is written per division, and an `officer_handover` row is saved.
5. On a **full** handover the outgoing officer is signed out and their login switched off; their
   officer row and history remain. A one-hour print token lets them print the handover record
   straight away. The register (`GET /api/handover/register`) lists past handovers, and
   `GET /api/handover/history` shows who held each division and when.

Officers can also correct their own details (`PUT /api/officer/me`), change their password and
create a recovery key from Settings.

### 5.10 Restore from a backup

`restore.go` restores a backup zip either on the first-run screen of a new PC (moving to a new
computer) or from **Settings → Backups** on a PC in use (password confirmation and a safety
backup first). The backup database is attached and its rows copied into the live database table
by table, using the columns both have, so older backups restore into newer versions; then
`migrate()` runs and every session ends. See [database.md](database.md#backup-and-restore).

---

## 6. Build, packaging and release

```mermaid
flowchart LR
  F["feature branch"] -->|PR| DEV["dev"]
  DEV -->|"push: prerelease.yml"| PRE["Rolling 'dev' pre-release<br/>eGNnet.exe, linux binary,<br/>eGNnet-Setup-dev.exe, SHA256SUMS"]
  DEV -->|PR| MAIN["main"]
  MAIN -->|"push: release.yml"| REL["Release vVERSION-build.N<br/>eGNnet-Setup-version.exe, eGNnet.exe,<br/>egnnet-linux-amd64, SHA256SUMS"]
  PR["every PR: build.yml"] --> CHK["vet + build win/linux,<br/>Windows smoke test,<br/>installer build + install test"]
```

- Version: the `VERSION` file; build metadata is injected with
  `-ldflags "-X main.appEnv=... -X main.version=... -X main.commit=..."`.
- Windows resources (`rsrc_windows_amd64.syso`) are regenerated by CI from `winres/icon.png`
  with `go run ./tools/genwinres` so the file version matches the release.
- Installer: Inno Setup 6 script `installer/eGNnet.iss`, per-user install (no admin rights),
  Start-menu and optional desktop shortcut, uninstaller, closes a running eGNnet before
  upgrading, warns if WebView2 is missing. The installer ships only the exe; the database is
  created and seeded on first start.

Details: [tech-stack.md](tech-stack.md).

---

## 7. Future: central tier (not built)

The local data model is ready for a later roll-up to a Divisional Secretariat or district
server: every record has a UUID, timestamps and a soft-delete marker, and changes go through the
audit log.

```mermaid
flowchart TB
  subgraph GN["GN offices (many)"]
    G1[("eGNnet + SQLite")]
    G2[("eGNnet + SQLite")]
  end
  subgraph CT["Central (Divisional Secretariat)"]
    API2["Sync API: HTTPS + per-office credential"]
    CDB[("Central database")]
    PORTAL["DS / district / province views"]
  end
  G1 -- "rows changed since last watermark" --> API2
  G2 --> API2
  API2 --> CDB --> PORTAL
```

Intended approach:

- **Push:** each office keeps a watermark and sends rows changed since it (by `updated_at`,
  including soft-deleted rows). The centre upserts by UUID, so a repeated or interrupted sync is
  harmless.
- **Ownership:** each office is the only writer for its own divisions, so the centre is a
  read/roll-up model and conflicts are rare by design.
- **Pull:** officer PCs are not reachable from outside, so central requests wait for the next
  check-in.
- **Security:** TLS, a per-office credential that only authorises that office's divisions.
- **Before building it:** close the known gaps in §4 (record-level division checks, audit diffs,
  audit retention vs. watermarks), and use the reserved `app_user.role/scope_level/scope_id`
  columns for central roles.
