package server

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/seekr-osint/seekr/internal/store"
)

// CSV import: people from a spreadsheet export. The first row holds the column
// names. The investigator maps each column to a person field, to tags, or to
// an identifier kind, and runs a dry run before importing.

const (
	maxCSVBytes = 10 << 20
	maxCSVRows  = 20000
	csvPreview  = 8
)

// csvProfileFields are the person fields a column can fill.
var csvProfileFields = map[string]bool{
	"name": true, "aliases": true, "gender": true, "birthday": true, "nationality": true,
	"civil_status": true, "summary": true, "tags": true,
}

// csvItemTargets are the identifier kinds a column can fill ("item:<kind>").
func csvItemTarget(target string) (string, bool) {
	kind, ok := strings.CutPrefix(target, "item:")
	if !ok || !store.ValidItemKind(kind) {
		return "", false
	}
	return kind, true
}

// csvSuggest guesses a target from a column name.
func csvSuggest(header string) string {
	h := strings.ToLower(strings.TrimSpace(header))
	h = strings.NewReplacer(" ", "_", "-", "_").Replace(h)
	switch {
	case h == "name" || h == "full_name" || h == "fullname" || h == "person" || h == "naam":
		return "name"
	case strings.Contains(h, "birth") || h == "dob" || h == "geboren":
		return "birthday"
	case strings.Contains(h, "nationality") || h == "country":
		return "nationality"
	case h == "gender" || h == "sex":
		return "gender"
	case strings.Contains(h, "email") || strings.Contains(h, "e_mail"):
		return "item:email"
	case strings.Contains(h, "phone") || strings.Contains(h, "mobile") || h == "tel" || strings.Contains(h, "telefon"):
		return "item:phone"
	case strings.Contains(h, "username") || h == "user" || h == "handle" || h == "nickname":
		return "item:username"
	case h == "website" || h == "url" || h == "homepage":
		return "item:website"
	case strings.Contains(h, "domain"):
		return "item:domain"
	case h == "ip" || h == "ip_address":
		return "item:ip"
	case strings.Contains(h, "address") || strings.Contains(h, "adres"):
		return "item:address"
	case h == "tags" || h == "tag" || h == "labels":
		return "tags"
	case h == "aliases" || h == "alias" || h == "also_known_as" || h == "alternative_names":
		return "aliases"
	case h == "notes" || h == "summary" || h == "description":
		return "summary"
	}
	return ""
}

// parseImportCSV parses an uploaded CSV file, detecting a semicolon or tab separator.
func parseImportCSV(data []byte) ([][]string, error) {
	sep := ','
	first, _, _ := bytes.Cut(data, []byte("\n"))
	if c := bytes.Count(first, []byte(";")); c > bytes.Count(first, []byte(",")) && c >= bytes.Count(first, []byte("\t")) {
		sep = ';'
	} else if bytes.Count(first, []byte("\t")) > bytes.Count(first, []byte(",")) {
		sep = '\t'
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	r.Comma = sep
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	var rows [][]string
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("could not read the CSV: %w", err)
		}
		if len(rows) > maxCSVRows {
			return nil, fmt.Errorf("the file has more than %d rows", maxCSVRows)
		}
		rows = append(rows, rec)
	}
	// Drop blank lines.
	out := rows[:0]
	for _, rec := range rows {
		if strings.TrimSpace(strings.Join(rec, "")) != "" {
			out = append(out, rec)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the file is empty")
	}
	return out, nil
}

// readCSVUpload reads the "file" part of a multipart request.
func readCSVUpload(w http.ResponseWriter, r *http.Request) ([][]string, string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxCSVBytes+1<<20)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "the file is too large (max 10 MB)")
		return nil, "", false
	}
	f, h, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "file is required")
		return nil, "", false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCSVBytes+1))
	if err != nil || len(data) > maxCSVBytes {
		writeError(w, http.StatusBadRequest, "the file is too large (max 10 MB)")
		return nil, "", false
	}
	rows, err := parseImportCSV(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, "", false
	}
	return rows, safeFileName(h.Filename), true
}

// handleCSVPreview returns the columns, the first rows and a suggested mapping.
func (s *Server) handleCSVPreview(w http.ResponseWriter, r *http.Request) {
	rows, _, ok := readCSVUpload(w, r)
	if !ok {
		return
	}
	headers := rows[0]
	preview := rows[1:]
	if len(preview) > csvPreview {
		preview = preview[:csvPreview]
	}
	suggested := map[string]string{}
	hasName := false
	for i, h := range headers {
		if t := csvSuggest(h); t != "" {
			suggested[strconv.Itoa(i)] = t
			hasName = hasName || t == "name"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"headers":        headers,
		"rows":           preview,
		"total_rows":     len(rows) - 1,
		"suggested":      suggested,
		"has_name":       hasName,
		"item_kinds":     store.ItemKinds,
		"profile_fields": []string{"name", "aliases", "gender", "birthday", "nationality", "civil_status", "summary", "tags"},
	})
}

