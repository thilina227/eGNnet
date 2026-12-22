package main

// Criteria filter ("find people aged 60+ in this village", "households in an
// income range", ...). Officers build a list of conditions in the UI; the
// server turns them into SQL from a fixed field registry (field names and
// operators are never taken from the request, only values, which are bound as
// parameters). Results can be listed at household or person level and exported
// as CSV or as a printable page (browser "Save as PDF", so Sinhala/Tamil shape
// correctly). Every query is scoped to the officer's active GN division.

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// filterSpec is what the UI sends (JSON body, or ?spec= for downloads).
type filterSpec struct {
	Target   string            `json:"target"` // households | people
	Match    string            `json:"match"`  // all | any
	Q        string            `json:"q"`      // free-text quick search
	Criteria []filterCriterion `json:"criteria"`
}

type filterCriterion struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"`
	Value  string   `json:"value"`
	Value2 string   `json:"value2"`
	Values []string `json:"values"`
}

// field kinds
const (
	fkText   = "text"
	fkNumber = "number"
	fkLookup = "lookup" // single coded value on the row
	fkSet    = "set"    // household/person "has any of" a child-table value
	fkBool   = "bool"
)

type filterField struct {
	Key      string `json:"key"`
	Level    string `json:"level"` // hh | person
	Kind     string `json:"kind"`
	Label    string `json:"label"`              // i18n key
	Category string `json:"category,omitempty"` // lookup category (or "welfare_program")
	Ordinal  bool   `json:"ordinal,omitempty"`  // lookup whose sort order is meaningful (income brackets)
	expr     string // SQL expression (aliases: h household, hs housing, fin finance, m member)
	setSQL   string // for fkSet: EXISTS template with one %s for the IN list
	// For a text field on a household child table (e.g. welfare numbers): an
	// EXISTS template with one %s for the condition, and the child columns
	// (alias x) the text is matched against; any column may match.
	textCols []string
}

// ageSQL: age in completed years from date of birth, falling back to the
// stored age when no (valid) DOB was captured.
const ageSQL = `(CASE WHEN m.dob GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]*'
	THEN (CAST(strftime('%Y','now','localtime') AS INTEGER) - CAST(substr(m.dob,1,4) AS INTEGER))
	     - (strftime('%m-%d','now','localtime') < substr(m.dob,6,5))
	ELSE m.age END)`

const memberCountSQL = `(SELECT COUNT(*) FROM member mc WHERE mc.household_id=h.id AND mc.deleted_at IS NULL AND mc.status='active')`

