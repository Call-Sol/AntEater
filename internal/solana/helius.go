package solana

import (
	"context"
	"encoding/json"

	"whale/internal/domain"
)

type heliusNotice struct {
	Signature string `json:"signature"`
}

// HeliusSignatures reads signatures from a Helius webhook body.
// Transfer amounts in the payload are ignored.
func HeliusSignatures(raw json.RawMessage) []string {
	var arr []heliusNotice
	if err := json.Unmarshal(raw, &arr); err == nil {
		return noticeSignatures(arr)
	}
	var obj struct {
		Events []heliusNotice `json:"events"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && len(obj.Events) > 0 {
		return noticeSignatures(obj.Events)
	}
	var one heliusNotice
	if err := json.Unmarshal(raw, &one); err == nil && one.Signature != "" {
		return []string{one.Signature}
	}
	return nil
}

func noticeSignatures(notices []heliusNotice) []string {
	var out []string
	for _, n := range notices {
		if n.Signature != "" {
			out = append(out, n.Signature)
		}
	}
	return out
}

// DepositsForSignatures loads each signature with getTransaction and decodes
// deposits from chain balances. A missing transaction or RPC error fails the
// whole call so the caller can leave stored rows unchanged. A failed
// transaction contributes no deposits.
func DepositsForSignatures(ctx context.Context, client *Client, chain string, signatures []string, watched, mints map[string]struct{}) ([]domain.Deposit, error) {
	seen := map[string]struct{}{}
	var out []domain.Deposit
	for _, sig := range signatures {
		if sig == "" {
			continue
		}
		if _, ok := seen[sig]; ok {
			continue
		}
		seen[sig] = struct{}{}
		view, err := client.Transaction(ctx, sig)
		if err != nil {
			return nil, err
		}
		if view == nil {
			continue
		}
		out = append(out, DepositsFromTx(chain, *view, watched, mints)...)
	}
	return out, nil
}
