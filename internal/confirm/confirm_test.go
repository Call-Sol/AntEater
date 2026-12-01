package confirm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"whale/internal/config"
	"whale/internal/domain"
	"whale/internal/solana"
)

func TestDecideStatus(t *testing.T) {
	hash := "0xabc"
	if got := DecideStatus(domain.StatusSeen, 10, 9, hash, &hash, 12, 32); got != domain.StatusSeen {
		t.Fatalf("got %s", got)
	}
	if got := DecideStatus(domain.StatusSeen, 112, 100, hash, &hash, 12, 32); got != domain.StatusConfirmed {
		t.Fatalf("got %s", got)
	}
	if got := DecideStatus(domain.StatusSeen, 132, 100, hash, &hash, 12, 32); got != domain.StatusFinalized {
		t.Fatalf("got %s", got)
	}
	other := "0xdef"
	if got := DecideStatus(domain.StatusConfirmed, 200, 100, hash, &other, 12, 32); got != domain.StatusReorged {
		t.Fatalf("got %s", got)
	}
	if got := DecideStatus(domain.StatusConfirmed, 200, 100, hash, nil, 12, 32); got != domain.StatusConfirmed {
		t.Fatalf("missing hash should keep status, got %s", got)
	}
	empty := ""
	if got := DecideStatus(domain.StatusSeen, 200, 100, hash, &empty, 12, 32); got != domain.StatusSeen {
		t.Fatalf("empty hash should keep status, got %s", got)
	}
	if got := DecideStatus(domain.StatusFinalized, 110, 100, hash, &hash, 12, 32); got != domain.StatusFinalized {
		t.Fatalf("should not regress, got %s", got)
	}
}

func TestDecideSolanaStatus(t *testing.T) {
	slot := uint64(10)
	conf := "confirmed"
	fin := "finalized"
	if got := DecideSolanaStatus(domain.StatusSeen, 10, &solana.SigStatus{Slot: &slot, ConfirmationStatus: &conf}); got != domain.StatusConfirmed {
		t.Fatalf("got %s", got)
	}
	if got := DecideSolanaStatus(domain.StatusConfirmed, 10, &solana.SigStatus{Slot: &slot, ConfirmationStatus: &fin}); got != domain.StatusFinalized {
		t.Fatalf("got %s", got)
	}
	if got := DecideSolanaStatus(domain.StatusSeen, 10, nil); got != domain.StatusSeen {
		t.Fatal("missing sig should keep status")
	}
	if got := DecideSolanaStatus(domain.StatusConfirmed, 10, &solana.SigStatus{}); got != domain.StatusConfirmed {
		t.Fatal("status without confirmation should keep status")
	}
	other := uint64(11)
	if got := DecideSolanaStatus(domain.StatusConfirmed, 10, &solana.SigStatus{Slot: &other, ConfirmationStatus: &conf}); got != domain.StatusReorged {
		t.Fatal("slot mismatch")
	}
}

func TestSolanaAmountGate(t *testing.T) {
	row := domain.DepositRow{ToAddress: "wallet", Asset: "native", AmountRaw: "10"}
	match := domain.Deposit{To: "wallet", Asset: "native", AmountRaw: "10"}
	if corrected, reorg := solanaAmountGate(row, &match); corrected != nil || reorg {
		t.Fatalf("match corrected=%v reorg=%v", corrected, reorg)
	}
	other := domain.Deposit{To: "wallet", Asset: "native", AmountRaw: "99"}
	corrected, reorg := solanaAmountGate(row, &other)
	if reorg || corrected == nil || corrected.AmountRaw != "99" {
		t.Fatalf("mismatch corrected=%v reorg=%v", corrected, reorg)
	}
	if corrected, reorg := solanaAmountGate(row, nil); corrected != nil || !reorg {
		t.Fatal("missing credit should reorg")
	}
	wrongAsset := domain.Deposit{To: "wallet", Asset: "mint", AmountRaw: "10"}
	if _, reorg := solanaAmountGate(row, &wrongAsset); !reorg {
		t.Fatal("asset mismatch should reorg")
	}
}

func TestCreditStatuses(t *testing.T) {
	confirmed := creditStatuses(config.CreditOnConfirmed)
	if len(confirmed) != 2 || confirmed[0] != "confirmed" || confirmed[1] != "finalized" {
		t.Fatalf("%v", confirmed)
	}
	finalized := creditStatuses(config.CreditOnFinalized)
	if len(finalized) != 1 || finalized[0] != "finalized" {
		t.Fatalf("%v", finalized)
	}
}

func TestDeliverCreditMarksOnlyAfterSuccess(t *testing.T) {
	row := domain.DepositRow{ID: "dep1", Status: domain.StatusConfirmed}
	var marked string
	mark := func(context.Context, string) error {
		marked = row.ID
		return nil
	}

	fail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer fail.Close()
	if err := deliverCredit(context.Background(), fail.URL, row, mark); err == nil {
		t.Fatal("expected webhook error")
	}
	if marked != "" {
		t.Fatal("credited_at must stay unset when the webhook fails")
	}

	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ok.Close()
	if err := deliverCredit(context.Background(), ok.URL, row, mark); err != nil {
		t.Fatal(err)
	}
	if marked != row.ID {
		t.Fatalf("marked %q", marked)
	}

	marked = ""
	if err := deliverCredit(context.Background(), "", row, mark); err != nil {
		t.Fatal(err)
	}
	if marked != row.ID {
		t.Fatal("empty webhook URL should still mark the row")
	}
}

func TestShouldCredit(t *testing.T) {
	if !ShouldCredit(domain.StatusSeen, domain.StatusConfirmed, config.CreditOnConfirmed) {
		t.Fatal("expected credit")
	}
	if ShouldCredit(domain.StatusConfirmed, domain.StatusFinalized, config.CreditOnConfirmed) {
		t.Fatal("already credited")
	}
	if ShouldCredit(domain.StatusSeen, domain.StatusConfirmed, config.CreditOnFinalized) {
		t.Fatal("too early")
	}
	if !ShouldCredit(domain.StatusConfirmed, domain.StatusFinalized, config.CreditOnFinalized) {
		t.Fatal("finalized credit")
	}
}