var filterFields = []filterField{
	// --- person level ---
	{Key: "age", Level: "person", Kind: fkNumber, Label: "age", expr: ageSQL},
	{Key: "gender", Level: "person", Kind: fkLookup, Label: "gender", Category: "gender", expr: "m.gender"},
	{Key: "relationship", Level: "person", Kind: fkLookup, Label: "relationship", Category: "relationship", expr: "m.relationship_to_head"},
	{Key: "is_head", Level: "person", Kind: fkBool, Label: "is_head", expr: "m.is_head"},
	{Key: "religion", Level: "person", Kind: fkLookup, Label: "religion", Category: "religion", expr: "m.religion"},
	{Key: "ethnicity", Level: "person", Kind: fkLookup, Label: "ethnicity", Category: "ethnicity", expr: "m.ethnicity"},
	{Key: "education_level", Level: "person", Kind: fkLookup, Label: "education_level", Category: "education_level", Ordinal: true, expr: "m.education_level"},
	{Key: "employment_type", Level: "person", Kind: fkLookup, Label: "employment_type", Category: "employment_type", expr: "m.employment_type"},
	{Key: "occupation", Level: "person", Kind: fkText, Label: "occupation", expr: "m.occupation"},
	{Key: "pension_scheme", Level: "person", Kind: fkLookup, Label: "pension_scheme", Category: "pension_scheme", expr: "m.pension_scheme"},
	{Key: "pension_no", Level: "person", Kind: fkText, Label: "pension_no", expr: "m.pension_no"},
	{Key: "full_name", Level: "person", Kind: fkText, Label: "full_name", expr: "(COALESCE(m.full_name_en,'') || ' ' || COALESCE(m.full_name_si,''))"},
	{Key: "nic", Level: "person", Kind: fkText, Label: "nic", expr: "m.nic"},
	{Key: "member_flag", Level: "person", Kind: fkSet, Label: "flags", Category: "member_flag",
		setSQL: "EXISTS (SELECT 1 FROM member_flag x WHERE x.member_id=m.id AND x.deleted_at IS NULL AND x.flag_type IN (%s))"},

	// --- household level ---
	{Key: "village", Level: "hh", Kind: fkText, Label: "village", expr: "h.village"},
	{Key: "household_number", Level: "hh", Kind: fkText, Label: "household_number", expr: "h.household_number"},
	{Key: "head_name", Level: "hh", Kind: fkText, Label: "head_name", expr: "h.head_name"},
	{Key: "address", Level: "hh", Kind: fkText, Label: "address", expr: "h.address"},
	{Key: "member_count", Level: "hh", Kind: fkNumber, Label: "member_count", expr: memberCountSQL},
	{Key: "income_bracket", Level: "hh", Kind: fkLookup, Label: "monthly_income_bracket", Category: "income_bracket", Ordinal: true, expr: "fin.monthly_income_bracket"},
	{Key: "income_source", Level: "hh", Kind: fkSet, Label: "income_sources", Category: "income_source",
		setSQL: "EXISTS (SELECT 1 FROM income_source x WHERE x.household_id=h.id AND x.deleted_at IS NULL AND x.source_type IN (%s))"},
	{Key: "welfare_program", Level: "hh", Kind: fkSet, Label: "welfare", Category: "welfare_program",
		setSQL: "EXISTS (SELECT 1 FROM welfare_enrolment x WHERE x.household_id=h.id AND x.deleted_at IS NULL AND COALESCE(x.status,'active')<>'ended' AND x.program_id IN (%s))"},
	{Key: "welfare_number", Level: "hh", Kind: fkText, Label: "welfare_number", textCols: []string{"x.beneficiary_ref"},
		setSQL: "EXISTS (SELECT 1 FROM welfare_enrolment x WHERE x.household_id=h.id AND x.deleted_at IS NULL AND (%s))"},
	{Key: "house_type", Level: "hh", Kind: fkLookup, Label: "house_type", Category: "house_type", expr: "hs.house_type"},
	{Key: "wall_type", Level: "hh", Kind: fkLookup, Label: "wall_type", Category: "wall_type", expr: "hs.wall_type"},
	{Key: "roof_type", Level: "hh", Kind: fkLookup, Label: "roof_type", Category: "roof_type", expr: "hs.roof_type"},
	{Key: "floor_type", Level: "hh", Kind: fkLookup, Label: "floor_type", Category: "floor_type", expr: "hs.floor_type"},
	{Key: "toilet_type", Level: "hh", Kind: fkLookup, Label: "toilet_type", Category: "toilet_type", expr: "hs.toilet_type"},
	{Key: "drinking_water", Level: "hh", Kind: fkLookup, Label: "drinking_water", Category: "water_source", expr: "hs.drinking_water"},
	{Key: "cooking_fuel", Level: "hh", Kind: fkLookup, Label: "cooking_fuel", Category: "cooking_fuel", expr: "hs.cooking_fuel"},
	{Key: "garbage_disposal", Level: "hh", Kind: fkLookup, Label: "garbage_disposal", Category: "garbage_disposal", expr: "hs.garbage_disposal"},
	{Key: "has_electricity", Level: "hh", Kind: fkBool, Label: "has_electricity", expr: "hs.has_electricity"},
	{Key: "vehicle", Level: "hh", Kind: fkSet, Label: "vehicles", Category: "vehicle_type",
		setSQL: "EXISTS (SELECT 1 FROM vehicle x WHERE x.household_id=h.id AND x.deleted_at IS NULL AND x.vehicle_type IN (%s))"},
}

var filterOps = map[string][]string{
	fkText:   {"contains", "eq", "neq", "starts", "empty", "not_empty"},
	fkNumber: {"gte", "lte", "between", "eq", "neq", "gt", "lt", "empty", "not_empty"},
	fkLookup: {"in", "not_in", "empty", "not_empty"},
	fkSet:    {"in", "not_in"},
	fkBool:   {"yes", "no", "empty"},
}

func opsFor(f filterField) []string {
	ops := filterOps[f.Kind]
	if f.Kind == fkText && len(f.textCols) > 0 {
		return []string{"contains", "eq", "starts"}
	}
	if f.Kind == fkLookup && f.Ordinal {
		ops = append([]string{"in", "gte", "lte", "between"}, ops[1:]...)
	}
	return ops
}

