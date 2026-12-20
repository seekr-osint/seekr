package tools

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

const (
	btcSelf  = "bc1qselfselfselfselfselfselfselfselfself0"
	btcAlice = "bc1qalicealicealicealicealicealicealice00"
	btcBob   = "bc1qbobbobbobbobbobbobbobbobbobbobbobbob0"
)

func flowClient(t *testing.T) *httpx.Client {
	t.Helper()
	hc, _ := httpx.New(httpx.Options{Timeout: 5 * time.Second})
	return hc
}

func cp(f *WalletFlows, addr string) *Counterparty {
	for i := range f.Counterparties {
		if strings.EqualFold(f.Counterparties[i].Address, addr) {
			return &f.Counterparties[i]
		}
	}
	return nil
}

func TestBitcoinFlows(t *testing.T) {
	// A payment with 30 inputs from different addresses (a CoinJoin) says
	// nothing about who paid, so it is skipped.
	var batch []string
	for i := 0; i < 30; i++ {
		batch = append(batch, fmt.Sprintf(`{"prevout":{"scriptpubkey_address":"bc1qbatch%02d","value":1000}}`, i))
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/address/"+btcSelf+"/txs" {
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		fmt.Fprintf(w, `[
		 {"txid":"t1","status":{"confirmed":true,"block_time":1700000000},
		  "vin":[{"prevout":{"scriptpubkey_address":%q,"value":60000000}}],
		  "vout":[{"scriptpubkey_address":%q,"value":50000000},{"scriptpubkey_address":%q,"value":9990000}]},
		 {"txid":"t2","status":{"confirmed":true,"block_time":1600000000},
		  "vin":[{"prevout":{"scriptpubkey_address":%q,"value":20000000}}],
		  "vout":[{"scriptpubkey_address":%q,"value":15000000},{"scriptpubkey_address":%q,"value":4990000}]},
		 {"txid":"t3","status":{"confirmed":true,"block_time":1500000000},
		  "vin":[{"prevout":{"scriptpubkey_address":%q,"value":40000000}}],
		  "vout":[{"scriptpubkey_address":%q,"value":30000000}]},
		 {"txid":"t4","status":{"confirmed":true,"block_time":1400000000},
		  "vin":[%s],
		  "vout":[{"scriptpubkey_address":%q,"value":29000}]}
		]`, btcSelf, btcAlice, btcSelf, btcBob, btcSelf, btcBob, btcAlice, btcSelf, strings.Join(batch, ","), btcSelf)
	}))
	defer ts.Close()
	old := MempoolAPI
	MempoolAPI = ts.URL
	defer func() { MempoolAPI = old }()

	f, err := FetchWalletFlows(context.Background(), flowClient(t), btcSelf)
	if err != nil {
		t.Fatal(err)
	}
	if f.Chain != "btc" || f.TxsScanned != 4 || f.SkippedLarge != 1 || f.Truncated {
		t.Fatalf("summary: %+v", f)
	}
	a := cp(f, btcAlice)
	if a == nil || a.Txs != 2 || a.Sent["BTC"] != 0.5 || a.Received["BTC"] != 0.3 {
		t.Fatalf("alice: %+v", a)
	}
	if a.First != "2017-07-14T02:40:00Z" || a.Last != "2023-11-14T22:13:20Z" {
		t.Fatalf("alice dates: %s .. %s", a.First, a.Last)
	}
	// Bob paid the wallet; the change back to Bob is not counted as a payment.
	b := cp(f, btcBob)
	if b == nil || b.Txs != 1 || b.Received["BTC"] != 0.15 || len(b.Sent) != 0 {
		t.Fatalf("bob: %+v", b)
	}
	if cp(f, btcSelf) != nil || cp(f, "bc1qbatch00") != nil {
		t.Fatal("self or batch outputs listed as counterparties")
	}
}

