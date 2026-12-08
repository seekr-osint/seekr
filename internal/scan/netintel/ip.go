// Package netintel looks up IP addresses and domains.
package netintel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// Client performs network lookups.
type Client struct {
	HTTP     *httpx.Client
	Resolver *net.Resolver
	// Endpoints can be overridden in tests.
	GeoURL    string // ipwho.is compatible, "%s" is replaced by the IP
	RDAPURL   string // e.g. https://rdap.org
	CrtshURL  string
	WhoisFunc func(ctx context.Context, query string) (string, error)
}

func (c *Client) resolver() *net.Resolver {
	if c.Resolver != nil {
		return c.Resolver
	}
	return net.DefaultResolver
}

func (c *Client) rdap() string {
	if c.RDAPURL != "" {
		return c.RDAPURL
	}
	return "https://rdap.org"
}

// Geo is a geolocation result.
type Geo struct {
	Country     string  `json:"country"`
	CountryCode string  `json:"country_code"`
	Region      string  `json:"region"`
	City        string  `json:"city"`
	Postal      string  `json:"postal"`
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
	TimeZone    string  `json:"time_zone"`
	ASN         int     `json:"asn"`
	Org         string  `json:"org"`
	ISP         string  `json:"isp"`
}

// IPResult is the result of an IP lookup.
type IPResult struct {
	IP        string            `json:"ip"`
	Valid     bool              `json:"valid"`
	Version   int               `json:"version,omitempty"`
	Private   bool              `json:"private"`
	Hostnames []string          `json:"hostnames"`
	Geo       *Geo              `json:"geo,omitempty"`
	Network   *RDAPNetwork      `json:"network,omitempty"`
	Errors    map[string]string `json:"errors,omitempty"`
}

// RDAPNetwork summarizes the RDAP record of an IP network.
type RDAPNetwork struct {
	Name    string   `json:"name"`
	Handle  string   `json:"handle"`
	Range   string   `json:"range"`
	Country string   `json:"country"`
	Type    string   `json:"type"`
	Orgs    []string `json:"orgs"`
	Abuse   []string `json:"abuse"`
}

