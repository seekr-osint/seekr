package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// Counterparty is an address a wallet exchanged funds with.
type Counterparty struct {
	Address string `json:"address"`
	// Sent and Received are amounts per unit (BTC, ETH, USDT, …) that the
	// wallet sent to or received from this address.
	Sent     map[string]float64 `json:"sent"`
	Received map[string]float64 `json:"received"`
	Txs      int                `json:"txs"`
	First    string             `json:"first,omitempty"`
	Last     string             `json:"last,omitempty"`
}

// WalletFlows summarizes a wallet's recent transactions by counterparty.
type WalletFlows struct {
	Address        string         `json:"address"`
	Chain          string         `json:"chain"`
	Source         string         `json:"source"`
	Counterparties []Counterparty `json:"counterparties"`
	TxsScanned     int            `json:"txs_scanned"`
	// Truncated is set when the wallet has more transactions than were read.
	Truncated bool `json:"truncated"`
	// SkippedLarge counts transactions with so many parties (exchange
	// batches, CoinJoins) that they say nothing about relationships.
	SkippedLarge int `json:"skipped_large"`
}

// Flow sources, replaceable in tests.
var (
	MempoolAPI     = "https://mempool.space/api"
	LitecoinAPI    = "https://litecoinspace.org/api"
	BlockscoutAPI  = "https://eth.blockscout.com/api/v2"
	BlockCypherAPI = "https://api.blockcypher.com/v1"
)

const (
	maxFlowPages        = 4
	maxPartiesPerTx     = 20
	maxCounterparties   = 300
	esploraFirstPageLen = 50
)

type flowBuilder struct {
	self string
	by   map[string]*Counterparty
	res  *WalletFlows
}

func newFlowBuilder(addr, chain, source string) *flowBuilder {
	return &flowBuilder{self: strings.ToLower(addr), by: map[string]*Counterparty{},
		res: &WalletFlows{Address: addr, Chain: chain, Source: source, Counterparties: []Counterparty{}}}
}

func (b *flowBuilder) isSelf(a string) bool { return strings.ToLower(a) == b.self }

// add records one transaction. parties maps counterparty addresses to the
// amount exchanged with each.
func (b *flowBuilder) add(sent bool, unit, when string, parties map[string]float64) {
	if len(parties) == 0 {
		return
	}
	if len(parties) > maxPartiesPerTx {
		b.res.SkippedLarge++
		return
	}
	for a, v := range parties {
		k := strings.ToLower(a)
		c := b.by[k]
		if c == nil {
			c = &Counterparty{Address: a, Sent: map[string]float64{}, Received: map[string]float64{}}
			b.by[k] = c
		}
		if sent {
			c.Sent[unit] += v
		} else {
			c.Received[unit] += v
		}
		c.Txs++
		if when != "" {
			if c.First == "" || when < c.First {
				c.First = when
			}
			if when > c.Last {
				c.Last = when
			}
		}
	}
}

func (b *flowBuilder) done() *WalletFlows {
	for _, c := range b.by {
		for k, v := range c.Sent {
			c.Sent[k] = roundAmount(v)
		}
		for k, v := range c.Received {
			c.Received[k] = roundAmount(v)
		}
		b.res.Counterparties = append(b.res.Counterparties, *c)
	}
	sort.Slice(b.res.Counterparties, func(i, j int) bool {
		a, c := b.res.Counterparties[i], b.res.Counterparties[j]
		if a.Txs != c.Txs {
			return a.Txs > c.Txs
		}
		return a.Address < c.Address
	})
	if len(b.res.Counterparties) > maxCounterparties {
		b.res.Counterparties = b.res.Counterparties[:maxCounterparties]
		b.res.Truncated = true
	}
	return b.res
}

func roundAmount(v float64) float64 { return math.Round(v*1e8) / 1e8 }

// FetchWalletFlows reads a wallet's recent transactions from public block
// explorers and groups them by counterparty.
func FetchWalletFlows(ctx context.Context, hc *httpx.Client, addr string) (*WalletFlows, error) {
	addr = strings.TrimSpace(addr)
	switch DetectChain(addr) {
	case "btc":
		return esploraFlows(ctx, hc, MempoolAPI, addr, "btc", "BTC", "mempool.space")
	case "ltc":
		return esploraFlows(ctx, hc, LitecoinAPI, addr, "ltc", "LTC", "litecoinspace.org")
	case "doge":
		return blockcypherFlows(ctx, hc, addr, "doge", "DOGE")
	case "eth":
		return ethFlows(ctx, hc, addr)
	case "xmr":
		return nil, fmt.Errorf("Monero transactions are private")
	case "xno":
		return nanoFlows(ctx, hc, addr)
	}
	return nil, fmt.Errorf("unrecognized address; supported: Bitcoin, Ethereum, Litecoin, Dogecoin, Nano")
}

