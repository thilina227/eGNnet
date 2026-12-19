package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// Deleting a household hides it (and its members) everywhere, refuses
// households outside the officer's divisions, and 404s on a second delete.
func TestHouseholdDelete(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	srv := newServer(db, nil, dir)
	h := srv.routes()

	var gnA, gnB string
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1`).Scan(&gnA)
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1 OFFSET 1`).Scan(&gnB)

	var cookie *http.Cookie
	call := func(method, path string, body any) (int, map[string]any) {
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
		out := map[string]any{}
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	must := func(want int, method, path string, body any) map[string]any {
		t.Helper()
		code, out := call(method, path, body)
		if code != want {
			t.Fatalf("%s %s: got %d want %d (%v)", method, path, code, want, out)
		}
		return out
	}

	must(200, "POST", "/api/setup", map[string]any{"officer_name": "Officer", "username": "gn", "password": "secret",
		"division_ids": []string{gnA}})
	must(200, "POST", "/api/login", map[string]any{"username": "gn", "password": "secret"})

	hh := must(200, "POST", "/api/households", map[string]any{"gn_division_id": gnA, "household_number": "12", "head_name": "Perera"})
	id := hh["id"].(string)
	must(200, "POST", "/api/households/"+id+"/members", map[string]any{"full_name_en": "Perera", "is_head": 1})

	stats := func() (float64, float64) {
		s := must(200, "GET", "/api/stats", nil)
		hc, _ := s["households"].(float64)
		mc, _ := s["members"].(float64)
		return hc, mc
	}
	if hc, mc := stats(); hc != 1 || mc != 1 {
		t.Fatalf("before delete: households=%v members=%v", hc, mc)
	}

	// a household in a division the officer isn't assigned to can't be deleted
	other := newID()
	now := nowISO()
	db.Exec(`INSERT INTO household(id,gn_division_id,created_at,updated_at) VALUES(?,?,?,?)`, other, gnB, now, now)
	must(403, "DELETE", "/api/households/"+other, nil)

	must(200, "DELETE", "/api/households/"+id, nil)
	must(404, "GET", "/api/households/"+id, nil)
	must(404, "DELETE", "/api/households/"+id, nil)
	if hc, mc := stats(); hc != 0 || mc != 0 {
		t.Fatalf("after delete: households=%v members=%v", hc, mc)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_table='household' AND entity_id=? AND action='delete'`, id).Scan(&n)
	if n != 1 {
		t.Fatalf("want 1 delete audit row, got %d", n)
	}
}
