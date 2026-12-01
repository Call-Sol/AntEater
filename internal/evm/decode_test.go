package evm

import (
	"math/big"
	"strings"
	"testing"
)

func TestDecodeERC20Transfer(t *testing.T) {
	idx := 7
	log := Log{
		Address: "0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48",
		Topics: []string{
			TransferTopic,
			"0x0000000000000000000000001111111111111111111111111111111111111111",
			"0x0000000000000000000000002222222222222222222222222222222222222222",
		},
		Data:            "0x00000000000000000000000000000000000000000000000000000000000f4240",
		LogIndex:        &idx,
		TransactionHash: "0xabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
		BlockNumber:     10,
		BlockHash:       "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	}
	d := DecodeERC20Transfer(log)
	if d == nil {
		t.Fatal("expected decode")
	}
	if d.Token != "0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48" {
		t.Fatalf("token %s", d.Token)
	}
	if d.From != "0x1111111111111111111111111111111111111111" || d.To != "0x2222222222222222222222222222222222222222" {
		t.Fatalf("from/to %s %s", d.From, d.To)
	}
	if d.Amount.Cmp(big.NewInt(1_000_000)) != 0 {
		t.Fatalf("amount %s", d.Amount)
	}

	nft := log
	nft.Topics = append(append([]string{}, log.Topics...), "0x"+repeat("1", 64))
	if DecodeERC20Transfer(nft) != nil {
		t.Fatal("nft should be skipped")
	}
	empty := log
	empty.Data = "0x"
	if DecodeERC20Transfer(empty) != nil {
		t.Fatal("empty data should be skipped")
	}
}

func TestNativeDeposit(t *testing.T) {
	tx := Tx{
		Hash:  "0xdddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
		From:  "0x1111111111111111111111111111111111111111",
		To:    "0x2222222222222222222222222222222222222222",
		Value: new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil),
	}
	d := NativeDeposit("ethereum", tx, true, 99, "0xcccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc")
	if d == nil || d.LogIndex != -1 || d.Asset != "native" || d.To != tx.To {
		t.Fatalf("unexpected %+v", d)
	}
	if NativeDeposit("ethereum", tx, false, 99, "0xcc") != nil {
		t.Fatal("reverted should skip")
	}
	zero := tx
	zero.Value = big.NewInt(0)
	if NativeDeposit("ethereum", zero, true, 99, "0xcc") != nil {
		t.Fatal("zero value should skip")
	}
}

func TestERC20DepositFilter(t *testing.T) {
	idx := 7
	log := Log{
		Address: "0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48",
		Topics: []string{
			TransferTopic,
			"0x0000000000000000000000001111111111111111111111111111111111111111",
			"0x0000000000000000000000002222222222222222222222222222222222222222",
		},
		Data:            "0x00000000000000000000000000000000000000000000000000000000000f4240",
		LogIndex:        &idx,
		TransactionHash: "0xabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
		BlockNumber:     10,
		BlockHash:       "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	}
	whitelist := map[string]struct{}{"0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48": {}}
	watched := map[string]struct{}{"0x2222222222222222222222222222222222222222": {}}
	d := ERC20Deposit("ethereum", log, whitelist, watched)
	if d == nil || d.AmountRaw != "1000000" {
		t.Fatalf("expected deposit %+v", d)
	}
	if ERC20Deposit("ethereum", log, map[string]struct{}{"0xdead": {}}, watched) != nil {
		t.Fatal("spam token")
	}
	if ERC20Deposit("ethereum", log, whitelist, map[string]struct{}{"0x3333333333333333333333333333333333333333": {}}) != nil {
		t.Fatal("unwatched")
	}
}

func TestPadAddressTopic(t *testing.T) {
	got, err := PadAddressTopic("0x2222222222222222222222222222222222222222")
	if err != nil {
		t.Fatal(err)
	}
	want := "0x0000000000000000000000002222222222222222222222222222222222222222"
	if got != want {
		t.Fatalf("%s != %s", got, want)
	}
	if _, err := PadAddressTopic("0x" + strings.Repeat("ab", 33)); err == nil {
		t.Fatal("oversized address should return an error")
	}
}

func repeat(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}