// --- Bitcoin and Litecoin (Esplora API) ---------------------------------------------

type esploraTx struct {
	TxID string `json:"txid"`
	Vin  []struct {
		Prevout *struct {
			Address string `json:"scriptpubkey_address"`
			Value   int64  `json:"value"`
		} `json:"prevout"`
	} `json:"vin"`
	Vout []struct {
		Address string `json:"scriptpubkey_address"`
		Value   int64  `json:"value"`
	} `json:"vout"`
	Status struct {
		Confirmed bool  `json:"confirmed"`
		BlockTime int64 `json:"block_time"`
	} `json:"status"`
}

func esploraFlows(ctx context.Context, hc *httpx.Client, base, addr, chain, unit, source string) (*WalletFlows, error) {
	b := newFlowBuilder(addr, chain, source)
	next := base + "/address/" + url.PathEscape(addr) + "/txs"
	pageLen := esploraFirstPageLen
	for page := 0; ; page++ {
		if page == maxFlowPages {
			b.res.Truncated = true
			break
		}
		var txs []esploraTx
		if _, err := hc.GetJSON(ctx, next, nil, &txs); err != nil {
			if page == 0 {
				return nil, err
			}
			b.res.Truncated = true
			break
		}
		lastConfirmed := ""
		for _, tx := range txs {
			b.res.TxsScanned++
			esploraTxFlows(b, tx, unit)
			if tx.Status.Confirmed {
				lastConfirmed = tx.TxID
			}
		}
		// The first page holds up to 50 transactions (mempool and newest
		// confirmed); later pages hold 25 confirmed ones each.
		if len(txs) < pageLen || lastConfirmed == "" {
			break
		}
		next = base + "/address/" + url.PathEscape(addr) + "/txs/chain/" + url.PathEscape(lastConfirmed)
		pageLen = 25
	}
	return b.done(), nil
}

// utxoTx is a Bitcoin-style transaction reduced to what flows need.
type utxoTx struct {
	when string
	ins  []string // input addresses
	outs []utxoOut
}

type utxoOut struct {
	addr  string
	value int64 // in 1e-8 units
}

func esploraTxFlows(b *flowBuilder, tx esploraTx, unit string) {
	t := utxoTx{}
	if tx.Status.BlockTime > 0 {
		t.when = time.Unix(tx.Status.BlockTime, 0).UTC().Format(time.RFC3339)
	}
	for _, in := range tx.Vin {
		if in.Prevout != nil && in.Prevout.Address != "" {
			t.ins = append(t.ins, in.Prevout.Address)
		}
	}
	for _, out := range tx.Vout {
		if out.Address != "" {
			t.outs = append(t.outs, utxoOut{out.Address, out.Value})
		}
	}
	utxoFlows(b, t, unit)
}

func utxoFlows(b *flowBuilder, t utxoTx, unit string) {
	spent := false
	senders := map[string]float64{}
	for _, a := range t.ins {
		if b.isSelf(a) {
			spent = true
		} else {
			senders[a] = 0
		}
	}
	var received int64
	outputs := map[string]float64{}
	for _, o := range t.outs {
		if b.isSelf(o.addr) {
			received += o.value
		} else {
			outputs[o.addr] += float64(o.value) / 1e8
		}
	}
	if spent {
		// The wallet paid: every other output is a recipient (change to a
		// different address of the same owner cannot be told apart).
		b.add(true, unit, t.when, outputs)
		return
	}
	// The wallet was paid: the inputs usually belong to one sender, so each
	// is credited with the amount received.
	for a := range senders {
		senders[a] = float64(received) / 1e8
	}
	b.add(false, unit, t.when, senders)
}

// --- Dogecoin (BlockCypher) -----------------------------------------------------------

