package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Scheduled local backups.
//
// There is one daily job, not separate daily/weekly/monthly schedulers. Once a
// day (the first time the app is running that day, then checked hourly) it
// writes a consistent snapshot of the database plus the photo and document
// picture folders into one zip in the backup folder. Retention then keeps a
// grandfather-father-son set of those same files:
//
//   - daily:   the newest backup of each of the last N days that have one
//   - weekly:  the newest backup of each of the last N weeks (Mon–Sun), which
//     is the Sunday backup when there is one, otherwise the latest that week
//   - monthly: the newest backup of each of the last N months, i.e. the last
//     day of the month that has a backup
//
// Backups from the last 24 hours are also kept (so extra "Back up now" copies
// on the same day are not pruned straight away).
//
// A file is kept if any rule keeps it; every other eGNnet backup file in the
// folder is deleted. Files not named like ours are never touched.
//
// "Last N days/weeks/months that have one" (rather than calendar windows)
// means a PC that was switched off for a while still keeps N of each.

const (
	backupPrefix = "eGNnet-backup-"
	backupExt    = ".zip"
	backupStamp  = "2006-01-02_150405" // local time
	backupDBName = "eGNnet.db"
)

// folders under the app-data dir that hold officer files and go in each backup
var backupFileDirs = []string{"photos", "documents"}

type backupConfig struct {
	Enabled     bool   `json:"enabled"`
	Dir         string `json:"dir"` // "" = default (<app-data>/backups)
	KeepDaily   int    `json:"keep_daily"`
	KeepWeekly  int    `json:"keep_weekly"`
	KeepMonthly int    `json:"keep_monthly"`
}

type backupFile struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size_bytes"`
	Taken   time.Time `json:"-"`
	TakenAt string    `json:"taken_at"` // local, "2006-01-02 15:04:05"
	Keep    []string  `json:"keep"`     // which rules keep it: daily/weekly/monthly
}

type backupStatus struct {
	Running   bool   `json:"running"`
	LastRunAt string `json:"last_run_at,omitempty"`
	LastOK    bool   `json:"last_ok"`
	LastError string `json:"last_error,omitempty"`
	LastFile  string `json:"last_file,omitempty"`
}

type backupManager struct {
	db      *DB
	dataDir string
	log     *appLogger
	now     func() time.Time // test hook

	mu     sync.Mutex // guards status; runMu serialises backups
	runMu  sync.Mutex
	status backupStatus
	stop   chan struct{}
}

func newBackupManager(db *DB, dataDir string, lg *appLogger) *backupManager {
	return &backupManager{db: db, dataDir: dataDir, log: lg, now: time.Now, stop: make(chan struct{})}
}

func (b *backupManager) defaultDir() string { return filepath.Join(b.dataDir, "backups") }

func (b *backupManager) config() backupConfig {
	c := backupConfig{Enabled: true, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6}
	var en int
	if err := b.db.QueryRow(`SELECT backup_enabled, COALESCE(backup_dir,''), backup_keep_daily,
		backup_keep_weekly, backup_keep_monthly FROM app_config WHERE id=1`).
		Scan(&en, &c.Dir, &c.KeepDaily, &c.KeepWeekly, &c.KeepMonthly); err == nil {
		c.Enabled = en != 0
	}
	return c
}

// dir is the folder backups are written to.
func (b *backupManager) dir() string {
	if d := strings.TrimSpace(b.config().Dir); d != "" {
		return d
	}
	return b.defaultDir()
}

func (b *backupManager) getStatus() backupStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status
}

func (b *backupManager) logf(level, action, format string, a ...any) {
	if b.log != nil {
		b.log.write(level, "system", "", "", action, fmt.Sprintf(format, a...))
	}
}

// start runs the daily job in the background until stop is closed.
func (b *backupManager) start() {
	go func() {
		// give startup (migrations, first page load) a moment first
		select {
		case <-time.After(30 * time.Second):
		case <-b.stop:
			return
		}
		b.runIfDue()
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				b.runIfDue()
			case <-b.stop:
				return
			}
		}
	}()
}

