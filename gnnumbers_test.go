package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// The traditional GN numbers are seeded from gn_numbers.csv, an officer can
// change one for a division they handle, and a later re-seed keeps the edit.
func TestGNNumbersSeedAndOverride(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	gnNo := func(id string) string {
		var no string
		db.QueryRow(`SELECT COALESCE(gn_no,'') FROM gn_division WHERE id=?`, id).Scan(&no)
		return no
	}
	const thalkotuwa = "gn_2-1-12-200" // Pathadumbara, Kandy
	if got := gnNo(thalkotuwa); got != "645" {
		t.Fatalf("Thalkotuwa gn_no = %q, want 645", got)
	}
	var filled, total int
	db.QueryRow(`SELECT COUNT(*), SUM(gn_no IS NOT NULL AND gn_no<>'') FROM gn_division`).Scan(&total, &filled)
	if total != 14020 || filled < 13900 {
		t.Fatalf("gn_no coverage %d/%d", filled, total)
	}

	srv := newServer(db, nil, dir)
	h := srv.routes()
	var cookie *http.Cookie
	call := func(method, path string, body any) int {
		var buf bytes.Buffer
		json.NewEncoder(&buf).Encode(body)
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
		return rec.Code
	}
	if c := call("POST", "/api/setup", map[string]any{"officer_name": "O", "username": "gn", "password": "secret",
		"division_ids": []string{thalkotuwa}}); c != 200 {
		t.Fatalf("setup %d", c)
	}
	call("POST", "/api/login", map[string]any{"username": "gn", "password": "secret"})

	if c := call("PUT", "/api/my-divisions/gn_2-1-12-205/gn-no", map[string]any{"gn_no": "1"}); c != 404 {
		t.Fatalf("editing an unassigned division: got %d want 404", c)
	}
	if c := call("PUT", "/api/my-divisions/"+thalkotuwa+"/gn-no", map[string]any{"gn_no": "  645   A "}); c != 200 {
		t.Fatalf("edit gn_no: %d", c)
	}
	if got := gnNo(thalkotuwa); got != "645 A" {
		t.Fatalf("after edit gn_no = %q", got)
	}
	// a newer seed version must not overwrite the officer's number
	db.Exec(`UPDATE app_config SET gn_no_seed=0`)
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	if got := gnNo(thalkotuwa); got != "645 A" {
		t.Fatalf("re-seed overwrote officer edit: %q", got)
	}
}
