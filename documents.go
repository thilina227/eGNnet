package main

import (
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Document reports: the officer's register of documents issued or certified
// for people in the division (character certificates, residence certificates,
// NIC applications, income certificates, permits...). Each record can carry
// pictures: the document itself, the requester, their ID card. Pictures are
// files under <app-data>/documents/<report-id>/, like member photos.

var docStatuses = []string{"pending", "issued", "forwarded", "rejected"}

var docPhotoKinds = []string{"document", "requester", "id_card", "other"}

// maxDocPhotos caps the pictures on one record (keeps the data folder sane).
const maxDocPhotos = 30

func (s *Server) docDir(reportID string) string {
	return filepath.Join(s.dataDir, "documents", filepath.Base(reportID))
}

// docVisible returns the report's division if it exists and the user may see it.
func (s *Server) docVisible(userID, id string) (string, bool) {
	var div string
	if err := s.db.QueryRow(`SELECT gn_division_id FROM document_report WHERE id=? AND deleted_at IS NULL`, id).Scan(&div); err != nil {
		return "", false
	}
	return div, contains(s.divisionIDsForUser(userID), div)
}

func (s *Server) isDocType(code string) bool {
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM lookup_option WHERE category='document_type' AND code=?`, code).Scan(&n)
	return n > 0
}

// memberInDivision reports whether the member lives in a household of div.
func (s *Server) memberInDivision(memberID, div string) bool {
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM member m JOIN household h ON h.id=m.household_id
		WHERE m.id=? AND m.deleted_at IS NULL AND h.deleted_at IS NULL AND h.gn_division_id=?`, memberID, div).Scan(&n)
	return n > 0
}

type docFilter struct {
	divs                         []string
	docType, status, from, to, q string
	member                       string
}

func (s *Server) docFilterFrom(r *http.Request, sess *session) docFilter {
	q := r.URL.Query()
	return docFilter{
		divs: s.scopedDivisions(sess), docType: q.Get("type"), status: q.Get("status"),
		from: q.Get("from"), to: q.Get("to"), q: strings.TrimSpace(q.Get("q")), member: q.Get("member"),
	}
}

// queryDocs lists document reports matching f, newest first.
func (s *Server) queryDocs(f docFilter, limit int) ([]map[string]any, error) {
	if len(f.divs) == 0 {
		return nil, nil
	}
	where := []string{"d.deleted_at IS NULL", "d.gn_division_id IN (" + placeholders(len(f.divs)) + ")"}
	args := toAny(f.divs)
	if f.docType != "" {
		where = append(where, "d.doc_type=?")
		args = append(args, f.docType)
	}
	if f.status != "" {
		where = append(where, "d.status=?")
		args = append(args, f.status)
	}
	if f.from != "" {
		where = append(where, "d.request_date >= ?")
		args = append(args, f.from)
	}
	if f.to != "" {
		where = append(where, "d.request_date <= ?")
		args = append(args, f.to)
	}
	if f.member != "" {
		where = append(where, "d.requester_member_id=?")
		args = append(args, f.member)
	}
	if f.q != "" {
		where = append(where, `(d.requester_name LIKE ? OR d.requester_nic LIKE ? OR d.reference_no LIKE ?
			OR d.purpose LIKE ? OR d.note LIKE ? OR d.doc_type_other LIKE ?)`)
		like := "%" + f.q + "%"
		args = append(args, like, like, like, like, like, like)
	}
	return s.db.queryMaps(`SELECT d.id, d.gn_division_id, d.doc_type, d.doc_type_other, d.reference_no,
		d.request_date, d.issue_date, d.status, d.purpose, d.requester_member_id, d.requester_name,
		d.requester_nic, d.requester_address, d.requester_phone, d.note, d.created_at, d.updated_at,
		COALESCE(o.full_name, u.username, '') AS recorded_by,
		(SELECT COUNT(*) FROM document_report_photo p WHERE p.report_id=d.id) AS photo_count
		FROM document_report d
		LEFT JOIN app_user u ON u.id=d.user_id
		LEFT JOIN officer o ON o.id=u.officer_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY COALESCE(d.request_date, substr(d.created_at,1,10)) DESC, d.created_at DESC LIMIT `+fmt.Sprint(limit), args...)
}

// GET /api/documents?type=&status=&from=&to=&q=&member=
func (s *Server) handleDocList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.queryDocs(s.docFilterFrom(r, sessionFrom(r)), 1000)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, orEmpty(rows))
}

