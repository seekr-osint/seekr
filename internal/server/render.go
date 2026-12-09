package server

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
	"github.com/seekr-osint/seekr/internal/scan/tools"
)

// renderOptions configure a headless browser page load.
type renderOptions struct {
	Proxy      string
	UserAgent  string
	Cookies    []SessionCookie
	Screenshot bool
	// AllowPrivate lets the page load local addresses (only for evidence
	// capture by a person, which never allowed less).
	AllowPrivate bool
}

// rendered is a page as a browser shows it after running its scripts.
type rendered struct {
	HTML       []byte
	FinalURL   string
	Status     int
	MimeType   string
	Screenshot []byte
}

// browserSlots limits concurrent headless browsers: each takes a few hundred
// MB of memory, which matters on a NAS.
var browserSlots = make(chan struct{}, 2)

// RenderTimeout bounds one page load in the browser.
var RenderTimeout = 45 * time.Second

// RenderSettle is how long scripts get to fill a page after it loads, and
// RenderScrollWait how long more posts get to load after each scroll.
var RenderSettle, RenderScrollWait = 2500 * time.Millisecond, 1200 * time.Millisecond

// renderPage loads target in headless Chromium with the session cookies,
// waits for the scripts to fill the page, scrolls to load more posts and
// returns the resulting HTML. Requests to local and private addresses are
// blocked, also those the page itself makes.
func (s *Server) renderPage(ctx context.Context, target string, o renderOptions) (*rendered, error) {
	bin := s.browserPath()
	if bin == "" {
		return nil, errNoBrowser
	}
	select {
	case browserSlots <- struct{}{}:
		defer func() { <-browserSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	dir, err := os.MkdirTemp("", "seekr-render-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(bin), chromedp.NoSandbox, chromedp.UserDataDir(dir),
		chromedp.Flag("disable-dev-shm-usage", true), chromedp.WindowSize(1366, 2400))
	opts = append(opts, renderFlags...)
	proxy := o.Proxy
	if proxy == "" {
		proxy = s.Config.Scan.Proxy
	}
	if proxy != "" {
		opts = append(opts, chromedp.ProxyServer(strings.Replace(proxy, "socks5h://", "socks5://", 1)))
	}
	if ua := firstNonEmpty(o.UserAgent, s.Config.Scan.UserAgent); ua != "" {
		opts = append(opts, chromedp.UserAgent(ua))
	}
	ctx, cancel := context.WithTimeout(ctx, RenderTimeout)
	defer cancel()
	actx, cancelA := chromedp.NewExecAllocator(ctx, opts...)
	defer cancelA()
	bctx, cancelB := chromedp.NewContext(actx)
	defer cancelB()

	// Every request pauses here first: local addresses are refused, and so
	// are images, media and fonts unless a screenshot is wanted.
	paused := chromedp.Events(bctx, fetch.RequestPaused)
	if _, err := chromedp.Call(bctx, fetch.Enable, fetch.EnableParams{}); err != nil {
		return nil, fmt.Errorf("could not start the browser: %w", err)
	}
	var blockedMu sync.Mutex
	var blockedMain string
	hosts := &hostCache{m: map[string]error{}}
	go func() {
		for ev, err := range paused {
			if err != nil {
				return
			}
			go func(ev fetch.EventRequestPaused) {
				reason := network.ErrorReason("")
				u, perr := url.Parse(ev.Request.URL)
				switch {
				case perr != nil:
					reason = network.ErrorReasonBlockedByClient
				case u.Scheme == "data" || u.Scheme == "blob":
				case u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ws" && u.Scheme != "wss":
					reason = network.ErrorReasonBlockedByClient
				case !o.AllowPrivate && hosts.check(bctx, u.Hostname()) != nil:
					reason = network.ErrorReasonBlockedByClient
					if ev.ResourceType == network.ResourceTypeDocument {
						blockedMu.Lock()
						blockedMain = u.Hostname()
						blockedMu.Unlock()
					}
				case !o.Screenshot && (ev.ResourceType == network.ResourceTypeImage || ev.ResourceType == network.ResourceTypeMedia || ev.ResourceType == network.ResourceTypeFont):
					reason = network.ErrorReasonBlockedByClient
				}
				if reason != "" {
					chromedp.Call(bctx, fetch.FailRequest, fetch.FailRequestParams{RequestID: ev.RequestID, ErrorReason: reason})
				} else {
					chromedp.Call(bctx, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: ev.RequestID})
				}
			}(ev)
		}
	}()

	if len(o.Cookies) > 0 {
		var params []*network.CookieParam
		for _, c := range o.Cookies {
			domain := c.Domain
			if net.ParseIP(strings.TrimPrefix(domain, ".")) != nil {
				domain = strings.TrimPrefix(domain, ".") // an IP address takes no leading dot
			}
			params = append(params, &network.CookieParam{Name: c.Name, Value: c.Value, Domain: domain, Path: c.Path,
				Secure: c.Secure, HTTPOnly: c.HTTPOnly, Expires: cdp.TimeSinceEpoch(c.Expires)})
		}
		if _, err := chromedp.Call(bctx, network.SetCookies, network.SetCookiesParams{Cookies: params}); err != nil {
			return nil, fmt.Errorf("could not set the login cookies: %w", err)
		}
	}

	resp, err := chromedp.Run(bctx, chromedp.NavigateResponse(target))
	blockedMu.Lock()
	bm := blockedMain
	blockedMu.Unlock()
	if bm != "" {
		return nil, fmt.Errorf("the page led to %s, a local or private address", bm)
	}
	if err != nil {
		return nil, fmt.Errorf("the browser could not open the page: %w", err)
	}
	out := &rendered{FinalURL: target}
	if resp != nil {
		out.Status = int(resp.Status)
		out.MimeType = resp.MimeType
	}
	// Let the scripts fill the page, then scroll to load more posts.
	sleep(bctx, RenderSettle)
	for i := 0; i < 3; i++ {
		chromedp.Run(bctx, chromedp.Evaluate[any](`window.scrollBy(0, Math.max(window.innerHeight, 1500)); 0`))
		sleep(bctx, RenderScrollWait)
	}
	if loc, err := chromedp.Run(bctx, chromedp.Location()); err == nil && loc != "" {
		out.FinalURL = loc
	}
	html, err := chromedp.Run(bctx, chromedp.OuterHTML("html"))
	if err != nil {
		return nil, fmt.Errorf("could not read the page: %w", err)
	}
	out.HTML = []byte(html)
	if o.Screenshot {
		chromedp.Run(bctx, chromedp.Evaluate[any](`window.scrollTo(0, 0); 0`))
		sleep(bctx, 300*time.Millisecond)
		if shot, err := chromedp.Run(bctx, chromedp.CaptureScreenshot()); err == nil {
			out.Screenshot = shot
		}
	}
	return out, nil
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}

// renderHostCheck decides which hosts the browser may load; tests replace it.
var renderHostCheck = publicHost

// renderFlags are extra browser options; tests use them to map host names.
var renderFlags []chromedp.ExecAllocatorOption

// hostCache remembers which hosts publicHost allowed during one page load.
type hostCache struct {
	mu sync.Mutex
	m  map[string]error
}

func (h *hostCache) check(ctx context.Context, host string) error {
	h.mu.Lock()
	err, ok := h.m[host]
	h.mu.Unlock()
	if ok {
		return err
	}
	err = renderHostCheck(ctx, host)
	h.mu.Lock()
	h.m[host] = err
	h.mu.Unlock()
	return err
}

// readPage reads a page for the page tool, with the saved login of its site
// if there is one. mode is "auto" (a browser for sites with a login, and for
// pages that come back nearly empty without one), "browser" or "http".
func (s *Server) readPage(ctx context.Context, target, personID string, maxChars int, mode string) (*tools.Page, error) {
	u, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	cs := s.clientsFor(ctx, personID)
	proxy := ""
	if personID != "" {
		proxy = s.Store.PersonProxy(ctx, personID)
	}
	sess := s.sessionFor(ctx, u.Hostname())
	hasBrowser := s.browserPath() != ""
	if sess != nil {
		if err := s.sessionPace.wait(ctx, sess.Domain); err != nil {
			return nil, err
		}
	}

	useBrowser := mode == "browser" || (mode != "http" && sess != nil && hasBrowser)
	var p *tools.Page
	if useBrowser {
		o := renderOptions{Proxy: proxy}
		if sess != nil {
			o.Cookies, o.UserAgent = sess.Cookies, sess.UserAgent
		}
		r, err := s.renderPage(ctx, target, o)
		if err != nil {
			if sess != nil {
				s.noteSessionUse(ctx, sess.Domain, "error: "+err.Error())
			}
			return nil, err
		}
		if p, err = tools.ParsePage(target, r.FinalURL, r.Status, firstNonEmpty(r.MimeType, "text/html"), r.HTML, maxChars); err != nil {
			return nil, err
		}
		p.Rendered = true
	} else {
		hc := publicOnly(cs.HTTP)
		if sess != nil {
			hc = withSession(hc, sess)
		}
		if p, err = tools.ReadPage(ctx, hc, target, maxChars); err != nil {
			if sess != nil {
				s.noteSessionUse(ctx, sess.Domain, "error: "+httpx.Explain(err))
			}
			return nil, err
		}
		// Pages built by scripts come back nearly empty without a browser.
		if mode == "auto" && sess == nil && hasBrowser && len(strings.TrimSpace(p.Text)) < 200 && strings.Contains(p.ContentType, "html") {
			if r, err := s.renderPage(ctx, target, renderOptions{Proxy: proxy}); err == nil {
				if rp, err := tools.ParsePage(target, r.FinalURL, r.Status, firstNonEmpty(r.MimeType, "text/html"), r.HTML, maxChars); err == nil && len(rp.Text) > len(p.Text) {
					rp.Rendered = true
					p = rp
				}
			}
		}
	}
	if sess != nil {
		p.Session = sessionName(sess)
		status := "ok"
		if loginWall(sess.Domain, p.FinalURL) {
			status = "login required"
			p.Warning = "The saved " + sessionName(sess) + " login was not accepted (the site showed its login page). It has probably expired: log in again in your browser and save new cookies in Settings → Site logins."
		} else if !useBrowser && !hasBrowser {
			p.Warning = "No Chromium-based browser was found, so the page was read without running its scripts and may be incomplete."
		}
		s.noteSessionUse(ctx, sess.Domain, status)
	} else if site := siteForHost(u.Hostname()); site != nil && (loginWall(site.Domain, p.FinalURL) || len(strings.TrimSpace(p.Text)) < 200) {
		p.Warning = site.Name + " shows little without a login. An admin can add one in Settings → Site logins."
	}
	return p, nil
}

// siteForHost returns the well-known site a host belongs to.
func siteForHost(host string) *sessionSite {
	for i := range sessionSites {
		if sessionCovers(sessionSites[i].Domain, host) {
			return &sessionSites[i]
		}
	}
	return nil
}

func sessionName(ss *SiteSession) string {
	name := ss.Domain
	if site := siteFor(ss.Domain); site != nil {
		name = site.Name
	}
	if ss.Label != "" {
		name += " (" + ss.Label + ")"
	}
	return name
}