func fieldByKey(k string) (filterField, bool) {
	for _, f := range filterFields {
		if f.Key == k {
			return f, true
		}
	}
	return filterField{}, false
}

const filterBaseFrom = ` FROM household h
	JOIN gn_division g ON g.id=h.gn_division_id
	LEFT JOIN housing hs ON hs.household_id=h.id AND hs.deleted_at IS NULL
	LEFT JOIN household_finance fin ON fin.household_id=h.id AND fin.deleted_at IS NULL`

// condition builds the SQL for one criterion. The returned SQL uses the
// aliases of the criterion's own level (m for person, h/hs/fin for household).
func condition(c filterCriterion) (string, []any, error) {
	f, ok := fieldByKey(c.Field)
	if !ok {
		return "", nil, fmt.Errorf("unknown field %q", c.Field)
	}
	if !contains(opsFor(f), c.Op) {
		return "", nil, fmt.Errorf("operator %q not allowed for %s", c.Op, c.Field)
	}
	v := strings.TrimSpace(c.Value)
	v2 := strings.TrimSpace(c.Value2)
	values := []string{}
	for _, x := range c.Values {
		if x = strings.TrimSpace(x); x != "" {
			values = append(values, x)
		}
	}
	if len(values) == 0 && v != "" && (c.Op == "in" || c.Op == "not_in") {
		values = []string{v}
	}
	need := func(ok bool) error {
		if !ok {
			return fmt.Errorf("a value is required for %s", c.Field)
		}
		return nil
	}

	switch f.Kind {
	case fkSet:
		if err := need(len(values) > 0); err != nil {
			return "", nil, err
		}
		q := fmt.Sprintf(f.setSQL, placeholders(len(values)))
		if c.Op == "not_in" {
			q = "NOT " + q
		}
		return q, toAny(values), nil

	case fkBool:
		switch c.Op {
		case "yes":
			return f.expr + "=1", nil, nil
		case "no":
			return f.expr + "=0", nil, nil
		default:
			return f.expr + " IS NULL", nil, nil
		}

	case fkText:
		if len(f.textCols) > 0 {
			return childTextCondition(f, c.Op, v)
		}
		e := "COALESCE(" + f.expr + ",'')"
		switch c.Op {
		case "empty":
			return "TRIM(" + e + ")=''", nil, nil
		case "not_empty":
			return "TRIM(" + e + ")<>''", nil, nil
		}
		if err := need(v != ""); err != nil {
			return "", nil, err
		}
		switch c.Op {
		case "contains":
			return e + " LIKE ?", []any{"%" + v + "%"}, nil
		case "starts":
			return e + " LIKE ?", []any{v + "%"}, nil
		case "eq":
			return "LOWER(TRIM(" + e + "))=LOWER(?)", []any{v}, nil
		default: // neq
			return "LOWER(TRIM(" + e + "))<>LOWER(?)", []any{v}, nil
		}

	case fkNumber:
		switch c.Op {
		case "empty":
			return f.expr + " IS NULL", nil, nil
		case "not_empty":
			return f.expr + " IS NOT NULL", nil, nil
		}
		n1, err1 := strconv.ParseFloat(v, 64)
		if err := need(err1 == nil); err != nil {
			return "", nil, err
		}
		sym := map[string]string{"eq": "=", "neq": "<>", "gt": ">", "gte": ">=", "lt": "<", "lte": "<="}
		if c.Op == "between" {
			n2, err2 := strconv.ParseFloat(v2, 64)
			if err := need(err2 == nil); err != nil {
				return "", nil, err
			}
			if n2 < n1 {
				n1, n2 = n2, n1
			}
			return f.expr + " BETWEEN ? AND ?", []any{n1, n2}, nil
		}
		return f.expr + sym[c.Op] + "?", []any{n1}, nil

	case fkLookup:
		switch c.Op {
		case "empty":
			return "COALESCE(" + f.expr + ",'')=''", nil, nil
		case "not_empty":
			return "COALESCE(" + f.expr + ",'')<>''", nil, nil
		case "in":
			if err := need(len(values) > 0); err != nil {
				return "", nil, err
			}
			return f.expr + " IN (" + placeholders(len(values)) + ")", toAny(values), nil
		case "not_in":
			if err := need(len(values) > 0); err != nil {
				return "", nil, err
			}
			return "(" + f.expr + " IS NULL OR " + f.expr + " NOT IN (" + placeholders(len(values)) + "))", toAny(values), nil
		}
		// ordinal comparisons on the option's sort order
		rank := func(x string) string {
			return "(SELECT sort_order FROM lookup_option WHERE category='" + f.Category + "' AND code=" + x + ")"
		}
		switch c.Op {
		case "gte":
			if err := need(v != ""); err != nil {
				return "", nil, err
			}
			return rank(f.expr) + ">=" + rank("?"), []any{v}, nil
		case "lte":
			if err := need(v != ""); err != nil {
				return "", nil, err
			}
			return rank(f.expr) + "<=" + rank("?"), []any{v}, nil
		default: // between
			if err := need(v != "" && v2 != ""); err != nil {
				return "", nil, err
			}
			return rank(f.expr) + " BETWEEN MIN(" + rank("?") + "," + rank("?") + ") AND MAX(" + rank("?") + "," + rank("?") + ")",
				[]any{v, v2, v, v2}, nil
		}
	}
	return "", nil, fmt.Errorf("unsupported field %q", c.Field)
}