// LookupIP geolocates an IP and resolves its hostnames and network owner.
func (c *Client) LookupIP(ctx context.Context, ip string) IPResult {
	res := IPResult{IP: strings.TrimSpace(ip), Hostnames: []string{}, Errors: map[string]string{}}
	addr, err := netip.ParseAddr(res.IP)
	if err != nil {
		return res
	}
	res.Valid = true
	res.IP = addr.String()
	res.Version = 4
	if addr.Is6() && !addr.Is4In6() {
		res.Version = 6
	}
	res.Private = addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified()
	var mu sync.Mutex
	var wg sync.WaitGroup
	setErr := func(k string, err error) {
		mu.Lock()
		res.Errors[k] = err.Error()
		mu.Unlock()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		names, err := c.resolver().LookupAddr(ctx, res.IP)
		if err != nil {
			var dnsErr *net.DNSError
			if !errors.As(err, &dnsErr) || !dnsErr.IsNotFound {
				setErr("reverse_dns", err)
			}
			return
		}
		mu.Lock()
		for _, n := range names {
			res.Hostnames = append(res.Hostnames, strings.TrimSuffix(n, "."))
		}
		mu.Unlock()
	}()
	if !res.Private {
		wg.Add(2)
		go func() {
			defer wg.Done()
			g, err := c.geolocate(ctx, res.IP)
			if err != nil {
				setErr("geolocation", err)
				return
			}
			mu.Lock()
			res.Geo = g
			mu.Unlock()
		}()
		go func() {
			defer wg.Done()
			n, err := c.rdapIP(ctx, res.IP)
			if err != nil {
				setErr("rdap", err)
				return
			}
			mu.Lock()
			res.Network = n
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(res.Errors) == 0 {
		res.Errors = nil
	}
	return res
}

func (c *Client) geolocate(ctx context.Context, ip string) (*Geo, error) {
	u := c.GeoURL
	if u == "" {
		u = "https://ipwho.is/%s"
	}
	var r struct {
		Success     bool    `json:"success"`
		Message     string  `json:"message"`
		Country     string  `json:"country"`
		CountryCode string  `json:"country_code"`
		Region      string  `json:"region"`
		City        string  `json:"city"`
		Postal      string  `json:"postal"`
		Latitude    float64 `json:"latitude"`
		Longitude   float64 `json:"longitude"`
		Connection  struct {
			ASN int    `json:"asn"`
			Org string `json:"org"`
			ISP string `json:"isp"`
		} `json:"connection"`
		Timezone struct {
			ID string `json:"id"`
		} `json:"timezone"`
	}
	if _, err := c.HTTP.GetJSON(ctx, fmt.Sprintf(u, ip), nil, &r); err != nil {
		return nil, err
	}
	if !r.Success {
		if r.Message == "" {
			r.Message = "geolocation failed"
		}
		return nil, errors.New(r.Message)
	}
	return &Geo{
		Country: r.Country, CountryCode: r.CountryCode, Region: r.Region, City: r.City, Postal: r.Postal,
		Latitude: r.Latitude, Longitude: r.Longitude, TimeZone: r.Timezone.ID,
		ASN: r.Connection.ASN, Org: r.Connection.Org, ISP: r.Connection.ISP,
	}, nil
}

type rdapEntity struct {
	Roles      []string          `json:"roles"`
	VCardArray []json.RawMessage `json:"vcardArray"`
	Entities   []rdapEntity      `json:"entities"`
}

// vcard extracts "fn" and "email" from a jCard.
func (e rdapEntity) vcard() (name, email string) {
	if len(e.VCardArray) < 2 {
		return
	}
	var props [][]any
	if json.Unmarshal(e.VCardArray[1], &props) != nil {
		return
	}
	for _, p := range props {
		if len(p) < 4 {
			continue
		}
		key, _ := p[0].(string)
		val, _ := p[3].(string)
		switch key {
		case "fn":
			name = val
		case "email":
			email = val
		}
	}
	return
}

func walkEntities(es []rdapEntity, fn func(rdapEntity)) {
	for _, e := range es {
		fn(e)
		walkEntities(e.Entities, fn)
	}
}

func hasRole(e rdapEntity, role string) bool {
	for _, r := range e.Roles {
		if r == role {
			return true
		}
	}
	return false
}

func (c *Client) rdapIP(ctx context.Context, ip string) (*RDAPNetwork, error) {
	var r struct {
		Handle       string       `json:"handle"`
		Name         string       `json:"name"`
		Type         string       `json:"type"`
		Country      string       `json:"country"`
		StartAddress string       `json:"startAddress"`
		EndAddress   string       `json:"endAddress"`
		Entities     []rdapEntity `json:"entities"`
	}
	if _, err := c.HTTP.GetJSON(ctx, c.rdap()+"/ip/"+ip, map[string]string{"Accept": "application/rdap+json"}, &r); err != nil {
		return nil, err
	}
	n := &RDAPNetwork{Name: r.Name, Handle: r.Handle, Country: r.Country, Type: r.Type, Orgs: []string{}, Abuse: []string{}}
	if r.StartAddress != "" {
		n.Range = r.StartAddress + " - " + r.EndAddress
	}
	seen := map[string]bool{}
	walkEntities(r.Entities, func(e rdapEntity) {
		name, email := e.vcard()
		if hasRole(e, "abuse") && email != "" && !seen["a"+email] {
			seen["a"+email] = true
			n.Abuse = append(n.Abuse, email)
		}
		if (hasRole(e, "registrant") || hasRole(e, "administrative")) && name != "" && !seen["o"+name] {
			seen["o"+name] = true
			n.Orgs = append(n.Orgs, name)
		}
	})
	return n, nil
}
