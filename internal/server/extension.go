package server

import (
	"archive/zip"
	"embed"
	"io/fs"
	"net/http"
	"path"
)

// The seekr capture browser extension, served as a zip to load unpacked.
//
//go:embed extension
var extensionFiles embed.FS

func (s *Server) handleExtensionZip(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="seekr-capture-extension.zip"`)
	zw := zip.NewWriter(w)
	fs.WalkDir(extensionFiles, "extension", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := extensionFiles.ReadFile(p)
		if err != nil {
			return err
		}
		f, err := zw.Create(path.Join("seekr-capture", path.Base(p)))
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		return err
	})
	zw.Close()
}