// shutdown stops the schedule and waits for a backup in progress to finish,
// so the database can be closed safely (e.g. before an update restart).
func (b *backupManager) shutdown() {
	select {
	case <-b.stop:
	default:
		close(b.stop)
	}
	b.runMu.Lock()
	b.runMu.Unlock() //nolint:staticcheck // just waiting for run() to end
}

// runIfDue takes today's backup if scheduling is on and there is none yet.
func (b *backupManager) runIfDue() {
	if !b.config().Enabled {
		return
	}
	today := b.now().Format("2006-01-02")
	files, _ := b.list()
	for _, f := range files {
		if f.Taken.Format("2006-01-02") == today {
			return
		}
	}
	_, _ = b.run("scheduled")
}

// runAsync starts a backup in the background. It returns false if one is
// already running.
func (b *backupManager) runAsync(reason string) bool {
	b.mu.Lock()
	if b.status.Running {
		b.mu.Unlock()
		return false
	}
	b.status.Running = true // shown at once; run() resets it when done
	b.mu.Unlock()
	go func() { _, _ = b.run(reason) }()
	return true
}

// run takes one backup now and then applies retention.
func (b *backupManager) run(reason string) (string, error) {
	b.runMu.Lock()
	defer b.runMu.Unlock()
	b.mu.Lock()
	b.status.Running = true
	b.mu.Unlock()

	started := b.now()
	name, err := b.create(started)
	removed := 0
	if err == nil {
		removed, _ = b.prune()
	}

	b.mu.Lock()
	b.status.Running = false
	b.status.LastRunAt = started.Format("2006-01-02 15:04:05")
	b.status.LastOK = err == nil
	b.status.LastFile = name
	b.status.LastError = ""
	if err != nil {
		b.status.LastError = err.Error()
	}
	b.mu.Unlock()

	if err != nil {
		b.logf("error", "backup_failed", "%s backup failed: %v", reason, err)
	} else {
		b.logf("info", "backup_done", "%s backup %s written to %s; %d old backup(s) removed",
			reason, name, b.dir(), removed)
	}
	return name, err
}

// create writes eGNnet-backup-<stamp>.zip with a consistent DB snapshot and
// the officer file folders. It writes to a temp name and renames at the end,
// so a half-written backup is never mistaken for a good one.
func (b *backupManager) create(now time.Time) (string, error) {
	dir := b.dir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("cannot create backup folder %s: %w", dir, err)
	}
	name := backupPrefix + now.Format(backupStamp) + backupExt
	final := filepath.Join(dir, name)
	if _, err := os.Stat(final); err == nil { // two runs in the same second
		name = backupPrefix + now.Format(backupStamp) + fmt.Sprintf("-%d", now.Nanosecond()/1e6) + backupExt
		final = filepath.Join(dir, name)
	}

	// 1) consistent snapshot of the live DB (safe while the app is in use)
	snap := filepath.Join(dir, ".egnnet-snapshot-"+newID()+".db")
	defer os.Remove(snap)
	if _, err := b.db.Exec(`VACUUM INTO ?`, snap); err != nil {
		return "", fmt.Errorf("database snapshot failed: %w", err)
	}

	// 2) zip it together with the file folders
	tmp := final + ".tmp"
	if err := b.writeZip(tmp, snap); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return name, nil
}

func (b *backupManager) writeZip(dst, snap string) error {
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	fail := func(e error) error { zw.Close(); out.Close(); return e }

	if err := addFileToZip(zw, snap, backupDBName, zip.Deflate); err != nil {
		return fail(fmt.Errorf("adding database: %w", err))
	}
	for _, sub := range backupFileDirs {
		root := filepath.Join(b.dataDir, sub)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			rel, err := filepath.Rel(b.dataDir, p)
			if err != nil {
				return err
			}
			// pictures are already compressed: store, don't deflate
			return addFileToZip(zw, p, filepath.ToSlash(rel), zip.Store)
		})
		if err != nil {
			return fail(fmt.Errorf("adding %s: %w", sub, err))
		}
	}
	if err := zw.Close(); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func addFileToZip(zw *zip.Writer, src, name string, method uint16) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	h, err := zip.FileInfoHeader(fi)
	if err != nil {
		return err
	}
	h.Name = name
	h.Method = method
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, in)
	return err
}

