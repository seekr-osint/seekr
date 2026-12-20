package netintel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

func offlineResolver() *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return nil, errors.New("offline")
	}}
}

func TestNormalizeDomain(t *testing.T) {
	cases := map[string]string{
		"Example.COM":                  "example.com",
		"https://sub.example.org/path": "sub.example.org",
		"example.net.":                 "example.net",
	}
	for in, want := range cases {
		got, ok := NormalizeDomain(in)
		if !ok || got != want {
			t.Errorf("NormalizeDomain(%q) = %q %v", in, got, ok)
		}
	}
	for _, bad := range []string{"", "localhost", "exa mple.com", "-bad.com"} {
		if _, ok := NormalizeDomain(bad); ok {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestLookupIP(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/geo/8.8.8.8", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"success":true,"country":"United States","country_code":"US","city":"Mountain View",
			"latitude":37.4,"longitude":-122.1,"connection":{"asn":15169,"org":"Google LLC"},"timezone":{"id":"America/Los_Angeles"}}`)
	})
	mux.HandleFunc("/ip/8.8.8.8", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"handle":"NET-8-8-8-0-2","name":"GOGL","startAddress":"8.8.8.0","endAddress":"8.8.8.255",
			"entities":[{"roles":["registrant"],"vcardArray":["vcard",[["fn",{},"text","Google LLC"]]],
			"entities":[{"roles":["abuse"],"vcardArray":["vcard",[["email",{},"text","network-abuse@google.com"]]]}]}]}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	hc, _ := httpx.New(httpx.Options{})
	c := &Client{HTTP: hc, Resolver: offlineResolver(), GeoURL: srv.URL + "/geo/%s", RDAPURL: srv.URL}

	r := c.LookupIP(context.Background(), " 8.8.8.8 ")
	if !r.Valid || r.Private || r.Version != 4 {
		t.Fatalf("basics: %+v", r)
	}
	if r.Geo == nil || r.Geo.City != "Mountain View" || r.Geo.ASN != 15169 {
		t.Errorf("geo: %+v", r.Geo)
	}
	if r.Network == nil || r.Network.Name != "GOGL" || len(r.Network.Orgs) != 1 || r.Network.Abuse[0] != "network-abuse@google.com" {
		t.Errorf("rdap: %+v", r.Network)
	}

	p := c.LookupIP(context.Background(), "192.168.1.10")
	if !p.Private || p.Geo != nil {
		t.Errorf("private IP should not be geolocated: %+v", p)
	}
	if v := c.LookupIP(context.Background(), "999.1.1.1"); v.Valid {
		t.Errorf("invalid IP accepted")
	}
	if v := c.LookupIP(context.Background(), "2001:db8::1"); !v.Valid || v.Version != 6 {
		t.Errorf("ipv6: %+v", v)
	}
}

func TestLookupDomain(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/domain/example.com", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":["active"],"events":[{"eventAction":"registration","eventDate":"1995-08-14T04:00:00Z"},
			{"eventAction":"expiration","eventDate":"2030-08-13T04:00:00Z"}],
			"nameservers":[{"ldhName":"A.IANA-SERVERS.NET"}],
			"entities":[{"roles":["registrar"],"vcardArray":["vcard",[["fn",{},"text","RESERVED-IANA"]]]}]}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name_value":"www.example.com\n*.example.com"},{"name_value":"mail.example.com"},{"name_value":"example.com"},{"name_value":"evil.com"}]`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	hc, _ := httpx.New(httpx.Options{})
	c := &Client{HTTP: hc, Resolver: offlineResolver(), RDAPURL: srv.URL, CrtshURL: srv.URL}

	r := c.LookupDomain(context.Background(), "https://Example.com/", true)
	if !r.Valid || r.Domain != "example.com" {
		t.Fatalf("basics: %+v", r)
	}
	if r.Registration == nil || r.Registration.Registrar != "RESERVED-IANA" || r.Registration.Created == "" || r.Registration.Nameservers[0] != "a.iana-servers.net" {
		t.Errorf("registration: %+v", r.Registration)
	}
	if fmt.Sprint(r.Subdomains) != "[mail.example.com www.example.com]" {
		t.Errorf("subdomains: %v", r.Subdomains)
	}
}

func TestWhoisRejectsGarbage(t *testing.T) {
	c := &Client{WhoisFunc: func(ctx context.Context, q string) (string, error) { return "record for " + q, nil }}
	if _, err := c.Whois(context.Background(), "not a domain"); err == nil {
		t.Error("expected error")
	}
	if s, err := c.Whois(context.Background(), "HTTPS://Example.com/x"); err != nil || s != "record for example.com" {
		t.Errorf("got %q %v", s, err)
	}
}
