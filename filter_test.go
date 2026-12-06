package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// dobForAge returns a date of birth that makes someone `age` years old today.
func dobForAge(age int) string { return time.Now().AddDate(-age, 0, -1).Format("2006-01-02") }

func TestCriteriaFilter(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	h := newServer(db, nil, dir).routes()

	var gnA, gnB string
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1`).Scan(&gnA)
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1 OFFSET 1`).Scan(&gnB)

	var cookie *http.Cookie
	raw := func(method, path string, body any) *httptest.ResponseRecorder {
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
		return rec
	}
	call := func(want int, method, path string, body any) map[string]any {
		t.Helper()
		rec := raw(method, path, body)
		if rec.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, rec.Code, want, rec.Body.String())
		}
		out := map[string]any{}
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	call(200, "POST", "/api/setup", map[string]any{"officer_name": "Officer", "username": "gn", "password": "secret",
		"division_ids": []string{gnA, gnB}})
	call(200, "POST", "/api/login", map[string]any{"username": "gn", "password": "secret"})
	call(200, "POST", "/api/active-division", map[string]any{"gn_division_id": gnA})

	addHH := func(div, no, village, bracket string, members ...map[string]any) {
		out := call(200, "POST", "/api/households", map[string]any{"gn_division_id": div, "household_number": no,
			"village": village, "head_name": "Head " + no})
		id := out["id"].(string)
		if bracket != "" {
			call(200, "PUT", "/api/households/"+id+"/finance", map[string]any{"monthly_income_bracket": bracket})
		}
		for _, m := range members {
			call(200, "POST", "/api/households/"+id+"/members", m)
		}
	}
	addHH(gnA, "1", "Ihalagama", "lt_3000",
		map[string]any{"full_name_en": "Old Man", "dob": dobForAge(72), "gender": "male", "relationship_to_head": "head", "flags": []string{"elderly"}},
		map[string]any{"full_name_en": "Young Girl", "dob": dobForAge(9), "gender": "female"})
	addHH(gnA, "2", "Ihalagama", "15001_20000",
		map[string]any{"full_name_en": "Old Woman", "dob": dobForAge(60), "gender": "female"},
		map[string]any{"full_name_en": "Young Man", "dob": dobForAge(30), "gender": "male"})
	addHH(gnA, "3", "Pahalagama", "gt_50000",
		map[string]any{"full_name_en": "Old Pahala", "age": 81, "gender": "male"}) // no DOB → stored age
	addHH(gnB, "9", "Ihalagama", "lt_3000", // other division: must never appear
		map[string]any{"full_name_en": "Other Div Elder", "dob": dobForAge(90), "gender": "male"})

	run := func(spec map[string]any) (int, []string) {
		t.Helper()
		out := call(200, "POST", "/api/filter?lang=en", spec)
		var names []string
		rows, _ := out["rows"].([]any)
		for _, r := range rows {
			names = append(names, r.([]any)[0].(string))
		}
		return int(out["total"].(float64)), names
	}
	crit := func(c ...map[string]any) []map[string]any { return c }

	// people aged 60+ in Ihalagama (active division only)
	n, names := run(map[string]any{"target": "people", "criteria": crit(
		map[string]any{"field": "age", "op": "gte", "value": "60"},
		map[string]any{"field": "village", "op": "eq", "value": "ihalagama"})})
	if n != 2 || strings.Join(names, ",") != "Old Man,Old Woman" {
		t.Fatalf("60+ in Ihalagama: got %d %v", n, names)
	}
	// stored age fallback + no village filter
	if n, _ = run(map[string]any{"target": "people", "criteria": crit(map[string]any{"field": "age", "op": "gte", "value": "60"})}); n != 3 {
		t.Fatalf("60+ anywhere: want 3, got %d", n)
	}
	// age between, either order
	if n, names = run(map[string]any{"target": "people", "criteria": crit(map[string]any{"field": "age", "op": "between", "value": "40", "value2": "5"})}); n != 2 {
		t.Fatalf("between 5-40: got %d %v", n, names)
	}
	// income range by bracket rank → household numbers 1 (lt_3000) and 2 (15001_20000)
	n, names = run(map[string]any{"target": "households", "criteria": crit(
		map[string]any{"field": "income_bracket", "op": "between", "value": "lt_3000", "value2": "20001_25000"})})
	if n != 2 || strings.Join(names, ",") != "1,2" {
		t.Fatalf("income range: got %d %v", n, names)
	}
	// households: same-member semantics (female AND 60+) → only #2
	n, names = run(map[string]any{"target": "households", "criteria": crit(
		map[string]any{"field": "gender", "op": "in", "values": []string{"female"}},
		map[string]any{"field": "age", "op": "gte", "value": "60"})})
	if n != 1 || names[0] != "2" {
		t.Fatalf("female 60+ households: got %d %v", n, names)
	}
	// match any
	if n, _ = run(map[string]any{"target": "households", "match": "any", "criteria": crit(
		map[string]any{"field": "village", "op": "eq", "value": "Pahalagama"},
		map[string]any{"field": "member_flag", "op": "in", "values": []string{"elderly"}})}); n != 2 {
		t.Fatalf("match any: want 2, got %d", n)
	}
	// unknown field / bad operator / injection attempt are rejected
	call(400, "POST", "/api/filter", map[string]any{"criteria": crit(map[string]any{"field": "x;DROP TABLE member", "op": "eq", "value": "1"})})
	call(400, "POST", "/api/filter", map[string]any{"criteria": crit(map[string]any{"field": "age", "op": "in", "value": "1"})})
	call(400, "POST", "/api/filter", map[string]any{"criteria": crit(map[string]any{"field": "age", "op": "gte", "value": "abc"})})

	// CSV: BOM, header, formula-injection guard, scoped
	call(200, "PUT", "/api/households/"+mustHHByNo(t, db, "3"), map[string]any{"head_name": "=HYPERLINK(\"x\")"})
	spec, _ := json.Marshal(map[string]any{"target": "households"})
	rec := raw("GET", "/export/filter.csv?lang=si&spec="+url.QueryEscape(string(spec)), nil)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.HasPrefix(body, "\xEF\xBB\xBF#,") || !strings.Contains(rec.Header().Get("Content-Disposition"), "egnnet-households-") {
		t.Fatalf("csv: %d %q %q", rec.Code, rec.Header().Get("Content-Disposition"), body)
	}
	if !strings.Contains(body, `'=HYPERLINK`) || strings.Count(body, "\r\n") != 4 {
		t.Fatalf("csv body unexpected: %q", body)
	}
	// printable report renders criteria in the chosen language
	spec, _ = json.Marshal(map[string]any{"target": "people", "criteria": crit(map[string]any{"field": "age", "op": "gte", "value": "60"})})
	rec = raw("GET", "/report/filter?lang=en&print=1&spec="+url.QueryEscape(string(spec)), nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Age at least 60") || !strings.Contains(rec.Body.String(), "window.print()") ||
		strings.Contains(rec.Body.String(), "Other Div Elder") {
		t.Fatalf("report: %d %s", rec.Code, rec.Body.String())
	}

	// saved filters
	call(400, "POST", "/api/saved-filters", map[string]any{"name": "", "spec": map[string]any{}})
	out := call(200, "POST", "/api/saved-filters", map[string]any{"name": "Elders", "spec": map[string]any{"target": "people",
		"criteria": crit(map[string]any{"field": "age", "op": "gte", "value": "60"})}})
	call(200, "POST", "/api/saved-filters", map[string]any{"name": "Elders", "spec": map[string]any{"target": "people"}}) // replace
	rec = raw("GET", "/api/saved-filters", nil)
	var list []map[string]any
	json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list) != 1 || list[0]["id"] != out["id"] {
		t.Fatalf("saved filters: %v", list)
	}
	call(200, "DELETE", "/api/saved-filters/"+out["id"].(string), nil)
	call(404, "DELETE", "/api/saved-filters/"+out["id"].(string), nil)
}

func mustHHByNo(t *testing.T, db *DB, no string) string {
	t.Helper()
	var id string
	if err := db.QueryRow(`SELECT id FROM household WHERE household_number=?`, no).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