func TestEthereumFlows(t *testing.T) {
	self := "0x1111111111111111111111111111111111111111"
	alice := "0xAAAAaaaaAAAAaaaaAAAAaaaaAAAAaaaaAAAAaaaa"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/transactions") && r.URL.Query().Get("block_number") == "":
			fmt.Fprintf(w, `{"items":[
			  {"from":{"hash":%q},"to":{"hash":%q},"value":"1500000000000000000","timestamp":"2024-01-02T00:00:00Z"},
			  {"from":{"hash":%q},"to":{"hash":"0xcontract"},"value":"0","timestamp":"2024-01-03T00:00:00Z"}
			],"next_page_params":{"block_number":5,"index":1}}`, strings.ToUpper(self[:2])+self[2:], alice, self)
		case strings.HasSuffix(r.URL.Path, "/transactions"):
			fmt.Fprintf(w, `{"items":[{"from":{"hash":%q},"to":{"hash":%q},"value":"250000000000000000","timestamp":"2023-05-01T00:00:00Z"}],"next_page_params":null}`, alice, self)
		case strings.HasSuffix(r.URL.Path, "/token-transfers"):
			if r.URL.Query().Get("type") != "ERC-20" {
				t.Errorf("token transfers without type filter: %s", r.URL.RawQuery)
			}
			fmt.Fprintf(w, `{"items":[{"from":{"hash":%q},"to":{"hash":%q},"total":{"value":"2500000","decimals":"6"},"token":{"symbol":"USDT"},"timestamp":"2024-02-01T00:00:00Z"}],"next_page_params":null}`, self, alice)
		default:
			w.WriteHeader(404)
		}
	}))
	defer ts.Close()
	old := BlockscoutAPI
	BlockscoutAPI = ts.URL
	defer func() { BlockscoutAPI = old }()

	f, err := FetchWalletFlows(context.Background(), flowClient(t), self)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Counterparties) != 1 {
		t.Fatalf("counterparties: %+v", f.Counterparties)
	}
	a := f.Counterparties[0]
	if !strings.EqualFold(a.Address, alice) || a.Txs != 3 || a.Sent["ETH"] != 1.5 || a.Received["ETH"] != 0.25 || a.Sent["USDT"] != 2.5 {
		t.Fatalf("alice: %+v", a)
	}
	if a.First != "2023-05-01T00:00:00Z" || a.Last != "2024-02-01T00:00:00Z" {
		t.Fatalf("dates %s .. %s", a.First, a.Last)
	}
}

func TestDogecoinFlows(t *testing.T) {
	self := "DSelfSelfSelfSelfSelfSelfSelfSelf1"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"final_n_tx":60,"txs":[{"confirmed":"2021-05-08T10:00:00Z",
		  "inputs":[{"addresses":["DPayerPayerPayerPayerPayerPayerPa"]}],
		  "outputs":[{"addresses":[%q],"value":420000000000}]}]}`, self)
	}))
	defer ts.Close()
	old := BlockCypherAPI
	BlockCypherAPI = ts.URL
	defer func() { BlockCypherAPI = old }()
	f, err := blockcypherFlows(context.Background(), flowClient(t), self, "doge", "DOGE")
	if err != nil {
		t.Fatal(err)
	}
	if !f.Truncated || len(f.Counterparties) != 1 || f.Counterparties[0].Received["DOGE"] != 4200 {
		t.Fatalf("%+v", f)
	}
}

func TestFlowsRejectUnknownAndMonero(t *testing.T) {
	if _, err := FetchWalletFlows(context.Background(), flowClient(t), "not-a-wallet"); err == nil {
		t.Fatal("accepted unknown address")
	}
	xmr := "4" + strings.Repeat("A", 94)
	if _, err := FetchWalletFlows(context.Background(), flowClient(t), xmr); err == nil || !strings.Contains(err.Error(), "private") {
		t.Fatalf("monero: %v", err)
	}
}
