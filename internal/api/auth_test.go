package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"whale/internal/config"
)

func TestAPIRequiresToken(t *testing.T) {
	handler := New(&config.Config{
		APIToken: "topsecret",
		Chains: map[string]config.Chain{
			"ethereum": {ID: "ethereum", Family: config.FamilyEVM},
		},
	}, nil, nil).Handler()

	missing := httptest.NewRequest(http.MethodPost, "/wallets", strings.NewReader(`{"chain":"ethereum","address":"0xabc"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, missing)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: %d %s", rec.Code, rec.Body.String())
	}

	wrong := httptest.NewRequest(http.MethodGet, "/deposits", nil)
	wrong.Header.Set("Authorization", "Bearer nope")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, wrong)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d %s", rec.Code, rec.Body.String())
	}

	// Auth succeeds and validation fails before any database call.
	bad := httptest.NewRequest(http.MethodPost, "/wallets", strings.NewReader(`{}`))
	bad.Header.Set("Authorization", "Bearer topsecret")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, bad)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("authorized invalid body: %d %s", rec.Code, rec.Body.String())
	}
}
