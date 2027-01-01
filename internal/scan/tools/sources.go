package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// --- crypto ---------------------------------------------------------------------

// CryptoResult describes a cryptocurrency address.
type CryptoResult struct {
	Address       string            `json:"address"`
	Chain         string            `json:"chain"`
	Balance       float64           `json:"balance"`
	TotalReceived float64           `json:"total_received"`
	TotalSent     float64           `json:"total_sent"`
	Transactions  int               `json:"transactions"`
	Receivable    float64           `json:"receivable,omitempty"` // Nano: sent to the account, not yet received
	Unit          string            `json:"unit"`
	Explorers     map[string]string `json:"explorers"`
	Error         string            `json:"error,omitempty"`
}

var (
	btcRe  = regexp.MustCompile(`^(bc1[a-z0-9]{25,62}|[13][a-km-zA-HJ-NP-Z1-9]{25,34})$`)
	ethRe  = regexp.MustCompile(`^0x[0-9a-fA-F]{40}$`)
	ltcRe  = regexp.MustCompile(`^(ltc1[a-z0-9]{25,62}|[LM][a-km-zA-HJ-NP-Z1-9]{26,33})$`)
	dogeRe = regexp.MustCompile(`^D[5-9A-HJ-NP-U][1-9A-HJ-NP-Za-km-z]{32}$`)
	xmrRe  = regexp.MustCompile(`^[48][0-9AB][1-9A-HJ-NP-Za-km-z]{93}$`)
)

// DetectChain guesses the chain of an address.
func DetectChain(addr string) string {
	switch {
	case btcRe.MatchString(addr):
		return "btc"
	case ethRe.MatchString(addr):
		return "eth"
	case ltcRe.MatchString(addr):
		return "ltc"
	case dogeRe.MatchString(addr):
		return "doge"
	case xmrRe.MatchString(addr):
		return "xmr"
	case isNanoAddress(addr):
		return "xno"
	}
	return ""
}

// Crypto looks up an address on a public block explorer (BlockCypher).
func Crypto(ctx context.Context, hc *httpx.Client, addr string) (CryptoResult, error) {
	addr = strings.TrimSpace(addr)
	res := CryptoResult{Address: addr, Chain: DetectChain(addr), Explorers: map[string]string{}}
	switch res.Chain {
	case "btc":
		res.Unit = "BTC"
		res.Explorers["mempool.space"] = "https://mempool.space/address/" + addr
		res.Explorers["Blockchair"] = "https://blockchair.com/bitcoin/address/" + addr
	case "eth":
		res.Unit = "ETH"
		res.Explorers["Etherscan"] = "https://etherscan.io/address/" + addr
		res.Explorers["Blockchair"] = "https://blockchair.com/ethereum/address/" + addr
	case "ltc":
		res.Unit = "LTC"
		res.Explorers["Blockchair"] = "https://blockchair.com/litecoin/address/" + addr
	case "doge":
		res.Unit = "DOGE"
		res.Explorers["Blockchair"] = "https://blockchair.com/dogecoin/address/" + addr
	case "xmr":
		res.Unit = "XMR"
		res.Error = "Monero balances are private and cannot be looked up"
		return res, nil
	case "xno":
		res.Unit = "XNO"
		res.Explorers["Nanexplorer"] = "https://nanexplorer.com/nano/account/" + addr
		if err := nanoAccount(ctx, hc, &res); err != nil {
			res.Error = err.Error()
		}
		return res, nil
	default:
		return res, fmt.Errorf("unrecognized address; supported: Bitcoin, Ethereum, Litecoin, Dogecoin, Nano")
	}
	var bc struct {
		Balance       json.Number `json:"final_balance"`
		TotalReceived json.Number `json:"total_received"`
		TotalSent     json.Number `json:"total_sent"`
		NTx           int         `json:"final_n_tx"`
	}
	_, err := hc.GetJSON(ctx, BlockCypherAPI+"/"+res.Chain+"/main/addrs/"+url.PathEscape(addr)+"/balance", nil, &bc)
	if err != nil {
		res.Error = err.Error()
		return res, nil
	}
	div := 1e8
	if res.Chain == "eth" {
		div = 1e18
	}
	f := func(n json.Number) float64 { v, _ := n.Float64(); return v / div }
	res.Balance, res.TotalReceived, res.TotalSent, res.Transactions = f(bc.Balance), f(bc.TotalReceived), f(bc.TotalSent), bc.NTx
	return res, nil
}

// --- companies ------------------------------------------------------------------------

// Company is a registered legal entity.
type Company struct {
	Name         string `json:"name"`
	Jurisdiction string `json:"jurisdiction"`
	Number       string `json:"number"`
	Status       string `json:"status"`
	Address      string `json:"address"`
	Founded      string `json:"founded,omitempty"`
	Source       string `json:"source"`
	URL          string `json:"url"`
}