// childTextCondition matches a text value against any of a child table's
// columns, e.g. "welfare reference or account number contains 1234".
func childTextCondition(f filterField, op, v string) (string, []any, error) {
	if v == "" {
		return "", nil, fmt.Errorf("a value is required for %s", f.Key)
	}
	var parts []string
	var args []any
	for _, col := range f.textCols {
		e := "COALESCE(" + col + ",'')"
		switch op {
		case "contains":
			parts = append(parts, e+" LIKE ?")
			args = append(args, "%"+v+"%")
		case "starts":
			parts = append(parts, e+" LIKE ?")
			args = append(args, v+"%")
		default: // eq
			parts = append(parts, "LOWER(TRIM("+e+"))=LOWER(?)")
			args = append(args, v)
		}
	}
	return fmt.Sprintf(f.setSQL, strings.Join(parts, " OR ")), args, nil
}

// buildWhere turns the spec into a WHERE clause for the target level.
func buildWhere(spec filterSpec, divs []string) (string, []any, error) {
	where := []string{"h.deleted_at IS NULL", "h.gn_division_id IN (" + placeholders(len(divs)) + ")"}
	args := toAny(divs)
	people := spec.Target == "people"
	if people {
		where = append(where, "m.deleted_at IS NULL", "m.status='active'")
	} else {
		where = append(where, occupiedSQL)
	}
	if q := strings.TrimSpace(spec.Q); q != "" {
		like := "%" + q + "%"
		if people {
			where = append(where, `(m.full_name_en LIKE ? OR m.full_name_si LIKE ? OR m.nic LIKE ? OR h.household_number LIKE ?)`)
			args = append(args, like, like, like, like)
		} else {
			where = append(where, `(h.head_name LIKE ? OR h.household_number LIKE ? OR EXISTS
				(SELECT 1 FROM member sm WHERE sm.household_id=h.id AND sm.deleted_at IS NULL AND sm.status='active' AND (sm.full_name_en LIKE ? OR sm.full_name_si LIKE ? OR sm.nic LIKE ?)))`)
			args = append(args, like, like, like, like, like)
		}
	}
	if len(spec.Criteria) > 40 {
		return "", nil, fmt.Errorf("too many conditions")
	}
	joiner := " AND "
	if spec.Match == "any" {
		joiner = " OR "
	}
	var conds []string
	var condArgs []any
	// In household mode, person conditions joined with AND must hold for the
	// SAME member ("a woman aged 60+"), so they share one EXISTS.
	var memberConds []string
	var memberArgs []any
	for _, c := range spec.Criteria {
		sqlc, a, err := condition(c)
		if err != nil {
			return "", nil, err
		}
		f, _ := fieldByKey(c.Field)
		if !people && f.Level == "person" {
			if spec.Match == "any" {
				conds = append(conds, "EXISTS (SELECT 1 FROM member m WHERE m.household_id=h.id AND m.deleted_at IS NULL AND m.status='active' AND "+sqlc+")")
				condArgs = append(condArgs, a...)
			} else {
				memberConds = append(memberConds, sqlc)
				memberArgs = append(memberArgs, a...)
			}
			continue
		}
		conds = append(conds, "("+sqlc+")")
		condArgs = append(condArgs, a...)
	}
	if len(memberConds) > 0 {
		conds = append(conds, "EXISTS (SELECT 1 FROM member m WHERE m.household_id=h.id AND m.deleted_at IS NULL AND m.status='active' AND "+
			strings.Join(memberConds, " AND ")+")")
		condArgs = append(condArgs, memberArgs...)
	}
	if len(conds) > 0 {
		where = append(where, "("+strings.Join(conds, joiner)+")")
		args = append(args, condArgs...)
	}
	return strings.Join(where, " AND "), args, nil
}

