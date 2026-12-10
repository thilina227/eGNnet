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

// An install from before the 50k+ brackets gets them on the next start; a
// household already on the old "above 50,000" option keeps it, still shows its
// label, and can still be found by the criteria filter.
func TestIncomeBracketsMigration(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	// roll the lookups back to the v0.1 state (top bracket "above 50,000", active)
	db.Exec(`DELETE FROM lookup_option WHERE category='income_bracket' AND sort_order>9`)
	db.Exec(`UPDATE lookup_option SET active=1, name_en='Above 50,000' WHERE id='income_bracket:gt_50000'`)

	h := newServer(db, nil, dir).routes()
	var gn string
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1`).Scan(&gn)
	var cookie *http.Cookie
	call := func(want int, method, path string, body any) []byte {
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
		return rec.Body.Bytes()
	}
	call(200, "POST", "/api/setup", map[string]any{"officer_name": "O", "username": "gn", "password": "secret",
		"division_ids": []string{gn}})
	call(200, "POST", "/api/login", map[string]any{"username": "gn", "password": "secret"})
	call(200, "POST", "/api/active-division", map[string]any{"gn_division_id": gn})
	ids := map[string]string{}
	addHH := func(no, bracket string) {
		var out map[string]any
		json.Unmarshal(call(200, "POST", "/api/households", map[string]any{"gn_division_id": gn,
			"household_number": no, "village": "V", "head_name": "Head " + no}), &out)
		ids[no] = out["id"].(string)
		call(200, "PUT", "/api/households/"+ids[no]+"/finance", map[string]any{"monthly_income_bracket": bracket})
	}
	addHH("1", "gt_50000") // recorded before the upgrade

	// upgrade: the next start applies the lookup updates
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	if err := db.migrate(); err != nil { // and again: must be idempotent
		t.Fatal(err)
	}
	var got string
	db.QueryRow(`SELECT monthly_income_bracket FROM household_finance WHERE household_id=?`, ids["1"]).Scan(&got)
	if got != "gt_50000" {
		t.Fatalf("old household bracket changed to %q", got)
	}

	var lk map[string][]map[string]any
	json.Unmarshal(call(200, "GET", "/api/lookups?lang=en", nil), &lk)
	var codes []string
	for _, o := range lk["income_bracket"] {
		c := o["code"].(string)
		if o["retired"] == true {
			c += "(retired)"
		}
		codes = append(codes, c)
	}
	want := "lt_3000,3001_5000,5001_10000,10001_15000,15001_20000,20001_25000,25001_30000,30001_35000,35001_50000," +
		"gt_50000(retired),50001_75000,75001_100000,100001_150000,150001_200000,200001_300000,300001_500000,gt_500000"
	if strings.Join(codes, ",") != want {
		t.Fatalf("income brackets:\n got %s\nwant %s", strings.Join(codes, ","), want)
	}
	var si, ta string
	db.QueryRow(`SELECT name_si, name_ta FROM lookup_option WHERE id='income_bracket:gt_500000'`).Scan(&si, &ta)
	if si == "" || ta == "" {
		t.Fatal("missing Sinhala/Tamil label for above 500,000")
	}

	addHH("2", "50001_75000")
	addHH("3", "gt_500000")
	addHH("4", "35001_50000")
	run := func(c map[string]any) string {
		var out map[string]any
		json.Unmarshal(call(200, "POST", "/api/filter?lang=en", map[string]any{"target": "households",
			"criteria": []map[string]any{c}}), &out)
		var names []string
		for _, r := range out["rows"].([]any) {
			names = append(names, r.([]any)[0].(string))
		}
		return strings.Join(names, ",")
	}
	if g := run(map[string]any{"field": "income_bracket", "op": "in", "values": []string{"gt_50000"}}); g != "1" {
		t.Fatalf("old bracket filter: %q", g)
	}
	if g := run(map[string]any{"field": "income_bracket", "op": "gte", "value": "35001_50000"}); g != "1,2,3,4" {
		t.Fatalf(">= 35,001-50,000: %q", g)
	}
	if g := run(map[string]any{"field": "income_bracket", "op": "between", "value": "50001_75000", "value2": "gt_500000"}); g != "2,3" {
		t.Fatalf("50,001+ new brackets: %q", g)
	}
	if g := run(map[string]any{"field": "income_bracket", "op": "gte", "value": "100001_150000"}); g != "3" {
		t.Fatalf(">= 100,001: %q", g)
	}

	// the household report still names the old bracket, and the new one
	if b := string(call(200, "GET", "/report/household/"+ids["1"]+"?lang=en", nil)); !strings.Contains(b, "Above 50,000 (old bracket)") {
		t.Fatal("report missing old bracket label")
	}
	if b := string(call(200, "GET", "/report/household/"+ids["3"]+"?lang=si", nil)); !strings.Contains(b, "500000ට වැඩි") {
		t.Fatal("report missing Sinhala label for above 500,000")
	}
}
