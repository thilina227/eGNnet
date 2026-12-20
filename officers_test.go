package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// testApp is a tiny client for the real router with one cookie jar.
type testApp struct {
	t      *testing.T
	db     *DB
	srv    *Server
	h      http.Handler
	cookie *http.Cookie
	dir    string
}

func newTestApp(t *testing.T) *testApp {
	t.Helper()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "eGNnet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	srv := newServer(db, nil, dir)
	return &testApp{t: t, db: db, srv: srv, h: srv.routes(), dir: dir}
}

func (a *testApp) raw(method, path string, body []byte, hdr map[string]string) (int, map[string]any) {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if a.cookie != nil {
		req.AddCookie(a.cookie)
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.Name == cookieName {
			if c.Value == "" {
				a.cookie = nil
			} else {
				a.cookie = c
			}
		}
	}
	out := map[string]any{}
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (a *testApp) call(want int, method, path string, body any) map[string]any {
	a.t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	code, out := a.raw(method, path, b, nil)
	if code != want {
		a.t.Fatalf("%s %s: got %d want %d (%v)", method, path, code, want, out)
	}
	return out
}

func (a *testApp) list(path string) []map[string]any {
	a.t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	if a.cookie != nil {
		req.AddCookie(a.cookie)
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	var out []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		a.t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
	}
	return out
}

func twoDivisions(t *testing.T, db *DB) (string, string) {
	var a, b string
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1`).Scan(&a)
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1 OFFSET 1`).Scan(&b)
	if a == "" || b == "" {
		t.Fatal("no divisions")
	}
	return a, b
}

func TestPasswordChangeAndRecoveryReset(t *testing.T) {
	a := newTestApp(t)
	gn, _ := twoDivisions(t, a.db)
	a.call(200, "POST", "/api/setup", map[string]any{"officer_name": "Nimal", "username": "nimal", "password": "secret", "division_ids": []string{gn}})
	a.call(200, "POST", "/api/login", map[string]any{"username": "nimal", "password": "secret"})

	a.call(200, "PUT", "/api/officer/me", map[string]any{"full_name": "Nimal Perera", "contact": "071"})
	if me := a.call(200, "GET", "/api/me", nil); me["officer_name"] != "Nimal Perera" {
		t.Fatalf("name not updated: %v", me)
	}
	a.call(400, "PUT", "/api/officer/me", map[string]any{"full_name": " "})

	a.call(403, "POST", "/api/account/password", map[string]any{"current_password": "nope", "new_password": "newpass"})
	a.call(400, "POST", "/api/account/password", map[string]any{"current_password": "secret", "new_password": "ab"})
	a.call(200, "POST", "/api/account/password", map[string]any{"current_password": "secret", "new_password": "newpass"})

	if me := a.call(200, "GET", "/api/officer/me", nil); me["has_recovery_key"] != false {
		t.Fatalf("no key expected: %v", me)
	}
	if me := a.call(200, "GET", "/api/me", nil); me["has_recovery_key"] != false {
		t.Fatalf("/api/me should say no key (drives the reminder): %v", me)
	}
	a.call(403, "POST", "/api/account/recovery-key", map[string]any{"password": "secret"})
	key := a.call(200, "POST", "/api/account/recovery-key", map[string]any{"password": "newpass"})["recovery_key"].(string)
	if me := a.call(200, "GET", "/api/me", nil); me["has_recovery_key"] != true {
		t.Fatalf("/api/me after creating a key: %v", me)
	}
	if len(key) != 19 {
		t.Fatalf("key format: %q", key)
	}

	// forgot password: wrong key refused; right key (any case, no dashes) works once
	a.cookie = nil
	a.call(403, "POST", "/api/password-reset", map[string]any{"username": "nimal", "recovery_key": "AAAA-BBBB-CCCC-DDDD", "new_password": "fresh1"})
	loose := ""
	for _, c := range key {
		if c != '-' {
			loose += string(c)
		}
	}
	a.call(200, "POST", "/api/password-reset", map[string]any{"username": "nimal", "recovery_key": " " + loose + " ", "new_password": "fresh1"})
	a.call(403, "POST", "/api/password-reset", map[string]any{"username": "nimal", "recovery_key": key, "new_password": "again1"})
	a.call(401, "POST", "/api/login", map[string]any{"username": "nimal", "password": "newpass"})
	a.call(200, "POST", "/api/login", map[string]any{"username": "nimal", "password": "fresh1"})
}

