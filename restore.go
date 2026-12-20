package main

import (
	"archive/zip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Restore from a backup, on a fresh install.
//
// Moving eGNnet to a new PC (or handing over to an officer with a new PC):
// take a backup on the old PC (Settings → Backups → Back up now), copy the
// .zip across, install eGNnet on the new PC, and on the first-run screen
// choose "Restore from a backup" instead of setting up. This is only offered
// before setup is done, so it can never overwrite records already on a PC.
//
// The backup's database is not swapped in as a file (the app keeps its
// database open); its rows are copied table by table into the live database,
// using the columns both have, so a backup from an older version restores
// into a newer one. migrate() then brings it up to date.

const maxRestoreBytes = 4 << 30 // 4 GiB

func (s *Server) setupDone() bool {
	var complete int
	_ = s.db.QueryRow(`SELECT setup_complete FROM app_config WHERE id=1`).Scan(&complete)
	return complete == 1
}

// POST /api/restore — body is the backup .zip file itself. Public, but only
// before setup: the first-run screen on a new PC.
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	if s.setupDone() {
		writeJSON(w, 409, map[string]string{"error": "this PC is already set up; restore from Settings → Backups instead"})
		return
	}
	s.restoreUpload(w, r, "", "")
}

// POST /api/admin/restore — body is the backup .zip; the signed-in officer
// confirms with their password in the X-Confirm-Password header. Replaces
// everything on this PC with the backup, so a safety backup of the current
// data is taken first, and everyone is signed out afterwards.
func (s *Server) handleAdminRestore(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	if !s.checkPassword(sess.userID, r.Header.Get("X-Confirm-Password")) {
		writeJSON(w, 403, map[string]string{"error": "your password is wrong"})
		return
	}
	if s.backup != nil {
		if _, err := s.backup.run("before-restore"); err != nil {
			writeJSON(w, 500, map[string]string{"error": "could not take a safety backup first: " + err.Error()})
			return
		}
	}
	s.restoreUpload(w, r, sess.userID, sess.username)
}

func (s *Server) restoreUpload(w http.ResponseWriter, r *http.Request, userID, username string) {
	tmpDir, err := os.MkdirTemp(s.dataDir, "restore-")
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	defer os.RemoveAll(tmpDir)

	zipPath := filepath.Join(tmpDir, "backup.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, maxRestoreBytes))
	f.Close()
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "could not read the backup file"})
		return
	}
	n, err := s.restoreFromZip(zipPath, tmpDir)
	if err != nil {
		if s.log != nil {
			s.log.write("error", "admin", userID, username, "restore_failed", err.Error())
		}
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if s.log != nil {
		s.log.write("warn", "admin", userID, username, "restore_complete", fmt.Sprintf("restored from backup (%d households)", n))
	}
	// the restored logins may differ from the ones signed in now
	s.sessions.Range(func(k, _ any) bool { s.sessions.Delete(k); return true })
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, 200, map[string]any{"ok": true, "households": n})
}

var errNotBackup = errors.New("this is not an eGNnet backup file")

// restoreFromZip validates the backup, restores its pictures and copies its
// database into the live one. It returns the number of households restored.
func (s *Server) restoreFromZip(zipPath, tmpDir string) (int, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return 0, errNotBackup
	}
	defer zr.Close()

	var dbEntry *zip.File
	for _, zf := range zr.File {
		if zf.Name == backupDBName {
			dbEntry = zf
		}
	}
	if dbEntry == nil {
		return 0, errNotBackup
	}
	snap := filepath.Join(tmpDir, "restore.db")
	if err := extractZipFile(dbEntry, snap); err != nil {
		return 0, err
	}
	// a backup must come from a PC that was set up
	bk, err := sql.Open("sqlite", snap+"?mode=ro")
	if err != nil {
		return 0, errNotBackup
	}
	var complete, users int
	err = bk.QueryRow(`SELECT setup_complete, (SELECT COUNT(*) FROM app_user) FROM app_config WHERE id=1`).Scan(&complete, &users)
	bk.Close()
	if err != nil || complete != 1 || users == 0 {
		return 0, errNotBackup
	}

	// pictures (member photos, document pictures); only into the known folders
	for _, zf := range zr.File {
		name := filepath.ToSlash(filepath.Clean(zf.Name))
		if zf.FileInfo().IsDir() || strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
			continue
		}
		ok := false
		for _, sub := range backupFileDirs {
			if strings.HasPrefix(name, sub+"/") {
				ok = true
			}
		}
		if !ok {
			continue
		}
		if err := extractZipFile(zf, filepath.Join(s.dataDir, filepath.FromSlash(name))); err != nil {
			return 0, fmt.Errorf("restoring %s: %w", name, err)
		}
	}

	if err := s.db.copyFrom(snap); err != nil {
		return 0, fmt.Errorf("restoring the database: %w", err)
	}
	if err := s.db.migrate(); err != nil {
		return 0, fmt.Errorf("updating the restored database: %w", err)
	}
	// a backup folder chosen on the old PC may not exist here: use the default
	var dir sql.NullString
	_ = s.db.QueryRow(`SELECT backup_dir FROM app_config WHERE id=1`).Scan(&dir)
	if d := strings.TrimSpace(dir.String); d != "" {
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			s.db.Exec(`UPDATE app_config SET backup_dir=NULL WHERE id=1`)
		}
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM household WHERE deleted_at IS NULL`).Scan(&n)
	return n, nil
}

func extractZipFile(zf *zip.File, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// copyFrom replaces the rows of every table that both databases have with the
// rows from the SQLite file at path, in one transaction.
func (db *DB) copyFrom(path string) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx) // ATTACH and PRAGMA are per connection
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
		return err
	}
	defer conn.ExecContext(ctx, `PRAGMA foreign_keys=ON`)
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS bk`, path); err != nil {
		return err
	}
	defer conn.ExecContext(ctx, `DETACH DATABASE bk`)

	tables, err := stringsQuery(ctx, conn, `SELECT name FROM bk.sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'
		AND name IN (SELECT name FROM main.sqlite_master WHERE type='table')`)
	if err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `BEGIN`); err != nil {
		return err
	}
	for _, t := range tables {
		cols, err := stringsQuery(ctx, conn, `SELECT b.name FROM pragma_table_info(?, 'bk') b
			JOIN pragma_table_info(?, 'main') m ON m.name=b.name`, t, t)
		if err != nil || len(cols) == 0 {
			conn.ExecContext(ctx, `ROLLBACK`)
			return fmt.Errorf("table %s: %v", t, err)
		}
		q := `"` + strings.Join(cols, `","`) + `"`
		if _, err := conn.ExecContext(ctx, `DELETE FROM main."`+t+`"`); err != nil {
			conn.ExecContext(ctx, `ROLLBACK`)
			return fmt.Errorf("table %s: %w", t, err)
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO main."`+t+`"(`+q+`) SELECT `+q+` FROM bk."`+t+`"`); err != nil {
			conn.ExecContext(ctx, `ROLLBACK`)
			return fmt.Errorf("table %s: %w", t, err)
		}
	}
	_, err = conn.ExecContext(ctx, `COMMIT`)
	return err
}

func stringsQuery(ctx context.Context, conn *sql.Conn, q string, args ...any) ([]string, error) {
	rows, err := conn.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
