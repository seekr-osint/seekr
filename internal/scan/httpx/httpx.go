// Package httpx provides the HTTP client all lookups share: configured user
// agent, optional proxy, timeouts and response size limits.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"
)

// MaxBody is the largest response body read by helpers in this package.
const MaxBody = 4 << 20

// Client wraps http.Client with seekr's defaults.
type Client struct {
	HTTP      *http.Client
	UserAgent string
	// Jitter is the largest random delay added before each request.
	Jitter time.Duration
}

// Options configure New.
type Options struct {
	Timeout   time.Duration
	Proxy     string
	UserAgent string
	Jitter    time.Duration
}

// New returns a configured client.
func New(o Options) (*Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConnsPerHost = 8
	if o.Proxy != "" {
		u, err := url.Parse(o.Proxy)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy URL: %w", err)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	if o.Timeout == 0 {
		o.Timeout = 12 * time.Second
	}
	return &Client{
		HTTP: &http.Client{
			Timeout:   o.Timeout,
			Transport: tr,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
		UserAgent: o.UserAgent,
		Jitter:    o.Jitter,
	}, nil
}

// Response is a fully-read HTTP response.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
	FinalURL   string
}

// Do sends req with default headers and reads up to MaxBody bytes.
func (c *Client) Do(req *http.Request) (*Response, error) {
	return c.do(req, MaxBody, false)
}

// GetLarge fetches a URL whose body may be up to limit bytes and fails
// instead of truncating a larger one.
func (c *Client) GetLarge(ctx context.Context, u string, limit int64) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	return c.do(req, limit, true)
}

func (c *Client) do(req *http.Request, limit int64, strict bool) (*Response, error) {
	if req.Header.Get("User-Agent") == "" && c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if req.Header.Get("Accept-Language") == "" {
		req.Header.Set("Accept-Language", "en-US,en;q=0.8")
	}
	if c.Jitter > 0 {
		select {
		case <-time.After(time.Duration(rand.Int64N(int64(c.Jitter)))):
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	read := limit
	if strict {
		read++
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, read))
	if err != nil {
		return nil, err
	}
	if strict && int64(len(body)) > limit {
		return nil, fmt.Errorf("response larger than %d MB", limit>>20)
	}
	return &Response{StatusCode: resp.StatusCode, Header: resp.Header, Body: body, FinalURL: resp.Request.URL.String()}, nil
}

// Get fetches a URL.
func (c *Client) Get(ctx context.Context, u string, headers map[string]string) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return c.Do(req)
}

// GetJSON fetches a URL and decodes a 2xx JSON response into v.
func (c *Client) GetJSON(ctx context.Context, u string, headers map[string]string, v any) (*Response, error) {
	if headers == nil {
		headers = map[string]string{}
	}
	if _, ok := headers["Accept"]; !ok {
		headers["Accept"] = "application/json"
	}
	resp, err := c.Get(ctx, u, headers)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp, &StatusError{Code: resp.StatusCode, URL: u}
	}
	if err := json.Unmarshal(resp.Body, v); err != nil {
		return resp, fmt.Errorf("decode %s: %w", u, err)
	}
	return resp, nil
}

// StatusError is returned for unexpected HTTP status codes.
type StatusError struct {
	Code int
	URL  string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s returned HTTP %d", e.URL, e.Code)
}

// Explain turns a request error into a short message for people: what went
// wrong and what it usually means, without the full request URL.
func Explain(err error) string {
	if err == nil {
		return ""
	}
	var se *StatusError
	if errors.As(err, &se) {
		host := se.URL
		if u, perr := url.Parse(se.URL); perr == nil && u.Host != "" {
			host = u.Host
		}
		switch {
		case se.Code == http.StatusTooManyRequests:
			return fmt.Sprintf("%s is rate limiting requests (HTTP 429). Wait a few minutes and try again.", host)
		case se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden:
			return fmt.Sprintf("%s refused the request (HTTP %d). It may block automated requests or your IP address.", host, se.Code)
		case se.Code >= 500:
			return fmt.Sprintf("%s had a server error (HTTP %d). Try again later.", host, se.Code)
		default:
			return fmt.Sprintf("%s answered with HTTP %d.", host, se.Code)
		}
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return fmt.Sprintf("%s could not be found. The service may be offline, or your DNS or network blocks it.", dnsErr.Name)
	}
	if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
		return "The service did not answer in time."
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return "Could not connect to the service. It may be offline or blocked by your network."
	}
	return err.Error()
}