// CompanySearch searches GLEIF (no key needed) and, with a token,
// OpenCorporates.
func CompanySearch(ctx context.Context, hc *httpx.Client, q, openCorporatesToken string) ([]Company, map[string]string) {
	out := []Company{}
	errs := map[string]string{}
	var gleif struct {
		Data []struct {
			ID         string `json:"id"`
			Attributes struct {
				LEI    string `json:"lei"`
				Entity struct {
					LegalName struct {
						Name string `json:"name"`
					} `json:"legalName"`
					Jurisdiction string `json:"jurisdiction"`
					Status       string `json:"status"`
					CreationDate string `json:"creationDate"`
					LegalAddress struct {
						AddressLines []string `json:"addressLines"`
						City         string   `json:"city"`
						Country      string   `json:"country"`
						PostalCode   string   `json:"postalCode"`
					} `json:"legalAddress"`
					RegisteredAs string `json:"registeredAs"`
				} `json:"entity"`
			} `json:"attributes"`
		} `json:"data"`
	}
	u := "https://api.gleif.org/api/v1/lei-records?page[size]=15&filter[fulltext]=" + url.QueryEscape(q)
	if _, err := hc.GetJSON(ctx, u, map[string]string{"Accept": "application/vnd.api+json"}, &gleif); err != nil {
		errs["gleif"] = err.Error()
	}
	for _, d := range gleif.Data {
		e := d.Attributes.Entity
		addr := strings.Join(append(e.LegalAddress.AddressLines, strings.TrimSpace(e.LegalAddress.PostalCode+" "+e.LegalAddress.City), e.LegalAddress.Country), ", ")
		out = append(out, Company{
			Name: e.LegalName.Name, Jurisdiction: e.Jurisdiction, Number: firstNonEmpty(e.RegisteredAs, d.Attributes.LEI),
			Status: strings.ToLower(e.Status), Address: addr, Founded: strings.SplitN(e.CreationDate, "T", 2)[0],
			Source: "GLEIF (LEI " + d.Attributes.LEI + ")", URL: "https://search.gleif.org/#/record/" + d.Attributes.LEI,
		})
	}
	if openCorporatesToken != "" {
		var oc struct {
			Results struct {
				Companies []struct {
					Company struct {
						Name                    string `json:"name"`
						CompanyNumber           string `json:"company_number"`
						JurisdictionCode        string `json:"jurisdiction_code"`
						CurrentStatus           string `json:"current_status"`
						IncorporationDate       string `json:"incorporation_date"`
						RegisteredAddressInFull string `json:"registered_address_in_full"`
						OpencorporatesURL       string `json:"opencorporates_url"`
					} `json:"company"`
				} `json:"companies"`
			} `json:"results"`
		}
		u := "https://api.opencorporates.com/v0.4/companies/search?per_page=20&q=" + url.QueryEscape(q) + "&api_token=" + url.QueryEscape(openCorporatesToken)
		if _, err := hc.GetJSON(ctx, u, nil, &oc); err != nil {
			errs["opencorporates"] = strings.ReplaceAll(err.Error(), openCorporatesToken, "***")
		}
		for _, c := range oc.Results.Companies {
			x := c.Company
			out = append(out, Company{Name: x.Name, Jurisdiction: strings.ToUpper(x.JurisdictionCode), Number: x.CompanyNumber,
				Status: strings.ToLower(x.CurrentStatus), Address: x.RegisteredAddressInFull, Founded: x.IncorporationDate,
				Source: "OpenCorporates", URL: x.OpencorporatesURL})
		}
	} else {
		errs["opencorporates"] = "add an OpenCorporates API token in Settings to search it"
	}
	return out, errs
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// --- keyed integrations -----------------------------------------------------------------

// HIBPBreach is a breach from Have I Been Pwned.
type HIBPBreach struct {
	Name        string   `json:"Name"`
	Title       string   `json:"Title"`
	Domain      string   `json:"Domain"`
	BreachDate  string   `json:"BreachDate"`
	DataClasses []string `json:"DataClasses"`
	IsVerified  bool     `json:"IsVerified"`
}

// HIBP returns the breaches of an email address. A 404 means none.
func HIBP(ctx context.Context, hc *httpx.Client, key, email string) ([]HIBPBreach, error) {
	out := []HIBPBreach{}
	resp, err := hc.Get(ctx, "https://haveibeenpwned.com/api/v3/breachedaccount/"+url.PathEscape(email)+"?truncateResponse=false",
		map[string]string{"hibp-api-key": key, "User-Agent": "seekr", "Accept": "application/json"})
	if err != nil {
		return out, err
	}
	switch resp.StatusCode {
	case 200:
		err = json.Unmarshal(resp.Body, &out)
	case 404:
	default:
		err = fmt.Errorf("Have I Been Pwned returned HTTP %d", resp.StatusCode)
	}
	return out, err
}

// HunterVerification is Hunter's email verification result.
type HunterVerification struct {
	Status     string `json:"status"`
	Result     string `json:"result"`
	Score      int    `json:"score"`
	Disposable bool   `json:"disposable"`
	Webmail    bool   `json:"webmail"`
	AcceptAll  bool   `json:"accept_all"`
	Sources    []struct {
		Domain string `json:"domain"`
		URI    string `json:"uri"`
	} `json:"sources"`
}

// Hunter verifies an email address and lists public pages mentioning it.
func Hunter(ctx context.Context, hc *httpx.Client, key, email string) (*HunterVerification, error) {
	var r struct {
		Data HunterVerification `json:"data"`
	}
	_, err := hc.GetJSON(ctx, "https://api.hunter.io/v2/email-verifier?email="+url.QueryEscape(email)+"&api_key="+url.QueryEscape(key), nil, &r)
	if err != nil {
		return nil, fmt.Errorf("%s", strings.ReplaceAll(err.Error(), key, "***"))
	}
	return &r.Data, nil
}

// ShodanHost summarizes Shodan's data on an IP.
type ShodanHost struct {
	Ports     []int    `json:"ports"`
	Hostnames []string `json:"hostnames"`
	OS        string   `json:"os,omitempty"`
	Org       string   `json:"org,omitempty"`
	Vulns     []string `json:"vulns,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	LastSeen  string   `json:"last_update,omitempty"`
}

// Shodan returns open ports and services of an IP.
func Shodan(ctx context.Context, hc *httpx.Client, key, ip string) (*ShodanHost, error) {
	var h ShodanHost
	_, err := hc.GetJSON(ctx, "https://api.shodan.io/shodan/host/"+url.PathEscape(ip)+"?minify=true&key="+url.QueryEscape(key), nil, &h)
	if err != nil {
		return nil, fmt.Errorf("%s", strings.ReplaceAll(err.Error(), key, "***"))
	}
	return &h, nil
}

// CensysService is an open service seen by Censys.
type CensysService struct {
	Port        int    `json:"port"`
	ServiceName string `json:"service_name"`
	Transport   string `json:"transport_protocol"`
}

// Censys returns the services Censys saw on an IP.
func Censys(ctx context.Context, hc *httpx.Client, id, secret, ip string) ([]CensysService, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://search.censys.io/api/v2/hosts/"+url.PathEscape(ip), nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(id, secret)
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Censys returned HTTP %d", resp.StatusCode)
	}
	var r struct {
		Result struct {
			Services []CensysService `json:"services"`
		} `json:"result"`
	}
	err = json.Unmarshal(resp.Body, &r)
	return r.Result.Services, err
}

// IntelXRecord is a search hit on Intelligence X.
type IntelXRecord struct {
	Name   string `json:"name"`
	Date   string `json:"date"`
	Bucket string `json:"bucket"`
	Media  string `json:"media"`
	URL    string `json:"url"`
}

// IntelX searches leaks, pastes and darknet data on Intelligence X. host
// is 2.intelx.io for paid and free.intelx.io for free keys.
func IntelX(ctx context.Context, hc *httpx.Client, host, key, term string) ([]IntelXRecord, error) {
	if host == "" {
		host = "free.intelx.io"
	}
	body, _ := json.Marshal(map[string]any{"term": term, "maxresults": 50, "media": 0, "sort": 2, "terminate": []string{}, "timeout": 10})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+"/intelligent/search", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-key", key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Intelligence X returned HTTP %d", resp.StatusCode)
	}
	var started struct {
		ID     string `json:"id"`
		Status int    `json:"status"`
	}
	if err := json.Unmarshal(resp.Body, &started); err != nil || started.ID == "" {
		return nil, fmt.Errorf("unexpected response from Intelligence X")
	}
	out := []IntelXRecord{}
	for attempt := 0; attempt < 5; attempt++ {
		var res struct {
			Records []struct {
				Name     string `json:"name"`
				Date     string `json:"date"`
				Bucket   string `json:"bucketh"`
				MediaH   string `json:"mediah"`
				SystemID string `json:"systemid"`
			} `json:"records"`
			Status int `json:"status"`
		}
		r, err := hc.Get(ctx, "https://"+host+"/intelligent/search/result?limit=50&id="+url.QueryEscape(started.ID), map[string]string{"x-key": key})
		if err != nil {
			return out, err
		}
		if err := json.Unmarshal(r.Body, &res); err != nil {
			return out, err
		}
		for _, x := range res.Records {
			out = append(out, IntelXRecord{Name: x.Name, Date: x.Date, Bucket: x.Bucket, Media: x.MediaH,
				URL: "https://intelx.io/?did=" + x.SystemID})
		}
		// 0 = more results pending, 1 = done, 2 = search not found, 3 = no results yet
		if res.Status == 1 || res.Status == 2 {
			break
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return out, nil
}
