package main

import (
	"crypto/rand"
	"encoding/json"
	"database/sql"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Officer accounts and handover.
//
// The records on this PC belong to the GN division, not to the officer. When
// an officer retires or is transferred, the handover moves their divisions to
// the new officer: the old officer's assignments are ended on the handover
// date, the new officer's start on the same date, and the new officer gets a
// login of their own. The old officer's officer and login rows are kept (the
// login is switched off), so the diary, transfers and audit log still show
// who did what, and the posting history shows who held each division when.
//
// Passwords: the officer can change their own password, and can create a
// one-time recovery key. The key is meant to be written down and kept by the
// Divisional Secretariat (or the officer's supervisor). With the username and
// the key, "Forgot password?" on the sign-in screen sets a new password. The
// key is used up by the reset, so a new one must be created afterwards.

const minPasswordLen = 4

// recovery key alphabet: no 0/O, 1/I/L, so it can be read aloud and typed back
const recoveryAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func newRecoveryKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	var sb strings.Builder
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(recoveryAlphabet[int(c)%len(recoveryAlphabet)])
	}
	return sb.String()
}

// normalizeRecoveryKey makes the key comparison ignore case, spaces and dashes.
func normalizeRecoveryKey(k string) string {
	k = strings.ToUpper(k)
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, k)
}

func hashSecret(s string) string {
	h, _ := bcrypt.GenerateFromPassword([]byte(s), bcrypt.DefaultCost)
	return string(h)
}

