// Package sitelists converts the site lists of other username-search
// projects (Sherlock, Maigret, WhatsMyName) into seekr services, so the
// account scanner can check thousands of sites without running those tools.
//
// The lists are downloaded on request into a directory next to the user's
// config and converted when they are loaded. Their licenses (MIT for
// Sherlock and Maigret, CC BY-SA 4.0 for WhatsMyName) are shown in the
// interface.
package sitelists

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// List describes one upstream site list.
type List struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Homepage string `json:"homepage"`
	License  string `json:"license"`
	convert  func([]byte, Options) ([]*accounts.Service, error)
}

// Lists are the supported site lists, in order of preference when two
// lists define the same site.
var Lists = []List{
	{ID: "whatsmyname", Name: "WhatsMyName", URL: "https://raw.githubusercontent.com/WebBreacher/WhatsMyName/main/wmn-data.json",
		Homepage: "https://github.com/WebBreacher/WhatsMyName", License: "CC BY-SA 4.0", convert: convertWMN},
	{ID: "sherlock", Name: "Sherlock", URL: "https://raw.githubusercontent.com/sherlock-project/sherlock/master/sherlock_project/resources/data.json",
		Homepage: "https://github.com/sherlock-project/sherlock", License: "MIT", convert: convertSherlock},
	{ID: "maigret", Name: "Maigret", URL: "https://raw.githubusercontent.com/soxoj/maigret/main/maigret/resources/data.json",
		Homepage: "https://github.com/soxoj/maigret", License: "MIT", convert: convertMaigret},
}

// Get returns a list by id.
func Get(id string) (List, bool) {
	for _, l := range Lists {
		if l.ID == id {
			return l, true
		}
	}
	return List{}, false
}

// Options control which sites of the lists are used.
type Options struct {
	// Enabled list ids.
	Enabled map[string]bool
	// NSFW includes adult sites.
	NSFW bool
	// MaigretTop limits Maigret to its N most popular sites (by rank);
	// 0 means every enabled site.
	MaigretTop int
	// Protected includes sites that Maigret or WhatsMyName mark as behind
	// bot protection; they mostly produce errors.
	Protected bool
}

// Status reports a list's state.
type Status struct {
	List
	Enabled    bool   `json:"enabled"`
	Downloaded bool   `json:"downloaded"`
	UpdatedAt  string `json:"updated_at,omitempty"`
	Sites      int    `json:"sites"`
	Used       int    `json:"used"`
	Error      string `json:"error,omitempty"`
}

// path is the file of a known list. The name comes from the built-in list
// table, never from the caller, so it cannot leave dir.
func path(dir string, l List) string { return filepath.Join(dir, l.ID+".json") }

// Update downloads a list into dir after checking that it converts.
func Update(ctx context.Context, hc *httpx.Client, dir, id string) error {
	l, ok := Get(id)
	if !ok {
		return fmt.Errorf("unknown site list %q", id)
	}
	resp, err := hc.GetLarge(ctx, l.URL, 64<<20)
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}
	svcs, err := l.convert(resp.Body, Options{NSFW: true, Protected: true})
	if err != nil {
		return fmt.Errorf("unexpected format: %w", err)
	}
	if len(svcs) == 0 {
		return fmt.Errorf("the list contains no usable sites")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path(dir, l) + ".tmp"
	if err := os.WriteFile(tmp, resp.Body, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path(dir, l))
}

// Remove deletes a downloaded list.
func Remove(dir, id string) error {
	l, ok := Get(id)
	if !ok {
		return fmt.Errorf("unknown site list %q", id)
	}
	err := os.Remove(path(dir, l))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Load adds the enabled, downloaded lists in dir to base. Sites that base
// already has (by name or profile URL) are skipped, so built-in and custom
// services always win, and earlier lists win over later ones.
func Load(dir string, base *accounts.Registry, opts Options) (*accounts.Registry, []Status) {
	reg := base
	var st []Status
	for _, l := range Lists {
		s := Status{List: l, Enabled: opts.Enabled[l.ID]}
		fi, err := os.Stat(path(dir, l))
		if err == nil {
			s.Downloaded = true
			s.UpdatedAt = fi.ModTime().UTC().Format(time.RFC3339)
		}
		if s.Downloaded {
			b, err := os.ReadFile(path(dir, l))
			var svcs []*accounts.Service
			if err == nil {
				svcs, err = l.convert(b, opts)
			}
			if err != nil {
				s.Error = err.Error()
			} else {
				s.Sites = len(svcs)
				if s.Enabled {
					sub, err := compile(svcs)
					if err != nil {
						s.Error = err.Error()
					} else {
						before := reg.Len()
						reg = reg.AddMissing(sub)
						s.Used = reg.Len() - before
					}
				}
			}
		}
		st = append(st, s)
	}
	return reg, st
}

// compile turns converted services into a registry, dropping the few that
// do not compile and duplicates within one list.
func compile(svcs []*accounts.Service) (*accounts.Registry, error) {
	reg, _ := accounts.Compile(svcs)
	return reg, nil
}
