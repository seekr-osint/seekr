package server

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"syscall"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// privateIP reports whether ip is loopback, private, link-local or otherwise
// not an address on the internet.
func privateIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.Equal(net.IPv4bcast) || (ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64) // 100.64.0.0/10 (CGNAT, Tailscale)
}

// dialPublic connects to addr, but never to a local or private address. The
// check is on the address actually connected to: a host name can resolve to
// another address than it did when publicHost looked (DNS rebinding). Tests
// replace it.
var dialPublic = (&net.Dialer{
	Timeout:   30 * time.Second,
	KeepAlive: 30 * time.Second,
	Control: func(_, address string, _ syscall.RawConn) error {
		if AllowPrivatePages {
			return nil
		}
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		host, _, _ = strings.Cut(host, "%") // IPv6 zone
		if ip := net.ParseIP(host); ip == nil || privateIP(ip) {
			return fmt.Errorf("refused: %s is a local or private address", host)
		}
		return nil
	},
}).DialContext

// directPublic makes the requests of publicTransport that use no proxy.
var directPublic = func() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxIdleConnsPerHost = 8
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return dialPublic(ctx, network, addr)
	}
	return tr
}()

// publicTransport refuses connections to local and private addresses.
type publicTransport struct{ base http.RoundTripper }

func (t *publicTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr, ok := t.base.(*http.Transport)
	if ok && tr.Proxy != nil {
		p, err := tr.Proxy(req)
		if err != nil {
			return nil, err
		}
		ok = p == nil
	}
	if ok {
		return directPublic.RoundTrip(req)
	}
	// The proxy resolves the name and connects, so all that can be checked
	// here is what the name resolves to now.
	if err := publicHost(req.Context(), req.URL.Hostname()); err != nil {
		return nil, fmt.Errorf("refused: %w", err)
	}
	return t.base.RoundTrip(req)
}

// publicOnly returns a copy of hc that refuses to connect to local or private
// addresses, also when following redirects.
func publicOnly(hc *httpx.Client) *httpx.Client {
	c := *hc
	h := *hc.HTTP
	base := h.Transport
	if _, ok := base.(*publicTransport); ok {
		return hc
	}
	if base == nil {
		base = http.DefaultTransport
	}
	h.Transport = &publicTransport{base: base}
	next := h.CheckRedirect
	h.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := publicHost(req.Context(), req.URL.Hostname()); err != nil {
			return fmt.Errorf("redirect to %s refused: %w", req.URL.Hostname(), err)
		}
		if next != nil {
			return next(req, via)
		}
		return nil
	}
	c.HTTP = &h
	return &c
}

// clientForActor returns hc for a person in the web interface, who may fetch
// any address, and publicOnly(hc) for scripts and AI clients.
func clientForActor(ctx context.Context, hc *httpx.Client) *httpx.Client {
	if actorFrom(ctx).Via == "web" {
		return hc
	}
	return publicOnly(hc)
}

// startPublicProxy runs an HTTP proxy on a loopback port that connects only to
// public addresses. The headless browser resolves names itself, so checking
// them before a request does not hold for the connection it then makes.
func startPublicProxy() (addr string, stop func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialPublic(ctx, network, addr)
		},
		DisableCompression: true,
	}
	quiet := log.New(io.Discard, "", 0)
	plain := &httputil.ReverseProxy{
		Rewrite:       func(*httputil.ProxyRequest) {}, // the request line already has the full URL
		Transport:     tr,
		FlushInterval: -1,
		ErrorLog:      quiet,
		ErrorHandler:  func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) },
	}
	srv := &http.Server{
		ErrorLog:          quiet,
		ReadHeaderTimeout: 30 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect {
				tunnel(ctx, w, r)
				return
			}
			if r.URL.Scheme != "http" || r.URL.Host == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			plain.ServeHTTP(w, r)
		}),
	}
	go srv.Serve(ln)
	return ln.Addr().String(), func() {
		cancel() // ends the tunnels, which srv no longer tracks
		srv.Close()
		tr.CloseIdleConnections()
	}, nil
}

// tunnel answers a CONNECT request and relays until either side closes or ctx
// ends.
func tunnel(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	up, err := dialPublic(r.Context(), "tcp", r.Host)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer up.Close()
	down, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer down.Close()
	if _, err := io.WriteString(down, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { io.Copy(up, buf); done <- struct{}{} }()
	go func() { io.Copy(down, up); done <- struct{}{} }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
