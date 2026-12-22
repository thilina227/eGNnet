-- eGNnet schema — Grama Niladhari household records
-- SQLite. UUIDs stored as TEXT, booleans as INTEGER (0/1), dates/datetimes as ISO TEXT.
PRAGMA foreign_keys = ON;

-- ---------- Administration hierarchy (reference) ----------
CREATE TABLE IF NOT EXISTS province (
  id         TEXT PRIMARY KEY,
  code       TEXT,
  name_en    TEXT NOT NULL,
  name_si    TEXT,
  name_ta    TEXT
);

CREATE TABLE IF NOT EXISTS district (
  id          TEXT PRIMARY KEY,
  province_id TEXT NOT NULL REFERENCES province(id),
  code        TEXT,
  name_en     TEXT NOT NULL,
  name_si     TEXT,
  name_ta     TEXT
);

CREATE TABLE IF NOT EXISTS ds_division (
  id          TEXT PRIMARY KEY,
  district_id TEXT NOT NULL REFERENCES district(id),
  code        TEXT,
  name_en     TEXT NOT NULL,
  name_si     TEXT,
  name_ta     TEXT
);

CREATE TABLE IF NOT EXISTS gn_division (
  id             TEXT PRIMARY KEY,
  ds_division_id TEXT NOT NULL REFERENCES ds_division(id),
  gn_code        TEXT,          -- MOHA LIFe code, e.g. 2-1-12-200 (stable internal reference)
  gn_no          TEXT,          -- traditional / gazetted GN number officers use, e.g. 645
  name_en        TEXT NOT NULL,
  name_si        TEXT,
  name_ta        TEXT
);

-- ---------- Officers & access ----------
CREATE TABLE IF NOT EXISTS officer (
  id          TEXT PRIMARY KEY,
  full_name   TEXT NOT NULL,
  nic         TEXT,
  contact     TEXT,
  email       TEXT,
  photo_path  TEXT,
  started_date TEXT,
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  deleted_at  TEXT
);

CREATE TABLE IF NOT EXISTS officer_assignment (
  id             TEXT PRIMARY KEY,
  officer_id     TEXT NOT NULL REFERENCES officer(id),
  gn_division_id TEXT NOT NULL REFERENCES gn_division(id),
  start_date     TEXT,
  end_date       TEXT,
  is_current     INTEGER NOT NULL DEFAULT 1,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  deleted_at     TEXT
);
CREATE INDEX IF NOT EXISTS ix_assign_officer ON officer_assignment(officer_id, is_current);
CREATE INDEX IF NOT EXISTS ix_assign_division ON officer_assignment(gn_division_id, is_current);

CREATE TABLE IF NOT EXISTS app_user (
  id            TEXT PRIMARY KEY,
  officer_id    TEXT REFERENCES officer(id),
  username      TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  role          TEXT NOT NULL DEFAULT 'gn_officer', -- gn_officer | ds_admin | district_admin | province_admin | super_admin
  scope_level   TEXT,   -- gn | ds | district | province | national
  scope_id      TEXT,
  language_pref TEXT NOT NULL DEFAULT 'en',
  is_active     INTEGER NOT NULL DEFAULT 1,
  active_division_id TEXT,   -- last-used workspace (GN division); re-selected on login
  last_login    TEXT,
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  deleted_at    TEXT
);

