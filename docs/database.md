# eGNnet — Database design

_Technical reference for the eGNnet data model, as built (v0.4.3). The authoritative definition
is [`internal/db/schema.sql`](../internal/db/schema.sql) plus the column additions in
[`db.go`](../db.go) `migrate()`. Mermaid diagrams render on GitHub._

Related documents: [Architecture](architecture.md) · [Tech stack](tech-stack.md)

---

## 1. Overview

- **Engine:** SQLite 3, embedded through the pure-Go driver `modernc.org/sqlite` (no CGO, no DLL).
- **Location:** one file, `eGNnet.db`, in the app-data folder (`%LOCALAPPDATA%\eGNnet\` on
  Windows, `~/.egnnet/` on Linux). `-db <path>` overrides it.
- **Size of the model:** 45 tables in ten groups. The household form alone is 22 tables (one
  household with housing, members and 13 kinds of child records).
- **Reference data shipped:** 9 provinces, 25 districts, 340 DS divisions, 14,020 GN divisions
  (13,945 with their traditional GN number), 239 coded options in 39 categories, 4 welfare
  programmes.
- **Connection settings:** `foreign_keys(1)`, `busy_timeout(5000)`, and a single open connection
  (`SetMaxOpenConns(1)`) so writes are serialised and "database is locked" cannot occur within
  the app.

## 2. Conventions

| Convention | Rule |
|---|---|
| Primary keys | `id TEXT` holding a random UUID v4 (`newID()` in `db.go`). Reference data uses readable, stable IDs instead (see §6.3). `app_config` is a single row with `id = 1`. |
| Types | UUIDs and codes as `TEXT`; booleans as `INTEGER` 0/1; dates as ISO `TEXT` (`YYYY-MM-DD`); timestamps as ISO-8601 UTC `TEXT` (`2026-12-20T09:15:00Z`); money and areas as `REAL`. |
| Timestamps | Transactional tables carry `created_at` and `updated_at` (set by the handlers, not by triggers). |
| Soft delete | Transactional tables carry `deleted_at`. A delete sets it; every query filters `deleted_at IS NULL`. Children of a deleted household are not touched; they become unreachable through it. |
| Append-only tables | Movement and history tables (`inventory_txn`, `inventory_asset_event`, `audit_log`, `app_log`, `document_report_photo`) have only `created_at`. |
| Coded values | Dropdown fields store the `code` of a `lookup_option` row (e.g. `wall_type = 'brick'`), never a label. Columns note their lookup category in schema comments (`-- lookup: wall_type`). There is no FK to `lookup_option`; codes are validated by the UI's dropdowns. |
| Division scope | Every record belongs, directly or through its household, to one `gn_division`. Office registers (`inventory_item`, `diary_entry`, `work_transfer`, `document_report`) carry `gn_division_id` themselves. |
| Who did it | `user_id` columns hold the `app_user.id` that recorded a row; `household.surveyed_by` holds the `officer.id`. |
| Files | Photos and pictures are stored as files; the DB keeps only the file name (`member.photo_path`, `document_report_photo.file_name`). |
| No citizen data in logs | `app_log` holds actors and actions only. |

## 3. Entity-relationship diagrams

### 3.1 Overview

```mermaid
erDiagram
  PROVINCE ||--o{ DISTRICT : contains
  DISTRICT ||--o{ DS_DIVISION : contains
  DS_DIVISION ||--o{ GN_DIVISION : contains
  OFFICER ||--o{ OFFICER_ASSIGNMENT : holds
  GN_DIVISION ||--o{ OFFICER_ASSIGNMENT : staffed_by
  OFFICER ||--o| APP_USER : signs_in_as
  GN_DIVISION ||--o{ HOUSEHOLD : scopes
  HOUSEHOLD ||--o{ MEMBER : includes
  HOUSEHOLD ||--o| HOUSING : has
  HOUSEHOLD ||--o{ HOUSEHOLD_CHILD_TABLES : "land, assets, economy, welfare"
  GN_DIVISION ||--o{ OFFICE_REGISTERS : "inventory, diary, transfers, documents"
  MEMBER ||--o{ DOCUMENT_REPORT : requested
  APP_USER ||--o{ SAVED_FILTER : owns
```

### 3.2 Administration and access

```mermaid
erDiagram
  PROVINCE ||--o{ DISTRICT : contains
  DISTRICT ||--o{ DS_DIVISION : contains
  DS_DIVISION ||--o{ GN_DIVISION : contains
  GN_DIVISION ||--o{ OFFICER_ASSIGNMENT : staffed_by
  OFFICER ||--o{ OFFICER_ASSIGNMENT : holds
  OFFICER ||--o| APP_USER : signs_in_as
  APP_USER ||--o{ SAVED_FILTER : owns
  OFFICER |o--o{ OFFICER_HANDOVER : "hands over (from)"
  OFFICER |o--o{ OFFICER_HANDOVER : "takes over (to)"
  PROVINCE { text id PK
    text code
    text name_en
    text name_si
    text name_ta }
  DISTRICT { text id PK
    text province_id FK
    text name_en }
  DS_DIVISION { text id PK
    text district_id FK
    text name_en }
  GN_DIVISION { text id PK
    text ds_division_id FK
    text gn_code "MOHA LIFe code"
    text gn_no "traditional GN number"
    text name_en }
  OFFICER { text id PK
    text full_name
    text nic
    text contact
    text email }
  OFFICER_ASSIGNMENT { text id PK
    text officer_id FK
    text gn_division_id FK
    text start_date
    text end_date
    int is_current }
  APP_USER { text id PK
    text officer_id FK
    text username UK
    text password_hash
    text role
    text language_pref
    int is_active
    text active_division_id
    text recovery_hash }
  OFFICER_HANDOVER { text id PK
    text handover_date
    text from_officer_id FK
    text to_officer_id FK
    text reason
    text division_ids "JSON"
    text outgoing_accepted "JSON"
    text incoming_accepted "JSON" }
  SAVED_FILTER { text id PK
    text user_id FK
    text name
    text spec "JSON" }
```

Officer to division is a **many-to-many dated assignment**: one officer can hold several
current divisions, ending a division is `is_current = 0` plus `end_date`, and the posting
history stays. `app_user.active_division_id` remembers the last workspace.

**Officer handover** (v0.4.3) moves divisions from one officer to the next in one transaction:
the outgoing officer's assignments for those divisions end on the handover date and the
incoming officer's start on the same date; a new `officer` and `app_user` are created for a new
officer (or an existing login is reused, and switched back on for an officer who returns); one
completed `work_transfer` row is added per division; and an `officer_handover` row records the
reason, the divisions (ids and names as they were), and the acceptance statement codes both
officers ticked. When every division is handed over, the outgoing login is switched off
(`is_active = 0`) but kept, so the diary, transfers and audit log still show who did what.

**Passwords.** `password_hash` and `recovery_hash` are bcrypt hashes. The recovery key is a
one-time 16-character key (no look-alike characters) shown once to the officer, to be kept by the
Divisional Secretariat; a reset with it clears `recovery_hash`, so a new key must be created.

### 3.3 Household, housing, members and welfare

```mermaid
erDiagram
  GN_DIVISION ||--o{ HOUSEHOLD : scopes
  HOUSEHOLD ||--o| HOUSING : has
  HOUSEHOLD ||--o{ HOUSEHOLD_SERVICE : subscribes
  HOUSEHOLD ||--o{ MEMBER : includes
  HOUSEHOLD ||--o{ HOUSEHOLD_EVENT : logs
  HOUSEHOLD ||--o{ WELFARE_ENROLMENT : enrolled_in
  WELFARE_PROGRAM ||--o{ WELFARE_ENROLMENT : covers
  MEMBER |o--o{ WELFARE_ENROLMENT : for_member
  MEMBER ||--o{ MEMBER_FLAG : tagged
  MEMBER ||--o{ MEMBER_EXIT : "died or left"
  MEMBER |o--o{ HOUSEHOLD_EVENT : about
  HOUSEHOLD { text id PK
    text gn_division_id FK
    text household_number
    text village
    text head_name
    text phone_mobile
    int members_total
    real gps_lat
    real gps_lng
    text surveyed_by FK }
  HOUSING { text id PK
    text household_id FK,UK
    text plot_ownership
    text house_type
    text wall_type
    text roof_type
    text floor_type
    text toilet_type
    text drinking_water
    int has_electricity
    text cooking_fuel }
  HOUSEHOLD_SERVICE { text id PK
    text household_id FK
    text service_type }
  MEMBER { text id PK
    text household_id FK
    text full_name_en
    text full_name_si
    text relationship_to_head
    int is_head
    text nic
    text dob
    text gender
    text education_level
    text employment_type
    text pension_no
    text photo_path }
  MEMBER_FLAG { text id PK
    text member_id FK
    text flag_type }
  HOUSEHOLD_EVENT { text id PK
    text household_id FK
    text member_id FK
    text event_type
    text event_date }
  WELFARE_PROGRAM { text id PK
    text code
    text name_en
    int active }
  WELFARE_ENROLMENT { text id PK
    text household_id FK
    text member_id FK
    text program_id FK
    text beneficiary_ref
    real amount
    text status }
```

- Special categories (pregnant, lactating, disabled, chronically ill, elderly, abroad) are
  `member_flag` rows, so a member can have several.
- A person who dies or stops being a resident gets a `member_exit` row (reason, date, details) and
  `member.status` changes from `active` to that reason. Every list, count, export and report of
  current residents filters on `status = 'active'`; a household whose members have all died or left
  is left out too (`occupiedSQL` in `exits.go`). Moving back sets `return_date` and makes the person
  `active` again, so each departure still counts in its own period. Undo soft-deletes the row.
- `household_event` (birth or death noted on the paper form) is not used by the app yet.
- Welfare schemes are data, not code: `welfare_program` lists them (Aswesuma, elderly,
  disability and kidney-patient allowances are seeded) and `welfare_enrolment` links a household,
  optionally one member, to a programme with the scheme's own reference number. Bank account
  numbers are deliberately not stored.

### 3.4 Land, assets and economy (household children)

```mermaid
erDiagram
  HOUSEHOLD ||--o{ LAND_HOLDING : owns
  HOUSEHOLD ||--o{ LAND_CROP : grows
  HOUSEHOLD ||--o{ PADDY_CULTIVATION : cultivates
  HOUSEHOLD ||--o{ LIVESTOCK : keeps
  HOUSEHOLD ||--o{ POULTRY : keeps
  HOUSEHOLD ||--o{ APPLIANCE : owns
  HOUSEHOLD ||--o{ VEHICLE : owns
  HOUSEHOLD ||--o{ EQUIPMENT : owns
  HOUSEHOLD ||--o{ PERMIT : holds
  MEMBER |o--o{ PERMIT : holder
  HOUSEHOLD ||--o{ LOAN : holds
  HOUSEHOLD ||--o{ STATE_AID : received
  HOUSEHOLD ||--o| HOUSEHOLD_FINANCE : summary
  HOUSEHOLD ||--o{ INCOME_SOURCE : earns_from
  HOUSEHOLD ||--o{ MONTHLY_EXPENSE : spends
  LAND_HOLDING { text land_class
    text tenure_type
    int acres
    int roods
    real perches }
  LAND_CROP { text crop_type
    text extent_or_trees }
  PADDY_CULTIVATION { text season
    text extent }
  LIVESTOCK { text animal_type
    int count }
  POULTRY { text poultry_type
    int count }
  APPLIANCE { text appliance_type
    int count }
  VEHICLE { text vehicle_type
    text registration_no
    int income_use }
  EQUIPMENT { text equipment_type
    int income_use }
  PERMIT { text permit_type
    text permit_no
    text valid_until }
  LOAN { int is_microfinance
    text provider }
  STATE_AID { text project
    int year
    text progress }
  HOUSEHOLD_FINANCE { text monthly_income_bracket }
  INCOME_SOURCE { text source_type }
  MONTHLY_EXPENSE { text category
    real amount }
```

All 13 collections are edited through one generic API (`assets.go`):
`POST /api/households/{id}/assets/{collection}`, `PUT/DELETE /api/assets/{collection}/{id}`,
with a per-collection column whitelist. `household_finance` is one row per household
(`PUT /api/households/{id}/finance`). Land and vehicles belong to the household, not to a person.

### 3.5 Office registers

```mermaid
erDiagram
  GN_DIVISION ||--o{ INVENTORY_ITEM : stocks
  INVENTORY_ITEM ||--o{ INVENTORY_TXN : "movements (consumables)"
  INVENTORY_ITEM ||--o{ INVENTORY_ASSET : "units (fixed assets)"
  INVENTORY_ASSET ||--o{ INVENTORY_ASSET_EVENT : history
  GN_DIVISION ||--o{ DIARY_ENTRY : logs
  GN_DIVISION ||--o{ WORK_TRANSFER : hands_over
  GN_DIVISION ||--o{ DOCUMENT_REPORT : issues
  MEMBER |o--o{ DOCUMENT_REPORT : requester
  DOCUMENT_REPORT ||--o{ DOCUMENT_REPORT_PHOTO : pictures
  INVENTORY_ITEM { text id PK
    text gn_division_id FK
    text item_kind "consumable | asset"
    text name
    real quantity
    real min_quantity }
  INVENTORY_TXN { text id PK
    text item_id FK
    text txn_type "in | out | adjust"
    real quantity
    real balance_after }
  INVENTORY_ASSET { text id PK
    text item_id FK
    text asset_tag
    text condition
    text status
    real value }
  INVENTORY_ASSET_EVENT { text id PK
    text asset_id FK
    text event_type
    text detail }
  DIARY_ENTRY { text id PK
    text entry_date
    text category
    text title }
  WORK_TRANSFER { text id PK
    text transfer_date
    text from_officer
    text to_officer
    text status }
  DOCUMENT_REPORT { text id PK
    text doc_type
    text reference_no
    text status
    text requester_member_id FK
    text requester_name
    text requester_nic }
  DOCUMENT_REPORT_PHOTO { text id PK
    text report_id FK
    text kind
    text file_name }
```

- **Inventory, two kinds of item.** A *consumable* (paper, bulbs) has a running `quantity` that
  changes only through `inventory_txn` rows; each movement stores `balance_after`, so the
  history and the balance always agree, and `min_quantity` drives the LOW badge. An *asset*
  (cupboard, computer) has one `inventory_asset` row per physical unit with its tag (`A-0001`
  style, next free tag per division), condition, status and location; the item's `quantity` is
  the number of units not disposed. Changes to a unit are written to `inventory_asset_event`
  automatically; officers can add events by hand. A unit that leaves the office is marked
  `status = 'disposed'`; `deleted_at` is only for data-entry mistakes.
- **Document reports** copy the requester's name, NIC and address onto the record even when it is
  linked to a member, so the register stays readable if the member record changes.
- `work_transfer.from_officer/to_officer` are free text because an incoming officer may not be a
  user of this install.

### 3.6 Reference data and system tables

```mermaid
erDiagram
  LOOKUP_OPTION { text id PK
    text category
    text code
    text name_en
    text name_si
    text name_ta
    int sort_order
    int active }
  APP_CONFIG { int id PK "always 1"
    int setup_complete
    text default_language
    int log_retention_days
    int backup_enabled
    int update_check }
  AUDIT_LOG { text id PK
    text user_id
    text entity_table
    text entity_id
    text action
    text changes "JSON" }
  APP_LOG { text id PK
    text level
    text category
    text username
    text action
    text detail }
  ISSUE_REPORT { text id PK
    text report_type
    text title
    text status
    text diagnostics }
```

- `audit_log` is the per-record data-change trail (create / update / delete, with an optional
  JSON payload). `app_log` is the operational log (logins, admin actions, backups, updates,
  errors). They are kept apart on purpose.
- `ui_string` exists in the schema but is **not used**: UI text lives in the embedded JSON
  language files. It is kept as a reserved table.

---

## 4. Table reference

Generated from the schema of a freshly created database (`PRAGMA table_info`) with the comments
from `schema.sql`. "PK" = primary key, "FK" = foreign key. Columns added after v0.1 are created
by `migrate()` on older databases.

### A. Administrative hierarchy


#### `province`

Province (9). Trilingual names.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `code` | TEXT |  |  |
| `name_en` | TEXT | NOT NULL |  |
| `name_si` | TEXT |  |  |
| `name_ta` | TEXT |  |  |

#### `district`

District (25), child of a province.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `province_id` | TEXT | FK → province.id, NOT NULL |  |
| `code` | TEXT |  |  |
| `name_en` | TEXT | NOT NULL |  |
| `name_si` | TEXT |  |  |
| `name_ta` | TEXT |  |  |

#### `ds_division`

Divisional Secretariat division (340), child of a district.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `district_id` | TEXT | FK → district.id, NOT NULL |  |
| `code` | TEXT |  |  |
| `name_en` | TEXT | NOT NULL |  |
| `name_si` | TEXT |  |  |
| `name_ta` | TEXT |  |  |

#### `gn_division`

Grama Niladhari division (14,020), child of a DS division. `gn_code` is the MOHA LIFe code; `gn_no` is the traditional GN number officers use (seeded from `gn_numbers.csv`, editable in Settings).

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `ds_division_id` | TEXT | FK → ds_division.id, NOT NULL |  |
| `gn_code` | TEXT |  | MOHA LIFe code, e.g. 2-1-12-200 (stable internal reference) |
| `gn_no` | TEXT |  | traditional / gazetted GN number officers use, e.g. 645 |
| `name_en` | TEXT | NOT NULL |  |
| `name_si` | TEXT |  |  |
| `name_ta` | TEXT |  |  |

### B. Officers, users and access


#### `officer`

A GN officer (the person). Created by first-run setup.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `full_name` | TEXT | NOT NULL |  |
| `nic` | TEXT |  |  |
| `contact` | TEXT |  |  |
| `email` | TEXT |  |  |
| `photo_path` | TEXT |  |  |
| `started_date` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `officer_assignment`

Dated link between an officer and a GN division they serve. Several can be current at once.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `officer_id` | TEXT | FK → officer.id, NOT NULL |  |
| `gn_division_id` | TEXT | FK → gn_division.id, NOT NULL |  |
| `start_date` | TEXT |  |  |
| `end_date` | TEXT |  |  |
| `is_current` | INTEGER | NOT NULL, default 1 |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `app_user`

Login account. One per officer; a handover adds the incoming officer's login and switches the outgoing one off (`is_active = 0`). `recovery_hash`, `recovery_created_at` and `password_changed_at` are added by `migrate()`. `role`/`scope_level`/`scope_id` are reserved for the central tier.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `officer_id` | TEXT | FK → officer.id |  |
| `username` | TEXT | NOT NULL, UNIQUE |  |
| `password_hash` | TEXT | NOT NULL |  |
| `role` | TEXT | NOT NULL, default 'gn_officer' | gn_officer \| ds_admin \| district_admin \| province_admin \| super_admin |
| `scope_level` | TEXT |  | gn \| ds \| district \| province \| national |
| `scope_id` | TEXT |  |  |
| `language_pref` | TEXT | NOT NULL, default 'en' |  |
| `is_active` | INTEGER | NOT NULL, default 1 |  |
| `active_division_id` | TEXT |  | last-used workspace (GN division); re-selected on login |
| `last_login` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |
| `recovery_hash` | TEXT |  |  |
| `recovery_created_at` | TEXT |  |  |
| `password_changed_at` | TEXT |  |  |

#### `officer_handover`

Register of officer handovers: which divisions passed from which officer to which, why, when, and the acceptance statements both officers ticked.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `handover_date` | TEXT | NOT NULL |  |
| `from_officer_id` | TEXT | FK → officer.id |  |
| `from_officer` | TEXT | NOT NULL |  |
| `to_officer_id` | TEXT | FK → officer.id |  |
| `to_officer` | TEXT | NOT NULL |  |
| `to_username` | TEXT |  |  |
| `reason` | TEXT | NOT NULL | retirement \| transfer \| promotion \| leave \| other |
| `reason_detail` | TEXT |  |  |
| `note` | TEXT |  |  |
| `division_ids` | TEXT | NOT NULL | JSON array of gn_division ids |
| `division_names` | TEXT |  | for display, as they were named at handover |
| `full_handover` | INTEGER | NOT NULL, default 0 | 1 = all the outgoing officer's divisions |
| `outgoing_accepted` | TEXT | NOT NULL | JSON array of accepted statement codes |
| `incoming_accepted` | TEXT | NOT NULL |  |
| `accepted_at` | TEXT | NOT NULL |  |
| `user_id` | TEXT |  | the outgoing officer's login, who recorded it |
| `created_at` | TEXT | NOT NULL |  |

#### `saved_filter`

A named criteria filter saved by a user; `spec` is the JSON sent to `POST /api/filter`.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `user_id` | TEXT | FK → app_user.id, NOT NULL |  |
| `name` | TEXT | NOT NULL |  |
| `spec` | TEXT | NOT NULL | JSON filterSpec (target, match, q, criteria) |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

### C. Household and housing


#### `household`

One household form. Address, contact, member counts, living arrangement, GPS, office file reference and survey details.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `gn_division_id` | TEXT | FK → gn_division.id, NOT NULL |  |
| `household_number` | TEXT |  |  |
| `village` | TEXT |  |  |
| `village_part` | TEXT |  |  |
| `road` | TEXT |  |  |
| `post_office` | TEXT |  |  |
| `address` | TEXT |  |  |
| `head_name` | TEXT |  |  |
| `phone_home` | TEXT |  |  |
| `phone_mobile` | TEXT |  |  |
| `members_female` | INTEGER |  |  |
| `members_male` | INTEGER |  |  |
| `members_total` | INTEGER |  |  |
| `family_units` | INTEGER |  |  |
| `living_arrangement` | TEXT |  | alone \| shared |
| `shared_with` | TEXT |  |  |
| `gps_lat` | REAL |  |  |
| `gps_lng` | REAL |  |  |
| `file_name` | TEXT |  |  |
| `file_code` | TEXT |  |  |
| `file_number` | TEXT |  |  |
| `surveyed_by` | TEXT | FK → officer.id |  |
| `survey_date` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `housing`

Housing section of the form, one row per household (`household_id` is unique): plot and house ownership, size, materials, sanitation, water, electricity, fuel, phones, access, garbage.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL, UNIQUE |  |
| `plot_ownership` | TEXT |  |  |
| `deed_no` | TEXT |  |  |
| `lot_no` | TEXT |  |  |
| `plot_acres` | INTEGER |  |  |
| `plot_roods` | INTEGER |  |  |
| `plot_perches` | REAL |  |  |
| `house_length` | REAL |  |  |
| `house_width` | REAL |  |  |
| `floor_area` | REAL |  |  |
| `room_count` | INTEGER |  |  |
| `year_built` | INTEGER |  |  |
| `year_occupied` | INTEGER |  |  |
| `house_ownership` | TEXT |  |  |
| `house_type` | TEXT |  |  |
| `wall_type` | TEXT |  |  |
| `roof_type` | TEXT |  |  |
| `floor_type` | TEXT |  |  |
| `toilet_type` | TEXT |  |  |
| `drinking_water` | TEXT |  |  |
| `other_water` | TEXT |  |  |
| `has_electricity` | INTEGER |  |  |
| `monthly_electricity_bill` | REAL |  |  |
| `no_power_alternative` | TEXT |  |  |
| `cooking_fuel` | TEXT |  |  |
| `telephone_fixed` | INTEGER |  |  |
| `mobile_normal` | INTEGER |  |  |
| `mobile_smart` | INTEGER |  |  |
| `access_road` | INTEGER |  |  |
| `vehicle_access` | INTEGER |  |  |
| `garbage_disposal` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `household_service`

Communication services the household has (one row per service).

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `service_type` | TEXT | NOT NULL | lookup: communication_service |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

### D. Members, life events and welfare


#### `member`

A person in the household: names (EN/SI), relationship, identity (NIC, passport), DOB/age, demographic attributes, education, occupation and employment, pension, contacts, photo file name.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `serial_no` | INTEGER |  |  |
| `full_name_en` | TEXT |  |  |
| `full_name_si` | TEXT |  |  |
| `relationship_to_head` | TEXT |  |  |
| `is_head` | INTEGER | NOT NULL, default 0 |  |
| `title` | TEXT |  |  |
| `nic` | TEXT |  |  |
| `passport_no` | TEXT |  |  |
| `dob` | TEXT |  |  |
| `age` | INTEGER |  |  |
| `gender` | TEXT |  |  |
| `civil_status` | TEXT |  |  |
| `ethnicity` | TEXT |  |  |
| `religion` | TEXT |  |  |
| `mother_language` | TEXT |  |  |
| `nationality` | TEXT |  |  |
| `residant_status` | TEXT |  |  |
| `birthplace` | TEXT |  |  |
| `education_level` | TEXT |  |  |
| `occupation` | TEXT |  |  |
| `occupation_detail` | TEXT |  |  |
| `job_status` | TEXT |  |  |
| `employment_type` | TEXT |  | lookup: employment_type |
| `pension_scheme` | TEXT |  | lookup: pension_scheme (pensioners) |
| `pension_no` | TEXT |  | Department of Pensions pension number |
| `mobile` | TEXT |  |  |
| `email` | TEXT |  |  |
| `photo_path` | TEXT |  |  |
| `status` | TEXT | NOT NULL, default 'active' | active \| the exit_reason they died or left for |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `member_flag`

Special category of a member (pregnant, lactating, disabled, chronically ill, elderly, abroad).

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `member_id` | TEXT | FK → member.id, NOT NULL |  |
| `flag_type` | TEXT | NOT NULL | lookup: member_flag |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `member_exit`

A death or departure: one row each time a person dies or stops being a resident of the division.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `member_id` | TEXT | FK → member.id, NOT NULL |  |
| `reason` | TEXT | NOT NULL | lookup: exit_reason |
| `reason_other` | TEXT |  | description when reason = other |
| `exit_date` | TEXT | NOT NULL | date of death / departure |
| `destination` | TEXT |  | where the person moved to |
| `reference_no` | TEXT |  | death certificate / transfer letter no. |
| `note` | TEXT |  |  |
| `return_date` | TEXT |  | set when the person moved back |
| `user_id` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  | entry undone (made by mistake) |

#### `household_event`

Birth or death recorded against a household.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `member_id` | TEXT | FK → member.id |  |
| `event_type` | TEXT | NOT NULL | birth \| death |
| `person_name` | TEXT |  |  |
| `event_date` | TEXT |  |  |
| `details` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `welfare_program`

A welfare scheme (configurable list).

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `code` | TEXT |  |  |
| `name_en` | TEXT | NOT NULL |  |
| `name_si` | TEXT |  |  |
| `name_ta` | TEXT |  |  |
| `active` | INTEGER | NOT NULL, default 1 |  |
| `started_date` | TEXT |  |  |
| `ended_date` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `welfare_enrolment`

A household's (optionally one member's) enrolment in a welfare programme.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `member_id` | TEXT | FK → member.id |  |
| `program_id` | TEXT | FK → welfare_program.id, NOT NULL |  |
| `beneficiary_ref` | TEXT |  | scheme's beneficiary / household reference no. |
| `amount` | REAL |  |  |
| `status` | TEXT |  | active \| suspended \| ended |
| `start_date` | TEXT |  |  |
| `end_date` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

### E. Land and agriculture


#### `land_holding`

A land parcel held by the household, with class, tenure and extent in acres/roods/perches.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `land_class` | TEXT |  | private_freehold \| state \| paddy |
| `tenure_type` | TEXT |  | deed \| reserved \| lrc \| unauthorized \| permit |
| `acres` | INTEGER |  |  |
| `roods` | INTEGER |  |  |
| `perches` | REAL |  |  |
| `is_main` | INTEGER | default 0 |  |
| `notes` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `land_crop`

A crop grown by the household.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `crop_type` | TEXT |  | lookup: crop_type |
| `extent_or_trees` | TEXT |  |  |
| `is_main` | INTEGER | default 0 |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `paddy_cultivation`

Paddy cultivation per season.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `season` | TEXT |  | yala \| maha |
| `extent` | TEXT |  |  |
| `method` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

### F. Household assets


#### `livestock`

Livestock kept, by type and count.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `animal_type` | TEXT |  | lookup: livestock_type |
| `count` | INTEGER |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `poultry`

Poultry kept, by type and count.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `poultry_type` | TEXT |  | lookup: poultry_type |
| `count` | INTEGER |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `appliance`

Household appliances, by type and count.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `appliance_type` | TEXT |  | lookup: appliance_type |
| `count` | INTEGER |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `vehicle`

Vehicles owned, with registration number and whether used for income.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `vehicle_type` | TEXT |  | lookup: vehicle_type |
| `registration_no` | TEXT |  |  |
| `count` | INTEGER | default 1 |  |
| `income_use` | INTEGER | default 0 |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `equipment`

Equipment/machinery owned, and whether used for income.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `equipment_type` | TEXT |  | lookup: equipment_type |
| `count` | INTEGER | default 1 |  |
| `income_use` | INTEGER | default 0 |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `permit`

Permits held (firearm, kithul tapping), optionally linked to a member.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `member_id` | TEXT | FK → member.id |  |
| `permit_type` | TEXT |  | firearm \| kithul |
| `permit_no` | TEXT |  |  |
| `holder_name` | TEXT |  |  |
| `valid_until` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

### G. Household economy


#### `household_finance`

Household income summary, one row per household (monthly income bracket).

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL, UNIQUE |  |
| `monthly_income_bracket` | TEXT |  | lookup: income_bracket |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `income_source`

Sources of household income (one row per source).

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `source_type` | TEXT |  | lookup: income_source |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `monthly_expense`

Monthly expenditure by category.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `category` | TEXT |  | food \| loans_savings \| education \| health \| other |
| `amount` | REAL |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `loan`

Loans held, with provider and micro-finance marker.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `is_microfinance` | INTEGER | default 0 |  |
| `provider` | TEXT |  | samurdhi_bank \| public_bank \| other |
| `details` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `state_aid`

State aid / development project assistance received.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `household_id` | TEXT | FK → household.id, NOT NULL |  |
| `project` | TEXT |  |  |
| `year` | INTEGER |  |  |
| `aid_item` | TEXT |  |  |
| `progress` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

### H. Office registers


#### `inventory_item`

Office inventory item, consumable or fixed asset, scoped to a division.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `gn_division_id` | TEXT | FK → gn_division.id, NOT NULL |  |
| `item_kind` | TEXT | NOT NULL, default 'consumable' | consumable \| asset |
| `name` | TEXT | NOT NULL |  |
| `category` | TEXT |  |  |
| `unit` | TEXT |  | pcs, box, kg, ... |
| `quantity` | REAL | NOT NULL, default 0 | running balance |
| `min_quantity` | REAL |  | optional reorder level |
| `notes` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `inventory_txn`

Stock movement of a consumable item (append-only).

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `item_id` | TEXT | FK → inventory_item.id, NOT NULL |  |
| `txn_type` | TEXT | NOT NULL | in \| out \| adjust |
| `quantity` | REAL | NOT NULL | positive magnitude entered |
| `balance_after` | REAL |  | running balance snapshot |
| `reference` | TEXT |  | GRN / issue note / ref |
| `note` | TEXT |  |  |
| `user_id` | TEXT |  |  |
| `txn_date` | TEXT |  | date of movement (user-set) |
| `created_at` | TEXT | NOT NULL |  |

#### `inventory_asset`

One physical unit of a fixed-asset item.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `item_id` | TEXT | FK → inventory_item.id, NOT NULL |  |
| `gn_division_id` | TEXT | FK → gn_division.id, NOT NULL |  |
| `asset_tag` | TEXT | NOT NULL | office asset / register number |
| `serial_no` | TEXT |  |  |
| `description` | TEXT |  | brand, model, colour, size |
| `location` | TEXT |  | room / where kept |
| `condition` | TEXT | NOT NULL, default 'good' | good \| fair \| needs_repair \| unusable |
| `status` | TEXT | NOT NULL, default 'in_use' | in_use \| in_store \| lent \| disposed |
| `acquired_date` | TEXT |  |  |
| `source` | TEXT |  | purchased \| ds_office \| donated \| other |
| `value` | REAL |  | purchase cost / value (LKR) |
| `disposed_date` | TEXT |  |  |
| `disposal_note` | TEXT |  |  |
| `notes` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  | only for data-entry mistakes; real removals are status=disposed |

#### `inventory_asset_event`

Life history of an asset unit (acquired, moved, condition, repaired, lent, returned, disposed, note).

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `asset_id` | TEXT | FK → inventory_asset.id, NOT NULL |  |
| `event_type` | TEXT | NOT NULL |  |
| `event_date` | TEXT | NOT NULL |  |
| `detail` | TEXT |  | e.g. "Good → Needs repair", "Room 1 → Store" |
| `note` | TEXT |  |  |
| `user_id` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |

#### `diary_entry`

Work diary (day-book) entry of the officer.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `gn_division_id` | TEXT | FK → gn_division.id, NOT NULL |  |
| `user_id` | TEXT |  |  |
| `entry_date` | TEXT | NOT NULL | date of the work (user-set) |
| `category` | TEXT |  |  |
| `title` | TEXT |  |  |
| `note` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `work_transfer`

Hand-over of pending work between officers.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `gn_division_id` | TEXT | FK → gn_division.id, NOT NULL |  |
| `transfer_date` | TEXT | NOT NULL |  |
| `from_officer` | TEXT |  |  |
| `to_officer` | TEXT |  |  |
| `subject` | TEXT |  |  |
| `note` | TEXT |  |  |
| `status` | TEXT | NOT NULL, default 'pending' | pending \| completed |
| `user_id` | TEXT |  | who recorded it |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `document_report`

Register of documents issued or certified for people (certificates, applications).

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `gn_division_id` | TEXT | FK → gn_division.id, NOT NULL |  |
| `doc_type` | TEXT | NOT NULL | lookup: document_type |
| `doc_type_other` | TEXT |  | free text when doc_type = other |
| `reference_no` | TEXT |  | officer's / certificate number |
| `request_date` | TEXT |  |  |
| `issue_date` | TEXT |  |  |
| `status` | TEXT | NOT NULL, default 'pending' | pending \| issued \| forwarded \| rejected |
| `purpose` | TEXT |  | what the document is needed for |
| `requester_member_id` | TEXT | FK → member.id |  |
| `requester_name` | TEXT |  |  |
| `requester_nic` | TEXT |  |  |
| `requester_address` | TEXT |  |  |
| `requester_phone` | TEXT |  |  |
| `note` | TEXT |  |  |
| `user_id` | TEXT |  | who recorded it |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

#### `document_report_photo`

Picture attached to a document report; the file lives in `<app-data>/documents/<report-id>/`.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `report_id` | TEXT | FK → document_report.id, NOT NULL |  |
| `kind` | TEXT | NOT NULL, default 'document' | document \| requester \| id_card \| other |
| `file_name` | TEXT | NOT NULL |  |
| `caption` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |

### I. Reference data and localisation


#### `lookup_option`

Every coded dropdown value with trilingual labels. `active = 0` marks a retired option kept for existing records.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `category` | TEXT | NOT NULL |  |
| `code` | TEXT | NOT NULL |  |
| `name_en` | TEXT | NOT NULL |  |
| `name_si` | TEXT |  |  |
| `name_ta` | TEXT |  |  |
| `sort_order` | INTEGER | default 0 |  |
| `active` | INTEGER | NOT NULL, default 1 |  |

#### `ui_string`

Reserved; not used (UI text is in the embedded i18n JSON files).

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `key` | TEXT | PK |  |
| `lang` | TEXT | PK |  |
| `value` | TEXT | NOT NULL |  |

### J. System tables


#### `app_config`

Install-wide settings, single row (`id = 1`). `update_check` is added by `migrate()` (it is not in the `CREATE TABLE`).

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | INTEGER | PK |  |
| `setup_complete` | INTEGER | NOT NULL, default 0 |  |
| `default_language` | TEXT | NOT NULL, default 'en' |  |
| `office_name` | TEXT |  |  |
| `log_retention_days` | INTEGER | NOT NULL, default 180 |  |
| `issue_email` | TEXT |  | recipient group for in-app issue reports |
| `gn_no_seed` | INTEGER | NOT NULL, default 0 | version of gn_numbers.csv applied |
| `div_data_seed` | INTEGER | NOT NULL, default 0 | version of the division list / clean-up applied |
| `backup_enabled` | INTEGER | NOT NULL, default 1 | daily local backup on/off |
| `backup_dir` | TEXT |  | backup folder; NULL/'' = <app-data>/backups |
| `backup_keep_daily` | INTEGER | NOT NULL, default 7 |  |
| `backup_keep_weekly` | INTEGER | NOT NULL, default 4 |  |
| `backup_keep_monthly` | INTEGER | NOT NULL, default 6 |  |
| `created_at` | TEXT |  |  |
| `updated_at` | TEXT |  |  |
| `update_check` | INTEGER | NOT NULL, default 1 |  |

#### `audit_log`

Data-change trail: who created, updated or deleted which record.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `user_id` | TEXT |  |  |
| `entity_table` | TEXT | NOT NULL |  |
| `entity_id` | TEXT | NOT NULL |  |
| `action` | TEXT | NOT NULL | create \| update \| delete |
| `changes` | TEXT |  | JSON |
| `created_at` | TEXT | NOT NULL |  |

#### `app_log`

Operational log (also written to `logs/app.log`). Never holds citizen data.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `level` | TEXT | NOT NULL, default 'info' | info \| warn \| error |
| `category` | TEXT | NOT NULL, default 'system' | auth \| admin \| sync \| error \| system |
| `user_id` | TEXT |  |  |
| `username` | TEXT |  |  |
| `action` | TEXT | NOT NULL |  |
| `detail` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |

#### `issue_report`

Issue / feedback reports raised in the app, with a diagnostics snapshot.

| Column | Type | Constraints | Notes |
|---|---|---|---|
| `id` | TEXT | PK |  |
| `report_type` | TEXT | NOT NULL, default 'bug' | bug \| suggestion \| question |
| `title` | TEXT | NOT NULL |  |
| `description` | TEXT |  |  |
| `status` | TEXT | NOT NULL, default 'open' | open \| sent \| acknowledged \| resolved |
| `app_version` | TEXT |  |  |
| `app_commit` | TEXT |  |  |
| `app_env` | TEXT |  |  |
| `os_info` | TEXT |  |  |
| `diagnostics` | TEXT |  | the captured snapshot block (parser-friendly) |
| `github_issue_number` | INTEGER |  | filled by the automation / sync, if any |
| `synced` | INTEGER | NOT NULL, default 0 |  |
| `user_id` | TEXT |  |  |
| `username` | TEXT |  |  |
| `created_at` | TEXT | NOT NULL |  |
| `updated_at` | TEXT | NOT NULL |  |
| `deleted_at` | TEXT |  |  |

### Lookup categories

Codes stored in the columns above. Labels in English, Sinhala and Tamil are in `lookup_option`.

| Category | Options | Codes (in display order) |
|---|---|---|
| `appliance_type` | 11 | tv, radio, cd_dvd, fridge, sewing_machine, gas_cooker, computer, electric_iron, washing_machine, rice_cooker, fan |
| `civil_status` | 5 | married, unmarried, widowed, divorced, separated |
| `communication_service` | 7 | radio, tv_normal, dialog_tv, peo_tv, dish_tv, internet, tablet |
| `cooking_fuel` | 5 | firewood, gas, electricity, all, other |
| `crop_type` | 6 | coconut, pepper, arecanut, nutmeg, clove, other |
| `document_type` | 9 | character_certificate, residence_certificate, nic_application, income_certificate, senior_citizen_id, livestock_transport, timber_permit, birth_death_report, other |
| `education_level` | 9 | never, grade_1_5, grade_6_9, grade_10_11, ol, al, undergraduate, graduate, other |
| `employment_type` | 14 | government, semi_government, private, self_employed, business, agriculture, daily_wage, foreign, pensioner, unemployed, student, household_duties, unable, other |
| `equipment_type` | 8 | water_motor, electric_cutter, gas_welding, carpentry, oil_press, welding_plant, grass_cutter, other |
| `ethnicity` | 7 | sinhala, sl_tamil, ind_tamil, moor, malay, burgher, other |
| `exit_reason` | 6 | deceased, moved_out, moved_abroad, institution, missing, other |
| `expense_category` | 5 | food, loans_savings, education, health, other |
| `floor_type` | 6 | cement, tile, terrazzo, concrete, cow_dung, other |
| `garbage_disposal` | 5 | pit, burning, compost, council, other |
| `gender` | 3 | male, female, other |
| `house_ownership` | 6 | own, parents, shared, rented, leased, other |
| `house_type` | 6 | single_storey, two_storey, annex, incomplete, temporary, other |
| `income_bracket` | 17 (1 retired) | lt_3000, 3001_5000, 5001_10000, 10001_15000, 15001_20000, 20001_25000, 25001_30000, 30001_35000, 35001_50000, gt_50000, 50001_75000, 75001_100000, 100001_150000, 150001_200000, 200001_300000, 300001_500000, gt_500000 |
| `income_source` | 9 | employment, pension, farming, hired_labour, business, self_employment, foreign, aid, none |
| `land_class` | 3 | private_freehold, state, paddy |
| `land_tenure` | 5 | deed, reserved, lrc, unauthorized, permit |
| `language` | 4 | sinhala, tamil, english, other |
| `livestock_type` | 4 | milk_cattle, meat_cattle, goat, other |
| `living_arrangement` | 2 | alone, shared |
| `loan_provider` | 3 | samurdhi_bank, public_bank, other |
| `member_flag` | 6 | pregnant, lactating, disabled, chronic_illness, elderly, abroad |
| `no_power_alternative` | 4 | kerosene, biogas, solar, other |
| `paddy_season` | 2 | yala, maha |
| `pension_scheme` | 6 | public_service, wop, farmers, fishermen, self_employed, other |
| `permit_type` | 2 | firearm, kithul |
| `plot_ownership` | 4 | own, parents, undivided, other |
| `poultry_type` | 3 | layer, broiler, village |
| `relationship` | 9 | head, spouse, son, daughter, father, mother, brother, sister, other |
| `religion` | 6 | buddhist, hindu, islam, christian, catholic, other |
| `roof_type` | 6 | tile, asbestos, sheet, concrete, cadjan, other |
| `toilet_type` | 5 | water_sealed, commode, pit, temporary, none |
| `vehicle_type` | 12 | three_wheeler, motorcycle, scooter, bicycle, car, van, bus, lorry, buddy_lorry, tractor, hand_tractor, other |
| `wall_type` | 6 | mud_brick, block, cabook, wattle_daub, cadjan, other |
| `water_source` | 6 | private_well, public_well, community_scheme, tap, stream, other |
| `welfare_status` | 3 | active, suspended, ended |

---

## 5. Indexes

| Table | Index | Columns | |
|---|---|---|---|
| `app_log` | `ix_applog_cat` | category, created_at | |
| `app_log` | `ix_applog_time` | created_at | |
| `appliance` | `ix_appliance_household` | household_id | |
| `audit_log` | `ix_audit_entity` | entity_table, entity_id | |
| `audit_log` | `ix_audit_time` | created_at | |
| `diary_entry` | `ix_diary_div` | gn_division_id, entry_date | |
| `document_report` | `ix_docrep_div` | gn_division_id, request_date | |
| `document_report` | `ix_docrep_member` | requester_member_id | |
| `document_report_photo` | `ix_docrep_photo` | report_id | |
| `equipment` | `ix_equipment_household` | household_id | |
| `household` | `ix_household_division` | gn_division_id | |
| `household` | `ix_household_number` | household_number | |
| `household` | `ix_household_village` | village | |
| `household_event` | `ix_hh_event_household` | household_id | |
| `household_service` | `ix_hh_service_household` | household_id | |
| `income_source` | `ix_income_src_household` | household_id | |
| `inventory_asset` | `ix_invasset_item` | item_id, deleted_at | |
| `inventory_asset` | `ix_invasset_tag` | gn_division_id, asset_tag | |
| `inventory_asset_event` | `ix_invasset_evt` | asset_id, event_date | |
| `inventory_item` | `ix_inv_div` | gn_division_id, deleted_at | |
| `inventory_txn` | `ix_invtxn_item` | item_id, created_at | |
| `issue_report` | `ix_issue_time` | created_at | |
| `land_crop` | `ix_land_crop_household` | household_id | |
| `land_holding` | `ix_land_holding_household` | household_id | |
| `livestock` | `ix_livestock_household` | household_id | |
| `loan` | `ix_loan_household` | household_id | |
| `lookup_option` | `ix_lookup_category` | category, sort_order | |
| `lookup_option` | `ux_lookup_cat_code` | category, code | unique |
| `member` | `ix_member_household` | household_id | |
| `member` | `ix_member_name` | full_name_en | |
| `member` | `ix_member_nic` | nic | |
| `member_exit` | `ix_member_exit_date` | exit_date | |
| `member_exit` | `ix_member_exit_member` | member_id | |
| `member_flag` | `ix_member_flag_member` | member_id | |
| `monthly_expense` | `ix_expense_household` | household_id | |
| `officer_assignment` | `ix_assign_division` | gn_division_id, is_current | |
| `officer_assignment` | `ix_assign_officer` | officer_id, is_current | |
| `officer_handover` | `ix_handover_date` | handover_date | |
| `paddy_cultivation` | `ix_paddy_household` | household_id | |
| `permit` | `ix_permit_household` | household_id | |
| `poultry` | `ix_poultry_household` | household_id | |
| `saved_filter` | `ix_saved_filter_user` | user_id | |
| `state_aid` | `ix_state_aid_household` | household_id | |
| `vehicle` | `ix_vehicle_household` | household_id | |
| `welfare_enrolment` | `ix_welfare_household` | household_id | |
| `work_transfer` | `ix_transfer_div` | gn_division_id, transfer_date | |

Notes:

- Every household child table has an index on `household_id` (and `member_flag` on
  `member_id`). The household page, the reports and the criteria filter look rows up by
  household. Measured on a test database of 30,000 households and 120,000 members, the
  "member flag" criterion went from 3.66 s to 15 ms and the basic search from 143 ms to 6 ms.
- Quick search uses `LIKE '%text%'`, which cannot use a B-tree index; it stays fast because the
  scan is limited to the active division through `ix_household_division`, and member matches
  use a correlated `EXISTS`. SQLite FTS5 was considered and not adopted: searches already take
  milliseconds at GN-division scale. Revisit it only for a central, DS-level database.
- `search_index_test.go` asserts that `EXPLAIN QUERY PLAN` shows no full scan of a child table
  for any filter field. A new filter field on a new table needs an index and an entry in that
  test.

---

## 6. Migrations and seeding

There is no migration framework. `DB.migrate()` in `db.go` runs on **every start** and is
idempotent:

```mermaid
flowchart TD
  A["schema.sql<br/>CREATE TABLE / INDEX IF NOT EXISTS"] --> B["ALTER TABLE ... ADD COLUMN<br/>for columns added after v0.1<br/>(duplicate-column errors ignored)"]
  B --> C["Ensure app_config row id=1;<br/>seed default issue email"]
  C --> D{"lookup_option empty?"}
  D -- yes --> E["seed.sql<br/>lookups + welfare programmes"]
  D -- no --> F
  E --> F["lookup_updates.sql<br/>idempotent lookup changes"]
  F --> G["seedDivisions()<br/>if div_data_seed < divisionDataVersion"]
  G --> H["seedGNNumbers()<br/>if gn_no_seed < gnNumbersVersion"]
```

### 6.1 Changing the schema

1. **New table or index:** add it to `schema.sql` with `IF NOT EXISTS`. It is created on the
   next start of every install.
2. **New column on an existing table:** add it to the `CREATE TABLE` in `schema.sql` (for new
   databases) **and** add an `ALTER TABLE ... ADD COLUMN` line in `migrate()` (for existing
   ones). Errors from the ALTER are ignored, so it is safe to run repeatedly.
3. **Removing a column:** use `ALTER TABLE ... DROP COLUMN` in `migrate()` (as done for the
   withdrawn `welfare_enrolment.account_no`), and remove it from the `CREATE TABLE`.
4. **Data fixes that must run once:** gate them with a version counter in `app_config` (see
   `div_data_seed`, `gn_no_seed`) and bump the constant in code.
5. Add a test that opens a database in the old shape and checks the migration (see
   `divisions_migrate_test.go`, `income_brackets_test.go`).

### 6.2 Changing lookup options

- **Add an option:** append an `INSERT OR IGNORE INTO lookup_option ...` to
  `lookup_updates.sql` with all three labels and a `sort_order`.
- **Retire an option:** never delete it, because records point at its code. Set `active = 0`
  in `lookup_updates.sql`; the API returns it with `"retired": true`, the UI hides it from data
  entry and still shows its label on old records. The income-bracket change (above 50,000 split
  into brackets up to 500,000+) is the worked example.
- `seed.sql` only runs on an empty database, so later changes must go in `lookup_updates.sql`.

### 6.3 Reference data

| Data | Source | IDs |
|---|---|---|
| Provinces, districts, DS and GN divisions (`divisions.sql`) | Ministry of Home Affairs LIFe-code system, via the open dataset `hashan-lakshitha/sl-gnd-dsd-districts` (MIT). Trilingual. | `prov_<p>`, `dist_<p>_<d>`, `ds_<p>_<d>_<name>`, `gn_<LIFe code>` |
| Traditional GN numbers (`gn_numbers.csv`) | Survey Department NSDI GN layer (gazetted number, census number as fallback), matched to LIFe codes by `tools/gnnumbers/gen_gn_numbers.py`. 13,945 of 14,020 matched. | keyed by LIFe code |
| Lookup options (`seed.sql`, `lookup_updates.sql`) | Official GN household form; labels aligned with DCS Census 2024 Form F3 | `<category>:<code>` |
| Welfare programmes (`seed.sql`) | Aswesuma and national allowances | `wp_<code>` |

Officer-entered GN numbers are never overwritten by a newer `gn_numbers.csv`. Databases created
by v0.1 (which held a small sample hierarchy) are moved onto the national list by
`replaceLegacyDivisions()`; a sample division still in use with no match is kept, so no record
loses its division.

---

## 7. Lifecycle of data

| Event | What happens in the database |
|---|---|
| First start | Schema created, reference data seeded, `app_config.setup_complete = 0` |
| First-run setup | `officer`, one `officer_assignment` per chosen division, `app_user` (bcrypt hash), `setup_complete = 1` |
| Create / edit a record | Row inserted/updated with `created_at`/`updated_at`; `audit_log` row written |
| Delete a household, member, entry... | `deleted_at` set (soft delete); `audit_log` row written. Child rows of a household are left as they are. |
| Change password | `app_user.password_hash` and `password_changed_at` updated (the officer confirms with the current password) |
| Create a recovery key | `recovery_hash` (bcrypt) and `recovery_created_at` set; the key itself is never stored |
| Reset password with the key | New `password_hash`; `recovery_hash` cleared (one-time); sessions end |
| Officer handover | Assignments ended/started on the handover date; incoming `officer`/`app_user` created or re-activated; a `work_transfer` per division; one `officer_handover` row; outgoing login switched off on a full handover |
| Restore from a backup | Rows of every table present in both databases replaced from the backup in one transaction; pictures restored; `migrate()` brings old backups up to date; everyone signed out |
| Delete a photo / picture | File removed from disk; `photo_path` cleared or `document_report_photo` row deleted |
| End a division assignment | `officer_assignment.is_current = 0`, `end_date` set; records untouched |
| Retention sweep (daily) | `app_log` and `audit_log` rows older than `log_retention_days` (default 180) deleted |
| Backup (daily) | `VACUUM INTO` snapshot zipped with `photos/` and `documents/` |

### Backup and restore

A backup zip contains `eGNnet.db` (a consistent `VACUUM INTO` snapshot taken while the app runs)
and the `photos/` and `documents/` folders.

Restore is built in (`restore.go`, v0.4.3):

- **On a new PC:** the first-run screen offers *Restore from a backup* instead of setting up
  (`POST /api/restore`, the body is the zip). It is refused once setup is done, so it can never
  overwrite records already on a PC.
- **On a PC already in use:** *Settings → Backups → Restore* (`POST /api/admin/restore`). The
  officer confirms with their password; a safety backup of the current data is taken first.

The backup's database is not swapped in as a file, because the app keeps its database open.
It is `ATTACH`ed and, in one transaction, the rows of every table that both databases have are
replaced with the backup's rows, using the columns both have. A backup from an older version
therefore restores into a newer one, and `migrate()` then adds anything newer. Backups must come
from a PC that was set up. Pictures are restored only into the known folders, a backup folder
setting that does not exist on the new PC falls back to the default, and all sessions end
because the restored logins may differ. Uploads are limited to 4 GiB.

---

## 8. Working with the database

```bash
# Inspect a copy (never edit the live file while eGNnet runs)
sqlite3 eGNnet.db ".tables"
sqlite3 eGNnet.db "SELECT name_en, gn_no FROM gn_division WHERE name_en LIKE 'Thalkotuwa%';"

# Households per village in a division, ignoring deleted rows
sqlite3 eGNnet.db "SELECT village, COUNT(*) FROM household
  WHERE gn_division_id='gn_2-1-12-200' AND deleted_at IS NULL GROUP BY village;"

# Resolve a code to its Sinhala label
sqlite3 eGNnet.db "SELECT name_si FROM lookup_option WHERE category='wall_type' AND code='brick';"
```

Always filter `deleted_at IS NULL` and join `lookup_option` on `(category, code)` to show
labels.