func (s *Server) docPhotos(reportID string) []map[string]any {
	rows, _ := s.db.queryMaps(`SELECT id, kind, caption, created_at FROM document_report_photo
		WHERE report_id=? ORDER BY created_at, rowid`, reportID)
	return orEmpty(rows)
}

// GET /api/documents/{id} — the record with its pictures.
func (s *Server) handleDocGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.docVisible(sessionFrom(r).userID, id); !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	rows, err := s.db.queryMaps(`SELECT * FROM document_report WHERE id=?`, id)
	if err != nil || len(rows) == 0 {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	rows[0]["photos"] = s.docPhotos(id)
	writeJSON(w, 200, rows[0])
}

var docFields = []string{"doc_type", "doc_type_other", "reference_no", "request_date", "issue_date", "status",
	"purpose", "requester_member_id", "requester_name", "requester_nic", "requester_address", "requester_phone", "note"}

// docValues trims the posted fields and checks them. div is the record's division.
func (s *Server) docValues(body map[string]any, div string, partial bool) (map[string]any, string) {
	v := map[string]any{}
	for _, f := range docFields {
		raw, ok := body[f]
		if !ok {
			continue
		}
		str, _ := raw.(string)
		str = strings.TrimSpace(str)
		if f == "requester_nic" {
			str = strings.ToUpper(str)
		}
		if str == "" {
			v[f] = nil
		} else {
			v[f] = str
		}
	}
	if t, ok := v["doc_type"]; ok || !partial {
		ts, _ := t.(string)
		if !s.isDocType(ts) {
			return nil, "choose a document type"
		}
	}
	if st, ok := v["status"]; ok {
		ss, _ := st.(string)
		if ss == "" {
			delete(v, "status") // keep the current / default status
		} else if !contains(docStatuses, ss) {
			return nil, "unknown status"
		}
	}
	if m, ok := v["requester_member_id"].(string); ok && !s.memberInDivision(m, div) {
		return nil, "requester is not a member in this division"
	}
	return v, ""
}

