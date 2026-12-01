package domain

import (
	"strconv"
	"time"
)

type Status string

const (
	StatusSeen      Status = "seen"
	StatusConfirmed Status = "confirmed"
	StatusFinalized Status = "finalized"
	StatusReorged   Status = "reorged"
)

func (s Status) Rank() int {
	switch s {
	case StatusSeen:
		return 0
	case StatusConfirmed:
		return 1
	case StatusFinalized:
		return 2
	case StatusReorged:
		return 3
	default:
		return 0
	}
}

type Deposit struct {
	Chain       string
	TxHash      string
	LogIndex    int
	From        string
	To          string
	Asset       string
	AmountRaw   string
	BlockNumber uint64
	BlockHash   string
}

type DepositRow struct {
	ID          string     `json:"id"`
	Chain       string     `json:"chain"`
	TxHash      string     `json:"tx_hash"`
	LogIndex    int        `json:"log_index"`
	FromAddress string     `json:"from_address"`
	ToAddress   string     `json:"to_address"`
	Asset       string     `json:"asset"`
	AmountRaw   string     `json:"amount_raw"`
	BlockNumber int64      `json:"block_number"`
	BlockHash   string     `json:"block_hash"`
	Status      Status     `json:"status"`
	CreditedAt  *time.Time `json:"credited_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type Wallet struct {
	ID             string  `json:"id"`
	Chain          string  `json:"chain"`
	Address        string  `json:"address"`
	Label          *string `json:"label"`
	BackfillCursor *string `json:"backfill_cursor"`
}

type Token struct {
	Chain    string `json:"chain"`
	Address  string `json:"address"`
	Symbol   string `json:"symbol"`
	Decimals int    `json:"decimals"`
}

type Cursor struct {
	Chain         string
	LastBlock     uint64
	LastBlockHash string
}

type BackfillJob struct {
	ID        string  `json:"id"`
	Chain     string  `json:"chain"`
	Address   string  `json:"address"`
	FromBlock *int64  `json:"from_block"`
	ToBlock   *int64  `json:"to_block"`
	Status    string  `json:"status"`
	Error     *string `json:"error"`
}

func DepositKey(d Deposit) string {
	return d.Chain + ":" + d.TxHash + ":" + strconv.Itoa(d.LogIndex)
}