type csvResult struct {
	DryRun  bool             `json:"dry_run"`
	Created int              `json:"created"`
	Merged  int              `json:"merged"`
	Skipped int              `json:"skipped"`
	Items   int              `json:"items"`
	Errors  []map[string]any `json:"errors"`
}

// handleCSVImport imports the rows of a CSV file with the given column mapping.
// Form fields: mapping (JSON object: column index → target), duplicates
// (skip or merge: what to do with a name that already exists), dry_run.
func (s *Server) handleCSVImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, filename, ok := readCSVUpload(w, r)
	if !ok {
		return
	}
	var mapping map[string]string
	if err := json.Unmarshal([]byte(r.FormValue("mapping")), &mapping); err != nil {
		writeError(w, http.StatusBadRequest, "mapping must be a JSON object of column → field")
		return
	}
	nameCol := -1
	for col, target := range mapping {
		i, err := strconv.Atoi(col)
		if err != nil || i < 0 || i >= len(rows[0]) {
			writeError(w, http.StatusBadRequest, "mapping refers to a column that does not exist: "+col)
			return
		}
		if target == "name" {
			nameCol = i
		} else if _, isItem := csvItemTarget(target); !isItem && !csvProfileFields[target] {
			writeError(w, http.StatusBadRequest, "unknown field in mapping: "+target)
			return
		}
	}
	if nameCol < 0 {
		writeError(w, http.StatusBadRequest, "map one column to name")
		return
	}
	merge := r.FormValue("duplicates") == "merge"
	res := csvResult{DryRun: r.FormValue("dry_run") == "true", Errors: []map[string]any{}}
	source := "csv: " + filename
	cols := make([]int, 0, len(mapping))
	for c := range mapping {
		i, _ := strconv.Atoi(c)
		cols = append(cols, i)
	}
	sort.Ints(cols)

	for n, row := range rows[1:] {
		line := n + 2 // the header is line 1
		cell := func(i int) string {
			if i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		name := cell(nameCol)
		if name == "" {
			res.Errors = append(res.Errors, map[string]any{"line": line, "message": "no name"})
			continue
		}
		if len([]rune(name)) > 200 {
			res.Errors = append(res.Errors, map[string]any{"line": line, "message": "name is too long"})
			continue
		}
		existing, err := s.findPersonByName(ctx, name)
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		if existing != "" && !merge {
			res.Skipped++
			continue
		}

		p := store.Person{Name: name, Kind: store.KindTarget}
		var items []store.Item
		for _, c := range cols {
			target := mapping[strconv.Itoa(c)]
			v := cell(c)
			if v == "" || target == "name" {
				continue
			}
			if kind, isItem := csvItemTarget(target); isItem {
				it := store.Item{Kind: kind, Value: v, Source: source, Status: store.ItemConfirmed}
				if msg := s.normalizeItem(ctx, &it); msg != "" {
					res.Errors = append(res.Errors, map[string]any{"line": line, "message": msg + ": " + v})
					continue
				}
				items = append(items, it)
				continue
			}
			switch target {
			case "aliases":
				p.Aliases = append(p.Aliases, splitList(v)...)
			case "tags":
				p.Tags = append(p.Tags, splitList(v)...)
			case "gender":
				p.Gender = v
			case "birthday":
				p.Birthday = v
			case "nationality":
				p.Nationality = v
			case "civil_status":
				p.CivilStatus = v
			case "summary":
				p.Summary = v
			}
		}

		if res.DryRun {
			if existing != "" {
				res.Merged++
			} else {
				res.Created++
			}
			res.Items += len(items)
			continue
		}
		if existing != "" {
			for _, it := range items {
				it.PersonID = existing
				if err := s.Store.CreateItem(ctx, &it); err != nil {
					s.writeStoreError(w, err)
					return
				}
				res.Items++
			}
			res.Merged++
			continue
		}
		if msg := validatePerson(&p); msg != "" {
			res.Errors = append(res.Errors, map[string]any{"line": line, "message": msg})
			continue
		}
		if err := s.Store.CreatePerson(ctx, &p); err != nil {
			s.writeStoreError(w, err)
			return
		}
		for _, it := range items {
			it.PersonID = p.ID
			if err := s.Store.CreateItem(ctx, &it); err != nil {
				s.writeStoreError(w, err)
				return
			}
			res.Items++
		}
		res.Created++
	}
	writeJSON(w, http.StatusOK, res)
}

// findPersonByName returns the id of a person with exactly this name (case
// insensitive) whom the current user can see, or "".
func (s *Server) findPersonByName(ctx context.Context, name string) (string, error) {
	list, err := s.Store.ListPeople(ctx, store.PeopleFilter{Query: name})
	if err != nil {
		return "", err
	}
	acc := actorFrom(ctx).Access
	for _, p := range list {
		if acc.CanSeePerson(p.ID) && strings.EqualFold(strings.TrimSpace(p.Name), name) {
			return p.ID, nil
		}
	}
	return "", nil
}

// splitList splits a cell with several values: ";", "|" or ",".
func splitList(v string) []string {
	f := strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == '|' || r == ',' })
	out := []string{}
	for _, x := range f {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}
