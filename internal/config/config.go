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
	CreditWebhookURL    string
	CreditOn            CreditOn
	LookbackBlocks      uint64
	LookbackSignatures  int
	PollIntervalMs      int
	HeliusAPIKey        string
	HeliusWebhookSecret string
	Chains              map[string]Chain
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	creditOn := CreditOnConfirmed
	if os.Getenv("CREDIT_ON") == "finalized" {
		creditOn = CreditOnFinalized
	}

	cfg := &Config{
		DatabaseURL:         envOr("DATABASE_URL", "postgres://whale:whale@localhost:5432/whale"),
		Port:                envInt("PORT", 3000),
		CreditWebhookURL:    os.Getenv("CREDIT_WEBHOOK_URL"),
		CreditOn:            creditOn,
		LookbackBlocks:      uint64(envInt("LOOKBACK_BLOCKS", 2000)),
		LookbackSignatures:  envInt("LOOKBACK_SIGNATURES", 50),
		PollIntervalMs:      envInt("POLL_INTERVAL_MS", 2000),
		HeliusAPIKey:        os.Getenv("HELIUS_API_KEY"),
		HeliusWebhookSecret: os.Getenv("HELIUS_WEBHOOK_SECRET"),
		Chains: map[string]Chain{
			"ethereum": {
				ID:                     "ethereum",
				Family:                 FamilyEVM,
				NativeSymbol:           "ETH",
				NativeDecimals:         18,
				Confirmations:          envInt("ETHEREUM_CONFIRMATIONS", 12),
				FinalizedConfirmations: envInt("ETHEREUM_FINALIZED_CONFIRMATIONS", 32),
				RPCURL:                 os.Getenv("ETHEREUM_RPC_URL"),
			},
			"base": {
				ID:                     "base",
				Family:                 FamilyEVM,
				NativeSymbol:           "ETH",
				NativeDecimals:         18,
				Confirmations:          envInt("BASE_CONFIRMATIONS", 6),
				FinalizedConfirmations: envInt("BASE_FINALIZED_CONFIRMATIONS", 20),
				RPCURL:                 os.Getenv("BASE_RPC_URL"),
			},
			"solana": {
				ID:                     "solana",
				Family:                 FamilySolana,
				NativeSymbol:           "SOL",
				NativeDecimals:         9,
				Confirmations:          envInt("SOLANA_CONFIRMATIONS", 1),
				FinalizedConfirmations: envInt("SOLANA_FINALIZED_CONFIRMATIONS", 32),
				RPCURL:                 os.Getenv("SOLANA_RPC_URL"),
			},
		},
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

func envInt(key string, fallback int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}
