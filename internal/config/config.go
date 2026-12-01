package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

const NativeAsset = "native"

type Family string

const (
	FamilyEVM    Family = "evm"
	FamilySolana Family = "solana"
)

type CreditOn string

const (
	CreditOnConfirmed CreditOn = "confirmed"
	CreditOnFinalized CreditOn = "finalized"
)

type Chain struct {
	ID                     string
	Family                 Family
	NativeSymbol           string
	NativeDecimals         int
	Confirmations          int
	FinalizedConfirmations int
	RPCURL                 string
}

type Config struct {
	DatabaseURL         string
	Port                int
	APIToken            string
	CreditWebhookURL    string
	CreditOn            CreditOn
	LookbackBlocks      uint64
	LookbackSignatures  int
	PollIntervalMs      int
	HeliusWebhookSecret string
	Chains              map[string]Chain
}

type chainDef struct {
	id                   string
	family               Family
	nativeSymbol         string
	nativeDecimals       int
	confirmationsEnv     string
	confirmationsDefault int
	finalizedEnv         string
	finalizedDefault     int
	rpcEnv               string
}

func chainCatalog() []chainDef {
	return []chainDef{
		{
			id: "ethereum", family: FamilyEVM, nativeSymbol: "ETH", nativeDecimals: 18,
			confirmationsEnv: "ETHEREUM_CONFIRMATIONS", confirmationsDefault: 12,
			finalizedEnv: "ETHEREUM_FINALIZED_CONFIRMATIONS", finalizedDefault: 32,
			rpcEnv: "ETHEREUM_RPC_URL",
		},
		{
			id: "base", family: FamilyEVM, nativeSymbol: "ETH", nativeDecimals: 18,
			confirmationsEnv: "BASE_CONFIRMATIONS", confirmationsDefault: 6,
			finalizedEnv: "BASE_FINALIZED_CONFIRMATIONS", finalizedDefault: 20,
			rpcEnv: "BASE_RPC_URL",
		},
		{
			id: "solana", family: FamilySolana, nativeSymbol: "SOL", nativeDecimals: 9,
			rpcEnv: "SOLANA_RPC_URL",
		},
	}
}

// FamilyOf reports the family for a chain id from the same catalog Load uses.
func FamilyOf(id string) (Family, error) {
	for _, def := range chainCatalog() {
		if def.id == id {
			return def.family, nil
		}
	}
	return "", fmt.Errorf("unknown chain %q", id)
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	creditOn := CreditOnConfirmed
	if os.Getenv("CREDIT_ON") == "finalized" {
		creditOn = CreditOnFinalized
	}

	port, err := envInt("PORT", 3000)
	if err != nil {
		return nil, err
	}
	lookbackBlocks, err := envInt("LOOKBACK_BLOCKS", 2000)
	if err != nil {
		return nil, err
	}
	lookbackSignatures, err := envInt("LOOKBACK_SIGNATURES", 50)
	if err != nil {
		return nil, err
	}
	pollInterval, err := envInt("POLL_INTERVAL_MS", 2000)
	if err != nil {
		return nil, err
	}
	chains := map[string]Chain{}
	for _, def := range chainCatalog() {
		ch := Chain{
			ID:             def.id,
			Family:         def.family,
			NativeSymbol:   def.nativeSymbol,
			NativeDecimals: def.nativeDecimals,
			RPCURL:         os.Getenv(def.rpcEnv),
		}
		if def.confirmationsEnv != "" {
			ch.Confirmations, err = envInt(def.confirmationsEnv, def.confirmationsDefault)
			if err != nil {
				return nil, err
			}
			ch.FinalizedConfirmations, err = envInt(def.finalizedEnv, def.finalizedDefault)
			if err != nil {
				return nil, err
			}
		}
		chains[def.id] = ch
	}
	cfg := &Config{
		DatabaseURL:         envOr("DATABASE_URL", "postgres://whale:whale@localhost:5432/whale"),
		Port:                port,
		APIToken:            os.Getenv("API_TOKEN"),
		CreditWebhookURL:    os.Getenv("CREDIT_WEBHOOK_URL"),
		CreditOn:            creditOn,
		LookbackBlocks:      uint64(lookbackBlocks),
		LookbackSignatures:  lookbackSignatures,
		PollIntervalMs:      pollInterval,
		HeliusWebhookSecret: os.Getenv("HELIUS_WEBHOOK_SECRET"),
		Chains:              chains,
	}
	return cfg, nil
}

func (c *Config) Chain(id string) (Chain, error) {
	ch, ok := c.Chains[id]
	if !ok {
		return Chain{}, fmt.Errorf("unknown chain %q", id)
	}
	return ch, nil
}

func (c *Config) Enabled() []Chain {
	out := make([]Chain, 0, len(c.Chains))
	for _, ch := range c.Chains {
		if ch.RPCURL != "" {
			out = append(out, ch)
		}
	}
	return out
}

func NormalizeAddress(family Family, address string) string {
	if family == FamilyEVM {
		return strings.ToLower(address)
	}
	return address
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) (int, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer, got %q", key, raw)
	}
	return n, nil
}
