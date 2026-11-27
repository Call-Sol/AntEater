package evm

import (
	"context"
	"fmt"
	"strings"
	"time"
	"whale/internal/applog"

	"whale/internal/config"
	"whale/internal/domain"
	"whale/internal/store"
	"whale/internal/watched"
)

func RunFollower(ctx context.Context, chain config.Chain, db *store.DB, state *watched.State, poll time.Duration) {
	client := NewClient(chain.RPCURL)
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		if err := tick(ctx, chain, db, state, client); err != nil {
			applog.Error("evm.follower.error", "chain", chain.ID, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func tick(ctx context.Context, chain config.Chain, db *store.DB, state *watched.State, client *Client) error {
	head, err := client.GetLatestBlock(ctx, false)
	if err != nil {
		return err
	}
	cursor, err := db.GetCursor(ctx, chain.ID)
	if err != nil {
		return err
	}
	if cursor == nil {
		applog.Info("evm.cursor.init", "chain", chain.ID, "block", head.Number)
		hash, err := processBlock(ctx, chain, db, state, client, head.Number)
		if err != nil {
			return err
		}
		return db.SetCursor(ctx, chain.ID, head.Number, hash)
	}
	cursorBlock, err := client.GetBlock(ctx, cursor.LastBlock, false)
	if err != nil {
		return err
	}
	if !strings.EqualFold(cursorBlock.Hash, cursor.LastBlockHash) {
		ancestor, err := commonAncestor(ctx, client, cursor.LastBlock, cursor.LastBlockHash)
		if err != nil {
			return err
		}
		applog.Warn("evm.reorg.rewind", "chain", chain.ID, "abandoned", cursor.LastBlock, "rewindTo", ancestor.Number)
		if err := db.SetCursor(ctx, chain.ID, ancestor.Number, ancestor.Hash); err != nil {
			return err
		}
		cursor.LastBlock = ancestor.Number
		cursor.LastBlockHash = ancestor.Hash
	}
	if head.Number <= cursor.LastBlock {
		return nil
	}
	for n := cursor.LastBlock + 1; n <= head.Number; n++ {
		hash, err := processBlock(ctx, chain, db, state, client, n)
		if err != nil {
			return err
		}
		if err := db.SetCursor(ctx, chain.ID, n, hash); err != nil {
			return err
		}
	}
	return nil
}

func processBlock(ctx context.Context, chain config.Chain, db *store.DB, state *watched.State, client *Client, number uint64) (string, error) {
	watchedSet := state.WalletsOn(chain.ID)
	block, err := client.GetBlock(ctx, number, true)
	if err != nil {
		return "", err
	}
	if len(watchedSet) == 0 {
		return block.Hash, nil
	}

	var deposits []domain.Deposit
	var candidates []Tx
	for _, tx := range block.Transactions {
		to := strings.ToLower(tx.To)
		if to == "" || tx.Value == nil || tx.Value.Sign() == 0 {
			continue
		}
		if _, ok := watchedSet[to]; ok {
			tx.To = to
			candidates = append(candidates, tx)
		}
	}
	if len(candidates) > 0 {
		receipts, err := receiptsForCandidates(ctx, client, number, candidates)
		if err != nil {
			return "", err
		}
		for _, tx := range candidates {
			success, err := candidateReceiptStatus(receipts, tx.Hash)
			if err != nil {
				return "", err
			}
			if d := NativeDeposit(chain.ID, tx, success, block.Number, block.Hash); d != nil {
				deposits = append(deposits, *d)
			}
		}
	}

	tokens := state.ERC20Addresses(chain.ID)
	if len(tokens) > 0 {
		logs, err := client.GetLogs(ctx, tokens, []any{TransferTopic}, number, number)
		if err != nil {
			return "", err
		}
		whitelist := map[string]struct{}{}
		for _, t := range tokens {
			whitelist[t] = struct{}{}
		}
		for _, lg := range logs {
			if d := ERC20Deposit(chain.ID, lg, whitelist, watchedSet); d != nil {
				deposits = append(deposits, *d)
			}
		}
	}

	if len(deposits) > 0 {
		n, err := db.Ingest(ctx, deposits)
		if err != nil {
			return "", err
		}
		applog.Info("evm.block.deposits", "chain", chain.ID, "block", number, "found", len(deposits), "inserted", n)
	}
	return block.Hash, nil
}

func receiptsForCandidates(ctx context.Context, client *Client, number uint64, candidates []Tx) (map[string]bool, error) {
	out := map[string]bool{}
	if receipts, err := client.GetBlockReceipts(ctx, number); err == nil {
		indexReceipts(out, receipts)
	}
	for _, tx := range candidates {
		if _, ok := out[strings.ToLower(tx.Hash)]; ok {
			continue
		}
		r, err := client.GetTransactionReceipt(ctx, tx.Hash)
		if err != nil {
			return nil, fmt.Errorf("receipt %s: %w", tx.Hash, err)
		}
		out[strings.ToLower(r.TransactionHash)] = ReceiptSuccess(r.Status)
	}
	for _, tx := range candidates {
		if _, err := candidateReceiptStatus(out, tx.Hash); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func indexReceipts(dst map[string]bool, receipts []rpcReceipt) {
	for _, r := range receipts {
		if r.TransactionHash == "" {
			continue
		}
		dst[strings.ToLower(r.TransactionHash)] = ReceiptSuccess(r.Status)
	}
}

func candidateReceiptStatus(receipts map[string]bool, hash string) (bool, error) {
	status, ok := receipts[strings.ToLower(hash)]
	if !ok {
		return false, fmt.Errorf("receipt missing for %s", hash)
	}
	return status, nil
}
