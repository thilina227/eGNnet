package main

import (
	"bytes"
	"embed"
	"net/http"
	"time"
)

// The officer user guide ships inside the exe so Help works offline and on a
// plain eGNnet.exe copied without the installer. The PDFs are built from the
// user guide doc and committed under docs/guides/; replace them there when the
// guide changes.
//
//go:embed docs/guides/eGNnet-user-guide.pdf docs/guides/eGNnet-user-guide-sinhala.pdf
var guideFS embed.FS

// userGuides maps a UI language to its guide. Languages without their own
// guide yet (Tamil) fall back to English.
var userGuides = map[string]string{
	"en": "eGNnet-user-guide.pdf",
	"si": "eGNnet-user-guide-sinhala.pdf",
}

// userGuideFile returns the guide file name for a UI language.
func userGuideFile(lang string) string {
	if f, ok := userGuides[lang]; ok {
		return f
	}
	return userGuides["en"]
}

// GET /help/user-guide?lang=en|si|ta — the user guide PDF for the officer's
// current language, shown inline (WebView2 and browsers have a PDF viewer).
// Public, like the login page, so it can help before sign-in too.
func (s *Server) handleUserGuide(w http.ResponseWriter, r *http.Request) {
	name := userGuideFile(r.URL.Query().Get("lang"))
	b, err := guideFS.ReadFile("docs/guides/" + name)
	if err != nil {
		http.Error(w, "user guide not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="`+name+`"`)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
}
