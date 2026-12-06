package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// End-to-end through the real router: set up with one division, add a second
// after setup, switch, then remove the first. Uses the island-wide division
// data that migrate() loads, so the GN ids below are real LIFe-code ids.
func TestMyDivisionsAddRemove(t *testing.T) {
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
	if err := db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1`).Scan(&gnA); err != nil {
		t.Fatal(err)
	}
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
	mustCode := func(want int, method, path string, body any) map[string]any {
		t.Helper()
		code, out := call(method, path, body)
		if code != want {
			t.Fatalf("%s %s: got %d want %d (%v)", method, path, code, want, out)
		}
		return out
	}

	mustCode(200, "POST", "/api/setup", map[string]any{"officer_name": "Officer", "username": "gn", "password": "secret",
		"division_ids": []string{gnA}})
	mustCode(401, "POST", "/api/my-divisions", map[string]any{"gn_division_id": gnB})
	mustCode(200, "POST", "/api/login", map[string]any{"username": "gn", "password": "secret"})

	mustCode(400, "POST", "/api/my-divisions", map[string]any{"gn_division_id": "gn_does_not_exist"})
	mustCode(409, "POST", "/api/my-divisions", map[string]any{"gn_division_id": gnA})
	// can't remove the only division
	mustCode(400, "DELETE", "/api/my-divisions/"+gnA, nil)

	out := mustCode(200, "POST", "/api/my-divisions", map[string]any{"gn_division_id": gnB, "make_active": false})
	if out["active_division"] != gnA {
		t.Fatalf("active should stay %s, got %v", gnA, out["active_division"])
	}
	if got := srv.divisionIDsForUser(mustUserID(t, db)); len(got) != 2 {
		t.Fatalf("want 2 assignments, got %v", got)
	}
	// can't remove the active division
	mustCode(400, "DELETE", "/api/my-divisions/"+gnA, nil)
	mustCode(200, "POST", "/api/active-division", map[string]any{"gn_division_id": gnB})
	mustCode(200, "DELETE", "/api/my-divisions/"+gnA, nil)
	if got := srv.divisionIDsForUser(mustUserID(t, db)); len(got) != 1 || got[0] != gnB {
		t.Fatalf("want only %s, got %v", gnB, got)
	}
	mustCode(404, "DELETE", "/api/my-divisions/"+gnA, nil)
	// re-adding a removed division works and can make it active
	out = mustCode(200, "POST", "/api/my-divisions", map[string]any{"gn_division_id": gnA, "make_active": true})
	if out["active_division"] != gnA {
		t.Fatalf("want active %s, got %v", gnA, out["active_division"])
	}
}

func mustUserID(t *testing.T, db *DB) string {
	t.Helper()
	var id string
	if err := db.QueryRow(`SELECT id FROM app_user WHERE username='gn'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