// checkPassword verifies the signed-in user's own password.
func (s *Server) checkPassword(userID, password string) bool {
	var hash string
	if err := s.db.QueryRow(`SELECT password_hash FROM app_user WHERE id=?`, userID).Scan(&hash); err != nil {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// endUserSessions signs a user out everywhere (after a reset or handover).
func (s *Server) endUserSessions(userID string) {
	s.sessions.Range(func(k, v any) bool {
		if v.(*session).userID == userID {
			s.sessions.Delete(k)
		}
		return true
	})
}

// GET /api/officer/me — the signed-in officer's details and account state.
func (s *Server) handleOfficerMe(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	rows, err := s.db.queryMaps(`SELECT u.username, COALESCE(o.full_name,'') AS full_name, COALESCE(o.nic,'') AS nic,
		COALESCE(o.contact,'') AS contact, COALESCE(o.email,'') AS email, COALESCE(o.started_date,'') AS started_date,
		COALESCE(u.recovery_created_at,'') AS recovery_created_at,
		CASE WHEN COALESCE(u.recovery_hash,'')='' THEN 0 ELSE 1 END AS has_recovery_key,
		COALESCE(u.password_changed_at,'') AS password_changed_at
		FROM app_user u LEFT JOIN officer o ON o.id=u.officer_id WHERE u.id=?`, sess.userID)
	if err != nil || len(rows) == 0 {
		writeJSON(w, 500, map[string]string{"error": "could not load officer"})
		return
	}
	rows[0]["has_recovery_key"] = rows[0]["has_recovery_key"] == int64(1)
	writeJSON(w, 200, rows[0])
}

// PUT /api/officer/me {full_name,nic,contact,email} — correct the officer's own details.
func (s *Server) handleOfficerUpdate(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var body struct {
		FullName string `json:"full_name"`
		NIC      string `json:"nic"`
		Contact  string `json:"contact"`
		Email    string `json:"email"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	body.FullName = strings.TrimSpace(body.FullName)
	if body.FullName == "" {
		writeJSON(w, 400, map[string]string{"error": "officer name is required"})
		return
	}
	var officerID sql.NullString
	_ = s.db.QueryRow(`SELECT officer_id FROM app_user WHERE id=?`, sess.userID).Scan(&officerID)
	if !officerID.Valid || officerID.String == "" {
		writeJSON(w, 400, map[string]string{"error": "this user is not linked to an officer"})
		return
	}
	if _, err := s.db.Exec(`UPDATE officer SET full_name=?, nic=?, contact=?, email=?, updated_at=? WHERE id=?`,
		body.FullName, strings.TrimSpace(body.NIC), strings.TrimSpace(body.Contact), strings.TrimSpace(body.Email), nowISO(), officerID.String); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.db.audit(sess.userID, "officer", officerID.String, "update", map[string]string{"full_name": body.FullName})
	if s.log != nil {
		s.log.write("info", "admin", sess.userID, sess.username, "officer_updated", body.FullName)
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// POST /api/account/password {current_password,new_password}
func (s *Server) handlePasswordChange(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var body struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	if !s.checkPassword(sess.userID, body.Current) {
		writeJSON(w, 403, map[string]string{"error": "current password is wrong"})
		return
	}
	if len(body.New) < minPasswordLen {
		writeJSON(w, 400, map[string]string{"error": "the new password must have at least 4 characters"})
		return
	}
	now := nowISO()
	if _, err := s.db.Exec(`UPDATE app_user SET password_hash=?, password_changed_at=?, updated_at=? WHERE id=?`,
		hashSecret(body.New), now, now, sess.userID); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.db.audit(sess.userID, "app_user", sess.userID, "update", map[string]string{"password": "changed"})
	if s.log != nil {
		s.log.write("info", "auth", sess.userID, sess.username, "password_changed", "")
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// POST /api/account/recovery-key {password} — create (or replace) the
// one-time recovery key. The key itself is returned once and never stored.
func (s *Server) handleRecoveryKeyCreate(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var body struct {
		Password string `json:"password"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	if !s.checkPassword(sess.userID, body.Password) {
		writeJSON(w, 403, map[string]string{"error": "password is wrong"})
		return
	}
	key := newRecoveryKey()
	now := nowISO()
	if _, err := s.db.Exec(`UPDATE app_user SET recovery_hash=?, recovery_created_at=?, updated_at=? WHERE id=?`,
		hashSecret(normalizeRecoveryKey(key)), now, now, sess.userID); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.db.audit(sess.userID, "app_user", sess.userID, "update", map[string]string{"recovery_key": "created"})
	if s.log != nil {
		s.log.write("info", "auth", sess.userID, sess.username, "recovery_key_created", "")
	}
	writeJSON(w, 200, map[string]any{"recovery_key": key, "username": sess.username, "created_at": now})
}

// failed reset attempts per username, to slow down guessing
type resetLimiter struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

var resetGuard = &resetLimiter{fails: map[string][]time.Time{}}

const (
	resetMaxFails = 5
	resetWindow   = 15 * time.Minute
)

func (l *resetLimiter) blocked(user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cut := time.Now().Add(-resetWindow)
	keep := l.fails[user][:0]
	for _, t := range l.fails[user] {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	l.fails[user] = keep
	return len(keep) >= resetMaxFails
}

func (l *resetLimiter) fail(user string) {
	l.mu.Lock()
	l.fails[user] = append(l.fails[user], time.Now())
	l.mu.Unlock()
}

func (l *resetLimiter) clear(user string) {
	l.mu.Lock()
	delete(l.fails, user)
	l.mu.Unlock()
}

// POST /api/password-reset {username,recovery_key,new_password} — public:
// the "Forgot password?" form on the sign-in screen.
func (s *Server) handlePasswordReset(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username    string `json:"username"`
		RecoveryKey string `json:"recovery_key"`
		NewPassword string `json:"new_password"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	if resetGuard.blocked(body.Username) {
		writeJSON(w, 429, map[string]string{"error": "too many attempts; wait 15 minutes and try again"})
		return
	}
	if len(body.NewPassword) < minPasswordLen {
		writeJSON(w, 400, map[string]string{"error": "the new password must have at least 4 characters"})
		return
	}
	var id string
	var hash sql.NullString
	var active int
	err := s.db.QueryRow(`SELECT id, recovery_hash, is_active FROM app_user WHERE username=? AND deleted_at IS NULL`, body.Username).
		Scan(&id, &hash, &active)
	if err != nil || active == 0 || !hash.Valid || hash.String == "" ||
		bcrypt.CompareHashAndPassword([]byte(hash.String), []byte(normalizeRecoveryKey(body.RecoveryKey))) != nil {
		resetGuard.fail(body.Username)
		if s.log != nil {
			s.log.write("warn", "auth", "", body.Username, "password_reset_failed", "wrong username or recovery key")
		}
		writeJSON(w, 403, map[string]string{"error": "the username or recovery key is wrong"})
		return
	}
	resetGuard.clear(body.Username)
	now := nowISO()
	// the key is used up: a new one must be created after signing in
	if _, err := s.db.Exec(`UPDATE app_user SET password_hash=?, password_changed_at=?, recovery_hash=NULL, recovery_created_at=NULL, updated_at=? WHERE id=?`,
		hashSecret(body.NewPassword), now, now, id); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.endUserSessions(id)
	s.db.audit(id, "app_user", id, "update", map[string]string{"password": "reset with recovery key"})
	if s.log != nil {
		s.log.write("warn", "auth", id, body.Username, "password_reset", "password reset with recovery key")
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// GET /api/handover/officers — other logins on this PC that divisions can be
// handed to (e.g. an acting officer, or an officer coming back).
func (s *Server) handleHandoverOfficers(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	rows, err := s.db.queryMaps(`SELECT u.id AS user_id, u.username, u.is_active, COALESCE(o.full_name,'') AS full_name
		FROM app_user u JOIN officer o ON o.id=u.officer_id
		WHERE u.id<>? AND u.deleted_at IS NULL ORDER BY o.full_name`, sess.userID)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, orEmpty(rows))
}

// GET /api/handover/history — who held each of my current divisions, and when.
func (s *Server) handleHandoverHistory(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	divs := s.divisionIDsForUser(sess.userID)
	if len(divs) == 0 {
		writeJSON(w, 200, []any{})
		return
	}
	rows, err := s.db.queryMaps(`SELECT a.gn_division_id, g.gn_no, g.name_en, g.name_si, g.name_ta,
		o.full_name, a.start_date, COALESCE(a.end_date,'') AS end_date, a.is_current
		FROM officer_assignment a JOIN officer o ON o.id=a.officer_id JOIN gn_division g ON g.id=a.gn_division_id
		WHERE a.deleted_at IS NULL AND a.gn_division_id IN (`+placeholders(len(divs))+`)
		ORDER BY g.gn_code, a.start_date DESC, a.created_at DESC`, toAny(divs)...)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, orEmpty(rows))
}

// The acceptance statements each officer ticks on the handover screen. The
// wording is in the i18n files (handover_ack_<code>); the server only checks
// that every statement was accepted and keeps the codes with the handover.
var (
	handoverOutgoingAcks = []string{"out_records", "out_assets", "out_pending", "out_access"}
	handoverIncomingAcks = []string{"in_records", "in_assets", "in_pending", "in_responsibility"}
	handoverReasons      = []string{"retirement", "transfer", "promotion", "leave", "other"}
)

func allAccepted(want, got []string) bool {
	for _, w := range want {
		if !contains(got, w) {
			return false
		}
	}
	return true
}

type handoverReq struct {
	Password         string   `json:"password"` // the outgoing officer's password, to confirm
	DivisionIDs      []string `json:"division_ids"`
	HandoverDate     string   `json:"handover_date"` // YYYY-MM-DD, default today
	Reason           string   `json:"reason"`        // one of handoverReasons
	ReasonDetail     string   `json:"reason_detail"` // e.g. transfer order no., new posting
	Note             string   `json:"note"`
	OutgoingAccepted []string `json:"outgoing_accepted"`
	IncomingAccepted []string `json:"incoming_accepted"`
	ToUserID         string   `json:"to_user_id"`       // hand to an officer already on this PC, or…
	ToPassword       string   `json:"to_user_password"` // …that officer confirms with their password
	NewOfficer   *struct {
		FullName string `json:"full_name"`
		NIC      string `json:"nic"`
		Contact  string `json:"contact"`
		Email    string `json:"email"`
		Username string `json:"username"`
		Password string `json:"password"`
	} `json:"new_officer"` // …create the new officer and their login
}

// POST /api/handover — hand some or all of my divisions to another officer.
// Handing over every division signs the outgoing officer out and switches
// their login off; their records and history stay.
func (s *Server) handleHandover(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var req handoverReq
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	if !s.checkPassword(sess.userID, req.Password) {
		writeJSON(w, 403, map[string]string{"error": "your password is wrong"})
		return
	}
	mine := s.divisionIDsForUser(sess.userID)
	if len(req.DivisionIDs) == 0 {
		writeJSON(w, 400, map[string]string{"error": "choose at least one division to hand over"})
		return
	}
	seen := map[string]bool{}
	for _, d := range req.DivisionIDs {
		if !contains(mine, d) {
			writeJSON(w, 403, map[string]string{"error": "division not assigned to you"})
			return
		}
		seen[d] = true
	}
	handOverAll := len(seen) == len(mine)
	today := time.Now().Format("2006-01-02")
	if req.HandoverDate == "" {
		req.HandoverDate = today
	}
	if _, err := time.Parse("2006-01-02", req.HandoverDate); err != nil || req.HandoverDate > today {
		writeJSON(w, 400, map[string]string{"error": "the handover date must be today or earlier"})
		return
	}
	if !contains(handoverReasons, req.Reason) {
		writeJSON(w, 400, map[string]string{"error": "choose the reason for the handover"})
		return
	}
	req.ReasonDetail, req.Note = strings.TrimSpace(req.ReasonDetail), strings.TrimSpace(req.Note)
	if req.Reason == "other" && req.ReasonDetail == "" {
		writeJSON(w, 400, map[string]string{"error": "describe the reason for the handover"})
		return
	}
	if !allAccepted(handoverOutgoingAcks, req.OutgoingAccepted) {
		writeJSON(w, 400, map[string]string{"error": "the outgoing officer must tick every statement"})
		return
	}
	if !allAccepted(handoverIncomingAcks, req.IncomingAccepted) {
		writeJSON(w, 400, map[string]string{"error": "the incoming officer must tick every statement"})
		return
	}
	if (req.ToUserID == "") == (req.NewOfficer == nil) {
		writeJSON(w, 400, map[string]string{"error": "choose either a new officer or an officer already on this PC"})
		return
	}

	var fromOfficerID, fromName, lang string
	if err := s.db.QueryRow(`SELECT u.officer_id, o.full_name, u.language_pref FROM app_user u JOIN officer o ON o.id=u.officer_id WHERE u.id=?`,
		sess.userID).Scan(&fromOfficerID, &fromName, &lang); err != nil {
		writeJSON(w, 400, map[string]string{"error": "this user is not linked to an officer"})
		return
	}

	now := nowISO()
	tx, err := s.db.Begin()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	defer tx.Rollback()

	var toUserID, toOfficerID, toName, toUsername, recoveryKey string
	if req.NewOfficer != nil {
		n := req.NewOfficer
		n.FullName, n.Username = strings.TrimSpace(n.FullName), strings.TrimSpace(n.Username)
		if n.FullName == "" || n.Username == "" || len(n.Password) < minPasswordLen {
			writeJSON(w, 400, map[string]string{"error": "the new officer's name, a username and a password (4+ characters) are required"})
			return
		}
		var taken int
		_ = tx.QueryRow(`SELECT COUNT(*) FROM app_user WHERE username=?`, n.Username).Scan(&taken)
		if taken > 0 {
			writeJSON(w, 409, map[string]string{"error": "that username is already used on this PC"})
			return
		}
		toOfficerID, toUserID, toName, toUsername = newID(), newID(), n.FullName, n.Username
		if _, err := tx.Exec(`INSERT INTO officer(id,full_name,nic,contact,email,started_date,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?)`, toOfficerID, n.FullName, strings.TrimSpace(n.NIC), strings.TrimSpace(n.Contact),
			strings.TrimSpace(n.Email), req.HandoverDate, now, now); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		// the new officer starts with a recovery key, to give to the DS office
		recoveryKey = newRecoveryKey()
		if _, err := tx.Exec(`INSERT INTO app_user(id,officer_id,username,password_hash,role,scope_level,language_pref,is_active,
			recovery_hash,recovery_created_at,created_at,updated_at)
			VALUES(?,?,?,?,'gn_officer','gn',?,1,?,?,?,?)`, toUserID, toOfficerID, n.Username, hashSecret(n.Password), lang,
			hashSecret(normalizeRecoveryKey(recoveryKey)), now, now, now); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
	} else {
		if req.ToUserID == sess.userID {
			writeJSON(w, 400, map[string]string{"error": "you cannot hand over to yourself"})
			return
		}
		var toHash string
		if err := tx.QueryRow(`SELECT u.id, u.officer_id, o.full_name, u.username, u.password_hash FROM app_user u JOIN officer o ON o.id=u.officer_id
			WHERE u.id=? AND u.deleted_at IS NULL`, req.ToUserID).Scan(&toUserID, &toOfficerID, &toName, &toUsername, &toHash); err != nil {
			writeJSON(w, 400, map[string]string{"error": "that officer was not found"})
			return
		}
		// the incoming officer is present and confirms with their own password
		if bcrypt.CompareHashAndPassword([]byte(toHash), []byte(req.ToPassword)) != nil {
			writeJSON(w, 403, map[string]string{"error": "the incoming officer's password is wrong"})
			return
		}
		// an officer coming back: switch their login on again
		if _, err := tx.Exec(`UPDATE app_user SET is_active=1, updated_at=? WHERE id=?`, now, toUserID); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
	}

	subject := "Officer handover: " + fromName + " → " + toName
	transferNote := "Reason: " + req.Reason
	if req.ReasonDetail != "" {
		transferNote += " (" + req.ReasonDetail + ")"
	}
	if req.Note != "" {
		transferNote += ". " + req.Note
	}
	var divNames []string
	for _, d := range req.DivisionIDs {
		var name, no string
		_ = tx.QueryRow(`SELECT name_en, COALESCE(gn_no,'') FROM gn_division WHERE id=?`, d).Scan(&name, &no)
		if no != "" {
			name = no + " " + name
		}
		divNames = append(divNames, name)
	}
	for d := range seen {
		if _, err := tx.Exec(`UPDATE officer_assignment SET is_current=0, end_date=?, updated_at=?
			WHERE officer_id=? AND gn_division_id=? AND is_current=1 AND deleted_at IS NULL`,
			req.HandoverDate, now, fromOfficerID, d); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		var already int
		_ = tx.QueryRow(`SELECT COUNT(*) FROM officer_assignment WHERE officer_id=? AND gn_division_id=? AND is_current=1 AND deleted_at IS NULL`,
			toOfficerID, d).Scan(&already)
		if already == 0 {
			if _, err := tx.Exec(`INSERT INTO officer_assignment(id,officer_id,gn_division_id,start_date,is_current,created_at,updated_at)
				VALUES(?,?,?,?,1,?,?)`, newID(), toOfficerID, d, req.HandoverDate, now, now); err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
		}
		if _, err := tx.Exec(`INSERT INTO work_transfer(id,gn_division_id,transfer_date,from_officer,to_officer,subject,note,status,user_id,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,'completed',?,?,?)`, newID(), d, req.HandoverDate, fromName, toName, subject,
			transferNote, sess.userID, now, now); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
	}
	// the new officer opens in a division they now hold
	var toActive string
	_ = tx.QueryRow(`SELECT COALESCE(active_division_id,'') FROM app_user WHERE id=?`, toUserID).Scan(&toActive)
	if toActive == "" || seen[toActive] {
		for _, d := range req.DivisionIDs {
			toActive = d
			break
		}
		tx.Exec(`UPDATE app_user SET active_division_id=?, updated_at=? WHERE id=?`, toActive, now, toUserID)
	}
	if handOverAll {
		if _, err := tx.Exec(`UPDATE app_user SET is_active=0, active_division_id=NULL, updated_at=? WHERE id=?`, now, sess.userID); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
	} else if seen[sess.activeDivision] {
		// stay signed in, in a division still held
		for _, d := range mine {
			if !seen[d] {
				sess.activeDivision = d
				tx.Exec(`UPDATE app_user SET active_division_id=?, updated_at=? WHERE id=?`, d, now, sess.userID)
				break
			}
		}
	}
	handoverID := newID()
	divJSON, _ := json.Marshal(req.DivisionIDs)
	outJSON, _ := json.Marshal(handoverOutgoingAcks)
	inJSON, _ := json.Marshal(handoverIncomingAcks)
	full := 0
	if handOverAll {
		full = 1
	}
	if _, err := tx.Exec(`INSERT INTO officer_handover(id,handover_date,from_officer_id,from_officer,to_officer_id,to_officer,to_username,
		reason,reason_detail,note,division_ids,division_names,full_handover,outgoing_accepted,incoming_accepted,accepted_at,user_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, handoverID, req.HandoverDate, fromOfficerID, fromName, toOfficerID, toName, toUsername,
		req.Reason, req.ReasonDetail, req.Note, string(divJSON), strings.Join(divNames, ", "), full,
		string(outJSON), string(inJSON), now, sess.userID, now); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if err := tx.Commit(); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}

	s.db.audit(sess.userID, "officer_handover", handoverID, "create", map[string]any{
		"from_officer": fromName, "to_officer": toName, "divisions": req.DivisionIDs, "date": req.HandoverDate,
		"reason": req.Reason, "all": handOverAll})
	s.db.audit(sess.userID, "officer_assignment", toOfficerID, "handover", map[string]any{
		"from_officer": fromName, "to_officer": toName, "divisions": req.DivisionIDs, "date": req.HandoverDate, "all": handOverAll})
	if s.log != nil {
		s.log.write("info", "admin", sess.userID, sess.username, "officer_handover",
			fromName+" → "+toName+" ("+toUsername+"), "+req.HandoverDate+", reason: "+req.Reason)
	}
	printToken := s.newPrintToken(handoverID)
	if handOverAll {
		s.endUserSessions(sess.userID)
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1})
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "id": handoverID, "to_officer": toName, "to_username": toUsername,
		"recovery_key": recoveryKey, "signed_out": handOverAll, "active_division": sess.activeDivision,
		"print_url": "/report/handover/" + handoverID + "?t=" + printToken,
	})
}

