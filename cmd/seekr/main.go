// Command seekr runs the seekr OSINT toolkit.
package main

import (
	"bufio"
	"context"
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

	"github.com/seekr-osint/seekr/internal/config"
	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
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
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: seekr scan [-json] [-all] [-services a,b] <username>")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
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
	results := sc.Scan(context.Background(), fs.Arg(0), svcs)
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
	fmt.Printf("\n%d of %d services have an account named %q\n", found, len(results), fs.Arg(0))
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

func userCmd(args []string) error {
	if len(args) != 2 || args[0] != "add" {
		return errors.New("usage: seekr user add <name>")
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
	pw, err := readPassword()
	if err != nil {
		return err
	}
	if len(pw) < 8 || len(pw) > 72 {
		return errors.New("password must be 8-72 characters")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	u := store.User{Username: args[1], PasswordHash: string(hash)}
	if err := st.CreateUser(context.Background(), &u); err != nil {
		return err
	}
	fmt.Printf("created user %s\n", u.Username)
	if !cfg.Auth.Enabled {
		fmt.Println("note: authentication is disabled; set [auth] enabled = true in the config file to require logins")
	}
	return nil
}

func readPassword() (string, error) {
	fmt.Fprint(os.Stderr, "Password: ")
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
