// Command seekr runs the seekr OSINT toolkit.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"

	"github.com/seekr-osint/seekr/internal/backup"
	"github.com/seekr-osint/seekr/internal/config"
	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
	"github.com/seekr-osint/seekr/internal/scan/sitelists"
	"github.com/seekr-osint/seekr/internal/server"
	"github.com/seekr-osint/seekr/internal/store"
	"github.com/seekr-osint/seekr/web"
)

// version is set at build time with -ldflags "-X main.version=1.2.3".
var version = "dev"

const usage = `seekr - OSINT toolkit with a web interface

Usage:
  seekr [serve] [flags]        start the web interface (default)
  seekr scan <username>        check which services a username exists on
  seekr export [file]          export the database as JSON (stdout by default)
  seekr import <file>          import a seekr export or a legacy seekr database export
  seekr user add <name>        create a login user (for [auth] enabled = true)
  seekr user passwd <name>     set a new password (forgotten password)
  seekr user list              list login users
  seekr token create <name>    create an API token (for scripts and MCP over HTTP)
  seekr mcp [flags]            run the MCP server for AI clients over stdio
  seekr sitelists [update [id]] download Sherlock, Maigret and WhatsMyName site lists
  seekr backup <file>          write an encrypted backup of the database
  seekr restore <file>         restore an encrypted backup (seekr must not be running)
  seekr config init            write the default config file
  seekr config path            print config and data locations
  seekr version                print the version

Run "seekr serve -h" for server flags.
`

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "scan":
		err = scan(args)
	case "export":
		err = export(args)
	case "import":
		err = importCmd(args)
	case "user":
		err = userCmd(args)
	case "token":
		err = tokenCmd(args)
	case "mcp":
		err = mcpCmd(args)
	case "sitelists":
		err = cmdSiteLists(args)
	case "backup":
		err = backupCmd(args)
	case "restore":
		err = restoreCmd(args)
	case "config":
		err = configCmd(args)
	case "version", "--version":
		fmt.Println(version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// parseArgs parses flags that may stand before or after the positional
// arguments, which it returns. The flag package alone stops at the first
// positional argument and would leave later flags unread. Everything after
// "--" is positional.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if used := len(args) - len(rest); used > 0 && args[used-1] == "--" {
			return append(pos, rest...), nil
		}
		if len(rest) == 0 {
			return pos, nil
		}
		pos, args = append(pos, rest[0]), rest[1:]
	}
}

func loadConfig() (config.Config, error) {
	cfg, err := config.Load()
	if err != nil {
		return cfg, fmt.Errorf("load config: %w", err)
	}
	return cfg, nil
}

func openStore(cfg config.Config, dataDir string) (*store.Store, string, error) {
	if dataDir == "" {
		d, err := cfg.ResolvedDataDir()
		if err != nil {
			return nil, "", err
		}
		dataDir = d
	}
	path := filepath.Join(dataDir, "seekr.db")
	st, err := store.Open(path)
	return st, path, err
}

func serve(args []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	listen := fs.String("listen", cfg.Server.Listen, "address to listen on")
	dataDir := fs.String("data", cfg.General.DataDir, "directory of the database (default: OS data directory)")
	browser := fs.Bool("browser", cfg.General.Browser, "open the web interface in the default browser")
	debug := fs.Bool("debug", false, "verbose logging")
	fs.Parse(args)
	cfg.Server.Listen = *listen

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	st, dbPath, err := openStore(cfg, *dataDir)
	if err != nil {
		return err
	}
	defer st.Close()

	srv, err := server.New(st, cfg, version, web.FS())
	if err != nil {
		return err
	}
	defer srv.Finish(10 * time.Second)
	srv.VideosDir = filepath.Join(filepath.Dir(dbPath), "videos")
	ln, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w (is seekr already running? use --listen to pick another port)", cfg.Server.Listen, err)
	}
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "localhost"
	}
	url := fmt.Sprintf("http://%s/", net.JoinHostPort(host, port))

	fmt.Printf("seekr %s\n  web interface: %s\n  database:      %s\n", version, url, dbPath)
	if h, _, _ := net.SplitHostPort(cfg.Server.Listen); !isLoopback(h) && !cfg.Auth.Enabled {
		fmt.Println("\n  WARNING: seekr is reachable from the network without authentication.\n  Set [auth] enabled = true in the config file or listen on 127.0.0.1.")
	}
	if web.FS() == nil {
		fmt.Println("\n  note: the web interface was not built into this binary (cd web && npm ci && npm run build)")
	}

	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		httpSrv.Shutdown(shutdown)
	}()
	srv.StartMonitors(ctx)
	srv.StartBackups(ctx)
	if *browser && web.FS() != nil {
		go openBrowser(url)
	}
	if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func isLoopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		slog.Debug("could not open browser", "err", err)
	}
}

