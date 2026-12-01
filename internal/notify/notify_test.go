package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"whale/internal/domain"
)

func TestDepositWebhook(t *testing.T) {
	row := domain.DepositRow{ID: "dep1", Chain: "ethereum", TxHash: "0xabc", Status: domain.StatusConfirmed, AmountRaw: "1"}
	if err := Deposit(context.Background(), "", "deposit.credited", row); err != nil {
		t.Fatal(err)
	}

	var got string
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = string(body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ok.Close()
	if err := Deposit(context.Background(), ok.URL, "deposit.credited", row); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"type":"deposit.credited"`) || !strings.Contains(got, `"id":"dep1"`) {
		t.Fatalf("body %s", got)
	}

	fail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer fail.Close()
	if err := Deposit(context.Background(), fail.URL, "deposit.credited", row); err == nil {
		t.Fatal("non-2xx should fail")
	}

	fail.Close()
	if err := Deposit(context.Background(), fail.URL, "deposit.credited", row); err == nil {
		t.Fatal("closed server should fail")
	}
}
