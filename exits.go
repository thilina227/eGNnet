package main

// Deaths and departures. When a person dies, moves out of the GN division or
// is no longer a resident for some other reason, the officer records an exit:
// the reason, the date and a few details. The person stays in the database, but
// member.status stops being 'active', which takes them out of every list,
// search, count, export and report about current residents. The exits
// themselves are listed here, per period, with their own printout and CSV.
//
// Each exit is a row of its own (member_exit), so someone who leaves, moves
// back and leaves again counts once for each departure.

import (
	"database/sql"
	"encoding/csv"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const reasonDeceased = "deceased"

// occupiedSQL (alias h) leaves out households whose recorded members have all
// died or left. A household with no members entered yet still counts.
const occupiedSQL = `(EXISTS (SELECT 1 FROM member om WHERE om.household_id=h.id AND om.deleted_at IS NULL AND om.status='active')
	OR NOT EXISTS (SELECT 1 FROM member om WHERE om.household_id=h.id AND om.deleted_at IS NULL))`

type exitBody struct {
	Reason      string `json:"reason"`
	ReasonOther string `json:"reason_other"`
	ExitDate    string `json:"exit_date"`
	Destination string `json:"destination"`
	ReferenceNo string `json:"reference_no"`
	Note        string `json:"note"`
	// create only
	AlsoMembers []string `json:"also_members"` // others of the same household leaving with this person
	NewHeadID   string   `json:"new_head_id"`  // who becomes head when the head dies or leaves
}

func validDate(v string) bool {
	_, err := time.Parse("2006-01-02", v)
	return err == nil
}

func today() string { return time.Now().Format("2006-01-02") }

// cleanExit trims the details and checks reason and date; it returns a message for
// the officer when something is wrong.
func (s *Server) cleanExit(b *exitBody) string {
	for _, p := range []*string{&b.Reason, &b.ReasonOther, &b.ExitDate, &b.Destination, &b.ReferenceNo, &b.Note} {
		*p = strings.TrimSpace(*p)
	}
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM lookup_option WHERE category='exit_reason' AND code=?`, b.Reason).Scan(&n)
	if n == 0 {
		return "choose a reason"
	}
	if b.Reason != "other" {
		b.ReasonOther = ""
	} else if b.ReasonOther == "" {
		return "describe the reason"
	}
	if b.Reason == reasonDeceased {
		b.Destination = ""
	}
	if !validDate(b.ExitDate) {
		return "enter the date"
	}
	if b.ExitDate > today() {
		return "the date cannot be in the future"
	}
	return ""
}

// checkExitDate compares the date with the person's birth and with their other
// departures. exitID is the exit being edited, empty for a new one. An open exit
// is the person's latest, so it must follow every return; a closed one only
// those before it.
func (s *Server) checkExitDate(memberID, exitID, date string, open bool) string {
	var dob, lastReturn string
	s.db.QueryRow(`SELECT COALESCE(dob,'') FROM member WHERE id=?`, memberID).Scan(&dob)
	if validDate(dob) && date < dob {
		return "the date is before the person's date of birth"
	}
	s.db.QueryRow(`SELECT COALESCE(MAX(return_date),'') FROM member_exit
		WHERE member_id=? AND id<>? AND deleted_at IS NULL AND (? OR exit_date<=?)`, memberID, exitID, open, date).Scan(&lastReturn)
	if date < lastReturn {
		return "the date is before the person moved back on " + lastReturn
	}
	return ""
}

// exitRow is what the edit handlers need to know about a recorded exit.
type exitRow struct{ memberID, reason, exitDate, returnDate string }

// exitVisible loads an exit if it belongs to one of the user's divisions.
func (s *Server) exitVisible(userID, id string) (exitRow, bool) {
	var e exitRow
	var div string
	err := s.db.QueryRow(`SELECT x.member_id, x.reason, x.exit_date, COALESCE(x.return_date,''), h.gn_division_id
		FROM member_exit x JOIN member m ON m.id=x.member_id JOIN household h ON h.id=m.household_id
		WHERE x.id=? AND x.deleted_at IS NULL AND m.deleted_at IS NULL AND h.deleted_at IS NULL`, id).
		Scan(&e.memberID, &e.reason, &e.exitDate, &e.returnDate, &div)
	return e, err == nil && contains(s.divisionIDsForUser(userID), div)
}

// POST /api/members/{id}/exit — record that a person (and optionally others of
// the same household) died or left.
func (s *Server) handleExitCreate(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := r.PathValue("id")
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	var body exitBody
	if err := readJSON(r, &body); err != nil {
		fail(400, "bad request")
		return
	}
	var hid, div string
	err := s.db.QueryRow(`SELECT h.id, h.gn_division_id FROM member m JOIN household h ON h.id=m.household_id
		WHERE m.id=? AND m.deleted_at IS NULL AND h.deleted_at IS NULL`, id).Scan(&hid, &div)
	if err == sql.ErrNoRows {
		fail(404, "person not found")
		return
	} else if err != nil {
		fail(500, err.Error())
		return
	}
	if !contains(s.divisionIDsForUser(sess.userID), div) {
		fail(403, "division not assigned to you")
		return
	}
	if msg := s.cleanExit(&body); msg != "" {
		fail(400, msg)
		return
	}
	ids := []string{id}
	for _, m := range body.AlsoMembers {
		if !contains(ids, m) {
			ids = append(ids, m)
		}
	}
	isCurrent := func(mid string) bool {
		var n int
		s.db.QueryRow(`SELECT COUNT(*) FROM member WHERE id=? AND household_id=? AND deleted_at IS NULL AND status='active'`, mid, hid).Scan(&n)
		return n == 1
	}
	for _, m := range ids {
		if !isCurrent(m) {
			fail(409, "this person is not a current member of the household")
			return
		}
		if msg := s.checkExitDate(m, "", body.ExitDate, true); msg != "" {
			fail(400, msg)
			return
		}
	}
	if body.NewHeadID != "" && (contains(ids, body.NewHeadID) || !isCurrent(body.NewHeadID)) {
		fail(400, "the new head must be a current member of the household")
		return
	}

	now := nowISO()
	tx, err := s.db.Begin()
	if err != nil {
		fail(500, err.Error())
		return
	}
	defer tx.Rollback()
	exec := func(q string, args ...any) {
		if err == nil {
			_, err = tx.Exec(q, args...)
		}
	}
	exitIDs := []string{}
	for _, m := range ids {
		xid := newID()
		exitIDs = append(exitIDs, xid)
		exec(`INSERT INTO member_exit(id,member_id,reason,reason_other,exit_date,destination,reference_no,note,user_id,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`, xid, m, body.Reason, nullIfEmpty(body.ReasonOther), body.ExitDate,
			nullIfEmpty(body.Destination), nullIfEmpty(body.ReferenceNo), nullIfEmpty(body.Note), sess.userID, now, now)
		exec(`UPDATE member SET status=?, updated_at=? WHERE id=?`, body.Reason, now, m)
	}
	if body.NewHeadID != "" {
		exec(`UPDATE member SET is_head=0 WHERE household_id=?`, hid)
		exec(`UPDATE member SET is_head=1, relationship_to_head='head', updated_at=? WHERE id=?`, now, body.NewHeadID)
		exec(`UPDATE household SET updated_at=?, head_name=COALESCE((SELECT COALESCE(NULLIF(full_name_en,''),NULLIF(full_name_si,''))
			FROM member WHERE id=?), head_name) WHERE id=?`, now, body.NewHeadID, hid)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(500, err.Error())
		return
	}
	for i, m := range ids {
		s.db.audit(sess.userID, "member_exit", exitIDs[i], "create", map[string]string{"member_id": m, "reason": body.Reason, "exit_date": body.ExitDate})
	}
	if body.NewHeadID != "" {
		s.db.audit(sess.userID, "household", hid, "update", map[string]string{"new_head": body.NewHeadID})
	}
	writeJSON(w, 200, map[string]any{"ids": exitIDs})
}

// changeExit runs an update of one exit and the matching member status together.
func (s *Server) changeExit(memberID, status, exitSQL string, args ...any) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(exitSQL, args...); err != nil {
		return err
	}
	if status != "" {
		if _, err := tx.Exec(`UPDATE member SET status=?, updated_at=? WHERE id=?`, status, nowISO(), memberID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PUT /api/exits/{id} — correct the reason, date or details.
func (s *Server) handleExitUpdate(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := r.PathValue("id")
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	e, ok := s.exitVisible(sess.userID, id)
	if !ok {
		fail(404, "not found")
		return
	}
	var body exitBody
	if err := readJSON(r, &body); err != nil {
		fail(400, "bad request")
		return
	}
	msg := s.cleanExit(&body)
	if msg == "" {
		msg = s.checkExitDate(e.memberID, id, body.ExitDate, e.returnDate == "")
	}
	status := body.Reason
	if e.returnDate != "" { // the person is back: only the past departure changes
		status = ""
		if msg == "" && body.Reason == reasonDeceased {
			msg = "this person moved back; record a death as a new entry"
		}
		if msg == "" && body.ExitDate > e.returnDate {
			msg = "the date is after the person moved back on " + e.returnDate
		}
	}
	if msg != "" {
		fail(400, msg)
		return
	}
	if err := s.changeExit(e.memberID, status, `UPDATE member_exit SET reason=?, reason_other=?, exit_date=?, destination=?, reference_no=?, note=?, updated_at=? WHERE id=?`,
		body.Reason, nullIfEmpty(body.ReasonOther), body.ExitDate, nullIfEmpty(body.Destination),
		nullIfEmpty(body.ReferenceNo), nullIfEmpty(body.Note), nowISO(), id); err != nil {
		fail(500, err.Error())
		return
	}
	s.db.audit(sess.userID, "member_exit", id, "update", map[string]string{"reason": body.Reason, "exit_date": body.ExitDate})
	writeJSON(w, 200, map[string]any{"ok": true})
}

// POST /api/exits/{id}/return {return_date} — the person moved back. The
// departure stays in the register for its own period.
func (s *Server) handleExitReturn(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := r.PathValue("id")
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	e, ok := s.exitVisible(sess.userID, id)
	if !ok {
		fail(404, "not found")
		return
	}
	var body struct {
		ReturnDate string `json:"return_date"`
	}
	if err := readJSON(r, &body); err != nil {
		fail(400, "bad request")
		return
	}
	d := strings.TrimSpace(body.ReturnDate)
	switch {
	case e.reason == reasonDeceased:
		fail(400, "a deceased person cannot move back; undo the entry if it is a mistake")
		return
	case e.returnDate != "":
		fail(409, "already recorded as moved back")
		return
	case !validDate(d):
		fail(400, "enter the date")
		return
	case d > today():
		fail(400, "the date cannot be in the future")
		return
	case d < e.exitDate:
		fail(400, "the date is before the person left on "+e.exitDate)
		return
	}
	if err := s.changeExit(e.memberID, "active", `UPDATE member_exit SET return_date=?, updated_at=? WHERE id=?`, d, nowISO(), id); err != nil {
		fail(500, err.Error())
		return
	}
	s.db.audit(sess.userID, "member_exit", id, "update", map[string]string{"return_date": d})
	writeJSON(w, 200, map[string]any{"ok": true})
}

// DELETE /api/exits/{id} — undo an entry made by mistake: the person is a
// current resident again and the entry no longer counts in any period.
func (s *Server) handleExitDelete(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := r.PathValue("id")
	e, ok := s.exitVisible(sess.userID, id)
	if !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	status := "active"
	if e.returnDate != "" {
		status = "" // already back; a later exit may be the one that is open
	}
	now := nowISO()
	if err := s.changeExit(e.memberID, status, `UPDATE member_exit SET deleted_at=?, updated_at=? WHERE id=?`, now, now, id); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.db.audit(sess.userID, "member_exit", id, "delete", nil)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// formerMembers lists the people of a household who died or left, latest first.
func (s *Server) formerMembers(householdID string) []map[string]any {
	rows, _ := s.db.queryMaps(`SELECT m.id, m.full_name_en, m.full_name_si, m.nic, m.relationship_to_head, m.photo_path, m.updated_at,
		x.id AS exit_id, x.reason, x.reason_other, x.exit_date, x.destination, x.reference_no, x.note
		FROM member m JOIN member_exit x ON x.member_id=m.id AND x.deleted_at IS NULL AND x.return_date IS NULL
		WHERE m.household_id=? AND m.deleted_at IS NULL AND m.status<>'active' ORDER BY x.exit_date DESC, m.serial_no`, householdID)
	return orEmpty(rows)
}

// ---- register for a period ----

type exitFilter struct {
	divs                []string
	reason, from, to, q string
}

func (s *Server) exitFilterFrom(r *http.Request) exitFilter {
	q := r.URL.Query()
	return exitFilter{divs: s.scopedDivisions(sessionFrom(r)), reason: q.Get("reason"),
		from: q.Get("from"), to: q.Get("to"), q: strings.TrimSpace(q.Get("q"))}
}

// age in completed years on the day of the exit, else the age that was typed in
const exitAgeSQL = `(CASE WHEN m.dob GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]*'
	THEN CAST(substr(x.exit_date,1,4) AS INTEGER) - CAST(substr(m.dob,1,4) AS INTEGER)
	     - (substr(x.exit_date,6,5) < substr(m.dob,6,5))
	ELSE m.age END)`

// queryExits lists every exit matching f, latest first.
func (s *Server) queryExits(f exitFilter) ([]map[string]any, error) {
	if len(f.divs) == 0 {
		return nil, nil
	}
	where := []string{"x.deleted_at IS NULL", "m.deleted_at IS NULL", "h.deleted_at IS NULL",
		"h.gn_division_id IN (" + placeholders(len(f.divs)) + ")"}
	args := toAny(f.divs)
	add := func(cond string, a ...any) { where = append(where, cond); args = append(args, a...) }
	if f.reason != "" {
		add("x.reason=?", f.reason)
	}
	if f.from != "" {
		add("x.exit_date>=?", f.from)
	}
	if f.to != "" {
		add("x.exit_date<=?", f.to)
	}
	if f.q != "" {
		like := "%" + f.q + "%"
		add(`(m.full_name_en LIKE ? OR m.full_name_si LIKE ? OR m.nic LIKE ? OR h.household_number LIKE ?
			OR x.destination LIKE ? OR x.reference_no LIKE ?)`, like, like, like, like, like, like)
	}
	return s.db.queryMaps(`SELECT x.id AS exit_id, x.member_id AS id, x.reason, x.reason_other, x.exit_date, x.destination,
		x.reference_no, x.note, x.return_date, m.full_name_en, m.full_name_si, m.nic, m.gender, `+exitAgeSQL+` AS age,
		h.id AS household_id, h.household_number, h.village
		FROM member_exit x JOIN member m ON m.id=x.member_id JOIN household h ON h.id=m.household_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY x.exit_date DESC, x.created_at DESC`, args...)
}

// exitCount is one line of the summary: how many left for one reason.
type exitCount struct {
	Reason string `json:"reason"` // empty for the total line
	Male   int    `json:"male"`
	Female int    `json:"female"`
	Total  int    `json:"total"` // includes people whose sex is other or not recorded
}

// summarizeExits counts per reason, in the order of the reason list, followed
// by the total.
func (s *Server) summarizeExits(rows []map[string]any) []exitCount {
	var out []exitCount
	reasons, _ := s.db.queryMaps(`SELECT code FROM lookup_option WHERE category='exit_reason' ORDER BY sort_order`)
	total := exitCount{}
	for _, rc := range reasons {
		c := exitCount{Reason: fmt.Sprint(rc["code"])}
		for _, x := range rows {
			if x["reason"] != c.Reason {
				continue
			}
			c.Total++
			switch x["gender"] {
			case "male":
				c.Male++
			case "female":
				c.Female++
			}
		}
		total.Male += c.Male
		total.Female += c.Female
		total.Total += c.Total
		if c.Total > 0 {
			out = append(out, c)
		}
	}
	return append(out, total)
}

const exitListMax = 1000 // rows shown on screen; exports carry all of them

// GET /api/exits?reason=&from=&to=&q=
func (s *Server) handleExitList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.queryExits(s.exitFilterFrom(r))
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	summary := s.summarizeExits(rows)
	total := len(rows)
	if total > exitListMax {
		rows = rows[:exitListMax]
	}
	writeJSON(w, 200, map[string]any{"rows": orEmpty(rows), "total": total, "summary": summary})
}

// exitTable turns the rows into the labelled columns of the printout and CSV.
func exitTable(l docLabels, rows []map[string]any) (head []string, out [][]string) {
	for _, k := range []string{"exit_date", "full_name", "nic", "gender", "exit_age", "exit_reason", "exit_destination",
		"exit_reference", "household_number", "village", "exit_return_date", "note"} {
		head = append(head, l.tr(k))
	}
	str := func(v any) string { return cellString(v) }
	for _, x := range rows {
		name := str(x["full_name_en"])
		if name == "" {
			name = str(x["full_name_si"])
		}
		reason := l.lab("exit_reason", str(x["reason"]))
		if o := str(x["reason_other"]); o != "" {
			reason += ": " + o
		}
		out = append(out, []string{str(x["exit_date"]), name, str(x["nic"]), l.lab("gender", str(x["gender"])), str(x["age"]), reason,
			str(x["destination"]), str(x["reference_no"]), str(x["household_number"]), str(x["village"]), str(x["return_date"]), str(x["note"])})
	}
	return head, out
}

// GET /export/exits.csv — the register as CSV (UTF-8 with BOM for Excel).
func (s *Server) handleExitCSV(w http.ResponseWriter, r *http.Request) {
	rows, err := s.queryExits(s.exitFilterFrom(r))
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	head, table := exitTable(s.docReportLabels(s.reportLang(r)), rows)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="egnnet-deaths-departures-`+today()+`.csv"`)
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	_ = cw.Write(append([]string{"#"}, head...))
	for i, row := range table {
		rec := []string{strconv.Itoa(i + 1)}
		for _, v := range row {
			rec = append(rec, csvCell(v))
		}
		_ = cw.Write(rec)
	}
	cw.Flush()
	if s.log != nil {
		sess := sessionFrom(r)
		s.log.write("info", "export", sess.userID, sess.username, "exits_export_csv", fmt.Sprintf("%d rows", len(table)))
	}
}

