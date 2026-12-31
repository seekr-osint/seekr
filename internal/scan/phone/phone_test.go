package phone

import "testing"

func TestLookup(t *testing.T) {
	r := Lookup("+49 30 901820", "")
	if !r.Valid || r.Region != "DE" || r.E164 != "+4930901820" || r.LineType != "fixed line" || r.Location != "Berlin" {
		t.Fatalf("unexpected result: %+v", r)
	}
	if len(r.TimeZones) == 0 || r.TimeZones[0] != "Europe/Berlin" {
		t.Errorf("time zones: %v", r.TimeZones)
	}
	if len(r.Links) == 0 {
		t.Error("expected links")
	}

	// Missing "+" and "00" prefixes are handled.
	for _, in := range []string{"4930901820", "004930901820"} {
		if r := Lookup(in, ""); !r.Valid || r.E164 != "+4930901820" {
			t.Errorf("%s: %+v", in, r)
		}
	}
	// National format with default region.
	if r := Lookup("030 901820", "de"); !r.Valid || r.E164 != "+4930901820" {
		t.Errorf("national: %+v", r)
	}
	if r := Lookup("+1 650-253-0000", ""); !r.Valid || r.Region != "US" {
		t.Errorf("US: %+v", r)
	}
	if r := Lookup("hello", ""); r.Valid || r.Error == "" {
		t.Errorf("garbage should fail: %+v", r)
	}
	if r := Lookup("+49 123", ""); r.Valid {
		t.Errorf("short number should be invalid: %+v", r)
	}
}

// A crafted number made the phone library panic (GHSA-374v-j3m9-frpm).
func TestCraftedNumber(t *testing.T) {
	for _, s := range []string{"5;phone-context=+1;tel:x", "+5;phone-context=+1;tel:x"} {
		if res := Lookup(s, "DE"); res.Valid {
			t.Errorf("%q should not be valid: %+v", s, res)
		}
	}
}
