package config

import "testing"

func TestLoadRejectsInvalidInt(t *testing.T) {
	t.Setenv("PORT", "abc")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for PORT=abc")
	}
	t.Setenv("PORT", "-1")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for PORT=-1")
	}
}

func TestLoadUsesChainCatalog(t *testing.T) {
	for _, key := range []string{
		"PORT", "LOOKBACK_BLOCKS", "LOOKBACK_SIGNATURES", "POLL_INTERVAL_MS",
		"ETHEREUM_CONFIRMATIONS", "ETHEREUM_FINALIZED_CONFIRMATIONS",
		"BASE_CONFIRMATIONS", "BASE_FINALIZED_CONFIRMATIONS",
		"SOLANA_CONFIRMATIONS", "SOLANA_FINALIZED_CONFIRMATIONS",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("ETHEREUM_CONFIRMATIONS", "15")
	t.Setenv("SOLANA_CONFIRMATIONS", "9")
	t.Setenv("API_TOKEN", "secret")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 3000 || cfg.APIToken != "secret" {
		t.Fatalf("port %d token %q", cfg.Port, cfg.APIToken)
	}
	eth, err := cfg.Chain("ethereum")
	if err != nil || eth.Family != FamilyEVM || eth.Confirmations != 15 {
		t.Fatalf("%+v %v", eth, err)
	}
	sol, err := cfg.Chain("solana")
	if err != nil || sol.Family != FamilySolana || sol.Confirmations != 0 {
		t.Fatalf("solana confirmations should be unused, got %+v", sol)
	}
	fam, err := FamilyOf("base")
	if err != nil || fam != FamilyEVM {
		t.Fatalf("base family %s %v", fam, err)
	}
	if _, err := FamilyOf("nope"); err == nil {
		t.Fatal("unknown chain")
	}
}