// ---- result shaping ----

type filterColumn struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	expr  string
	cat   string // lookup category → translate code to label
	bool_ bool
}

type filterResult struct {
	Target   string         `json:"target"`
	Columns  []filterColumn `json:"columns"`
	Rows     [][]string     `json:"rows"`
	IDs      []string       `json:"household_ids"`
	Total    int            `json:"total"`
	Shown    int            `json:"shown"`
	Division string         `json:"division"`
}

func filterColumns(spec filterSpec, L map[string]string) []filterColumn {
	lbl := func(k string) string {
		if v := L[k]; v != "" {
			return v
		}
		return k
	}
	var cols []filterColumn
	if spec.Target == "people" {
		cols = []filterColumn{
			{Key: "full_name", Label: lbl("full_name"), expr: "COALESCE(NULLIF(m.full_name_en,''),m.full_name_si)"},
			{Key: "nic", Label: lbl("nic"), expr: "m.nic"},
			{Key: "age", Label: lbl("age"), expr: ageSQL},
			{Key: "gender", Label: lbl("gender"), expr: "m.gender", cat: "gender"},
			{Key: "relationship", Label: lbl("relationship"), expr: "m.relationship_to_head", cat: "relationship"},
			{Key: "household_number", Label: lbl("household_number"), expr: "h.household_number"},
			{Key: "head_name", Label: lbl("head_name"), expr: "h.head_name"},
			{Key: "village", Label: lbl("village"), expr: "h.village"},
		}
	} else {
		cols = []filterColumn{
			{Key: "household_number", Label: lbl("household_number"), expr: "h.household_number"},
			{Key: "head_name", Label: lbl("head_name"), expr: "h.head_name"},
			{Key: "village", Label: lbl("village"), expr: "h.village"},
			{Key: "address", Label: lbl("address"), expr: "h.address"},
			{Key: "phone_mobile", Label: lbl("phone_mobile"), expr: "h.phone_mobile"},
			{Key: "member_count", Label: lbl("member_count"), expr: memberCountSQL},
		}
	}
	// add a column for every scalar field the officer filtered on, so the list
	// shows *why* each row matched (e.g. religion, income bracket).
	have := map[string]bool{}
	for _, c := range cols {
		have[c.Key] = true
	}
	for _, c := range spec.Criteria {
		f, ok := fieldByKey(c.Field)
		if !ok || have[f.Key] || f.Kind == fkSet || f.expr == "" || (spec.Target != "people" && f.Level == "person") {
			continue
		}
		have[f.Key] = true
		col := filterColumn{Key: f.Key, Label: lbl(f.Label), expr: f.expr, bool_: f.Kind == fkBool}
		if f.Kind == fkLookup {
			col.cat = f.Category
		}
		cols = append(cols, col)
	}
	return cols
}

const filterMaxRows = 20000

