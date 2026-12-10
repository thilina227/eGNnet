package main

import (
	"database/sql"
	"net/http"
	"strings"
)

// Managing the signed-in officer's own GN division assignments after setup.
//
// Setup only runs once, so these endpoints let an officer take on another
// GN division later (e.g. covering a neighbouring division) or stop handling
// one. Removing a division only ends the assignment (is_current=0, end_date);
// the households and other records captured for it stay in the database and
// reappear if the division is added again.

// POST /api/my-divisions {gn_division_id, make_active}
func (s *Server) handleMyDivisionAdd(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var body struct {
		DivisionID string `json:"gn_division_id"`
		MakeActive bool   `json:"make_active"`
	}
	if err := readJSON(r, &body); err != nil || body.DivisionID == "" {
		writeJSON(w, 400, map[string]string{"error": "gn_division_id is required"})
		return
	}
	var officerID sql.NullString
	_ = s.db.QueryRow(`SELECT officer_id FROM app_user WHERE id=?`, sess.userID).Scan(&officerID)
	if !officerID.Valid || officerID.String == "" {
		writeJSON(w, 400, map[string]string{"error": "this user is not linked to an officer"})
		return
	}
	var exists int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM gn_division WHERE id=?`, body.DivisionID).Scan(&exists)
	if exists == 0 {
		writeJSON(w, 400, map[string]string{"error": "invalid division"})
		return
	}
	if contains(s.divisionIDsForUser(sess.userID), body.DivisionID) {
		writeJSON(w, 409, map[string]string{"error": "division already assigned"})
		return
	}
	now := nowISO()
	id := newID()
	if _, err := s.db.Exec(`INSERT INTO officer_assignment(id,officer_id,gn_division_id,start_date,is_current,created_at,updated_at)
		VALUES(?,?,?,?,1,?,?)`, id, officerID.String, body.DivisionID, now, now, now); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.db.audit(sess.userID, "officer_assignment", id, "create", map[string]string{"gn_division_id": body.DivisionID})
	if s.log != nil {
		s.log.write("info", "admin", sess.userID, sess.username, "division_added", body.DivisionID)
	}
	if body.MakeActive || sess.activeDivision == "" {
		sess.activeDivision = body.DivisionID
		s.db.Exec(`UPDATE app_user SET active_division_id=?, updated_at=? WHERE id=?`, body.DivisionID, now, sess.userID)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "id": id, "active_division": sess.activeDivision})
}

// DELETE /api/my-divisions/{id} — stop handling a GN division (id = gn_division id).
func (s *Server) handleMyDivisionRemove(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	div := r.PathValue("id")
	assigned := s.divisionIDsForUser(sess.userID)
	if !contains(assigned, div) {
		writeJSON(w, 404, map[string]string{"error": "division not assigned to you"})
		return
	}
	if len(assigned) <= 1 {
		writeJSON(w, 400, map[string]string{"error": "you must keep at least one division"})
		return
	}
	if div == sess.activeDivision {
		writeJSON(w, 400, map[string]string{"error": "switch to another division before removing this one"})
		return
	}
	now := nowISO()
	if _, err := s.db.Exec(`UPDATE officer_assignment SET is_current=0, end_date=?, updated_at=?
		WHERE gn_division_id=? AND is_current=1 AND deleted_at IS NULL
		AND officer_id=(SELECT officer_id FROM app_user WHERE id=?)`, now, now, div, sess.userID); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.db.audit(sess.userID, "officer_assignment", div, "end", map[string]string{"gn_division_id": div})
	if s.log != nil {
		s.log.write("info", "admin", sess.userID, sess.username, "division_removed", div)
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// PUT /api/my-divisions/{id}/gn-no {gn_no} — set the traditional GN number
// (e.g. "645") for a division the officer handles. The number is pre-filled
// from the Survey Department list where we could match it; this lets the
// officer fill a gap or correct it. An empty value clears it.
func (s *Server) handleMyDivisionGNNo(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	div := r.PathValue("id")
	if !contains(s.divisionIDsForUser(sess.userID), div) {
		writeJSON(w, 404, map[string]string{"error": "division not assigned to you"})
		return
	}
	var body struct {
		GNNo string `json:"gn_no"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid body"})
		return
	}
	no := strings.Join(strings.Fields(body.GNNo), " ")
	if len(no) > 20 {
		writeJSON(w, 400, map[string]string{"error": "GN number is too long"})
		return
	}
	var old sql.NullString
	_ = s.db.QueryRow(`SELECT gn_no FROM gn_division WHERE id=?`, div).Scan(&old)
	var val any = no
	if no == "" {
		val = nil
	}
	if _, err := s.db.Exec(`UPDATE gn_division SET gn_no=? WHERE id=?`, val, div); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.db.audit(sess.userID, "gn_division", div, "update", map[string]string{"gn_no": no, "old_gn_no": old.String})
	if s.log != nil {
		s.log.write("info", "admin", sess.userID, sess.username, "gn_no_changed", div+": "+old.String+" → "+no)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "gn_no": no})
}
