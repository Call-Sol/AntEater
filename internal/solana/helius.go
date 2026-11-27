package solana

import (
	"math/big"
	"regexp"
	"strconv"

	"whale/internal/config"
	"whale/internal/domain"
	"whale/internal/logindex"
)

type HeliusNativeTransfer struct {
	FromUserAccount string  `json:"fromUserAccount"`
	ToUserAccount   string  `json:"toUserAccount"`
	Amount          float64 `json:"amount"`
}

type RawTokenAmount struct {
	TokenAmount string `json:"tokenAmount"`
	Decimals    int    `json:"decimals"`
}

type HeliusTokenTransfer struct {
	FromUserAccount string          `json:"fromUserAccount"`
	ToUserAccount   string          `json:"toUserAccount"`
	Mint            string          `json:"mint"`
	RawTokenAmount  *RawTokenAmount `json:"rawTokenAmount"`
}

type HeliusTx struct {
	Signature       string                 `json:"signature"`
	Slot            uint64                 `json:"slot"`
	NativeTransfers []HeliusNativeTransfer `json:"nativeTransfers"`
	TokenTransfers  []HeliusTokenTransfer  `json:"tokenTransfers"`
}

var digits = regexp.MustCompile(`^\d+$`)

func DepositsFromHeliusTx(chain string, tx HeliusTx, watched, mints map[string]struct{}) []domain.Deposit {
	if tx.Signature == "" {
		return nil
	}
	blockHash := "slot:" + strconv.FormatUint(tx.Slot, 10)
	var deposits []domain.Deposit

	nativeByTo := map[string]struct {
		from   string
		amount float64
	}{}
	for _, t := range tx.NativeTransfers {
		if t.ToUserAccount == "" {
			continue
		}
		if _, ok := watched[t.ToUserAccount]; !ok {
			continue
		}
		if t.Amount <= 0 {
			continue
		}
		prev := nativeByTo[t.ToUserAccount]
		from := t.FromUserAccount
		if from == "" {
			from = prev.from
		}
		nativeByTo[t.ToUserAccount] = struct {
			from   string
			amount float64
		}{from: from, amount: prev.amount + t.Amount}
	}
	for to, credit := range nativeByTo {
		deposits = append(deposits, domain.Deposit{
			Chain:       chain,
			TxHash:      tx.Signature,
			LogIndex:    logindex.StableLogIndex("native", to),
			From:        credit.from,
			To:          to,
			Asset:       config.NativeAsset,
			AmountRaw:   strconv.FormatInt(int64(credit.amount), 10),
			BlockNumber: tx.Slot,
			BlockHash:   blockHash,
		})
	}

	type tok struct {
		from, mint, to string
		amount         *big.Int
	}
	tokenByKey := map[string]tok{}
	for _, t := range tx.TokenTransfers {
		if t.ToUserAccount == "" || t.Mint == "" {
			continue
		}
		if _, ok := watched[t.ToUserAccount]; !ok {
			continue
		}
		if _, ok := mints[t.Mint]; !ok {
			continue
		}
		if t.RawTokenAmount == nil || !digits.MatchString(t.RawTokenAmount.TokenAmount) {
			continue
		}
		n := new(big.Int)
		n.SetString(t.RawTokenAmount.TokenAmount, 10)
		if n.Sign() <= 0 {
			continue
		}
		key := t.ToUserAccount + "|" + t.Mint
		prev, ok := tokenByKey[key]
		from := t.FromUserAccount
		if from == "" && ok {
			from = prev.from
		}
		if ok {
			n.Add(n, prev.amount)
		}
		tokenByKey[key] = tok{from: from, mint: t.Mint, to: t.ToUserAccount, amount: n}
	}
	for _, credit := range tokenByKey {
		deposits = append(deposits, domain.Deposit{
			Chain:       chain,
			TxHash:      tx.Signature,
			LogIndex:    logindex.StableLogIndex("spl", credit.to, credit.mint),
			From:        credit.from,
			To:          credit.to,
			Asset:       credit.mint,
			AmountRaw:   credit.amount.String(),
			BlockNumber: tx.Slot,
			BlockHash:   blockHash,
		})
	}
	return deposits
}