// GET /api/handover/register — past handovers that touched my divisions (or
// that I recorded), newest first.
func (s *Server) handleHandoverRegister(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var officerID string
	_ = s.db.QueryRow(`SELECT COALESCE(officer_id,'') FROM app_user WHERE id=?`, sess.userID).Scan(&officerID)
	where := []string{"from_officer_id=?", "to_officer_id=?", "user_id=?"}
	args := []any{officerID, officerID, sess.userID}
	// earlier handovers of the divisions I hold now, whoever made them
	for _, d := range s.divisionIDsForUser(sess.userID) {
		where = append(where, "division_ids LIKE ?")
		args = append(args, `%"`+d+`"%`)
	}
	rows, err := s.db.queryMaps(`SELECT id, handover_date, from_officer, to_officer, to_username, reason, COALESCE(reason_detail,'') AS reason_detail,
		COALESCE(note,'') AS note, division_names, full_handover, outgoing_accepted, incoming_accepted, accepted_at
		FROM officer_handover WHERE `+strings.Join(where, " OR ")+`
		ORDER BY handover_date DESC, created_at DESC LIMIT 200`, args...)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	for _, row := range rows {
		for _, k := range []string{"outgoing_accepted", "incoming_accepted"} {
			var codes []string
			_ = json.Unmarshal([]byte(asString(row[k])), &codes)
			row[k] = codes
		}
	}
	writeJSON(w, 200, orEmpty(rows))
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	}
	return ""
}

