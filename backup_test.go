package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// Simulate one backup a day for 400 days and check the retention set.
func TestRetentionKeepGFS(t *testing.T) {
	end := time.Date(2026, 12, 19, 9, 0, 0, 0, time.Local) // a Saturday
	var files []backupFile
	for i := 0; i < 400; i++ {
		d := end.AddDate(0, 0, -i)
		files = append(files, backupFile{Name: backupPrefix + d.Format(backupStamp) + backupExt, Taken: d})
	}
	keep := retentionKeep(files, 7, 4, 6)

	var daily, weekly, monthly []string
	for _, f := range files {
		for _, r := range keep[f.Name] {
			switch r {
			case "daily":
				daily = append(daily, f.Taken.Format("2006-01-02 Mon"))
			case "weekly":
				weekly = append(weekly, f.Taken.Format("2006-01-02 Mon"))
			case "monthly":
				monthly = append(monthly, f.Taken.Format("2006-01-02"))
			}
		}
	}
	if len(daily) != 7 || daily[0] != "2026-12-19 Sat" || daily[6] != "2026-12-13 Sun" {
		t.Errorf("daily = %v", daily)
	}
	// current (unfinished) week's newest, then the three previous Sundays
	wantW := []string{"2026-12-19 Sat", "2026-12-13 Sun", "2026-12-06 Sun", "2026-11-29 Sun"}
	if !equal(weekly, wantW) {
		t.Errorf("weekly = %v want %v", weekly, wantW)
	}
	// this month so far, then the last day of the five months before
	wantM := []string{"2026-12-19", "2026-11-30", "2026-10-31", "2026-09-30", "2026-08-31", "2026-07-31"}
	if !equal(monthly, wantM) {
		t.Errorf("monthly = %v want %v", monthly, wantM)
	}
	if len(keep) != 7+2+5 { // 7 days, 2 older Sundays, 5 older month-ends
		t.Errorf("kept %d files, want 14", len(keep))
	}
}

// A week with no Sunday backup falls back to the latest backup of that week.
func TestRetentionWeekWithoutSunday(t *testing.T) {
	mk := func(s string) backupFile {
		d, _ := time.ParseInLocation("2006-01-02", s, time.Local)
		return backupFile{Name: s, Taken: d}
	}
	files := []backupFile{mk("2026-12-16"), mk("2026-12-10"), mk("2026-12-09"), mk("2026-12-01")} // Wed, Thu, Wed, Tue
	keep := retentionKeep(files, 0, 4, 0)
	var got []string
	for n := range keep {
		got = append(got, n)
	}
	sort.Strings(got)
	if !equal(got, []string{"2026-12-01", "2026-12-10", "2026-12-16"}) {
		t.Errorf("weekly picks = %v", got)
	}
}

func TestBackupCreateAndPrune(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "eGNnet.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrate(); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, "photos"), 0o755)
	os.WriteFile(filepath.Join(dir, "photos", "m1.jpg"), []byte("jpegdata"), 0o644)
	os.MkdirAll(filepath.Join(dir, "documents", "r1"), 0o755)
	os.WriteFile(filepath.Join(dir, "documents", "r1", "p1.jpg"), []byte("doc"), 0o644)

	b := newBackupManager(db, dir, nil)
	db.Exec(`UPDATE app_config SET backup_keep_daily=2, backup_keep_weekly=0, backup_keep_monthly=0`)

	// an unrelated file in the backup folder must survive pruning
	os.MkdirAll(b.defaultDir(), 0o755)
	os.WriteFile(filepath.Join(b.defaultDir(), "my-notes.txt"), []byte("x"), 0o644)

	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	for i := 0; i < 4; i++ {
		d := day.AddDate(0, 0, i)
		b.now = func() time.Time { return d }
		if _, err := b.run("test"); err != nil {
			t.Fatal(err)
		}
	}
	// two more the same day: kept for 24h, then pruned to one per day
	b.run("test")
	files, _ := b.list()
	if len(files) != 3 || files[0].Keep[0] != "daily" || files[1].Keep[0] != "recent" {
		t.Fatalf("same-day backups: %+v", files)
	}
	later := day.AddDate(0, 0, 4)
	b.now = func() time.Time { return later }
	b.prune()
	b.now = func() time.Time { return day.AddDate(0, 0, 3) }
	files, _ = b.list()
	if len(files) != 2 || files[0].TakenAt[:10] != "2026-12-04" || files[1].TakenAt[:10] != "2026-12-03" {
		t.Fatalf("after prune: %+v", files)
	}
	if _, err := os.Stat(filepath.Join(b.defaultDir(), "my-notes.txt")); err != nil {
		t.Error("unrelated file was removed")
	}
	// runIfDue: a backup already exists today → no new file
	b.runIfDue()
	if f, _ := b.list(); len(f) != 2 {
		t.Errorf("runIfDue made an extra backup")
	}

	zr, err := zip.OpenReader(filepath.Join(b.defaultDir(), files[0].Name))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"eGNnet.db", "photos/m1.jpg", "documents/r1/p1.jpg"} {
		if !names[want] {
			t.Errorf("zip lacks %s (has %v)", want, names)
		}
	}
	// the DB in the zip opens and has the schema
	tmp := filepath.Join(t.TempDir(), "x.db")
	for _, f := range zr.File {
		if f.Name == "eGNnet.db" {
			rc, _ := f.Open()
			out, _ := os.Create(tmp)
			buf := make([]byte, 1<<20)
			for {
				n, err := rc.Read(buf)
				out.Write(buf[:n])
				if err != nil {
					break
				}
			}
			out.Close()
			rc.Close()
		}
	}
	db2, err := openDB(tmp)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var n int
	if err := db2.QueryRow(`SELECT COUNT(*) FROM lookup_option`).Scan(&n); err != nil || n == 0 {
		t.Errorf("restored DB lookup_option count=%d err=%v", n, err)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
