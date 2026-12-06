package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
)

// Fixed-asset units of an asset-kind inventory item. Each physical unit (one
// cupboard, one of six chairs) has its own tag, condition, status and location,
// plus a life history in inventory_asset_event. Units are never hard-deleted
// once in use: a removed unit is marked disposed. DELETE exists only to undo a
// data-entry mistake.

var (
	assetConditions = []string{"good", "fair", "needs_repair", "unusable"}
	assetStatuses   = []string{"in_use", "in_store", "lent", "disposed"}
	assetSources    = []string{"", "purchased", "ds_office", "donated", "other"}
	// events an officer can log by hand; the rest are recorded automatically
	assetManualEvents = []string{"note", "inspected", "repaired"}
)

type assetUnitInput struct {
	AssetTag     string   `json:"asset_tag"`
	SerialNo     string   `json:"serial_no"`
	Description  string   `json:"description"`
	Location     string   `json:"location"`
	Condition    string   `json:"condition"`
	Status       string   `json:"status"`
	AcquiredDate string   `json:"acquired_date"`
	Source       string   `json:"source"`
	Value        *float64 `json:"value"`
	Notes        string   `json:"notes"`
}

// nextAssetTag returns the next free "A-0001"-style tag in the division.
func (s *Server) nextAssetTag(division string) string {
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM inventory_asset WHERE gn_division_id=?`, division).Scan(&n)
	for {
		n++
		tag := fmt.Sprintf("A-%04d", n)
		if !s.assetTagTaken(division, tag, "") {
			return tag
		}
	}
}

func (s *Server) assetTagTaken(division, tag, exceptID string) bool {
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM inventory_asset WHERE gn_division_id=? AND asset_tag=? AND deleted_at IS NULL AND id<>?`,
		division, tag, exceptID).Scan(&n)
	return n > 0
}

// recountAssetItem sets an asset item's quantity to its units not disposed.
func (s *Server) recountAssetItem(itemID string) {
	s.db.Exec(`UPDATE inventory_item SET quantity=(SELECT COUNT(*) FROM inventory_asset
		WHERE item_id=? AND deleted_at IS NULL AND status<>'disposed'), updated_at=? WHERE id=?`, itemID, nowISO(), itemID)
}

func (s *Server) assetEvent(assetID, userID, typ, date, detail, note string) {
	if date == "" {
		date = nowISO()[:10]
	}
	s.db.Exec(`INSERT INTO inventory_asset_event(id,asset_id,event_type,event_date,detail,note,user_id,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, newID(), assetID, typ, date, detail, note, userID, nowISO())
}

func validateAssetInput(in *assetUnitInput) string {
	if in.Condition == "" {
		in.Condition = "good"
	}
	if in.Status == "" {
		in.Status = "in_use"
	}
	if !contains(assetConditions, in.Condition) {
		return "invalid condition"
	}
	if !contains(assetStatuses, in.Status) {
		return "invalid status"
	}
	if !contains(assetSources, in.Source) {
		return "invalid source"
	}
	if in.Value != nil && *in.Value < 0 {
		return "value can't be negative"
	}
	return ""
}

// createAssetUnit inserts one unit (auto-tagging it if no tag was given) and
// logs its "acquired" event.
func (s *Server) createAssetUnit(userID, itemID, division string, in assetUnitInput) (string, error) {
	if msg := validateAssetInput(&in); msg != "" {
		return "", fmt.Errorf("%s", msg)
	}
	in.AssetTag = strings.TrimSpace(in.AssetTag)
	if in.AssetTag == "" {
		in.AssetTag = s.nextAssetTag(division)
	}
	id := newID()
	now := nowISO()
	var disposed any
	if in.Status == "disposed" {
		disposed = now[:10]
	}
	if _, err := s.db.Exec(`INSERT INTO inventory_asset(id,item_id,gn_division_id,asset_tag,serial_no,description,location,
		condition,status,acquired_date,source,value,disposed_date,notes,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, itemID, division, in.AssetTag, in.SerialNo, in.Description,
		in.Location, in.Condition, in.Status, in.AcquiredDate, in.Source, in.Value, disposed, in.Notes, now, now); err != nil {
		return "", err
	}
	s.assetEvent(id, userID, "acquired", in.AcquiredDate, in.Source, "")
	s.db.audit(userID, "inventory_asset", id, "create", nil)
	return id, nil
}

// assetVisible loads a unit's item and division and checks the user may see it.
func (s *Server) assetVisible(userID, assetID string) (itemID, division string, ok bool) {
	err := s.db.QueryRow(`SELECT a.item_id, a.gn_division_id FROM inventory_asset a
		JOIN inventory_item i ON i.id=a.item_id AND i.deleted_at IS NULL
		WHERE a.id=? AND a.deleted_at IS NULL`, assetID).Scan(&itemID, &division)
	if err != nil {
		return "", "", false
	}
	return itemID, division, contains(s.divisionIDsForUser(userID), division)
}

// GET /api/inventory/{id}/units?disposed=1 — units of an asset item.
func (s *Server) handleAssetUnitList(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := r.PathValue("id")
	if _, _, _, ok := s.itemInfo(sess.userID, id); !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	where := "item_id=? AND deleted_at IS NULL"
	if r.URL.Query().Get("disposed") != "1" {
		where += " AND status<>'disposed'"
	}
	rows, err := s.db.queryMaps(`SELECT id,asset_tag,serial_no,description,location,condition,status,acquired_date,
		source,value,disposed_date,disposal_note,notes FROM inventory_asset WHERE `+where+` ORDER BY asset_tag`, id)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, orEmpty(rows))
}

