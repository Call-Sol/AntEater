package domain

import "testing"

func TestDepositKey(t *testing.T) {
	key := DepositKey(Deposit{Chain: "ethereum", TxHash: "0xabc", LogIndex: -1})
	if key != "ethereum:0xabc:-1" {
		t.Fatal(key)
	}
}
