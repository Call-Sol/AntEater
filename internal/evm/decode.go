package evm

import (
	"fmt"
	"math/big"
	"strings"

	"whale/internal/config"
	"whale/internal/domain"
)

const TransferTopic = "0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef"

type Log struct {
	Address         string
	Topics          []string
	Data            string
	LogIndex        *int
	TransactionHash string
	BlockNumber     uint64
	BlockHash       string
}

type Tx struct {
	Hash  string
	From  string
	To    string
	Value *big.Int
}

type DecodedTransfer struct {
	Token    string
	From     string
	To       string
	Amount   *big.Int
	LogIndex int
}

func PadAddressTopic(address string) (string, error) {
	hex := strings.TrimPrefix(strings.ToLower(address), "0x")
	if len(hex) > 64 {
		return "", fmt.Errorf("address %q does not fit in a 32-byte topic", address)
	}
	return "0x" + strings.Repeat("0", 64-len(hex)) + hex, nil
}

func TopicToAddress(topic string) string {
	t := strings.TrimPrefix(strings.ToLower(topic), "0x")
	if len(t) < 40 {
		return "0x" + t
	}
	return "0x" + t[len(t)-40:]
}

func DecodeERC20Transfer(log Log) *DecodedTransfer {
	if len(log.Topics) != 3 {
		return nil
	}
	if strings.ToLower(log.Topics[0]) != TransferTopic {
		return nil
	}
	data := strings.TrimPrefix(log.Data, "0x")
	if log.Data == "" || log.Data == "0x" || len(data) != 64 {
		return nil
	}
	if log.LogIndex == nil {
		return nil
	}
	amount := new(big.Int)
	if _, ok := amount.SetString(data, 16); !ok || amount.Sign() == 0 {
		return nil
	}
	return &DecodedTransfer{
		Token:    strings.ToLower(log.Address),
		From:     TopicToAddress(log.Topics[1]),
		To:       TopicToAddress(log.Topics[2]),
		Amount:   amount,
		LogIndex: *log.LogIndex,
	}
}

func NativeDeposit(chain string, tx Tx, success bool, blockNumber uint64, blockHash string) *domain.Deposit {
	if !success || tx.To == "" || tx.Value == nil || tx.Value.Sign() == 0 {
		return nil
	}
	return &domain.Deposit{
		Chain:       chain,
		TxHash:      strings.ToLower(tx.Hash),
		LogIndex:    -1,
		From:        strings.ToLower(tx.From),
		To:          strings.ToLower(tx.To),
		Asset:       config.NativeAsset,
		AmountRaw:   tx.Value.String(),
		BlockNumber: blockNumber,
		BlockHash:   strings.ToLower(blockHash),
	}
}

func ERC20Deposit(chain string, log Log, whitelist, watched map[string]struct{}) *domain.Deposit {
	decoded := DecodeERC20Transfer(log)
	if decoded == nil {
		return nil
	}
	if _, ok := whitelist[decoded.Token]; !ok {
		return nil
	}
	if _, ok := watched[decoded.To]; !ok {
		return nil
	}
	return &domain.Deposit{
		Chain:       chain,
		TxHash:      strings.ToLower(log.TransactionHash),
		LogIndex:    decoded.LogIndex,
		From:        decoded.From,
		To:          decoded.To,
		Asset:       decoded.Token,
		AmountRaw:   decoded.Amount.String(),
		BlockNumber: log.BlockNumber,
		BlockHash:   strings.ToLower(log.BlockHash),
	}
}
