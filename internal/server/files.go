package server

import (
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/seekr-osint/seekr/internal/scan/filetext"
	"github.com/seekr-osint/seekr/internal/store"
)

// maxFile is the largest single uploaded file.
const maxFile = 50 << 20

// fileRoutes mounts the files of a person or a case below its route.
func (s *Server) fileRoutes(r chi.Router, owner string) {
	r.Get("/", s.handleListFiles(owner))
	r.Post("/", s.handleUploadFiles(owner))
	r.Route("/{fid}", func(r chi.Router) {
		r.Use(s.fileOwned(owner))
		r.Get("/", s.handleGetFile)
		r.Get("/download", s.handleDownloadFile)
		r.Get("/text", s.handleFileText)
		r.Put("/", s.handleUpdateFile)
		r.Delete("/", s.handleDeleteFile)
	})
}

// fileOwned rejects a file that does not belong to the person or case in the URL.
func (s *Server) fileOwned(owner string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			personID, caseID, err := s.Store.FileOwner(r.Context(), urlParam(r, "fid"))
			if err != nil {
				s.writeStoreError(w, err)
				return
			}
			if (owner == "person" && personID != urlParam(r, "id")) || (owner == "case" && caseID != urlParam(r, "id")) {
				writeError(w, http.StatusNotFound, "not found")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (s *Server) ownerExists(r *http.Request, owner string) error {
	if owner == "case" {
		_, err := s.Store.GetCase(r.Context(), urlParam(r, "id"))
		return err
	}
	_, err := s.Store.GetPerson(r.Context(), urlParam(r, "id"))
	return err
}

func (s *Server) handleListFiles(owner string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.ownerExists(r, owner); err != nil {
			s.writeStoreError(w, err)
			return
		}
		id := urlParam(r, "id")
		var files []store.FileInfo
		var err error
		if owner == "case" {
			files, err = s.Store.ListFiles(r.Context(), "", id)
		} else {
			files, err = s.Store.ListFiles(r.Context(), id, "")
		}
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, files)
	}
}

func (s *Server) handleUploadFiles(owner string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if err := s.ownerExists(r, owner); err != nil {
			s.writeStoreError(w, err)
			return
		}
		// Several files may come in one request; each one is limited to maxFile.
		r.Body = http.MaxBytesReader(w, r.Body, 4*maxFile)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "upload is too large (max 50 MB per file)")
			return
		}
		headers := r.MultipartForm.File["file"]
		if len(headers) == 0 {
			writeError(w, http.StatusBadRequest, "file is required")
			return
		}
		caption := strings.TrimSpace(r.FormValue("caption"))
		actor := actorFrom(ctx)
		out := make([]store.FileInfo, 0, len(headers))
		for _, h := range headers {
			if h.Size > maxFile {
				writeError(w, http.StatusBadRequest, h.Filename+" is too large (max 50 MB)")
				return
			}
			f, err := h.Open()
			if err != nil {
				writeError(w, http.StatusBadRequest, "could not read "+h.Filename)
				return
			}
			data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
			f.Close()
			if err != nil || len(data) > maxFile {
				writeError(w, http.StatusBadRequest, h.Filename+" is too large or could not be read (max 50 MB)")
				return
			}
			if len(data) == 0 {
				writeError(w, http.StatusBadRequest, h.Filename+" is empty")
				return
			}
			info := filetext.Analyze(h.Filename, data)
			fi := store.FileInfo{Name: safeFileName(h.Filename), Mime: info.Mime, Kind: info.Kind, Caption: caption, UploadedBy: actor.Name}
			if owner == "case" {
				fi.CaseID = urlParam(r, "id")
			} else {
				fi.PersonID = urlParam(r, "id")
			}
			if err := s.Store.CreateFile(ctx, &fi, data, info.Text); err != nil {
				s.writeStoreError(w, err)
				return
			}
			out = append(out, fi)
		}
		writeJSON(w, http.StatusCreated, out)
	}
}

// safeFileName keeps the base name of an uploaded file and limits its length.
func safeFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == "/" {
		name = "file"
	}
	if utf8.RuneCountInString(name) > 255 {
		name = string([]rune(name)[:255])
	}
	return name
}

func (s *Server) handleGetFile(w http.ResponseWriter, r *http.Request) {
	d, err := s.Store.GetFile(r.Context(), urlParam(r, "fid"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	resp := map[string]any{"file": d.FileInfo}
	if d.Kind == filetext.KindArchive {
		entries, err := filetext.Entries(d.Data)
		if err != nil {
			resp["entries_error"] = err.Error()
		}
		resp["entries"] = entries
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	d, err := s.Store.GetFile(r.Context(), urlParam(r, "fid"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	// Always downloaded as an attachment with a generic type, so an uploaded
	// HTML file cannot run in the seekr origin.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(d.Data)))
	w.Write(d.Data)
}

// handleFileText returns the extracted text of a file, or of one file inside
// an archive (entry), a part at a time.
func (s *Server) handleFileText(w http.ResponseWriter, r *http.Request) {
	d, err := s.Store.GetFile(r.Context(), urlParam(r, "fid"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	entry := r.URL.Query().Get("entry")
	name, kind, mt, text := d.Name, d.Kind, d.Mime, d.Text
	if d.Kind == filetext.KindArchive {
		if entry == "" {
			writeError(w, http.StatusBadRequest, "this is an archive: pass entry=<file name> (the file's details list them)")
			return
		}
		info, err := filetext.EntryText(d.Data, entry)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		name, kind, mt, text = entry, info.Kind, info.Mime, info.Text
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	maxChars, _ := strconv.Atoi(r.URL.Query().Get("max_chars"))
	if maxChars <= 0 || maxChars > 60000 {
		maxChars = 20000
	}
	part, more := filetext.Slice(text, offset, maxChars)
	resp := map[string]any{
		"name": name, "entry": entry, "kind": kind, "mime": mt,
		"total_chars": utf8.RuneCountInString(text), "offset": offset,
		"text": part, "more": more,
	}
	if text == "" {
		resp["note"] = "no text could be extracted from this file; download it to read it"
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleUpdateFile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Caption string `json:"caption"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.Store.UpdateFileCaption(r.Context(), urlParam(r, "fid"), strings.TrimSpace(body.Caption)); err != nil {
		s.writeStoreError(w, err)
		return
	}
	d, err := s.Store.GetFile(r.Context(), urlParam(r, "fid"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d.FileInfo)
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteFile(r.Context(), urlParam(r, "fid")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
