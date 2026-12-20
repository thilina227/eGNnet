package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUserGuideByLanguage(t *testing.T) {
	s := &Server{}
	en, _ := guideFS.ReadFile("docs/guides/eGNnet-user-guide.pdf")
	si, _ := guideFS.ReadFile("docs/guides/eGNnet-user-guide-sinhala.pdf")
	if len(en) == 0 || len(si) == 0 || string(en[:5]) != "%PDF-" || string(si[:5]) != "%PDF-" {
		t.Fatal("embedded user guides missing or not PDFs")
	}
	cases := []struct {
		lang string
		want []byte
	}{{"en", en}, {"si", si}, {"ta", en}, {"", en}, {"xx", en}}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		s.handleUserGuide(rec, httptest.NewRequest(http.MethodGet, "/help/user-guide?lang="+c.lang, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("lang %q: status %d", c.lang, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/pdf" {
			t.Fatalf("lang %q: content type %q", c.lang, ct)
		}
		if rec.Body.Len() != len(c.want) {
			t.Fatalf("lang %q: got %d bytes, want %d", c.lang, rec.Body.Len(), len(c.want))
		}
	}
}
