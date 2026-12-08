package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/seekr-osint/seekr/internal/scan/email"
	"github.com/seekr-osint/seekr/internal/store"
)

// External tools are other OSINT programs installed on the machine. seekr
// runs them as subprocesses (never through a shell), with validated input
// that cannot be mistaken for an option, a time limit, the case proxy in
// the environment, and parses their output into accounts, identifiers and
// links that can be saved to a person as suggestions.
//
// Binaries are looked up on PATH and in the directories of SEEKR_TOOL_PATH
// only; they cannot be configured from the web interface, so a web user
// cannot make seekr run arbitrary programs.

type extTool struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Homepage    string        `json:"homepage"`
	Install     string        `json:"install"`
	Inputs      []string      `json:"inputs"`
	Binaries    []string      `json:"-"`
	Timeout     time.Duration `json:"-"`
	// args builds the arguments; dir is a private temporary directory.
	args func(input, dir string) []string
	// parse reads the results from stdout and files in dir.
	parse func(stdout []byte, dir, input string) (extOutput, error)
}

type extLink struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type extOutput struct {
	importedResults
	links []extLink
	data  any
}

var extTools = []*extTool{
	{ID: "sherlock", Name: "Sherlock", Inputs: []string{"username"}, Binaries: []string{"sherlock"}, Timeout: 10 * time.Minute,
		Description: "Finds accounts by username on about 400 sites.", Homepage: "https://github.com/sherlock-project/sherlock", Install: "pipx install sherlock-project",
		args: func(in, dir string) []string {
			return []string{"--print-found", "--no-color", "--csv", "--folderoutput", dir, "--timeout", "15", in}
		},
		parse: func(out []byte, dir, in string) (extOutput, error) {
			b, err := os.ReadFile(filepath.Join(dir, in+".csv"))
			if err != nil {
				b = out
			}
			r, err := parseSherlock(b)
			return extOutput{importedResults: r}, err
		}},
	{ID: "maigret", Name: "Maigret", Inputs: []string{"username"}, Binaries: []string{"maigret"}, Timeout: 15 * time.Minute,
		Description: "Finds accounts by username on thousands of sites and extracts profile data.", Homepage: "https://github.com/soxoj/maigret", Install: "pipx install maigret",
		args: func(in, dir string) []string {
			return []string{in, "--json", "simple", "--folderoutput", dir, "--no-progressbar", "--no-color", "--timeout", "15"}
		},
		parse: func(out []byte, dir, in string) (extOutput, error) {
			b, err := os.ReadFile(filepath.Join(dir, "report_"+in+"_simple.json"))
			if err != nil {
				return extOutput{}, fmt.Errorf("Maigret wrote no report")
			}
			r, err := parseMaigret(b)
			return extOutput{importedResults: r}, err
		}},
	{ID: "holehe", Name: "holehe", Inputs: []string{"email"}, Binaries: []string{"holehe"}, Timeout: 4 * time.Minute,
		Description: "Checks which of about 120 sites an email address is registered on, through their sign-up and password-reset forms.", Homepage: "https://github.com/megadose/holehe", Install: "pipx install holehe",
		args: func(in, dir string) []string { return []string{"--only-used", "--no-color", "--no-clear", in} },
		parse: func(out []byte, dir, in string) (extOutput, error) {
			var o extOutput
			sites := []string{}
			for _, line := range strings.Split(string(out), "\n") {
				line = strings.TrimSpace(line)
				if !strings.HasPrefix(line, "[+]") {
					continue
				}
				site := strings.TrimSpace(strings.TrimPrefix(line, "[+]"))
				if site == "" || strings.Contains(site, " ") {
					continue
				}
				sites = append(sites, site)
				o.items = append(o.items, store.Item{Kind: "other", Value: "Registered on " + site, Label: "holehe: " + in})
				o.links = append(o.links, extLink{Title: site, URL: "https://" + site})
			}
			o.data = map[string]any{"registered_on": sites}
			return o, nil
		}},
	{ID: "ghunt", Name: "GHunt", Inputs: []string{"email"}, Binaries: []string{"ghunt"}, Timeout: 3 * time.Minute,
		Description: "Google account details of a Gmail address: name, profile picture, Maps reviews, calendar. Needs `ghunt login` first.", Homepage: "https://github.com/mxrch/GHunt", Install: "pipx install ghunt && ghunt login",
		args: func(in, dir string) []string {
			return []string{"email", in, "--json", filepath.Join(dir, "ghunt.json")}
		},
		parse: func(out []byte, dir, in string) (extOutput, error) {
			var o extOutput
			b, err := os.ReadFile(filepath.Join(dir, "ghunt.json"))
			if err != nil {
				return o, nil // no account or not logged in; the output says why
			}
			var v any
			if err := json.Unmarshal(b, &v); err != nil {
				return o, err
			}
			o.data = v
			o.links = linksIn(v, 40)
			for _, name := range valuesOf(v, "fullname", "name") {
				o.items = append(o.items, store.Item{Kind: "other", Value: "Google profile name: " + name, Label: "GHunt"})
				break
			}
			for _, id := range valuesOf(v, "gaiaID", "personId") {
				o.items = append(o.items, store.Item{Kind: "other", Value: "Google account ID " + id, Label: "GHunt"})
				break
			}
			return o, nil
		}},
	{ID: "phoneinfoga", Name: "PhoneInfoga", Inputs: []string{"phone"}, Binaries: []string{"phoneinfoga"}, Timeout: 3 * time.Minute,
		Description: "Phone number information from free scanners and search-engine footprints.", Homepage: "https://github.com/sundowndev/phoneinfoga", Install: "see the releases on GitHub",
		args: func(in, dir string) []string { return []string{"scan", "-n", in} },
		parse: func(out []byte, dir, in string) (extOutput, error) {
			return extOutput{links: linksInText(string(out), 80)}, nil
		}},
	{ID: "theharvester", Name: "theHarvester", Inputs: []string{"domain"}, Binaries: []string{"theHarvester", "theharvester"}, Timeout: 10 * time.Minute,
		Description: "Emails, hosts and IP addresses of a domain from public sources (certificate logs, search engines, passive DNS).", Homepage: "https://github.com/laramies/theHarvester", Install: "see the project's README",
		args: func(in, dir string) []string {
			return []string{"-d", in, "-b", "crtsh,duckduckgo,hackertarget,rapiddns,otx,urlscan,certspotter", "-f", filepath.Join(dir, "harvest")}
		},
		parse: func(out []byte, dir, in string) (extOutput, error) {
			var o extOutput
			b, err := os.ReadFile(filepath.Join(dir, "harvest.json"))
			if err != nil {
				return o, fmt.Errorf("theHarvester wrote no report")
			}
			var r struct {
				Emails []string `json:"emails"`
				Hosts  []string `json:"hosts"`
				IPs    []string `json:"ips"`
			}
			if err := json.Unmarshal(b, &r); err != nil {
				return o, err
			}
			for _, e := range r.Emails {
				o.items = append(o.items, store.Item{Kind: "email", Value: e, Label: "theHarvester: " + in})
			}
			for _, h := range r.Hosts {
				host := strings.SplitN(h, ":", 2)[0]
				o.items = append(o.items, store.Item{Kind: "domain", Value: host, Label: "theHarvester: " + in})
			}
			for _, ip := range r.IPs {
				o.items = append(o.items, store.Item{Kind: "ip", Value: ip, Label: "theHarvester: " + in})
			}
			o.data = r
			return o, nil
		}},
	{ID: "subfinder", Name: "subfinder", Inputs: []string{"domain"}, Binaries: []string{"subfinder"}, Timeout: 5 * time.Minute,
		Description: "Fast passive subdomain discovery from dozens of sources.", Homepage: "https://github.com/projectdiscovery/subfinder", Install: "go install github.com/projectdiscovery/subfinder/v2/cmd/subfinder@latest",
		args: func(in, dir string) []string { return []string{"-d", in, "-silent", "-oJ"} },
		parse: func(out []byte, dir, in string) (extOutput, error) {
			var o extOutput
			seen := map[string]bool{}
			for _, line := range bytes.Split(out, []byte("\n")) {
				var r struct {
					Host   string `json:"host"`
					Source string `json:"source"`
				}
				if json.Unmarshal(line, &r) != nil || r.Host == "" || seen[r.Host] {
					continue
				}
				seen[r.Host] = true
				o.items = append(o.items, store.Item{Kind: "domain", Value: r.Host, Label: "subdomain of " + in + " (" + r.Source + ")"})
			}
			return o, nil
		}},
	{ID: "amass", Name: "Amass", Inputs: []string{"domain"}, Binaries: []string{"amass"}, Timeout: 20 * time.Minute,
		Description: "Thorough passive subdomain enumeration. Slow.", Homepage: "https://github.com/owasp-amass/amass", Install: "go install github.com/owasp-amass/amass/v4/...@master",
		args: func(in, dir string) []string { return []string{"enum", "-passive", "-d", in, "-timeout", "15"} },
		parse: func(out []byte, dir, in string) (extOutput, error) {
			var o extOutput
			re := regexp.MustCompile(`(?i)\b(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+` + regexp.QuoteMeta(in) + `\b`)
			seen := map[string]bool{}
			for _, h := range re.FindAllString(string(out), -1) {
				h = strings.ToLower(h)
				if !seen[h] {
					seen[h] = true
					o.items = append(o.items, store.Item{Kind: "domain", Value: h, Label: "subdomain of " + in + " (Amass)"})
				}
			}
			return o, nil
		}},
	{ID: "exiftool", Name: "ExifTool", Inputs: []string{"file"}, Binaries: []string{"exiftool"}, Timeout: time.Minute,
		Description: "Metadata of almost any file: photos, videos, PDFs, Office documents. Authors, software, devices, dates and GPS positions.", Homepage: "https://exiftool.org", Install: "apt install libimage-exiftool-perl / brew install exiftool",
		args: func(in, dir string) []string { return []string{"-j", "-G", "-n", "--", in} },
		parse: func(out []byte, dir, in string) (extOutput, error) {
			var o extOutput
			var list []map[string]any
			if err := json.Unmarshal(out, &list); err != nil || len(list) == 0 {
				return o, fmt.Errorf("unexpected ExifTool output")
			}
			m := list[0]
			delete(m, "SourceFile")
			for k := range m {
				if strings.HasPrefix(k, "System:") || strings.HasPrefix(k, "ExifTool:") {
					delete(m, k)
				}
			}
			o.data = m
			lat, lok := m["Composite:GPSLatitude"].(float64)
			lon, gok := m["Composite:GPSLongitude"].(float64)
			if lok && gok {
				o.items = append(o.items, store.Item{Kind: "location", Value: fmt.Sprintf("%.6f, %.6f", lat, lon), Label: "GPS position in file"})
				o.links = append(o.links, extLink{Title: "Open position on OpenStreetMap", URL: fmt.Sprintf("https://www.openstreetmap.org/?mlat=%f&mlon=%f#map=17/%f/%f", lat, lon, lat, lon)})
			}
			for _, k := range []string{"EXIF:Artist", "PDF:Author", "XMP:Creator", "FlashPix:Author", "XML:LastModifiedBy", "EXIF:OwnerName"} {
				if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
					o.items = append(o.items, store.Item{Kind: "other", Value: "File author: " + strings.TrimSpace(v), Label: k})
				}
			}
			return o, nil
		}},
	{ID: "spiderfoot", Name: "SpiderFoot", Inputs: []string{"email", "username", "domain", "ip", "phone"}, Binaries: []string{"spiderfoot", "sf.py"}, Timeout: 30 * time.Minute,
		Description: "Automated reconnaissance with 200+ modules (passive modules only). Slow.", Homepage: "https://github.com/smicallef/spiderfoot", Install: "see the project's README",
		args: func(in, dir string) []string { return []string{"-s", in, "-u", "passive", "-o", "csv", "-q"} },
		parse: func(out []byte, dir, in string) (extOutput, error) {
			r, err := parseSpiderFoot(out)
			return extOutput{importedResults: r}, err
		}},
}