func (s *Server) runFilter(sess *session, spec filterSpec, lang string, limit int) (*filterResult, error) {
	if spec.Target != "people" {
		spec.Target = "households"
	}
	divs := s.scopedDivisions(sess)
	res := &filterResult{Target: spec.Target, Rows: [][]string{}, IDs: []string{}}
	L := reportLabels(lang)
	res.Columns = filterColumns(spec, L)
	if len(divs) == 0 {
		return res, nil
	}
	if len(divs) == 1 {
		var code, name string
		col := "name_en"
		if lang == "si" || lang == "ta" {
			col = "COALESCE(NULLIF(name_" + lang + ",''),name_en)"
		}
		s.db.QueryRow(`SELECT COALESCE(gn_no,''), `+col+` FROM gn_division WHERE id=?`, divs[0]).Scan(&code, &name)
		res.Division = strings.TrimSpace(strings.TrimPrefix(code+" · "+name, " · "))
	}
	where, args, err := buildWhere(spec, divs)
	if err != nil {
		return nil, err
	}
	from := filterBaseFrom
	order := " ORDER BY h.village, CAST(h.household_number AS INTEGER), h.household_number"
	if spec.Target == "people" {
		from += " JOIN member m ON m.household_id=h.id"
		order += ", m.is_head DESC, m.serial_no"
	}
	if err := s.db.QueryRow(`SELECT COUNT(*)`+from+` WHERE `+where, args...).Scan(&res.Total); err != nil {
		return nil, err
	}
	sel := []string{"h.id"}
	for _, c := range res.Columns {
		sel = append(sel, c.expr)
	}
	q := `SELECT ` + strings.Join(sel, ", ") + from + ` WHERE ` + where + order + ` LIMIT ` + strconv.Itoa(limit)
	lk := s.lookupLabels(lang) // before opening rows: the pool has a single connection
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	yes, no := L["yes"], L["no"]
	for rows.Next() {
		vals := make([]any, len(sel))
		ptrs := make([]any, len(sel))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		out := make([]string, len(res.Columns))
		for i, c := range res.Columns {
			out[i] = cellString(vals[i+1])
			if c.cat != "" && out[i] != "" {
				if n := lk[c.cat+"|"+out[i]]; n != "" {
					out[i] = n
				}
			}
			if c.bool_ && out[i] != "" {
				if out[i] == "1" {
					out[i] = yes
				} else {
					out[i] = no
				}
			}
		}
		res.IDs = append(res.IDs, cellString(vals[0]))
		res.Rows = append(res.Rows, out)
	}
	res.Shown = len(res.Rows)
	return res, rows.Err()
}

func cellString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprintf("%v", x)
	}
}

// describeCriteria renders the criteria as one human line per condition, in
// the report language (used on the printed/PDF list).
func (s *Server) describeCriteria(spec filterSpec, lang string) []string {
	L := reportLabels(lang)
	lk := s.lookupLabels(lang)
	progs := map[string]string{}
	if rows, err := s.db.queryMaps(`SELECT id,name_en,name_si,name_ta FROM welfare_program`); err == nil {
		for _, r := range rows {
			n, _ := r["name_"+lang].(string)
			if n == "" {
				n, _ = r["name_en"].(string)
			}
			id, _ := r["id"].(string)
			progs[id] = n
		}
	}
	lbl := func(k string) string {
		if v := L[k]; v != "" {
			return v
		}
		return k
	}
	var out []string
	if q := strings.TrimSpace(spec.Q); q != "" {
		out = append(out, lbl("search")+": “"+q+"”")
	}
	for _, c := range spec.Criteria {
		f, ok := fieldByKey(c.Field)
		if !ok {
			continue
		}
		name := func(code string) string {
			if f.Category == "welfare_program" {
				if n := progs[code]; n != "" {
					return n
				}
			}
			if n := lk[f.Category+"|"+code]; n != "" {
				return n
			}
			return code
		}
		vals := c.Values
		if len(vals) == 0 && c.Value != "" {
			vals = []string{c.Value}
		}
		var parts []string
		for _, v := range vals {
			parts = append(parts, name(v))
		}
		opKey := c.Op
		if f.Kind == fkSet {
			opKey = map[string]string{"in": "has_any", "not_in": "has_none"}[c.Op]
		}
		line := lbl(f.Label) + " " + lbl("op_"+opKey)
		switch c.Op {
		case "empty", "not_empty", "yes", "no":
		case "between":
			line += " " + name(c.Value) + " " + lbl("and") + " " + name(c.Value2)
		case "in", "not_in":
			line += " " + strings.Join(parts, ", ")
		default:
			line += " " + name(c.Value)
		}
		out = append(out, line)
	}
	return out
}

// parseSpec reads the spec from a JSON body (POST) or the ?spec= param (GET).
func parseSpec(r *http.Request) (filterSpec, error) {
	var spec filterSpec
	if r.Method == http.MethodPost {
		err := readJSON(r, &spec)
		return spec, err
	}
	raw := r.URL.Query().Get("spec")
	if raw == "" {
		return spec, nil
	}
	err := json.Unmarshal([]byte(raw), &spec)
	return spec, err
}

// ---- handlers ----

