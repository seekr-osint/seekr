package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/scan/tools"
	"github.com/seekr-osint/seekr/internal/store"
)

func TestWalletTransactionLinks(t *testing.T) {
	self := "0x1111111111111111111111111111111111111111"
	other := "0x2222222222222222222222222222222222222222"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/balance"):
			fmt.Fprint(w, `{"final_balance":1000000000000000000,"total_received":3000000000000000000,"total_sent":2000000000000000000,"final_n_tx":3}`)
		case strings.HasSuffix(r.URL.Path, "/transactions"):
			fmt.Fprintf(w, `{"items":[{"from":{"hash":%q},"to":{"hash":%q},"value":"2000000000000000000","timestamp":"2024-03-01T00:00:00Z"}],"next_page_params":null}`, self, other)
		case strings.HasSuffix(r.URL.Path, "/token-transfers"):
			fmt.Fprint(w, `{"items":[],"next_page_params":null}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer ts.Close()
	oldBC, oldBS := tools.BlockCypherAPI, tools.BlockscoutAPI
	tools.BlockCypherAPI, tools.BlockscoutAPI = ts.URL, ts.URL
	defer func() { tools.BlockCypherAPI, tools.BlockscoutAPI = oldBC, oldBS }()

	e := newEnv(t, nil)
	var alice, bob store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Alice"}, &alice)
	e.do("POST", "/api/people", map[string]any{"name": "Bob"}, &bob)
	var wallet store.Item
	if c := e.do("POST", "/api/people/"+alice.ID+"/items", map[string]any{"kind": "crypto", "value": self}, &wallet); c != 201 {
		t.Fatalf("create wallet: %d", c)
	}
	e.do("POST", "/api/people/"+bob.ID+"/items", map[string]any{"kind": "crypto", "value": strings.ToUpper(other[:2]) + other[2:]}, nil)

	// Before the lookup nothing connects them.
	var sug []store.LinkSuggestion
	e.do("GET", "/api/people/"+alice.ID+"/suggestions", nil, &sug)
	if len(sug) != 0 {
		t.Fatalf("suggestions before lookup: %+v", sug)
	}

	var looked store.Item
	if c := e.do("POST", "/api/items/"+wallet.ID+"/lookup", nil, &looked); c != 200 {
		t.Fatalf("lookup: %d", c)
	}
	lk, _ := looked.Data["lookup"].(map[string]any)
	flows, _ := lk["flows"].(map[string]any)
	if w, _ := lk["wallet"].(map[string]any); w["balance"] != 1.0 || flows == nil {
		t.Fatalf("stored lookup: %v", lk)
	}

	e.do("GET", "/api/people/"+bob.ID+"/suggestions", nil, &sug)
	if len(sug) != 1 || sug[0].PersonID != alice.ID || !strings.Contains(sug[0].Reasons[0], "1 transaction between wallets") {
		t.Fatalf("suggestions: %+v", sug)
	}

	var graph struct {
		Edges []GraphEdge `json:"edges"`
	}
	e.do("GET", "/api/graph", nil, &graph)
	found := false
	for _, ed := range graph.Edges {
		if ed.Type == "transaction" && ed.Label == "1 transaction" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no transaction edge: %+v", graph.Edges)
	}

	var owners []store.WalletOwner
	if c := e.do("POST", "/api/tools/crypto-owners", map[string]any{"addresses": []string{other, "0xnobody"}}, &owners); c != 200 || len(owners) != 1 || owners[0].PersonName != "Bob" {
		t.Fatalf("owners: %d %+v", c, owners)
	}
}
