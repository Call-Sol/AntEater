package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"whale/internal/config"
)

func TestHeliusWebhookDoesNotTrustPayload(t *testing.T) {
	cfg := &config.Config{
		HeliusWebhookSecret: "topsecret",
		Chains: map[string]config.Chain{
			"solana": {ID: "solana", Family: config.FamilySolana},
		},
	}
	handler := New(cfg, nil, nil).Handler()
	body := `{"signature":"sig","nativeTransfers":[{"toUserAccount":"wallet","amount":999999999999}]}`

	unauth := httptest.NewRequest(http.MethodPost, "/webhooks/helius", strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, unauth)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing auth: %d %s", rec.Code, rec.Body.String())
	}

	wrong := httptest.NewRequest(http.MethodPost, "/webhooks/helius", strings.NewReader(body))
	wrong.Header.Set("Authorization", "Bearer nope")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, wrong)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong auth: %d %s", rec.Code, rec.Body.String())
	}

	noSig := httptest.NewRequest(http.MethodPost, "/webhooks/helius", strings.NewReader(`{"nativeTransfers":[{"amount":1}]}`))
	noSig.Header.Set("Authorization", "topsecret")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, noSig)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("no signature: %d %s", rec.Code, rec.Body.String())
	}

	// Authorized, but Solana RPC is unset, so the handler must stop before ingest.
	// A nil database would panic if the payload amount were written.
	authed := httptest.NewRequest(http.MethodPost, "/webhooks/helius", strings.NewReader(body))
	authed.Header.Set("Authorization", "Bearer topsecret")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, authed)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no rpc: %d %s", rec.Code, rec.Body.String())
	}
}

func TestWebhookAuthorized(t *testing.T) {
	if webhookAuthorized("", "secret") || webhookAuthorized("secret", "") {
		t.Fatal("empty values must fail")
	}
	if !webhookAuthorized("secret", "secret") {
		t.Fatal("exact header")
	}
	if !webhookAuthorized("Bearer secret", "secret") {
		t.Fatal("bearer header")
	}
	if webhookAuthorized("Bearer secret", "other") {
		t.Fatal("wrong secret")
	}
}