// Print tokens let the outgoing officer print the handover record right after
// a full handover, when they have just been signed out. One per handover,
// valid for an hour; anyone signed in who can see the handover can print it
// from the register at any time.
type printToken struct {
	id      string
	expires time.Time
}

var handoverPrintTokens sync.Map // token -> printToken

func (s *Server) newPrintToken(id string) string {
	tok := sessionToken()
	handoverPrintTokens.Store(tok, printToken{id: id, expires: time.Now().Add(time.Hour)})
	return tok
}

func (s *Server) handoverVisible(userID, id string) bool {
	var officerID string
	_ = s.db.QueryRow(`SELECT COALESCE(officer_id,'') FROM app_user WHERE id=?`, userID).Scan(&officerID)
	var fromID, toID, recBy, divs string
	if err := s.db.QueryRow(`SELECT COALESCE(from_officer_id,''), COALESCE(to_officer_id,''), COALESCE(user_id,''), division_ids
		FROM officer_handover WHERE id=?`, id).Scan(&fromID, &toID, &recBy, &divs); err != nil {
		return false
	}
	if officerID != "" && (fromID == officerID || toID == officerID) || recBy == userID {
		return true
	}
	for _, d := range s.divisionIDsForUser(userID) {
		if strings.Contains(divs, `"`+d+`"`) {
			return true
		}
	}
	return false
}

