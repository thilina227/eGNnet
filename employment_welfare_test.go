package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// TestEmploymentPensionWelfareNumbers covers member employment type, the
// pension number for pensioners, welfare reference number (no bank account), and the
// Advanced search filters on them.
func TestEmploymentPensionWelfareNumbers(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	// lookups present in all three languages
	for _, cat := range []string{"employment_type", "pension_scheme"} {
		var n, missing int
		db.QueryRow(`SELECT COUNT(*), SUM(COALESCE(name_si,'')='' OR COALESCE(name_ta,'')='') FROM lookup_option WHERE category=?`, cat).Scan(&n, &missing)
		if n < 5 || missing != 0 {
			t.Fatalf("%s: %d options, %d without SI/TA", cat, n, missing)
		}
	}
	// migrate is idempotent (ALTERs + lookup updates on an existing DB)
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}

	h := newServer(db, nil, dir).routes()
	var gn string
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1`).Scan(&gn)
	var cookie *http.Cookie
	call := func(want int, method, path string, body any) map[string]any {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		for _, c := range rec.Result().Cookies() {
			if c.Name == cookieName && c.Value != "" {
				cookie = c
			}
		}
		if rec.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, rec.Code, want, rec.Body.String())
		}
		out := map[string]any{}
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	call(200, "POST", "/api/setup", map[string]any{"officer_name": "Officer", "username": "gn", "password": "secret", "division_ids": []string{gn}})
	call(200, "POST", "/api/login", map[string]any{"username": "gn", "password": "secret"})

	hh := func(no string) string {
		return call(200, "POST", "/api/households", map[string]any{"gn_division_id": gn, "household_number": no, "head_name": "Head " + no})["id"].(string)
	}
	h1, h2 := hh("1"), hh("2")
	call(200, "POST", "/api/households/"+h1+"/members", map[string]any{"full_name_en": "Retired Teacher",
		"employment_type": "pensioner", "pension_scheme": "public_service", "pension_no": "P/123456"})
	call(200, "POST", "/api/households/"+h1+"/members", map[string]any{"full_name_en": "Clerk", "employment_type": "government"})
	call(200, "POST", "/api/households/"+h2+"/members", map[string]any{"full_name_en": "Shop Owner", "employment_type": "business"})
	call(200, "POST", "/api/households/"+h2+"/welfare", map[string]any{"program_id": "wp_aswesuma",
		"beneficiary_ref": " HH-0042-77 ", "account_no": "8001234567"})

	var ref string
	db.QueryRow(`SELECT beneficiary_ref FROM welfare_enrolment WHERE household_id=?`, h2).Scan(&ref)
	if ref != "HH-0042-77" {
		t.Fatalf("welfare reference not saved/trimmed: %q", ref)
	}
	// bank account numbers are not stored at all: the column must not exist
	var acctCols int
	db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('welfare_enrolment') WHERE name='account_no'`).Scan(&acctCols)
	if acctCols != 0 {
		t.Fatal("welfare_enrolment.account_no should not exist")
	}

	run := func(target string, c ...map[string]any) []string {
		t.Helper()
		out := call(200, "POST", "/api/filter?lang=en", map[string]any{"target": target, "criteria": c})
		var names []string
		for _, r := range out["rows"].([]any) {
			names = append(names, r.([]any)[0].(string))
		}
		return names
	}
	eq := func(name string, got []string, want string) {
		t.Helper()
		if strings.Join(got, ",") != want {
			t.Fatalf("%s: got %v want %s", name, got, want)
		}
	}
	eq("employment in", run("people", map[string]any{"field": "employment_type", "op": "in", "values": []string{"government", "business"}}), "Clerk,Shop Owner")
	eq("pensioners", run("people", map[string]any{"field": "employment_type", "op": "in", "values": []string{"pensioner"}}), "Retired Teacher")
	eq("pension scheme", run("people", map[string]any{"field": "pension_scheme", "op": "in", "values": []string{"public_service"}}), "Retired Teacher")
	eq("pension no", run("people", map[string]any{"field": "pension_no", "op": "contains", "value": "123456"}), "Retired Teacher")
	eq("hh with a pensioner", run("households", map[string]any{"field": "employment_type", "op": "in", "values": []string{"pensioner"}}), "1")
	eq("welfare ref", run("households", map[string]any{"field": "welfare_number", "op": "eq", "value": "hh-0042-77"}), "2")
	eq("welfare bank account not stored", run("households", map[string]any{"field": "welfare_number", "op": "starts", "value": "8001"}), "")
	eq("welfare none", run("households", map[string]any{"field": "welfare_number", "op": "contains", "value": "999"}), "")
	eq("welfare in people mode", run("people", map[string]any{"field": "welfare_number", "op": "contains", "value": "0042"}), "Shop Owner")
	// child-table text fields only allow match operators
	call(400, "POST", "/api/filter", map[string]any{"criteria": []map[string]any{{"field": "welfare_number", "op": "empty"}}})
}

// TestDropWelfareAccountNo checks that a database from an earlier dev build,
// which had a welfare bank account column, loses that column on the next start.
func TestDropWelfareAccountNo(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	// simulate the earlier dev build's schema
	if _, err := db.Exec(`ALTER TABLE welfare_enrolment ADD COLUMN account_no TEXT`); err != nil {
		t.Fatal(err)
	}
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('welfare_enrolment') WHERE name='account_no'`).Scan(&n)
	if n != 0 {
		t.Fatal("account_no column was not dropped")
	}
}