func scan(args []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "print results as JSON")
	all := fs.Bool("all", false, "also list services where the username was not found")
	only := fs.String("services", "", "comma-separated list of services to check")
	lists := fs.String("lists", "", "also check sites of these downloaded site lists: whatsmyname,sherlock,maigret (see seekr sitelists)")
	nsfw := fs.Bool("nsfw", false, "include adult sites from site lists")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: seekr scan [-json] [-all] [-services a,b] [-lists sherlock,maigret] <username>")
		fs.PrintDefaults()
	}
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		fs.Usage()
		os.Exit(2)
	}
	username := pos[0]
	hc, err := httpx.New(httpx.Options{Timeout: time.Duration(cfg.Scan.TimeoutSeconds) * time.Second, Proxy: cfg.Scan.Proxy, UserAgent: cfg.Scan.UserAgent})
	if err != nil {
		return err
	}
	reg, err := accounts.Builtin()
	if err != nil {
		return err
	}
	if dir, err := config.Dir(); err == nil {
		if b, err := os.ReadFile(filepath.Join(dir, "services.json")); err == nil {
			custom, err := accounts.Parse(b, true)
			if err != nil {
				return fmt.Errorf("custom services: %w", err)
			}
			reg = reg.Merge(custom)
		}
		if *lists != "" {
			opts := sitelists.Options{Enabled: map[string]bool{}, NSFW: *nsfw, MaigretTop: 500}
			for _, id := range strings.Split(*lists, ",") {
				id = strings.TrimSpace(id)
				if _, ok := sitelists.Get(id); !ok {
					return fmt.Errorf("unknown site list %q", id)
				}
				opts.Enabled[id] = true
			}
			var st []sitelists.Status
			reg, st = sitelists.Load(filepath.Join(dir, "sitelists"), reg, opts)
			for _, l := range st {
				if l.Enabled && !l.Downloaded {
					return fmt.Errorf("site list %s is not downloaded; run: seekr sitelists update %s", l.ID, l.ID)
				}
			}
		}
	}
	svcs := reg.Services()
	if *only != "" {
		svcs = nil
		for _, n := range strings.Split(*only, ",") {
			if s := reg.Get(strings.TrimSpace(n)); s != nil {
				svcs = append(svcs, s)
			} else {
				return fmt.Errorf("unknown service %q", n)
			}
		}
	}
	sc := &accounts.Scanner{Client: hc, Workers: cfg.Scan.Workers}
	results := sc.Scan(context.Background(), username, svcs)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(results)
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	found := 0
	for _, r := range results {
		if r.Status == accounts.StatusFound {
			found++
		}
		if r.Status != accounts.StatusFound && !*all && r.Status != accounts.StatusError {
			continue
		}
		detail := r.URL
		if r.Status == accounts.StatusError {
			detail = r.Error
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", strings.ToUpper(strings.ReplaceAll(r.Status, "_", " ")), r.Service, detail)
	}
	tw.Flush()
	fmt.Printf("\n%d of %d services have an account named %q\n", found, len(results), username)
	return nil
}

