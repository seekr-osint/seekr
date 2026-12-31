package main

import (
	"context"
	"flag"
	"io"
	"slices"
	"testing"

	"github.com/seekr-osint/seekr/internal/config"
	"github.com/seekr-osint/seekr/internal/store"
)

func TestParseArgs(t *testing.T) {
	for _, c := range []struct {
		args []string
		pos  []string
		json bool
		only string
	}{
		{[]string{"john"}, []string{"john"}, false, ""},
		{[]string{"-json", "john"}, []string{"john"}, true, ""},
		{[]string{"john", "-json"}, []string{"john"}, true, ""},
		{[]string{"-services", "GitHub", "john", "--json"}, []string{"john"}, true, "GitHub"},
		{[]string{"john", "-services=GitHub"}, []string{"john"}, false, "GitHub"},
		{[]string{"-json", "--", "-john"}, []string{"-john"}, true, ""},
		{[]string{"a", "-json", "b"}, []string{"a", "b"}, true, ""},
		{nil, nil, false, ""},
	} {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		json := fs.Bool("json", false, "")
		only := fs.String("services", "", "")
		pos, err := parseArgs(fs, c.args)
		if err != nil || !slices.Equal(pos, c.pos) || *json != c.json || *only != c.only {
			t.Errorf("%q: pos %q json %v services %q err %v", c.args, pos, *json, *only, err)
		}
	}
}

// A misplaced --read-only once created a token with full access.
func TestTokenCreateReadOnly(t *testing.T) {
	t.Setenv("SEEKR_CONFIG_DIR", t.TempDir())
	t.Setenv("SEEKR_DATA_DIR", t.TempDir())
	for _, args := range [][]string{
		{"create", "--read-only", "before"},
		{"create", "after", "--read-only"},
		{"create", "full"},
	} {
		if err := tokenCmd(args); err != nil {
			t.Fatalf("%q: %v", args, err)
		}
	}
	for _, args := range [][]string{nil, {"create"}, {"create", "--read-only"}, {"create", "a", "b"}} {
		if tokenCmd(args) == nil {
			t.Errorf("%q: expected an error", args)
		}
	}
	st, _, err := openStore(config.Default(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tokens, err := st.ListAPITokens(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, tok := range tokens {
		got[tok.Name] = tok.Scope
	}
	if len(got) != 3 || got["before"] != store.ScopeRead || got["after"] != store.ScopeRead || got["full"] != store.ScopeWrite {
		t.Errorf("tokens: %v", got)
	}
}