// POST /api/documents  {gn_division_id, doc_type, ...}
func (s *Server) handleDocCreate(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var body map[string]any
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	div, _ := body["gn_division_id"].(string)
	if div == "" {
		div = sess.activeDivision
	}
	if div == "" || !contains(s.divisionIDsForUser(sess.userID), div) {
		writeJSON(w, 403, map[string]string{"error": "division not assigned to you"})
		return
	}
	v, msg := s.docValues(body, div, false)
	if msg != "" {
		writeJSON(w, 400, map[string]string{"error": msg})
		return
	}
	s.fillRequesterFromMember(v)
	if v["requester_name"] == nil && v["requester_nic"] == nil {
		writeJSON(w, 400, map[string]string{"error": "enter the requester's name or NIC"})
		return
	}
	now := nowISO()
	if v["request_date"] == nil {
		v["request_date"] = now[:10]
	}
	if v["status"] == nil {
		v["status"] = "pending"
	}
	id := newID()
	cols := []string{"id", "gn_division_id", "user_id", "created_at", "updated_at"}
	args := []any{id, div, sess.userID, now, now}
	for _, f := range docFields {
		if val, ok := v[f]; ok {
			cols = append(cols, f)
			args = append(args, val)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO document_report(`+strings.Join(cols, ",")+`) VALUES(`+placeholders(len(cols))+`)`, args...); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.db.audit(sess.userID, "document_report", id, "create", map[string]any{"doc_type": v["doc_type"]})
	writeJSON(w, 200, map[string]any{"id": id})
}

// fillRequesterFromMember copies a linked member's name/NIC/address/phone into
// fields the officer left empty, so the record reads on its own.
func (s *Server) fillRequesterFromMember(v map[string]any) {
	mid, _ := v["requester_member_id"].(string)
	if mid == "" {
		return
	}
	rows, _ := s.db.queryMaps(`SELECT COALESCE(NULLIF(m.full_name_en,''), m.full_name_si) AS name, m.nic,
		COALESCE(NULLIF(h.address,''), h.village) AS address, COALESCE(NULLIF(m.mobile,''), h.phone_mobile, h.phone_home) AS phone
		FROM member m JOIN household h ON h.id=m.household_id WHERE m.id=?`, mid)
	if len(rows) == 0 {
		return
	}
	for field, col := range map[string]string{"requester_name": "name", "requester_nic": "nic", "requester_address": "address", "requester_phone": "phone"} {
		if v[field] == nil {
			if str, _ := rows[0][col].(string); str != "" {
				if field == "requester_nic" {
					str = strings.ToUpper(str)
				}
				v[field] = str
			}
		}
	}
}

// PUT /api/documents/{id}
func (s *Server) handleDocUpdate(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := r.PathValue("id")
	div, ok := s.docVisible(sess.userID, id)
	if !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	var body map[string]any
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	v, msg := s.docValues(body, div, true)
	if msg != "" {
		writeJSON(w, 400, map[string]string{"error": msg})
		return
	}
	s.fillRequesterFromMember(v)
	set := []string{"updated_at=?"}
	args := []any{nowISO()}
	for _, f := range docFields {
		if val, ok := v[f]; ok {
			set = append(set, f+"=?")
			args = append(args, val)
		}
	}
	args = append(args, id)
	if _, err := s.db.Exec(`UPDATE document_report SET `+strings.Join(set, ",")+` WHERE id=?`, args...); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.db.audit(sess.userID, "document_report", id, "update", nil)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// DELETE /api/documents/{id} — soft delete; pictures stay on disk with the record.
func (s *Server) handleDocDelete(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := r.PathValue("id")
	if _, ok := s.docVisible(sess.userID, id); !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	s.db.Exec(`UPDATE document_report SET deleted_at=? WHERE id=?`, nowISO(), id)
	s.db.audit(sess.userID, "document_report", id, "delete", nil)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// GET /api/document-requesters?q= — members of the active division matching a
// name, NIC or household number, to link as the requester. People who moved away
// may still ask for a document, so only the deceased are left out.
func (s *Server) handleDocRequesterSearch(w http.ResponseWriter, r *http.Request) {
	divs := s.scopedDivisions(sessionFrom(r))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(divs) == 0 || len([]rune(q)) < 2 {
		writeJSON(w, 200, []any{})
		return
	}
	like := "%" + q + "%"
	args := append(toAny(divs), like, like, strings.ToUpper(q)+"%", q)
	rows, err := s.db.queryMaps(`SELECT m.id, m.full_name_en, m.full_name_si, m.nic, m.dob, m.photo_path, m.updated_at,
		h.household_number, COALESCE(NULLIF(h.address,''), h.village) AS address,
		COALESCE(NULLIF(m.mobile,''), h.phone_mobile, h.phone_home) AS phone
		FROM member m JOIN household h ON h.id=m.household_id
		WHERE m.deleted_at IS NULL AND m.status<>'deceased' AND h.deleted_at IS NULL AND h.gn_division_id IN (`+placeholders(len(divs))+`)
		AND (m.full_name_en LIKE ? OR m.full_name_si LIKE ? OR UPPER(m.nic) LIKE ? OR h.household_number=?)
		ORDER BY m.full_name_en LIMIT 20`, args...)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, orEmpty(rows))
}

// POST /api/documents/{id}/photos — multipart: photo (file), kind, caption.
func (s *Server) handleDocPhotoUpload(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := r.PathValue("id")
	if _, ok := s.docVisible(sess.userID, id); !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM document_report_photo WHERE report_id=?`, id).Scan(&n)
	if n >= maxDocPhotos {
		writeJSON(w, 400, map[string]string{"error": fmt.Sprintf("at most %d pictures per record", maxDocPhotos)})
		return
	}
	pid := newID()
	name, status, msg := saveUploadedImage(w, r, "photo", s.docDir(id), pid, nil)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	kind := r.FormValue("kind")
	if !contains(docPhotoKinds, kind) {
		kind = "document"
	}
	caption := strings.TrimSpace(r.FormValue("caption"))
	if _, err := s.db.Exec(`INSERT INTO document_report_photo(id,report_id,kind,file_name,caption,created_at) VALUES(?,?,?,?,?,?)`,
		pid, id, kind, name, caption, nowISO()); err != nil {
		_ = os.Remove(filepath.Join(s.docDir(id), name))
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.db.Exec(`UPDATE document_report SET updated_at=? WHERE id=?`, nowISO(), id)
	s.db.audit(sess.userID, "document_report", id, "update", map[string]string{"photo_added": kind})
	writeJSON(w, 200, map[string]any{"id": pid})
}

// docPhoto looks up a picture the user may see: its report id and file name.
func (s *Server) docPhoto(userID, pid string) (reportID, file string, ok bool) {
	if err := s.db.QueryRow(`SELECT report_id, file_name FROM document_report_photo WHERE id=?`, pid).Scan(&reportID, &file); err != nil {
		return "", "", false
	}
	_, ok = s.docVisible(userID, reportID)
	return reportID, file, ok
}

// GET /api/document-photos/{pid}
func (s *Server) handleDocPhotoGet(w http.ResponseWriter, r *http.Request) {
	reportID, file, ok := s.docPhoto(sessionFrom(r).userID, r.PathValue("pid"))
	if !ok {
		http.Error(w, "not found", 404)
		return
	}
	w.Header().Set("Content-Type", contentTypeForExt(filepath.Ext(file)))
	w.Header().Set("Cache-Control", "private, max-age=86400") // a picture never changes under its id
	http.ServeFile(w, r, filepath.Join(s.docDir(reportID), filepath.Base(file)))
}

// DELETE /api/document-photos/{pid}
func (s *Server) handleDocPhotoDelete(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	pid := r.PathValue("pid")
	reportID, file, ok := s.docPhoto(sess.userID, pid)
	if !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	s.db.Exec(`DELETE FROM document_report_photo WHERE id=?`, pid)
	_ = os.Remove(filepath.Join(s.docDir(reportID), filepath.Base(file)))
	s.db.Exec(`UPDATE document_report SET updated_at=? WHERE id=?`, nowISO(), reportID)
	s.db.audit(sess.userID, "document_report", reportID, "update", map[string]string{"photo_removed": pid})
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---- printable pages ----

type docLabels struct {
	tr  func(string) string
	lab func(cat, code string) string
}

func (s *Server) docReportLabels(lang string) docLabels {
	L := reportLabels(lang)
	lk := s.lookupLabels(lang)
	return docLabels{
		tr: func(k string) string {
			if v, ok := L[k]; ok {
				return v
			}
			return k
		},
		lab: func(cat, code string) string {
			if v, ok := lk[cat+"|"+code]; ok {
				return v
			}
			return code
		},
	}
}

func (l docLabels) docTypeName(d map[string]any) string {
	code := fmt.Sprint(orNil(d["doc_type"]))
	name := l.lab("document_type", code)
	if other := fmt.Sprint(orNil(d["doc_type_other"])); other != "" {
		if code == "other" {
			return other
		}
		name += " — " + other
	}
	return name
}

func (s *Server) divisionTitle(div, lang string) string {
	if drow, _ := s.db.queryMaps(`SELECT gn_no, name_en, name_si, name_ta FROM gn_division WHERE id=?`, div); len(drow) > 0 {
		return gnLabel(drow[0]["gn_no"], drow[0]["name_"+lang], drow[0]["name_en"])
	}
	return ""
}

// GET /report/documents?type=&status=&from=&to=&q=&lang= — the document register.
func (s *Server) handleDocRegisterReport(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	f := s.docFilterFrom(r, sess)
	rows, err := s.queryDocs(f, 5000)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	lang := s.reportLang(r)
	l := s.docReportLabels(lang)
	var b strings.Builder
	fmt.Fprintf(&b, `<h1>%s</h1>`, html.EscapeString(l.tr("document_register")))
	var meta []string
	if len(f.divs) == 1 {
		meta = append(meta, html.EscapeString(l.tr("gn_division"))+": "+s.divisionTitle(f.divs[0], lang))
	}
	if f.docType != "" {
		meta = append(meta, html.EscapeString(l.tr("document_type"))+": "+esc(l.lab("document_type", f.docType)))
	}
	if f.status != "" {
		meta = append(meta, html.EscapeString(l.tr("status"))+": "+esc(l.tr("doc_status_"+f.status)))
	}
	if f.from != "" || f.to != "" {
		meta = append(meta, esc(f.from)+" – "+esc(f.to))
	}
	if f.q != "" {
		meta = append(meta, html.EscapeString(l.tr("search"))+": "+esc(f.q))
	}
	fmt.Fprintf(&b, `<p class="muted">%s</p>`, strings.Join(meta, " · "))
	if len(rows) == 0 {
		fmt.Fprintf(&b, `<p class="empty">%s</p>`, html.EscapeString(l.tr("no_results")))
	} else {
		fmt.Fprintf(&b, `<table><thead><tr><th>#</th><th>%s</th><th>%s</th><th>%s</th><th>%s</th><th>%s</th><th>%s</th><th>%s</th></tr></thead><tbody>`,
			l.tr("request_date"), l.tr("document_type"), l.tr("reference_no"), l.tr("requester"), l.tr("nic"), l.tr("status"), l.tr("issue_date"))
		for i, d := range rows {
			fmt.Fprintf(&b, `<tr><td>%d</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`,
				i+1, esc(orNil(d["request_date"])), esc(l.docTypeName(d)), esc(orNil(d["reference_no"])),
				esc(orNil(d["requester_name"])), esc(orNil(d["requester_nic"])),
				esc(l.tr("doc_status_"+fmt.Sprint(orNil(d["status"])))), esc(orNil(d["issue_date"])))
		}
		b.WriteString(`</tbody></table>`)
		fmt.Fprintf(&b, `<p class="muted">%s: %d</p>`, html.EscapeString(l.tr("total")), len(rows))
	}
	writeHTML(w, reportPage(s.officeName()+" — "+l.tr("document_register"), s.officeName(), b.String()))
}

// GET /report/document/{id}?lang= — one record with its pictures.
func (s *Server) handleDocReport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	div, ok := s.docVisible(sessionFrom(r).userID, id)
	if !ok {
		http.Error(w, "not found", 404)
		return
	}
	rows, _ := s.db.queryMaps(`SELECT * FROM document_report WHERE id=?`, id)
	if len(rows) == 0 {
		http.Error(w, "not found", 404)
		return
	}
	d := rows[0]
	lang := s.reportLang(r)
	l := s.docReportLabels(lang)
	var b strings.Builder
	b.WriteString(`<style>.kv b{min-width:190px;padding-right:8px}</style>`) // longer labels than the household report
	fmt.Fprintf(&b, `<h1>%s</h1><p class="muted">%s: %s</p>`, esc(l.docTypeName(d)), html.EscapeString(l.tr("gn_division")), s.divisionTitle(div, lang))
	kv := func(k string, v any) {
		fmt.Fprintf(&b, `<div><b>%s</b>%s</div>`, html.EscapeString(l.tr(k)), esc(orNil(v)))
	}
	fmt.Fprintf(&b, `<h2>%s</h2><div class="kv">`, html.EscapeString(l.tr("document_details")))
	kv("reference_no", d["reference_no"])
	kv("status", l.tr("doc_status_"+fmt.Sprint(orNil(d["status"]))))
	kv("request_date", d["request_date"])
	kv("issue_date", d["issue_date"])
	b.WriteString(`</div>`)
	if p := fmt.Sprint(orNil(d["purpose"])); p != "" {
		fmt.Fprintf(&b, `<p><b>%s:</b> %s</p>`, html.EscapeString(l.tr("purpose")), esc(p))
	}
	fmt.Fprintf(&b, `<h2>%s</h2><div class="kv">`, html.EscapeString(l.tr("requester")))
	kv("full_name", d["requester_name"])
	kv("nic", d["requester_nic"])
	kv("address", d["requester_address"])
	kv("phone_mobile", d["requester_phone"])
	b.WriteString(`</div>`)
	if n := fmt.Sprint(orNil(d["note"])); n != "" {
		fmt.Fprintf(&b, `<p><b>%s:</b> %s</p>`, html.EscapeString(l.tr("note")), esc(n))
	}
	if photos := s.docPhotos(id); len(photos) > 0 {
		fmt.Fprintf(&b, `<h2>%s (%d)</h2><div style="display:grid;grid-template-columns:repeat(2,1fr);gap:12px">`, html.EscapeString(l.tr("doc_photos")), len(photos))
		for _, p := range photos {
			cap := l.tr("photo_kind_" + fmt.Sprint(orNil(p["kind"])))
			if c := fmt.Sprint(orNil(p["caption"])); c != "" {
				cap += " — " + c
			}
			fmt.Fprintf(&b, `<figure style="margin:0;break-inside:avoid"><img src="/api/document-photos/%s" style="width:100%%;max-height:320px;object-fit:contain;border:1px solid #e2e8e4;border-radius:6px"><figcaption class="muted" style="font-size:.78rem">%s</figcaption></figure>`,
				esc(p["id"]), esc(cap))
		}
		b.WriteString(`</div>`)
	}
	writeHTML(w, reportPage(s.officeName()+" — "+l.tr("document_reports"), s.officeName(), b.String()))
}
