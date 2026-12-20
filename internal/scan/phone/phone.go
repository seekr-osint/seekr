// Package phone parses phone numbers and derives offline information
// (country, carrier, line type, time zones) from libphonenumber metadata.
package phone

import (
	"net/url"
	"sort"
	"strings"

	"github.com/nyaruka/phonenumbers"
)

// Link is a place to continue the investigation of a number.
type Link struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	// Note explains what the link does (e.g. that it opens a chat).
	Note string `json:"note,omitempty"`
}

// Result of a phone number lookup.
type Result struct {
	Input         string   `json:"input"`
	Valid         bool     `json:"valid"`
	Possible      bool     `json:"possible"`
	E164          string   `json:"e164,omitempty"`
	International string   `json:"international,omitempty"`
	National      string   `json:"national,omitempty"`
	CountryCode   int      `json:"country_code,omitempty"`
	Region        string   `json:"region,omitempty"`
	Location      string   `json:"location,omitempty"`
	Carrier       string   `json:"carrier,omitempty"`
	LineType      string   `json:"line_type,omitempty"`
	TimeZones     []string `json:"time_zones,omitempty"`
	Links         []Link   `json:"links"`
	Error         string   `json:"error,omitempty"`
}

var lineTypes = map[phonenumbers.PhoneNumberType]string{
	phonenumbers.FIXED_LINE:           "fixed line",
	phonenumbers.MOBILE:               "mobile",
	phonenumbers.FIXED_LINE_OR_MOBILE: "fixed line or mobile",
	phonenumbers.TOLL_FREE:            "toll free",
	phonenumbers.PREMIUM_RATE:         "premium rate",
	phonenumbers.SHARED_COST:          "shared cost",
	phonenumbers.VOIP:                 "VoIP",
	phonenumbers.PERSONAL_NUMBER:      "personal number",
	phonenumbers.PAGER:                "pager",
	phonenumbers.UAN:                  "UAN",
	phonenumbers.VOICEMAIL:            "voicemail",
}

// Lookup parses number. defaultRegion (ISO 3166 alpha-2, e.g. "DE") is used
// for numbers without a leading +.
func Lookup(number, defaultRegion string) Result {
	res := Result{Input: number, Links: []Link{}}
	n := strings.TrimSpace(number)
	if strings.HasPrefix(n, "00") {
		n = "+" + n[2:]
	}
	region := strings.ToUpper(defaultRegion)
	parsed, err := phonenumbers.Parse(n, region)
	if err != nil && !strings.HasPrefix(n, "+") {
		// Many stored numbers simply lack the leading +.
		if p2, err2 := phonenumbers.Parse("+"+n, ""); err2 == nil && phonenumbers.IsValidNumber(p2) {
			parsed, err = p2, nil
		}
	}
	if err != nil {
		res.Error = explainParseError(err, region)
		return res
	}
	if !phonenumbers.IsValidNumber(parsed) && !strings.HasPrefix(n, "+") {
		if p2, err2 := phonenumbers.Parse("+"+n, ""); err2 == nil && phonenumbers.IsValidNumber(p2) {
			parsed = p2
		}
	}
	res.Valid = phonenumbers.IsValidNumber(parsed)
	res.Possible = phonenumbers.IsPossibleNumber(parsed)
	res.CountryCode = int(parsed.GetCountryCode())
	res.Region = phonenumbers.GetRegionCodeForNumber(parsed)
	res.E164 = phonenumbers.Format(parsed, phonenumbers.E164)
	res.International = phonenumbers.Format(parsed, phonenumbers.INTERNATIONAL)
	res.National = phonenumbers.Format(parsed, phonenumbers.NATIONAL)
	if !res.Valid {
		return res
	}
	res.LineType = lineTypes[phonenumbers.GetNumberType(parsed)]
	if c, err := phonenumbers.GetCarrierForNumber(parsed, "en"); err == nil {
		res.Carrier = c
	}
	if g, err := phonenumbers.GetGeocodingForNumber(parsed, "en"); err == nil {
		res.Location = g
	}
	if tz, err := phonenumbers.GetTimezonesForNumber(parsed); err == nil {
		for _, z := range tz {
			if z != "Etc/Unknown" {
				res.TimeZones = append(res.TimeZones, z)
			}
		}
	}
	res.Links = links(res)
	return res
}

func links(r Result) []Link {
	digits := strings.TrimPrefix(r.E164, "+")
	q := url.QueryEscape
	l := []Link{
		{Name: "WhatsApp", URL: "https://wa.me/" + digits, Note: "Opens a chat if the number is registered"},
		{Name: "Telegram", URL: "https://t.me/" + r.E164, Note: "Shows the profile if the number is public"},
		{Name: "Viber", URL: "viber://chat?number=%2B" + digits, Note: "Requires the Viber app"},
		{Name: "Signal", URL: "https://signal.me/#p/" + r.E164, Note: "Requires the Signal app"},
		{Name: "Web search", URL: "https://duckduckgo.com/?q=" + q(`"`+r.International+`" OR "`+r.National+`" OR "`+digits+`"`)},
		{Name: "Sync.ME", URL: "https://sync.me/search/?number=" + q(digits)},
		{Name: "Spy Dialer", URL: "https://spydialer.com"},
	}
	switch r.Region {
	case "US", "CA":
		l = append(l,
			Link{Name: "Whitepages", URL: "https://www.whitepages.com/phone/" + digits},
			Link{Name: "FastPeopleSearch", URL: "https://www.fastpeoplesearch.com/" + digits},
			Link{Name: "CallerIDTest", URL: "https://calleridtest.com"},
		)
	case "DE":
		l = append(l, Link{Name: "Das Örtliche (reverse)", URL: "https://www.dasoertliche.de/rueckwaertssuche/?ph=" + q(strings.ReplaceAll(r.National, " ", ""))})
	case "GB":
		l = append(l, Link{Name: "192.com", URL: "https://www.192.com"})
	case "FR":
		l = append(l, Link{Name: "118000.fr (reverse)", URL: "https://annuaire-inverse.118000.fr"})
	case "IT":
		l = append(l, Link{Name: "Pagine Bianche (reverse)", URL: "https://www.paginebianche.it/cerca-da-numero?qs=" + q(strings.ReplaceAll(r.National, " ", ""))})
	case "SE":
		l = append(l, Link{Name: "Ratsit", URL: "https://www.ratsit.se"})
	}
	return l
}

// Region is a country or territory with its calling code.
type Region struct {
	Code        string `json:"code"` // ISO 3166-1 alpha-2, e.g. "DE"
	CallingCode int    `json:"calling_code"`
}

// Regions lists the regions numbers can be parsed for, by code.
func Regions() []Region {
	out := []Region{}
	for code := range phonenumbers.GetSupportedRegions() {
		out = append(out, Region{Code: code, CallingCode: phonenumbers.GetCountryCodeForRegion(code)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// explainParseError says what to change when a number cannot be parsed.
func explainParseError(err error, region string) string {
	switch err {
	case phonenumbers.ErrInvalidCountryCode:
		if region == "" {
			return "No country code. Write the number with + and its country code (e.g. +49 30 1234567), or choose the country for local numbers."
		}
		return "Unknown country code. Write the number with + and its country code, e.g. +49 30 1234567."
	case phonenumbers.ErrNotANumber:
		return "This does not look like a phone number."
	case phonenumbers.ErrTooShortNSN, phonenumbers.ErrTooShortAfterIDD:
		return "The number is too short."
	case phonenumbers.ErrNumTooLong:
		return "The number is too long."
	}
	return err.Error()
}
