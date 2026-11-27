package evm

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"whale/internal/jsonrpc"
)

type Client struct {
	RPC *jsonrpc.Client
}

func NewClient(rpcURL string) *Client {
	return &Client{RPC: jsonrpc.New(rpcURL)}
}

type Block struct {
	Number            uint64
	Hash              string
	ParentHash        string
	Transactions      []Tx
	TransactionHashes []string
}

type rpcBlock struct {
	Number       string          `json:"number"`
	Hash         string          `json:"hash"`
	ParentHash   string          `json:"parentHash"`
	Transactions json.RawMessage `json:"transactions"`
}

type rpcTx struct {
	Hash  string `json:"hash"`
	From  string `json:"from"`
	To    string `json:"to"`
	Value string `json:"value"`
}

type rpcLog struct {
	Address         string   `json:"address"`
	Topics          []string `json:"topics"`
	Data            string   `json:"data"`
	LogIndex        string   `json:"logIndex"`
	TransactionHash string   `json:"transactionHash"`
	BlockNumber     string   `json:"blockNumber"`
	BlockHash       string   `json:"blockHash"`
}

type rpcReceipt struct {
	TransactionHash string   `json:"transactionHash"`
	Status          string   `json:"status"`
	BlockHash       string   `json:"blockHash"`
	Logs            []rpcLog `json:"logs"`
}

func (c *Client) BlockNumber(ctx context.Context) (uint64, error) {
	var hex string
	if err := c.RPC.Call(ctx, "eth_blockNumber", []any{}, &hex); err != nil {
		return 0, err
	}
	return jsonrpc.HexToUint64(hex)
}

func (c *Client) GetBlock(ctx context.Context, number uint64, fullTx bool) (*Block, error) {
	var raw rpcBlock
	if err := c.RPC.Call(ctx, "eth_getBlockByNumber", []any{jsonrpc.Uint64ToHex(number), fullTx}, &raw); err != nil {
		return nil, err
	}
	if raw.Hash == "" {
		return nil, fmt.Errorf("block %d not available", number)
	}
	return parseBlock(raw)
}

func (c *Client) GetBlockByHash(ctx context.Context, hash string) (*Block, error) {
	var raw rpcBlock
	if err := c.RPC.Call(ctx, "eth_getBlockByHash", []any{hash, false}, &raw); err != nil {
		return nil, err
	}
	if raw.Hash == "" {
		return nil, nil
	}
	return parseBlock(raw)
}

func (c *Client) GetLatestBlock(ctx context.Context, fullTx bool) (*Block, error) {
	var raw rpcBlock
	if err := c.RPC.Call(ctx, "eth_getBlockByNumber", []any{"latest", fullTx}, &raw); err != nil {
		return nil, err
	}
	if raw.Hash == "" {
		return nil, fmt.Errorf("latest block not available")
	}
	return parseBlock(raw)
}

func parseBlock(raw rpcBlock) (*Block, error) {
	n, err := jsonrpc.HexToUint64(raw.Number)
	if err != nil {
		return nil, err
	}
	b := &Block{Number: n, Hash: raw.Hash, ParentHash: raw.ParentHash}
	if len(raw.Transactions) == 0 || string(raw.Transactions) == "null" {
		return b, nil
	}
	if raw.Transactions[0] == '"' {
		var hashes []string
		if err := json.Unmarshal(raw.Transactions, &hashes); err != nil {
			return nil, err
		}
		b.TransactionHashes = hashes
		return b, nil
	}
	var txs []rpcTx
	if err := json.Unmarshal(raw.Transactions, &txs); err != nil {
		return nil, err
	}
	for _, t := range txs {
		val, err := jsonrpc.HexToBig(t.Value)
		if err != nil {
			val = big.NewInt(0)
		}
		b.Transactions = append(b.Transactions, Tx{Hash: t.Hash, From: t.From, To: t.To, Value: val})
	}
	return b, nil
}

func (c *Client) GetLogs(ctx context.Context, addresses []string, topics []any, from, to uint64) ([]Log, error) {
	params := map[string]any{
		"fromBlock": jsonrpc.Uint64ToHex(from),
		"toBlock":   jsonrpc.Uint64ToHex(to),
		"topics":    topics,
	}
	if len(addresses) > 0 {
		params["address"] = addresses
	}
	var raw []rpcLog
	if err := c.RPC.Call(ctx, "eth_getLogs", []any{params}, &raw); err != nil {
		return nil, err
	}
	out := make([]Log, 0, len(raw))
	for _, r := range raw {
		n, _ := jsonrpc.HexToUint64(r.BlockNumber)
		idx, _ := jsonrpc.HexToUint64(r.LogIndex)
		i := int(idx)
		out = append(out, Log{
			Address:         r.Address,
			Topics:          r.Topics,
			Data:            r.Data,
			LogIndex:        &i,
			TransactionHash: r.TransactionHash,
			BlockNumber:     n,
			BlockHash:       r.BlockHash,
		})
	}
	return out, nil
}

func (c *Client) GetBlockReceipts(ctx context.Context, number uint64) ([]rpcReceipt, error) {
	var raw []rpcReceipt
	if err := c.RPC.Call(ctx, "eth_getBlockReceipts", []any{jsonrpc.Uint64ToHex(number)}, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func (c *Client) GetTransactionReceipt(ctx context.Context, hash string) (*rpcReceipt, error) {
	var raw rpcReceipt
	if err := c.RPC.Call(ctx, "eth_getTransactionReceipt", []any{hash}, &raw); err != nil {
		return nil, err
	}
	if raw.TransactionHash == "" && raw.Status == "" {
		return nil, fmt.Errorf("receipt not found")
	}
	return &raw, nil
}

func ReceiptSuccess(status string) bool {
	s := strings.ToLower(status)
	return s == "0x1" || s == "1"
}

func IsAlchemyURL(url string) bool {
	return strings.Contains(strings.ToLower(url), "alchemy.com")
}
