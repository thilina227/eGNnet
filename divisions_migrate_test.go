package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSinhalaConjuncts(t *testing.T) {
	for in, want := range map[string]string{
		"මධ්යම":         "මධ්‍යම",         // yansaya
		"පදවි ශ්රි පුර": "පදවි ශ්‍රි පුර", // rakaransaya
		"මධ්‍යම":        "මධ්‍යම",         // already joined: unchanged
		"සූර්ය":         "සූර්ය",          // RA + al-lakuna: left alone (repaya)
		"තල්කොටුව":      "තල්කොටුව",       // plain al-lakuna: unchanged
		"Kandy":         "Kandy",
	} {
		if got := sinhalaConjuncts(in); got != want {
			t.Errorf("sinhalaConjuncts(%q) = %q, want %q", in, got, want)
		}
	}
}

// A database created by v0.1 holds only the sample hierarchy. Starting a new
// build must load the full list, move records off the sample rows and remove
// them, so the dropdowns show every DS and GN division exactly once.
func TestLegacySampleDivisionsReplaced(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := nowISO()
	for _, q := range []string{
		schemaSQL,
		`INSERT INTO app_config(id,setup_complete,default_language,created_at,updated_at) VALUES(1,1,'si','x','x')`,
		`INSERT INTO province(id,code,name_en,name_si) VALUES('prov_CP','CP','Central','මධ්‍යම')`,
		`INSERT INTO district(id,province_id,code,name_en,name_si) VALUES('dist_kandy','prov_CP','kandy','Kandy','මහනුවර')`,
		`INSERT INTO ds_division(id,district_id,code,name_en,name_si) VALUES('ds_pathadumbara','dist_kandy','pathadumbara','Pathadumbara','පාතදුම්බර')`,
		`INSERT INTO ds_division(id,district_id,code,name_en,name_si) VALUES('ds_kandy4g','dist_kandy','kandy4g','Kandy Four Gravets','මහනුවර සිව් කෝරළේ')`,
		`INSERT INTO gn_division(id,ds_division_id,gn_code,name_en,name_si) VALUES('gn_645','ds_pathadumbara','645','Thalkotuwa','තල්කොටුව')`,
		`INSERT INTO gn_division(id,ds_division_id,gn_code,name_en,name_si) VALUES('gn_999','ds_pathadumbara','999','Nowhere','නැත')`,
		`INSERT INTO officer(id,full_name,created_at,updated_at) VALUES('o1','O','` + now + `','` + now + `')`,
		`INSERT INTO officer_assignment(id,officer_id,gn_division_id,created_at,updated_at) VALUES('a1','o1','gn_645','` + now + `','` + now + `')`,
		`INSERT INTO household(id,gn_division_id,created_at,updated_at) VALUES('h1','gn_645','` + now + `','` + now + `')`,
		`INSERT INTO household(id,gn_division_id,created_at,updated_at) VALUES('h2','gn_999','` + now + `','` + now + `')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%v\n%s", err, q[:min(len(q), 120)])
		}
	}
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	count := func(q string, args ...any) (n int) {
		db.QueryRow(q, args...).Scan(&n)
		return
	}
	if n := count(`SELECT COUNT(*) FROM ds_division WHERE id GLOB 'ds_[0-9]*'`); n != 340 {
		t.Errorf("DS divisions = %d, want 340", n)
	}
	if n := count(`SELECT COUNT(*) FROM gn_division WHERE id GLOB 'gn_[0-9]*-*'`); n != 14020 {
		t.Errorf("GN divisions = %d, want 14020", n)
	}
	var gn string
	db.QueryRow(`SELECT gn_division_id FROM officer_assignment WHERE id='a1'`).Scan(&gn)
	if gn != "gn_2-1-12-200" {
		t.Errorf("assignment moved to %q, want gn_2-1-12-200", gn)
	}
	db.QueryRow(`SELECT gn_division_id FROM household WHERE id='h1'`).Scan(&gn)
	if gn != "gn_2-1-12-200" {
		t.Errorf("household moved to %q, want gn_2-1-12-200", gn)
	}
	// sample rows are gone, except the unmatched GN still holding a household
	// (and the DS / district / province it hangs from)
	if n := count(`SELECT COUNT(*) FROM gn_division WHERE id IN ('gn_645','gn_999')`); n != 1 {
		t.Errorf("legacy GN rows left = %d, want 1 (gn_999)", n)
	}
	if n := count(`SELECT COUNT(*) FROM ds_division WHERE id='ds_kandy4g'`); n != 0 {
		t.Errorf("unused legacy DS not removed")
	}
	var si string
	db.QueryRow(`SELECT name_si FROM province WHERE id='prov_2'`).Scan(&si)
	if !strings.Contains(si, "‍") {
		t.Errorf("Central province Sinhala name %q lacks the joiner", si)
	}
	if n := count(`SELECT COUNT(*) FROM gn_division WHERE name_si LIKE '%්ය%' OR name_si LIKE '%්ර%'`); n > 10 {
		t.Errorf("%d GN Sinhala names still without joiner", n)
	}
	// a second start does nothing more
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
}

// Fresh databases get the full list once, with joined Sinhala names.
func TestFreshDivisionsSinhala(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "new.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM gn_division`).Scan(&n)
	if n != 14020 {
		t.Fatalf("GN divisions = %d", n)
	}
	var si string
	db.QueryRow(`SELECT name_si FROM ds_division WHERE name_en='Padavi Sri Pura'`).Scan(&si)
	if si != "පදවි ශ්‍රි පුර" {
		t.Errorf("Padavi Sri Pura = %q", si)
	}
	db.QueryRow(`SELECT name_si FROM ds_division WHERE name_en='Udunuwara'`).Scan(&si)
	if si != "උඩුනුවර" {
		t.Errorf("Udunuwara = %q", si)
	}
}
