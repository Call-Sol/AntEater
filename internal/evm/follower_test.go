package evm

import "testing"

func TestCandidateReceiptStatus(t *testing.T) {
	receipts := map[string]bool{
		"0xabc": true,
		"0xdef": false,
	}
	ok, err := candidateReceiptStatus(receipts, "0xABC")
	if err != nil || !ok {
		t.Fatalf("success receipt: %v %v", ok, err)
	}
	ok, err = candidateReceiptStatus(receipts, "0xdef")
	if err != nil || ok {
		t.Fatalf("reverted receipt: %v %v", ok, err)
	}
	if _, err := candidateReceiptStatus(receipts, "0xmissing"); err == nil {
		t.Fatal("missing receipt should fail")
	}
}

func TestIndexReceiptsSkipsEmptyHash(t *testing.T) {
	dst := map[string]bool{}
	indexReceipts(dst, []rpcReceipt{
		{TransactionHash: "0xAbC", Status: "0x1"},
		{TransactionHash: "", Status: "0x1"},
		{TransactionHash: "0xdef", Status: "0x0"},
	})
	if len(dst) != 2 || !dst["0xabc"] || dst["0xdef"] {
		t.Fatalf("%v", dst)
	}
}
