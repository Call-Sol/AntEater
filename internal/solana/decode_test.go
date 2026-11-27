package solana

import (
	"testing"

	"whale/internal/logindex"
)

const (
	usdc          = "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v"
	watchedWallet = "WatchedWallet111111111111111111111111111"
	sender        = "SenderWallet11111111111111111111111111111"
)

func TestNativeSOLCredit(t *testing.T) {
	tx := TxView{
		Signature:    "sigNative",
		Slot:         42,
		AccountKeys:  []string{sender, watchedWallet},
		PreBalances:  []uint64{2_000_000_000, 0},
		PostBalances: []uint64{999_995_000, 1_000_000_000},
		Fee:          5000,
	}
	ds := DepositsFromTx("solana", tx, map[string]struct{}{watchedWallet: {}}, nil)
	if len(ds) != 1 || ds[0].Asset != "native" || ds[0].AmountRaw != "1000000000" {
		t.Fatalf("%+v", ds)
	}
	if ds[0].LogIndex != logindex.StableLogIndex("native", watchedWallet) {
		t.Fatal("log index")
	}
}

func TestFeePayerDeposit(t *testing.T) {
	tx := TxView{
		Signature:    "sigFeePayer",
		Slot:         7,
		AccountKeys:  []string{watchedWallet, sender},
		PreBalances:  []uint64{1_000_000, 5_000_000_000},
		PostBalances: []uint64{2_000_000 - 5000, 3_995_000_000},
		Fee:          5000,
	}
	ds := DepositsFromTx("solana", tx, map[string]struct{}{watchedWallet: {}}, nil)
	if len(ds) != 1 || ds[0].AmountRaw != "1000000" {
		t.Fatalf("%+v", ds)
	}
}

func TestSPLCredit(t *testing.T) {
	tx := TxView{
		Signature:    "sigUsdc",
		Slot:         9,
		AccountKeys:  []string{sender, "TokenAcc111111111111111111111111111111111"},
		PreBalances:  []uint64{1, 1},
		PostBalances: []uint64{1, 1},
		Fee:          5000,
		PreTokenBalances: []TokenBalance{
			{AccountIndex: 1, Mint: usdc, Owner: watchedWallet, Amount: "0"},
		},
		PostTokenBalances: []TokenBalance{
			{AccountIndex: 1, Mint: usdc, Owner: watchedWallet, Amount: "2500000"},
		},
	}
	ds := DepositsFromTx("solana", tx, map[string]struct{}{watchedWallet: {}}, map[string]struct{}{usdc: {}})
	if len(ds) != 1 || ds[0].Asset != usdc || ds[0].AmountRaw != "2500000" {
		t.Fatalf("%+v", ds)
	}
	if ds[0].LogIndex != logindex.StableLogIndex("spl", watchedWallet, usdc) {
		t.Fatal("log index")
	}
}

func TestIgnoresSpamMint(t *testing.T) {
	tx := TxView{
		Signature:    "sigSpam",
		Slot:         9,
		AccountKeys:  []string{sender, "TokenAcc"},
		PreBalances:  []uint64{1, 1},
		PostBalances: []uint64{1, 1},
		Fee:          5000,
		PostTokenBalances: []TokenBalance{
			{AccountIndex: 1, Mint: "SpamMint11111111111111111111111111111111", Owner: watchedWallet, Amount: "1"},
		},
	}
	ds := DepositsFromTx("solana", tx, map[string]struct{}{watchedWallet: {}}, map[string]struct{}{usdc: {}})
	if len(ds) != 0 {
		t.Fatalf("%+v", ds)
	}
}

func TestHeliusIdempotencyMatchesPoller(t *testing.T) {
	tx := HeliusTx{
		Signature: "sameSig",
		Slot:      100,
		NativeTransfers: []HeliusNativeTransfer{
			{FromUserAccount: sender, ToUserAccount: watchedWallet, Amount: 123},
		},
		TokenTransfers: []HeliusTokenTransfer{
			{
				FromUserAccount: sender,
				ToUserAccount:   watchedWallet,
				Mint:            usdc,
				RawTokenAmount:  &RawTokenAmount{TokenAmount: "9", Decimals: 6},
			},
		},
	}
	ds := DepositsFromHeliusTx("solana", tx, map[string]struct{}{watchedWallet: {}}, map[string]struct{}{usdc: {}})
	if len(ds) != 2 {
		t.Fatalf("want 2 got %d", len(ds))
	}
	want := map[int]struct{}{
		logindex.StableLogIndex("native", watchedWallet):    {},
		logindex.StableLogIndex("spl", watchedWallet, usdc): {},
	}
	for _, d := range ds {
		if _, ok := want[d.LogIndex]; !ok {
			t.Fatalf("unexpected log index %d", d.LogIndex)
		}
	}
}
