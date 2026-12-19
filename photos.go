package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Member photos are stored as files in <app-data>/photos, not as DB blobs.
// member.photo_path holds the bare filename (e.g. "<member-id>.jpg").

const maxPhotoBytes = 5 << 20 // 5 MiB

// allowed image content types -> file extension
var photoTypes = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

func (s *Server) photoDir() string { return filepath.Join(s.dataDir, "photos") }

func (s *Server) memberPhotoPath(memberID string) (string, bool) {
	var p *string
	err := s.db.QueryRow(`SELECT photo_path FROM member WHERE id=? AND deleted_at IS NULL`, memberID).Scan(&p)
	if err != nil || p == nil || *p == "" {
		return "", false
	}
	return *p, true
}

// GET /api/members/{id}/photo — serve the stored image.
func (s *Server) handleMemberPhotoGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name, ok := s.memberPhotoPath(id)
	if !ok {
		writeJSON(w, 404, map[string]string{"error": "no photo"})
		return
	}
	full := filepath.Join(s.photoDir(), filepath.Base(name))
	f, err := os.Open(full)
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": "no photo"})
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", contentTypeForExt(filepath.Ext(name)))
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.Copy(w, f)
}

// POST /api/members/{id}/photo — multipart upload (field "photo").
func (s *Server) handleMemberPhotoUpload(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := r.PathValue("id")

	// confirm the member exists (and isn't deleted)
	var exists int
	s.db.QueryRow(`SELECT COUNT(*) FROM member WHERE id=? AND deleted_at IS NULL`, id).Scan(&exists)
	if exists == 0 {
		writeJSON(w, 404, map[string]string{"error": "member not found"})
		return
	}

	name, status, msg := saveUploadedImage(w, r, "photo", s.photoDir(), id, func() {
		// remove any previous file for this member (possibly a different extension)
		s.removeMemberPhotoFile(id)
	})
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}

	if _, err := s.db.Exec(`UPDATE member SET photo_path=?, updated_at=? WHERE id=?`, name, nowISO(), id); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.db.audit(sess.userID, "member", id, "update", map[string]string{"photo": "set"})
	if s.log != nil {
		s.log.write("info", "admin", sess.userID, sess.username, "member_photo_set", "member "+id)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "photo_path": name})
}

// DELETE /api/members/{id}/photo
func (s *Server) handleMemberPhotoDelete(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := r.PathValue("id")
	s.removeMemberPhotoFile(id)
	s.db.Exec(`UPDATE member SET photo_path=NULL, updated_at=? WHERE id=?`, nowISO(), id)
	s.db.audit(sess.userID, "member", id, "update", map[string]string{"photo": "removed"})
	writeJSON(w, 200, map[string]any{"ok": true})
}

// removeMemberPhotoFile deletes the current photo file for a member, if any.
func (s *Server) removeMemberPhotoFile(memberID string) {
	if name, ok := s.memberPhotoPath(memberID); ok {
		_ = os.Remove(filepath.Join(s.photoDir(), filepath.Base(name)))
	}
}

// saveUploadedImage stores the image in multipart field `field` as
// <dir>/<base><ext>, the extension chosen from the sniffed content type
// (JPEG, PNG or WebP only, at most maxPhotoBytes). beforeWrite, if not nil,
// runs once the upload is known to be a valid image type, just before the file
// is written. On failure it returns an HTTP status and a message; status 0
// means success.
func saveUploadedImage(w http.ResponseWriter, r *http.Request, field, dir, base string, beforeWrite func()) (name string, status int, msg string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPhotoBytes+1024)
	file, _, err := r.FormFile(field)
	if err != nil {
		return "", 400, "no file uploaded"
	}
	defer file.Close()

	// sniff content type from the first 512 bytes
	head := make([]byte, 512)
	n, _ := io.ReadFull(file, head)
	head = head[:n]
	ext, ok := photoTypes[http.DetectContentType(head)]
	if !ok {
		return "", 400, "unsupported image type (use JPEG, PNG or WebP)"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 500, err.Error()
	}
	if beforeWrite != nil {
		beforeWrite()
	}
	name = base + ext
	full := filepath.Join(dir, name)
	out, err := os.Create(full)
	if err != nil {
		return "", 500, err.Error()
	}
	written := int64(len(head))
	if _, err := out.Write(head); err != nil {
		out.Close()
		_ = os.Remove(full)
		return "", 500, err.Error()
	}
	nn, err := io.Copy(out, file)
	written += nn
	out.Close()
	if err != nil || written > maxPhotoBytes {
		_ = os.Remove(full)
		return "", 400, "image too large (max 5 MB)"
	}
	return name, 0, ""
}

func contentTypeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}
