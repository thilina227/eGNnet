package main

import (
	"database/sql"
	"fmt"
	"strings"
)

// divisionDataVersion is bumped whenever divisions.sql or the clean-up below
// changes, so existing databases are brought up to date on the next start.
//
//	1: load the full island-wide list into databases that still hold the
//	   v0.1 sample hierarchy (only Pathadumbara / Kandy Four Gravets), move
//	   records off those sample rows, and fix Sinhala names that were missing
//	   the joiner for yansaya / rakaransaya (මධ්යම → මධ්‍යම, ශ්රී → ශ්‍රී).
const divisionDataVersion = 1

// seedDivisions makes sure the administrative hierarchy is the full, current
// list. It runs once per divisionDataVersion; every step is idempotent.
func (db *DB) seedDivisions() error {
	var applied int
	_ = db.QueryRow(`SELECT COALESCE(div_data_seed,0) FROM app_config WHERE id=1`).Scan(&applied)
	if applied >= divisionDataVersion {
		return nil
	}
	// INSERT OR IGNORE throughout: adds whatever is missing, keeps what is there.
	if _, err := db.Exec(divisionsSQL); err != nil {
		return fmt.Errorf("divisions: %w", err)
	}
	if err := db.replaceLegacyDivisions(); err != nil {
		return fmt.Errorf("divisions (legacy): %w", err)
	}
	if err := db.fixSinhalaDivisionNames(); err != nil {
		return fmt.Errorf("divisions (sinhala): %w", err)
	}
	_, err := db.Exec(`UPDATE app_config SET div_data_seed=? WHERE id=1`, divisionDataVersion)
	return err
}

// Ids of the current dataset: prov_<p>, dist_<p>_<d>, ds_<p>_<d>_<name>, gn_<LIFe code>.
// Anything else is a leftover from the v0.1 sample seed (prov_CP, dist_kandy,
// ds_pathadumbara, gn_645, ...).
const (
	legacyProvince = `id NOT GLOB 'prov_[0-9]*'`
	legacyDistrict = `id NOT GLOB 'dist_[0-9]*_[0-9]*'`
	legacyDS       = `id NOT GLOB 'ds_[0-9]*_[0-9]*_*'`
	legacyGN       = `id NOT GLOB 'gn_[0-9]*-[0-9]*-*'`
)

// replaceLegacyDivisions points records that use a v0.1 sample GN division at
// the matching division of the full list (same GN and DS name), then removes
// the sample rows. A sample row that has no match and is still in use is kept,
// so no record ever loses its division.
func (db *DB) replaceLegacyDivisions() error {
	type pair struct{ from, to string }
	var moves []pair
	rows, err := db.Query(`SELECT o.id, n.id FROM gn_division o
		JOIN ds_division od ON od.id=o.ds_division_id
		JOIN ds_division nd ON lower(nd.name_en)=lower(od.name_en) AND nd.id GLOB 'ds_[0-9]*_[0-9]*_*'
		JOIN gn_division n ON n.ds_division_id=nd.id AND lower(n.name_en)=lower(o.name_en)
		WHERE o.` + legacyGN)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.from, &p.to); err != nil {
			rows.Close()
			return err
		}
		moves = append(moves, p)
	}
	rows.Close()

	refs, err := db.columnsReferencing("gn_division")
	if err != nil {
		return err
	}
	refs = append(refs, [2]string{"app_user", "active_division_id"}) // no FK, but holds a GN id
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range moves {
		for _, r := range refs {
			if _, err := tx.Exec(`UPDATE "`+r[0]+`" SET "`+r[1]+`"=? WHERE "`+r[1]+`"=?`, m.to, m.from); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	// Delete sample rows bottom-up. Foreign keys are on, so a row that is still
	// referenced fails to delete and stays; that is the intended outcome.
	for _, t := range []struct{ table, where string }{
		{"gn_division", legacyGN}, {"ds_division", legacyDS},
		{"district", legacyDistrict}, {"province", legacyProvince},
	} {
		ids, err := db.ids(`SELECT id FROM ` + t.table + ` WHERE ` + t.where)
		if err != nil {
			return err
		}
		for _, id := range ids {
			_, _ = db.Exec(`DELETE FROM `+t.table+` WHERE id=?`, id)
		}
	}
	return nil
}

// columnsReferencing lists (table, column) pairs with a foreign key to table.
func (db *DB) columnsReferencing(table string) ([][2]string, error) {
	tables, err := db.ids(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, err
	}
	var out [][2]string
	for _, t := range tables {
		rows, err := db.Query(`SELECT "from" FROM pragma_foreign_key_list(?) WHERE "table"=?`, t, table)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var col string
			if err := rows.Scan(&col); err == nil {
				out = append(out, [2]string{t, col})
			}
		}
		rows.Close()
	}
	return out, nil
}

func (db *DB) ids(query string, args ...any) ([]string, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// fixSinhalaDivisionNames adds the missing zero-width joiner to Sinhala
// division names already stored in the database.
func (db *DB) fixSinhalaDivisionNames() error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range []string{"province", "district", "ds_division", "gn_division"} {
		rows, err := tx.Query(`SELECT id, name_si FROM ` + t + ` WHERE name_si LIKE '%්ය%' OR name_si LIKE '%්ර%'`)
		if err != nil {
			return err
		}
		type fix struct{ id, name string }
		var fixes []fix
		for rows.Next() {
			var id string
			var name sql.NullString
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return err
			}
			if f := sinhalaConjuncts(name.String); f != name.String {
				fixes = append(fixes, fix{id, f})
			}
		}
		rows.Close()
		for _, f := range fixes {
			if _, err := tx.Exec(`UPDATE `+t+` SET name_si=? WHERE id=?`, f.name, f.id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// sinhalaConjuncts inserts U+200D (ZWJ) between al-lakuna and a following
// YA or RA, which is how Unicode Sinhala spells yansaya (ධ්‍ය) and
// rakaransaya (ශ්‍ර). Without it the letters render apart (ශ්රී instead of
// ශ්‍රී). RA + al-lakuna is left alone: there the joiner would mean repaya.
func sinhalaConjuncts(s string) string {
	const al, zwj, ya, ra = '්', '‍', 'ය', 'ර'
	r := []rune(s)
	var b strings.Builder
	for i, c := range r {
		b.WriteRune(c)
		if c == al && i > 0 && i+1 < len(r) && (r[i+1] == ya || r[i+1] == ra) &&
			r[i-1] >= 'ක' && r[i-1] <= 'ෆ' && r[i-1] != ra {
			b.WriteRune(zwj)
		}
	}
	return b.String()
}