func export(args []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	st, _, err := openStore(cfg, "")
	if err != nil {
		return err
	}
	defer st.Close()
	d, err := st.Export(context.Background())
	if err != nil {
		return err
	}
	out := os.Stdout
	if len(args) > 0 {
		f, err := os.Create(args[0])
		if err != nil {
			return err
		}
		defer f.Close()
		out = f
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(d)
}

func importCmd(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: seekr import <file>")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	st, _, err := openStore(cfg, "")
	if err != nil {
		return err
	}
	defer st.Close()
	res, err := st.Import(context.Background(), raw)
	if err != nil {
		return err
	}
	fmt.Printf("imported %d people and %d organizations (%d skipped because they already exist)\n", res.People, res.Organizations, res.Skipped)
	return nil
}

const userUsage = `usage:
  seekr user list            list users
  seekr user add <name>      create an admin (asks for the password)
  seekr user passwd <name>   set a new password, e.g. a forgotten one (logs the user out everywhere)`

func userCmd(args []string) error {
	want := 2 // add and passwd take a name
	if len(args) > 0 && args[0] == "list" {
		want = 1
	}
	if len(args) != want {
		return errors.New(userUsage)
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	st, _, err := openStore(cfg, "")
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	newHash := func() (string, error) {
		pw, err := readPassword()
		if err != nil {
			return "", err
		}
		if len(pw) < 8 || len(pw) > 72 {
			return "", errors.New("password must be 8-72 characters")
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
		return string(hash), err
	}
	switch args[0] {
	case "list":
		users, err := st.ListUsers(ctx)
		if err != nil {
			return err
		}
		if len(users) == 0 {
			fmt.Println("no users yet: create one with seekr user add <name>")
		}
		for _, u := range users {
			fmt.Printf("%s\t%s\n", u.Username, u.Role)
		}
	case "add":
		hash, err := newHash()
		if err != nil {
			return err
		}
		u := store.User{Username: args[1], PasswordHash: hash}
		if err := st.CreateUser(ctx, &u); err != nil {
			return err
		}
		fmt.Printf("created user %s\n", u.Username)
		if !cfg.Auth.Enabled {
			fmt.Println("note: authentication is disabled; set [auth] enabled = true in the config file to require logins")
		}
	case "passwd":
		u, err := st.GetUserByName(ctx, args[1])
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("no user %q (seekr user list shows the users)", args[1])
		}
		if err != nil {
			return err
		}
		hash, err := newHash()
		if err != nil {
			return err
		}
		if err := st.UpdateUserPassword(ctx, u.ID, hash); err != nil {
			return err
		}
		if err := st.DeleteUserSessions(ctx, u.ID); err != nil {
			return err
		}
		fmt.Printf("new password set for %s\n", u.Username)
	default:
		return errors.New(userUsage)
	}
	return nil
}

func readPassword() (string, error) {
	return readSecret("Password: ")
}

func readSecret(prompt string) (string, error) {
	if v := os.Getenv("SEEKR_PASSPHRASE"); v != "" && strings.Contains(prompt, "assphrase") {
		return v, nil
	}
	fmt.Fprint(os.Stderr, prompt)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func configCmd(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: seekr config init|path")
	}
	p, err := config.Path()
	if err != nil {
		return err
	}
	switch args[0] {
	case "init":
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("%s already exists", p)
		}
		if err := config.Default().Save(); err != nil {
			return err
		}
		fmt.Println("wrote", p)
	case "path":
		cfg, _ := config.Load()
		dd, _ := cfg.ResolvedDataDir()
		cd, _ := config.Dir()
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintf(tw, "config file\t%s\n", p)
		fmt.Fprintf(tw, "custom services\t%s\n", filepath.Join(cd, "services.json"))
		fmt.Fprintf(tw, "database\t%s\n", filepath.Join(dd, "seekr.db"))
		tw.Flush()
	default:
		return errors.New("usage: seekr config init|path")
	}
	return nil
}

const tokenUsage = "usage: seekr token create [--read-only] [--user name] <name>"

func tokenCmd(args []string) error {
	fs := flag.NewFlagSet("token", flag.ExitOnError)
	readOnly := fs.Bool("read-only", false, "only allow reading and lookups")
	user := fs.String("user", "", "act as this user (default: an admin token without a user)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, tokenUsage)
		fs.PrintDefaults()
	}
	if len(args) == 0 || args[0] != "create" {
		return errors.New(tokenUsage)
	}
	pos, err := parseArgs(fs, args[1:])
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New(tokenUsage)
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	st, _, err := openStore(cfg, "")
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	t := store.APIToken{Name: pos[0], Scope: store.ScopeWrite}
	if *readOnly {
		t.Scope = store.ScopeRead
	}
	if *user != "" {
		users, err := st.ListUsers(ctx)
		if err != nil {
			return err
		}
		for _, u := range users {
			if u.Username == *user {
				t.UserID = u.ID
			}
		}
		if t.UserID == "" {
			return fmt.Errorf("no user named %q", *user)
		}
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	secret := "seekr_" + hex.EncodeToString(b)
	if err := st.CreateAPIToken(ctx, &t, secret); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Created %s token %q. It is shown only once:\n", t.Scope, t.Name)
	fmt.Println(secret)
	return nil
}

func mcpCmd(args []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	readOnly := fs.Bool("read-only", false, "hide and refuse tools that change data")
	token := fs.String("token", os.Getenv("SEEKR_TOKEN"), "act as this API token's user (default: local admin)")
	dataDir := fs.String("data", cfg.General.DataDir, "directory of the database")
	fs.Parse(args)
	// stdout carries the protocol; logs go to stderr.
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	st, _, err := openStore(cfg, *dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	srv, err := server.New(st, cfg, version, nil)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer srv.Finish(30 * time.Second)
	actor, err := srv.MCPActor(ctx, *token, *readOnly)
	if err != nil {
		return err
	}
	return srv.ServeMCPStdio(ctx, actor, os.Stdin, os.Stdout)
}

func backupCmd(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: seekr backup <file>")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	st, _, err := openStore(cfg, "")
	if err != nil {
		return err
	}
	defer st.Close()
	pass, err := readSecret("Backup passphrase: ")
	if err != nil {
		return err
	}
	if os.Getenv("SEEKR_PASSPHRASE") == "" {
		again, err := readSecret("Repeat passphrase: ")
		if err != nil {
			return err
		}
		if again != pass {
			return errors.New("passphrases do not match")
		}
	}
	tmp, err := os.MkdirTemp("", "seekr-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	snap := filepath.Join(tmp, "seekr.db")
	if err := st.Backup(context.Background(), snap); err != nil {
		return err
	}
	data, err := os.ReadFile(snap)
	if err != nil {
		return err
	}
	enc, err := backup.Encrypt(data, pass)
	if err != nil {
		return err
	}
	if err := os.WriteFile(args[0], enc, 0o600); err != nil {
		return err
	}
	fmt.Printf("wrote encrypted backup to %s (%d bytes)\n", args[0], len(enc))
	return nil
}

func restoreCmd(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: seekr restore <file>")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	pass, err := readSecret("Backup passphrase: ")
	if err != nil {
		return err
	}
	data, err := backup.Decrypt(raw, pass)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(data[:min(len(data), 16)]), "SQLite format 3") {
		return errors.New("the backup does not contain a seekr database")
	}
	dir, err := cfg.ResolvedDataDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	dbPath := filepath.Join(dir, "seekr.db")
	if _, err := os.Stat(dbPath); err == nil {
		old := dbPath + ".before-restore-" + time.Now().Format("20060102-150405")
		if err := os.Rename(dbPath, old); err != nil {
			return err
		}
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
		fmt.Printf("kept the previous database as %s\n", old)
	}
	if err := os.WriteFile(dbPath, data, 0o600); err != nil {
		return err
	}
	// Opening runs any pending migrations.
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	st.Close()
	fmt.Printf("restored %s\n", dbPath)
	return nil
}

// cmdSiteLists lists or downloads the site lists of other username-search
// projects. Enabling them for the web interface is done in Settings.
func cmdSiteLists(args []string) error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, "sitelists")
	if len(args) > 0 && args[0] == "update" {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		hc, err := httpx.New(httpx.Options{Timeout: 60 * time.Second, Proxy: cfg.Scan.Proxy, UserAgent: cfg.Scan.UserAgent})
		if err != nil {
			return err
		}
		ids := args[1:]
		if len(ids) == 0 {
			for _, l := range sitelists.Lists {
				ids = append(ids, l.ID)
			}
		}
		for _, id := range ids {
			fmt.Printf("updating %s ... ", id)
			if err := sitelists.Update(context.Background(), hc, dir, id); err != nil {
				fmt.Println("failed")
				return err
			}
			fmt.Println("ok")
		}
		fmt.Println("Enable the lists in Settings → Services, or scan with: seekr scan -lists " + strings.Join(ids, ",") + " <username>")
		return nil
	}
	if len(args) > 0 {
		return fmt.Errorf("usage: seekr sitelists [update [id ...]]")
	}
	all := map[string]bool{}
	for _, l := range sitelists.Lists {
		all[l.ID] = true
	}
	empty, _ := accounts.Compile(nil)
	_, st := sitelists.Load(dir, empty, sitelists.Options{Enabled: all, NSFW: true, Protected: true})
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSITES\tUPDATED\tLICENSE\tSOURCE")
	for _, l := range st {
		updated := "not downloaded"
		if l.Downloaded {
			updated = l.UpdatedAt[:10]
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\n", l.ID, l.Sites, updated, l.License, l.Homepage)
	}
	return tw.Flush()
}