// GET /api/filter/fields — the field registry (+ operators) for the builder,
// and the villages already recorded in the active division for suggestions.
func (s *Server) handleFilterFields(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	type fieldOut struct {
		filterField
		Ops []string `json:"ops"`
	}
	fields := make([]fieldOut, 0, len(filterFields))
	for _, f := range filterFields {
		fields = append(fields, fieldOut{f, opsFor(f)})
	}
	villages := []string{}
	if divs := s.scopedDivisions(sess); len(divs) > 0 {
		rows, err := s.db.Query(`SELECT DISTINCT TRIM(village) FROM household WHERE deleted_at IS NULL AND TRIM(COALESCE(village,''))<>''
			AND gn_division_id IN (`+placeholders(len(divs))+`) ORDER BY 1`, toAny(divs)...)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var v string
				if rows.Scan(&v) == nil {
					villages = append(villages, v)
				}
			}
		}
	}
	writeJSON(w, 200, map[string]any{"fields": fields, "villages": villages})
}

// POST /api/filter — run the filter, JSON result for the on-screen list.
func (s *Server) handleFilterRun(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	spec, err := parseSpec(r)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	res, err := s.runFilter(sess, spec, s.reportLang(r), 1000)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, res)
}

var csvSafeNumber = regexp.MustCompile(`^[+-]?[0-9][0-9 .,]*$`)

// csvCell neutralises spreadsheet formula injection (=, +, -, @ at the start)
// while leaving numbers and phone numbers such as +9477… untouched.
func csvCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) && !csvSafeNumber.MatchString(v) {
		return "'" + v
	}
	return v
}

func filterFileName(spec filterSpec, ext string) string {
	kind := "households"
	if spec.Target == "people" {
		kind = "people"
	}
	return "egnnet-" + kind + "-" + time.Now().Format("2006-01-02") + "." + ext
}

// GET /export/filter.csv?spec=…&lang=… — the same list as a CSV download
// (UTF-8 with BOM so Excel shows Sinhala/Tamil correctly).
func (s *Server) handleFilterCSV(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	spec, err := parseSpec(r)
	if err != nil {
		http.Error(w, "bad request", 400)
		return
	}
	res, err := s.runFilter(sess, spec, s.reportLang(r), filterMaxRows)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filterFileName(spec, "csv")+`"`)
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	head := []string{"#"}
	for _, c := range res.Columns {
		head = append(head, c.Label)
	}
	_ = cw.Write(head)
	for i, row := range res.Rows {
		rec := []string{strconv.Itoa(i + 1)}
		for _, v := range row {
			rec = append(rec, csvCell(v))
		}
		_ = cw.Write(rec)
	}
	cw.Flush()
	if s.log != nil {
		s.log.write("info", "export", sess.userID, sess.username, "filter_export_csv",
			fmt.Sprintf("%s: %d rows", res.Target, len(res.Rows)))
	}
}

// GET /report/filter?spec=…&lang=…[&print=1] — printable list (Save as PDF).
func (s *Server) handleFilterReport(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	spec, err := parseSpec(r)
	if err != nil {
		http.Error(w, "bad request", 400)
		return
	}
	lang := s.reportLang(r)
	res, err := s.runFilter(sess, spec, lang, filterMaxRows)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	L := reportLabels(lang)
	title := L["filtered_list"]
	if title == "" {
		title = "Filtered list"
	}
	kind := L["households"]
	if res.Target == "people" {
		kind = L["people"]
	}
	var b strings.Builder
	b.WriteString(`<h1>` + esc(title) + ` — ` + esc(kind) + `</h1>`)
	if res.Division != "" {
		b.WriteString(`<p class="muted">` + esc(L["gn_division"]) + `: ` + esc(res.Division) + `</p>`)
	}
	crit := s.describeCriteria(spec, lang)
	b.WriteString(`<h2>` + esc(L["criteria"]) + `</h2>`)
	if len(crit) == 0 {
		b.WriteString(`<p class="muted">` + esc(L["no_criteria"]) + `</p>`)
	} else {
		joinWord := L["match_all"]
		if spec.Match == "any" {
			joinWord = L["match_any"]
		}
		if len(crit) > 1 {
			b.WriteString(`<p class="muted">` + esc(joinWord) + `</p>`)
		}
		b.WriteString(`<ul class="crit">`)
		for _, c := range crit {
			b.WriteString(`<li>` + esc(c) + `</li>`)
		}
		b.WriteString(`</ul>`)
	}
	b.WriteString(`<h2>` + esc(L["results"]) + `: ` + strconv.Itoa(res.Total) + `</h2>`)
	b.WriteString(`<table><thead><tr><th>#</th>`)
	for _, c := range res.Columns {
		b.WriteString(`<th>` + esc(c.Label) + `</th>`)
	}
	b.WriteString(`</tr></thead><tbody>`)
	if len(res.Rows) == 0 {
		b.WriteString(`<tr><td colspan="` + strconv.Itoa(len(res.Columns)+1) + `" class="empty">—</td></tr>`)
	}
	for i, row := range res.Rows {
		b.WriteString(`<tr><td>` + strconv.Itoa(i+1) + `</td>`)
		for _, v := range row {
			b.WriteString(`<td>` + esc(v) + `</td>`)
		}
		b.WriteString(`</tr>`)
	}
	b.WriteString(`</tbody></table>`)
	if res.Total > len(res.Rows) {
		b.WriteString(`<p class="muted">` + esc(fmt.Sprintf("%d / %d", len(res.Rows), res.Total)) + `</p>`)
	}
	page := reportPageWide(title+" — "+kind, s.officeName(), L["print_save_pdf"], b.String())
	if r.URL.Query().Get("print") == "1" {
		page = strings.Replace(page, "</body>", `<script>window.addEventListener("load",function(){setTimeout(function(){window.print()},300)})</script></body>`, 1)
	}
	if s.log != nil {
		s.log.write("info", "export", sess.userID, sess.username, "filter_export_pdf",
			fmt.Sprintf("%s: %d rows", res.Target, len(res.Rows)))
	}
	writeHTML(w, page)
}