// GET /report/handover/{id} — the printable handover record, with the
// statements both officers accepted and lines for signatures.
func (s *Server) handleHandoverReport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ok := false
	if sess := s.currentSession(r); sess != nil {
		ok = s.handoverVisible(sess.userID, id)
	}
	if !ok {
		if v, found := handoverPrintTokens.Load(r.URL.Query().Get("t")); found {
			pt := v.(printToken)
			ok = pt.id == id && time.Now().Before(pt.expires)
		}
	}
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	rows, err := s.db.queryMaps(`SELECT h.*, COALESCE(fo.nic,'') AS from_nic, COALESCE(tof.nic,'') AS to_nic
		FROM officer_handover h LEFT JOIN officer fo ON fo.id=h.from_officer_id LEFT JOIN officer tof ON tof.id=h.to_officer_id
		WHERE h.id=?`, id)
	if err != nil || len(rows) == 0 {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	h := rows[0]
	lab := reportLabels(s.reportLang(r))
	tr := func(k string) string {
		if v, ok := lab[k]; ok {
			return v
		}
		return k
	}
	var b strings.Builder
	b.WriteString(`<h1>` + esc(tr("handover_record")) + `</h1>`)
	reason := tr("handover_reason_" + asString(h["reason"]))
	if d := asString(h["reason_detail"]); d != "" {
		reason += " — " + d
	}
	kv := func(k string, v any) { b.WriteString(`<div><b>` + esc(tr(k)) + `</b> ` + esc(v) + `</div>`) }
	b.WriteString(`<div class="kv">`)
	kv("handover_date", h["handover_date"])
	kv("handover_reason", reason)
	kv("handover_outgoing", h["from_officer"])
	kv("handover_incoming", h["to_officer"])
	kv("nic", h["from_nic"])
	kv("nic", h["to_nic"])
	kv("handover_divisions", h["division_names"])
	kv("username", h["to_username"])
	b.WriteString(`</div>`)
	if n := asString(h["note"]); n != "" {
		b.WriteString(`<h2>` + esc(tr("handover_note")) + `</h2><p style="white-space:pre-wrap;font-size:.85rem">` + esc(n) + `</p>`)
	}
	section := func(title, col, who string) {
		var codes []string
		_ = json.Unmarshal([]byte(asString(h[col])), &codes)
		b.WriteString(`<h2>` + esc(tr(title)) + `</h2><ul style="font-size:.85rem;margin:0 0 10px 0;padding-left:0;list-style:none">`)
		for _, c := range codes {
			b.WriteString(`<li style="margin:4px 0">☑ ` + esc(tr("handover_ack_"+c)) + `</li>`)
		}
		b.WriteString(`</ul><table style="margin-top:28px"><tr><td style="border:0;width:50%">………………………………………<br>` + esc(who) +
			`</td><td style="border:0">………………………<br>` + esc(tr("date")) + `</td></tr></table>`)
	}
	section("handover_outgoing_accepts", "outgoing_accepted", asString(h["from_officer"]))
	section("handover_incoming_accepts", "incoming_accepted", asString(h["to_officer"]))
	b.WriteString(`<p class="muted" style="font-size:.75rem;margin-top:24px">` + esc(tr("handover_accepted_at")) + ` ` +
		esc(strings.Replace(strings.TrimSuffix(asString(h["accepted_at"]), "Z"), "T", " ", 1)) + ` UTC</p>`)
	writeHTML(w, reportPage(tr("handover_record"), s.officeName(), b.String()))
}
