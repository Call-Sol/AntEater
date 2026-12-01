package evm

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"whale/internal/applog"

	"whale/internal/config"
	"whale/internal/domain"
	"whale/internal/jsonrpc"
	"whale/internal/store"
	"whale/internal/watched"
)

const logRange = uint64(2000)

func BackfillWallet(ctx context.Context, chain config.Chain, db *store.DB, state *watched.State, address string, lookback uint64) error {
	client := NewClient(chain.RPCURL)
	head, err := client.BlockNumber(ctx)
	if err != nil {
		return err
	}
	from := uint64(0)
	if head > lookback {
		from = head - lookback
	}
	job, err := db.CreateBackfillJob(ctx, chain.ID, address, &from, &head)
	if err != nil {
		return err
	}
	if err := db.MarkBackfillJob(ctx, job.ID, "running", ""); err != nil {
		return err
	}
	applog.Info("evm.backfill.start", "chain", chain.ID, "address", address, "from", from, "to", head)

	if IsAlchemyURL(chain.RPCURL) {
		err = backfillAlchemy(ctx, chain, db, state, address, from, head)
	} else {
		err = backfillLogsAndBlocks(ctx, chain, db, state, client, address, from, head)
	}
	if err != nil {
		applog.Error("evm.backfill.failed", "chain", chain.ID, "address", address, "error", err)
		if markErr := db.MarkBackfillJob(ctx, job.ID, "failed", err.Error()); markErr != nil {
			return fmt.Errorf("%v; update backfill job: %w", err, markErr)
		}
		return err
	}
	if err := db.MarkBackfillJob(ctx, job.ID, "done", ""); err != nil {
		return err
	}
	applog.Info("evm.backfill.done", "chain", chain.ID, "address", address)
	return nil
}

func backfillLogsAndBlocks(ctx context.Context, chain config.Chain, db *store.DB, state *watched.State, client *Client, address string, from, to uint64) error {
	watchedSet := map[string]struct{}{address: {}}
	tokens := state.ERC20Addresses(chain.ID)
	whitelist := map[string]struct{}{}
	for _, t := range tokens {
		whitelist[t] = struct{}{}
	}

	var toTopic string
	if len(tokens) > 0 {
		var err error
		toTopic, err = PadAddressTopic(address)
		if err != nil {
			return err
		}
	}
	for start := from; start <= to; {
		end := start + logRange - 1
		if end > to {
			end = to
		}
		if len(tokens) > 0 {
			logs, err := client.GetLogs(ctx, tokens, []any{TransferTopic, nil, toTopic}, start, end)
			if err != nil {
				return err
			}
			var deposits []domain.Deposit
			for _, lg := range logs {
				if d := ERC20Deposit(chain.ID, lg, whitelist, watchedSet); d != nil {
					deposits = append(deposits, *d)
				}
			}
			if _, err := db.Ingest(ctx, deposits); err != nil {
				return err
			}
		}
		if end == to {
			break
		}
		start = end + 1
	}

	nativeFrom := from
	if to > 80 {
		if to-80 > from {
			nativeFrom = to - 80
		}
	}
	for n := nativeFrom; n <= to; n++ {
		block, err := client.GetBlock(ctx, n, true)
		if err != nil {
			return err
		}
		var deposits []domain.Deposit
		for _, tx := range block.Transactions {
			if strings.ToLower(tx.To) != address || tx.Value == nil || tx.Value.Sign() == 0 {
				continue
			}
			r, err := client.GetTransactionReceipt(ctx, tx.Hash)
			if err != nil {
				return err
			}
			if d := NativeDeposit(chain.ID, tx, ReceiptSuccess(r.Status), block.Number, block.Hash); d != nil {
				deposits = append(deposits, *d)
			}
		}
		if _, err := db.Ingest(ctx, deposits); err != nil {
			return err
		}
	}
	return nil
}

type alchemyTransfer struct {
	Hash        string   `json:"hash"`
	From        string   `json:"from"`
	To          string   `json:"to"`
	Value       *float64 `json:"value"`
	Category    string   `json:"category"`
	UniqueID    string   `json:"uniqueId"`
	BlockNum    string   `json:"blockNum"`
	RawContract struct {
		Address *string `json:"address"`
		Value   *string `json:"value"`
	} `json:"rawContract"`
}

