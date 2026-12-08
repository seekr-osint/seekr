package netintel

import (
	"context"
	"errors"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/likexian/whois"
)

// DomainResult is the result of a domain lookup.
type DomainResult struct {
	Domain       string            `json:"domain"`
	Valid        bool              `json:"valid"`
	DNS          DNSRecords        `json:"dns"`
	Registration *Registration     `json:"registration,omitempty"`
	Subdomains   []string          `json:"subdomains"`
	Errors       map[string]string `json:"errors,omitempty"`
}

// DNSRecords holds common record types.
type DNSRecords struct {
	A     []string `json:"a"`
	AAAA  []string `json:"aaaa"`
	CNAME string   `json:"cname,omitempty"`
	MX    []string `json:"mx"`
	NS    []string `json:"ns"`
	TXT   []string `json:"txt"`
}

// Registration is the RDAP registration record of a domain.
type Registration struct {
	Registrar   string   `json:"registrar,omitempty"`
	Registrant  string   `json:"registrant,omitempty"`
	Created     string   `json:"created,omitempty"`
	Updated     string   `json:"updated,omitempty"`
	Expires     string   `json:"expires,omitempty"`
	Status      []string `json:"status"`
	Nameservers []string `json:"nameservers"`
}

var domainRe = regexp.MustCompile(`^(?i)([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9-]{2,63}$`)

// NormalizeDomain extracts a lowercase host name from a domain or URL.
func NormalizeDomain(in string) (string, bool) {
	s := strings.TrimSpace(strings.ToLower(in))
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil {
			s = u.Hostname()
		}
	}
	s = strings.TrimSuffix(strings.Split(s, "/")[0], ".")
	return s, domainRe.MatchString(s)
}

// LookupDomain resolves DNS records, the RDAP registration and subdomains
// from certificate transparency logs (crt.sh).
func (c *Client) LookupDomain(ctx context.Context, input string, subdomains bool) DomainResult {
	d, ok := NormalizeDomain(input)
	res := DomainResult{Domain: d, Subdomains: []string{}, Errors: map[string]string{},
		DNS: DNSRecords{A: []string{}, AAAA: []string{}, MX: []string{}, NS: []string{}, TXT: []string{}}}
	if !ok {
		return res
	}
	res.Valid = true
	var mu sync.Mutex
	var wg sync.WaitGroup
	setErr := func(k string, err error) {
		mu.Lock()
		res.Errors[k] = err.Error()
		mu.Unlock()
	}
	go1 := func(fn func()) {
		wg.Add(1)
		go func() { defer wg.Done(); fn() }()
	}
	r := c.resolver()
	go1(func() {
		ips, err := r.LookupIPAddr(ctx, d)
		if err != nil && !notFound(err) {
			setErr("dns", err)
		}
		mu.Lock()
		for _, ip := range ips {
			if ip.IP.To4() != nil {
				res.DNS.A = append(res.DNS.A, ip.IP.String())
			} else {
				res.DNS.AAAA = append(res.DNS.AAAA, ip.IP.String())
			}
		}
		mu.Unlock()
	})
	go1(func() {
		if cn, err := r.LookupCNAME(ctx, d); err == nil && strings.TrimSuffix(cn, ".") != d {
			mu.Lock()
			res.DNS.CNAME = strings.TrimSuffix(cn, ".")
			mu.Unlock()
		}
	})
	go1(func() {
		mx, _ := r.LookupMX(ctx, d)
		mu.Lock()
		for _, m := range mx {
			res.DNS.MX = append(res.DNS.MX, strings.TrimSuffix(m.Host, "."))
		}
		mu.Unlock()
	})
	go1(func() {
		ns, _ := r.LookupNS(ctx, d)
		mu.Lock()
		for _, n := range ns {
			res.DNS.NS = append(res.DNS.NS, strings.TrimSuffix(n.Host, "."))
		}
		mu.Unlock()
	})
	go1(func() {
		txt, _ := r.LookupTXT(ctx, d)
		mu.Lock()
		res.DNS.TXT = append(res.DNS.TXT, txt...)
		mu.Unlock()
	})
	go1(func() {
		reg, err := c.rdapDomain(ctx, d)
		if err != nil {
			setErr("rdap", err)
			return
		}
		mu.Lock()
		res.Registration = reg
		mu.Unlock()
	})
	if subdomains {
		go1(func() {
			subs, err := c.crtsh(ctx, d)
			if err != nil {
				setErr("subdomains", err)
				return
			}
			mu.Lock()
			res.Subdomains = subs
			mu.Unlock()
		})
	}
	wg.Wait()
	sort.Strings(res.DNS.A)
	sort.Strings(res.DNS.AAAA)
	sort.Strings(res.DNS.NS)
	if len(res.Errors) == 0 {
		res.Errors = nil
	}
	return res
}

func notFound(err error) bool {
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr) && dnsErr.IsNotFound
}

func (c *Client) rdapDomain(ctx context.Context, d string) (*Registration, error) {
	var r struct {
		Status []string `json:"status"`
		Events []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
		Nameservers []struct {
			LDHName string `json:"ldhName"`
		} `json:"nameservers"`
		Entities []rdapEntity `json:"entities"`
	}
	if _, err := c.HTTP.GetJSON(ctx, c.rdap()+"/domain/"+d, map[string]string{"Accept": "application/rdap+json"}, &r); err != nil {
		return nil, err
	}
	reg := &Registration{Status: r.Status, Nameservers: []string{}}
	if reg.Status == nil {
		reg.Status = []string{}
	}
	for _, e := range r.Events {
		switch e.Action {
		case "registration":
			reg.Created = e.Date
		case "last changed":
			reg.Updated = e.Date
		case "expiration":
			reg.Expires = e.Date
		}
	}
	for _, ns := range r.Nameservers {
		reg.Nameservers = append(reg.Nameservers, strings.ToLower(ns.LDHName))
	}
	walkEntities(r.Entities, func(e rdapEntity) {
		name, _ := e.vcard()
		if name == "" {
			return
		}
		if hasRole(e, "registrar") && reg.Registrar == "" {
			reg.Registrar = name
		}
		if hasRole(e, "registrant") && reg.Registrant == "" {
			reg.Registrant = name
		}
	})
	return reg, nil
}

func (c *Client) crtsh(ctx context.Context, d string) ([]string, error) {
	base := c.CrtshURL
	if base == "" {
		base = "https://crt.sh"
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	var rows []struct {
		NameValue string `json:"name_value"`
	}
	if _, err := c.HTTP.GetJSON(ctx, base+"/?output=json&q="+url.QueryEscape("%."+d), nil, &rows); err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, r := range rows {
		for _, n := range strings.Split(r.NameValue, "\n") {
			n = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(n), "*."))
			if n != "" && n != d && strings.HasSuffix(n, "."+d) {
				set[n] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out, nil
}

// Whois returns the raw WHOIS record for a domain or IP.
func (c *Client) Whois(ctx context.Context, query string) (string, error) {
	q := strings.TrimSpace(query)
	if d, ok := NormalizeDomain(q); ok {
		q = d
	} else if net.ParseIP(q) == nil {
		return "", errors.New("not a domain or IP address")
	}
	if c.WhoisFunc != nil {
		return c.WhoisFunc(ctx, q)
	}
	type result struct {
		s   string
		err error
	}
	ch := make(chan result, 1)
	go func() {
		s, err := whois.NewClient().SetTimeout(15 * time.Second).Whois(q)
		ch <- result{s, err}
	}()
	select {
	case r := <-ch:
		return r.s, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
