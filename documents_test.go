package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDocumentReports covers the document register: create with a linked
// member or a hand-typed requester, validation, filters, pictures on disk,
// division scoping, the printable pages and soft delete.
func TestDocumentReports(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	if err := db.migrate(); err != nil { // idempotent on an existing database
		t.Fatal(err)
	}
	var n, missing int
	db.QueryRow(`SELECT COUNT(*), SUM(COALESCE(name_si,'')='' OR COALESCE(name_ta,'')='') FROM lookup_option WHERE category='document_type'`).Scan(&n, &missing)
	if n < 5 || missing != 0 {
		t.Fatalf("document_type: %d options, %d without SI/TA", n, missing)
	}

	h := newServer(db, nil, dir).routes()
	var gn, other string
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1`).Scan(&gn)
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1 OFFSET 1`).Scan(&other)
	var cookie *http.Cookie
	do := func(want int, req *http.Request) *httptest.ResponseRecorder {
		t.Helper()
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
			t.Fatalf("%s %s: got %d want %d: %s", req.Method, req.URL, rec.Code, want, rec.Body.String())
		}
		return rec
	}
	call := func(want int, method, path string, body any) map[string]any {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		out := map[string]any{}
		json.Unmarshal(do(want, httptest.NewRequest(method, path, &buf)).Body.Bytes(), &out)
		return out
	}
	list := func(query string) []map[string]any {
		t.Helper()
		var out []map[string]any
		json.Unmarshal(do(200, httptest.NewRequest("GET", "/api/documents"+query, nil)).Body.Bytes(), &out)
		return out
	}
	call(200, "POST", "/api/setup", map[string]any{"officer_name": "Officer", "username": "gn", "password": "secret", "division_ids": []string{gn}})
	call(200, "POST", "/api/login", map[string]any{"username": "gn", "password": "secret"})

	hh := call(200, "POST", "/api/households", map[string]any{"gn_division_id": gn, "household_number": "12", "head_name": "Head", "address": "12 Temple Rd"})["id"].(string)
	mem := call(200, "POST", "/api/households/"+hh+"/members", map[string]any{"full_name_en": "Nimal Perera", "nic": "851234567v"})["id"].(string)

	// requester search finds the member by name, NIC or household number
	for _, q := range []string{"nimal", "8512", "12"} {
		var rows []map[string]any
		json.Unmarshal(do(200, httptest.NewRequest("GET", "/api/document-requesters?q="+q, nil)).Body.Bytes(), &rows)
		if len(rows) != 1 || rows[0]["id"] != mem {
			t.Fatalf("requester search %q: %v", q, rows)
		}
	}

	// validation
	call(400, "POST", "/api/documents", map[string]any{"gn_division_id": gn, "requester_name": "X"})                      // no type
	call(400, "POST", "/api/documents", map[string]any{"gn_division_id": gn, "doc_type": "bogus", "requester_name": "X"}) // unknown type
	call(400, "POST", "/api/documents", map[string]any{"gn_division_id": gn, "doc_type": "character_certificate"})        // no requester
	call(400, "POST", "/api/documents", map[string]any{"gn_division_id": gn, "doc_type": "character_certificate", "requester_name": "X", "status": "lost"})
	call(403, "POST", "/api/documents", map[string]any{"gn_division_id": other, "doc_type": "character_certificate", "requester_name": "X"})

	// linked member: name/NIC/address copied in
	d1 := call(200, "POST", "/api/documents", map[string]any{"gn_division_id": gn, "doc_type": "character_certificate",
		"reference_no": "CC/2026/014", "purpose": "Job application", "requester_member_id": mem, "request_date": "2026-12-01"})["id"].(string)
	got := call(200, "GET", "/api/documents/"+d1, nil)
	if got["requester_name"] != "Nimal Perera" || got["requester_nic"] != "851234567V" || got["requester_address"] != "12 Temple Rd" || got["status"] != "pending" {
		t.Fatalf("member details not copied: %v", got)
	}
	// hand-typed requester (not in the register), NIC upper-cased
	d2 := call(200, "POST", "/api/documents", map[string]any{"gn_division_id": gn, "doc_type": "nic_application",
		"requester_name": "Visitor", "requester_nic": " 200012345678 ", "status": "forwarded", "request_date": "2026-12-10"})["id"].(string)

	// filters
	if r := list("?type=nic_application"); len(r) != 1 || r[0]["id"] != d2 {
		t.Fatalf("type filter: %v", r)
	}
	if r := list("?status=pending"); len(r) != 1 || r[0]["id"] != d1 {
		t.Fatalf("status filter: %v", r)
	}
	if r := list("?from=2026-12-05&to=2026-12-31"); len(r) != 1 || r[0]["id"] != d2 {
		t.Fatalf("date filter: %v", r)
	}
	if r := list("?q=CC/2026"); len(r) != 1 || r[0]["id"] != d1 {
		t.Fatalf("search: %v", r)
	}
	if r := list("?member=" + mem); len(r) != 1 {
		t.Fatalf("member filter: %v", r)
	}

	// update: issue it, unlink the member
	call(200, "PUT", "/api/documents/"+d1, map[string]any{"status": "issued", "issue_date": "2026-12-02", "requester_member_id": ""})
	got = call(200, "GET", "/api/documents/"+d1, nil)
	if got["status"] != "issued" || got["requester_member_id"] != nil || got["requester_name"] != "Nimal Perera" {
		t.Fatalf("update: %v", got)
	}
	call(400, "PUT", "/api/documents/"+d1, map[string]any{"doc_type": ""})

	// pictures
	upload := func(want int, id, kind string, data []byte) map[string]any {
		t.Helper()
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		mw.WriteField("kind", kind)
		fw, _ := mw.CreateFormFile("photo", "x.png")
		fw.Write(data)
		mw.Close()
		req := httptest.NewRequest("POST", "/api/documents/"+id+"/photos", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		out := map[string]any{}
		json.Unmarshal(do(want, req).Body.Bytes(), &out)
		return out
	}
	var img bytes.Buffer
	m := image.NewRGBA(image.Rect(0, 0, 4, 4))
	m.Set(1, 1, color.RGBA{200, 0, 0, 255})
	png.Encode(&img, m)
	p1 := upload(200, d1, "id_card", img.Bytes())["id"].(string)
	upload(200, d1, "nonsense", img.Bytes()) // unknown kind falls back to document
	upload(400, d1, "document", []byte("not an image at all"))
	got = call(200, "GET", "/api/documents/"+d1, nil)
	photos := got["photos"].([]any)
	if len(photos) != 2 || photos[0].(map[string]any)["kind"] != "id_card" || photos[1].(map[string]any)["kind"] != "document" {
		t.Fatalf("photos: %v", photos)
	}
	if r := list("?q=CC/2026"); r[0]["photo_count"].(float64) != 2 {
		t.Fatalf("photo_count: %v", r[0]["photo_count"])
	}
	file := filepath.Join(dir, "documents", d1, p1+".png")
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("picture not on disk: %v", err)
	}
	if rec := do(200, httptest.NewRequest("GET", "/api/document-photos/"+p1, nil)); rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), img.Bytes()) {
		t.Fatalf("serve picture: %s", rec.Header().Get("Content-Type"))
	}
	call(200, "DELETE", "/api/document-photos/"+p1, nil)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("picture file not removed")
	}
	call(404, "GET", "/api/document-photos/"+p1, nil)

	// printable pages
	reg := do(200, httptest.NewRequest("GET", "/report/documents?lang=si", nil)).Body.String()
	if !strings.Contains(reg, "චරිත සහතිකය") || !strings.Contains(reg, "CC/2026/014") || !strings.Contains(reg, "200012345678") {
		t.Fatalf("register report missing rows")
	}
	one := do(200, httptest.NewRequest("GET", "/report/document/"+d1+"?lang=en", nil)).Body.String()
	if !strings.Contains(one, "Character certificate") || !strings.Contains(one, "Job application") || !strings.Contains(one, "/api/document-photos/") {
		t.Fatalf("single report incomplete")
	}

	// another officer's record (other division) is invisible
	db.Exec(`INSERT INTO document_report(id,gn_division_id,doc_type,status,requester_name,created_at,updated_at)
		VALUES('foreign',?,'other','pending','Someone','2026-12-01','2026-12-01')`, other)
	call(404, "GET", "/api/documents/foreign", nil)
	call(404, "PUT", "/api/documents/foreign", map[string]any{"note": "x"})
	upload(404, "foreign", "document", img.Bytes())
	if r := list(""); len(r) != 2 {
		t.Fatalf("foreign record leaked into list: %d rows", len(r))
	}

	// soft delete
	call(200, "DELETE", "/api/documents/"+d2, nil)
	if r := list(""); len(r) != 1 {
		t.Fatalf("after delete: %d rows", len(r))
	}
	call(404, "GET", "/api/documents/"+d2, nil)
}
