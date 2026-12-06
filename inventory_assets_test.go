package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// Consumables keep the stock ledger; fixed assets are tracked per unit with
// derived quantity and an automatic history.
func TestInventoryKinds(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	// migrate twice: the item_kind ALTER must be harmless on an up-to-date DB
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	h := newServer(db, nil, dir).routes()
	var gn string
	db.QueryRow(`SELECT id FROM gn_division ORDER BY id LIMIT 1`).Scan(&gn)

	var cookie *http.Cookie
	call := func(want int, method, path string, body any, out any) {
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
			t.Fatalf("%s %s: got %d want %d (%s)", method, path, rec.Code, want, rec.Body.String())
		}
		if out != nil {
			json.Unmarshal(rec.Body.Bytes(), out)
		}
	}
	type obj = map[string]any

	call(200, "POST", "/api/setup", obj{"officer_name": "Officer", "username": "gn", "password": "secret", "division_ids": []string{gn}}, nil)
	call(200, "POST", "/api/login", obj{"username": "gn", "password": "secret"}, nil)

	// consumable: unchanged behaviour
	var paper obj
	call(200, "POST", "/api/inventory", obj{"gn_division_id": gn, "name": "A4 paper", "unit": "ream", "opening_quantity": 10}, &paper)
	call(200, "POST", "/api/inventory/"+paper["id"].(string)+"/txns", obj{"txn_type": "out", "quantity": 3}, nil)
	call(400, "POST", "/api/inventory/"+paper["id"].(string)+"/units", obj{}, nil)
	call(409, "PUT", "/api/inventory/"+paper["id"].(string), obj{"item_kind": "asset"}, nil)

	// asset: six chairs registered at once, each auto-tagged
	var chairs obj
	call(200, "POST", "/api/inventory", obj{"gn_division_id": gn, "item_kind": "asset", "name": "Office chair",
		"units": 6, "source": "ds_office", "location": "Office"}, &chairs)
	cid := chairs["id"].(string)
	call(400, "POST", "/api/inventory/"+cid+"/txns", obj{"txn_type": "in", "quantity": 1}, nil)
	var units []obj
	call(200, "GET", "/api/inventory/"+cid+"/units", nil, &units)
	if len(units) != 6 || units[0]["asset_tag"] != "A-0001" || units[5]["asset_tag"] != "A-0006" {
		t.Fatalf("want 6 tagged units A-0001..A-0006, got %v", units)
	}

	// one cupboard with a given tag; duplicate tag refused
	var cup obj
	call(200, "POST", "/api/inventory", obj{"gn_division_id": gn, "item_kind": "asset", "name": "Steel cupboard"}, &cup)
	call(200, "POST", "/api/inventory/"+cup["id"].(string)+"/units", obj{"asset_tag": "GN-CUP-1", "serial_no": "X1"}, nil)
	call(409, "POST", "/api/inventory/"+cup["id"].(string)+"/units", obj{"asset_tag": "GN-CUP-1"}, nil)
	call(400, "POST", "/api/inventory/"+cup["id"].(string)+"/units", obj{"count": 2, "serial_no": "S"}, nil)

	// a chair breaks, is moved, then disposed
	u := units[0]
	uid := u["id"].(string)
	u["condition"] = "needs_repair"
	u["location"] = "Store room"
	call(200, "PUT", "/api/inventory-units/"+uid, u, nil)
	var items []obj
	call(200, "GET", "/api/inventory?kind=asset", nil, &items)
	for _, it := range items {
		if it["id"] == cid && (it["quantity"].(float64) != 6 || it["attention_count"].(float64) != 1) {
			t.Fatalf("chairs: want qty 6 attention 1, got %v", it)
		}
	}
	u["status"] = "disposed"
	u["disposal_note"] = "Broken beyond repair"
	call(200, "PUT", "/api/inventory-units/"+uid, u, nil)
	call(200, "GET", "/api/inventory?kind=asset&q=A-0003", nil, &items)
	if len(items) != 1 || items[0]["id"] != cid || items[0]["quantity"].(float64) != 5 {
		t.Fatalf("search by tag / derived qty wrong: %v", items)
	}
	call(200, "GET", "/api/inventory/"+cid+"/units", nil, &units)
	if len(units) != 5 {
		t.Fatalf("disposed unit should be hidden by default, got %d", len(units))
	}
	call(200, "GET", "/api/inventory/"+cid+"/units?disposed=1", nil, &units)
	if len(units) != 6 {
		t.Fatalf("disposed=1 should include it, got %d", len(units))
	}
	var events []obj
	call(200, "GET", "/api/inventory-units/"+uid+"/events", nil, &events)
	types := map[string]bool{}
	for _, e := range events {
		types[e["event_type"].(string)] = true
	}
	for _, want := range []string{"acquired", "condition", "moved", "disposed"} {
		if !types[want] {
			t.Fatalf("missing %q event in %v", want, events)
		}
	}

	// logging a repair restores condition
	u2 := units[1]
	u2["condition"] = "unusable"
	call(200, "PUT", "/api/inventory-units/"+u2["id"].(string), u2, nil)
	call(200, "POST", "/api/inventory-units/"+u2["id"].(string)+"/events", obj{"event_type": "repaired", "note": "new leg"}, nil)
	var cond string
	db.QueryRow(`SELECT condition FROM inventory_asset WHERE id=?`, u2["id"]).Scan(&cond)
	if cond != "good" {
		t.Fatalf("repair should set condition good, got %s", cond)
	}
	call(400, "POST", "/api/inventory-units/"+u2["id"].(string)+"/events", obj{"event_type": "disposed"}, nil)

	// kind filter
	call(200, "GET", "/api/inventory?kind=consumable", nil, &items)
	if len(items) != 1 || items[0]["name"] != "A4 paper" || items[0]["item_kind"] != "consumable" {
		t.Fatalf("consumable filter: %v", items)
	}
}