func TestResetGuardBlocksGuessing(t *testing.T) {
	a := newTestApp(t)
	gn, _ := twoDivisions(t, a.db)
	a.call(200, "POST", "/api/setup", map[string]any{"officer_name": "X", "username": "guess", "password": "secret", "division_ids": []string{gn}})
	defer resetGuard.clear("guess")
	for i := 0; i < resetMaxFails; i++ {
		a.call(403, "POST", "/api/password-reset", map[string]any{"username": "guess", "recovery_key": "x", "new_password": "secret2"})
	}
	a.call(429, "POST", "/api/password-reset", map[string]any{"username": "guess", "recovery_key": "x", "new_password": "secret2"})
}

func handoverBody(divs []string) map[string]any {
	return map[string]any{
		"password": "secret", "division_ids": divs, "reason": "retirement", "note": "files in cupboard 2",
		"outgoing_accepted": handoverOutgoingAcks, "incoming_accepted": handoverIncomingAcks,
		"new_officer": map[string]any{"full_name": "Kamala Silva", "username": "kamala", "password": "kamala1"},
	}
}

func TestHandoverAllDivisionsToNewOfficer(t *testing.T) {
	a := newTestApp(t)
	gnA, gnB := twoDivisions(t, a.db)
	a.call(200, "POST", "/api/setup", map[string]any{"officer_name": "Nimal", "username": "nimal", "password": "secret", "division_ids": []string{gnA, gnB}})
	a.call(200, "POST", "/api/login", map[string]any{"username": "nimal", "password": "secret"})
	a.call(200, "POST", "/api/active-division", map[string]any{"gn_division_id": gnA})
	hh := a.call(200, "POST", "/api/households", map[string]any{"gn_division_id": gnA, "household_number": "1", "head_name": "Head"})["id"].(string)

	// refusals: wrong password, missing acceptances, no reason, username taken
	b := handoverBody([]string{gnA, gnB})
	b["password"] = "wrong"
	a.call(403, "POST", "/api/handover", b)
	b = handoverBody([]string{gnA, gnB})
	b["incoming_accepted"] = handoverIncomingAcks[:2]
	a.call(400, "POST", "/api/handover", b)
	b = handoverBody([]string{gnA, gnB})
	b["outgoing_accepted"] = []string{}
	a.call(400, "POST", "/api/handover", b)
	b = handoverBody([]string{gnA, gnB})
	b["reason"] = ""
	a.call(400, "POST", "/api/handover", b)
	b = handoverBody([]string{gnA, gnB})
	b["reason"] = "other"
	a.call(400, "POST", "/api/handover", b)
	b = handoverBody([]string{gnA, gnB})
	b["new_officer"].(map[string]any)["username"] = "nimal"
	a.call(409, "POST", "/api/handover", b)
	b = handoverBody([]string{gnA, gnB})
	b["handover_date"] = "2999-01-01"
	a.call(400, "POST", "/api/handover", b)

	res := a.call(200, "POST", "/api/handover", handoverBody([]string{gnA, gnB}))
	if res["signed_out"] != true || res["recovery_key"] == "" || res["to_username"] != "kamala" {
		t.Fatalf("handover result: %v", res)
	}
	// outgoing officer is signed out and can no longer sign in, but can
	// still print the handover record with the one-time link
	a.call(401, "GET", "/api/my-divisions", nil)
	if code, _ := a.raw("GET", res["print_url"].(string), nil, nil); code != 200 {
		t.Fatalf("print link: %d", code)
	}
	if code, _ := a.raw("GET", "/report/handover/"+res["id"].(string), nil, nil); code != 404 {
		t.Fatalf("record without session or token: %d", code)
	}
	a.call(401, "POST", "/api/login", map[string]any{"username": "nimal", "password": "secret"})

	// the new officer signs in, holds both divisions and sees the household
	a.call(200, "POST", "/api/login", map[string]any{"username": "kamala", "password": "kamala1"})
	if me := a.call(200, "GET", "/api/me", nil); me["officer_name"] != "Kamala Silva" || me["active_division"] != gnA {
		t.Fatalf("me: %v", me)
	}
	if divs := a.list("/api/my-divisions"); len(divs) != 2 {
		t.Fatalf("divisions: %v", divs)
	}
	a.call(200, "GET", "/api/households/"+hh, nil)
	if me := a.call(200, "GET", "/api/officer/me", nil); me["has_recovery_key"] != true {
		t.Fatalf("new officer should start with a recovery key: %v", me)
	}

	// logged in Work transfers, posting history and the handover register
	tr := a.list("/api/transfers")
	if len(tr) != 1 || tr[0]["status"] != "completed" || tr[0]["from_officer"] != "Nimal" || tr[0]["to_officer"] != "Kamala Silva" {
		t.Fatalf("transfers: %v", tr)
	}
	hist := a.list("/api/handover/history")
	if len(hist) != 4 {
		t.Fatalf("history rows: %v", hist)
	}
	reg := a.list("/api/handover/register")
	if len(reg) != 1 || reg[0]["reason"] != "retirement" || reg[0]["full_handover"] != int64(1) && reg[0]["full_handover"] != float64(1) {
		t.Fatalf("register: %v", reg)
	}
	if acc := reg[0]["incoming_accepted"].([]any); len(acc) != len(handoverIncomingAcks) {
		t.Fatalf("acceptances: %v", reg[0])
	}

	// handing back to the old officer (coming back): they confirm with their password
	back := map[string]any{"password": "kamala1", "division_ids": []string{gnB}, "reason": "leave",
		"outgoing_accepted": handoverOutgoingAcks, "incoming_accepted": handoverIncomingAcks}
	officers := a.list("/api/handover/officers")
	if len(officers) != 1 || officers[0]["username"] != "nimal" {
		t.Fatalf("officers: %v", officers)
	}
	back["to_user_id"] = officers[0]["user_id"]
	back["to_user_password"] = "nope"
	a.call(403, "POST", "/api/handover", back)
	back["to_user_password"] = "secret"
	res = a.call(200, "POST", "/api/handover", back)
	if res["signed_out"] != false {
		t.Fatalf("partial handover should keep the officer signed in: %v", res)
	}
	if divs := a.list("/api/my-divisions"); len(divs) != 1 || divs[0]["id"] != gnA {
		t.Fatalf("kamala keeps A only: %v", divs)
	}
	a.call(200, "POST", "/api/logout", nil)
	a.call(200, "POST", "/api/login", map[string]any{"username": "nimal", "password": "secret"})
	if divs := a.list("/api/my-divisions"); len(divs) != 1 || divs[0]["id"] != gnB {
		t.Fatalf("nimal back on B: %v", divs)
	}
}

