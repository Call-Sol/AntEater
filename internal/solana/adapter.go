package solana

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"whale/internal/applog"

	"whale/internal/config"
	"whale/internal/jsonrpc"
	"whale/internal/store"
	"whale/internal/watched"
)

type Client struct {
	RPC *jsonrpc.Client
}

func NewClient(rpcURL string) *Client {
	return &Client{RPC: jsonrpc.New(rpcURL)}
}

type signatureInfo struct {
	Signature string `json:"signature"`
	Slot      uint64 `json:"slot"`
}

func RunAdapter(ctx context.Context, chain config.Chain, db *store.DB, state *watched.State, lookback int, pollMs int) {
	client := NewClient(chain.RPCURL)
	for {
		wallets, err := db.ListWallets(ctx, "solana")
		if err != nil {
			applog.Error("solana.adapter.error", "error", err)
		} else {
			for _, w := range wallets {
				if !state.IsWatched("solana", w.Address) {
					continue
				}
				if err := syncWallet(ctx, chain, db, state, client, w.Address, w.BackfillCursor, lookback); err != nil {
					applog.Error("solana.sync.error", "address", w.Address, "error", err)
				}
			}
		}
		if sleep(ctx, pollMs) {
			return
		}
	}
}

func BackfillWallet(ctx context.Context, chain config.Chain, db *store.DB, state *watched.State, address string, lookback int) error {
	if chain.RPCURL == "" {
		return fmt.Errorf("SOLANA_RPC_URL is not set")
	}
	job, err := db.CreateBackfillJob(ctx, chain.ID, address, nil, nil)
	if err != nil {
		return err
	}
	if err := db.MarkBackfillJob(ctx, job.ID, "running", ""); err != nil {
		return err
	}
	client := NewClient(chain.RPCURL)
	if err := syncWallet(ctx, chain, db, state, client, address, nil, lookback); err != nil {
		if markErr := db.MarkBackfillJob(ctx, job.ID, "failed", err.Error()); markErr != nil {
			return fmt.Errorf("%v; update backfill job: %w", err, markErr)
		}
		return err
	}
	return db.MarkBackfillJob(ctx, job.ID, "done", "")
}

func syncWallet(ctx context.Context, chain config.Chain, db *store.DB, state *watched.State, client *Client, address string, cursor *string, lookback int) error {
	var sigs []signatureInfo
	var err error
	if cursor != nil && *cursor != "" {
		sigs, err = signaturesSince(ctx, client, address, *cursor)
	} else {
		sigs, err = client.getSignatures(ctx, address, lookback, "", "")
	}
	if err != nil || len(sigs) == 0 {
		return err
	}

	watchedSet := state.WalletsOn(chain.ID)
	mints := state.SPLMints(chain.ID)
	var processed string
	saveCursor := func() error {
		if processed == "" {
			return nil
		}
		return db.SetWalletCursor(ctx, chain.ID, address, processed)
	}
	for i := len(sigs) - 1; i >= 0; i-- {
		view, err := client.parsedTx(ctx, sigs[i].Signature)
		if err != nil {
			if cerr := saveCursor(); cerr != nil {
				return fmt.Errorf("%v; cursor: %w", err, cerr)
			}
			return err
		}
		if view != nil {
			deposits := DepositsFromTx(chain.ID, *view, watchedSet, mints)
			if len(deposits) > 0 {
				if _, err := db.Ingest(ctx, deposits); err != nil {
					if cerr := saveCursor(); cerr != nil {
						return fmt.Errorf("%v; cursor: %w", err, cerr)
					}
					return err
				}
			}
		}
		processed = sigs[i].Signature
	}
	if processed == "" {
		return nil
	}
	if err := saveCursor(); err != nil {
		return err
	}
	current, err := db.GetWallet(ctx, chain.ID, address)
	if err != nil {
		return err
	}
	if current == nil || current.BackfillCursor == nil || *current.BackfillCursor != processed {
		applog.Info("solana.cursor", "address", address, "signature", processed, "scanned", len(sigs))
	}
	return nil
}

const signaturePageLimit = 100
const maxSignaturePages = 50

type signatureSource interface {
	getSignatures(ctx context.Context, address string, limit int, before, until string) ([]signatureInfo, error)
}

func signaturesSince(ctx context.Context, client signatureSource, address, cursor string) ([]signatureInfo, error) {
	var all []signatureInfo
	var before string
	for page := 0; page < maxSignaturePages; page++ {
		batch, err := client.getSignatures(ctx, address, signaturePageLimit, before, cursor)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			return all, nil
		}
		all = append(all, batch...)
		before = batch[len(batch)-1].Signature
		if len(batch) < signaturePageLimit {
			return all, nil
		}
	}
	return nil, fmt.Errorf("solana signature page limit reached for %s", address)
}