// reportPageWide is reportPage on a landscape A4 sheet, for wide lists.
func reportPageWide(title, office, printLabel, body string) string {
	p := reportPage(title, office, body)
	p = strings.Replace(p, "max-width:800px; margin:0 auto; padding:32px 36px;", "max-width:1120px; margin:0 auto; padding:28px 32px;", 1)
	p = strings.Replace(p, ".toolbar { max-width:800px;", ".toolbar { max-width:1120px;", 1)
	p = strings.Replace(p, "@page { size:A4; margin:16mm; }", "@page { size:A4 landscape; margin:12mm; } thead { display:table-header-group; } tr { break-inside:avoid; }", 1)
	p = strings.Replace(p, "</style>", "  ul.crit { margin:4px 0 8px 18px; padding:0; font-size:.86rem; }\n</style>", 1)
	if printLabel != "" {
		p = strings.Replace(p, ">Print / Save as PDF<", ">"+esc(printLabel)+"<", 1)
	}
	return p
}

// ---- saved filters (per user) ----

// GET /api/saved-filters
func (s *Server) handleSavedFilterList(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	rows, err := s.db.queryMaps(`SELECT id,name,spec,updated_at FROM saved_filter
		WHERE user_id=? AND deleted_at IS NULL ORDER BY name COLLATE NOCASE`, sess.userID)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, orEmpty(rows))
}

// POST /api/saved-filters {name, spec} — saving under an existing name replaces it.
func (s *Server) handleSavedFilterSave(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var body struct {
		Name string     `json:"name"`
		Spec filterSpec `json:"spec"`
	}
	if err := readJSON(r, &body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeJSON(w, 400, map[string]string{"error": "name is required"})
		return
	}
	// validate before storing
	if _, _, err := buildWhere(body.Spec, []string{"x"}); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	name := strings.TrimSpace(body.Name)
	specJSON, _ := json.Marshal(body.Spec)
	now := nowISO()
	var id string
	err := s.db.QueryRow(`SELECT id FROM saved_filter WHERE user_id=? AND deleted_at IS NULL AND name=?`, sess.userID, name).Scan(&id)
	if err == nil {
		_, err = s.db.Exec(`UPDATE saved_filter SET spec=?, updated_at=? WHERE id=?`, string(specJSON), now, id)
	} else {
		id = newID()
		_, err = s.db.Exec(`INSERT INTO saved_filter(id,user_id,name,spec,created_at,updated_at) VALUES(?,?,?,?,?,?)`,
			id, sess.userID, name, string(specJSON), now, now)
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"id": id})
}

// DELETE /api/saved-filters/{id}
func (s *Server) handleSavedFilterDelete(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	res, err := s.db.Exec(`UPDATE saved_filter SET deleted_at=? WHERE id=? AND user_id=? AND deleted_at IS NULL`,
		nowISO(), r.PathValue("id"), sess.userID)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
