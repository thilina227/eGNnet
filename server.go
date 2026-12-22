package main

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed internal/web
var webFS embed.FS

// Server holds dependencies and in-memory sessions.
type Server struct {
	db       *DB
	log      *appLogger
	backup   *backupManager
	dataDir  string   // per-user writable app-data folder (photos, logs, db)
	sessions sync.Map // token -> session
	updater  *updater // in-app updates from GitHub Releases (updater.go)
}

type session struct {
	userID         string
	username       string
	role           string
	activeDivision string // the GN division the officer is currently working in (workspace)
	expires        time.Time
}

func newServer(db *DB, lg *appLogger, dataDir string) *Server {
	return &Server{db: db, log: lg, dataDir: dataDir, backup: newBackupManager(db, dataDir, lg), updater: newUpdater(db, lg)}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	// --- public endpoints ---
	mux.HandleFunc("GET /api/config", s.handleConfig)
	mux.HandleFunc("GET /api/version", s.handleVersion)
	mux.HandleFunc("POST /api/setup", s.handleSetup)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.HandleFunc("GET /api/me", s.handleMe)
	mux.HandleFunc("POST /api/password-reset", s.handlePasswordReset)
	mux.HandleFunc("POST /api/restore", s.handleRestore) // first-run only
	mux.HandleFunc("GET /api/i18n/{lang}", s.handleI18n)
	mux.HandleFunc("GET /api/provinces", s.handleProvinces)
	mux.HandleFunc("GET /api/districts", s.handleDistricts)
	mux.HandleFunc("GET /api/ds-divisions", s.handleDSDivisions)
	mux.HandleFunc("GET /api/gn-divisions", s.handleGNDivisions)
	mux.HandleFunc("GET /help/user-guide", s.handleUserGuide) // help.go

	// --- authenticated endpoints ---
	mux.Handle("GET /api/lookups", s.auth(s.handleLookups))
	mux.Handle("GET /api/stats", s.auth(s.handleStats))
	mux.Handle("GET /api/households", s.auth(s.handleHouseholdList))
	mux.Handle("POST /api/households", s.auth(s.handleHouseholdCreate))
	mux.Handle("GET /api/households/{id}", s.auth(s.handleHouseholdGet))
	mux.Handle("PUT /api/households/{id}", s.auth(s.handleHouseholdUpdate))
	mux.Handle("DELETE /api/households/{id}", s.auth(s.handleHouseholdDelete))
	mux.Handle("POST /api/households/{id}/members", s.auth(s.handleMemberCreate))
	mux.Handle("PUT /api/members/{id}", s.auth(s.handleMemberUpdate))
	mux.Handle("DELETE /api/members/{id}", s.auth(s.handleMemberDelete))
	mux.Handle("GET /api/members/{id}/photo", s.auth(s.handleMemberPhotoGet))
	mux.Handle("POST /api/members/{id}/photo", s.auth(s.handleMemberPhotoUpload))
	mux.Handle("DELETE /api/members/{id}/photo", s.auth(s.handleMemberPhotoDelete))
	mux.Handle("POST /api/members/{id}/exit", s.auth(s.handleExitCreate))
	mux.Handle("GET /api/exits", s.auth(s.handleExitList))
	mux.Handle("PUT /api/exits/{id}", s.auth(s.handleExitUpdate))
	mux.Handle("POST /api/exits/{id}/return", s.auth(s.handleExitReturn))
	mux.Handle("DELETE /api/exits/{id}", s.auth(s.handleExitDelete))
	mux.Handle("GET /export/exits.csv", s.auth(s.handleExitCSV))
	mux.Handle("GET /report/exits", s.auth(s.handleExitReport))
	mux.Handle("GET /api/households/{id}/welfare", s.auth(s.handleWelfareList))
	mux.Handle("POST /api/households/{id}/welfare", s.auth(s.handleWelfareCreate))
	mux.Handle("DELETE /api/welfare/{id}", s.auth(s.handleWelfareDelete))
	mux.Handle("GET /api/welfare-programs", s.auth(s.handleWelfarePrograms))
	mux.Handle("GET /api/my-divisions", s.auth(s.handleMyDivisions))
	mux.Handle("POST /api/active-division", s.auth(s.handleSetActiveDivision))
	mux.Handle("POST /api/my-divisions", s.auth(s.handleMyDivisionAdd))
	mux.Handle("DELETE /api/my-divisions/{id}", s.auth(s.handleMyDivisionRemove))
	mux.Handle("PUT /api/my-divisions/{id}/gn-no", s.auth(s.handleMyDivisionGNNo))

	// --- officer account + handover (officers.go) ---
	mux.Handle("GET /api/officer/me", s.auth(s.handleOfficerMe))
	mux.Handle("PUT /api/officer/me", s.auth(s.handleOfficerUpdate))
	mux.Handle("POST /api/account/password", s.auth(s.handlePasswordChange))
	mux.Handle("POST /api/account/recovery-key", s.auth(s.handleRecoveryKeyCreate))
	mux.Handle("GET /api/handover/officers", s.auth(s.handleHandoverOfficers))
	mux.Handle("GET /api/handover/history", s.auth(s.handleHandoverHistory))
	mux.Handle("GET /api/handover/register", s.auth(s.handleHandoverRegister))
	mux.Handle("POST /api/handover", s.auth(s.handleHandover))

	// asset & economy collections (household children)
	mux.Handle("GET /api/households/{id}/assets", s.auth(s.handleAssetsGet))
	mux.Handle("POST /api/households/{id}/assets/{collection}", s.auth(s.handleAssetCreate))
	mux.Handle("PUT /api/assets/{collection}/{id}", s.auth(s.handleAssetUpdate))
	mux.Handle("DELETE /api/assets/{collection}/{id}", s.auth(s.handleAssetDelete))
	mux.Handle("PUT /api/households/{id}/finance", s.auth(s.handleFinanceUpsert))

	// --- office inventory (division-scoped stock register + history) ---
	mux.Handle("GET /api/inventory", s.auth(s.handleInventoryList))
	mux.Handle("POST /api/inventory", s.auth(s.handleInventoryCreate))
	mux.Handle("PUT /api/inventory/{id}", s.auth(s.handleInventoryUpdate))
	mux.Handle("DELETE /api/inventory/{id}", s.auth(s.handleInventoryDelete))
	mux.Handle("GET /api/inventory/{id}/txns", s.auth(s.handleInventoryTxns))
	mux.Handle("POST /api/inventory/{id}/txns", s.auth(s.handleInventoryTxnCreate))
	mux.Handle("GET /api/inventory/{id}/units", s.auth(s.handleAssetUnitList))
	mux.Handle("POST /api/inventory/{id}/units", s.auth(s.handleAssetUnitCreate))
	mux.Handle("PUT /api/inventory-units/{uid}", s.auth(s.handleAssetUnitUpdate))
	mux.Handle("DELETE /api/inventory-units/{uid}", s.auth(s.handleAssetUnitDelete))
	mux.Handle("GET /api/inventory-units/{uid}/events", s.auth(s.handleAssetEvents))
	mux.Handle("POST /api/inventory-units/{uid}/events", s.auth(s.handleAssetEventCreate))

	// --- work diary / day-book (division-scoped) ---
	mux.Handle("GET /api/diary", s.auth(s.handleDiaryList))
	mux.Handle("POST /api/diary", s.auth(s.handleDiaryCreate))
	mux.Handle("PUT /api/diary/{id}", s.auth(s.handleDiaryUpdate))
	mux.Handle("DELETE /api/diary/{id}", s.auth(s.handleDiaryDelete))

	// --- transfer-of-work log (division-scoped) ---
	mux.Handle("GET /api/transfers", s.auth(s.handleTransferList))
	mux.Handle("POST /api/transfers", s.auth(s.handleTransferCreate))
	mux.Handle("PUT /api/transfers/{id}", s.auth(s.handleTransferUpdate))
	mux.Handle("DELETE /api/transfers/{id}", s.auth(s.handleTransferDelete))

	// --- document reports (certificates / applications issued, with pictures) ---
	mux.Handle("GET /api/documents", s.auth(s.handleDocList))
	mux.Handle("POST /api/documents", s.auth(s.handleDocCreate))
	mux.Handle("GET /api/documents/{id}", s.auth(s.handleDocGet))
	mux.Handle("PUT /api/documents/{id}", s.auth(s.handleDocUpdate))
	mux.Handle("DELETE /api/documents/{id}", s.auth(s.handleDocDelete))
	mux.Handle("POST /api/documents/{id}/photos", s.auth(s.handleDocPhotoUpload))
	mux.Handle("GET /api/document-photos/{pid}", s.auth(s.handleDocPhotoGet))
	mux.Handle("DELETE /api/document-photos/{pid}", s.auth(s.handleDocPhotoDelete))
	mux.Handle("GET /api/document-requesters", s.auth(s.handleDocRequesterSearch))
	mux.Handle("GET /report/documents", s.auth(s.handleDocRegisterReport))
	mux.Handle("GET /report/document/{id}", s.auth(s.handleDocReport))

	// --- in-app issue / feedback reporting ---
	mux.Handle("GET /api/issues", s.auth(s.handleIssueList))
	mux.Handle("POST /api/issues", s.auth(s.handleIssueCreate))
	mux.Handle("GET /api/issues/config", s.auth(s.handleIssueConfigGet))
	mux.Handle("PUT /api/issues/config", s.auth(s.handleIssueConfigSet))
	mux.Handle("GET /api/issues/{id}/email", s.auth(s.handleIssueEmail))
	mux.Handle("PUT /api/issues/{id}", s.auth(s.handleIssueUpdate))
	mux.Handle("DELETE /api/issues/{id}", s.auth(s.handleIssueDelete))

	// --- in-app updates (updater.go) ---
	mux.Handle("GET /api/update/status", s.auth(s.handleUpdateStatus))
	mux.Handle("POST /api/update/check", s.auth(s.handleUpdateCheck))
	mux.Handle("POST /api/update/install", s.auth(s.handleUpdateInstall))
	mux.Handle("POST /api/update/restart", s.auth(s.handleUpdateRestart))
	mux.Handle("PUT /api/update/config", s.auth(s.handleUpdateConfig))

	// --- application log / retention (admin settings) ---
	mux.Handle("GET /api/admin/logs", s.auth(s.handleLogList))
	mux.Handle("GET /api/admin/log-config", s.auth(s.handleLogConfigGet))
	mux.Handle("PUT /api/admin/log-config", s.auth(s.handleLogConfigSet))
	mux.Handle("POST /api/admin/logs/sweep", s.auth(s.handleLogSweep))
	mux.Handle("GET /api/admin/logs/export", s.auth(s.handleLogExport))

	// --- scheduled local backups (admin settings) ---
	mux.Handle("GET /api/admin/backups", s.auth(s.handleBackupList))
	mux.Handle("PUT /api/admin/backup-config", s.auth(s.handleBackupConfigSet))
	mux.Handle("POST /api/admin/backups/run", s.auth(s.handleBackupRun))
	mux.Handle("GET /api/admin/backups/{name}", s.auth(s.handleBackupDownload))
	mux.Handle("POST /api/admin/restore", s.auth(s.handleAdminRestore))

	// --- criteria filter + exports (households / people) ---
	mux.Handle("GET /api/filter/fields", s.auth(s.handleFilterFields))
	mux.Handle("POST /api/filter", s.auth(s.handleFilterRun))
	mux.Handle("GET /export/filter.csv", s.auth(s.handleFilterCSV))
	mux.Handle("GET /report/filter", s.auth(s.handleFilterReport))
	mux.Handle("GET /api/saved-filters", s.auth(s.handleSavedFilterList))
	mux.Handle("POST /api/saved-filters", s.auth(s.handleSavedFilterSave))
	mux.Handle("DELETE /api/saved-filters/{id}", s.auth(s.handleSavedFilterDelete))

	// --- printable reports (server-rendered HTML; print / save as PDF) ---
	mux.Handle("GET /report/household/{id}", s.auth(s.handleHouseholdReport))
	mux.Handle("GET /report/division/{id}", s.auth(s.handleDivisionReport))
	mux.HandleFunc("GET /report/handover/{id}", s.handleHandoverReport) // session or print token

	// --- static UI ---
	sub, _ := fs.Sub(webFS, "internal/web")
	fileServer := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// serve SPA: real files pass through, everything else returns index.html
		if r.URL.Path != "/" && !strings.Contains(r.URL.Path, "..") {
			if _, err := fs.Stat(sub, strings.TrimPrefix(r.URL.Path, "/")); err == nil {
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		b, _ := fs.ReadFile(sub, "index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(b)
	})

	return s.logRequests(mux)
}

// ---- middleware & helpers ----

// statusRecorder captures the response status so we can log server errors.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

// logRequests records 5xx responses to the operational log as errors.
// Only the method, path (which carries UUIDs, not citizen PII) and status
// are logged — never request bodies.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sr, r)
		if sr.status >= 500 && s.log != nil {
			username := ""
			if sess := s.currentSession(r); sess != nil {
				username = sess.username
			}
			s.log.write("error", "error", "", username, "request_failed",
				r.Method+" "+r.URL.Path+" → "+http.StatusText(sr.status))
		}
	})
}

const cookieName = "egnnet_session"

func (s *Server) auth(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := s.currentSession(r)
		if sess == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
			return
		}
		r = r.WithContext(withSession(r, sess))
		h(w, r)
	})
}

func (s *Server) currentSession(r *http.Request) *session {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	v, ok := s.sessions.Load(c.Value)
	if !ok {
		return nil
	}
	sess := v.(*session)
	if time.Now().After(sess.expires) {
		s.sessions.Delete(c.Value)
		return nil
	}
	return sess
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(r.Body).Decode(v)
}
