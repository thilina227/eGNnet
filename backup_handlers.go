package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// GET /api/admin/backups — settings, status and the backups on disk.
func (s *Server) handleBackupList(w http.ResponseWriter, r *http.Request) {
	files, err := s.backup.list()
	listErr := ""
	if err != nil {
		listErr = err.Error()
		files = []backupFile{}
	}
	var total int64
	for _, f := range files {
		total += f.Size
	}
	writeJSON(w, 200, map[string]any{
		"config":      s.backup.config(),
		"dir":         s.backup.dir(),
		"default_dir": s.backup.defaultDir(),
		"status":      s.backup.getStatus(),
		"backups":     files,
		"total_bytes": total,
		"list_error":  listErr,
	})
}

// PUT /api/admin/backup-config {enabled, dir, keep_daily, keep_weekly, keep_monthly}
func (s *Server) handleBackupConfigSet(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var c backupConfig
	if err := readJSON(r, &c); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	for _, n := range []int{c.KeepDaily, c.KeepWeekly, c.KeepMonthly} {
		if n < 0 || n > 365 {
			writeJSON(w, 400, map[string]string{"error": "keep counts must be between 0 and 365"})
			return
		}
	}
	if c.KeepDaily+c.KeepWeekly+c.KeepMonthly == 0 {
		writeJSON(w, 400, map[string]string{"error": "keep at least one backup"})
		return
	}
	c.Dir = strings.TrimSpace(c.Dir)
	if c.Dir != "" {
		if !filepath.IsAbs(c.Dir) {
			writeJSON(w, 400, map[string]string{"error": "backup folder must be a full path, e.g. D:\\eGNnet-backups"})
			return
		}
		c.Dir = filepath.Clean(c.Dir)
		if filepath.Clean(c.Dir) == filepath.Clean(s.backup.defaultDir()) {
			c.Dir = ""
		}
	}
	dir := c.Dir
	if dir == "" {
		dir = s.backup.defaultDir()
	}
	if err := checkWritable(dir); err != nil {
		writeJSON(w, 400, map[string]string{"error": "cannot write to backup folder " + dir + ": " + err.Error()})
		return
	}
	en := 0
	if c.Enabled {
		en = 1
	}
	if _, err := s.db.Exec(`UPDATE app_config SET backup_enabled=?, backup_dir=?, backup_keep_daily=?,
		backup_keep_weekly=?, backup_keep_monthly=?, updated_at=? WHERE id=1`,
		en, nullIfEmpty(c.Dir), c.KeepDaily, c.KeepWeekly, c.KeepMonthly, nowISO()); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if s.log != nil {
		s.log.write("info", "admin", sess.userID, sess.username, "backup_config_changed",
			fmt.Sprintf("backups enabled=%v dir=%s keep daily=%d weekly=%d monthly=%d",
				c.Enabled, dir, c.KeepDaily, c.KeepWeekly, c.KeepMonthly))
	}
	// apply new keep counts now (only touches eGNnet backup files)
	go func() { _, _ = s.backup.prune() }()
	writeJSON(w, 200, map[string]any{"ok": true})
}

// POST /api/admin/backups/run — start a backup in the background.
func (s *Server) handleBackupRun(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	if !s.backup.runAsync("manual") {
		writeJSON(w, 409, map[string]string{"error": "a backup is already running"})
		return
	}
	if s.log != nil {
		s.log.write("info", "admin", sess.userID, sess.username, "backup_started", "manual backup started")
	}
	writeJSON(w, 202, map[string]any{"ok": true, "started": true})
}

// GET /api/admin/backups/{name} — download one backup zip.
func (s *Server) handleBackupDownload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name != filepath.Base(name) || strings.ContainsAny(name, `/\`) {
		writeJSON(w, 400, map[string]string{"error": "bad name"})
		return
	}
	if _, ok := parseBackupName(name); !ok {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	p := filepath.Join(s.backup.dir(), name)
	if _, err := os.Stat(p); err != nil {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	sess := sessionFrom(r)
	if s.log != nil {
		s.log.write("info", "admin", sess.userID, sess.username, "backup_downloaded", name)
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeFile(w, r, p)
}