CREATE TABLE IF NOT EXISTS audit_log (
  id           TEXT PRIMARY KEY,
  user_id      TEXT,
  entity_table TEXT NOT NULL,
  entity_id    TEXT NOT NULL,
  action       TEXT NOT NULL,       -- create | update | delete
  changes      TEXT,                -- JSON
  created_at   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_audit_entity ON audit_log(entity_table, entity_id);
CREATE INDEX IF NOT EXISTS ix_audit_time ON audit_log(created_at);

-- ---------- Household & housing ----------
CREATE TABLE IF NOT EXISTS household (
  id               TEXT PRIMARY KEY,
  gn_division_id   TEXT NOT NULL REFERENCES gn_division(id),
  household_number TEXT,
  village          TEXT,
  village_part     TEXT,
  road             TEXT,
  post_office      TEXT,
  address          TEXT,
  head_name        TEXT,
  phone_home       TEXT,
  phone_mobile     TEXT,
  members_female   INTEGER,
  members_male     INTEGER,
  members_total    INTEGER,
  family_units     INTEGER,
  living_arrangement TEXT,          -- alone | shared
  shared_with      TEXT,
  gps_lat          REAL,
  gps_lng          REAL,
  file_name        TEXT,
  file_code        TEXT,
  file_number      TEXT,
  surveyed_by      TEXT REFERENCES officer(id),
  survey_date      TEXT,
  created_at       TEXT NOT NULL,
  updated_at       TEXT NOT NULL,
  deleted_at       TEXT
);
CREATE INDEX IF NOT EXISTS ix_household_division ON household(gn_division_id);
CREATE INDEX IF NOT EXISTS ix_household_number ON household(household_number);
CREATE INDEX IF NOT EXISTS ix_household_village ON household(village);

CREATE TABLE IF NOT EXISTS housing (
  id             TEXT PRIMARY KEY,
  household_id   TEXT NOT NULL UNIQUE REFERENCES household(id),
  plot_ownership TEXT,
  deed_no        TEXT,
  lot_no         TEXT,
  plot_acres     INTEGER,
  plot_roods     INTEGER,
  plot_perches   REAL,
  house_length   REAL,
  house_width    REAL,
  floor_area     REAL,
  room_count     INTEGER,
  year_built     INTEGER,
  year_occupied  INTEGER,
  house_ownership TEXT,
  house_type     TEXT,
  wall_type      TEXT,
  roof_type      TEXT,
  floor_type     TEXT,
  toilet_type    TEXT,
  drinking_water TEXT,
  other_water    TEXT,
  has_electricity INTEGER,
  monthly_electricity_bill REAL,
  no_power_alternative TEXT,
  cooking_fuel   TEXT,
  telephone_fixed INTEGER,
  mobile_normal  INTEGER,
  mobile_smart   INTEGER,
  access_road    INTEGER,
  vehicle_access INTEGER,
  garbage_disposal TEXT,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  deleted_at     TEXT
);

CREATE TABLE IF NOT EXISTS household_service (
  id           TEXT PRIMARY KEY,
  household_id TEXT NOT NULL REFERENCES household(id),
  service_type TEXT NOT NULL,       -- lookup: communication_service
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT
);

-- ---------- Members & welfare ----------
CREATE TABLE IF NOT EXISTS member (
  id             TEXT PRIMARY KEY,
  household_id   TEXT NOT NULL REFERENCES household(id),
  serial_no      INTEGER,
  full_name_en   TEXT,
  full_name_si   TEXT,
  relationship_to_head TEXT,
  is_head        INTEGER NOT NULL DEFAULT 0,
  title          TEXT,
  nic            TEXT,
  passport_no    TEXT,
  dob            TEXT,
  age            INTEGER,
  gender         TEXT,
  civil_status   TEXT,
  ethnicity      TEXT,
  religion       TEXT,
  mother_language TEXT,
  nationality    TEXT,
  residant_status TEXT,
  birthplace     TEXT,
  education_level TEXT,
  occupation     TEXT,
  occupation_detail TEXT,
  job_status     TEXT,
  employment_type TEXT,             -- lookup: employment_type
  pension_scheme TEXT,              -- lookup: pension_scheme (pensioners)
  pension_no     TEXT,              -- Department of Pensions pension number
  mobile         TEXT,
  email          TEXT,
  photo_path     TEXT,
  status         TEXT NOT NULL DEFAULT 'active', -- active | the exit_reason they died or left for
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  deleted_at     TEXT
);
CREATE INDEX IF NOT EXISTS ix_member_household ON member(household_id);
CREATE INDEX IF NOT EXISTS ix_member_nic ON member(nic);
CREATE INDEX IF NOT EXISTS ix_member_name ON member(full_name_en);

CREATE TABLE IF NOT EXISTS member_flag (
  id         TEXT PRIMARY KEY,
  member_id  TEXT NOT NULL REFERENCES member(id),
  flag_type  TEXT NOT NULL,         -- lookup: member_flag
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);

-- Deaths and departures: one row each time a person dies or stops being a
-- resident of the division. member.status follows the open (not returned) row.
CREATE TABLE IF NOT EXISTS member_exit (
  id           TEXT PRIMARY KEY,
  member_id    TEXT NOT NULL REFERENCES member(id),
  reason       TEXT NOT NULL,       -- lookup: exit_reason
  reason_other TEXT,                -- description when reason = other
  exit_date    TEXT NOT NULL,       -- date of death / departure
  destination  TEXT,                -- where the person moved to
  reference_no TEXT,                -- death certificate / transfer letter no.
  note         TEXT,
  return_date  TEXT,                -- set when the person moved back
  user_id      TEXT,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT                 -- entry undone (made by mistake)
);
CREATE INDEX IF NOT EXISTS ix_member_exit_member ON member_exit(member_id);
CREATE INDEX IF NOT EXISTS ix_member_exit_date ON member_exit(exit_date);

CREATE TABLE IF NOT EXISTS household_event (
  id           TEXT PRIMARY KEY,
  household_id TEXT NOT NULL REFERENCES household(id),
  member_id    TEXT REFERENCES member(id),
  event_type   TEXT NOT NULL,       -- birth | death
  person_name  TEXT,
  event_date   TEXT,
  details      TEXT,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT
);

CREATE TABLE IF NOT EXISTS welfare_program (
  id           TEXT PRIMARY KEY,
  code         TEXT,
  name_en      TEXT NOT NULL,
  name_si      TEXT,
  name_ta      TEXT,
  active       INTEGER NOT NULL DEFAULT 1,
  started_date TEXT,
  ended_date   TEXT,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT
);

CREATE TABLE IF NOT EXISTS welfare_enrolment (
  id              TEXT PRIMARY KEY,
  household_id    TEXT NOT NULL REFERENCES household(id),
  member_id       TEXT REFERENCES member(id),
  program_id      TEXT NOT NULL REFERENCES welfare_program(id),
  beneficiary_ref TEXT,             -- scheme's beneficiary / household reference no.
  amount          REAL,
  status          TEXT,             -- active | suspended | ended
  start_date      TEXT,
  end_date        TEXT,
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  deleted_at      TEXT
);
CREATE INDEX IF NOT EXISTS ix_welfare_household ON welfare_enrolment(household_id);

-- ---------- Land & agriculture ----------
CREATE TABLE IF NOT EXISTS land_holding (
  id           TEXT PRIMARY KEY,
  household_id TEXT NOT NULL REFERENCES household(id),
  land_class   TEXT,                -- private_freehold | state | paddy
  tenure_type  TEXT,                -- deed | reserved | lrc | unauthorized | permit
  acres        INTEGER,
  roods        INTEGER,
  perches      REAL,
  is_main      INTEGER DEFAULT 0,
  notes        TEXT,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT
);

CREATE TABLE IF NOT EXISTS land_crop (
  id              TEXT PRIMARY KEY,
  household_id    TEXT NOT NULL REFERENCES household(id),
  crop_type       TEXT,             -- lookup: crop_type
  extent_or_trees TEXT,
  is_main         INTEGER DEFAULT 0,
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  deleted_at      TEXT
);

CREATE TABLE IF NOT EXISTS paddy_cultivation (
  id           TEXT PRIMARY KEY,
  household_id TEXT NOT NULL REFERENCES household(id),
  season       TEXT,                -- yala | maha
  extent       TEXT,
  method       TEXT,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT
);

-- ---------- Assets ----------
CREATE TABLE IF NOT EXISTS livestock (
  id           TEXT PRIMARY KEY,
  household_id TEXT NOT NULL REFERENCES household(id),
  animal_type  TEXT,                -- lookup: livestock_type
  count        INTEGER,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT
);

CREATE TABLE IF NOT EXISTS poultry (
  id           TEXT PRIMARY KEY,
  household_id TEXT NOT NULL REFERENCES household(id),
  poultry_type TEXT,                -- lookup: poultry_type
  count        INTEGER,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT
);

CREATE TABLE IF NOT EXISTS appliance (
  id             TEXT PRIMARY KEY,
  household_id   TEXT NOT NULL REFERENCES household(id),
  appliance_type TEXT,              -- lookup: appliance_type
  count          INTEGER,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  deleted_at     TEXT
);

CREATE TABLE IF NOT EXISTS vehicle (
  id              TEXT PRIMARY KEY,
  household_id    TEXT NOT NULL REFERENCES household(id),
  vehicle_type    TEXT,             -- lookup: vehicle_type
  registration_no TEXT,
  count           INTEGER DEFAULT 1,
  income_use      INTEGER DEFAULT 0,
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  deleted_at      TEXT
);

CREATE TABLE IF NOT EXISTS equipment (
  id             TEXT PRIMARY KEY,
  household_id   TEXT NOT NULL REFERENCES household(id),
  equipment_type TEXT,              -- lookup: equipment_type
  count          INTEGER DEFAULT 1,
  income_use     INTEGER DEFAULT 0,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  deleted_at     TEXT
);

CREATE TABLE IF NOT EXISTS permit (
  id           TEXT PRIMARY KEY,
  household_id TEXT NOT NULL REFERENCES household(id),
  member_id    TEXT REFERENCES member(id),
  permit_type  TEXT,                -- firearm | kithul
  permit_no    TEXT,
  holder_name  TEXT,
  valid_until  TEXT,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT
);

-- ---------- Economy ----------
CREATE TABLE IF NOT EXISTS loan (
  id             TEXT PRIMARY KEY,
  household_id   TEXT NOT NULL REFERENCES household(id),
  is_microfinance INTEGER DEFAULT 0,
  provider       TEXT,              -- samurdhi_bank | public_bank | other
  details        TEXT,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  deleted_at     TEXT
);

CREATE TABLE IF NOT EXISTS state_aid (
  id           TEXT PRIMARY KEY,
  household_id TEXT NOT NULL REFERENCES household(id),
  project      TEXT,
  year         INTEGER,
  aid_item     TEXT,
  progress     TEXT,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT
);

CREATE TABLE IF NOT EXISTS household_finance (
  id                     TEXT PRIMARY KEY,
  household_id           TEXT NOT NULL UNIQUE REFERENCES household(id),
  monthly_income_bracket TEXT,      -- lookup: income_bracket
  created_at             TEXT NOT NULL,
  updated_at             TEXT NOT NULL,
  deleted_at             TEXT
);

CREATE TABLE IF NOT EXISTS income_source (
  id           TEXT PRIMARY KEY,
  household_id TEXT NOT NULL REFERENCES household(id),
  source_type  TEXT,                -- lookup: income_source
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT
);

CREATE TABLE IF NOT EXISTS monthly_expense (
  id           TEXT PRIMARY KEY,
  household_id TEXT NOT NULL REFERENCES household(id),
  category     TEXT,                -- food | loans_savings | education | health | other
  amount       REAL,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  deleted_at   TEXT
);

-- ---------- Lookups & localisation ----------
CREATE TABLE IF NOT EXISTS lookup_option (
  id         TEXT PRIMARY KEY,
  category   TEXT NOT NULL,
  code       TEXT NOT NULL,
  name_en    TEXT NOT NULL,
  name_si    TEXT,
  name_ta    TEXT,
  sort_order INTEGER DEFAULT 0,
  active     INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX IF NOT EXISTS ix_lookup_category ON lookup_option(category, sort_order);
CREATE UNIQUE INDEX IF NOT EXISTS ux_lookup_cat_code ON lookup_option(category, code);

CREATE TABLE IF NOT EXISTS ui_string (
  key   TEXT NOT NULL,
  lang  TEXT NOT NULL,
  value TEXT NOT NULL,
  PRIMARY KEY (key, lang)
);

-- ---------- App configuration (single row) ----------
CREATE TABLE IF NOT EXISTS app_config (
  id              INTEGER PRIMARY KEY CHECK (id = 1),
  setup_complete  INTEGER NOT NULL DEFAULT 0,
  default_language TEXT NOT NULL DEFAULT 'en',
  office_name     TEXT,
  log_retention_days INTEGER NOT NULL DEFAULT 180,
  issue_email     TEXT,          -- recipient group for in-app issue reports
  gn_no_seed      INTEGER NOT NULL DEFAULT 0, -- version of gn_numbers.csv applied
  div_data_seed   INTEGER NOT NULL DEFAULT 0, -- version of the division list / clean-up applied
  backup_enabled  INTEGER NOT NULL DEFAULT 1, -- daily local backup on/off
  backup_dir      TEXT,                       -- backup folder; NULL/'' = <app-data>/backups
  backup_keep_daily   INTEGER NOT NULL DEFAULT 7,
  backup_keep_weekly  INTEGER NOT NULL DEFAULT 4,
  backup_keep_monthly INTEGER NOT NULL DEFAULT 6,

  created_at      TEXT,
  updated_at      TEXT
);

-- Operational / application log, DISTINCT from audit_log.
-- audit_log = per-row data-change trail (what citizen data changed).
-- app_log   = operational events: logins, errors, admin actions, sync, system.
-- Records actors + actions only; never citizen PII.
CREATE TABLE IF NOT EXISTS app_log (
  id          TEXT PRIMARY KEY,
  level       TEXT NOT NULL DEFAULT 'info',   -- info | warn | error
  category    TEXT NOT NULL DEFAULT 'system', -- auth | admin | sync | error | system
  user_id     TEXT,
  username    TEXT,
  action      TEXT NOT NULL,
  detail      TEXT,
  created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_applog_time ON app_log(created_at);
CREATE INDEX IF NOT EXISTS ix_applog_cat ON app_log(category, created_at);

-- In-app issue / feedback reports raised by officers. Captured locally with a
-- diagnostics snapshot (app version + recent operational-log lines, never
-- citizen PII), then delivered out to the contributors' email group via the
-- officer's own mail client. github_issue_number and synced are filled later
-- by the email-to-issue automation or the central-tier sync, so the same row
-- round-trips a status back into the app without any schema change.
CREATE TABLE IF NOT EXISTS issue_report (
  id                  TEXT PRIMARY KEY,
  report_type         TEXT NOT NULL DEFAULT 'bug',  -- bug | suggestion | question
  title               TEXT NOT NULL,
  description         TEXT,
  status              TEXT NOT NULL DEFAULT 'open',  -- open | sent | acknowledged | resolved
  app_version         TEXT,
  app_commit          TEXT,
  app_env             TEXT,
  os_info             TEXT,
  diagnostics         TEXT,        -- the captured snapshot block (parser-friendly)
  github_issue_number INTEGER,     -- filled by the automation / sync, if any
  synced              INTEGER NOT NULL DEFAULT 0,
  user_id             TEXT,
  username            TEXT,
  created_at          TEXT NOT NULL,
  updated_at          TEXT NOT NULL,
  deleted_at          TEXT
);
CREATE INDEX IF NOT EXISTS ix_issue_time ON issue_report(created_at);

-- Office inventory. Division-scoped, like households. Two kinds of item:
--   consumable: a counted stock (paper, banners, bulbs). quantity is a running
--               balance that only changes through inventory_txn movements.
--   asset:      a fixed asset (cupboard, meeting table, computer). Each physical
--               unit is a row in inventory_asset with its own tag, condition,
--               location and history; quantity = units not yet disposed.
CREATE TABLE IF NOT EXISTS inventory_item (
  id             TEXT PRIMARY KEY,
  gn_division_id TEXT NOT NULL REFERENCES gn_division(id),
  item_kind      TEXT NOT NULL DEFAULT 'consumable', -- consumable | asset
  name           TEXT NOT NULL,
  category       TEXT,
  unit           TEXT,                      -- pcs, box, kg, ...
  quantity       REAL NOT NULL DEFAULT 0,   -- running balance
  min_quantity   REAL,                      -- optional reorder level
  notes          TEXT,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  deleted_at     TEXT
);
CREATE INDEX IF NOT EXISTS ix_inv_div ON inventory_item(gn_division_id, deleted_at);

CREATE TABLE IF NOT EXISTS inventory_txn (
  id             TEXT PRIMARY KEY,
  item_id        TEXT NOT NULL REFERENCES inventory_item(id),
  txn_type       TEXT NOT NULL,             -- in | out | adjust
  quantity       REAL NOT NULL,             -- positive magnitude entered
  balance_after  REAL,                      -- running balance snapshot
  reference      TEXT,                      -- GRN / issue note / ref
  note           TEXT,
  user_id        TEXT,
  txn_date       TEXT,                      -- date of movement (user-set)
  created_at     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_invtxn_item ON inventory_txn(item_id, created_at);

-- One row per physical unit of an asset-kind inventory_item.
CREATE TABLE IF NOT EXISTS inventory_asset (
  id             TEXT PRIMARY KEY,
  item_id        TEXT NOT NULL REFERENCES inventory_item(id),
  gn_division_id TEXT NOT NULL REFERENCES gn_division(id),
  asset_tag      TEXT NOT NULL,             -- office asset / register number
  serial_no      TEXT,
  description    TEXT,                      -- brand, model, colour, size
  location       TEXT,                      -- room / where kept
  condition      TEXT NOT NULL DEFAULT 'good',   -- good | fair | needs_repair | unusable
  status         TEXT NOT NULL DEFAULT 'in_use', -- in_use | in_store | lent | disposed
  acquired_date  TEXT,
  source         TEXT,                      -- purchased | ds_office | donated | other
  value          REAL,                      -- purchase cost / value (LKR)
  disposed_date  TEXT,
  disposal_note  TEXT,
  notes          TEXT,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  deleted_at     TEXT                       -- only for data-entry mistakes; real removals are status=disposed
);
CREATE INDEX IF NOT EXISTS ix_invasset_item ON inventory_asset(item_id, deleted_at);
CREATE INDEX IF NOT EXISTS ix_invasset_tag ON inventory_asset(gn_division_id, asset_tag);

-- Life history of an asset unit: acquired, moved, condition, repaired, lent,
-- returned, disposed, note.
CREATE TABLE IF NOT EXISTS inventory_asset_event (
  id             TEXT PRIMARY KEY,
  asset_id       TEXT NOT NULL REFERENCES inventory_asset(id),
  event_type     TEXT NOT NULL,
  event_date     TEXT NOT NULL,
  detail         TEXT,                      -- e.g. "Good → Needs repair", "Room 1 → Store"
  note           TEXT,
  user_id        TEXT,
  created_at     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_invasset_evt ON inventory_asset_event(asset_id, event_date);

-- Work diary / day-book: the officer's dated log of office work.
-- Division-scoped; records the author (user) but no citizen PII by design.
CREATE TABLE IF NOT EXISTS diary_entry (
  id             TEXT PRIMARY KEY,
  gn_division_id TEXT NOT NULL REFERENCES gn_division(id),
  user_id        TEXT,
  entry_date     TEXT NOT NULL,             -- date of the work (user-set)
  category       TEXT,
  title          TEXT,
  note           TEXT,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  deleted_at     TEXT
);
CREATE INDEX IF NOT EXISTS ix_diary_div ON diary_entry(gn_division_id, entry_date);

-- Transfer-of-work log: records work/files/duties handed from one officer to
-- another (e.g. on an officer's transfer). officer_assignment already covers
-- the posting history; this covers the handover of pending work itself.
-- Division-scoped. from/to are free text (an incoming officer may not yet be
-- a system user).
CREATE TABLE IF NOT EXISTS work_transfer (
  id             TEXT PRIMARY KEY,
  gn_division_id TEXT NOT NULL REFERENCES gn_division(id),
  transfer_date  TEXT NOT NULL,
  from_officer   TEXT,
  to_officer     TEXT,
  subject        TEXT,
  note           TEXT,
  status         TEXT NOT NULL DEFAULT 'pending',   -- pending | completed
  user_id        TEXT,                              -- who recorded it
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  deleted_at     TEXT
);
CREATE INDEX IF NOT EXISTS ix_transfer_div ON work_transfer(gn_division_id, transfer_date);

-- Officer handover register: one row per handover of GN divisions from one
-- officer to another (retirement, transfer, ...). Both officers tick the
-- acceptance statements; the codes they accepted are kept with the time.
-- The postings themselves are in officer_assignment (end/start dates), and a
-- completed work_transfer row is added per division.
CREATE TABLE IF NOT EXISTS officer_handover (
  id               TEXT PRIMARY KEY,
  handover_date    TEXT NOT NULL,
  from_officer_id  TEXT REFERENCES officer(id),
  from_officer     TEXT NOT NULL,
  to_officer_id    TEXT REFERENCES officer(id),
  to_officer       TEXT NOT NULL,
  to_username      TEXT,
  reason           TEXT NOT NULL,   -- retirement | transfer | promotion | leave | other
  reason_detail    TEXT,
  note             TEXT,
  division_ids     TEXT NOT NULL,   -- JSON array of gn_division ids
  division_names   TEXT,            -- for display, as they were named at handover
  full_handover    INTEGER NOT NULL DEFAULT 0, -- 1 = all the outgoing officer's divisions
  outgoing_accepted TEXT NOT NULL,  -- JSON array of accepted statement codes
  incoming_accepted TEXT NOT NULL,
  accepted_at      TEXT NOT NULL,
  user_id          TEXT,            -- the outgoing officer's login, who recorded it
  created_at       TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_handover_date ON officer_handover(handover_date);

-- ---------- Document reports ----------
-- The register of documents the GN officer issues or certifies for people:
-- character certificates, residence certificates, NIC applications, income
-- certificates, permits and so on. Each record notes the document type
-- (lookup: document_type), who asked for it (optionally linked to a member in
-- the division; name/NIC are copied so the record stays readable if the member
-- record changes) and its status. Division-scoped.
CREATE TABLE IF NOT EXISTS document_report (
  id                  TEXT PRIMARY KEY,
  gn_division_id      TEXT NOT NULL REFERENCES gn_division(id),
  doc_type            TEXT NOT NULL,          -- lookup: document_type
  doc_type_other      TEXT,                   -- free text when doc_type = other
  reference_no        TEXT,                   -- officer's / certificate number
  request_date        TEXT,
  issue_date          TEXT,
  status              TEXT NOT NULL DEFAULT 'pending', -- pending | issued | forwarded | rejected
  purpose             TEXT,                   -- what the document is needed for
  requester_member_id TEXT REFERENCES member(id),
  requester_name      TEXT,
  requester_nic       TEXT,
  requester_address   TEXT,
  requester_phone     TEXT,
  note                TEXT,
  user_id             TEXT,                   -- who recorded it
  created_at          TEXT NOT NULL,
  updated_at          TEXT NOT NULL,
  deleted_at          TEXT
);
CREATE INDEX IF NOT EXISTS ix_docrep_div    ON document_report(gn_division_id, request_date);
CREATE INDEX IF NOT EXISTS ix_docrep_member ON document_report(requester_member_id);

-- Pictures attached to a document report (a scan/photo of the document, the
-- requester, their ID card...). Files live in <app-data>/documents/<report-id>/,
-- like member photos; this table only holds the file name.
CREATE TABLE IF NOT EXISTS document_report_photo (
  id          TEXT PRIMARY KEY,
  report_id   TEXT NOT NULL REFERENCES document_report(id),
  kind        TEXT NOT NULL DEFAULT 'document', -- document | requester | id_card | other
  file_name   TEXT NOT NULL,
  caption     TEXT,
  created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_docrep_photo ON document_report_photo(report_id);

-- ---------- Saved criteria filters (per user) ----------
CREATE TABLE IF NOT EXISTS saved_filter (
  id         TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES app_user(id),
  name       TEXT NOT NULL,
  spec       TEXT NOT NULL,        -- JSON filterSpec (target, match, q, criteria)
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);
CREATE INDEX IF NOT EXISTS ix_saved_filter_user ON saved_filter(user_id);

-- ---------- Lookup indexes for household child tables ----------
-- The household page, reports and the Advanced search criteria filter look
-- these tables up by household (or member). Without an index SQLite scans the
-- whole table once per household, e.g. the "flags" criterion took ~3.7 s on a
-- 30k-household database and ~1 ms with ix_member_flag_member. IF NOT EXISTS
-- makes this safe on existing installs: schema.sql runs on every start.
CREATE INDEX IF NOT EXISTS ix_member_flag_member     ON member_flag(member_id);
CREATE INDEX IF NOT EXISTS ix_hh_service_household   ON household_service(household_id);
CREATE INDEX IF NOT EXISTS ix_hh_event_household     ON household_event(household_id);
CREATE INDEX IF NOT EXISTS ix_land_holding_household ON land_holding(household_id);
CREATE INDEX IF NOT EXISTS ix_land_crop_household    ON land_crop(household_id);
CREATE INDEX IF NOT EXISTS ix_paddy_household        ON paddy_cultivation(household_id);
CREATE INDEX IF NOT EXISTS ix_livestock_household    ON livestock(household_id);
CREATE INDEX IF NOT EXISTS ix_poultry_household      ON poultry(household_id);
CREATE INDEX IF NOT EXISTS ix_appliance_household    ON appliance(household_id);
CREATE INDEX IF NOT EXISTS ix_vehicle_household      ON vehicle(household_id);
CREATE INDEX IF NOT EXISTS ix_equipment_household    ON equipment(household_id);
CREATE INDEX IF NOT EXISTS ix_permit_household       ON permit(household_id);
CREATE INDEX IF NOT EXISTS ix_loan_household         ON loan(household_id);
CREATE INDEX IF NOT EXISTS ix_state_aid_household    ON state_aid(household_id);
CREATE INDEX IF NOT EXISTS ix_income_src_household   ON income_source(household_id);
CREATE INDEX IF NOT EXISTS ix_expense_household      ON monthly_expense(household_id);
