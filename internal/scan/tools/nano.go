package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
	"golang.org/x/crypto/blake2b"
)

// --- Nano (node RPC) ----------------------------------------------------------------

// NanoRPC is a public Nano node's JSON RPC endpoint, replaceable in tests.
var NanoRPC = "https://rainstorm.city/api"

const (
	nanoAlphabet = "13456789abcdefghijkmnopqrstuwxyz"
	// One raw is 10^-30 XNO.
	nanoDecimals    = 30
	nanoHistoryPage = 100
)

var nanoRe = regexp.MustCompile(`^(nano|xrb)_[13][13456789abcdefghijkmnopqrstuwxyz]{59}$`)

// isNanoAddress reports whether addr is a Nano address with a valid checksum.
// After the prefix come 60 base-32 characters: 4 zero bits, the 256-bit public
// key and a 40-bit checksum, which is the 5-byte BLAKE2b hash of the key in
// reverse byte order.
func isNanoAddress(addr string) bool {
	if !nanoRe.MatchString(addr) {
		return false
	}
	n := new(big.Int)
	for _, c := range addr[strings.IndexByte(addr, '_')+1:] {
		n.Lsh(n, 5)
		n.Or(n, big.NewInt(int64(strings.IndexRune(nanoAlphabet, c))))
	}
	b := n.FillBytes(make([]byte, 38)) // 300 bits, right-aligned in 304
	key, sum := b[1:33], b[33:]
	h, err := blake2b.New(5, nil)
	if err != nil {
		return false
	}
	h.Write(key)
	want := h.Sum(nil)
	for i := range want {
		if want[i] != sum[len(sum)-1-i] {
			return false
		}
	}
	return true
}

// nanoCall posts one action to the node and decodes the reply into v. A reply
// carrying "error" is returned as an error.
func nanoCall(ctx context.Context, hc *httpx.Client, body map[string]string, v any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, NanoRPC, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &httpx.StatusError{Code: resp.StatusCode, URL: NanoRPC}
	}
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(resp.Body, &e) == nil && e.Error != "" {
		return fmt.Errorf("nano node: %s", e.Error)
	}
	if err := json.Unmarshal(resp.Body, v); err != nil {
		return fmt.Errorf("decode %s: %w", NanoRPC, err)
	}
	return nil
}

// nanoAccount fills in the balance, the receivable amount (sent to the account
// but not yet received) and the block count. An account that never received
// anything has no blocks, which the node reports as "Account not found".
func nanoAccount(ctx context.Context, hc *httpx.Client, res *CryptoResult) error {
	var bal struct {
		Balance    string `json:"balance"`
		Receivable string `json:"receivable"`
		Pending    string `json:"pending"`
	}
	if err := nanoCall(ctx, hc, map[string]string{"action": "account_balance", "account": res.Address}, &bal); err != nil {
		return err
	}
	if bal.Receivable == "" {
		bal.Receivable = bal.Pending // nodes before V24 only say "pending"
	}
	res.Balance = roundAmount(scaleAmount(bal.Balance, nanoDecimals))
	res.Receivable = roundAmount(scaleAmount(bal.Receivable, nanoDecimals))
	var info struct {
		BlockCount string `json:"block_count"`
	}
	err := nanoCall(ctx, hc, map[string]string{"action": "account_info", "account": res.Address}, &info)
	if err != nil && strings.Contains(err.Error(), "Account not found") {
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Sscan(info.BlockCount, &res.Transactions)
	return nil
}

// nanoFlows reads the account's recent history from the node. Every send and
// receive has exactly one counterparty.
func nanoFlows(ctx context.Context, hc *httpx.Client, addr string) (*WalletFlows, error) {
	b := newFlowBuilder(addr, "xno", "Nano node")
	head := ""
	for page := 0; ; page++ {
		if page == maxFlowPages {
			b.res.Truncated = true
			break
		}
		q := map[string]string{"action": "account_history", "account": addr, "count": fmt.Sprint(nanoHistoryPage)}
		if head != "" {
			q["head"] = head
		}
		var r struct {
			History []struct {
				Type      string `json:"type"`
				Account   string `json:"account"`
				Amount    string `json:"amount"`
				Timestamp string `json:"local_timestamp"`
			} `json:"history"`
			Previous string `json:"previous"`
		}
		err := nanoCall(ctx, hc, q, &r)
		if err != nil && strings.Contains(err.Error(), "Account not found") {
			break
		}
		if err != nil {
			return nil, err
		}
		for _, tx := range r.History {
			b.res.TxsScanned++
			if tx.Type != "send" && tx.Type != "receive" {
				continue
			}
			when := ""
			var sec int64
			if _, err := fmt.Sscan(tx.Timestamp, &sec); err == nil && sec > 0 {
				when = time.Unix(sec, 0).UTC().Format(time.RFC3339)
			}
			v := scaleAmount(tx.Amount, nanoDecimals)
			if v == 0 || tx.Account == "" || b.isSelf(tx.Account) {
				continue
			}
			b.add(tx.Type == "send", "XNO", when, map[string]float64{tx.Account: v})
		}
		if r.Previous == "" || len(r.History) < nanoHistoryPage {
			break
		}
		head = r.Previous
	}
	return b.done(), nil
}
