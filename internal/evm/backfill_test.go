package evm

import "testing"

func TestTakeERC20LogKeepsEachTransfer(t *testing.T) {
	logs := []erc20Log{
		{token: "0xusdc", from: "0xaaa", to: "0xbbb", amount: "10", logIndex: 0},
		{token: "0xusdc", from: "0xaaa", to: "0xbbb", amount: "10", logIndex: 4},
	}
	used := make([]bool, len(logs))
	first, ok := takeERC20Log(logs, used, "0xusdc", "0xaaa", "0xbbb", "10")
	if !ok || first != 0 {
		t.Fatalf("first = %d ok=%v", first, ok)
	}
	second, ok := takeERC20Log(logs, used, "0xusdc", "0xaaa", "0xbbb", "10")
	if !ok || second != 4 {
		t.Fatalf("second = %d ok=%v", second, ok)
	}
	if _, ok := takeERC20Log(logs, used, "0xusdc", "0xaaa", "0xbbb", "10"); ok {
		t.Fatal("third match should fail")
	}
}