func extToolByID(id string) *extTool {
	for _, t := range extTools {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// toolSearchDirs are searched before PATH: SEEKR_TOOL_PATH, then the
// usual install locations of pipx and go install, which are often missing
// from the PATH of a service.
func toolSearchDirs() []string {
	var dirs []string
	if v := os.Getenv("SEEKR_TOOL_PATH"); v != "" {
		dirs = append(dirs, filepath.SplitList(v)...)
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"), filepath.Join(home, "go", "bin"))
	}
	return dirs
}

// findTool returns the path of an installed tool, or "".
func findTool(t *extTool) string {
	for _, b := range t.Binaries {
		for _, d := range toolSearchDirs() {
			p := filepath.Join(d, b)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
				return p
			}
		}
		if p, err := exec.LookPath(b); err == nil {
			return p
		}
	}
	return ""
}

var (
	usernameInputRe = regexp.MustCompile(`^[\p{L}\p{N}._-]{1,64}$`)
	domainInputRe   = regexp.MustCompile(`^(?i)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	phoneInputRe    = regexp.MustCompile(`^\+?[0-9][0-9 ()./-]{4,24}$`)
	ipInputRe       = regexp.MustCompile(`^[0-9a-fA-F.:]{2,45}$`)
)

// validateExtInput checks an input for a tool and returns its kind. Inputs
// never start with "-", so they cannot be read as an option.
func validateExtInput(t *extTool, in string) (string, error) {
	in = strings.TrimSpace(in)
	if in == "" || strings.HasPrefix(in, "-") {
		return "", fmt.Errorf("invalid input")
	}
	for _, kind := range t.Inputs {
		switch kind {
		case "email":
			if _, _, ok := email.Parse(in); ok {
				return kind, nil
			}
		case "username":
			if usernameInputRe.MatchString(in) {
				return kind, nil
			}
		case "domain":
			if domainInputRe.MatchString(in) {
				return kind, nil
			}
		case "phone":
			if phoneInputRe.MatchString(in) {
				return kind, nil
			}
		case "ip":
			if ipInputRe.MatchString(in) && strings.ContainsAny(in, ".:") {
				return kind, nil
			}
		}
	}
	return "", fmt.Errorf("%s expects %s", t.Name, strings.Join(t.Inputs, ", "))
}

// --- runs ---------------------------------------------------------------------------

type extRun struct {
	ID         string          `json:"id"`
	Tool       string          `json:"tool"`
	ToolName   string          `json:"tool_name"`
	Input      string          `json:"input"`
	PersonID   string          `json:"person_id,omitempty"`
	Status     string          `json:"status"` // running, done, failed, canceled
	StartedAt  string          `json:"started_at"`
	FinishedAt string          `json:"finished_at,omitempty"`
	ExitCode   int             `json:"exit_code"`
	Error      string          `json:"error,omitempty"`
	Output     string          `json:"output,omitempty"`
	Accounts   []store.Account `json:"accounts"`
	Items      []store.Item    `json:"items"`
	Links      []extLink       `json:"links"`
	Data       any             `json:"data,omitempty"`
	Actor      string          `json:"actor"`
	Saved      bool            `json:"saved"`

	cancel context.CancelFunc
	done   chan struct{}
}

type extRuns struct {
	mu   sync.Mutex
	runs []*extRun // newest last
}

const maxExtRuns = 50
const maxExtOutput = 256 << 10

func (s *Server) extRunList() *extRuns {
	s.monitorMu.Lock()
	defer s.monitorMu.Unlock()
	if s.ext == nil {
		s.ext = &extRuns{}
	}
	return s.ext
}

// snapshot copies a run for JSON output without data races.
func (rs *extRuns) snapshot(r *extRun, full bool) extRun {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	c := *r
	if !full {
		c.Output, c.Data = "", nil
	}
	return c
}

func (rs *extRuns) get(id string) *extRun {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	for _, r := range rs.runs {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func (s *Server) handleListExternalTools(w http.ResponseWriter, r *http.Request) {
	type tool struct {
		*extTool
		Available bool   `json:"available"`
		Path      string `json:"path,omitempty"`
	}
	out := []tool{}
	for _, t := range extTools {
		p := findTool(t)
		out = append(out, tool{extTool: t, Available: p != "", Path: p})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleRunExternal starts a tool. JSON body: {input, person_id} or
// {media_id} for file tools; or a multipart upload with "file".
func (s *Server) handleRunExternal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t := extToolByID(chi.URLParam(r, "tool"))
	if t == nil {
		writeError(w, http.StatusNotFound, "unknown tool")
		return
	}
	bin := findTool(t)
	if bin == "" {
		writeError(w, http.StatusPreconditionFailed, t.Name+" is not installed on the machine running seekr ("+t.Install+")")
		return
	}
	var body struct {
		Input    string `json:"input"`
		PersonID string `json:"person_id"`
		MediaID  string `json:"media_id"`
	}
	var fileData []byte
	var fileName string
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, 101<<20)
		f, hdr, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "file is required (max 100 MB)")
			return
		}
		defer f.Close()
		if fileData, err = io.ReadAll(f); err != nil {
			writeError(w, http.StatusBadRequest, "upload failed")
			return
		}
		fileName = hdr.Filename
		body.PersonID = r.FormValue("person_id")
	} else if !readJSON(w, r, &body) {
		return
	}
	if body.PersonID != "" {
		if _, err := s.Store.GetPerson(ctx, body.PersonID); err != nil {
			s.writeStoreError(w, err)
			return
		}
		if acc := actorFrom(ctx).Access; acc != nil && !acc.CanSeePerson(body.PersonID) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
	}
	isFile := t.Inputs[0] == "file"
	if isFile && body.MediaID != "" {
		if !s.requireOwnerAccess(w, r, "media", body.MediaID) {
			return
		}
		m, data, err := s.Store.GetMedia(ctx, body.MediaID)
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		fileData, fileName = data, m.Caption
		if body.PersonID == "" {
			body.PersonID = m.PersonID
		}
	}
	if isFile && fileData == nil {
		writeError(w, http.StatusBadRequest, "upload a file or pass media_id")
		return
	}
	if !isFile {
		if _, err := validateExtInput(t, body.Input); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		body.Input = strings.TrimSpace(body.Input)
	}
	dir, err := os.MkdirTemp("", "seekr-tool-")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	input := body.Input
	if isFile {
		// The file gets a fixed name, so nothing in a user-supplied name
		// reaches the command line.
		ext := strings.ToLower(filepath.Ext(fileName))
		if !regexp.MustCompile(`^\.[a-z0-9]{1,8}$`).MatchString(ext) {
			ext = ""
		}
		input = filepath.Join(dir, "input"+ext)
		if err := os.WriteFile(input, fileData, 0o600); err != nil {
			os.RemoveAll(dir)
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	shown := body.Input
	if isFile {
		shown = firstNonEmpty(fileName, "uploaded file")
	}
	run := &extRun{
		ID: newRunID(), Tool: t.ID, ToolName: t.Name, Input: shown, PersonID: body.PersonID, Status: "running",
		StartedAt: time.Now().UTC().Format(time.RFC3339), Actor: actorFrom(ctx).Name,
		Accounts: []store.Account{}, Items: []store.Item{}, Links: []extLink{}, done: make(chan struct{}),
	}
	runCtx, cancel := context.WithTimeout(context.Background(), t.Timeout)
	run.cancel = cancel
	rs := s.extRunList()
	rs.mu.Lock()
	rs.runs = append(rs.runs, run)
	if len(rs.runs) > maxExtRuns {
		// Drop the oldest finished run.
		for i, x := range rs.runs {
			if x.Status != "running" {
				rs.runs = append(rs.runs[:i], rs.runs[i+1:]...)
				break
			}
		}
	}
	rs.mu.Unlock()
	proxy := s.Config.Scan.Proxy
	if body.PersonID != "" {
		if p := s.Store.PersonProxy(ctx, body.PersonID); p != "" {
			proxy = p
		}
	}
	go s.executeExternal(runCtx, cancel, rs, run, t, bin, input, dir, proxy)
	writeJSON(w, http.StatusAccepted, rs.snapshot(run, true))
}

func newRunID() string {
	return strings.ReplaceAll(time.Now().UTC().Format("20060102T150405.000000000"), ".", "")
}

func (s *Server) executeExternal(ctx context.Context, cancel context.CancelFunc, rs *extRuns, run *extRun, t *extTool, bin, input, dir, proxy string) {
	defer close(run.done)
	defer cancel()
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, bin, t.args(input, dir)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "TERM=dumb", "PYTHONIOENCODING=utf-8", "HOME="+homeOr(dir))
	if proxy != "" {
		cmd.Env = append(cmd.Env, "HTTP_PROXY="+proxy, "HTTPS_PROXY="+proxy, "ALL_PROXY="+proxy,
			"http_proxy="+proxy, "https_proxy="+proxy, "all_proxy="+proxy)
	}
	var stdout, stderr limitedBuffer
	stdout.max, stderr.max = 16<<20, maxExtOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	out, parseErr := t.parse(stdout.Bytes(), dir, input)

	rs.mu.Lock()
	defer rs.mu.Unlock()
	run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	text := stdout.String()
	if len(text) > maxExtOutput {
		text = text[:maxExtOutput] + "\n… (output truncated)"
	}
	if e := strings.TrimSpace(stderr.String()); e != "" {
		text += "\n--- stderr ---\n" + e
	}
	run.Output = stripANSI(text)
	var exitErr *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		run.Status, run.Error = "canceled", "canceled"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		run.Status, run.Error = "failed", fmt.Sprintf("time limit of %s reached", t.Timeout)
	case errors.As(err, &exitErr):
		run.ExitCode = exitErr.ExitCode()
		run.Status = "done"
	case err != nil:
		run.Status, run.Error = "failed", err.Error()
	default:
		run.Status = "done"
	}
	if parseErr != nil && run.Error == "" && len(out.accounts)+len(out.items) == 0 {
		run.Error = parseErr.Error()
		if run.ExitCode != 0 || run.Status == "done" && run.Output == "" {
			run.Status = "failed"
		}
	}
	if out.accounts != nil {
		run.Accounts = out.accounts
	}
	if out.items != nil {
		run.Items = out.items
	}
	if out.links != nil {
		run.Links = out.links
	}
	run.Data = out.data
	if run.Status == "done" && run.PersonID != "" {
		s.Store.AddCaseEventForPerson(context.Background(), run.PersonID, fmt.Sprintf("%s run on %s: %d accounts, %d identifiers found", t.Name, run.Input, len(run.Accounts), len(run.Items)))
	}
}

// homeOr keeps the user's home (tools keep logins and caches there) and
// falls back to the run directory.
func homeOr(dir string) string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return dir
}

func (s *Server) handleListExternalRuns(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r.Context())
	person := r.URL.Query().Get("person_id")
	rs := s.extRunList()
	rs.mu.Lock()
	list := append([]*extRun(nil), rs.runs...)
	rs.mu.Unlock()
	out := []extRun{}
	for i := len(list) - 1; i >= 0; i-- {
		x := list[i]
		if !a.Admin && x.Actor != a.Name {
			continue
		}
		if person != "" && x.PersonID != person {
			continue
		}
		out = append(out, rs.snapshot(x, false))
	}
	writeJSON(w, http.StatusOK, out)
}

// runForRequest finds a run the actor may see.
func (s *Server) runForRequest(w http.ResponseWriter, r *http.Request) (*extRuns, *extRun) {
	rs := s.extRunList()
	run := rs.get(chi.URLParam(r, "id"))
	a := actorFrom(r.Context())
	if run == nil || (!a.Admin && run.Actor != a.Name) {
		writeError(w, http.StatusNotFound, "run not found")
		return nil, nil
	}
	return rs, run
}

func (s *Server) handleGetExternalRun(w http.ResponseWriter, r *http.Request) {
	rs, run := s.runForRequest(w, r)
	if run == nil {
		return
	}
	writeJSON(w, http.StatusOK, rs.snapshot(run, true))
}

func (s *Server) handleCancelExternalRun(w http.ResponseWriter, r *http.Request) {
	rs, run := s.runForRequest(w, r)
	if run == nil {
		return
	}
	run.cancel()
	<-run.done
	writeJSON(w, http.StatusOK, rs.snapshot(run, true))
}

// handleSaveExternalRun saves selected (or all) findings of a run to a
// person: accounts wait for review, identifiers are suggestions.
func (s *Server) handleSaveExternalRun(w http.ResponseWriter, r *http.Request) {
	rs, run := s.runForRequest(w, r)
	if run == nil {
		return
	}
	var body struct {
		PersonID string `json:"person_id"`
		Accounts []int  `json:"accounts"`
		Items    []int  `json:"items"`
		All      bool   `json:"all"`
		// ProposedBy is set by the MCP server ("ai:<client>").
		ProposedBy string `json:"proposed_by"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.PersonID == "" {
		body.PersonID = run.PersonID
	}
	if body.PersonID == "" {
		writeError(w, http.StatusBadRequest, "person_id is required")
		return
	}
	if _, err := s.Store.GetPerson(r.Context(), body.PersonID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if acc := actorFrom(r.Context()).Access; acc != nil && !acc.CanSeePerson(body.PersonID) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	snap := rs.snapshot(run, false)
	if snap.Status == "running" {
		writeError(w, http.StatusConflict, "the run has not finished")
		return
	}
	var res importedResults
	pick := func(n int, idx []int) []int {
		if body.All {
			out := make([]int, n)
			for i := range out {
				out[i] = i
			}
			return out
		}
		sort.Ints(idx)
		return idx
	}
	for _, i := range pick(len(snap.Accounts), body.Accounts) {
		if i >= 0 && i < len(snap.Accounts) {
			res.accounts = append(res.accounts, snap.Accounts[i])
		}
	}
	for _, i := range pick(len(snap.Items), body.Items) {
		if i >= 0 && i < len(snap.Items) {
			res.items = append(res.items, snap.Items[i])
		}
	}
	from, source := run.Tool, run.ToolName
	if actorFrom(r.Context()).Via == "mcp" {
		by := body.ProposedBy
		if !strings.HasPrefix(by, "ai:") {
			by = "ai:unknown"
		}
		from, source = run.Tool+" via "+by, by+" via "+run.ToolName
	}
	nAcc, nItems := s.storeImported(r.Context(), body.PersonID, res, from, source)
	rs.mu.Lock()
	run.Saved = true
	rs.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]int{"accounts": nAcc, "items": nItems})
}

// waitExternal waits up to d for a run to finish (used by MCP).
func (s *Server) waitExternal(ctx context.Context, id string, d time.Duration) (extRun, bool) {
	rs := s.extRunList()
	run := rs.get(id)
	if run == nil {
		return extRun{}, false
	}
	select {
	case <-run.done:
	case <-time.After(d):
	case <-ctx.Done():
	}
	return rs.snapshot(run, true), true
}

// --- helpers ------------------------------------------------------------------------

type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

var urlInTextRe = regexp.MustCompile(`https?://[^\s"'<>\]\)]+`)

func linksInText(s string, max int) []extLink {
	out := []extLink{}
	seen := map[string]bool{}
	for _, u := range urlInTextRe.FindAllString(stripANSI(s), -1) {
		u = strings.TrimRight(u, ".,;")
		if seen[u] {
			continue
		}
		seen[u] = true
		title := u
		if p, err := url.Parse(u); err == nil {
			title = p.Host
		}
		out = append(out, extLink{Title: title, URL: u})
		if len(out) >= max {
			break
		}
	}
	return out
}

// linksIn collects URLs from any JSON value.
func linksIn(v any, max int) []extLink {
	var b strings.Builder
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for _, y := range x {
				walk(y)
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		case string:
			if strings.HasPrefix(x, "http") {
				b.WriteString(x + "\n")
			}
		}
	}
	walk(v)
	return linksInText(b.String(), max)
}

// valuesOf returns string values of the given keys anywhere in a JSON value.
func valuesOf(v any, keys ...string) []string {
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			names := make([]string, 0, len(x))
			for k := range x {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				if s, ok := x[k].(string); ok && want[k] && strings.TrimSpace(s) != "" {
					out = append(out, s)
				} else {
					walk(x[k])
				}
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		}
	}
	walk(v)
	return out
}