// parseBackupName returns the local time encoded in one of our file names.
func parseBackupName(name string) (time.Time, bool) {
	if !strings.HasPrefix(name, backupPrefix) || !strings.HasSuffix(name, backupExt) {
		return time.Time{}, false
	}
	s := strings.TrimSuffix(strings.TrimPrefix(name, backupPrefix), backupExt)
	if len(s) < len(backupStamp) {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(backupStamp, s[:len(backupStamp)], time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// list returns our backup files in the backup folder, newest first, each
// tagged with the retention rules that keep it.
func (b *backupManager) list() ([]backupFile, error) {
	entries, err := os.ReadDir(b.dir())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []backupFile{}, nil
		}
		return nil, err
	}
	files := []backupFile{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		t, ok := parseBackupName(e.Name())
		if !ok {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, backupFile{Name: e.Name(), Size: fi.Size(), Taken: t,
			TakenAt: t.Format("2006-01-02 15:04:05")})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].Taken.Equal(files[j].Taken) {
			return files[i].Name > files[j].Name
		}
		return files[i].Taken.After(files[j].Taken)
	})
	c := b.config()
	keep := retentionKeep(files, c.KeepDaily, c.KeepWeekly, c.KeepMonthly)
	now := b.now()
	for i := range files {
		files[i].Keep = keep[files[i].Name]
		// anything from the last 24 hours stays, so a "Back up now" never
		// replaces this morning's backup (which may predate a mistake)
		if files[i].Keep == nil && now.Sub(files[i].Taken) < 24*time.Hour {
			files[i].Keep = []string{"recent"}
		}
		if files[i].Keep == nil {
			files[i].Keep = []string{}
		}
	}
	return files, nil
}

// retentionKeep decides which backups to keep. files must be newest first.
// For each rule it walks the files, takes the first (newest) file of each new
// period, and stops after n periods.
func retentionKeep(files []backupFile, daily, weekly, monthly int) map[string][]string {
	keep := map[string][]string{}
	pick := func(rule string, n int, period func(time.Time) string) {
		seen := map[string]bool{}
		for _, f := range files {
			if len(seen) >= n {
				return
			}
			p := period(f.Taken)
			if seen[p] {
				continue
			}
			seen[p] = true
			keep[f.Name] = append(keep[f.Name], rule)
		}
	}
	pick("daily", daily, func(t time.Time) string { return t.Format("2006-01-02") })
	// weeks run Monday–Sunday, so the newest backup of a week is its Sunday
	// one when there is one
	pick("weekly", weekly, func(t time.Time) string {
		wd := (int(t.Weekday()) + 6) % 7 // Mon=0 … Sun=6
		return t.AddDate(0, 0, -wd).Format("2006-01-02")
	})
	pick("monthly", monthly, func(t time.Time) string { return t.Format("2006-01") })
	return keep
}

// prune deletes our backups that no retention rule keeps.
func (b *backupManager) prune() (int, error) {
	files, err := b.list()
	if err != nil {
		return 0, err
	}
	if len(files) == 0 {
		return 0, nil
	}
	removed := 0
	dir := b.dir()
	for i, f := range files {
		if i == 0 || len(f.Keep) > 0 { // never delete the newest backup
			continue
		}
		if os.Remove(filepath.Join(dir, f.Name)) == nil {
			removed++
		}
	}
	// leftovers from an interrupted run
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, ".egnnet-snapshot-") ||
			(strings.HasPrefix(n, backupPrefix) && strings.HasSuffix(n, backupExt+".tmp")) {
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 6*time.Hour {
				_ = os.Remove(filepath.Join(dir, n))
			}
		}
	}
	return removed, nil
}

// checkWritable verifies a folder can be created and written to.
func checkWritable(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".egnnet-write-test-*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}