func TestRestoreFromBackup(t *testing.T) {
	// old PC: set up, add a household and a photo, take a backup
	old := newTestApp(t)
	gn, _ := twoDivisions(t, old.db)
	old.call(200, "POST", "/api/setup", map[string]any{"officer_name": "Nimal", "username": "nimal", "password": "secret", "division_ids": []string{gn}})
	old.call(200, "POST", "/api/login", map[string]any{"username": "nimal", "password": "secret"})
	old.call(200, "POST", "/api/households", map[string]any{"gn_division_id": gn, "household_number": "7", "head_name": "Head"})
	os.MkdirAll(filepath.Join(old.dir, "photos"), 0o755)
	os.WriteFile(filepath.Join(old.dir, "photos", "m1.jpg"), []byte("jpeg"), 0o644)
	name, err := old.srv.backup.run("test")
	if err != nil {
		t.Fatal(err)
	}
	zipBytes, err := os.ReadFile(filepath.Join(old.srv.backup.dir(), name))
	if err != nil {
		t.Fatal(err)
	}

	// new PC: not set up yet
	fresh := newTestApp(t)
	if code, _ := fresh.raw("POST", "/api/restore", []byte("not a zip"), nil); code != 400 {
		t.Fatalf("junk upload: %d", code)
	}
	if code, out := fresh.raw("POST", "/api/restore", zipBytes, nil); code != 200 || out["households"] != float64(1) {
		t.Fatalf("restore: %d %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(fresh.dir, "photos", "m1.jpg")); string(b) != "jpeg" {
		t.Fatal("photo not restored")
	}
	fresh.call(200, "POST", "/api/login", map[string]any{"username": "nimal", "password": "secret"})
	if hh := fresh.list("/api/households"); len(hh) != 1 {
		t.Fatalf("households after restore: %v", hh)
	}
	// once set up, the public restore is closed; Settings restore needs the password
	if code, _ := fresh.raw("POST", "/api/restore", zipBytes, nil); code != 409 {
		t.Fatalf("restore after setup: %d", code)
	}
	if code, _ := fresh.raw("POST", "/api/admin/restore", zipBytes, map[string]string{"X-Confirm-Password": "bad"}); code != 403 {
		t.Fatalf("admin restore with a wrong password: %d", code)
	}
	if code, out := fresh.raw("POST", "/api/admin/restore", zipBytes, map[string]string{"X-Confirm-Password": "secret"}); code != 200 {
		t.Fatalf("admin restore: %d %v", code, out)
	}
	fresh.call(401, "GET", "/api/me", nil) // everyone signed out
}
