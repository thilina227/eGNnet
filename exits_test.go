package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestExits covers deaths and departures: people who died or left disappear
// from every list, count, export and report of current residents, show up in
// the register for their period, and can move back or be restored.
func TestExits(t *testing.T) {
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
	var gn, other string
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1`).Scan(&gn)
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1 OFFSET 1`).Scan(&other)
	var cookie *http.Cookie
	raw := func(want int, method, path string, body any) string {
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
		return rec.Body.String()
	}
	type M = map[string]any
	call := func(want int, method, path string, body any) M {
		t.Helper()
		out := M{}
		json.Unmarshal([]byte(raw(want, method, path, body)), &out)
		return out
	}
	call(200, "POST", "/api/setup", M{"officer_name": "O", "username": "gn", "password": "secret", "division_ids": []string{gn}})
	call(200, "POST", "/api/login", M{"username": "gn", "password": "secret"})
	hh := func(no, head string) string {
		return call(200, "POST", "/api/households", M{"gn_division_id": gn, "household_number": no, "head_name": head})["id"].(string)
	}
	person := func(hid, name, sex, rel, dob string) string {
		return call(200, "POST", "/api/households/"+hid+"/members", M{"full_name_en": name, "gender": sex, "relationship_to_head": rel, "dob": dob})["id"].(string)
	}
	h1 := hh("1", "Nimal")
	nimal := person(h1, "Nimal", "male", "head", "1950-06-15")
	kamala := person(h1, "Kamala", "female", "spouse", "1955-01-01")
	sunil := person(h1, "Sunil", "male", "son", "1980-01-01")
	h2 := hh("2", "Ruwan")
	ruwan := person(h2, "Ruwan", "male", "head", "")
	rani := person(h2, "Rani", "female", "spouse", "")
	hh("3", "No members entered yet")

	counts := func(wantHH, wantPeople float64) {
		t.Helper()
		if s := call(200, "GET", "/api/stats", nil); s["households"] != wantHH || s["members"] != wantPeople {
			t.Fatalf("stats: %v want %v/%v", s, wantHH, wantPeople)
		}
		for target, want := range map[string]float64{"households": wantHH, "people": wantPeople} {
			if r := call(200, "POST", "/api/filter", M{"target": target}); r["total"] != want {
				t.Fatalf("filter %s: %v want %v", target, r["total"], want)
			}
		}
	}
	register := func(query string) (float64, M) {
		t.Helper()
		r := call(200, "GET", "/api/exits"+query, nil)
		byReason := M{}
		for _, c := range r["summary"].([]any) {
			byReason[c.(M)["reason"].(string)] = c
		}
		return r["total"].(float64), byReason
	}
	counts(3, 5)

	// validation
	exit := func(id string) string { return "/api/members/" + id + "/exit" }
	tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	for _, bad := range []M{
		{"exit_date": "2025-03-01"},
		{"reason": "bogus", "exit_date": "2025-03-01"},
		{"reason": "other", "exit_date": "2025-03-01"},
		{"reason": "deceased"},
		{"reason": "deceased", "exit_date": "01/03/2025"},
		{"reason": "deceased", "exit_date": tomorrow},
		{"reason": "deceased", "exit_date": "1949-01-01"}, // before birth
		{"reason": "deceased", "exit_date": "2025-03-01", "new_head_id": nimal},
		{"reason": "deceased", "exit_date": "2025-03-01", "new_head_id": rani}, // other household
	} {
		call(400, "POST", exit(nimal), bad)
	}
	call(409, "POST", exit(nimal), M{"reason": "moved_out", "exit_date": "2025-03-01", "also_members": []string{rani}})
	call(404, "POST", exit("nobody"), M{"reason": "deceased", "exit_date": "2025-03-01"})
	counts(3, 5) // nothing was half-saved

	// the head dies; his wife becomes the head
	x1 := call(200, "POST", exit(nimal), M{"reason": "deceased", "exit_date": "2025-06-14", "reference_no": "D-77", "destination": "ignored", "new_head_id": kamala})["ids"].([]any)[0].(string)
	call(409, "POST", exit(nimal), M{"reason": "deceased", "exit_date": "2025-06-14"})
	counts(3, 4)
	got := call(200, "GET", "/api/households/"+h1, nil)
	if got["household"].(M)["head_name"] != "Kamala" || len(got["members"].([]any)) != 2 || len(got["former_members"].([]any)) != 1 {
		t.Fatalf("household after death: %v", got)
	}
	if f := got["former_members"].([]any)[0].(M); f["exit_id"] != x1 || f["reason"] != "deceased" || f["destination"] != nil {
		t.Fatalf("former member: %v", f)
	}
	for _, m := range got["members"].([]any) {
		if m := m.(M); m["id"] == kamala && m["relationship_to_head"] != "head" {
			t.Fatalf("new head: %v", m)
		}
	}
	// absent from search, person criteria, member counts, exports and reports
	for _, spec := range []M{{"target": "people", "q": "Nimal"}, {"target": "households", "q": "Nimal"},
		{"target": "households", "criteria": []M{{"field": "age", "op": "gte", "value": "74"}}},
		{"target": "households", "match": "any", "criteria": []M{{"field": "age", "op": "gte", "value": "74"}}},
		{"target": "households", "criteria": []M{{"field": "member_count", "op": "eq", "value": "3"}}}} {
		if r := call(200, "POST", "/api/filter", spec); r["total"] != 0.0 {
			t.Fatalf("%v still finds the deceased: %v", spec, r["rows"])
		}
	}
	for _, p := range []string{"/report/household/" + h1, "/report/division/" + gn, "/report/filter?spec=" + `{"target":"people"}`, "/export/filter.csv?spec=" + `{"target":"people"}`} {
		if body := raw(200, "GET", p, nil); strings.Contains(body, "Nimal") {
			t.Fatalf("%s still shows the deceased", p)
		}
	}
	var list []M
	json.Unmarshal([]byte(raw(200, "GET", "/api/document-requesters?q=Nimal", nil)), &list)
	if len(list) != 0 {
		t.Fatalf("deceased offered as requester")
	}

	// a whole family leaves: the household is no longer a current one
	xs := call(200, "POST", exit(ruwan), M{"reason": "moved_out", "exit_date": "2025-09-01", "destination": "Kandy", "also_members": []string{rani}})["ids"].([]any)
	counts(2, 2)
	if s := raw(200, "GET", "/report/division/"+gn, nil); strings.Contains(s, "Ruwan") {
		t.Fatalf("vacated household in the division summary")
	}

	// register: period bounds are inclusive, totals split by sex, age at death
	if n, sum := register("?from=2025-06-14&to=2025-09-01"); n != 3 || sum["deceased"].(M)["total"] != 1.0 ||
		sum["moved_out"].(M)["male"] != 1.0 || sum["moved_out"].(M)["female"] != 1.0 || sum[""].(M)["total"] != 3.0 {
		t.Fatalf("register: %v %v", n, sum)
	}
	if n, _ := register("?from=2025-06-15&to=2025-08-31"); n != 0 {
		t.Fatalf("outside the period: %v", n)
	}
	if n, _ := register("?reason=deceased"); n != 1 {
		t.Fatalf("reason filter: %v", n)
	}
	if n, _ := register("?q=Kandy"); n != 2 {
		t.Fatalf("search: %v", n)
	}
	if r := call(200, "GET", "/api/exits?reason=deceased", nil)["rows"].([]any)[0].(M); r["age"] != 74.0 { // the day before his 75th birthday
		t.Fatalf("age at death: %v", r["age"])
	}
	for _, p := range []string{"/report/exits", "/export/exits.csv"} {
		s := raw(200, "GET", p+"?lang=si&from=2025-01-01&to=2025-12-31", nil)
		if !strings.Contains(s, "Nimal") || !strings.Contains(s, "Kandy") || !strings.Contains(s, "මියගොස් ඇත") {
			t.Fatalf("%s incomplete: %s", p, s)
		}
	}

	// one of them moves back; the departure still counts in its period
	ret := func(want int, id any, d string) {
		t.Helper()
		call(want, "POST", "/api/exits/"+id.(string)+"/return", M{"return_date": d})
	}
	ret(400, x1, "2025-10-01") // deceased
	ret(400, xs[1], "2025-08-01")
	ret(400, xs[1], tomorrow)
	ret(200, xs[1], "2025-10-01")
	ret(409, xs[1], "2025-10-02")
	counts(3, 3)
	if n, _ := register("?reason=moved_out"); n != 2 {
		t.Fatalf("returned person dropped from the register: %v", n)
	}
	// ... and leaves again: a second departure, not before the return
	call(400, "POST", exit(rani), M{"reason": "moved_out", "exit_date": "2025-09-15"})
	call(400, "POST", exit(rani), M{"reason": "moved_out", "exit_date": "2025-08-15"})
	x4 := call(200, "POST", exit(rani), M{"reason": "moved_out", "exit_date": "2025-11-01"})["ids"].([]any)[0].(string)
	if n, _ := register("?reason=moved_out"); n != 3 {
		t.Fatalf("second departure: %v", n)
	}
	// undoing the old, closed departure leaves her away
	call(200, "DELETE", "/api/exits/"+xs[1].(string), nil)
	counts(2, 2)

	// correct an entry, then undo it
	call(200, "PUT", "/api/exits/"+x4, M{"reason": "other", "reason_other": "Religious order", "exit_date": "2025-11-02"})
	if n, _ := register("?reason=other&from=2025-11-02"); n != 1 {
		t.Fatalf("edited entry: %v", n)
	}
	call(200, "DELETE", "/api/exits/"+x4, nil)
	call(404, "DELETE", "/api/exits/"+x4, nil)
	counts(3, 3)

	// another division's people are out of reach
	db.Exec(`INSERT INTO household(id,gn_division_id,created_at,updated_at) VALUES('fh',?,'x','x')`, other)
	db.Exec(`INSERT INTO member(id,household_id,status,created_at,updated_at) VALUES('fm','fh','deceased','x','x'),('fa','fh','active','x','x')`)
	db.Exec(`INSERT INTO member_exit(id,member_id,reason,exit_date,created_at,updated_at) VALUES('fx','fm','deceased','2025-01-01','x','x')`)
	call(403, "POST", exit("fa"), M{"reason": "deceased", "exit_date": "2025-01-01"})
	call(404, "PUT", "/api/exits/fx", M{"reason": "deceased", "exit_date": "2025-01-01"})
	call(404, "DELETE", "/api/exits/fx", nil)
	if n, _ := register("?to=2025-01-01"); n != 0 {
		t.Fatalf("foreign exit leaked")
	}
	_ = sunil
}

// People recorded before this feature existed are all current residents.
func TestExitStatusMigration(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DROP TABLE member_exit`, `ALTER TABLE member DROP COLUMN status`,
		`INSERT INTO household(id,gn_division_id,created_at,updated_at) SELECT 'h',id,'x','x' FROM gn_division LIMIT 1`,
		`INSERT INTO member(id,household_id,created_at,updated_at) VALUES('m','h','x','x')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	var st string
	if db.QueryRow(`SELECT status FROM member WHERE id='m'`).Scan(&st); st != "active" {
		t.Fatalf("status after upgrade: %q", st)
	}
}