func (c *Client) getSignatures(ctx context.Context, address string, limit int, before, until string) ([]signatureInfo, error) {
	opts := map[string]any{"limit": limit, "commitment": "confirmed"}
	if before != "" {
		opts["before"] = before
	}
	if until != "" {
		opts["until"] = until
	}
	var sigs []signatureInfo
	if err := c.RPC.Call(ctx, "getSignaturesForAddress", []any{address, opts}, &sigs); err != nil {
		return nil, err
	}
	return sigs, nil
}

type parsedTxJSON struct {
	Slot uint64 `json:"slot"`
	Meta *struct {
		Err               json.RawMessage `json:"err"`
		Fee               uint64          `json:"fee"`
		PreBalances       []uint64        `json:"preBalances"`
		PostBalances      []uint64        `json:"postBalances"`
		PreTokenBalances  []tokenBalJSON  `json:"preTokenBalances"`
		PostTokenBalances []tokenBalJSON  `json:"postTokenBalances"`
	} `json:"meta"`
	Transaction struct {
		Message struct {
			AccountKeys json.RawMessage `json:"accountKeys"`
		} `json:"message"`
	} `json:"transaction"`
}

type tokenBalJSON struct {
	Mint          string `json:"mint"`
	Owner         string `json:"owner"`
	UITokenAmount struct {
		Amount string `json:"amount"`
	} `json:"uiTokenAmount"`
}

func (c *Client) Transaction(ctx context.Context, signature string) (*TxView, error) {
	return c.parsedTx(ctx, signature)
}

func (c *Client) parsedTx(ctx context.Context, signature string) (*TxView, error) {
	opts := map[string]any{"encoding": "jsonParsed", "maxSupportedTransactionVersion": 0, "commitment": "confirmed"}
	var raw *parsedTxJSON
	if err := c.RPC.Call(ctx, "getTransaction", []any{signature, opts}, &raw); err != nil {
		return nil, err
	}
	if raw == nil || raw.Meta == nil {
		return nil, fmt.Errorf("transaction %s unavailable", signature)
	}
	if len(raw.Meta.Err) > 0 && string(raw.Meta.Err) != "null" {
		return nil, nil
	}
	keys, err := parseAccountKeys(raw.Transaction.Message.AccountKeys)
	if err != nil {
		return nil, err
	}
	view := &TxView{
		Signature:    signature,
		Slot:         raw.Slot,
		AccountKeys:  keys,
		PreBalances:  raw.Meta.PreBalances,
		PostBalances: raw.Meta.PostBalances,
		Fee:          raw.Meta.Fee,
	}
	for _, b := range raw.Meta.PreTokenBalances {
		if b.Owner == "" {
			continue
		}
		view.PreTokenBalances = append(view.PreTokenBalances, TokenBalance{Mint: b.Mint, Owner: b.Owner, Amount: b.UITokenAmount.Amount})
	}
	for _, b := range raw.Meta.PostTokenBalances {
		if b.Owner == "" {
			continue
		}
		view.PostTokenBalances = append(view.PostTokenBalances, TokenBalance{Mint: b.Mint, Owner: b.Owner, Amount: b.UITokenAmount.Amount})
	}
	return view, nil
}

func parseAccountKeys(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var strings []string
	if err := json.Unmarshal(raw, &strings); err == nil {
		return strings, nil
	}
	var objs []struct {
		Pubkey string `json:"pubkey"`
	}
	if err := json.Unmarshal(raw, &objs); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(objs))
	for _, o := range objs {
		out = append(out, o.Pubkey)
	}
	return out, nil
}

type SigStatus struct {
	Slot               *uint64 `json:"slot"`
	ConfirmationStatus *string `json:"confirmationStatus"`
}

func (c *Client) SignatureStatuses(ctx context.Context, sigs []string) ([]*SigStatus, error) {
	var result struct {
		Value []*SigStatus `json:"value"`
	}
	if err := c.RPC.Call(ctx, "getSignatureStatuses", []any{sigs, map[string]any{"searchTransactionHistory": true}}, &result); err != nil {
		return nil, err
	}
	return result.Value, nil
}

func sleep(ctx context.Context, pollMs int) bool {
	t := time.NewTimer(time.Duration(pollMs) * time.Millisecond)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return true
	case <-t.C:
		return false
	}
}