// POST /api/inventory/{id}/units  {asset_tag, serial_no, ..., count}
// count > 1 registers that many identical units, each with its own auto tag.
func (s *Server) handleAssetUnitCreate(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := r.PathValue("id")
	div, kind, _, ok := s.itemInfo(sess.userID, id)
	if !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	if kind != kindAsset {
		writeJSON(w, 400, map[string]string{"error": "units belong to fixed-asset items only"})
		return
	}
	var body struct {
		assetUnitInput
		Count int `json:"count"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	if body.Count <= 0 {
		body.Count = 1
	}
	if body.Count > 500 {
		writeJSON(w, 400, map[string]string{"error": "count must be 500 or fewer"})
		return
	}
	in := body.assetUnitInput
	if msg := validateAssetInput(&in); msg != "" {
		writeJSON(w, 400, map[string]string{"error": msg})
		return
	}
	in.AssetTag = strings.TrimSpace(in.AssetTag)
	if body.Count > 1 && (in.AssetTag != "" || in.SerialNo != "") {
		writeJSON(w, 400, map[string]string{"error": "tag and serial number are per unit; leave them blank when adding several"})
		return
	}
	if in.AssetTag != "" && s.assetTagTaken(div, in.AssetTag, "") {
		writeJSON(w, 409, map[string]string{"error": "asset tag already used in this division"})
		return
	}
	ids := []string{}
	for i := 0; i < body.Count; i++ {
		uid, err := s.createAssetUnit(sess.userID, id, div, in)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		ids = append(ids, uid)
	}
	s.recountAssetItem(id)
	writeJSON(w, 200, map[string]any{"ids": ids})
}

// PUT /api/inventory-units/{uid} — edit a unit. Changes to condition, status
// and location are written to the unit's history automatically.
func (s *Server) handleAssetUnitUpdate(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	uid := r.PathValue("uid")
	itemID, div, ok := s.assetVisible(sess.userID, uid)
	if !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	var body struct {
		assetUnitInput
		EventDate    string `json:"event_date"`
		DisposalNote string `json:"disposal_note"`
		Note         string `json:"note"` // optional note attached to the logged change
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	in := body.assetUnitInput
	if msg := validateAssetInput(&in); msg != "" {
		writeJSON(w, 400, map[string]string{"error": msg})
		return
	}
	in.AssetTag = strings.TrimSpace(in.AssetTag)
	if in.AssetTag == "" {
		writeJSON(w, 400, map[string]string{"error": "asset tag is required"})
		return
	}
	if s.assetTagTaken(div, in.AssetTag, uid) {
		writeJSON(w, 409, map[string]string{"error": "asset tag already used in this division"})
		return
	}
	var cur struct {
		cond, status, loc string
		disposed          sql.NullString
	}
	var loc sql.NullString
	s.db.QueryRow(`SELECT condition,status,location,disposed_date FROM inventory_asset WHERE id=?`, uid).
		Scan(&cur.cond, &cur.status, &loc, &cur.disposed)
	cur.loc = loc.String

	date := body.EventDate
	if date == "" {
		date = nowISO()[:10]
	}
	disposed := cur.disposed
	if in.Status == "disposed" && cur.status != "disposed" {
		disposed = sql.NullString{String: date, Valid: true}
	} else if in.Status != "disposed" {
		disposed = sql.NullString{}
	}
	if _, err := s.db.Exec(`UPDATE inventory_asset SET asset_tag=?,serial_no=?,description=?,location=?,condition=?,status=?,
		acquired_date=?,source=?,value=?,notes=?,disposed_date=?,disposal_note=COALESCE(NULLIF(?,''),disposal_note),updated_at=?
		WHERE id=?`, in.AssetTag, in.SerialNo, in.Description, in.Location, in.Condition, in.Status, in.AcquiredDate,
		in.Source, in.Value, in.Notes, disposed, body.DisposalNote, nowISO(), uid); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	// history: one event per meaningful change
	if in.Status != cur.status {
		typ := map[string]string{"disposed": "disposed", "lent": "lent", "in_store": "stored", "in_use": "in_use"}[in.Status]
		if cur.status == "lent" && in.Status != "disposed" {
			typ = "returned"
		}
		note := body.Note
		if in.Status == "disposed" && body.DisposalNote != "" {
			note = body.DisposalNote
		}
		s.assetEvent(uid, sess.userID, typ, date, cur.status+" → "+in.Status, note)
	}
	if in.Condition != cur.cond {
		s.assetEvent(uid, sess.userID, "condition", date, cur.cond+" → "+in.Condition, body.Note)
	}
	if strings.TrimSpace(in.Location) != strings.TrimSpace(cur.loc) {
		s.assetEvent(uid, sess.userID, "moved", date, dashIfEmpty(cur.loc)+" → "+dashIfEmpty(in.Location), body.Note)
	}
	s.recountAssetItem(itemID)
	s.db.audit(sess.userID, "inventory_asset", uid, "update", nil)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func dashIfEmpty(v string) string {
	if strings.TrimSpace(v) == "" {
		return "—"
	}
	return v
}

// DELETE /api/inventory-units/{uid} — remove a unit entered by mistake.
// (A unit that has left the office should be marked disposed instead.)
func (s *Server) handleAssetUnitDelete(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	uid := r.PathValue("uid")
	itemID, _, ok := s.assetVisible(sess.userID, uid)
	if !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	s.db.Exec(`UPDATE inventory_asset SET deleted_at=? WHERE id=?`, nowISO(), uid)
	s.recountAssetItem(itemID)
	s.db.audit(sess.userID, "inventory_asset", uid, "delete", nil)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// GET /api/inventory-units/{uid}/events — a unit's history, newest first.
func (s *Server) handleAssetEvents(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	uid := r.PathValue("uid")
	if _, _, ok := s.assetVisible(sess.userID, uid); !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	rows, _ := s.db.queryMaps(`SELECT e.id,e.event_type,e.event_date,e.detail,e.note,e.created_at,
		COALESCE(o.full_name,u.username) AS author
		FROM inventory_asset_event e LEFT JOIN app_user u ON u.id=e.user_id LEFT JOIN officer o ON o.id=u.officer_id
		WHERE e.asset_id=? ORDER BY e.event_date DESC, e.created_at DESC`, uid)
	writeJSON(w, 200, orEmpty(rows))
}

// POST /api/inventory-units/{uid}/events  {event_type: note|inspected|repaired, event_date, note}
// Logging "repaired" also sets the unit's condition back to good.
func (s *Server) handleAssetEventCreate(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	uid := r.PathValue("uid")
	if _, _, ok := s.assetVisible(sess.userID, uid); !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	var body struct {
		EventType string `json:"event_type"`
		EventDate string `json:"event_date"`
		Note      string `json:"note"`
	}
	if err := readJSON(r, &body); err != nil || !contains(assetManualEvents, body.EventType) {
		writeJSON(w, 400, map[string]string{"error": "event_type must be note, inspected or repaired"})
		return
	}
	detail := ""
	if body.EventType == "repaired" {
		var cond string
		s.db.QueryRow(`SELECT condition FROM inventory_asset WHERE id=?`, uid).Scan(&cond)
		if cond != "good" {
			detail = cond + " → good"
			s.db.Exec(`UPDATE inventory_asset SET condition='good', updated_at=? WHERE id=?`, nowISO(), uid)
		}
	}
	s.assetEvent(uid, sess.userID, body.EventType, body.EventDate, detail, body.Note)
	writeJSON(w, 200, map[string]any{"ok": true})
}
