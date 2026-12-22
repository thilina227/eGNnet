package main

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestSearchQueriesUseIndexes guards the Households search against full-table
// scans of member and the household child tables. Each criteria-filter field
// and the free-text search must look rows up by household/member index, so
// search time grows with the active division, not with the whole database.
func TestSearchQueriesUseIndexes(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	divs := []string{"gn_x"}
	// A full scan or a per-query automatic index on anything but the outer
	// household loop means a missing index.
	bad := regexp.MustCompile(`^(SCAN (?:m|x|sm|om|mc|member|member_flag|income_source|vehicle|welfare_enrolment)\b|.*AUTOMATIC)`)

	check := func(name string, spec filterSpec) {
		t.Helper()
		where, args, err := buildWhere(spec, divs)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		from := filterBaseFrom
		if spec.Target == "people" {
			from += " JOIN member m ON m.household_id=h.id"
		}
		rows, err := db.Query(`EXPLAIN QUERY PLAN SELECT COUNT(*)`+from+` WHERE `+where, args...)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		defer rows.Close()
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			rows.Scan(&id, &parent, &unused, &detail)
			plan = append(plan, detail)
		}
		for _, line := range plan {
			if bad.MatchString(line) {
				t.Errorf("%s: unindexed step %q\nplan:\n  %s", name, line, strings.Join(plan, "\n  "))
			}
		}
	}

	for _, target := range []string{"households", "people"} {
		check(target+"/q", filterSpec{Target: target, Q: "perera"})
		for _, f := range filterFields {
			c := filterCriterion{Field: f.Key}
			switch f.Kind {
			case fkText:
				c.Op, c.Value = "contains", "a"
			case fkNumber:
				c.Op, c.Value = "gte", "1"
			case fkLookup, fkSet:
				c.Op, c.Values = "in", []string{"a"}
			case fkBool:
				c.Op = "yes"
			}
			check(target+"/"+f.Key, filterSpec{Target: target, Criteria: []filterCriterion{c}})
		}
	}
}
