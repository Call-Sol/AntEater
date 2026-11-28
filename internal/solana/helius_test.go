package solana

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHeliusSignaturesIgnoreAmounts(t *testing.T) {
	raw := json.RawMessage(`{
		"signature": "sigA",
		"nativeTransfers": [{"toUserAccount": "wallet", "amount": 999999999999}],
		"tokenTransfers": [{"mint": "mint", "rawTokenAmount": {"tokenAmount": "1"}}]
	}`)
	got := HeliusSignatures(raw)
	if len(got) != 1 || got[0] != "sigA" {
		t.Fatalf("%v", got)
	}

	batch := json.RawMessage(`[{"signature":"sigB","nativeTransfers":[{"amount":1}]},{"signature":""},{"signature":"sigC"}]`)
	got = HeliusSignatures(batch)
	if len(got) != 2 || got[0] != "sigB" || got[1] != "sigC" {
		t.Fatalf("%v", got)
	}

	events := json.RawMessage(`{"events":[{"signature":"sigD","nativeTransfers":[{"amount":5}]}]}`)
	got = HeliusSignatures(events)
	if len(got) != 1 || got[0] != "sigD" {
		t.Fatalf("%v", got)
	}
}

func TestDepositsForSignaturesReadsChainBalances(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(string(body), "missing"):
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":null}`))
		case strings.Contains(string(body), "failedtx"):
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"slot":1,"meta":{"err":{"InstructionError":[0,"Custom"]},"fee":5000,"preBalances":[1],"postBalances":[1]},"transaction":{"message":{"accountKeys":["` + watchedWallet + `"]}}}}`))
		default:
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"slot":42,"meta":{"err":null,"fee":5000,"preBalances":[2000000000,0],"postBalances":[999995000,1000000000],"preTokenBalances":[],"postTokenBalances":[]},"transaction":{"message":{"accountKeys":["` + sender + `","` + watchedWallet + `"]}}}}`))
		}
	}))
	defer srv.Close()
	client := NewClient(srv.URL)
	watchedSet := map[string]struct{}{watchedWallet: {}}

	ds, err := DepositsForSignatures(context.Background(), client, "solana", []string{"sigNative"}, watchedSet, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 1 || ds[0].AmountRaw != "1000000000" || ds[0].TxHash != "sigNative" {
		t.Fatalf("%+v", ds)
	}

	ds, err = DepositsForSignatures(context.Background(), client, "solana", []string{"failedtx"}, watchedSet, nil)
	if err != nil || len(ds) != 0 {
		t.Fatalf("failed tx deposits=%+v err=%v", ds, err)
	}

	before := calls
	ds, err = DepositsForSignatures(context.Background(), client, "solana", []string{"sigNative", "missing"}, watchedSet, nil)
	if err == nil || ds != nil {
		t.Fatalf("want error and no deposits, got %+v err=%v", ds, err)
	}
	if calls != before+2 {
		t.Fatalf("calls %d before %d", calls, before)
	}
}
