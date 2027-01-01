package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	nanoSelf = "nano_1ipx847tk8o46pwxt5qjdbncjqcbwcc1rrmqnkztrfjy5k7z4imsrata9est"
	nanoBurn = "nano_1111111111111111111111111111111111111111111111111111hifc8npp"
	nanoA    = "nano_1uonmabwyu774xyukxcnriyhnpc3oemog4cbkmdgi4wrr95uooh6m4x8b8eo"
	nanoB    = "nano_3jrwstf4qqaxps36py6ripnhqpjbjrfu14apdedk37uj51oic4g94qcabf1i"
)

func TestNanoAddress(t *testing.T) {
	for _, a := range []string{nanoSelf, nanoBurn, nanoA, nanoB, "xrb_1111111111111111111111111111111111111111111111111111hifc8npp"} {
		if !isNanoAddress(a) || DetectChain(a) != "xno" {
			t.Errorf("%s not detected as Nano", a)
		}
	}
	for _, a := range []string{
		nanoSelf[:len(nanoSelf)-1] + "u",                                    // checksum off by one character
		"nano_1111111111111111111111111111111111111111111111111111hifc8np",  // one character short
		"nano_2111111111111111111111111111111111111111111111111111hifc8npp", // first character must be 1 or 3
		"nano_1111111111111111111111111111111111111111111111111111hifc8np0", // 0 is not in the alphabet
		"ban_1111111111111111111111111111111111111111111111111111hifc8npp",
	} {
		if isNanoAddress(a) || DetectChain(a) == "xno" {
			t.Errorf("%s accepted", a)
		}
	}
}

// nanoNode answers RPC actions from a map of action to reply.
func nanoNode(t *testing.T, replies func(q map[string]string) string) func() {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method %s", r.Method)
		}
		var q map[string]string
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Errorf("body: %v", err)
		}
		fmt.Fprint(w, replies(q))
	}))
	old := NanoRPC
	NanoRPC = ts.URL
	return func() { NanoRPC = old; ts.Close() }
}

func TestNanoBalance(t *testing.T) {
	defer nanoNode(t, func(q map[string]string) string {
		switch q["action"] {
		case "account_balance":
			return `{"balance":"1500000000000000000000000000000","pending":"2000000000000000000000000000","receivable":"2000000000000000000000000000"}`
		case "account_info":
			return `{"block_count":"7","balance":"1500000000000000000000000000000"}`
		}
		return `{"error":"unexpected"}`
	})()
	res, err := Crypto(context.Background(), flowClient(t), nanoSelf)
	if err != nil {
		t.Fatal(err)
	}
	if res.Chain != "xno" || res.Unit != "XNO" || res.Balance != 1.5 || res.Receivable != 0.002 || res.Transactions != 7 || res.Error != "" {
		t.Fatalf("%+v", res)
	}
	if !strings.HasSuffix(res.Explorers["Nanexplorer"], nanoSelf) {
		t.Fatalf("explorers %v", res.Explorers)
	}
}

func TestNanoBalanceUnopenedAccount(t *testing.T) {
	// Funds sent to an account that has not received them yet: no blocks, and
	// the node answers account_info with "Account not found".
	defer nanoNode(t, func(q map[string]string) string {
		if q["action"] == "account_balance" {
			return `{"balance":"0","pending":"1000000000000000000000000000000"}`
		}
		return `{"error":"Account not found"}`
	})()
	res, err := Crypto(context.Background(), flowClient(t), nanoBurn)
	if err != nil {
		t.Fatal(err)
	}
	if res.Error != "" || res.Balance != 0 || res.Receivable != 1 || res.Transactions != 0 {
		t.Fatalf("%+v", res)
	}
}

func TestNanoBalanceNodeError(t *testing.T) {
	defer nanoNode(t, func(map[string]string) string { return `{"error":"Action account_balance not allowed"}` })()
	res, err := Crypto(context.Background(), flowClient(t), nanoSelf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Error, "not allowed") {
		t.Fatalf("error not surfaced: %+v", res)
	}
}

func TestNanoFlows(t *testing.T) {
	var heads []string
	defer nanoNode(t, func(q map[string]string) string {
		if q["action"] != "account_history" || q["account"] != nanoSelf {
			t.Errorf("query %v", q)
		}
		heads = append(heads, q["head"])
		if q["head"] == "" {
			// A full first page: 98 dust receives from B, then two sends to A.
			h := []string{}
			for i := 0; i < nanoHistoryPage-2; i++ {
				h = append(h, fmt.Sprintf(`{"type":"receive","account":%q,"amount":"1000000000000000000000000","local_timestamp":"%d"}`, nanoB, 1700000000+i))
			}
			h = append(h,
				fmt.Sprintf(`{"type":"send","account":%q,"amount":"1000000000000000000000000000000","local_timestamp":"1710000000"}`, nanoA),
				fmt.Sprintf(`{"type":"send","account":%q,"amount":"250000000000000000000000000000","local_timestamp":"1720000000"}`, nanoA))
			return `{"history":[` + strings.Join(h, ",") + `],"previous":"ABC"}`
		}
		// Second page: the open block's receive, and a self-send, which is not a counterparty.
		return fmt.Sprintf(`{"history":[{"type":"receive","account":%q,"amount":"3000000000000000000000000000000","local_timestamp":"0"},
		  {"type":"send","account":%q,"amount":"1","local_timestamp":"1690000000"}]}`, nanoA, nanoSelf)
	})()
	f, err := FetchWalletFlows(context.Background(), flowClient(t), nanoSelf)
	if err != nil {
		t.Fatal(err)
	}
	if len(heads) != 2 || heads[1] != "ABC" {
		t.Fatalf("paging heads %q", heads)
	}
	if f.Chain != "xno" || f.TxsScanned != nanoHistoryPage+2 || f.Truncated || len(f.Counterparties) != 2 {
		t.Fatalf("%+v", f)
	}
	a, b := cp(f, nanoA), cp(f, nanoB)
	if a == nil || a.Sent["XNO"] != 1.25 || a.Received["XNO"] != 3 || a.Txs != 3 {
		t.Fatalf("A %+v", a)
	}
	if a.First != "2024-03-09T16:00:00Z" || a.Last != "2024-07-03T09:46:40Z" {
		t.Fatalf("A dates %s .. %s", a.First, a.Last)
	}
	if b == nil || b.Received["XNO"] != 0.000098 || b.Txs != nanoHistoryPage-2 {
		t.Fatalf("B %+v", b)
	}
}

func TestNanoFlowsUnopenedAccount(t *testing.T) {
	defer nanoNode(t, func(map[string]string) string { return `{"error":"Account not found"}` })()
	f, err := FetchWalletFlows(context.Background(), flowClient(t), nanoBurn)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Counterparties) != 0 || f.TxsScanned != 0 {
		t.Fatalf("%+v", f)
	}
}