// GET /report/exits — printable register: totals by reason, then the people.
func (s *Server) handleExitReport(w http.ResponseWriter, r *http.Request) {
	f := s.exitFilterFrom(r)
	rows, err := s.queryExits(f)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	lang := s.reportLang(r)
	l := s.docReportLabels(lang)
	tr := func(k string) string { return html.EscapeString(l.tr(k)) }
	var b strings.Builder
	fmt.Fprintf(&b, `<h1>%s</h1>`, tr("exits_register"))
	var meta []string
	if len(f.divs) == 1 {
		meta = append(meta, tr("gn_division")+": "+s.divisionTitle(f.divs[0], lang))
	}
	switch {
	case f.from != "" && f.to != "":
		meta = append(meta, tr("exit_period")+": "+esc(f.from)+" – "+esc(f.to))
	case f.from != "":
		meta = append(meta, tr("exit_period")+": "+esc(f.from)+" –")
	case f.to != "":
		meta = append(meta, tr("exit_period")+": – "+esc(f.to))
	default:
		meta = append(meta, tr("exit_period")+": "+tr("period_all"))
	}
	if f.reason != "" {
		meta = append(meta, tr("exit_reason")+": "+esc(l.lab("exit_reason", f.reason)))
	}
	if f.q != "" {
		meta = append(meta, tr("search")+": "+esc(f.q))
	}
	fmt.Fprintf(&b, `<p class="muted">%s</p>`, strings.Join(meta, " · "))

	fmt.Fprintf(&b, `<table style="max-width:560px;margin-bottom:22px"><thead><tr><th>%s</th><th>%s</th><th>%s</th><th>%s</th></tr></thead><tbody>`,
		tr("exit_reason"), esc(l.lab("gender", "male")), esc(l.lab("gender", "female")), tr("total"))
	for _, c := range s.summarizeExits(rows) {
		if c.Reason == "" {
			fmt.Fprintf(&b, `<tr><td><b>%s</b></td><td><b>%d</b></td><td><b>%d</b></td><td><b>%d</b></td></tr>`, tr("total"), c.Male, c.Female, c.Total)
			continue
		}
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%d</td><td>%d</td><td>%d</td></tr>`, esc(l.lab("exit_reason", c.Reason)), c.Male, c.Female, c.Total)
	}
	b.WriteString(`</tbody></table>`)

	head, table := exitTable(l, rows)
	if len(table) == 0 {
		fmt.Fprintf(&b, `<p class="empty">%s</p>`, tr("no_results"))
	} else {
		b.WriteString(`<table><thead><tr><th>#</th>`)
		for _, h := range head {
			b.WriteString(`<th>` + esc(h) + `</th>`)
		}
		b.WriteString(`</tr></thead><tbody>`)
		for i, row := range table {
			fmt.Fprintf(&b, `<tr><td>%d</td>`, i+1)
			for j, v := range row {
				if j == 0 { // date
					b.WriteString(`<td style="white-space:nowrap">` + esc(v) + `</td>`)
					continue
				}
				b.WriteString(`<td>` + esc(v) + `</td>`)
			}
			b.WriteString(`</tr>`)
		}
		b.WriteString(`</tbody></table>`)
	}
	writeHTML(w, reportPageWide(s.officeName()+" — "+l.tr("exits_register"), s.officeName(), l.tr("print_save_pdf"), b.String()))
}