func backfillAlchemy(ctx context.Context, chain config.Chain, db *store.DB, state *watched.State, address string, from, to uint64) error {
	whitelist := map[string]struct{}{}
	for _, t := range state.ERC20Addresses(chain.ID) {
		whitelist[t] = struct{}{}
	}
	rpc := jsonrpc.New(chain.RPCURL)
	var pageKey string
	for {
		params := map[string]any{
			"fromBlock":        jsonrpc.Uint64ToHex(from),
			"toBlock":          jsonrpc.Uint64ToHex(to),
			"toAddress":        address,
			"category":         []string{"external", "erc20"},
			"excludeZeroValue": true,
			"maxCount":         "0x3e8",
			"withMetadata":     false,
		}
		if pageKey != "" {
			params["pageKey"] = pageKey
		}
		var result struct {
			Transfers []alchemyTransfer `json:"transfers"`
			PageKey   string            `json:"pageKey"`
		}
		if err := rpc.Call(ctx, "alchemy_getAssetTransfers", []any{params}, &result); err != nil {
			return err
		}
		seen := map[string]struct{}{}
		var hashes []string
		for _, t := range result.Transfers {
			h := strings.ToLower(t.Hash)
			if _, ok := seen[h]; ok {
				continue
			}
			seen[h] = struct{}{}
			hashes = append(hashes, t.Hash)
		}
		meta, err := loadTxMeta(ctx, rpc, hashes)
		if err != nil {
			return err
		}
		usedLogs := map[string][]bool{}
		var deposits []domain.Deposit
		for _, t := range result.Transfers {
			info, ok := meta[strings.ToLower(t.Hash)]
			if !ok || info.reverted {
				continue
			}
			blockNum, err := jsonrpc.HexToUint64(t.BlockNum)
			if err != nil {
				continue
			}
			switch t.Category {
			case "external":
				if t.To == "" {
					continue
				}
				amount := "0"
				if t.RawContract.Value != nil {
					if n, err := jsonrpc.HexToBig(*t.RawContract.Value); err == nil {
						amount = n.String()
					}
				} else if t.Value != nil {
					amount = ethToWei(*t.Value)
				}
				deposits = append(deposits, domain.Deposit{
					Chain: chain.ID, TxHash: strings.ToLower(t.Hash), LogIndex: -1,
					From: strings.ToLower(t.From), To: strings.ToLower(t.To),
					Asset: config.NativeAsset, AmountRaw: amount,
					BlockNumber: blockNum, BlockHash: info.blockHash,
				})
			case "erc20":
				if t.RawContract.Address == nil || t.To == "" {
					continue
				}
				token := strings.ToLower(*t.RawContract.Address)
				if _, ok := whitelist[token]; !ok {
					continue
				}
				if t.RawContract.Value == nil {
					continue
				}
				n, err := jsonrpc.HexToBig(*t.RawContract.Value)
				if err != nil || n.Sign() == 0 {
					continue
				}
				hashKey := strings.ToLower(t.Hash)
				used := usedLogs[hashKey]
				if used == nil {
					used = make([]bool, len(info.logs))
					usedLogs[hashKey] = used
				}
				logIndex, ok := takeERC20Log(info.logs, used, token, strings.ToLower(t.From), strings.ToLower(t.To), n.String())
				if !ok {
					return fmt.Errorf("no receipt log for %s token %s amount %s", t.Hash, token, n.String())
				}
				deposits = append(deposits, domain.Deposit{
					Chain: chain.ID, TxHash: hashKey, LogIndex: logIndex,
					From: strings.ToLower(t.From), To: strings.ToLower(t.To),
					Asset: token, AmountRaw: n.String(),
					BlockNumber: blockNum, BlockHash: info.blockHash,
				})
			}
		}
		if _, err := db.Ingest(ctx, deposits); err != nil {
			return err
		}
		pageKey = result.PageKey
		if pageKey == "" {
			return nil
		}
	}
}

type erc20Log struct {
	token    string
	from     string
	to       string
	amount   string
	logIndex int
}

type txMeta struct {
	blockHash string
	logs      []erc20Log
	reverted  bool
}

func loadTxMeta(ctx context.Context, rpc *jsonrpc.Client, hashes []string) (map[string]txMeta, error) {
	out := map[string]txMeta{}
	for _, hash := range hashes {
		var r rpcReceipt
		if err := rpc.Call(ctx, "eth_getTransactionReceipt", []any{hash}, &r); err != nil {
			return nil, fmt.Errorf("receipt %s: %w", hash, err)
		}
		if r.TransactionHash == "" {
			return nil, fmt.Errorf("receipt missing for %s", hash)
		}
		key := strings.ToLower(hash)
		if !ReceiptSuccess(r.Status) {
			out[key] = txMeta{reverted: true}
			continue
		}
		var logs []erc20Log
		for _, lg := range r.Logs {
			if len(lg.Topics) != 3 || strings.ToLower(lg.Topics[0]) != TransferTopic {
				continue
			}
			idx, err := jsonrpc.HexToUint64(lg.LogIndex)
			if err != nil {
				return nil, fmt.Errorf("log index %s: %w", hash, err)
			}
			amount, err := jsonrpc.HexToBig(lg.Data)
			if err != nil {
				return nil, fmt.Errorf("log amount %s: %w", hash, err)
			}
			logs = append(logs, erc20Log{
				token:    strings.ToLower(lg.Address),
				from:     TopicToAddress(lg.Topics[1]),
				to:       TopicToAddress(lg.Topics[2]),
				amount:   amount.String(),
				logIndex: int(idx),
			})
		}
		out[key] = txMeta{blockHash: strings.ToLower(r.BlockHash), logs: logs}
	}
	return out, nil
}

func takeERC20Log(logs []erc20Log, used []bool, token, from, to, amount string) (int, bool) {
	for i := range logs {
		if used[i] {
			continue
		}
		lg := logs[i]
		if lg.token == token && lg.from == from && lg.to == to && lg.amount == amount {
			used[i] = true
			return lg.logIndex, true
		}
	}
	return 0, false
}

func ethToWei(v float64) string {
	n := new(big.Float).Mul(big.NewFloat(v), new(big.Float).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)))
	i, _ := n.Int(nil)
	return i.String()
}