func blockcypherFlows(ctx context.Context, hc *httpx.Client, addr, chain, unit string) (*WalletFlows, error) {
	var r struct {
		NTx int `json:"final_n_tx"`
		Txs []struct {
			Confirmed string `json:"confirmed"`
			Inputs    []struct {
				Addresses []string `json:"addresses"`
			} `json:"inputs"`
			Outputs []struct {
				Addresses []string `json:"addresses"`
				Value     int64    `json:"value"`
			} `json:"outputs"`
		} `json:"txs"`
	}
	u := BlockCypherAPI + "/" + chain + "/main/addrs/" + url.PathEscape(addr) + "/full?limit=50"
	if _, err := hc.GetJSON(ctx, u, nil, &r); err != nil {
		return nil, err
	}
	b := newFlowBuilder(addr, chain, "BlockCypher")
	for _, tx := range r.Txs {
		b.res.TxsScanned++
		t := utxoTx{}
		if ts, err := time.Parse(time.RFC3339, tx.Confirmed); err == nil {
			t.when = ts.UTC().Format(time.RFC3339)
		}
		for _, in := range tx.Inputs {
			if len(in.Addresses) == 1 {
				t.ins = append(t.ins, in.Addresses[0])
			}
		}
		for _, out := range tx.Outputs {
			if len(out.Addresses) == 1 {
				t.outs = append(t.outs, utxoOut{out.Addresses[0], out.Value})
			}
		}
		utxoFlows(b, t, unit)
	}
	b.res.Truncated = r.NTx > len(r.Txs)
	return b.done(), nil
}

// --- Ethereum (Blockscout) ------------------------------------------------------------

type bsAddr struct {
	Hash string `json:"hash"`
}

func ethFlows(ctx context.Context, hc *httpx.Client, addr string) (*WalletFlows, error) {
	b := newFlowBuilder(addr, "eth", "Blockscout")
	base := BlockscoutAPI + "/addresses/" + url.PathEscape(addr)
	// Native ETH transfers.
	err := blockscoutPages(ctx, hc, base+"/transactions", b, func(raw json.RawMessage) {
		var tx struct {
			From      *bsAddr `json:"from"`
			To        *bsAddr `json:"to"`
			Value     string  `json:"value"`
			Timestamp string  `json:"timestamp"`
		}
		if json.Unmarshal(raw, &tx) != nil || tx.From == nil || tx.To == nil {
			return
		}
		v := scaleAmount(tx.Value, 18)
		if v == 0 {
			return // contract calls without value
		}
		ethTransfer(b, tx.From.Hash, tx.To.Hash, "ETH", v, tx.Timestamp)
	})
	if err != nil {
		return nil, err
	}
	// ERC-20 token transfers (USDT, USDC, …).
	_ = blockscoutPages(ctx, hc, base+"/token-transfers?type=ERC-20", b, func(raw json.RawMessage) {
		var tr struct {
			From  *bsAddr `json:"from"`
			To    *bsAddr `json:"to"`
			Total struct {
				Value    string `json:"value"`
				Decimals string `json:"decimals"`
			} `json:"total"`
			Token struct {
				Symbol string `json:"symbol"`
			} `json:"token"`
			Timestamp string `json:"timestamp"`
		}
		if json.Unmarshal(raw, &tr) != nil || tr.From == nil || tr.To == nil {
			return
		}
		dec := 18
		fmt.Sscan(tr.Total.Decimals, &dec)
		sym := tr.Token.Symbol
		if sym == "" {
			sym = "token"
		}
		ethTransfer(b, tr.From.Hash, tr.To.Hash, sym, scaleAmount(tr.Total.Value, dec), tr.Timestamp)
	})
	return b.done(), nil
}

func ethTransfer(b *flowBuilder, from, to, unit string, v float64, when string) {
	b.res.TxsScanned++
	switch {
	case b.isSelf(from) && !b.isSelf(to):
		b.add(true, unit, when, map[string]float64{to: v})
	case b.isSelf(to) && !b.isSelf(from):
		b.add(false, unit, when, map[string]float64{from: v})
	}
}

func blockscoutPages(ctx context.Context, hc *httpx.Client, first string, b *flowBuilder, each func(json.RawMessage)) error {
	next := first
	for page := 0; ; page++ {
		if page == maxFlowPages {
			b.res.Truncated = true
			return nil
		}
		var r struct {
			Items          []json.RawMessage `json:"items"`
			NextPageParams map[string]any    `json:"next_page_params"`
		}
		if _, err := hc.GetJSON(ctx, next, nil, &r); err != nil {
			if page == 0 {
				return err
			}
			b.res.Truncated = true
			return nil
		}
		for _, it := range r.Items {
			each(it)
		}
		if len(r.NextPageParams) == 0 {
			return nil
		}
		q := url.Values{}
		for k, v := range r.NextPageParams {
			q.Set(k, fmt.Sprint(v))
		}
		sep := "?"
		if strings.Contains(first, "?") {
			sep = "&"
		}
		next = first + sep + q.Encode()
	}
}

// scaleAmount turns an integer amount in base units into a float.
func scaleAmount(s string, decimals int) float64 {
	n, ok := new(big.Float).SetString(s)
	if !ok {
		return 0
	}
	n.Quo(n, new(big.Float).SetFloat64(math.Pow10(decimals)))
	f, _ := n.Float64()
	return f
}
